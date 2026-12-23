#!/usr/bin/env python3
"""./zb — zero-beat local dev launcher, APK builder, and device debugger.

Zero external dependencies (Python 3 standard library only).
"""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parent.parent
MOBILE_DIR = ROOT / "mobile"
APP_DIR = MOBILE_DIR / "app"
BIN_ZERO = ROOT / "bin" / "zero"
ANDROID_RELEASE_APP_ID = "dev.sheyiyuan.zero_beat_gui"
ANDROID_DEBUG_APP_ID = f"{ANDROID_RELEASE_APP_ID}.debug"
ANDROID_MAIN_ACTIVITY = f"{ANDROID_RELEASE_APP_ID}.MainActivity"
MEDIA_KIT_ANDROID_AUDIO_VERSION = "v1.1.8"
MEDIA_KIT_ANDROID_AUDIO_JARS = {
    "default-arm64-v8a.jar": "6f4af754ae94da8cbb24655fd66c07ed",
    "default-armeabi-v7a.jar": "d8d1ba181d3d6ecb341e1e8d87506e17",
    "default-x86_64.jar": "43ed7b0e6bdaa1a6ed2c1eee01f5e44a",
    "default-x86.jar": "a2acb148c02d02f0892047f5c6c4f964",
}
UID = os.getuid() if hasattr(os, "getuid") else "user"
STATE_DIR = Path(tempfile.gettempdir()) / f"zero-beat-dev-{UID}"
LAST_ACTION_FILE = STATE_DIR / "last-action.json"
ISOLATED_ROOT = STATE_DIR / "isolated-home"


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


