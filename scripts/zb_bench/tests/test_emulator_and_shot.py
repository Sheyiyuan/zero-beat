"""Device safety, process lifecycle and screenshot protocol."""
from contextlib import redirect_stderr, redirect_stdout
import hashlib
from io import StringIO
import json
import os
from pathlib import Path
import struct
import subprocess
import sys
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import Mock, call, patch
import zlib

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from zb_bench.cli.main import dispatch
from zb_bench.emulator import flutter_shot, manager


def png(width=2, height=3):
    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))

    header = struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)
    pixels = zlib.compress(bytes(height * (1 + width * 3)))
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
            + chunk(b"IDAT", pixels) + chunk(b"IEND", b""))


def device(serial, state="device"):
    return dict(serial=serial, state=state, model="Test", is_emulator=serial.startswith("emulator-"))


PHONE = device("usb-phone")
EMU = device("emulator-5554")
OTHER = device("emulator-5556")
TC = {"emulator_bin": "emulator", "adb_bin": "adb", "flutter_bin": "flutter", "env": {}}


class DeviceTests(unittest.TestCase):
    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.sessions = self.root / "sessions.json"
        self.patch(manager, "STATE_DIR", self.root)
        self.patch(manager, "EMULATOR_SESSION_FILE", self.sessions)

    def patch(self, module, name, value):
        p = patch.object(module, name, value)
        self.addCleanup(p.stop)
        return p.start()

    def pretend_devices(self, devices):
        self.devices = self.patch(manager, "list_adb_devices", Mock(return_value=devices))
        self.patch(manager, "list_avds", Mock(return_value=["Test", "Second"]))

        def reply(tc, serial, *args, **kwargs):
            self.assertTrue(serial.startswith("emulator-"))
            return {
                "emu avd name": "Test\nOK", "shell getprop sys.boot_completed": "1",
                "shell getprop init.svc.bootanim": "stopped", "shell cmd uimode night": "Night mode: yes",
            }.get(" ".join(args), "")

        self.adb = self.patch(manager, "adb_text", Mock(side_effect=reply))

    def record(self, serial="emulator-5554", avd="Test"):
        session = dict(serial=serial, avd=avd, pid=os.getpid(), started_at="now")
        manager._update_session(session)
        return session


