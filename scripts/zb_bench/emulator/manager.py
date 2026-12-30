"""Manage local Android emulators and capture device screenshots."""
from __future__ import annotations

from argparse import Namespace
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import struct
import subprocess
import sys
import tempfile
import time
from typing import TypedDict

from ..core.config import EMULATOR_SESSION_FILE, STATE_DIR, Toolchain
from ..launcher.android import Device, adb_text, detect_device_abi, list_adb_devices


class Session(TypedDict):
    serial: str
    avd: str
    pid: int
    started_at: str


def timestamp() -> str:
    return datetime.now().strftime("%Y%m%d-%H%M%S-%f")


def detect_gpu_mode(gpu: str = "auto") -> str:
    if gpu != "auto" or not sys.platform.startswith("linux"):
        return gpu
    nodes = Path("/dev/dri").glob("renderD*")
    return "host" if any(os.access(p, os.R_OK | os.W_OK) for p in nodes) else "guest"


def list_avds(tc: Toolchain) -> list[str]:
    try:
        result = subprocess.run(
            [tc["emulator_bin"], "-list-avds"], capture_output=True, text=True,
            env=tc["env"], timeout=10,
        )
    except (OSError, subprocess.TimeoutExpired):
        return []
    if result.returncode:
        return []
    return [line.strip() for line in result.stdout.splitlines() if line.strip()]


def online_devices(tc: Toolchain) -> list[Device]:
    return [d for d in list_adb_devices(tc) if d["state"] == "device"]


def avd_name(tc: Toolchain, serial: str) -> str:
    result = adb_text(tc, serial, "emu", "avd", "name", timeout=5)
    if not result:
        raise RuntimeError(f"Cannot identify AVD for {serial}")
    return result.splitlines()[0].strip()


def find_emulator(tc: Toolchain, avd: str | None = None) -> str | None:
    for device in online_devices(tc):
        if device["is_emulator"]:
            serial = device["serial"]
            if not avd or avd_name(tc, serial) == avd:
                return serial
    return None


def load_sessions() -> dict[str, Session]:
    try:
        sessions = json.loads(EMULATOR_SESSION_FILE.read_text(encoding="utf-8"))
    except FileNotFoundError:
        return {}
    except ValueError as exc:
        raise RuntimeError(f"Invalid session file: {EMULATOR_SESSION_FILE}") from exc
    if not isinstance(sessions, dict) or any(
        not isinstance(entry, dict) or entry.get("serial") != serial
        or not isinstance(entry.get("avd"), str) or not isinstance(entry.get("pid"), int)
        for serial, entry in sessions.items()
    ):
        raise RuntimeError(f"Invalid session file: {EMULATOR_SESSION_FILE}")
    return sessions


def _update_session(session: Session, *, remove: bool = False) -> None:
    serial = session["serial"]
    path = EMULATOR_SESSION_FILE
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.with_suffix(".lock").open("a") as lock:
        if os.name == "posix":
            import fcntl
            fcntl.flock(lock, fcntl.LOCK_EX)
        sessions = load_sessions()
        if remove:
            if sessions.get(serial) != session:
                return
            del sessions[serial]
        else:
            sessions[serial] = session
        with tempfile.NamedTemporaryFile("w", dir=path.parent, delete=False, encoding="utf-8") as f:
            json.dump(sessions, f, indent=2)
        os.replace(f.name, path)


def _pid_alive(pid: int) -> bool:
    if not 0 < pid < 2**31:
        return False
    if os.name == "posix":
        try:
            os.kill(pid, 0)  # Probe liveness in case ADB has recycled the port.
        except OSError:
            return False
    return True


def _managed(session: Session | None, serial: str, avd: str) -> bool:
    return bool(session and session["serial"] == serial and session["avd"] == avd
                and _pid_alive(session["pid"]))


def _booted(tc: Toolchain, serial: str) -> bool:
    if adb_text(tc, serial, "shell", "getprop", "sys.boot_completed") != "1":
        return False
    return adb_text(tc, serial, "shell", "getprop", "init.svc.bootanim") in ("", "stopped")


def status(tc: Toolchain) -> dict:
    sessions = load_sessions()
    physical = []
    emulators = []
    for device in online_devices(tc):
        if not device["is_emulator"]:
            physical.append({**device, "managed_by_zb": False, "read_only": True})
            continue
        serial = device["serial"]
        info = dict(serial=serial, avd=None, abi=None, boot_completed=False,
                    night_mode=None, managed_by_zb=False)
        try:
            info["avd"] = avd_name(tc, serial)
            info["managed_by_zb"] = _managed(sessions.get(serial), serial, info["avd"])
            info["abi"] = detect_device_abi(tc, serial)
            info["boot_completed"] = _booted(tc, serial)
            night = adb_text(tc, serial, "shell", "cmd", "uimode", "night")
            info["night_mode"] = night.partition(":")[-1].strip()
        except (RuntimeError, OSError, subprocess.TimeoutExpired) as exc:
            info["error"] = str(exc)
        emulators.append(info)
    return {"avds": list_avds(tc), "emulators": emulators, "physical_devices": physical}