def detect_toolchain() -> dict[str, object]:
    home = Path.home()
    local_props = read_local_properties()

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
            *(b / "flutter" for b in sorted((home / ".local/share").glob("*-android-dev"))),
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
            *(b / "android-sdk" for b in sorted((home / ".local/share").glob("*-android-dev"))),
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
            *(b / "jdk-17" for b in sorted((home / ".local/share").glob("*-android-dev"))),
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
    flutter_bin = str(Path(flutter_root) / "bin/flutter") if flutter_root else "flutter"
    dart_bin = str(Path(flutter_root) / "bin/dart") if flutter_root else "dart"

    return {
        "flutter_root": flutter_root,
        "android_home": android_home,
        "ndk_home": ndk_home,
        "java_home": java_home,
        "adb_bin": adb_bin,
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


def list_adb_devices(tc: dict[str, object]) -> list[dict[str, str]]:
    try:
        proc = subprocess.run(
            [str(tc["adb_bin"]), "devices", "-l"],
            env=tc["env"],  # type: ignore[arg-type]
            capture_output=True,
            text=True,
        )
    except OSError:
        return []
    if proc.returncode != 0:
        return []
    devices: list[dict[str, str]] = []
    for line in proc.stdout.splitlines()[1:]:
        line = line.strip()
        if not line:
            continue
        parts = line.split()
        if len(parts) < 2:
            continue
        match = re.search(r"model:(\S+)", line)
        devices.append({"serial": parts[0], "state": parts[1], "model": match.group(1) if match else ""})
    return devices


def resolve_serial(tc: dict[str, object], explicit: str | None) -> str:
    if explicit:
        return explicit
    ready = [d for d in list_adb_devices(tc) if d["state"] == "device"]
    if not ready:
        raise RuntimeError("未检测到可用 Android 设备（请确认 USB/无线 ADB 已连接且已授权，可先运行 ./zb status）")
    if len(ready) > 1:
        desc = ", ".join(f'{d["serial"]}{" (" + d["model"] + ")" if d["model"] else ""}' for d in ready)
        raise RuntimeError(f"检测到多台 Android 设备：{desc}；请使用 --serial <id> 指定目标设备")
    return ready[0]["serial"]


def ensure_zero_binary(env: dict[str, str], *, force_build: bool = False) -> None:
    if not force_build and BIN_ZERO.is_file():
        return
    print("==> Building bin/zero ...")
    run_cmd(["make", "build"], cwd=ROOT, env=env)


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
        argv = data.get("argv")
        return argv if isinstance(argv, list) and argv else None
    except (OSError, ValueError):
        return None


def daemon_log_path(isolated: bool) -> Path:
    STATE_DIR.mkdir(parents=True, exist_ok=True)
    return STATE_DIR / ("daemon-isolated.log" if isolated else "daemon.log")


def query_daemon_status(env: dict[str, str]) -> tuple[bool, str]:
    if not BIN_ZERO.is_file():
        return False, "bin/zero 尚未构建"
    proc = subprocess.run([str(BIN_ZERO), "rpc", "core.info"], env=env, capture_output=True, text=True)
    if proc.returncode != 0 or not proc.stdout.strip():
        return False, "未运行"
    try:
        payload = json.loads(proc.stdout)
        info = payload.get("result", payload) if isinstance(payload, dict) else {}
        pid = info.get("pid", "?")
        ver = info.get("version", "?")
        sock = info.get("socket_path", "")
        suffix = f" ({sock})" if sock else ""
        return True, f"pid={pid} version={ver}{suffix}"
    except ValueError:
        return True, proc.stdout.strip()


def cmd_status(tc: dict[str, object], opts: dict[str, object]) -> None:
    isolated = bool(opts.get("isolated"))
    env = build_isolated_env(tc["env"], isolated)  # type: ignore[arg-type]
    running, detail = query_daemon_status(env)
    devices = list_adb_devices(tc)

    print("=== zero-beat 开发环境状态 ===")
    print(f"仓库根目录:   {ROOT}")
    print(f"Flutter SDK:  {tc['flutter_root'] or '(未找到)'}")
    print(f"Android SDK:  {tc['android_home'] or '(未找到)'}")
    print(f"Android NDK:  {tc['ndk_home'] or '(未找到)'}")
    print(f"Java Home:    {tc['java_home'] or '(系统默认)'}")
    tag = " [isolated]" if isolated else ""
    print(f"Desktop Core: {'运行中 ' + detail if running else detail}{tag}")
    if not devices:
        print("ADB 设备:     无已连接设备")
    else:
        print("ADB 设备:")
        for d in devices:
            model = f"  {d['model']}" if d["model"] else ""
            print(f"  - {d['serial']}  [{d['state']}]{model}")


def cmd_daemon(tc: dict[str, object], action: str | None, opts: dict[str, object]) -> None:
    isolated = bool(opts.get("isolated"))
    env = build_isolated_env(tc["env"], isolated)  # type: ignore[arg-type]
    log_file = daemon_log_path(isolated)
    act = action or "start"

    if act == "status":
        running, detail = query_daemon_status(env)
        tag = " [isolated]" if isolated else ""
        print(f"zero daemon{tag}: {'运行中 ' + detail if running else detail}")
        return

    if act == "logs":
        if not log_file.is_file():
            print(f"暂无日志文件: {log_file}")
            return
        run_cmd(["tail", "-n", "120", "-f", str(log_file)], env=env, allow_fail=True)
        return

    if act in ("stop", "restart"):
        ensure_zero_binary(env)
        rc = run_cmd([str(BIN_ZERO), "stop"], env=env, allow_fail=True)
        if act == "stop":
            return
        if rc != 0:
            print("stop 返回非 0（可能未运行），继续启动...")

    if act in ("start", "restart"):
        ensure_zero_binary(env, force_build=bool(opts.get("rebuild")))
        running, detail = query_daemon_status(env)
        if running:
            print(f"zero daemon 已在运行 ({detail})")
            return
        if opts.get("foreground"):
            print(f"==> 前台启动 zero daemon{' [isolated]' if isolated else ''} ...")
            run_cmd([str(BIN_ZERO), "daemon"], env=env)
            return
        with log_file.open("ab") as fh:
            proc = subprocess.Popen(
                [str(BIN_ZERO), "daemon"],
                cwd=str(ROOT),
                env=env,
                stdin=subprocess.DEVNULL,
                stdout=fh,
                stderr=fh,
                start_new_session=True,
            )
        for _ in range(20):
            time.sleep(0.15)
            now_running, now_detail = query_daemon_status(env)
            if now_running:
                print(f"✓ zero daemon 已启动 ({now_detail}){' [isolated]' if isolated else ''}")
                print(f"  日志: {log_file}")
                return
        print(f"已拉起 zero daemon (pid={proc.pid})，可运行 ./zb daemon logs 查看启动日志")
        return

    raise RuntimeError(f"未知 daemon 子命令: {act} (可选: start | stop | restart | status | logs)")


def cmd_tui(tc: dict[str, object], opts: dict[str, object]) -> None:
    isolated = bool(opts.get("isolated"))
    env = build_isolated_env(tc["env"], isolated)  # type: ignore[arg-type]
    ensure_zero_binary(env, force_build=bool(opts.get("rebuild")))
    if opts.get("with_daemon"):
        cmd_daemon(tc, "start", {**opts, "foreground": False})
    print(f"==> 启动 zero TUI{' [isolated]' if isolated else ''} ...")
    run_cmd([str(BIN_ZERO)], env=env)


def ensure_ffmpeg_source() -> None:
    sha_file = MOBILE_DIR / "native/remux/ffmpeg-7.1.1.sha256"
    tarball = MOBILE_DIR / "build/sources/ffmpeg-7.1.1.tar.xz"
    if tarball.is_file():
        return
    if not sha_file.is_file():
        raise RuntimeError(f"缺少校验文件: {sha_file}")
    tarball.parent.mkdir(parents=True, exist_ok=True)
    print("==> 下载并校验 FFmpeg 7.1.1 源码（首次构建缓存，后续复用）...")
    expected = sha_file.read_text(encoding="utf-8").strip().split()[0]
    urls = [
        "https://mirrors.tuna.tsinghua.edu.cn/ubuntu/pool/universe/f/ffmpeg/ffmpeg_7.1.1.orig.tar.xz",
        "https://mirrors.aliyun.com/ubuntu/pool/universe/f/ffmpeg/ffmpeg_7.1.1.orig.tar.xz",
        "https://ffmpeg.org/releases/ffmpeg-7.1.1.tar.xz",
    ]
    for url in urls:
        rc = run_cmd(
            ["curl", "-fSL", "--connect-timeout", "10", url, "-o", str(tarball)],
            cwd=ROOT,
            allow_fail=True,
        )
        if rc != 0 or not tarball.is_file():
            tarball.unlink(missing_ok=True)
            continue
        actual_proc = subprocess.run(["sha256sum", str(tarball)], capture_output=True, text=True, check=True)
        actual = actual_proc.stdout.strip().split()[0]
        if actual == expected:
            print(f"✓ FFmpeg 7.1.1 源码校验通过 ({url})")
            return
        tarball.unlink(missing_ok=True)
    raise RuntimeError("所有 FFmpeg 7.1.1 下载源均失败或 SHA256 校验不匹配")


def _md5_file(path: Path) -> str:
    h = hashlib.md5()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(1024 * 1024), b""):
            h.update(chunk)
    return h.hexdigest()