class EmulatorTests(DeviceTests):
    def test_auto_gpu_checks_access_to_each_render_node(self):
        with patch.object(sys, "platform", "linux"), \
                patch.object(Path, "glob", return_value=[Path("a"), Path("b")]) as glob, \
                patch.object(os, "access", side_effect=[False, True]) as access:
            self.assertEqual(manager.detect_gpu_mode(), "host")
            glob.assert_called_once_with("renderD*")
            access.assert_called_with(Path("b"), os.R_OK | os.W_OK)
            access.side_effect = [False, False]
            self.assertEqual(manager.detect_gpu_mode(), "guest")
            glob.return_value = []
            self.assertEqual(manager.detect_gpu_mode(), "guest")
            self.assertEqual(manager.detect_gpu_mode("host"), "host")
            self.assertEqual(manager.detect_gpu_mode("swiftshader_indirect"), "swiftshader_indirect")

    def test_stop_rejects_phones_even_in_session_file(self):
        self.pretend_devices([PHONE, EMU])
        for serial in ("usb-phone", "192.0.2.1:5555", "", "emulator"):
            with self.subTest(serial=serial), self.assertRaisesRegex(RuntimeError, "physical"):
                manager.stop(TC, serial)
        self.record("usb-phone")
        self.assertEqual(manager.stop(TC), [])
        self.adb.assert_not_called()

    def test_reuse_wakes_and_configures_without_taking_ownership(self):
        self.pretend_devices([PHONE, EMU])
        with patch.object(subprocess, "Popen") as popen:
            result = manager.start(TC, reverse=["tcp:20:tcp:30", "tcp:40 tcp:50"])
            popen.assert_not_called()
        self.assertTrue(result["reused"])
        self.assertFalse(self.sessions.exists())
        self.assertEqual(manager.stop(TC), [])
        self.adb.assert_has_calls([
            call(TC, "emulator-5554", "shell", "input", "keyevent", "KEYCODE_WAKEUP"),
            call(TC, "emulator-5554", "shell", "wm", "dismiss-keyguard"),
            call(TC, "emulator-5554", "reverse", "tcp:20", "tcp:30"),
            call(TC, "emulator-5554", "reverse", "tcp:40", "tcp:50"),
        ])

    def test_fresh_spawn_tracks_only_the_new_serial_and_prunes_on_stop(self):
        self.pretend_devices([PHONE, EMU, OTHER])
        self.devices.side_effect = [[PHONE, EMU], [PHONE, EMU, OTHER], [PHONE, EMU, OTHER]]
        with patch.object(subprocess, "Popen") as popen:
            proc = popen.return_value
            proc.pid = os.getpid()
            proc.poll.return_value = None
            result = manager.start(TC, fresh=True, gpu="guest", headless=True)
            self.assertFalse(result["reused"])
            self.assertEqual(result["serial"], "emulator-5556")
            self.assertTrue(popen.call_args.kwargs["start_new_session"])
            cmd = popen.call_args.args[0]
            self.assertIn("-no-window", cmd)
            self.assertIn("-read-only", cmd)
            self.assertEqual(cmd[cmd.index("-port") + 1], "5556")
            self.assertTrue((self.root / "emulator-Test.log").is_file())
        sessions = manager.load_sessions()
        self.assertEqual(list(sessions), ["emulator-5556"])
        self.assertEqual(set(sessions["emulator-5556"]), {"serial", "avd", "pid", "started_at"})
        self.assertEqual(manager.stop(TC), ["emulator-5556"])
        self.adb.assert_called_with(TC, "emulator-5556", "emu", "kill")
        self.assertEqual(manager.load_sessions(), {})

    def test_boot_property_and_animation_are_both_required(self):
        for complete, anim, expected in [("1", "running", False), ("0", "", False),
                                         ("1", "", True), ("1", "stopped", True)]:
            with patch.object(manager, "adb_text", side_effect=[complete, anim]):
                self.assertEqual(manager._booted(TC, "emulator-5554"), expected)

    def test_start_failure_terminates_only_new_child(self):
        self.pretend_devices([PHONE])
        self.devices.side_effect = [[PHONE], [PHONE, EMU]]
        with patch.object(subprocess, "Popen") as popen, \
                patch.object(manager, "_prepare", side_effect=RuntimeError("boot timeout")):
            popen.return_value.poll.return_value = None
            with self.assertRaisesRegex(RuntimeError, "boot timeout"):
                manager.start(TC, port=5554)
            popen.return_value.terminate.assert_called_once()
        self.assertFalse(self.sessions.exists())

    def test_managed_cleanup_skips_reassigned_serial(self):
        self.pretend_devices([EMU])
        self.record(avd="Old")
        self.assertEqual(manager.stop(TC), [])
        self.assertEqual(manager.load_sessions(), {})
        self.adb.assert_called_once_with(TC, "emulator-5554", "emu", "avd", "name", timeout=5)

    def test_missing_live_session_is_retained_for_retry(self):
        self.pretend_devices([])
        self.record()
        with self.assertRaisesRegex(RuntimeError, "retry"):
            manager.stop(TC)
        self.assertIn("emulator-5554", manager.load_sessions())
        self.adb.assert_not_called()

    def test_stop_all_does_not_prune_failed_kills(self):
        self.pretend_devices([EMU, OTHER, PHONE])
        self.record()
        self.record("emulator-5556")
        self.adb.side_effect = ["Test\nOK", RuntimeError("busy"), "Test\nOK", "OK"]
        with self.assertRaisesRegex(RuntimeError, "busy"):
            manager.stop(TC)
        self.assertEqual(list(manager.load_sessions()), ["emulator-5554"])

    def test_automatic_cleanup_requires_original_pid(self):
        self.pretend_devices([EMU])
        self.record()
        self.assertEqual(manager.stop(TC, "emulator-5554", expected_pid=os.getpid() + 1), [])
        self.assertIn("emulator-5554", manager.load_sessions())
        self.adb.assert_not_called()

    def test_explicit_emulator_can_be_stopped_without_session(self):
        self.pretend_devices([EMU])
        self.assertEqual(manager.stop(TC, "emulator-5554"), ["emulator-5554"])
        self.adb.assert_called_once_with(TC, "emulator-5554", "emu", "kill")

    def test_status_does_not_query_phones(self):
        self.pretend_devices([PHONE, EMU, device("emulator-5556", "offline")])
        self.record()
        with patch.object(manager, "detect_device_abi", return_value="x86_64"), \
                redirect_stdout(StringIO()) as output, redirect_stderr(StringIO()):
            dispatch(TC, ["emulator", "status", "--json"], record=False)
        data = json.loads(output.getvalue())
        self.assertEqual(data["avds"], ["Test", "Second"])
        self.assertEqual(data["emulators"], [dict(serial="emulator-5554", avd="Test", abi="x86_64",
                                                   boot_completed=True, night_mode="yes", managed_by_zb=True)])
        self.assertTrue(data["physical_devices"][0]["read_only"])
        self.assertFalse(data["physical_devices"][0]["managed_by_zb"])

    def test_screenshot_validates_before_write(self):
        path = self.root / "shots/sample.png"
        with patch.object(subprocess, "run", return_value=subprocess.CompletedProcess([], 0, png())) as run:
            result = manager.capture_screenshot(TC, "emulator-5554", path)
            self.assertEqual(run.call_args.args[0][-3:], ["exec-out", "screencap", "-p"])
            self.assertEqual(path.read_bytes(), png())
            self.assertEqual((result["width"], result["height"], result["bytes"]), (2, 3, len(png())))
            self.assertEqual(result["sha256"], hashlib.sha256(png()).hexdigest())
            for corrupt in (b"junk", png()[:22], png(0), png()[:-4], png().replace(b"IHDR", b"IDAT")):
                run.return_value.stdout = corrupt
                with self.assertRaises(ValueError):
                    manager.capture_screenshot(TC, "emulator-5554", path)
                self.assertEqual(path.read_bytes(), png())


