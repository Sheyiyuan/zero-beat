"""Tool discovery, environment and shared launcher state."""
from __future__ import annotations

import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
from typing import TypedDict

ROOT = Path(__file__).resolve().parents[3]
MOBILE_DIR = ROOT / "mobile"
APP_DIR = MOBILE_DIR / "app"
BIN_ZERO = ROOT / "bin" / "zero"
ANDROID_RELEASE_APP_ID = "dev.sheyiyuan.zero_beat_gui"
ANDROID_DEBUG_APP_ID = f"{ANDROID_RELEASE_APP_ID}.debug"
ANDROID_MAIN_ACTIVITY = f"{ANDROID_RELEASE_APP_ID}.MainActivity"
UID = os.getuid() if hasattr(os, "getuid") else "user"
STATE_DIR = Path(tempfile.gettempdir()) / f"zero-beat-dev-{UID}"
LAST_ACTION_FILE = STATE_DIR / "last-action.json"
EMULATOR_SESSION_FILE = STATE_DIR / "emulator-sessions.json"
ISOLATED_ROOT = STATE_DIR / "isolated-home"
DEFAULT_CONTROL_PORT = 19790
DEFAULT_PROXY_PORT = 19791
DEFAULT_MEDIA_PORT = 19793


def read_local_properties() -> dict[str, str]:
    props_file = APP_DIR / "android" / "local.properties"
    if not props_file.is_file():
        return {}
    result: dict[str, str] = {}
    for raw in props_file.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        result[k.strip()] = v.strip()
    return result


class Toolchain(TypedDict):
    flutter_root: str
    android_home: str
    ndk_home: str
    java_home: str
    adb_bin: str
    emulator_bin: str
    flutter_bin: str
    dart_bin: str
    env: dict[str, str]


def detect_toolchain() -> Toolchain:
    home = Path.home()
    local_props = read_local_properties()
    bundles = sorted((home / ".local/share").glob("*-android-dev"))

    def first_file(candidates: list[str | Path | None], rel: str) -> str:
        for item in candidates:
            if not item:
                continue
            p = Path(item)
            if (p / rel).is_file():
                return str(p)
        return ""

    def first_dir(candidates: list[str | Path | None]) -> str:
        for item in candidates:
            if not item:
                continue
            p = Path(item)
            if p.is_dir():
                return str(p)
        return ""

    flutter_root = first_file(
        [
            os.environ.get("ZERO_FLUTTER_ROOT"),
            local_props.get("flutter.sdk"),
            home / ".local/share/zero-beat-flutter",
            os.environ.get("FLUTTER_ROOT"),
            home / "develop/flutter",
            *(bundle / "flutter" for bundle in bundles),
        ],
        "bin/flutter",
    )

    android_home = first_dir(
        [
            os.environ.get("ZERO_ANDROID_HOME"),
            os.environ.get("ANDROID_HOME"),
            os.environ.get("ANDROID_SDK_ROOT"),
            local_props.get("sdk.dir"),
            home / "develop/android-sdk",
            *(bundle / "android-sdk" for bundle in bundles),
        ]
    )

    ndk_home = first_dir(
        [
            os.environ.get("ZERO_ANDROID_NDK_HOME"),
            os.environ.get("ANDROID_NDK_HOME"),
            Path(android_home) / "ndk/28.2.13676358" if android_home else None,
        ]
    )
    if not ndk_home and android_home:
        ndk_parent = Path(android_home) / "ndk"
        if ndk_parent.is_dir():
            versions = sorted(p.name for p in ndk_parent.iterdir() if p.is_dir())
            if versions:
                ndk_home = str(ndk_parent / versions[-1])

    java_home = first_file(
        [
            os.environ.get("ZERO_JAVA_HOME"),
            home / "develop/android-studio/jbr",
            *(bundle / "jdk-17" for bundle in bundles),
            os.environ.get("JAVA_HOME"),
        ],
        "bin/java",
    )

    extra_paths = [
        Path(flutter_root) / "bin" if flutter_root else None,
        Path(android_home) / "platform-tools" if android_home else None,
        Path(android_home) / "cmdline-tools/latest/bin" if android_home else None,
        Path(java_home) / "bin" if java_home else None,
    ]
    path_prefix = [str(p) for p in extra_paths if p and p.is_dir()]
    env = dict(os.environ)
    env["PATH"] = ":".join([*path_prefix, env.get("PATH", "")]).strip(":")
    env.setdefault("TMPDIR", "/tmp")

    if flutter_root:
        env["ZERO_FLUTTER_ROOT"] = flutter_root
        env["FLUTTER_ROOT"] = flutter_root
    if android_home:
        env["ZERO_ANDROID_HOME"] = android_home
        env["ANDROID_HOME"] = android_home
        env["ANDROID_SDK_ROOT"] = android_home
    if ndk_home:
        env["ZERO_ANDROID_NDK_HOME"] = ndk_home
        env["ANDROID_NDK_HOME"] = ndk_home
    if java_home:
        env["ZERO_JAVA_HOME"] = java_home
        env["JAVA_HOME"] = java_home

    adb_bin = (
        str(Path(android_home) / "platform-tools/adb")
        if android_home and (Path(android_home) / "platform-tools/adb").is_file()
        else "adb"
    )
    emulator = Path(android_home) / "emulator/emulator"
    flutter_bin = str(Path(flutter_root) / "bin/flutter") if flutter_root else "flutter"
    dart_bin = str(Path(flutter_root) / "bin/dart") if flutter_root else "dart"

    return {
        "flutter_root": flutter_root,
        "android_home": android_home,
        "ndk_home": ndk_home,
        "java_home": java_home,
        "adb_bin": adb_bin,
        "emulator_bin": str(emulator) if android_home and emulator.is_file() else "emulator",
        "flutter_bin": flutter_bin,
        "dart_bin": dart_bin,
        "env": env,
    }


def build_isolated_env(base_env: dict[str, str], isolated: bool) -> dict[str, str]:
    if not isolated:
        return base_env
    env = dict(base_env)
    for key, sub in (
        ("XDG_CONFIG_HOME", "config"),
        ("XDG_DATA_HOME", "data"),
        ("XDG_CACHE_HOME", "cache"),
        ("XDG_RUNTIME_DIR", "runtime"),
    ):
        target = ISOLATED_ROOT / sub
        target.mkdir(parents=True, exist_ok=True)
        env[key] = str(target)
    return env


def run_cmd(
    cmd: list[str],
    *,
    cwd: Path = ROOT,
    env: dict[str, str] | None = None,
    allow_fail: bool = False,
) -> int:
    proc = subprocess.run(cmd, cwd=str(cwd), env=env)
    if proc.returncode != 0 and not allow_fail:
        raise SystemExit(proc.returncode)
    return proc.returncode


def save_last_action(argv: list[str]) -> None:
    STATE_DIR.mkdir(parents=True, exist_ok=True)
    LAST_ACTION_FILE.write_text(
        json.dumps({"argv": argv, "saved_at": time.strftime("%Y-%m-%dT%H:%M:%S")}, indent=2),
        encoding="utf-8",
    )


def load_last_action() -> list[str] | None:
    if not LAST_ACTION_FILE.is_file():
        return None
    try:
        data = json.loads(LAST_ACTION_FILE.read_text(encoding="utf-8"))
        argv = data.get("argv") if isinstance(data, dict) else None
        return argv if isinstance(argv, list) and argv and all(isinstance(a, str) for a in argv) else None
    except (OSError, ValueError):
        return None
