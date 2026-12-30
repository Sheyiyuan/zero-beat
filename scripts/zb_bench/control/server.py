"""Loopback control API, Inspector and MCP HTTP endpoint."""
from __future__ import annotations

from http.client import HTTPConnection, HTTPException
import json
import re
import subprocess
from threading import Event
import time
from urllib.parse import parse_qs, unquote, urlsplit

from .operations import FLAG, MODE, OBJECT, PRESET, TEXT, TIMES, Operations, add_rule, choice, schema, validate
from .web_ui import inspector_html, read_static_asset
from ..core.config import DEFAULT_CONTROL_PORT
from ..core.http_service import HTTPService, RequestHandler
from ..core.redact import redact_headers, redact_text, redact_value
from ..core.runtime import DaemonError
from ..mcp.server import MCPServer, parse_message
from ..media import generator
from ..media.server import byte_range
from ..proxy.faults import build_preset

KEEPALIVE_SECONDS = 10
ASSET_HEADERS = {"X-Content-Type-Options": "nosniff", "Cache-Control": "no-cache"}
PROBE_SCHEMA = schema(["route", "path"], route=choice("media", "bili", "netease"),
                      path=TEXT, method=choice("GET"), headers=OBJECT)
PROBE_LIMIT = 2 * 1024 * 1024
PROBE_TIMEOUT = 5
POST_OPERATIONS = {
    "/api/emulator/start": "emulator_start",
    "/api/emulator/stop": "emulator_stop",
    "/api/emulator/theme": "emulator_theme",
    "/api/emulator/shot": "emulator_shot",
    "/api/flutter-shot": "flutter_shot",
    "/api/daemon/rpc": "daemon_rpc",
}