def reverse_pair(spec: str) -> tuple[str, str]:
    parts = re.split(r"\s+|:(?=[a-z]+:)", spec.strip(), maxsplit=1)
    if len(parts) != 2 or not all(re.fullmatch(r"[a-z]+:[^\s]+", p) for p in parts):
        raise RuntimeError(f"Invalid --reverse {spec!r}, expected tcp:19793:tcp:19793")
    return parts[0], parts[1]


def _prepare(tc: Toolchain, serial: str, deadline: float, rules: list[tuple[str, str]]) -> None:
    while time.monotonic() < deadline:
        try:
            if _booted(tc, serial):
                break
        except (RuntimeError, subprocess.TimeoutExpired):
            pass  # adbd can restart during boot.
        time.sleep(0.5)
    else:
        raise RuntimeError(f"Timed out waiting for {serial} to boot")
    adb_text(tc, serial, "shell", "input", "keyevent", "KEYCODE_WAKEUP")
    adb_text(tc, serial, "shell", "wm", "dismiss-keyguard")
    for remote, local in rules:
        adb_text(tc, serial, "reverse", remote, local)


def _wait_for_serial(tc: Toolchain, avd: str, port: int,
                     proc: subprocess.Popen, deadline: float, log: Path) -> str:
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            raise RuntimeError(f"Emulator exited ({proc.returncode}), see {log}")
        for device in online_devices(tc):
            serial = device["serial"]
            if serial != f"emulator-{port}":
                continue
            try:
                if avd_name(tc, serial) == avd:
                    return serial
            except (RuntimeError, subprocess.TimeoutExpired):
                continue
        time.sleep(0.5)
    raise RuntimeError(f"Timed out waiting for AVD {avd}, see {log}")


def start(tc: Toolchain, *, avd: str | None = None, gpu: str = "auto", headless: bool = False,
          port: int | None = None, reverse: list[str] | None = None, timeout: int = 180,
          fresh: bool = False) -> dict:
    rules = [reverse_pair(spec) for spec in reverse or []]
    if port is not None and (not 0 < port < 65535 or port % 2):
        raise RuntimeError("--port must be an even port between 2 and 65534")
    if not avd:
        avds = list_avds(tc)
        if not avds:
            raise RuntimeError("No Android virtual devices found")
        avd = avds[0]
    if not re.fullmatch(r"[A-Za-z0-9_.-]+", avd):
        raise RuntimeError(f"Invalid AVD name: {avd}")
    deadline = time.monotonic() + timeout
    devices = list_adb_devices(tc, strict=True)
    before = {d["serial"] for d in devices if d["is_emulator"]}
    matching = False
    for device in devices:
        if device["is_emulator"] and device["state"] == "device":
            serial = device["serial"]
            if avd_name(tc, serial) == avd:
                if not fresh:
                    _prepare(tc, serial, deadline, rules)
                    return {"serial": serial, "avd": avd, "reused": True}
                matching = True
    # Pin the serial before spawning so another concurrent AVD cannot be adopted.
    if port is None:
        port = next((p for p in range(5554, 5684, 2) if f"emulator-{p}" not in before), None)
        if port is None:
            raise RuntimeError("No free emulator ports")
    if f"emulator-{port}" in before:
        raise RuntimeError(f"Emulator port {port} already in use")
    gpu = detect_gpu_mode(gpu)
    cmd = [tc["emulator_bin"], "-avd", avd, "-gpu", gpu, "-port", str(port)]
    if headless:
        cmd.append("-no-window")
    if matching:
        cmd.append("-read-only")
    STATE_DIR.mkdir(parents=True, exist_ok=True)
    log = STATE_DIR / f"emulator-{avd}.log"
    started_at = datetime.now(timezone.utc).isoformat()
    with log.open("ab") as output:
        proc = subprocess.Popen(cmd, env=tc["env"], stdin=subprocess.DEVNULL, stdout=output,
                                stderr=subprocess.STDOUT, start_new_session=True)
    try:
        serial = _wait_for_serial(tc, avd, port, proc, deadline, log)
        _prepare(tc, serial, deadline, rules)
        if proc.poll() is not None:
            raise RuntimeError(f"Emulator exited during boot, see {log}")
        session = Session(serial=serial, avd=avd, pid=proc.pid, started_at=started_at)
        _update_session(session)
        return {**session, "gpu": gpu, "log": str(log), "reused": False}
    except BaseException:
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
        raise