def ensure_media_kit_jars() -> None:
    """Pre-seed media_kit_libs_android_audio jars so Gradle doesn't time out on GitHub."""
    cache_dir = MOBILE_DIR / "build/sources" / f"media_kit_{MEDIA_KIT_ANDROID_AUDIO_VERSION}"
    build_dir = APP_DIR / "build/media_kit_libs_android_audio" / MEDIA_KIT_ANDROID_AUDIO_VERSION
    cache_dir.mkdir(parents=True, exist_ok=True)
    build_dir.mkdir(parents=True, exist_ok=True)

    missing = [
        name
        for name, expected in MEDIA_KIT_ANDROID_AUDIO_JARS.items()
        if not (cache_dir / name).is_file() or _md5_file(cache_dir / name) != expected
    ]
    if missing:
        print(f"==> 缓存 media_kit Android 音频库 ({MEDIA_KIT_ANDROID_AUDIO_VERSION}) ...")
        gh_bin = shutil.which("gh")
        if gh_bin:
            run_cmd(
                [
                    gh_bin,
                    "release",
                    "download",
                    MEDIA_KIT_ANDROID_AUDIO_VERSION,
                    "-R",
                    "media-kit/libmpv-android-audio-build",
                    "-p",
                    "default-*.jar",
                    "--dir",
                    str(cache_dir),
                    "--clobber",
                ],
                cwd=ROOT,
                allow_fail=True,
            )
        for name, expected in MEDIA_KIT_ANDROID_AUDIO_JARS.items():
            target = cache_dir / name
            if target.is_file() and _md5_file(target) == expected:
                continue
            url = f"https://github.com/media-kit/libmpv-android-audio-build/releases/download/{MEDIA_KIT_ANDROID_AUDIO_VERSION}/{name}"
            rc = run_cmd(
                ["curl", "-fSL", "--connect-timeout", "15", url, "-o", str(target)],
                cwd=ROOT,
                allow_fail=True,
            )
            if rc != 0 or not target.is_file() or _md5_file(target) != expected:
                target.unlink(missing_ok=True)
                raise RuntimeError(f"下载或校验 {name} 失败，请检查网络或 gh 登录状态")

    for name, expected in MEDIA_KIT_ANDROID_AUDIO_JARS.items():
        src = cache_dir / name
        dst = build_dir / name
        if not dst.is_file() or _md5_file(dst) != expected:
            shutil.copy2(src, dst)


