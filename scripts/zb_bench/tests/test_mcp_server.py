"""MCP protocol, HTTP forwarding, standalone stdio and launcher behavior."""
from contextlib import redirect_stderr, redirect_stdout
from io import StringIO
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from zb_bench.cli import main
from zb_bench.cli.parser import parse_args
from zb_bench.core import actions, config, runtime
from zb_bench.emulator import flutter_shot, manager
from zb_bench.mcp import server
from zb_bench.tests.test_control_api_and_web import ControlCase


TOOLS = {
    "zb_status", "zb_emulator_status", "zb_emulator_start", "zb_emulator_stop",
    "zb_emulator_theme", "zb_emulator_shot", "zb_flutter_shot", "zb_fault_status",
    "zb_fault_set", "zb_timeline_list", "zb_snapshot_manage", "zb_daemon_rpc",
}


def frame(method, request_id=1, **params):
    return dict(jsonrpc="2.0", id=request_id, method=method, params=params)


INITIALIZED = dict(jsonrpc="2.0", method="notifications/initialized")


def frames(*messages):
    return "".join(json.dumps(message)+"\n" for message in messages)


class ProtocolTests(ControlCase):
    def test_foreground_launcher_shares_services_and_reports_only_enabled_urls(self):
        self.control.stop()
        argv = ["bench", "start", "--control-port", "0", "--media-port", "0", "--proxy-port", "0"]
        for flags, enabled in (([], {"control", "media", "proxy"}), (["--no-control"], {"proxy", "media"}),
                               (["--no-media", "--no-proxy"], {"control"})):
            with self.subTest(flags=flags), redirect_stdout(StringIO()) as out, \
                    patch.object(actions, "BenchRuntime", return_value=self.rt), \
                    patch.object(actions, "Event") as event, patch.object(main, "save_last_action") as history:
                def check_services():
                    info = self.rt.status()
                    for key in ("control", "media", "proxy"):
                        self.assertEqual(info[key]["running"], key in enabled)
                        self.assertEqual(info[key]["url"] in out.getvalue(), key in enabled)
                    self.assertEqual("/mcp" in out.getvalue(), "control" in enabled)
                    if "control" in enabled:
                        self.assertEqual(self.call("zb_status")["media"]["running"], "media" in enabled)

                event.return_value.wait.side_effect = check_services
                main.dispatch(self.tc, argv + flags)
                history.assert_not_called()
                self.assertFalse(self.control.running or self.rt.media.running or self.rt.proxy.running)

    def call(self, name, failed=False, **args):
        result = self.post("/mcp", frame("tools/call", name=name, arguments=args))["result"]
        self.assertEqual(result["isError"], failed, result)
        self.assertEqual(result["content"][0]["type"], "text")
        self.assertEqual(json.loads(result["content"][0]["text"]), result["structuredContent"])
        return result["structuredContent"]

    def test_negotiation_notifications_and_ping(self):
        for version, expected in (("2024-11-05", "2024-11-05"), ("2025-03-26", "2025-03-26"),
                                  ("unknown", "2025-03-26")):
            reply = self.post("/mcp", frame("initialize", "abc", protocolVersion=version))
            self.assertEqual(reply["id"], "abc")
            self.assertEqual(reply["jsonrpc"], "2.0")
            self.assertEqual(reply["result"], {
                "protocolVersion": expected, "capabilities": {"tools": {}},
                "serverInfo": {"name": "zb-devbench", "version": "0.1.0"},
            })
        self.assertEqual(self.post("/mcp", INITIALIZED, 202), b"")
        self.assertEqual(self.post("/mcp", frame("ping", 0)), {"jsonrpc": "2.0", "id": 0, "result": {}})
        self.request("/mcp", code=405)
        self.assertEqual(self.request("/mcp", "DELETE", code=204), b"")

    def test_protocol_errors_and_batch(self):
        for payload, code, status in ((b"{", -32700, 400), ({}, -32600, 200),
                                      (frame("unknown"), -32601, 200),
                                      ({**frame("tools/call"), "params": []}, -32602, 200)):
            reply = self.post("/mcp", payload, status)
            self.assertEqual(reply["error"]["code"], code)
        result = self.post("/mcp", [frame("ping", 2), INITIALIZED, frame("ping", 3)])
        self.assertEqual([r["id"] for r in result], [2, 3])

    def test_twelve_tools_and_schemas(self):
        tools = self.post("/mcp", frame("tools/list"))["result"]["tools"]
        self.assertEqual(len(tools), 12)
        self.assertEqual({t["name"] for t in tools}, TOOLS)
        for tool in tools:
            self.assertTrue(tool["description"])
            schema = tool["inputSchema"]
            self.assertEqual(schema["type"], "object")
            self.assertIsInstance(schema["properties"], dict)
            self.assertFalse(schema["additionalProperties"])
            self.assertTrue(set(schema["required"]) <= schema["properties"].keys())

    def test_status_and_emulator(self):
        info = self.call("zb_status")
        self.assertEqual(info, self.request("/api/status"))
        with patch.object(manager, "status", return_value=dict(avds=["demo"])):
            self.assertEqual(self.call("zb_emulator_status"), dict(avds=["demo"]))
        with patch.object(manager, "start", return_value={"serial": "emulator-5554"}) as start:
            options = dict(avd="demo", gpu="guest", headless=True, port=5554, fresh=False,
                           timeout=10, reverse=["tcp:1:tcp:1"])
            self.call("zb_emulator_start", **options)
            start.assert_called_once_with(self.tc, **options)
        with patch.object(manager, "stop") as stop:
            self.assertIn("physical", self.call("zb_emulator_stop", True, serial="phone")["error"])
            stop.assert_not_called()

    def test_fault_state_and_timeline_shared_with_http(self):
        self.call("zb_fault_set", preset="bili-risk-412", times=1, mode="dry-run",
                  dry_run_enqueue={"status": 201})
        info = self.call("zb_fault_status")
        self.assertEqual(info["mode"], "dry-run")
        self.assertEqual(info["rules"][0]["times"], 1)
        self.assertEqual(info["dry_run_pending"], 1)
        self.assertEqual(self.request("/api/faults")["rules"], info["rules"])
        self.call("zb_fault_set", remove_rule_id="bili-risk-412", dry_run_clear=True)
        self.assertEqual(self.request("/api/faults")["rules"], [])
        self.assertEqual(self.call("zb_fault_status")["dry_run_pending"], 0)
        self.rt.event_bus.emit("test.redact", "sample", {"password": "private"})
        events = self.call("zb_timeline_list", kind="test.", limit=1, since_seq=0)["events"]
        self.assertEqual(events[0]["payload"]["password"], "[REDACTED]")
        self.call("zb_timeline_list", clear=True)
        self.assertEqual(self.request("/api/timeline")["events"], [])

    def test_snapshot_operations(self):
        shot = self.call("zb_snapshot_manage", action="create", reason="checkpoint")
        listing = self.call("zb_snapshot_manage", action="list")
        self.assertEqual(listing["snapshots"][0]["id"], shot["id"])
        result = self.call("zb_snapshot_manage", action="rollback", snapshot_id=shot["id"])
        self.assertTrue(result["ok"])
        self.assertTrue(result["pre_rollback_id"])

    def test_daemon_rpc_redacts_both_outputs(self):
        with patch.object(runtime, "daemon_rpc", return_value={"result": {"token": "private"}}) as rpc:
            result = self.call("zb_daemon_rpc", method="core.info", params={}, isolated=True)
            rpc.assert_called_once_with(self.tc, "core.info", {}, True)
            self.assertEqual(result["result"]["token"], "[REDACTED]")
            rpc.side_effect = runtime.DaemonError("offline token=private")
            self.assertNotIn("private", str(self.call("zb_daemon_rpc", True, method="core.info")))

    def test_invalid_arguments_return_tool_errors(self):
        for tool, args in (("zb_unknown", {}), ("zb_fault_set", {"preset": "bad"}),
                           ("zb_fault_set", {"times": True}), ("zb_snapshot_manage", {"action": "rollback"}),
                           ("zb_emulator_start", {"timeout": "10"}), ("zb_emulator_theme", {}),
                           ("zb_status", {"unused": 1}), ("zb_timeline_list", {"clear": "false"}),
                           ("zb_daemon_rpc", {"method": "core.info", "params": []}),
                           ("zb_flutter_shot", {"test_file": "test.dart", "dart_define": ["bad"]})):
            with self.subTest(tool=tool):
                self.assertIn("error", self.call(tool, True, **args))

    def test_invalid_queue_entry_does_not_clear_rules_or_change_mode(self):
        initial = self.call("zb_fault_set", preset="audio-mid-abort")
        self.call("zb_fault_set", True, clear=True, mode="dry-run", dry_run_enqueue={"status": 99})
        self.assertEqual(self.call("zb_fault_status"), initial)

    def test_failed_flutter_manifest_uses_tool_error_and_keeps_stdio_clean(self):
        options = dict(test_file="integration_test/test.dart", serial="emulator-5554", theme="both",
                       headless=True, keep_emulator=True, timeout=20, dart_define=["DEMO=1"])
        request = frame("tools/call", name="zb_flutter_shot", arguments=options)
        manifest = dict(ok=False, shots=[], errors=["failed token=private"], exit_code=1)
        with patch.object(flutter_shot, "run_flutter_shot", return_value=manifest) as run, \
                redirect_stdout(StringIO()) as out:
            server.run_stdio(url=self.control.base_url+"/mcp", stdin=StringIO(frames(request)))
        self.assertEqual(len(out.getvalue().splitlines()), 1)
        result = json.loads(out.getvalue())["result"]
        self.assertNotIn("private", str(result))
        self.assertTrue(result["isError"])
        self.assertEqual(result["structuredContent"]["exit_code"], 1)
        args = run.call_args.kwargs.copy()
        self.assertEqual(args.pop("out_dir").parent, self.rt.shots_dir)
        self.assertEqual(args, options)

    def test_stdio_forwards_to_live_endpoint_and_autodetects(self):
        url = self.control.base_url+"/mcp"
        for forced in (url, None):
            self.rt.fault_engine.clear_rules()
            source = StringIO(frames(frame("initialize"), INITIALIZED,
                                     frame("tools/call", 2, name="zb_fault_set", arguments={"preset": "audio-mid-abort"}),
                                     frame("tools/list", 3)))
            with patch.object(server, "DEFAULT_URL", url), redirect_stdout(StringIO()) as out:
                server.run_stdio(self.tc, url=forced, stdin=source)
            replies = [json.loads(line) for line in out.getvalue().splitlines()]
            self.assertEqual([r["id"] for r in replies], [1, 2, 3])
            self.assertEqual(replies[1]["result"]["structuredContent"]["rules"][0]["name"], "audio-mid-abort")
            self.assertEqual(self.request("/api/faults")["rules"][0]["id"], "audio-mid-abort")

    def test_discovery_fallback_and_no_retry_after_forced_url(self):
        with patch.object(server, "_forward", side_effect=ConnectionRefusedError), \
                patch.object(server, "BenchRuntime", return_value=self.rt) as local:
            for url in (None, self.control.base_url+"/mcp"):
                out = StringIO()
                server.run_stdio(url=url, stdin=StringIO(frames(INITIALIZED, frame("ping"))), stdout=out)
                self.assertIn("error" if url else "result", json.loads(out.getvalue()))
            local.assert_called_once()


