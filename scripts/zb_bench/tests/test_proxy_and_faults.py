"""End-to-end boundary fault and recovery checks with a local upstream."""
from concurrent.futures import ThreadPoolExecutor
from http.client import HTTPConnection, IncompleteRead
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import sys
import tempfile
from threading import Thread
import time
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from zb_bench.core.events import EventBus
from zb_bench.core.runtime import BenchRuntime
from zb_bench.proxy.faults import FaultEngine, FaultRule, build_preset
from zb_bench.proxy.server import BoundaryProxyServer
from zb_bench.tests.http_transport import LocalHTTPTest

DATA = bytes(range(256)) * 96


class Stub(BaseHTTPRequestHandler):
    def do_GET(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        self.server.requests.append((self.command, self.path, self.headers, body))
        self.send_response(200)
        self.send_header("Set-Cookie", "opaque=hidden-upstream")
        self.send_header("Connection", "close, X-Hop")
        self.send_header("X-Hop", "internal")
        self.send_header("X-End", "preserved")
        self.send_header("Content-Length", str(len(DATA)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(DATA)

    do_POST = do_HEAD = do_GET

    def log_message(self, *args):
        pass


class EngineTests(unittest.TestCase):
    def test_concurrent_hits_and_modes(self):
        engine = FaultEngine()
        rule = engine.enable_preset("bili-risk-412", times=7)
        with ThreadPoolExecutor(max_workers=8) as pool:
            decisions = pool.map(lambda n: engine.match_request("GET", "api.bilibili.com", "/"), range(50))
            self.assertEqual(sorted(d.hits for d in decisions if d), list(range(1, 8)))
        self.assertEqual(rule.hits, 7)
        self.assertTrue(engine.remove_rule(rule.id))
        engine.set_mode("dry-run")
        engine.enqueue_dry_run({"status": 201})
        engine.clear_dry_run()
        self.assertEqual(engine.dry_run_queue, [])
        self.assertEqual(engine.snapshot_state()["rules"], [])
        with self.assertRaises(ValueError):
            engine.set_mode("invalid")
        with self.assertRaises(ValueError):
            engine.enqueue_dry_run({"headers": {"Test": "a\r\nb"}})

    def test_matching_and_independent_preset_instances(self):
        engine = FaultEngine()
        rule = engine.add_rule(FaultRule(match_host="local", match_method="put", match_path=r"/api/\d+$"))
        for case in [("GET", "local", "/api/1"), ("PUT", "host", "/api/1"), ("PUT", "local", "/api/a")]:
            self.assertIsNone(engine.match_request(*case))
        self.assertEqual(engine.match_request("PUT", "localhost", "/api/1").id, rule.id)
        engine.clear_rules()
        self.assertIsNone(engine.match_request("PUT", "localhost", "/api/1"))
        first = build_preset("netease-rate-limit")
        first.headers.clear()
        self.assertEqual(build_preset(first.name).headers["Retry-After"], "2")
        for host, path in [("cdn.bilivideo.local", "/"), ("host", "/p/media/a"),
                           ("host", "/audio/file"), ("host", "/file.mp3"), ("host", "/file.flac")]:
            self.assertTrue(build_preset("audio-cdn-403-once").matches("GET", host, path))


class BoundaryTests(LocalHTTPTest):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.path = Path(temp.name) / "events.jsonl"
        self.bus = EventBus(self.path)
        self.engine = FaultEngine()
        self.upstream = ThreadingHTTPServer(("127.0.0.1", 0), Stub)
        self.upstream.requests = []
        thread = Thread(target=self.upstream.serve_forever, args=(0.05,), daemon=True)
        thread.start()
        self.addCleanup(self.upstream.server_close)
        self.addCleanup(self.upstream.shutdown)
        self.base = f"http://127.0.0.1:{self.upstream.server_port}"
        self.proxy = BoundaryProxyServer(port=0, event_bus=self.bus, fault_engine=self.engine,
                                         upstreams=dict(bili=self.base, netease=self.base, media=self.base))
        self.proxy.start()
        self.addCleanup(self.proxy.close)

    def request(self, path, method="GET", headers=None, body=None):
        client = HTTPConnection(self.proxy.host, self.proxy.port, timeout=5)
        try:
            client.request(method, path, body=body, headers=headers or {})
            with client.getresponse() as response:
                return response.status, response.headers, response.read()
        finally:
            client.close()

    def test_bili_risk_and_rate_limit_recover(self):
        for name, path, status, code in [
            ("bili-risk-412", "/p/bili/x/check", 412, -352),
            ("netease-rate-limit", "/p/netease/weapi/list", 429, 429),
        ]:
            with self.subTest(name=name):
                self.engine.enable_preset(name)
                for _ in range(2):
                    result, headers, body = self.request(path)
                    self.assertEqual((result, json.loads(body)["code"]), (status, code))
                    if status == 429:
                        self.assertEqual(headers["Retry-After"], "2")
                self.assertEqual(self.request(path)[0], 200)
        self.assertEqual(len(self.upstream.requests), 2)
        hits = [e["payload"]["hits"] for e in self.bus.list_events(kind_prefix="proxy.fault")]
        self.assertEqual(hits, [1, 2, 1, 2])

    def test_forbidden_once_and_event_redaction(self):
        self.engine.enable_preset("audio-cdn-403-once")
        path = "/p/media/audio/a.wav?token=hidden-query&order=1"
        headers = {"Cookie": "other=hidden-cookie", "Authorization": "Bearer hidden-header"}
        self.assertEqual(self.request(path, headers=headers)[0], 403)
        status, _, body = self.request(path, headers=headers)
        self.assertEqual((status, body), (200, DATA))
        self.assertEqual(len(self.upstream.requests), 1)
        events = self.bus.list_events()
        self.assertEqual([e["kind"] for e in events], ["proxy.request", "proxy.fault", "proxy.response",
                                                       "proxy.request", "proxy.response"])
        self.assertEqual(len(set(e["trace_id"] for e in events)), 2)
        self.assertEqual(events[0]["trace_id"], events[2]["trace_id"])
        self.assertNotIn("hidden", repr(events))
        self.assertNotIn("hidden", self.path.read_text())

    def test_paced_stream_and_delay(self):
        self.engine.enable_preset("audio-slow-buffer")
        start = time.monotonic()
        self.assertEqual(self.request("/p/media/test.m4s")[2], DATA)
        self.assertGreaterEqual(time.monotonic() - start, 0.28)
        self.engine.add_rule(FaultRule(action="delay_then_pass", delay_ms=60))
        start = time.monotonic()
        self.assertEqual(self.request(self.base + "/other")[2], DATA)
        self.assertGreaterEqual(time.monotonic() - start, 0.055)

    def test_mid_abort_then_recover(self):
        self.engine.enable_preset("audio-mid-abort")
        with self.assertRaises(IncompleteRead) as caught:
            self.request("/p/media/audio/stream.wav")
        self.assertEqual(caught.exception.partial, DATA[:16384])
        self.assertEqual(self.request("/p/media/audio/stream.wav")[2], DATA)

    def test_video_parts(self):
        self.engine.enable_preset("video-parts-fail")
        for path in ["/p/bili/x/player/pagelist", self.base + "/x/web-interface/view?part=1"]:
            status, _, body = self.request(path)
            self.assertEqual((status, json.loads(body)["code"]), (500, -404))
        self.assertFalse(self.upstream.requests)

    def test_dry_run_fifo_precedes_rules(self):
        self.engine.enable_preset("bili-risk-412")
        self.engine.set_mode("dry-run")
        self.engine.enqueue_dry_run({"status": 201, "headers": {"X-Test": "first"}, "body": "one"})
        self.engine.enqueue_dry_run({"status": 404, "body": {"code": 2}})
        status, headers, body = self.request("/p/bili/x/test")
        self.assertEqual((status, headers["X-Test"], body), (201, "first", b"one"))
        self.assertEqual(self.request(self.base + "/next")[2], b'{"code":2}')
        self.assertTrue(json.loads(self.request("/p/media/health")[2])["dry_run"])
        self.assertFalse(self.upstream.requests)
        self.assertEqual(len(self.bus.list_events(kind_prefix="proxy.dry_run")), 3)
        self.assertEqual(self.engine.snapshot_state()["rules"][0]["hits"], 0)

    def test_forward_reverse_and_hop_headers(self):
        for prefix in (self.base, "/p/bili"):
            status, headers, body = self.request(prefix + "/api?x=1&x=2", "POST",
                {"Range": "bytes=2-", "Authorization": "Bearer hidden", "Connection": "X-Local",
                 "X-Local": "skip", "Proxy-Authorization": "hidden"}, b"original")
            self.assertEqual((status, body, headers["X-End"]), (200, DATA, "preserved"))
            self.assertNotIn("X-Hop", headers)
            method, path, request, data = self.upstream.requests[-1]
            self.assertEqual((method, path, data), ("POST", "/api?x=1&x=2", b"original"))
            self.assertEqual(request["Range"], "bytes=2-")
            self.assertEqual(request["Authorization"], "Bearer hidden")
            self.assertNotIn("X-Local", request)
            self.assertNotIn("Proxy-Authorization", request)
        self.assertEqual(self.request("/p/bili/chunked", "POST", body=iter([b"a", b"b"]))[0], 200)
        self.assertEqual(self.upstream.requests[-1][3], b"ab")
        self.assertEqual(self.request("/p/media/file", "HEAD")[2], b"")
        self.assertEqual(self.request("/p/unknown/test")[0], 404)


class RuntimeTests(LocalHTTPTest):
    def test_partial_start_releases_media_and_allows_retry(self):
        with tempfile.TemporaryDirectory() as tmp:
            runtime = BenchRuntime(proxy_port=0, media_port=0, timeline_path=Path(tmp) / "events",
                                   shadow_root=Path(tmp) / "git", target=Path(tmp) / "work")
            self.addCleanup(runtime.stop_services)
            with patch.object(runtime.proxy, "start", side_effect=OSError("busy")), self.assertRaises(OSError):
                runtime.start_services()
            self.assertFalse(runtime.media.running)
            runtime.start_services()
            self.assertTrue(runtime.media.running and runtime.proxy.running)
            runtime.stop_services()

    def test_ephemeral_services_share_state_and_forward_range(self):
        with tempfile.TemporaryDirectory() as tmp:
            runtime = BenchRuntime(proxy_port=0, media_port=0, timeline_path=Path(tmp) / "events",
                                   shadow_root=Path(tmp) / "git", target=Path(tmp) / "work")
            try:
                status = runtime.start_services()
                self.assertEqual(status["control_port"], 19790)
                self.assertTrue(status["proxy"]["running"] and status["media"]["running"])
                self.assertEqual(runtime.start_services(), status)
                client = HTTPConnection("127.0.0.1", runtime.proxy.port, timeout=5)
                try:
                    client.request("GET", "/p/media/audio/sample-short.wav", headers={"Range": "bytes=0-3"})
                    with client.getresponse() as response:
                        self.assertEqual((response.status, response.read()), (206, b"RIFF"))
                finally:
                    client.close()
                self.assertEqual([e["kind"] for e in runtime.event_bus.list_events()],
                                 ["proxy.request", "media.request", "proxy.response"])
            finally:
                runtime.stop_services()
            self.assertFalse(runtime.status()["media"]["running"] or runtime.status()["proxy"]["running"])