def _pub_is_fresh() -> bool:
    pkg_cfg = APP_DIR / ".dart_tool/package_config.json"
    lock = APP_DIR / "pubspec.lock"
    pubspec = APP_DIR / "pubspec.yaml"
    if not pkg_cfg.is_file() or not lock.is_file():
        return False
    cfg_mtime = pkg_cfg.stat().st_mtime
    return cfg_mtime >= lock.stat().st_mtime and (not pubspec.is_file() or cfg_mtime >= pubspec.stat().st_mtime)


def _android_app_id(mode: str) -> str:
    return ANDROID_RELEASE_APP_ID if mode == "release" else ANDROID_DEBUG_APP_ID


def _android_activity(mode: str) -> str:
    return f"{_android_app_id(mode)}/{ANDROID_MAIN_ACTIVITY}"


def cmd_apk(tc: dict[str, object], mode_arg: str | None, opts: dict[str, object]) -> None:
    mode = mode_arg if mode_arg in ("debug", "release") else str(opts.get("mode") or "debug")
    apk_path = APP_DIR / "build/app/outputs/flutter-apk" / f"app-{mode}.apk"

    if not opts.get("install_only"):
        jni_dir = APP_DIR / "android/app/src/main/jniLibs/arm64-v8a"
        skip_native = bool(opts.get("fast")) and (jni_dir / "libzero.so").is_file() and (jni_dir / "libzeroremux.so").is_file()
        if not skip_native:
            ensure_ffmpeg_source()
        ensure_media_kit_jars()

        flags: list[str] = []
        if skip_native:
            flags.append("fast/skip-native")
        if opts.get("offline"):
            flags.append("offline")
        if opts.get("force_semantics"):
            flags.append("ZERO_FORCE_SEMANTICS=true")
        tag = f" [{', '.join(flags)}]" if flags else ""
        print(f"==> 构建 Android {mode} APK (arm64){tag} ...")

        env = dict(tc["env"])  # type: ignore[arg-type]
        env["ZERO_APK_MODES"] = mode
        if skip_native:
            env["ZERO_SKIP_NATIVE"] = "1"
        if opts.get("rebuild_native"):
            env["ZERO_REBUILD_REMUX"] = "1"
        if opts.get("offline"):
            env["ZERO_GRADLE_OFFLINE"] = "1"
        if opts.get("no_pub") or opts.get("fast") or opts.get("offline") or _pub_is_fresh():
            env["ZERO_FLUTTER_NO_PUB"] = "1"
        if opts.get("force_semantics"):
            env["ZERO_FLUTTER_DART_DEFINES"] = "ZERO_FORCE_SEMANTICS=true"
        run_cmd(["bash", str(MOBILE_DIR / "scripts/build-apk.sh")], cwd=ROOT, env=env)

    if not apk_path.is_file():
        raise RuntimeError(f"未找到目标 APK: {apk_path}")
    print(f"✓ APK 就绪: {apk_path}")

    if opts.get("install") or opts.get("install_only") or opts.get("launch"):
        serial = resolve_serial(tc, opts.get("serial"))  # type: ignore[arg-type]
        print(f"==> adb install -r ({serial}) ...")
        run_cmd([str(tc["adb_bin"]), "-s", serial, "install", "-r", str(apk_path)], env=tc["env"])  # type: ignore[arg-type]
        print(f"✓ 已安装到设备 {serial} ({_android_app_id(mode)})")
        if opts.get("launch"):
            activity = _android_activity(mode)
            print(f"==> 启动 {activity} ...")
            run_cmd(
                [str(tc["adb_bin"]), "-s", serial, "shell", "am", "start", "-n", activity],
                env=tc["env"],  # type: ignore[arg-type]
            )


