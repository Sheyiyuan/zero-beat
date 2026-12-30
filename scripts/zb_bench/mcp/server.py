"""Stateless MCP over HTTP and newline-delimited JSON-RPC over stdio."""
from __future__ import annotations

from http.client import HTTPConnection, HTTPException, HTTPSConnection
import json
import subprocess
import sys
from urllib.parse import urlsplit

from ..control.operations import INPUTS, Operations
from ..core.config import DEFAULT_CONTROL_PORT, ISOLATED_ROOT
from ..core.redact import redact_value
from ..core.runtime import BenchRuntime

PROTOCOL = "2025-03-26"
DEFAULT_URL = f"http://127.0.0.1:{DEFAULT_CONTROL_PORT}/mcp"
DESCRIPTIONS = {
    "status": "Inspect services, faults, AVDs, the desktop daemon and gallery run count.",
    "emulator_status": "List AVDs, running emulators and read-only physical devices.",
    "emulator_start": "Start or reuse an Android emulator. Reverse entries use tcp:port:tcp:port.",
    "emulator_stop": "Stop managed emulators or one explicit emulator-* serial. Refuse physical devices.",
    "emulator_theme": "Switch the target emulator to light or dark mode.",
    "emulator_shot": "Capture and validate a PNG screenshot on an emulator.",
    "flutter_shot": "Run a Flutter integration test and capture SHOT_READY frames and a manifest.",
    "fault_status": "Inspect mode, active rules, hits, dry-run queue length and built-in presets.",
    "fault_set": "Clear or remove rules, switch mode, apply a preset, or edit the dry-run queue.",
    "timeline_list": "Read redacted events by kind prefix and sequence, or clear the timeline.",
    "snapshot_manage": "Create, list or roll back Shadow-Git snapshots. Rollback needs snapshot_id.",
    "daemon_rpc": "Call a local zero daemon RPC method with optional JSON parameters.",
}


def _error(request_id, code, message):
    return dict(jsonrpc="2.0", id=request_id, error=dict(code=code, message=message))


def _tool_result(data, failed=False):
    safe = redact_value(data)
    structured = safe if isinstance(safe, dict) else {"result": safe}
    return dict(content=[dict(type="text", text=json.dumps(structured, ensure_ascii=False))],
                structuredContent=structured, isError=failed)


def parse_message(body):
    def invalid(value):
        raise ValueError("Invalid JSON number")
    return json.loads(body, parse_constant=invalid)


class MCPServer:
    def __init__(self, runtime):
        self.operations = Operations(runtime)

    def _call(self, params):
        tool = params.get("name")
        if not isinstance(tool, str) or not tool.startswith("zb_") or tool[3:] not in DESCRIPTIONS:
            return _tool_result({"error": "Unknown tool"}, True)
        try:
            data = self.operations.call(tool[3:], params.get("arguments", {}))
            return _tool_result(data, isinstance(data, dict) and data.get("ok") is False)
        except (ValueError, RuntimeError, OSError, OverflowError, subprocess.SubprocessError) as exc:
            return _tool_result({"error": str(exc)}, True)

    def handle_jsonrpc_message(self, message):
        if isinstance(message, list) and message:
            replies = [self.handle_jsonrpc_message(item) if isinstance(item, dict)
                       else _error(None, -32600, "Invalid request") for item in message]
            return [reply for reply in replies if reply is not None] or None
        if (not isinstance(message, dict) or message.get("jsonrpc") != "2.0"
                or not isinstance(message.get("method"), str)):
            return _error(None, -32600, "Invalid request")
        if "id" not in message:
            # notifications/initialized and all other notifications are one-way.
            return None
        request_id = message["id"]
        if type(request_id) not in (int, str, type(None)):
            return _error(None, -32600, "Invalid id")
        method, params = message["method"], message.get("params", {})
        if not isinstance(params, dict):
            return _error(request_id, -32602, "Expected params object")
        if method == "initialize":
            version = params.get("protocolVersion")
            result = dict(protocolVersion=version if version == "2024-11-05" else PROTOCOL,
                          serverInfo=dict(name="zb-devbench", version="0.1.0"), capabilities={"tools": {}})
        elif method == "ping":
            result = {}
        elif method == "tools/list":
            result = {"tools": [dict(name="zb_" + name, description=description, inputSchema=INPUTS[name])
                                for name, description in DESCRIPTIONS.items()]}
        elif method == "tools/call":
            result = self._call(params)
        else:
            return _error(request_id, -32601, "Method not found")
        return dict(jsonrpc="2.0", id=request_id, result=result)

    def handle_http_body(self, body):
        try:
            message = parse_message(body)
        except (ValueError, RecursionError):
            return 400, _error(None, -32700, "Parse error")
        reply = self.handle_jsonrpc_message(message)
        return (202, b"") if reply is None else (200, reply)


def _forward(url, message, timeout=900):
    endpoint = urlsplit(url)
    if endpoint.scheme not in ("http", "https") or not endpoint.hostname or endpoint.username is not None:
        raise ValueError("Expected an HTTP(S) MCP endpoint")
    connection = HTTPSConnection if endpoint.scheme == "https" else HTTPConnection
    client = connection(endpoint.hostname, endpoint.port, timeout=timeout)
    try:
        path = endpoint.path or "/mcp"
        if endpoint.query:
            path += "?" + endpoint.query
        client.request("POST", path, json.dumps(message), headers={
            "Content-Type": "application/json", "Accept": "application/json, text/event-stream",
        })
        with client.getresponse() as response:
            if response.status in (202, 204):
                return None
            if response.status != 200:
                raise HTTPException(f"HTTP {response.status}")
            reply = parse_message(response.read())
            for frame in reply if isinstance(reply, list) else [reply]:
                if not isinstance(frame, dict) or frame.get("jsonrpc") != "2.0":
                    raise ValueError("Invalid MCP reply")
            return reply
    finally:
        client.close()


def _discover():
    try:
        probe = dict(jsonrpc="2.0", id=0, method="initialize", params={"protocolVersion": PROTOCOL})
        reply = _forward(DEFAULT_URL, probe, timeout=0.6)
        result = reply.get("result") if isinstance(reply, dict) else None
        info = result.get("serverInfo") if isinstance(result, dict) else None
        if isinstance(info, dict) and info.get("name") == "zb-devbench":
            return DEFAULT_URL
    except (OSError, HTTPException, ValueError):
        pass
    return None


def run_stdio(tc=None, *, url=None, standalone=False, target=ISOLATED_ROOT, stdin=None, stdout=None):
    """Select the transport once. Never replay a failed mutation on another runtime."""
    source = sys.stdin if stdin is None else stdin
    sink = sys.stdout if stdout is None else stdout
    endpoint = None if standalone else url or _discover()
    local = None if endpoint else MCPServer(BenchRuntime(target=target, tc=tc))
    for line in source:
        if not line.strip():
            continue
        try:
            message = parse_message(line)
        except (ValueError, RecursionError):
            reply = _error(None, -32700, "Parse error")
        else:
            try:
                reply = (_forward(endpoint, message) if endpoint
                         else local.handle_jsonrpc_message(message))
            except (HTTPException, OSError, ValueError, RecursionError):
                if isinstance(message, dict) and "id" not in message:
                    continue
                request_id = message.get("id") if isinstance(message, dict) else None
                reply = _error(request_id, -32000, "Control Server unavailable or invalid reply")
        if reply is not None:
            print(json.dumps(reply, separators=(",", ":")), file=sink, flush=True)