class LauncherTests(unittest.TestCase):
    def test_arguments_and_history(self):
        args = parse_args(["bench", "start"])
        self.assertEqual(args.control_port, 19790)
        self.assertFalse(args.no_proxy or args.no_media or args.no_control)
        args = parse_args(["bench", "start", "--control-port", "0", "--no-control", "--no-proxy", "--no-media"])
        self.assertEqual(args.control_port, 0)
        self.assertTrue(args.no_proxy and args.no_media and args.no_control)
        args = parse_args(["mcp", "--standalone", "--target", "work"])
        self.assertEqual(args.target, Path("work"))
        self.assertTrue(args.standalone)
        self.assertEqual(parse_args(["mcp", "--url", server.DEFAULT_URL]).url, server.DEFAULT_URL)
        for name in ("bench", "mcp"):
            self.assertFalse(actions.commands()[name].record_last)
        with patch.object(main, "save_last_action") as save, patch.object(actions, "run_stdio"), \
                redirect_stdout(StringIO()) as out, redirect_stderr(StringIO()):
            main.dispatch({}, ["mcp", "--standalone"])
            self.assertEqual(out.getvalue(), "")
            save.assert_not_called()

    def test_standalone_launcher_stdout_is_only_frames(self):
        with tempfile.TemporaryDirectory() as tmp:
            target = Path(tmp) / "isolated"
            source = frames(frame("initialize"), INITIALIZED, frame("tools/list", 2),
                            frame("tools/call", 3, name="zb_snapshot_manage", arguments={"action": "create"}))
            proc = subprocess.run(["./zb", "mcp", "--standalone", "--target", str(target)],
                                  env={**os.environ, "TMPDIR": tmp}, cwd=config.ROOT, input=source,
                                  text=True, capture_output=True, timeout=10)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            replies = [json.loads(line) for line in proc.stdout.splitlines()]
            self.assertEqual([r["id"] for r in replies], [1, 2, 3])
            self.assertEqual(replies[2]["result"]["structuredContent"]["target"], str(target.resolve()))
            self.assertFalse(list(Path(tmp).rglob("last-action.json")))

    def test_run_stdio_standalone_and_parse_recovery(self):
        stream = StringIO("{\n"+frames(INITIALIZED, frame("ping", 0)))
        with patch.object(server, "_discover") as discover, redirect_stdout(StringIO()) as out:
            server.run_stdio(standalone=True, stdin=stream)
            discover.assert_not_called()
        error, reply = [json.loads(line) for line in out.getvalue().splitlines()]
        self.assertEqual(error["error"]["code"], -32700)
        self.assertEqual(reply, dict(jsonrpc="2.0", id=0, result={}))
