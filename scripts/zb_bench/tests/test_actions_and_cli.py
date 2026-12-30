"""Launcher contract from menu selection to native build commands."""
from contextlib import redirect_stderr, redirect_stdout
from io import StringIO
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
from zb_bench.core import config
from zb_bench.core.actions import ACTIONS, ActionSpec
from zb_bench.launcher import android


class CommandTests(unittest.TestCase):
    def test_registry_help_menu_and_dispatch(self):
        self.assertEqual(set(ACTIONS), {
            "last", "status", "daemon", "tui", "check", "debug", "apk", "emulator", "flutter-shot",
            "proxy", "media", "bench", "snapshot", "timeline",
        })
        calls = []
        extra = ActionSpec("example", "[options]", "Registry test", lambda tc, a: calls.append(a.command),
                           (("Try example", ()),))
        with patch.dict(ACTIONS, example=extra), redirect_stdout(StringIO()) as output:
            main.print_help()
            self.assertIn("./zb example [options]", output.getvalue())
            for spec in ACTIONS.values():
                self.assertIn(spec.summary, output.getvalue())
                self.assertTrue(callable(spec.handler))
            items = main.menu_items()
            self.assertEqual(items[-1], ("Try example", ["example"]))
            for _, argv in items:
                self.assertEqual(parse_args(argv).command, argv[0])
            with patch.object(main, "save_last_action") as save:
                main.dispatch({}, ["example"])
                save.assert_called_once_with(["example"])
            self.assertEqual(calls, ["example"])
            self.assertIn("==> ./zb example", output.getvalue())

    def test_menu_preserves_shortcuts(self):
        items = main.menu_items()
        self.assertEqual(items[0][1], ["tui", "--rebuild"])
        self.assertEqual(items[10][1], ["check"])
        self.assertIn("flutter-shot", {args[0] for _, args in items})
        self.assertIn("emulator", {args[0] for _, args in items})

    def test_last_replays_without_recording(self):
        with tempfile.TemporaryDirectory() as tmp, redirect_stdout(StringIO()) as output:
            root = Path(tmp)
            with patch.multiple(config, STATE_DIR=root, LAST_ACTION_FILE=root / "last.json"), \
                    patch.object(main, "save_last_action") as save, \
                    patch.object(android, "run_cmd") as run:
                config.save_last_action(["debug", "a11y", "--serial", "phone", "--all"])
                run.return_value = 0
                with patch.object(android.subprocess, "run", return_value=subprocess.CompletedProcess([], 0, "")):
                    main.dispatch({"adb_bin": "adb", "env": {}}, ["last"])
                save.assert_not_called()
                self.assertIn("==> ./zb debug a11y --serial phone --all", output.getvalue())
                self.assertFalse(ACTIONS["status"].record_last)
                self.assertFalse(ACTIONS["last"].record_last)

    def test_desktop_options(self):
        self.assertTrue(parse_args(["status", "--isolated"]).isolated)
        self.assertEqual(parse_args(["check"]).command, "check")
        self.assertIsNone(parse_args(["daemon"]).action)
        for name in ("start", "stop", "restart", "status", "logs"):
            for flag in ("--fg", "--foreground"):
                args = parse_args(["daemon", name, "--isolated", "--rebuild", flag])
                self.assertEqual(args.action, name)
                self.assertTrue(args.isolated and args.rebuild and args.foreground)
        args = parse_args(["tui", "--isolated", "--rebuild", "--daemon"])
        self.assertTrue(args.with_daemon and args.isolated and args.rebuild)

    def test_android_options(self):
        self.assertIsNone(parse_args(["apk"]).variant)
        self.assertIsNone(parse_args(["debug"]).action)
        for flag in ("--fast", "--skip-native"):
            options = [flag, "--force-semantics", "--no-pub", "--offline", "--rebuild-native",
                       "--serial", "emulator-5554", "--abi", "x86_64"]
            args = parse_args(["apk", "debug", "--install", "--launch", *options])
            self.assertTrue(args.install and args.launch and args.force_semantics)
            self.assertTrue(args.fast and args.offline and args.no_pub and args.rebuild_native)
            self.assertEqual(args.abi, "x86_64")
            self.assertEqual(args.serial, "emulator-5554")
            for name in ("run", "logcat", "a11y"):
                args = parse_args(["debug", name, "--all", "--mode", "release", *options])
                self.assertEqual(args.action, name)
                self.assertEqual(args.mode, "release")
                self.assertTrue(args.all and args.fast and args.no_pub and args.force_semantics)
        self.assertTrue(parse_args(["apk", "--mode", "release", "--install-only"]).install_only)

    def test_emulator_options(self):
        for name in ("list", "status"):
            self.assertTrue(parse_args(["emulator", name, "--json"]).json)
        args = parse_args(["emulator", "start"])
        self.assertEqual((args.gpu, args.timeout, args.fresh), ("auto", 180, False))
        args = parse_args(["emulator", "start", "--avd", "Test", "--gpu", "swiftshader_indirect",
                           "--no-window", "--port", "5560", "--fresh", "--timeout", "25",
                           "--reverse", "tcp:2:tcp:3", "--reverse", "tcp:4", "tcp:5", "--json"])
        self.assertEqual(args.reverse, ["tcp:2:tcp:3", "tcp:4 tcp:5"])
        self.assertEqual((args.port, args.timeout, args.avd), (5560, 25, "Test"))
        self.assertTrue(args.headless and args.json and args.fresh)
        self.assertTrue(parse_args(["emulator", "stop", "--all"]).all)
        self.assertEqual(parse_args(["emulator", "theme", "dark"]).theme, "dark")
        args = parse_args(["emulator", "shot", "--serial", "id", "--out", "a.png", "--json"])
        self.assertEqual((args.serial, args.out, args.json), ("id", Path("a.png"), True))

    def test_flutter_shot_options(self):
        args = parse_args(["flutter-shot", "smoke.dart"])
        self.assertEqual((args.theme, args.gpu, args.dart_define), ("light", "auto", []))
        args = parse_args(["flutter-shot", "smoke.dart", "--theme", "both", "--out-dir", "shots",
                           "--avd", "Test", "--serial", "id", "--headless", "--no-pub", "--json",
                           "--keep-emulator", "--dart-define", "X=1", "--dart-define=Y=a b",
                           "--timeout", "100", "--gpu", "guest"])
        self.assertEqual((args.out_dir, args.theme, args.timeout), (Path("shots"), "both", 100))
        self.assertEqual(args.dart_define, ["X=1", "Y=a b"])
        self.assertTrue(args.headless and args.no_pub and args.json and args.keep_emulator)

    def test_invalid_options_fail_closed(self):
        for cmd in ("emulator start --port 5555", "emulator start --timeout 0",
                    "emulator stop --all --serial emulator-5554", "emulator stop --ser id",
                    "flutter-shot a.dart --dart-define bad", "apk debug --abi x86"):
            with self.subTest(cmd=cmd), redirect_stderr(StringIO()), self.assertRaises(SystemExit):
                parse_args(cmd.split())

    def test_toolchain_uses_sdk_emulator_or_path(self):
        with tempfile.TemporaryDirectory() as tmp, patch.dict(os.environ, ZERO_ANDROID_HOME=tmp):
            self.assertEqual(config.detect_toolchain()["emulator_bin"], "emulator")
            binary = Path(tmp) / "emulator/emulator"
            binary.parent.mkdir()
            binary.touch()
            self.assertEqual(config.detect_toolchain()["emulator_bin"], str(binary))


