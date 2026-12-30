"""Desktop launcher and development environment checks."""
from __future__ import annotations

from argparse import Namespace
import json
from pathlib import Path
import subprocess
import time

from ..core.config import BIN_ZERO, MOBILE_DIR, APP_DIR, ROOT, STATE_DIR, Toolchain, build_isolated_env, run_cmd
from ..emulator.manager import list_avds
from .android import list_adb_devices


def ensure_zero_binary(env: dict[str, str], *, force_build: bool = False) -> None:
    if not force_build and BIN_ZERO.is_file():
        return
    print("==> Building bin/zero ...")
    run_cmd(["make", "build"], cwd=ROOT, env=env)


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


def cmd_status(tc: Toolchain, args: Namespace) -> None:
    isolated = bool(args.isolated)
    env = build_isolated_env(tc["env"], isolated)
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
    print("AVDs:         " + (", ".join(list_avds(tc)) or "无"))
    if not devices:
        print("ADB 设备:     无已连接设备")
    else:
        print("ADB 设备:")
        for d in devices:
            model = f"  {d['model']}" if d["model"] else ""
            kind = "emulator" if d["is_emulator"] else "physical"
            print(f"  - {d['serial']}  [{kind}] [{d['state']}]{model}")


def cmd_daemon(tc: Toolchain, args: Namespace) -> None:
    isolated = bool(args.isolated)
    env = build_isolated_env(tc["env"], isolated)
    log_file = daemon_log_path(isolated)
    act = args.action or "start"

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
        ensure_zero_binary(env, force_build=bool(args.rebuild))
        running, detail = query_daemon_status(env)
        if running:
            print(f"zero daemon 已在运行 ({detail})")
            return
        if args.foreground:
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


def cmd_tui(tc: Toolchain, args: Namespace) -> None:
    isolated = bool(args.isolated)
    env = build_isolated_env(tc["env"], isolated)
    ensure_zero_binary(env, force_build=bool(args.rebuild))
    if args.with_daemon:
        cmd_daemon(tc, Namespace(**{**vars(args), "action": "start", "foreground": False}))
    print(f"==> 启动 zero TUI{' [isolated]' if isolated else ''} ...")
    run_cmd([str(BIN_ZERO)], env=env)


def cmd_check(tc: Toolchain, args: Namespace) -> None:
    env = tc["env"]
    print("==> 1/4 make check & check-deps")
    run_cmd(["make", "check"], env=env)
    run_cmd(["make", "check-deps"], env=env)
    print("==> 2/4 make check-mobile-bindings")
    run_cmd(["make", "check-mobile-bindings", f"DART={tc['dart_bin']}"], env=env)
    print("==> 3/4 mobile Go + zero_beat_rpc")
    run_cmd(["go", "test", "./mobile/wire/...", "./mobile/runtime/...", "./mobile/rpc/...", "./mobile/tool/..."], env=env)
    rpc_dir = MOBILE_DIR / "packages/zero_beat_rpc"
    run_cmd([tc["dart_bin"], "analyze"], cwd=rpc_dir, env=env)
    run_cmd([tc["dart_bin"], "test"], cwd=rpc_dir, env=env)
    print("==> 4/4 flutter test")
    run_cmd([tc["flutter_bin"], "--no-version-check", "test", "--no-pub"], cwd=APP_DIR, env=env)
    print("✓ 全部检查通过")
