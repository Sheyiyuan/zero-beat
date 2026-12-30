"""Android builds, device selection and live debugging."""
from __future__ import annotations

from argparse import Namespace
from pathlib import Path
import re
import subprocess
from typing import TypedDict
import xml.etree.ElementTree as ET

from ..core.config import (
    ANDROID_DEBUG_APP_ID, ANDROID_MAIN_ACTIVITY, ANDROID_RELEASE_APP_ID,
    APP_DIR, MOBILE_DIR, ROOT, Toolchain, run_cmd,
)


class Device(TypedDict):
    serial: str
    state: str
    model: str
    is_emulator: bool


ABIS = {
    "arm64-v8a": ("arm64", "aarch64-linux-android24-clang"),
    "x86_64": ("amd64", "x86_64-linux-android24-clang"),
}
JNI_ROOT = APP_DIR / "android/app/src/main/jniLibs"


def adb_text(tc: Toolchain, serial: str, *args: str, timeout: float = 10) -> str:
    proc = subprocess.run(
        [tc["adb_bin"], "-s", serial, *args], env=tc["env"],
        capture_output=True, text=True, timeout=timeout,
    )
    if proc.returncode or (args[0] == "emu" and proc.stdout.startswith("KO:")):
        raise RuntimeError(f"adb {serial} {' '.join(args)}: {proc.stderr.strip() or proc.stdout.strip()}")
    return proc.stdout.strip()


def list_adb_devices(tc: Toolchain, *, strict: bool = False) -> list[Device]:
    try:
        proc = subprocess.run(
            [tc["adb_bin"], "devices", "-l"],
            env=tc["env"],
            capture_output=True,
            text=True,
            timeout=10,
        )
    except (OSError, subprocess.TimeoutExpired):
        if strict:
            raise
        return []
    if proc.returncode != 0:
        if strict:
            raise RuntimeError(f"adb devices: {proc.stderr.strip()}")
        return []
    devices: list[Device] = []
    for line in proc.stdout.splitlines()[1:]:
        line = line.strip()
        if not line:
            continue
        parts = line.split()
        if len(parts) < 2:
            continue
        match = re.search(r"model:(\S+)", line)
        devices.append({
            "serial": parts[0], "state": parts[1],
            "model": match.group(1) if match else "",
            "is_emulator": parts[0].startswith("emulator-"),
        })
    return devices


def detect_device_abi(tc: Toolchain, serial: str) -> str:
    value = adb_text(tc, serial, "shell", "getprop", "ro.product.cpu.abi").lower()
    if value in ("arm64-v8a", "aarch64", "arm64"):
        return "arm64-v8a"
    if value in ("x86_64", "amd64", "x64"):
        return "x86_64"
    raise RuntimeError(f"Unsupported Android ABI on {serial}: {value or 'unknown'}")


def resolve_build_abi(tc: Toolchain, mode: str, explicit_abi: str | None, serial: str | None) -> str:
    if mode == "release":
        if explicit_abi not in (None, "arm64-v8a"):
            raise RuntimeError("release APK strictly requires arm64-v8a")
        return "arm64-v8a"
    if mode != "debug":
        raise RuntimeError(f"Unsupported build mode: {mode}")
    if explicit_abi is not None:
        if explicit_abi not in ABIS:
            raise RuntimeError(f"Unsupported Android ABI: {explicit_abi}")
        return explicit_abi
    return detect_device_abi(tc, serial) if serial else "arm64-v8a"


def native_ready(abi: str) -> bool:
    return all((JNI_ROOT / abi / lib).is_file() for lib in ("libzero.so", "libzeroremux.so"))


def resolve_serial(tc: Toolchain, explicit: str | None) -> str:
    if explicit:
        return explicit
    ready = [d for d in list_adb_devices(tc) if d["state"] == "device"]
    if not ready:
        raise RuntimeError("未检测到可用 Android 设备（请确认 USB/无线 ADB 已连接且已授权，可先运行 ./zb status）")
    if len(ready) > 1:
        desc = ", ".join(f'{d["serial"]}{" (" + d["model"] + ")" if d["model"] else ""}' for d in ready)
        raise RuntimeError(f"检测到多台 Android 设备：{desc}；请使用 --serial <id> 指定目标设备")
    return ready[0]["serial"]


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


def pub_is_fresh() -> bool:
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


def cmd_apk(tc: Toolchain, args: Namespace) -> None:
    mode = args.variant or args.mode or "debug"
    installing = args.install or args.install_only or args.launch
    serial = args.serial
    if mode == "debug" and installing and not args.install_only:
        serial = resolve_serial(tc, serial)
    abi = resolve_build_abi(tc, mode, args.abi, None if args.install_only else serial)
    apk_path = APP_DIR / "build/app/outputs/flutter-apk" / f"app-{mode}.apk"

    if not args.install_only:
        skip_native = args.fast and native_ready(abi)
        if not skip_native:
            ensure_ffmpeg_source()

        flags: list[str] = []
        if skip_native:
            flags.append("fast/skip-native")
        if args.offline:
            flags.append("offline")
        if args.force_semantics:
            flags.append("ZERO_FORCE_SEMANTICS=true")
        tag = f" [{', '.join(flags)}]" if flags else ""
        print(f"==> 构建 Android {mode} APK ({abi}){tag} ...")

        env = {**tc["env"], "ZERO_ANDROID_ABI": abi, "ZERO_APK_MODES": mode}
        if mode == "debug":
            env["ZERO_ANDROID_DEBUG_ABI"] = abi
        if skip_native:
            env["ZERO_SKIP_NATIVE"] = "1"
        if args.rebuild_native:
            env["ZERO_REBUILD_REMUX"] = "1"
        if args.offline:
            env["ZERO_GRADLE_OFFLINE"] = "1"
        if args.no_pub or args.fast or args.offline or pub_is_fresh():
            env["ZERO_FLUTTER_NO_PUB"] = "1"
        if args.force_semantics:
            env["ZERO_FLUTTER_DART_DEFINES"] = "ZERO_FORCE_SEMANTICS=true"
        run_cmd(["bash", str(MOBILE_DIR / "scripts/build-apk.sh")], cwd=ROOT, env=env)

    if not apk_path.is_file():
        raise RuntimeError(f"未找到目标 APK: {apk_path}")
    print(f"✓ APK 就绪: {apk_path}")

    if installing:
        if not serial:
            serial = resolve_serial(tc, None)
        print(f"==> adb install -r ({serial}) ...")
        run_cmd([tc["adb_bin"], "-s", serial, "install", "-r", str(apk_path)], env=tc["env"])
        print(f"✓ 已安装到设备 {serial} ({_android_app_id(mode)})")
        if args.launch:
            activity = _android_activity(mode)
            print(f"==> 启动 {activity} ...")
            run_cmd(
                [tc["adb_bin"], "-s", serial, "shell", "am", "start", "-n", activity],
                env=tc["env"],
            )