class AndroidTests(unittest.TestCase):
    tc = {"adb_bin": "adb", "env": {}, "flutter_bin": "flutter", "ndk_home": "/ndk"}

    def test_adb_device_types(self):
        output = ("List of devices attached\nphone device model:Handset\n"
                  "emulator-5554 device model:Virtual\nemulator-5556 offline\n")
        with patch.object(subprocess, "run", return_value=subprocess.CompletedProcess([], 0, output)):
            devices = android.list_adb_devices(self.tc)
            self.assertEqual([d["is_emulator"] for d in devices], [False, True, True])
            self.assertEqual(devices[0]["model"], "Handset")
            with self.assertRaisesRegex(RuntimeError, "--serial"):
                android.resolve_serial(self.tc, None)

    def test_build_abi_precedence_and_release_lock(self):
        with patch.object(android, "adb_text", return_value="x86_64") as adb:
            resolve = android.resolve_build_abi
            self.assertEqual(resolve(self.tc, "debug", None, None), "arm64-v8a")
            self.assertEqual(resolve(self.tc, "debug", "arm64-v8a", "id"), "arm64-v8a")
            self.assertEqual(resolve(self.tc, "debug", "x86_64", None), "x86_64")
            self.assertEqual(resolve(self.tc, "release", None, "id"), "arm64-v8a")
            with self.assertRaisesRegex(RuntimeError, "strictly requires"):
                android.cmd_apk(self.tc, parse_args(["apk", "release", "--abi", "x86_64"]))
            with self.assertRaises(RuntimeError):
                resolve(self.tc, "debug", "x86", None)
            adb.assert_not_called()
            self.assertEqual(resolve(self.tc, "debug", None, "id"), "x86_64")
            adb.assert_called_once_with(self.tc, "id", "shell", "getprop", "ro.product.cpu.abi")
            adb.return_value = "aarch64"
            self.assertEqual(android.detect_device_abi(self.tc, "id"), "arm64-v8a")
            adb.return_value = "unknown"
            with self.assertRaises(RuntimeError):
                android.detect_device_abi(self.tc, "id")

    def test_install_and_launch_resolve_before_build(self):
        for flag in ("--install", "--launch"):
            with patch.object(android, "resolve_serial", return_value="id"), \
                    patch.object(android, "detect_device_abi", return_value="x86_64") as detect, \
                    patch.object(Path, "is_file", return_value=True), \
                    patch.object(android, "run_cmd") as run, redirect_stdout(StringIO()):
                android.cmd_apk(self.tc, parse_args(["apk", flag, "--fast"]))
                detect.assert_called_once_with(self.tc, "id")
                env = run.call_args_list[0].kwargs["env"]
                self.assertEqual((env["ZERO_ANDROID_ABI"], env["ZERO_ANDROID_DEBUG_ABI"]), ("x86_64", "x86_64"))
                self.assertEqual(env["ZERO_SKIP_NATIVE"], "1")
                self.assertEqual(run.call_args_list[1].args[0][1:4], ["-s", "id", "install"])

    def test_install_only_uses_existing_apk_without_native_probes(self):
        with patch.object(android, "detect_device_abi") as detect, \
                patch.object(Path, "is_file", return_value=True), \
                patch.object(android, "run_cmd") as run, redirect_stdout(StringIO()):
            android.cmd_apk(self.tc, parse_args(["apk", "--install-only", "--serial", "id"]))
            detect.assert_not_called()
            self.assertEqual(run.call_count, 1)
            self.assertEqual(run.call_args.args[0][1:4], ["-s", "id", "install"])

    def test_release_install_validates_before_device_selection(self):
        with patch.object(android, "resolve_serial") as resolve:
            with self.assertRaisesRegex(RuntimeError, "strictly requires"):
                android.cmd_apk(self.tc, parse_args(["apk", "release", "--install", "--abi", "x86_64"]))
            resolve.assert_not_called()

    def test_debug_native_and_flutter_environment(self):
        for abi, arch, prefix in (("x86_64", "amd64", "x86_64"), ("arm64-v8a", "arm64", "aarch64")):
            with patch.object(android, "detect_device_abi", return_value=abi), \
                    patch.object(android, "ensure_ffmpeg_source"), patch.object(Path, "is_file", return_value=True), \
                    patch.object(android, "run_cmd") as run, redirect_stdout(StringIO()):
                android.cmd_debug(self.tc, parse_args(["debug", "run", "--serial", "id", "--no-pub"]))
                remux, lib, flutter = run.call_args_list
                self.assertEqual(remux.kwargs["env"]["ZERO_ANDROID_ABI"], abi)
                self.assertTrue(lib.args[0][-1].endswith(f"/{abi}/libzero.so"))
                self.assertEqual(lib.kwargs["env"]["GOARCH"], arch)
                self.assertTrue(lib.kwargs["env"]["CC"].endswith(f"/{prefix}-linux-android24-clang"))
                self.assertEqual(flutter.kwargs["env"]["ZERO_ANDROID_DEBUG_ABI"], abi)
                self.assertEqual(flutter.args[0][-4:], ["run", "-d", "id", "--no-pub"])


if __name__ == "__main__":
    unittest.main()
