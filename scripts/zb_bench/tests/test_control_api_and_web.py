"""End-to-end control requests over the same transport as the proxy and media tests."""
from http.client import HTTPConnection
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from zb_bench.control import server, web_ui
from zb_bench.core import runtime
from zb_bench.emulator import flutter_shot, manager
from zb_bench.media import generator
from zb_bench.media.generator import generate_png
from zb_bench.proxy.faults import BUILTIN_PRESETS
from zb_bench.tests.http_transport import LocalHTTPTest


class ControlCase(LocalHTTPTest):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.tc = dict(env={}, adb_bin="/missing/adb", emulator_bin="/missing/emulator", flutter_bin="flutter")
        self.rt = runtime.BenchRuntime(
            control_port=0, proxy_port=0, media_port=0, tc=self.tc, shots_dir=self.root / "shots",
            timeline_path=self.root / "events", target=self.root / "data", shadow_root=self.root / "git")
        self.addCleanup(self.rt.stop_services)
        self.rt.start_services(control=True, proxy=False, media=False)
        self.control = self.rt.control

    def open_request(self, path, method="GET", body=None, headers=None, service=None):
        client = HTTPConnection("127.0.0.1", (service or self.control).port, timeout=4)
        self.addCleanup(client.close)
        if body is not None and not isinstance(body, bytes):
            body = json.dumps(body).encode()
        client.request(method, path, body=body, headers=headers or {})
        response = client.getresponse()
        self.addCleanup(response.close)
        return response

    def request(self, path, method="GET", body=None, code=200, **kwargs):
        with self.open_request(path, method, body, **kwargs) as response:
            data = response.read()
            self.assertEqual(response.status, code, data)
            if response.getheader("Content-Type") == "application/json" and data:
                return json.loads(data)
            return data

    def post(self, path, body, code=200):
        return self.request(path, "POST", body, code)