class FlutterShotTests(DeviceTests):
    @unittest.skipUnless(os.name == "posix", "requires executable script fixtures")
    def test_cli_json_with_real_subprocesses(self):
        adb = self.root / "platform-tools/adb"
        flutter = self.root / "bin/flutter"
        for command in (adb, flutter):
            command.parent.mkdir()
        adb.write_text(f"""#!{sys.executable}
import sys
args = sys.argv[1:]
if args[0] == 'devices':
    print('List of devices attached', 'phone device', 'emulator-5554 device', sep=chr(10))
else:
    assert args[:2] == ['-s', 'emulator-5554']
    if args[2] == 'exec-out':
        sys.stdout.buffer.write({png()!r})
    elif args[3] == 'getprop':
        print('x86_64')
    else:
        assert args[2:] == ['shell', 'cmd', 'uimode', 'night', 'no']
""")
        flutter.write_text(f"""#!{sys.executable}
import os, sys
assert os.environ['ZERO_ANDROID_DEBUG_ABI'] == 'x86_64'
assert sys.argv[1:] == ['--no-version-check', 'test', 'scene.dart', '-d', 'emulator-5554', '--no-pub']
print('SHOT_READY:first')
print('SHOT_READY:second', file=sys.stderr)
""")
        for command in (adb, flutter):
            command.chmod(0o700)
        env = dict(os.environ, ZERO_ANDROID_HOME=str(self.root), ZERO_FLUTTER_ROOT=str(self.root),
                   TMPDIR=str(self.root))
        result = subprocess.run(
            ["./zb", "flutter-shot", "scene.dart", "--json", "--no-pub", "--out-dir", str(self.root)],
            cwd=Path(__file__).resolve().parents[3], env=env, capture_output=True, text=True, timeout=10,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        manifest = json.loads(result.stdout)
        self.assertEqual(manifest, json.loads((self.root / "manifest.json").read_text()))
        self.assertIn("SHOT_READY:second", result.stderr)
        self.assertEqual({s["name"] for s in manifest["shots"]}, {"first", "second"})
        self.assertEqual((self.root / "first.png").read_bytes(), png())

    def test_real_stream_captures_markers_from_both_pipes(self):
        script = ("import sys; print('SHOT_READY:one_2.3-a', flush=True); "
                  "print('log SHOT_READY:two SHOT_READY:three', file=sys.stderr)")
        names = []
        with redirect_stderr(StringIO()) as logs, redirect_stdout(StringIO()) as out:
            code = flutter_shot.stream_test([sys.executable, "-c", script], dict(os.environ),
                                            5, True, names.append)
        self.assertEqual(code, 0)
        self.assertEqual(names, ["one_2.3-a", "two", "three"])
        self.assertIn("log SHOT_READY:two", logs.getvalue())
        self.assertEqual(out.getvalue(), "")

    def test_silent_process_times_out(self):
        with self.assertRaises(subprocess.TimeoutExpired):
            flutter_shot.stream_test([sys.executable, "-c", "import time; time.sleep(10)"],
                                     dict(os.environ), 0.1, True, self.fail)

    def run_shot(self, *options, code=0, image=None, marker=True):
        def stream(command, env, timeout, json_mode, capture):
            self.assertEqual(env["ZERO_ANDROID_DEBUG_ABI"], "x86_64")
            if marker:
                capture("library_empty")
            return code

        self.run_stream = self.patch(flutter_shot, "stream_test", Mock(side_effect=stream))
        self.patch(flutter_shot, "detect_device_abi", Mock(return_value="x86_64"))
        result = subprocess.CompletedProcess([], 0, png() if image is None else image)
        self.patch(subprocess, "run", Mock(return_value=result))
        self.theme = self.patch(manager, "set_theme", Mock())
        self.start = self.patch(manager, "start", Mock(return_value=dict(serial="emulator-5556", reused=False, pid=12)))
        self.stop = self.patch(manager, "stop", Mock())
        argv = ["flutter-shot", "integration_test/sample.dart", "--out-dir", str(self.root), "--json", *options]
        exit_code = 0
        with redirect_stdout(StringIO()) as output, redirect_stderr(StringIO()):
            try:
                dispatch(TC, argv, record=False)
            except SystemExit as exc:
                exit_code = exc.code
        manifest = json.loads(output.getvalue())
        self.assertEqual(manifest, json.loads((self.root / "manifest.json").read_text()))
        self.assertEqual(manifest["exit_code"], exit_code)
        self.assertEqual(manifest["ok"], exit_code == 0)
        return manifest

    def test_both_themes_and_manifest(self):
        self.pretend_devices([PHONE, EMU])
        result = self.run_shot("--theme", "both", "--no-pub", "--dart-define", "A=1", "--dart-define=B=2")
        self.start.assert_not_called()
        self.stop.assert_not_called()
        self.assertTrue(result["ok"] and result["reused_emulator"])
        self.assertEqual(result["serial"], "emulator-5554")
        self.assertEqual(result["themes"], ["light", "dark"])
        self.assertEqual(result["abi"], "x86_64")
        self.assertEqual(result["errors"], [])
        self.assertEqual(len(result["shots"]), 2)
        self.assertEqual(self.run_stream.call_args.args[0],
                         ["flutter", "--no-version-check", "test", "integration_test/sample.dart",
                          "-d", "emulator-5554", "--no-pub", "--dart-define=A=1", "--dart-define=B=2"])
        for theme, shot in zip(result["themes"], result["shots"]):
            self.theme.assert_any_call(TC, "emulator-5554", theme)
            self.assertEqual(shot["theme"], theme)
            self.assertEqual(shot["name"], "library_empty")
            self.assertEqual(Path(shot["path"]), self.root / f"{theme}-library_empty.png")
            self.assertEqual(shot["sha256"], hashlib.sha256(png()).hexdigest())
            self.assertTrue(shot["captured_at"])

    def test_explicit_serial_never_stopped(self):
        result = self.run_shot("--serial", "usb-phone")
        self.assertTrue(result["reused_emulator"])
        self.start.assert_not_called()
        self.stop.assert_not_called()

    def test_physical_only_starts_emulator_and_stops_it_after_test_failure(self):
        self.pretend_devices([PHONE, device("emulator-5554", "offline")])
        result = self.run_shot("--headless", "--avd", "Test", code=3)
        self.assertFalse(result["reused_emulator"])
        self.assertEqual(result["exit_code"], 3)
        self.start.assert_called_once_with(TC, avd="Test", gpu="auto", headless=True, timeout=180)
        self.stop.assert_called_once_with(TC, "emulator-5556", expected_pid=12)

    def test_keep_emulator_and_missing_markers(self):
        self.pretend_devices([])
        result = self.run_shot("--keep-emulator", marker=False)
        self.assertFalse(result["ok"])
        self.assertIn("no screenshots", result["errors"][0])
        self.stop.assert_not_called()

    def test_invalid_png_is_a_failure_and_cleanup_still_runs(self):
        self.pretend_devices([])
        result = self.run_shot(image=b"invalid screenshot")
        self.assertFalse(result["ok"])
        self.assertIn("Invalid PNG", result["errors"][0])
        self.assertFalse((self.root / "library_empty.png").exists())
        self.stop.assert_called_once_with(TC, "emulator-5556", expected_pid=12)


if __name__ == "__main__":
    unittest.main()
