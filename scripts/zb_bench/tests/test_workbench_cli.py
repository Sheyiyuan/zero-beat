"""M2 parser, foreground lifecycle, emulator routing and CLI persistence."""
from contextlib import redirect_stderr, redirect_stdout
from http.client import HTTPConnection
from io import StringIO
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import call, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from zb_bench.cli.main import dispatch
from zb_bench.cli.parser import parse_args
from zb_bench.core import actions, config
from zb_bench.core.runtime import BenchRuntime
from zb_bench.emulator import manager
from zb_bench.tests.http_transport import LocalHTTPTest


class WorkbenchCLI(unittest.TestCase):
    def test_service_arguments(self):
        args = parse_args(["proxy", "start"])
        self.assertEqual((args.host, args.port, args.mode), ("127.0.0.1", 19791, "passthrough"))
        args = parse_args(["proxy", "start", "--port", "0", "--mode", "dry-run",
                           "--preset", "audio-mid-abort", "--preset", "video-parts-fail",
                           "--upstream", "stub=http://localhost", "--upstream", "other=http://localhost",
                           "--dry-run-file", "queue.json", "--json"])
        self.assertEqual((args.mode, args.port, args.dry_run_file), ("dry-run", 0, Path("queue.json")))
        self.assertEqual(args.preset, ["audio-mid-abort", "video-parts-fail"])
        self.assertEqual(len(args.upstream), 2)
        self.assertTrue(args.json)
        self.assertEqual(parse_args(["media", "start"]).port, 19793)
        args = parse_args(["bench", "start", "--proxy-port", "3011", "--media-port", "3012",
                           "--reverse-emulator", "--serial", "emulator-5554", "--json"])
        self.assertEqual((args.proxy_port, args.media_port, args.serial), (3011, 3012, "emulator-5554"))
        self.assertTrue(args.reverse_emulator and args.json)
        for argv in (["proxy", "start", "--upstream", "unknown"], ["media", "start", "--port", "70000"],
                     ["bench", "start", "--preset", "unknown"], ["snapshot", "rollback"],
                     ["timeline", "list", "--limit", "-1"]):
            with self.subTest(argv=argv), redirect_stderr(StringIO()), self.assertRaises(SystemExit):
                parse_args(argv)

    def test_snapshot_and_timeline_arguments(self):
        self.assertEqual(parse_args(["snapshot", "create"]).target, config.ISOLATED_ROOT)
        self.assertEqual(parse_args(["snapshot", "create", "--reason", "before"]).reason, "before")
        self.assertEqual(parse_args(["snapshot", "list", "--limit", "2"]).limit, 2)
        args = parse_args(["snapshot", "rollback", "abcd", "--target", "tmp", "--allow-repo-root", "--json"])
        self.assertEqual((args.snapshot_id, args.target), ("abcd", Path("tmp")))
        self.assertTrue(args.json and args.allow_repo_root)
        self.assertEqual(parse_args(["timeline", "list", "--kind", "proxy."]).kind, "proxy.")
        self.assertTrue(parse_args(["timeline", "clear", "--json"]).json)

    def test_json_list_and_diagnostics(self):
        for command, action, size in (("media", "list", 3), ("proxy", "presets", 6)):
            with redirect_stdout(StringIO()) as out, redirect_stderr(StringIO()) as err:
                dispatch({}, [command, action, "--json"])
                self.assertEqual(len(json.loads(out.getvalue())), size)
                self.assertIn(f"==> ./zb {command}", err.getvalue())

    def test_snapshot_and_timeline_through_launcher(self):
        with tempfile.TemporaryDirectory() as tmp:
            def cli(*args, code=0):
                process = subprocess.run(["./zb", *args, "--json"], cwd=config.ROOT, timeout=10,
                                         env={**os.environ, "TMPDIR": tmp}, capture_output=True, text=True)
                self.assertEqual(process.returncode, code, process.stderr)
                return json.loads(process.stdout)

            initial = cli("snapshot", "create", "--reason", "first")
            self.assertTrue(Path(initial["target"]).is_relative_to(Path(tmp).resolve()))
            self.assertEqual(cli("snapshot", "list")[0]["id"], initial["id"])
            self.assertTrue(cli("snapshot", "rollback", initial["short_id"])["ok"])
            self.assertFalse(cli("snapshot", "rollback", "invalid", code=1)["ok"])
            events = cli("timeline", "list", "--kind", "snapshot.", "--limit", "2")
            self.assertEqual([e["kind"] for e in events], ["snapshot.created", "snapshot.rollback"])
            self.assertTrue(cli("timeline", "clear")["ok"])
            self.assertEqual(cli("timeline", "list"), [])

    def test_implicit_selection_ignores_physical_devices(self):
        with patch.object(manager, "online_devices", return_value=[{"is_emulator": False, "serial": "phone"}]), \
                patch.object(manager, "adb_text") as adb:
            with self.assertRaisesRegex(RuntimeError, "No online emulator"):
                actions._reverse({}, None, [19791, 19793])
            adb.assert_not_called()
            actions._reverse({}, "phone", [19791, 19793])
            self.assertEqual(adb.call_args_list, [call({}, "phone", "reverse", "tcp:19791", "tcp:19791"),
                                                  call({}, "phone", "reverse", "tcp:19793", "tcp:19793")])


class ForegroundTests(LocalHTTPTest):
    def run_service(self, argv, check):
        with tempfile.TemporaryDirectory() as tmp, redirect_stdout(StringIO()) as out, \
                redirect_stderr(StringIO()), patch.object(actions, "Event") as event:
            runtime = BenchRuntime(proxy_port=0, media_port=0, timeline_path=Path(tmp) / "events",
                                   target=Path(tmp) / "data", shadow_root=Path(tmp) / "git")
            def wait():
                check(json.loads(out.getvalue()))
                raise KeyboardInterrupt

            def make_runtime(**options):
                runtime.fault_engine.set_mode(options["mode"])
                return runtime

            event.return_value.wait.side_effect = wait
            with patch.object(actions, "BenchRuntime", side_effect=make_runtime), self.assertRaises(KeyboardInterrupt):
                dispatch({}, [*argv, "--json"])
            self.assertFalse(runtime.proxy.running or runtime.media.running)

    def test_script_file_and_foreground_shutdown(self):
        def check(status):
            self.assertFalse(status["media"]["running"])
            client = HTTPConnection("127.0.0.1", status["proxy"]["port"], timeout=5)
            try:
                client.request("GET", "/p/media/health")
                with client.getresponse() as response:
                    self.assertEqual((response.status, response.read()), (418, b"scripted"))
            finally:
                client.close()

        with tempfile.TemporaryDirectory() as tmp:
            queue = Path(tmp) / "queue.json"
            queue.write_text('[{"status":418,"body":"scripted"}]')
            self.run_service(["proxy", "start", "--port", "0", "--mode", "dry-run",
                              "--dry-run-file", str(queue)], check)

    def test_reverse_both_bound_ports(self):
        with patch.object(manager, "find_emulator", return_value="emulator-5554"), \
                patch.object(manager, "adb_text") as adb:
            def check(status):
                self.assertEqual(status["serial"], "emulator-5554")
                ports = [status[key]["port"] for key in ("proxy", "media")]
                self.assertTrue(all(ports))
                self.assertEqual(adb.call_args_list, [call({}, "emulator-5554", "reverse", f"tcp:{p}", f"tcp:{p}")
                                                      for p in ports])

            self.run_service(["bench", "start", "--media-port", "0", "--proxy-port", "0", "--reverse-emulator"],
                             check)