class ControlTests(ControlCase):
    def test_direct_start_advertises_bound_port(self):
        self.control.stop()
        with server.ControlServer(self.rt, port=0) as direct:
            status = self.request("/api/status", service=direct)
            self.assertTrue(status["control"]["running"])
            self.assertEqual(status["control_port"], direct.port)

    def test_inspector_health_and_runtime(self):
        with self.open_request("/") as response:
            self.assertEqual(response.status, 200)
            self.assertEqual(response.getheader("Content-Type"), "text/html; charset=utf-8")
            page = response.read().decode()
        for label in ("DevBench 调试工作台", "故障注入与模拟", "时间线", "视觉连拍", "离线媒体",
                      "快照回滚", "Daemon RPC", 'role="tablist"', 'type="module"',
                      "/static/tokens.css", "/static/layout.css", "/static/app.js", "/static/logo.svg"):
            self.assertIn(label, page)
        self.assertEqual(page, web_ui.inspector_html())
        self.assertEqual(self.request("/health"), {"ok": True, "service": "control"})
        info = self.request("/api/status")
        self.assertEqual(info["control"]["port"], self.control.port)
        self.assertTrue(info["control"]["running"])
        self.assertFalse(info["media"]["running"] or info["proxy"]["running"])
        self.assertEqual(info["emulator_avds"], [])
        self.assertIn("running", info["daemon"])
        self.assertEqual(info["shot_runs_count"], 0)

    def test_static_allowlist_and_content_types(self):
        assets = {"index.html": "text/html", "tokens.css": "text/css", "layout.css": "text/css",
                  "app.js": "text/javascript", "views.js": "text/javascript", "logo.svg": "image/svg+xml"}
        self.assertEqual(set(web_ui.STATIC_ASSETS), set(assets))
        sources = []
        for name, mime in assets.items():
            with self.subTest(name=name), self.open_request("/static/" + name) as response:
                self.assertEqual(response.status, 200)
                self.assertEqual(response.headers.get_content_type(), mime)
                self.assertEqual(response.getheader("X-Content-Type-Options"), "nosniff")
                self.assertEqual(response.getheader("Cache-Control"), "no-cache")
                content = response.read()
                self.assertEqual(content, (web_ui.STATIC_DIR / name).read_bytes())
                sources.append(content.decode())
        source = "\n".join(sources)
        self.assertNotRegex(source, r"https?://(?!www\.w3\.org/2000/svg)")
        for label in ("EventSource", "/api/timeline/stream", "proxy/probe", "views.js", *BUILTIN_PRESETS):
            self.assertIn(label, source)
        for name in ("", "server.py", "../server.py", "%2e%2e/server.py", "/app.js", "nested/app.js"):
            with self.subTest(name=name), self.assertRaises(FileNotFoundError):
                web_ui.read_static_asset(name)
            self.request("/static/" + name, code=404)

    def test_offline_media_without_standalone_service(self):
        self.assertFalse(self.rt.media.running)
        manifest = self.request("/api/media/manifest")
        self.assertEqual(manifest, {"tracks": generator.manifest()})
        for track in manifest["tracks"]:
            key = track["id"]
            for field, mime, expected in (
                ("audio_url", "audio/wav", generator.audio(key)),
                ("cover_url", "image/png", generate_png(rgb=generator.TRACKS[key][3])),
                ("lrc_url", "text/plain", generator.LRC.encode()),
                ("yrc_url", "text/plain", generator.YRC.encode()),
            ):
                with self.subTest(key=key, field=field), self.open_request("/api/media" + track[field]) as res:
                    self.assertEqual(res.status, 200)
                    self.assertEqual(res.headers.get_content_type(), mime)
                    self.assertEqual(res.read(), expected)
        for path in ("audio/missing.wav", "audio/sample-short.png", "lyrics/sample-short.wav",
                     "covers/../sample-short.png", "covers/sample-short.jpg", "manifest.json"):
            self.request("/api/media/" + path, code=404)

    def test_audio_seek_and_invalid_ranges(self):
        path = "/api/media/audio/sample-short.wav"
        audio = generator.audio("sample-short")
        size = len(audio)
        for spec, start, end in (("0-1023", 0, 1023), ("-12", size-12, size-1), ("128-", 128, size-1)):
            with self.open_request(path, headers={"Range": "bytes=" + spec}) as response:
                self.assertEqual(response.status, 206)
                self.assertEqual(response.getheader("Accept-Ranges"), "bytes")
                self.assertEqual(response.getheader("Content-Range"), f"bytes {start}-{end}/{size}")
                self.assertEqual(response.read(), audio[start:end+1])
        for spec in ("bytes=0-1,5-6", f"bytes={size}-", "bad"):
            with self.open_request(path, headers={"Range": spec}) as response:
                self.assertEqual(response.status, 416)
                self.assertEqual(response.getheader("Content-Range"), f"bytes */{size}")
                self.assertEqual(response.read(), b"")

    def test_probe_requires_local_proxy_and_valid_route(self):
        endpoint = "/api/proxy/probe"
        args = dict(route="media", path="/health")
        self.post(endpoint, args, 503)
        self.rt.start_services()
        for invalid in (dict(route="unknown"), dict(path="http://example.invalid"), dict(path="//other"),
                        dict(path="/foo\nbar"), dict(method="POST"), dict(port=1), dict(headers=[]),
                        dict(headers={"Range": "x\r\n"}), dict(headers={"Host": "other"}),
                        dict(headers={"Content-Length": "1"}), dict(headers={"X-Test": 42})):
            self.post(endpoint, {**args, **invalid}, 400)
        self.assertEqual(self.rt.event_bus.list_events(), [])

    def test_probe_range_fault_and_recovery(self):
        self.rt.start_services()
        endpoint = "/api/proxy/probe"
        args = dict(route="media", method="GET", path="/audio/sample-short.wav", headers={"Range": "bytes=0-1023"})
        self.post("/api/faults/preset", {"name": "audio-cdn-403-once"})
        self.assertEqual(self.post(endpoint, args)["status"], 403)
        result = self.post(endpoint, args)
        self.assertTrue(result["ok"])
        self.assertEqual((result["status"], result["bytes"], result["preview"]), (206, 1024, ""))
        self.assertEqual(result["headers"]["Content-Range"], f"bytes 0-1023/{len(generator.audio('sample-short'))}")
        self.assertIsInstance(result["duration_ms"], float)
        events = self.rt.event_bus.list_events()
        self.assertIn("proxy.fault", [item["kind"] for item in events])
        self.assertEqual(events[-1]["kind"], "proxy.probe")
        self.assertIn(result["headers"]["Content-Range"], events[-1]["summary"])
        self.assertEqual(events[-1]["payload"]["bytes"], 1024)
        self.post("/api/faults/preset", {"name": "audio-mid-abort"})
        result = self.post(endpoint, {**args, "headers": {}})
        self.assertTrue(result["truncated"])
        self.assertEqual(result["bytes"], 16384)

    def test_probe_named_routes_redaction_and_redirect(self):
        self.rt.start_services()
        self.post("/api/faults/mode", {"mode": "dry-run"})
        for route in ("bili", "netease"):
            response = dict(status=302, headers={"Set-Cookie": "private", "Location": "/next"},
                            body={"token": "private", "message": "x" * 800})
            self.post("/api/faults/dry-run", {"action": "enqueue", "response": response})
            result = self.post("/api/proxy/probe", dict(route=route, path="/test"))
            self.assertEqual(result["status"], 302)
            self.assertEqual(result["headers"]["Set-Cookie"], "[REDACTED]")
            self.assertIn("[REDACTED]", result["preview"])
            self.assertLessEqual(len(result["preview"]), 512)
            self.assertNotIn("private", str(result))
        self.assertNotIn("private", str(self.rt.event_bus.list_events()))

    def test_unlimited_preset_and_individual_removal(self):
        name = "audio-cdn-403-once"
        result = self.post("/api/faults/preset", {"name": name, "times": None})
        self.assertIsNone(result["rules"][0]["times"])
        for _ in range(3):
            self.assertEqual(self.rt.fault_engine.match_request("GET", "", "/audio/test.wav").status, 403)
        self.request("/api/faults/rules/" + name, "DELETE")
        self.assertEqual(self.request("/api/faults")["rules"], [])

    def test_single_frame_preview(self):
        def capture(tc, serial, out):
            out.parent.mkdir(parents=True)
            out.write_bytes(generate_png())
            return {"path": str(out), "width": 128, "height": 128}

        args = dict(serial="emulator-5554", preview=True)
        with patch.object(manager, "capture_screenshot", side_effect=capture):
            self.post("/api/emulator/shot", dict(**args, out="other.png"), 400)
            shot = self.post("/api/emulator/shot", args)
        self.assertEqual(self.request(shot["url"]), generate_png())
        self.assertEqual(self.request("/api/shots")["runs"], [])

    def test_invalid_or_foreign_request_cannot_mutate(self):
        path = "/api/faults/mode"
        self.request(path, "POST", {"mode": "dry-run"}, 403, headers={"Origin": "http://example.invalid"})
        self.request(path, "POST", {"mode": "dry-run"}, 403, headers={"Host": "example.invalid"})
        for body in (b"{", [], {"mode": "other"}, {"mode": "dry-run", "clear": True}):
            self.post(path, body, 400)
        self.assertEqual(self.rt.fault_engine.mode, "passthrough")

    def test_fault_actions_and_live_proxy(self):
        self.rt.start_services()
        status = self.request("/api/faults")
        self.assertEqual(set(status["presets"]), set(BUILTIN_PRESETS))
        self.assertEqual(status["rules"], [])
        self.post("/api/faults/preset", {"name": "bili-risk-412", "times": 1})
        self.request("/p/media/x/demo", service=self.rt.proxy, code=412)
        self.assertEqual(self.request("/api/faults")["rules"][0]["hits"], 1)
        self.post("/api/faults/mode", {"mode": "dry-run"})
        self.post("/api/faults/dry-run", {"action": "enqueue", "response": {
            "status": 418, "headers": {"Set-Cookie": "private"}}})
        state = self.request("/api/faults")
        self.assertEqual(state["mode"], "dry-run")
        self.assertEqual(state["dry_run_queue"][0]["headers"]["Set-Cookie"], "[REDACTED]")
        self.request("/p/media/health", service=self.rt.proxy, code=418)
        self.post("/api/faults/dry-run", {"action": "enqueue", "response": {}})
        self.post("/api/faults/clear", {})
        self.assertEqual(self.request("/api/faults")["dry_run_pending"], 1)
        self.post("/api/faults/clear", {"dry_run": True})
        self.assertEqual(self.request("/api/faults")["dry_run_queue"], [])
        self.post("/api/faults/dry-run", {"action": "clear"})
        self.post("/api/faults/dry-run", {"action": "enqueue"}, 400)
        self.post("/api/faults/preset", {"name": "bili-risk-412", "times": -1}, 400)

    def test_custom_rule_add_remove(self):
        rule = self.post("/api/faults/rules", {"id": "one", "match_path": "/x", "status": 409})
        self.assertEqual(rule["id"], "one")
        self.assertEqual(self.rt.fault_engine.match_request("GET", "", "/x").status, 409)
        self.request("/api/faults/rules/one", "DELETE")
        self.assertFalse(self.request("/api/faults")["rules"])
        for bad in ({"status": 99}, {"match_method": 1}, {"action": "unknown"}, {"bad": True}):
            self.post("/api/faults/rules", bad, 400)

    def test_timeline_filter_cursor_and_clear(self):
        bus = self.rt.event_bus
        bus.emit("proxy.request", "before")
        event = bus.emit("proxy.response", "after", {"token": "private"})
        bus.emit("media.request", "latest")
        data = self.request("/api/timeline?kind=proxy.&limit=1&since_seq=1")
        self.assertEqual(data, {"events": [event]})
        self.assertNotIn("private", str(data))
        self.request("/api/timeline?limit=invalid", code=400)
        self.assertTrue(self.request("/api/timeline", "DELETE")["ok"])
        self.assertEqual(self.request("/api/timeline")["events"], [])
        self.assertEqual((self.root / "events").read_bytes(), b"")

    def test_sse_replay_then_live_and_resume(self):
        bus = self.rt.event_bus
        bus.emit("one", "skip")
        two = bus.emit("two", "replay")
        path = "/api/timeline/stream?since_seq=1"

        def read_event(response, event):
            self.assertEqual(response.readline(), f"id: {event['seq']}\n".encode())
            self.assertEqual(response.readline(), f"event: {event['kind']}\n".encode())
            line = response.readline()
            self.assertTrue(line.startswith(b"data: "))
            self.assertNotIn(b"private", line)
            self.assertEqual(json.loads(line[6:]), event)
            self.assertEqual(response.readline(), b"\n")

        with self.open_request(path) as stream:
            self.assertEqual(stream.getheader("Content-Type"), "text/event-stream")
            self.assertEqual(stream.getheader("Cache-Control"), "no-cache")
            read_event(stream, two)
            three = bus.emit("three", "live", {"password": "private"})
            read_event(stream, three)
        with self.open_request(path, headers={"Last-Event-ID": "2"}) as resumed:
            read_event(resumed, three)
            self.control.stop()
            self.assertEqual(resumed.read(), b"")

    def test_sse_keepalive_and_disconnect_unsubscribes(self):
        with patch.object(server, "KEEPALIVE_SECONDS", 0.01):
            with self.open_request("/api/timeline/stream") as stream:
                self.assertEqual(stream.readline(), b": keepalive\n")
                self.assertEqual(stream.readline(), b"\n")
            deadline = time.monotonic() + 3
            while self.rt.event_bus._callbacks and time.monotonic() < deadline:
                time.sleep(0.05)
            self.assertFalse(self.rt.event_bus._callbacks)

    def test_gallery_order_and_png_only(self):
        root = self.rt.shots_dir
        png = generate_png(3, 2)
        for i, run in enumerate(("older", "newer")):
            folder = root / run
            folder.mkdir(parents=True)
            file = folder / "home.png"
            file.write_bytes(png)
            manifest = folder / "manifest.json"
            manifest.write_text(json.dumps({"shots": [dict(path=str(file), width=3, height=2, theme="light")]}))
            os.utime(manifest, (100+i, 100+i))
        (root / "pending").mkdir()
        (root / "pending/manifest.json").write_text("{")
        outside = self.root / "out.png"
        outside.write_bytes(png)
        (folder / "link.png").symlink_to(outside)
        (root / "linked").symlink_to(folder)
        runs = self.request("/api/shots")["runs"]
        self.assertEqual([run["run_id"] for run in runs], ["newer", "older"])
        self.assertEqual(self.request("/api/status")["shot_runs_count"], 2)
        shot = runs[0]["shots"][0]
        self.assertEqual(shot["url"], "/api/shots/file/newer/home.png")
        self.assertEqual((shot["theme"], shot["width"], shot["height"]), ("light", 3, 2))
        with self.open_request(shot["url"]) as image:
            self.assertEqual(image.getheader("Content-Type"), "image/png")
            self.assertEqual(image.read(), png)
        for tail in ("../out.png", "%2e%2e/out.png", "newer/%2e%2e%2fout.png", "newer/x%5Chome.png",
                     "newer/manifest.json", "newer/link.png", "newer/sub/home.png", "linked/home.png"):
            with self.subTest(tail=tail), self.open_request("/api/shots/file/"+tail) as response:
                self.assertIn(response.status, (400, 404))

    def test_snapshot_rollback_and_backup(self):
        self.rt.snapshots.target.mkdir()
        note = self.rt.snapshots.target / "note"
        note.write_text("first")
        first = self.post("/api/snapshots", {"reason": "initial"})
        note.write_text("second")
        result = self.post("/api/snapshots/rollback", {"snapshot_id": first["short_id"]})
        self.assertEqual(note.read_text(), "first")
        latest = self.request("/api/snapshots?limit=1")["snapshots"]
        self.assertEqual(len(latest), 1)
        self.assertEqual(latest[0]["id"], result["pre_rollback_id"])
        self.assertIn("pre-rollback", latest[0]["reason"])

    def test_daemon_rpc_and_redaction(self):
        binary = self.root / "zero"
        data = dict(method="core.info", params={"token": "private"})
        with patch.object(runtime, "BIN_ZERO", binary):
            self.post("/api/daemon/rpc", data, 503)
            binary.touch()
            with patch.object(runtime, "_daemon_status", return_value={"running": False}) as probe, \
                    patch.object(subprocess, "run") as run:
                self.post("/api/daemon/rpc", data, 503)
                run.assert_not_called()
                probe.return_value = {"running": True}
                run.return_value = subprocess.CompletedProcess([], 0, '{"result":{"pid":9}}')
                self.assertEqual(self.post("/api/daemon/rpc", data), {"result": {"pid": 9}})
                cmd = run.call_args.args[0]
                self.assertEqual(cmd[:3], [str(binary), "rpc", "core.info"])
                self.assertEqual(json.loads(cmd[3]), data["params"])
                run.return_value = subprocess.CompletedProcess([], 1, "", "offline")
                self.post("/api/daemon/rpc", data, 502)
                run.return_value = subprocess.CompletedProcess([], 0, "bad json")
                self.post("/api/daemon/rpc", data, 502)
        events = self.rt.event_bus.list_events()
        self.assertEqual(events[-1]["kind"], "daemon.rpc")
        self.assertNotIn("private", str(events))

    def test_emulator_calls_and_guard(self):
        base = "/api/emulator/"
        serial = "emulator-5554"
        with patch.object(manager, "status", return_value={"avds": ["demo"]}) as status:
            self.assertEqual(self.request(base+"status"), {"avds": ["demo"]})
            status.assert_called_once_with(self.tc)
        with patch.object(manager, "start", return_value={"serial": serial}) as start:
            self.assertEqual(self.post(base+"start", {"avd": "demo"})["serial"], serial)
            start.assert_called_once_with(self.tc, avd="demo")
        with patch.object(manager, "set_theme") as theme, patch.object(manager, "find_emulator", return_value=serial):
            self.post(base+"theme", {"theme": "dark"})
            theme.assert_called_once_with(self.tc, serial, "dark")
        with patch.object(manager, "capture_screenshot", return_value={"width": 10}) as capture:
            path = self.root / "test.png"
            self.post(base+"shot", {"serial": serial, "out": str(path)})
            capture.assert_called_once_with(self.tc, serial, path)
        with patch.object(manager, "stop", return_value=[serial]) as stop:
            self.post(base+"stop", {"serial": "phone"}, 400)
            stop.assert_not_called()
            self.assertEqual(self.post(base+"stop", {"serial": serial})["stopped"], [serial])
            stop.assert_called_once_with(self.tc, serial=serial)

    def test_flutter_run_returns_indexed_manifest(self):
        def run(command, env, timeout, json_mode, capture):
            self.assertTrue(json_mode)
            capture("home")
            return 0

        def capture(tc, serial, path):
            path.write_bytes(generate_png())
            return {"path": str(path), "width": 128, "height": 128}

        with patch.object(flutter_shot, "stream_test", side_effect=run), \
                patch.object(flutter_shot, "detect_device_abi", return_value="x86_64"), \
                patch.object(manager, "set_theme"), patch.object(manager, "capture_screenshot", side_effect=capture):
            result = self.post("/api/flutter-shot", dict(test_file="test.dart", theme="both", serial="emulator-5554"))
        self.assertTrue(result["ok"])
        shots = self.request("/api/shots")["runs"][0]["shots"]
        self.assertEqual([shot["theme"] for shot in shots], ["light", "dark"])
