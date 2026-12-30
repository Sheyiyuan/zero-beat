"""Run Flutter integration tests and capture frames as the test announces them."""
from __future__ import annotations

from argparse import Namespace
import json
import os
from pathlib import Path
from queue import Empty, Queue
import re
import signal
import subprocess
import sys
from threading import Thread
import time
from typing import Callable

from ..core.config import APP_DIR, STATE_DIR, Toolchain
from ..core.redact import redact_value
from ..launcher.android import detect_device_abi, pub_is_fresh
from . import manager

SHOT_READY = re.compile(r"SHOT_READY:([A-Za-z0-9._-]+)")
FAILURES = (RuntimeError, ValueError, OSError, subprocess.SubprocessError)


def _terminate(proc: subprocess.Popen) -> None:
    if os.name == "posix":
        try:
            os.killpg(proc.pid, signal.SIGTERM)
        except ProcessLookupError:
            return
    else:
        proc.terminate()
    try:
        proc.wait(timeout=5)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait()


def stream_test(command: list[str], env: dict[str, str], timeout: int,
                json_mode: bool, on_ready: Callable[[str], None]) -> int:
    """Read both streams together. Bound the wait even when Flutter goes silent."""
    deadline = time.monotonic() + timeout
    lines: Queue[str | None] = Queue()
    proc = subprocess.Popen(
        command, cwd=APP_DIR, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
        text=True, errors="replace", bufsize=1, start_new_session=True,
    )

    def read_output() -> None:
        try:
            with proc.stdout as stream:
                for line in stream:
                    lines.put(line)
        finally:
            lines.put(None)

    Thread(target=read_output, daemon=True).start()
    try:
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise subprocess.TimeoutExpired(command, timeout)
            try:
                line = lines.get(timeout=remaining)
            except Empty:
                raise subprocess.TimeoutExpired(command, timeout) from None
            if line is None:
                return proc.wait(timeout=remaining)
            print(line, end="", file=sys.stderr if json_mode else sys.stdout, flush=True)
            for name in SHOT_READY.findall(line):
                on_ready(name)
    finally:
        if proc.poll() is None:
            _terminate(proc)


def run_flutter_shot(tc: Toolchain, *, test_file: str, out_dir: Path, theme="light",
                     serial=None, avd=None, gpu="auto", headless=False, timeout=180,
                     keep_emulator=False, no_pub=False, dart_define=(), json_mode=True) -> dict:
    """Capture a run and return its manifest, including failures and cleanup errors."""
    started = time.monotonic()
    out_dir.mkdir(parents=True, exist_ok=True)
    themes = ["light", "dark"] if theme == "both" else [theme]
    shots = []
    errors = []
    exit_code = 0
    abi = None
    started_here = False
    reused = False
    test_path = Path(test_file)
    if not test_path.is_absolute() and test_path.is_file():
        test_path = test_path.resolve()

    try:
        serial = serial or manager.find_emulator(tc, avd)
        if serial:
            reused = True
        else:
            device = manager.start(tc, avd=avd, gpu=gpu, headless=headless, timeout=timeout)
            serial = device["serial"]
            reused = device["reused"]
            started_here = not reused

        abi = detect_device_abi(tc, serial)
        env = {**tc["env"], "ZERO_ANDROID_DEBUG_ABI": abi}
        command = [tc["flutter_bin"], "--no-version-check", "test", str(test_path), "-d", serial]
        if no_pub or pub_is_fresh():
            command.append("--no-pub")
        command.extend(f"--dart-define={value}" for value in dart_define)

        for theme in themes:
            manager.set_theme(tc, serial, theme)
            prefix = f"{theme}-" if len(themes) > 1 else ""
            count = len(shots)

            def capture(name: str) -> None:
                path = out_dir / f"{prefix}{name}.png"
                try:
                    shot = manager.capture_screenshot(tc, serial, path)
                    shots.append({"name": name, "theme": theme, **shot})
                except FAILURES as exc:
                    errors.append(f"{theme}/{name}: {exc}")

            code = stream_test(command, env, timeout, json_mode, capture)
            if code:
                errors.append(f"{theme}: Flutter test exited with code {code}")
                exit_code = exit_code or code
            if len(shots) == count:
                errors.append(f"{theme}: no screenshots captured")
    except KeyboardInterrupt:
        errors.append("Interrupted")
        exit_code = 130
    except FAILURES as exc:
        errors.append(str(exc))
    finally:
        if started_here and not keep_emulator:
            try:
                manager.stop(tc, serial, expected_pid=device["pid"])
            except FAILURES as exc:
                errors.append(f"Emulator cleanup: {exc}")

    manifest = {
        "ok": not errors, "test_file": test_file, "serial": serial, "abi": abi,
        "reused_emulator": reused, "themes": themes, "shots": shots,
        "exit_code": exit_code or int(bool(errors)),
        "duration_sec": round(time.monotonic() - started, 3), "errors": redact_value(errors),
    }
    path = out_dir / "manifest.json"
    content = json.dumps(manifest, indent=2, ensure_ascii=False)
    path.write_text(content + "\n", encoding="utf-8")
    return manifest


def cmd_flutter_shot(tc: Toolchain, args: Namespace) -> None:
    out_dir = args.out_dir or STATE_DIR / "flutter-shots" / manager.timestamp()
    manifest = run_flutter_shot(
        tc, test_file=args.test_file, out_dir=out_dir, serial=args.serial, theme=args.theme,
        avd=args.avd, gpu=args.gpu, headless=args.headless, timeout=args.timeout,
        keep_emulator=args.keep_emulator, no_pub=args.no_pub, dart_define=args.dart_define,
        json_mode=args.json,
    )
    if args.json:
        print(json.dumps(manifest, indent=2, ensure_ascii=False))
    else:
        status = "OK" if manifest["ok"] else "FAILED"
        print(f"{status}: {len(manifest['shots'])} screenshots, {out_dir / 'manifest.json'}")
        for error in manifest["errors"]:
            print(error, file=sys.stderr)
    if not manifest["ok"]:
        raise SystemExit(manifest["exit_code"])