def stop(tc: Toolchain, serial: str | None = None, *, expected_pid: int | None = None) -> list[str]:
    """Explicit targets may be unmanaged. Automatic cleanup must still own the session."""
    if serial is not None and not serial.startswith("emulator-"):
        raise RuntimeError(f"Refusing to stop physical device: {serial}")
    sessions = load_sessions()
    targets = [serial] if serial is not None else list(sessions)
    if not targets:
        return []
    managed_only = serial is None or expected_pid is not None
    if managed_only:
        devices = {d["serial"] for d in list_adb_devices(tc, strict=True)}
    stopped = []
    errors = []
    for target in targets:
        if not target.startswith("emulator-"):
            continue
        session = sessions.get(target)
        try:
            if managed_only:
                if not session or (expected_pid is not None and session["pid"] != expected_pid):
                    continue
                if target not in devices and _pid_alive(session["pid"]):
                    raise RuntimeError("Emulator still running but missing from adb devices, retry stop")
                if target not in devices or not _managed(session, target, avd_name(tc, target)):
                    _update_session(session, remove=True)
                    continue
            adb_text(tc, target, "emu", "kill")
            stopped.append(target)
            if session:
                _update_session(session, remove=True)
        except (RuntimeError, OSError, subprocess.TimeoutExpired) as exc:
            errors.append(f"{target}: {exc}")
    if errors:
        raise RuntimeError("\n".join(errors))
    return stopped


def set_theme(tc: Toolchain, serial: str, theme: str) -> None:
    adb_text(tc, serial, "shell", "cmd", "uimode", "night", "yes" if theme == "dark" else "no")


def png_dimensions(data: bytes) -> tuple[int, int]:
    if not data.startswith(b"\x89PNG\r\n\x1a\n"):
        raise ValueError("Invalid PNG signature")
    if len(data) < 33 or data[8:16] != b"\x00\x00\x00\rIHDR":
        raise ValueError("Invalid PNG IHDR")
    width, height = struct.unpack_from(">II", data, 16)
    if not (0 < width < 2**31 and 0 < height < 2**31):
        raise ValueError("Invalid PNG dimensions")
    if not data.endswith(b"\x00\x00\x00\x00IEND\xaeB\x60\x82"):
        raise ValueError("Truncated PNG")
    return width, height


def capture_screenshot(tc: Toolchain, serial: str, out: Path) -> dict:
    result = subprocess.run(
        [tc["adb_bin"], "-s", serial, "exec-out", "screencap", "-p"],
        env=tc["env"], capture_output=True, timeout=30,
    )
    if result.returncode:
        raise RuntimeError(f"screencap failed: {result.stderr.decode(errors='replace').strip()}")
    data = result.stdout
    width, height = png_dimensions(data)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_bytes(data)
    return {
        "path": str(out), "bytes": len(data), "width": width, "height": height,
        "sha256": hashlib.sha256(data).hexdigest(), "captured_at": datetime.now(timezone.utc).isoformat(),
    }


def cmd_emulator(tc: Toolchain, args: Namespace) -> None:
    if args.action == "list":
        result = {"avds": list_avds(tc), "devices": online_devices(tc)}
    elif args.action == "status":
        result = status(tc)
    elif args.action == "start":
        result = start(tc, avd=args.avd, gpu=args.gpu, headless=args.headless, port=args.port,
                       reverse=args.reverse, timeout=args.timeout, fresh=args.fresh)
    elif args.action == "stop":
        result = {"stopped": stop(tc, args.serial)}
    else:
        serial = args.serial or find_emulator(tc)
        if not serial:
            raise RuntimeError("No online emulator, specify --serial or run ./zb emulator start")
        if args.action == "theme":
            set_theme(tc, serial, args.theme)
            result = {"serial": serial, "theme": args.theme}
        else:
            out = args.out or STATE_DIR / "shots" / f"shot-{timestamp()}.png"
            result = {"serial": serial, **capture_screenshot(tc, serial, out)}

    if args.json:
        print(json.dumps(result, ensure_ascii=False, indent=2))
    elif args.action in ("list", "status"):
        print("AVDs: " + (", ".join(result["avds"]) or "(none)"))
        for d in result.get("devices", []):
            kind = "emulator" if d["is_emulator"] else "physical"
            print(f"[{kind}] {d['serial']} {d['model']}")
        for d in result.get("emulators", []):
            print("[emulator]", " ".join(f"{k}={v}" for k, v in d.items()))
        for d in result.get("physical_devices", []):
            print(f"[physical] {d['serial']} {d['model']} (read-only, unmanaged)")
    else:
        print(" ".join(f"{k}={v}" for k, v in result.items()))