def cmd_debug(tc: dict[str, object], action: str | None, opts: dict[str, object]) -> None:
    act = action or "run"
    serial = resolve_serial(tc, opts.get("serial"))  # type: ignore[arg-type]
    env = dict(tc["env"])  # type: ignore[arg-type]

    if act == "run":
        jni_dir = APP_DIR / "android/app/src/main/jniLibs/arm64-v8a"
        skip_native = bool(opts.get("fast")) and (jni_dir / "libzero.so").is_file() and (jni_dir / "libzeroremux.so").is_file()
        ensure_media_kit_jars()
        if skip_native:
            print(f"==> 复用现有原生库并启动 flutter run ({serial}, 零拍 Dev) ...")
        else:
            ndk_home = str(tc["ndk_home"])
            ndk_clang = Path(ndk_home) / "toolchains/llvm/prebuilt/linux-x86_64/bin/aarch64-linux-android24-clang"
            if not ndk_clang.is_file():
                raise RuntimeError(f"未找到 Android NDK clang: {ndk_clang}")
            print(f"==> 准备原生 libzero.so 并启动 flutter run ({serial}, 零拍 Dev) ...")
            ensure_ffmpeg_source()
            remux_env = {**env, "ZERO_REBUILD_REMUX": "1"} if opts.get("rebuild_native") else env
            run_cmd(["bash", str(MOBILE_DIR / "scripts/build-android-remux.sh")], cwd=ROOT, env=remux_env)
            lib_env = {**env, "CC": str(ndk_clang), "CGO_ENABLED": "1", "GOOS": "android", "GOARCH": "arm64"}
            run_cmd(
                [
                    "bash",
                    str(MOBILE_DIR / "scripts/build-lib.sh"),
                    str(jni_dir / "libzero.so"),
                ],
                cwd=ROOT,
                env=lib_env,
            )
        if opts.get("offline"):
            env["ZERO_GRADLE_OFFLINE"] = "1"
        args = [str(tc["flutter_bin"]), "--no-version-check", "run", "-d", serial]
        if opts.get("no_pub") or opts.get("fast") or opts.get("offline") or _pub_is_fresh():
            args.append("--no-pub")
        if opts.get("force_semantics"):
            args.append("--dart-define=ZERO_FORCE_SEMANTICS=true")
        run_cmd(args, cwd=APP_DIR, env=env)
        return

    if act == "logcat":
        candidates = (
            [ANDROID_RELEASE_APP_ID]
            if opts.get("mode") == "release"
            else [ANDROID_DEBUG_APP_ID, ANDROID_RELEASE_APP_ID]
        )
        found_pkg = ""
        pid = ""
        for pkg in candidates:
            pid_proc = subprocess.run(
                [str(tc["adb_bin"]), "-s", serial, "shell", "pidof", pkg],
                env=env,
                capture_output=True,
                text=True,
            )
            val = (pid_proc.stdout.strip().split() or [""])[0]
            if val:
                found_pkg, pid = pkg, val
                break
        if pid:
            print(f"==> 监听 {found_pkg} (pid={pid}) logcat ...")
            run_cmd([str(tc["adb_bin"]), "-s", serial, "logcat", "--pid", pid, "-v", "time"], env=env, allow_fail=True)
        else:
            print("App 未在运行，按 tag 过滤 flutter / ZeroBeat 日志 ...")
            run_cmd(
                [str(tc["adb_bin"]), "-s", serial, "logcat", "-v", "time", "flutter:I", "ZeroBeat:V", "*:S"],
                env=env,
                allow_fail=True,
            )
        return

    if act == "a11y":
        print(f"==> 抓取设备 {serial} 当前界面的 zb.* 无障碍节点 ...")
        remote_path = "/sdcard/zero-beat-uidump.xml"
        run_cmd([str(tc["adb_bin"]), "-s", serial, "shell", "uiautomator", "dump", remote_path], env=env)
        dump = subprocess.run(
            [str(tc["adb_bin"]), "-s", serial, "shell", "cat", remote_path],
            env=env,
            capture_output=True,
            text=True,
        )
        subprocess.run([str(tc["adb_bin"]), "-s", serial, "shell", "rm", "-f", remote_path], env=env)
        xml_text = dump.stdout.strip()
        count = 0
        if xml_text:
            root = ET.fromstring(xml_text)
            for node in root.iter("node"):
                res_id = node.attrib.get("resource-id", "")
                desc = node.attrib.get("content-desc", "")
                text = node.attrib.get("text", "")
                if "zb." in res_id or (opts.get("all") and (res_id or desc or text)):
                    count += 1
                    print(f'- [{res_id or "-"}] text="{text}" desc="{desc}" bounds={node.attrib.get("bounds", "")}')
        hint = "（提示：若为空请确认以 --force-semantics 构建或已开启无障碍服务）" if count == 0 else ""
        print(f"共匹配 {count} 个节点{hint}")
        return

    raise RuntimeError(f"未知 debug 子命令: {act} (可选: run | logcat | a11y)")