class _ControlHandler(RequestHandler):
    def _dispatch(self):
        # No cross-origin control requests, including browser form posts.
        host = self.headers.get("Host", "")
        origin = self.headers.get("Origin")
        if (host.split(":")[0].lower() not in ("127.0.0.1", "localhost", self.service.host)
                or (origin is not None and origin != f"http://{host}")):
            return self.respond(403, {"error": "Local requests only"})
        try:
            self.ops = self.service.operations
            self.runtime = self.service.runtime
            url = urlsplit(self.path)
            path = url.path
            query = {k: v[0] for k, v in parse_qs(url.query).items()}
            body = b""
            if self.command == "POST":
                length = int(self.headers.get("Content-Length", 0))
                if "Transfer-Encoding" in self.headers or not 0 <= length <= 4 * 1024 * 1024:
                    raise ValueError("Expected a JSON body up to 4 MiB")
                body = self.rfile.read(length)
                if len(body) != length:
                    raise ValueError("Incomplete request body")
            if path == "/mcp":
                if self.command == "POST":
                    return self.respond(*self.service.mcp.handle_http_body(body))
                if self.command == "DELETE":
                    return self.respond(204)
                return self.respond(405, {"error": "Use POST for JSON-RPC"}, {"Allow": "POST, DELETE"})
            if self.command == "GET":
                if path == "/":
                    return self.respond(200, inspector_html(),
                                        {**ASSET_HEADERS, "Content-Type": "text/html; charset=utf-8"})
                if path.startswith("/static/"):
                    mime, data = read_static_asset(path.removeprefix("/static/"))
                    return self.respond(200, data, {**ASSET_HEADERS, "Content-Type": mime})
                if path.startswith("/api/media/"):
                    return self._media(path.removeprefix("/api/media/"))
                if path == "/health":
                    return self.respond(200, {"ok": True, "service": "control"})
                if path == "/api/timeline/stream":
                    cursor = self.headers.get("Last-Event-ID") or query.get("since_seq", 0)
                    return self._stream(max(0, int(cursor)))
                if path.startswith("/api/shots/file/"):
                    parts = path.removeprefix("/api/shots/file/").split("/")
                    if len(parts) != 2:
                        raise ValueError("Expected a run ID and filename")
                    shot = self.runtime.shot_path(*map(unquote, parts))
                    return self.respond(200, shot.read_bytes(), {"Content-Type": "image/png",
                                                               "X-Content-Type-Options": "nosniff"})
                result = self._get(path, query)
            elif self.command == "DELETE":
                result = self._delete(path)
            else:
                args = parse_message(body or b"{}")
                if not isinstance(args, dict):
                    raise ValueError("Expected a JSON object")
                if path == "/api/proxy/probe":
                    return self._probe(args)
                result = self._post(path, args)
            self.respond(200, redact_value(result), {"Cache-Control": "no-store"})
        except DaemonError as exc:
            self.respond(exc.status, {"error": str(exc)})
        except FileNotFoundError:
            self.respond(404, {"error": "Resource not found"})
        except (ValueError, OverflowError, RecursionError) as exc:
            self.respond(400, redact_value({"error": str(exc)}))
        except ConnectionError:
            self.close_connection = True
        except (RuntimeError, OSError, subprocess.SubprocessError) as exc:
            self.respond(500, redact_value({"error": str(exc)}))

    do_GET = do_POST = do_DELETE = _dispatch

    def _media(self, path):
        # Direct previews work even if the standalone fixture service is off.
        if path == "manifest":
            return self.respond(200, {"tracks": generator.manifest()}, ASSET_HEADERS)
        directory, _, filename = path.partition("/")
        track, _, ext = filename.rpartition(".")
        if track not in generator.TRACKS:
            raise FileNotFoundError
        headers = dict(ASSET_HEADERS)
        if (directory, ext) == ("covers", "png"):
            headers["Content-Type"] = "image/png"
            data = generator.generate_png(rgb=generator.TRACKS[track][3])
        elif directory == "lyrics" and ext in ("lrc", "yrc"):
            data = generator.LRC if ext == "lrc" else generator.YRC
        elif (directory, ext) == ("audio", "wav"):
            data = generator.audio(track)
            headers.update({"Content-Type": "audio/wav", "Accept-Ranges": "bytes"})
            if "Range" in self.headers:
                try:
                    start, end = byte_range(self.headers["Range"], len(data))
                except ValueError:
                    headers["Content-Range"] = f"bytes */{len(data)}"
                    return self.respond(416, headers=headers)
                headers["Content-Range"] = f"bytes {start}-{end}/{len(data)}"
                return self.respond(206, data[start:end + 1], headers)
        else:
            raise FileNotFoundError
        self.respond(200, data, headers)

    def _probe(self, args):
        validate(args, PROBE_SCHEMA)
        path = args["path"]
        if (not path.startswith("/") or path.startswith("//") or len(path) > 4096
                or re.search(r"[^\x21-\x7e]|[#\\]", path)):
            raise ValueError("Expected a local route path")
        headers = args.get("headers", {})
        for key, value in headers.items():
            if (not re.fullmatch(r"[a-zA-Z0-9_-]+", key)
                    or key.lower() in {"host", "connection", "content-length", "transfer-encoding",
                                       "upgrade", "expect", "trailer", "te", "proxy-connection"}
                    or not isinstance(value, str) or re.search(r"[^\x20-\x7e]", value)):
                raise ValueError("Invalid probe header")
        proxy = self.runtime.proxy
        if not proxy.running:
            return self.respond(503, {"error": "Proxy offline"})
        target = f"/p/{args['route']}{path}"
        # Use a direct socket to the running proxy. Never follow a Location header.
        client = HTTPConnection("127.0.0.1", proxy.port, timeout=PROBE_TIMEOUT)
        started = time.monotonic()
        try:
            client.request("GET", target, headers=headers)
            with client.getresponse() as response:
                data = bytearray()
                while len(data) < PROBE_LIMIT:
                    if time.monotonic() - started > PROBE_TIMEOUT:
                        raise TimeoutError
                    chunk = response.read1(min(65536, PROBE_LIMIT - len(data)))
                    if not chunk:
                        break
                    data.extend(chunk)
                elapsed = round((time.monotonic() - started) * 1000, 2)
                mime = response.getheader("Content-Type", "").lower()
                content_range = response.getheader("Content-Range")
                preview = ""
                if mime.startswith("text/") or "json" in mime or "xml" in mime:
                    preview = redact_text(data.decode("utf-8", errors="replace"))[:512]
                result = dict(ok=True, status=response.status, headers=redact_headers(response.getheaders()),
                              bytes=len(data), duration_ms=elapsed, preview=preview)
                if response.length or (response.length is None and len(data) == PROBE_LIMIT):
                    result["truncated"] = True
        except (OSError, HTTPException):
            return self.respond(502, {"error": "Proxy probe failed"})
        finally:
            client.close()
        summary = " · ".join(filter(None, [f"HTTP {result['status']}", f"{elapsed} ms", content_range, target]))
        self.event("proxy.probe", summary, **result)
        self.respond(200, result, {"Cache-Control": "no-store"})

    def _get(self, path, query):
        if path == "/api/status":
            return self.ops.status()
        if path == "/api/emulator/status":
            return self.ops.emulator_status()
        if path == "/api/faults":
            return dict(**self.ops.fault_status(), dry_run_queue=self.runtime.fault_engine.dry_run_queue)
        if path == "/api/timeline":
            return self.ops.call("timeline_list", dict(limit=int(query.get("limit", 50)),
                                                        since_seq=int(query.get("since_seq", 0)),
                                                        kind=query.get("kind", "")))
        if path == "/api/shots":
            return {"runs": self.runtime.list_shots()}
        if path == "/api/snapshots":
            return self.ops.call("snapshot_manage", dict(action="list", limit=int(query.get("limit", 30))))
        raise FileNotFoundError

    def _delete(self, path):
        if path == "/api/timeline":
            return self.ops.timeline_list(clear=True)
        if path.startswith("/api/faults/rules/"):
            rule_id = unquote(path.removeprefix("/api/faults/rules/"))
            if not rule_id or "/" in rule_id:
                raise ValueError("Expected a rule ID")
            return self.ops.fault_set(remove_rule_id=rule_id)
        raise FileNotFoundError

    def _post(self, path, args):
        if path == "/api/emulator/shot" and args.get("preview") is True:
            validate(args, schema(preview=FLAG, serial=TEXT))
            filename = f"{self.trace_id}.png"
            out = self.runtime.shots_dir / "single" / filename
            if out.resolve() != out:
                raise ValueError("Invalid preview directory")
            args.pop("preview")
            shot = self.ops.call("emulator_shot", {**args, "out": str(out)})
            return dict(**shot, url=f"/api/shots/file/single/{filename}")
        if path in POST_OPERATIONS:
            return self.ops.call(POST_OPERATIONS[path], args)
        if path == "/api/faults/mode":
            validate(args, schema(["mode"], mode=MODE))
            return self.ops.fault_set(**args)
        if path == "/api/faults/preset":
            validate(args, schema(["name"], name=PRESET, times=TIMES))
            # Omission keeps the preset default. Explicit null means unlimited.
            if "times" in args and args["times"] is None:
                rule = build_preset(args["name"])
                rule.times = None
                self.runtime.fault_engine.add_rule(rule)
                return self.ops.fault_set()
            return self.ops.fault_set(preset=args["name"], times=args.get("times"))
        if path == "/api/faults/rules":
            return add_rule(self.runtime.fault_engine, args)
        if path == "/api/faults/clear":
            validate(args, schema(dry_run=FLAG))
            return self.ops.fault_set(clear=True, dry_run_clear=args.get("dry_run", False))
        if path == "/api/faults/dry-run":
            validate(args, schema(["action"], action=choice("enqueue", "clear"), response=OBJECT))
            if args["action"] == "clear":
                return self.ops.fault_set(dry_run_clear=True)
            if "response" not in args:
                raise ValueError("Missing response")
            return self.ops.fault_set(dry_run_enqueue=args["response"])
        if path in ("/api/snapshots", "/api/snapshots/rollback"):
            action = "create" if path == "/api/snapshots" else "rollback"
            return self.ops.call("snapshot_manage", {**args, "action": action})
        raise FileNotFoundError

    def _stream(self, cursor):
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()
        bus = self.runtime.event_bus
        ready = Event()
        # Subscribe first, then drain the ordered ring. Concurrent callbacks can
        # arrive out of order, so they only wake the reader and never queue data.
        unsubscribe = bus.subscribe(lambda event: ready.set())
        try:
            last_write = time.monotonic()
            while not self.server.stopping.is_set():
                ready.clear()
                for item in bus.list_events(limit=2000, since_seq=cursor):
                    cursor = item["seq"]
                    kind = item["kind"].replace("\r", "").replace("\n", "")
                    data = json.dumps(item, ensure_ascii=False, separators=(",", ":"))
                    self.wfile.write(f"id: {cursor}\nevent: {kind}\ndata: {data}\n\n".encode())
                    last_write = time.monotonic()
                while not self.server.stopping.is_set() and not ready.wait(0.25):
                    if time.monotonic() - last_write >= KEEPALIVE_SECONDS:
                        self.wfile.write(b": keepalive\n\n")
                        last_write = time.monotonic()
        except (ConnectionError, TimeoutError):
            pass
        finally:
            unsubscribe()
            self.close_connection = True


class ControlServer(HTTPService):
    handler = _ControlHandler

    def __init__(self, runtime, host="127.0.0.1", port=DEFAULT_CONTROL_PORT):
        super().__init__(host, port, runtime.event_bus)
        self.runtime = runtime
        self.operations = Operations(runtime)
        self.mcp = MCPServer(runtime)
        runtime.attach_control(self)
