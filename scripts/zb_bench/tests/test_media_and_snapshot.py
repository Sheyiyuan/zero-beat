"""Offline playback probes and independent, reversible workspace history."""
from hashlib import sha256
from http.client import HTTPConnection, IncompleteRead
from io import BytesIO
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from threading import Thread
import time
import unittest
from unittest.mock import patch
import wave

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from zb_bench.core.events import EventBus
from zb_bench.core.snapshot import SnapshotManager
from zb_bench.emulator.manager import png_dimensions
from zb_bench.media.generator import generate_png, generate_wav
from zb_bench.media.server import MediaFixtureServer
from zb_bench.tests.http_transport import LocalHTTPTest

AUDIO = "/audio/sample-short.wav"


class MediaTests(LocalHTTPTest):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.bus = EventBus(Path(directory.name) / "timeline.jsonl")
        self.server = MediaFixtureServer(port=0, event_bus=self.bus).start()
        self.addCleanup(self.server.stop)

    def request(self, path=AUDIO, method="GET", byte_range=None):
        client = HTTPConnection(self.server.host, self.server.port, timeout=5)
        try:
            client.request(method, path, headers={"Range": byte_range} if byte_range else {})
            with client.getresponse() as response:
                return response.status, response.headers, response.read()
        finally:
            client.close()

    def test_manifest_health_wav_and_head(self):
        status, _, body = self.request("/health")
        self.assertEqual(status, 200)
        health = json.loads(body)
        self.assertTrue(health["ok"])
        self.assertEqual(health["service"], "media-fixture")
        tracks = json.loads(self.request("/manifest.json")[2])
        self.assertEqual([t["id"] for t in tracks], health["tracks"])
        self.assertEqual([t["duration_ms"] for t in tracks], [3000, 15000, 8000])
        for item in tracks:
            url = item["audio_url"]
            status, headers, data = self.request(url)
            self.assertEqual((status, headers["Accept-Ranges"]), (200, "bytes"))
            with wave.open(BytesIO(data)) as audio:
                self.assertEqual((audio.getnchannels(), audio.getsampwidth(), audio.getframerate()), (1, 2, 44100))
                self.assertEqual(audio.getnframes(), item["duration_ms"] * 44100 // 1000)
            status, headers, empty = self.request(url, "HEAD")
            self.assertEqual((status, int(headers["Content-Length"]), empty), (200, len(data), b""))
        self.assertEqual(self.request()[2], generate_wav())

    def test_foreground_and_background_stop(self):
        foreground = Thread(target=self.server.serve_forever, daemon=True)
        foreground.start()
        self.assertEqual(self.request("/health")[0], 200)
        self.server.close()
        foreground.join(timeout=2)
        self.assertFalse(foreground.is_alive())
        self.assertFalse(self.server.running)

    def test_ranges(self):
        full = self.request()[2]
        total = len(full)
        for spec, start, end in [("0-1023", 0, 1023), ("100-", 100, total - 1),
                                 ("-512", total - 512, total - 1), ("1-999999", 1, total - 1),
                                 ("-999999", 0, total - 1)]:
            with self.subTest(spec=spec):
                status, headers, data = self.request(byte_range="bytes=" + spec)
                self.assertEqual(status, 206)
                self.assertEqual(headers["Content-Range"], f"bytes {start}-{end}/{total}")
                self.assertEqual(int(headers["Content-Length"]), end - start + 1)
                self.assertEqual(data, full[start:end + 1])
        status, headers, data = self.request(method="HEAD", byte_range="bytes=10-13")
        self.assertEqual((status, headers["Content-Length"], data), (206, "4", b""))
        for spec in ("999999-", "3-2", "-0", "invalid", "-", "0-1,3-4"):
            status, headers, _ = self.request(byte_range="bytes=" + spec)
            self.assertEqual((status, headers["Content-Range"]), (416, f"bytes */{total}"))

    def test_response_controls_and_redaction(self):
        for status in (403, 500, 404):
            self.assertEqual(self.request(AUDIO + f"?status={status}&token=hidden")[0], status)
        self.assertEqual(self.request(AUDIO + "?delay_ms=-2")[0], 400)
        with self.assertRaises(IncompleteRead) as exc:
            self.request(AUDIO + "?abort_after=512")
        self.assertEqual(exc.exception.partial, generate_wav()[:512])
        start = time.monotonic()
        status, _, data = self.request(AUDIO + "?delay_ms=40&chunk_bytes=100&chunk_delay_ms=30",
                                       byte_range="bytes=0-299")
        self.assertGreaterEqual(time.monotonic() - start, 0.09)
        self.assertEqual((status, len(data)), (206, 300))
        events = self.bus.list_events(kind_prefix="media.request")
        self.assertEqual(len(events), 6)
        self.assertNotIn("hidden", repr(events))

    def test_cover_and_lyrics(self):
        track = json.loads(self.request("/manifest.json")[2])[0]
        status, headers, png = self.request(track["cover_url"])
        self.assertEqual((status, headers["Content-Type"], png_dimensions(png)), (200, "image/png", (128, 128)))
        self.assertEqual(png, generate_png())
        for key, marker in [("lrc_url", "[00:00.00]"), ("yrc_url", "[0,1500](0,750,0)")]:
            status, headers, text = self.request(track[key])
            self.assertEqual((status, headers["Content-Type"]), (200, "text/plain; charset=utf-8"))
            self.assertTrue(text.decode().startswith(marker))
        self.assertEqual(self.request("/audio/unknown.wav")[0], 404)


class SnapshotTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()
        self.target = self.root / "work"
        self.target.mkdir()
        self.shadow = self.root / "history"
        self.bus = EventBus(self.root / "log.jsonl")
        self.manager = SnapshotManager(self.target, shadow_root=self.shadow, event_bus=self.bus)

    def test_rollback_and_restore_pre_rollback(self):
        self.assertFalse(self.shadow.exists())
        a = self.target / "first.txt"
        b = self.target / "second.txt"
        a.write_text("before")
        b.write_text("removed")
        first = self.manager.create("initial")
        self.assertEqual(first["changed_files"], 2)
        digest = sha256(str(self.target).encode()).hexdigest()[:12]
        self.assertEqual(self.manager.git_dir, self.shadow / f"ws-{digest}.git")
        self.assertFalse((self.target / ".git").exists())
        a.write_text("after")
        b.unlink()
        extra = self.target / "extra" / "new.txt"
        extra.parent.mkdir()
        extra.write_text("added")
        second = self.manager.create("second")
        self.assertEqual(second["changed_files"], 3)
        self.assertEqual([item["reason"] for item in self.manager.list()], ["second", "initial"])
        a.write_text("unsaved")
        result = self.manager.rollback(first["short_id"])
        self.assertTrue(result["ok"])
        self.assertEqual(result["restored_id"], first["id"])
        self.assertEqual((a.read_text(), b.read_text()), ("before", "removed"))
        self.assertFalse(extra.parent.exists())
        latest, = self.manager.list(limit=1)
        self.assertEqual(latest["id"], result["pre_rollback_id"])
        self.assertEqual(latest["reason"], f"pre-rollback (before {first['short_id']})")
        self.manager.rollback(latest["id"])
        self.assertEqual((a.read_text(), extra.read_text()), ("unsaved", "added"))
        self.assertFalse(b.exists())
        self.assertEqual([e["kind"] for e in self.bus.list_events()][-4:],
                         ["snapshot.created", "snapshot.rollback"] * 2)

    def test_invalid_id_has_no_side_effects_and_empty_snapshots(self):
        for value in ("HEAD", "..", "bad", "--all", "0" * 40):
            with self.assertRaises(ValueError):
                self.manager.rollback(value)
        self.assertFalse(self.shadow.exists())
        self.assertEqual(self.manager.list(), [])
        with self.assertRaises(ValueError):
            self.manager.create(allow_empty=False)
        first = self.manager.create()
        self.assertEqual(first["changed_files"], 0)
        with self.assertRaises(ValueError):
            self.manager.create(allow_empty=False)
        with self.assertRaises(ValueError):
            self.manager.rollback("deadbeef")
        self.assertEqual(len(self.manager.list()), 1)
        self.assertEqual(self.manager.create()["changed_files"], 0)

    def test_host_repository_guard_and_isolation(self):
        subprocess.run(["git", "init", "-q", "--template=", str(self.target)], check=True)
        host = self.target / ".git"

        def contents():
            return {p.relative_to(host): (p.read_bytes(), p.stat().st_mtime_ns)
                    for p in host.rglob("*") if p.is_file()}

        before = contents()
        with self.assertRaisesRegex(ValueError, "allow-repo-root"):
            SnapshotManager(self.target, shadow_root=self.shadow)
        with self.assertRaises(ValueError):
            self.manager.create()
        manager = SnapshotManager(self.target, shadow_root=self.shadow, allow_repo_root=True)
        with patch.dict(os.environ, GIT_INDEX_FILE=str(host / "index"), GIT_DIR=str(host)):
            initial = manager.create()
            (self.target / "new").write_text("extra")
            manager.rollback(initial["id"])
        self.assertFalse((self.target / "new").exists())
        self.assertEqual(contents(), before)
        with self.assertRaises(ValueError):
            SnapshotManager(host, shadow_root=self.shadow)

    def test_ignored_data_and_nested_git_survive_cleanup(self):
        initial = self.manager.create()
        sentinel = self.target / "sub" / "nested" / ".git" / "marker"
        sentinel.parent.mkdir(parents=True)
        sentinel.write_text("keep")
        (self.target / ".gitignore").write_text("local\n")
        ignored = [self.target / name for name in ["local", "cache.pyc", ".DS_Store"]]
        for item in ignored:
            item.write_text("keep")
        self.manager.rollback(initial["id"])
        self.assertEqual(sentinel.read_text(), "keep")
        self.assertFalse((self.target / ".gitignore").exists())
        for item in ignored:
            self.assertEqual(item.read_text(), "keep")

    def test_embedded_repo_conflict_and_deleted_workspace(self):
        sub = self.target / "child"
        sub.mkdir()
        item = sub / "file"
        item.write_text("first")
        initial = self.manager.create()
        item.unlink()
        sub.rmdir()
        self.target.rmdir()
        self.assertEqual(self.manager.list()[0]["id"], initial["id"])
        self.manager.rollback(initial["id"])
        self.assertEqual(item.read_text(), "first")
        subprocess.run(["git", "init", "-q", "--template=", str(sub)], check=True)
        item.write_text("keep")
        with self.assertRaisesRegex(ValueError, "conflicts"):
            self.manager.rollback(initial["id"])
        self.assertEqual(item.read_text(), "keep")