def cmd_check(tc: dict[str, object]) -> None:
    env = tc["env"]  # type: ignore[assignment]
    print("==> 1/4 make check & check-deps")
    run_cmd(["make", "check"], env=env)
    run_cmd(["make", "check-deps"], env=env)
    print("==> 2/4 make check-mobile-bindings")
    run_cmd(["make", "check-mobile-bindings", f"DART={tc['dart_bin']}"], env=env)
    print("==> 3/4 mobile Go + zero_beat_rpc")
    run_cmd(["go", "test", "./mobile/wire/...", "./mobile/runtime/...", "./mobile/rpc/...", "./mobile/tool/..."], env=env)
    rpc_dir = MOBILE_DIR / "packages/zero_beat_rpc"
    run_cmd([str(tc["dart_bin"]), "analyze"], cwd=rpc_dir, env=env)
    run_cmd([str(tc["dart_bin"]), "test"], cwd=rpc_dir, env=env)
    print("==> 4/4 flutter test")
    run_cmd([str(tc["flutter_bin"]), "--no-version-check", "test", "--no-pub"], cwd=APP_DIR, env=env)
    print("✓ 全部检查通过")


def print_help() -> None:
    print(
        """
./zb — zero-beat 本地一键开发、打包与真机调试入口（纯 Python 3 标准库）

用法:
  ./zb                                     交互式菜单（TTY）
  ./zb last                                复跑上次命令
  ./zb status [--isolated]                 查看工具链、zero daemon 与 ADB 设备状态
  ./zb daemon [start|stop|restart|status|logs] [--isolated] [--rebuild] [--fg]
                                           管理本地桌面核心 daemon
  ./zb tui [--isolated] [--rebuild] [--daemon]
                                           编译并启动 TUI（--isolated 隔离本地测试数据）
  ./zb apk [debug|release] [--install|--install-only] [--launch] [--fast] [--offline] [--rebuild-native] [--serial <id>] [--force-semantics]
                                           构建 16KB 对齐 Android arm64 APK（debug 为 .debug 共存包，release 为正式包）
  ./zb debug [run|logcat|a11y] [--fast] [--offline] [--serial <id>] [--force-semantics] [--all]
                                           真机热重载运行（零拍 Dev 共存）/ 过滤日志 / 抓取 zb.* 无障碍语义树
  ./zb check                               一键运行 Go + Bindings + RPC + Flutter 全量检查
""".rstrip()
    )


