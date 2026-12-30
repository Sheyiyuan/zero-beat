"""Verify credential filtering before fan-out, persistence and replay."""
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timedelta
import json
from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from zb_bench.core.events import EventBus, read_from_disk
from zb_bench.core.redact import REDACTED, redact_headers, redact_text, redact_url, redact_value


class RedactTests(unittest.TestCase):
    def test_header_names_and_raw_headers(self):
        headers = {
            "Cookie": "SESSDATA=hidden1; bili_jct=hidden2; MUSIC_U=hidden3",
            "AUTHORIZATION": "Bearer hidden4", "Set-Cookie": "other=hidden5; Path=/",
            "proxy-Authorization": "Basic hidden6", "X-Auth-Token": "hidden7",
            "x-api-key": "hidden8", "X-CSRF-Token": "hidden9",
        }
        result = redact_headers({**headers, "Range": "bytes=10-"})
        self.assertEqual(result.pop("Range"), "bytes=10-")
        self.assertEqual(result, dict.fromkeys(headers, REDACTED))
        raw = "\r\n".join(f"{key}: {value}" for key, value in headers.items())
        self.assertNotIn("hidden", redact_text(raw))
        self.assertIn("hidden1", headers["Cookie"])

    def test_url_form_and_text(self):
        keys = ("SESSDATA MUSIC_U bili_jct DedeUserID DedeUserID__ckMd5 ac_time_value csrf token "
                "access_token refresh_token api_key apikey password passwd secret").split()
        for key in keys:
            with self.subTest(key=key):
                url = f"http://localhost/?{key}=hidden%20value&ok=yes&token=hidden"
                self.assertEqual(redact_url(url), f"http://localhost/?{key}={REDACTED}&ok=yes&token={REDACTED}")
                self.assertEqual(redact_text(f"form: {key}=hidden&other=3"), f"form: {key}={REDACTED}&other=3")
                self.assertEqual(redact_text(f'{key}: "hidden value"'), f'{key}: "{REDACTED}"')
        self.assertNotIn("hidden", redact_text("GET http://user:hidden@local/?%74oken=hidden&ok=1"))
        self.assertEqual(redact_text("token_count=2"), "token_count=2")
        for text in ("GET /?token=hidden,hidden;hidden&ok=1", "Authorization=Basic hidden",
                     'body={"secret":{"sub":"hidden","other":"hidden"}}'):
            self.assertNotIn("hidden", redact_text(text))

    def test_nested_json_objects_and_text(self):
        obj = {"items": [1, {"password": "hidden value", "ok": True, "more": [{"token": 42}]}],
               "unrelated": "csrf=hidden; order=3"}
        expected = {"items": [1, {"password": REDACTED, "ok": True, "more": [{"token": REDACTED}]}],
                    "unrelated": "csrf=[REDACTED]; order=3"}
        self.assertEqual(redact_value(obj), expected)
        self.assertEqual(json.loads(redact_text(json.dumps(obj))), expected)
        self.assertEqual(obj["items"][1]["password"], "hidden value")


class EventTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name) / "nested" / "timeline.jsonl"
        self.bus = EventBus(self.path)

    def test_subscribers_and_disk_see_only_redacted_data(self):
        received = []
        unsubscribe = self.bus.subscribe(received.append)
        event = self.bus.emit("proxy.request", "GET /start?token=hidden1",
                              {"headers": {"Cookie": "other=hidden2", "Authorization": "Bearer hidden3"},
                               "body": [{"api_key": "hidden4"}, "bili_jct=hidden5"]}, "trace")
        self.assertEqual(event, received[0])
        self.assertEqual(set(event), {"seq", "ts", "kind", "summary", "payload", "trace_id"})
        self.assertEqual(datetime.fromisoformat(event["ts"]).utcoffset(), timedelta(0))
        self.assertNotIn("hidden", repr(received))
        unsubscribe()
        event["payload"]["headers"]["Cookie"] = "hidden6"
        received[0]["payload"]["body"].append("hidden7")
        self.assertEqual(self.bus.list_events(), read_from_disk(self.path))
        self.assertNotIn("hidden", self.path.read_text())
        self.bus.emit("proxy.response", "HTTP 200")
        self.assertEqual(len(received), 1)

    def test_restart_maximum_sequence_and_partial_tail(self):
        self.path.parent.mkdir()
        self.path.write_bytes(b'{"seq":12}\n{"seq":7}\n{"seq":')
        first = EventBus(self.path)
        self.assertEqual(first.emit("check", "ok")["seq"], 13)
        self.assertEqual(EventBus(self.path).emit("check", "ok")["seq"], 14)
        self.assertEqual([e["seq"] for e in read_from_disk(self.path)], [12, 7, 13, 14])

    def test_ring_limit_since_kind_and_clear(self):
        for i in range(2005):
            self.bus.emit("media.request" if i % 2 else "proxy.request", str(i))
        recent = self.bus.list_events(limit=3000)
        self.assertEqual((len(recent), recent[0]["seq"], recent[-1]["seq"]), (2000, 6, 2005))
        items = self.bus.list_events(kind_prefix="proxy.", since_seq=2000)
        self.assertEqual([e["seq"] for e in items], [2001, 2003, 2005])
        self.assertEqual(items, EventBus.read_from_disk(self.path, 3, "proxy."))
        self.bus.clear()
        self.assertEqual(self.bus.list_events(), [])
        self.assertEqual(read_from_disk(self.path), [])
        self.assertGreater(self.bus.emit("test", "after clear")["seq"], 2005)

    def test_concurrent_writers(self):
        with ThreadPoolExecutor(max_workers=6) as pool:
            list(pool.map(lambda n: self.bus.emit("item", str(n)), range(100)))
        self.assertEqual([e["seq"] for e in read_from_disk(self.path, 100)], list(range(1, 101)))
        other = EventBus(self.path)
        self.bus.emit("item", "one")
        self.assertEqual(other.emit("item", "two")["seq"], 102)
        other.clear()
        self.assertEqual(other.emit("item", "large" * 5000)["seq"], 103)
        self.assertEqual(self.bus.emit("item", "next")["seq"], 104)