def cmd_debug(tc: Toolchain, args: Namespace) -> None:
    act = args.action or "run"
    serial = resolve_serial(tc, args.serial)
    env = dict(tc["env"])

    if act == "run":
        abi = resolve_build_abi(tc, "debug", args.abi, serial)
        env.update(ZERO_ANDROID_ABI=abi, ZERO_ANDROID_DEBUG_ABI=abi)
        jni_dir = JNI_ROOT / abi
        if args.fast and native_ready(abi):
            print(f"==> 复用现有原生库并启动 flutter run ({serial}, 零拍 Dev) ...")
        else:
            goarch, compiler = ABIS[abi]
            ndk_clang = Path(tc["ndk_home"]) / "toolchains/llvm/prebuilt/linux-x86_64/bin" / compiler
            if not ndk_clang.is_file():
                raise RuntimeError(f"未找到 Android NDK clang: {ndk_clang}")
            print(f"==> 准备原生 libzero.so 并启动 flutter run ({serial}, 零拍 Dev) ...")
            ensure_ffmpeg_source()
            remux_env = {**env, "ZERO_REBUILD_REMUX": "1"} if args.rebuild_native else env
            run_cmd(["bash", str(MOBILE_DIR / "scripts/build-android-remux.sh")], cwd=ROOT, env=remux_env)
            lib_env = {**env, "CC": str(ndk_clang), "CGO_ENABLED": "1", "GOOS": "android", "GOARCH": goarch}
            run_cmd(
                [
                    "bash",
                    str(MOBILE_DIR / "scripts/build-lib.sh"),
                    str(jni_dir / "libzero.so"),
                ],
                cwd=ROOT,
                env=lib_env,
            )
        if args.offline:
            env["ZERO_GRADLE_OFFLINE"] = "1"
        command = [tc["flutter_bin"], "--no-version-check", "run", "-d", serial]
        if args.no_pub or args.fast or args.offline or pub_is_fresh():
            command.append("--no-pub")
        if args.force_semantics:
            command.append("--dart-define=ZERO_FORCE_SEMANTICS=true")
        run_cmd(command, cwd=APP_DIR, env=env)
        return

    if act == "logcat":
        candidates = (
            [ANDROID_RELEASE_APP_ID]
            if args.mode == "release"
            else [ANDROID_DEBUG_APP_ID, ANDROID_RELEASE_APP_ID]
        )
        found_pkg = ""
        pid = ""
        for pkg in candidates:
            pid_proc = subprocess.run(
                [tc["adb_bin"], "-s", serial, "shell", "pidof", pkg],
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
            run_cmd([tc["adb_bin"], "-s", serial, "logcat", "--pid", pid, "-v", "time"], env=env, allow_fail=True)
        else:
            print("App 未在运行，按 tag 过滤 flutter / ZeroBeat 日志 ...")
            run_cmd(
                [tc["adb_bin"], "-s", serial, "logcat", "-v", "time", "flutter:I", "ZeroBeat:V", "*:S"],
                env=env,
                allow_fail=True,
            )
        return

    if act == "a11y":
        print(f"==> 抓取设备 {serial} 当前界面的 zb.* 无障碍节点 ...")
        remote_path = "/sdcard/zero-beat-uidump.xml"
        run_cmd([tc["adb_bin"], "-s", serial, "shell", "uiautomator", "dump", remote_path], env=env)
        dump = subprocess.run(
            [tc["adb_bin"], "-s", serial, "shell", "cat", remote_path],
            env=env,
            capture_output=True,
            text=True,
        )
        subprocess.run([tc["adb_bin"], "-s", serial, "shell", "rm", "-f", remote_path], env=env)
        xml_text = dump.stdout.strip()
        count = 0
        if xml_text:
            root = ET.fromstring(xml_text)
            for node in root.iter("node"):
                res_id = node.attrib.get("resource-id", "")
                desc = node.attrib.get("content-desc", "")
                text = node.attrib.get("text", "")
                if "zb." in res_id or (args.all and (res_id or desc or text)):
                    count += 1
                    print(f'- [{res_id or "-"}] text="{text}" desc="{desc}" bounds={node.attrib.get("bounds", "")}')
        hint = "（提示：若为空请确认以 --force-semantics 构建或已开启无障碍服务）" if count == 0 else ""
        print(f"共匹配 {count} 个节点{hint}")
        return

    raise RuntimeError(f"未知 debug 子命令: {act} (可选: run | logcat | a11y)")