def parse_args(argv: list[str]) -> tuple[str, list[str], dict[str, object]]:
    if not argv:
        return "", [], {}
    cmd = argv[0]
    pos: list[str] = []
    opts: dict[str, object] = {}
    i = 1
    while i < len(argv):
        a = argv[i]
        if a == "--isolated":
            opts["isolated"] = True
        elif a == "--rebuild":
            opts["rebuild"] = True
        elif a in ("--fg", "--foreground"):
            opts["foreground"] = True
        elif a == "--daemon":
            opts["with_daemon"] = True
        elif a == "--install":
            opts["install"] = True
        elif a == "--install-only":
            opts["install_only"] = True
        elif a == "--launch":
            opts["launch"] = True
        elif a == "--force-semantics":
            opts["force_semantics"] = True
        elif a in ("--fast", "--skip-native"):
            opts["fast"] = True
        elif a == "--offline":
            opts["offline"] = True
        elif a == "--no-pub":
            opts["no_pub"] = True
        elif a == "--rebuild-native":
            opts["rebuild_native"] = True
        elif a == "--all":
            opts["all"] = True
        elif a == "--serial" and i + 1 < len(argv):
            i += 1
            opts["serial"] = argv[i]
        elif a == "--mode" and i + 1 < len(argv):
            i += 1
            opts["mode"] = argv[i]
        elif a in ("-h", "--help"):
            return "help", [], {}
        else:
            pos.append(a)
        i += 1
    return cmd, pos, opts


def run_menu(tc: dict[str, object]) -> None:
    cmd_status(tc, {})
    last = load_last_action()
    items = [
        ("启动 TUI（自动编译）", ["tui", "--rebuild"]),
        ("启动桌面核心 daemon（后台）", ["daemon", "start", "--rebuild"]),
        ("停止桌面核心 daemon", ["daemon", "stop"]),
        ("构建 Android debug APK（零拍 Dev 共存）+ 安装并启动", ["apk", "debug", "--install", "--launch"]),
        ("极速重打 Android debug APK（跳过原生重编）+ 安装并启动", ["apk", "debug", "--fast", "--install", "--launch"]),
        ("构建 Android debug APK（开启 Agent 无障碍常开）+ 安装并启动", ["apk", "debug", "--force-semantics", "--install", "--launch"]),
        ("构建 Android release APK（覆盖正式版）+ 安装并启动", ["apk", "release", "--install", "--launch"]),
        ("真机 flutter run 热重载调试（零拍 Dev 共存）", ["debug", "run", "--fast"]),
        ("查看真机零拍 logcat", ["debug", "logcat"]),
        ("抓取真机当前屏 zb.* 无障碍节点", ["debug", "a11y"]),
        ("运行全量 check（Go + Bindings + Flutter）", ["check"]),
    ]
    print("\n选择操作:")
    for idx, (label, _) in enumerate(items, 1):
        print(f"  {idx}. {label}")
    if last:
        print(f"  0. 复跑上次命令: ./zb {' '.join(last)}")
    try:
        ans = input("\n请输入编号 (直接回车退出): ").strip()
    except (EOFError, KeyboardInterrupt):
        print()
        return
    if not ans:
        return
    if ans == "0" and last:
        dispatch(tc, last, record=False)
        return
    if not ans.isdigit() or not (1 <= int(ans) <= len(items)):
        print("无效选项")
        return
    dispatch(tc, items[int(ans) - 1][1], record=True)


def dispatch(tc: dict[str, object], argv: list[str], *, record: bool = True) -> None:
    cmd, pos, opts = parse_args(argv)
    if not cmd:
        if sys.stdin.isatty():
            run_menu(tc)
        else:
            print_help()
        return
    if cmd in ("help", "-h", "--help"):
        print_help()
        return
    if cmd == "last":
        last = load_last_action()
        if not last:
            raise RuntimeError("尚无历史命令记录")
        print(f"==> 复跑: ./zb {' '.join(last)}")
        dispatch(tc, last, record=False)
        return
    if record and cmd not in ("status",):
        save_last_action(argv)
    if cmd == "status":
        cmd_status(tc, opts)
    elif cmd == "daemon":
        cmd_daemon(tc, pos[0] if pos else None, opts)
    elif cmd == "tui":
        cmd_tui(tc, opts)
    elif cmd == "apk":
        cmd_apk(tc, pos[0] if pos else None, opts)
    elif cmd == "debug":
        cmd_debug(tc, pos[0] if pos else None, opts)
    elif cmd == "check":
        cmd_check(tc)
    else:
        raise RuntimeError(f"未知命令: {cmd}，运行 ./zb --help 查看帮助")


def main() -> None:
    tc = detect_toolchain()
    try:
        dispatch(tc, sys.argv[1:])
    except RuntimeError as err:
        print(f"错误: {err}", file=sys.stderr)
        sys.exit(1)
    except KeyboardInterrupt:
        sys.exit(130)


if __name__ == "__main__":
    main()
