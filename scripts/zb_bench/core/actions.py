"""Single source of truth for launcher actions and their menu shortcuts."""
from __future__ import annotations

from argparse import Namespace
from dataclasses import dataclass
import json
import shlex
from threading import Event
from typing import Callable

from .config import Toolchain, load_last_action
from .events import EventBus, TIMELINE_PATH, read_from_disk
from .runtime import BenchRuntime
from .snapshot import SnapshotManager
from ..emulator import flutter_shot, manager
from ..launcher import android, desktop
from ..media.generator import manifest
from ..mcp.server import run_stdio
from ..proxy.faults import BUILTIN_PRESETS, build_preset


@dataclass(frozen=True)
class ActionSpec:
    name: str
    usage: str
    summary: str
    handler: Callable[[Toolchain, Namespace], list[str] | None]
    menu_entries: tuple[tuple[str, tuple[str, ...]], ...] = ()
    record_last: bool = True

    def command(self, arguments: list[str]) -> str:
        return shlex.join(["./zb", self.name, *arguments])


def _last(tc: Toolchain, args: Namespace) -> list[str]:
    previous = load_last_action()
    if not previous or previous[0] == "last":
        raise RuntimeError("尚无历史命令记录")
    return previous


def _show(data, args):
    if args.json:
        print(json.dumps(data, ensure_ascii=False), flush=True)
    elif isinstance(data, list):
        for item in data:
            if args.command == "proxy":
                print(f"{item['name']}  {item['description']}")
            elif args.command == "media":
                urls = (item[key] for key in ("audio_url", "cover_url", "lrc_url", "yrc_url"))
                print(f"{item['id']}  {item['title']} ({item['duration_ms']} ms)", *urls)
            elif args.command == "snapshot":
                print(item["short_id"], item["created_at"], item["reason"])
            else:
                print(item["seq"], item["ts"], item["kind"], item["summary"])
    else:
        print(json.dumps(data, ensure_ascii=False, indent=2), flush=True)


def _reverse(tc, serial, ports):
    serial = serial or manager.find_emulator(tc)
    if not serial:
        raise RuntimeError("No online emulator, specify --serial or run ./zb emulator start")
    for port in ports:
        manager.adb_text(tc, serial, "reverse", f"tcp:{port}", f"tcp:{port}")
    return serial


def _service(tc: Toolchain, args: Namespace) -> None:
    if args.action == "presets":
        return _show([build_preset(name).describe() for name in BUILTIN_PRESETS], args)
    if args.action == "list":
        return _show(manifest(), args)
    options = {}
    bench = args.command == "bench"
    if bench:
        options.update(control_port=args.control_port, proxy_port=args.proxy_port, media_port=args.media_port)
    else:
        options[args.command + "_port"] = args.port
    if args.command == "proxy":
        options["upstreams"] = dict(pair.split("=", 1) for pair in args.upstream)
    runtime = BenchRuntime(host=args.host, mode=getattr(args, "mode", "passthrough"), tc=tc, **options)
    for name in getattr(args, "preset", []):
        runtime.fault_engine.enable_preset(name)
    if getattr(args, "dry_run_file", None):
        items = json.loads(args.dry_run_file.read_text(encoding="utf-8"))
        if not isinstance(items, list):
            raise ValueError("Expected a JSON array of scripted responses")
        for item in items:
            runtime.fault_engine.enqueue_dry_run(item)
    try:
        control = bench and not args.no_control
        proxy = not args.no_proxy if bench else args.command == "proxy"
        media = not args.no_media if bench else args.command == "media"
        if not (control or proxy or media):
            raise ValueError("Enable at least one service")
        result = runtime.start_services(control=control, proxy=proxy, media=media)
        if bench and args.reverse_emulator and (proxy or media):
            ports = [service.port for service in (runtime.proxy, runtime.media) if service.running]
            result["serial"] = _reverse(tc, args.serial, ports)
        if bench and not args.json:
            for name, label in (("control", "Control / Web Inspector"), ("proxy", "Boundary Proxy"),
                                ("media", "Media Fixture")):
                if result[name]["running"]:
                    print(f"{label}  {result[name]['url']}", flush=True)
            if control:
                print(f"MCP  {result['control']['url']}/mcp", flush=True)
            if "serial" in result:
                print(f"ADB reverse  {result['serial']}", flush=True)
        else:
            _show(result, args)
        Event().wait()
    finally:
        runtime.stop_services()


def _snapshot(tc: Toolchain, args: Namespace) -> None:
    snapshots = SnapshotManager(args.target, allow_repo_root=args.allow_repo_root, event_bus=EventBus())
    if args.action == "create":
        result = snapshots.create(args.reason)
    elif args.action == "list":
        result = snapshots.list(args.limit)
    else:
        result = snapshots.rollback(args.snapshot_id)
    _show(result, args)


def _timeline(tc: Toolchain, args: Namespace) -> None:
    if args.action == "list":
        _show(read_from_disk(TIMELINE_PATH, args.limit, args.kind), args)
    else:
        EventBus().clear()
        _show({"ok": True}, args)


def _mcp(tc: Toolchain, args: Namespace) -> None:
    run_stdio(tc, url=args.url, standalone=args.standalone, target=args.target)


ACTIONS = {
    spec.name: spec for spec in (
        ActionSpec("last", "", "复跑上次命令", _last, record_last=False),
        ActionSpec("status", "[--isolated]", "查看工具链、zero daemon、AVD 与 ADB 设备状态",
                   desktop.cmd_status, record_last=False),
        ActionSpec(
            "tui", "[--isolated] [--rebuild] [--daemon]", "编译并启动 TUI（--isolated 隔离本地测试数据）",
            desktop.cmd_tui, (("启动 TUI（自动编译）", ("--rebuild",)),),
        ),
        ActionSpec(
            "daemon", "[start|stop|restart|status|logs] [--isolated] [--rebuild] [--fg|--foreground]",
            "管理本地桌面核心 daemon", desktop.cmd_daemon,
            (
                ("启动桌面核心 daemon（后台）", ("start", "--rebuild")),
                ("停止桌面核心 daemon", ("stop",)),
            ),
        ),
        ActionSpec(
            "apk", "[debug|release] [--install|--install-only] [--launch] [--abi <abi>] [--serial <id>] "
            "[--fast] [--offline] [--no-pub] [--rebuild-native] [--force-semantics]",
            "构建 16KB 对齐 Android APK（debug 支持 arm64-v8a / x86_64，release 仅限 arm64-v8a）",
            android.cmd_apk,
            (
                ("构建 Android debug APK（零拍 Dev 共存）+ 安装并启动", ("debug", "--install", "--launch")),
                ("极速重打 Android debug APK + 安装并启动", ("debug", "--fast", "--install", "--launch")),
                ("构建 Android debug APK（开启无障碍）+ 安装并启动",
                 ("debug", "--force-semantics", "--install", "--launch")),
                ("构建 Android release APK（覆盖正式版）+ 安装并启动", ("release", "--install", "--launch")),
            ),
        ),
        ActionSpec(
            "debug", "[run|logcat|a11y] [--fast] [--offline] [--no-pub] [--serial <id>] [--abi <abi>] "
            "[--rebuild-native] [--force-semantics] [--mode <mode>] [--all]",
            "热重载运行 / 过滤日志 / 抓取 zb.* 无障碍语义树", android.cmd_debug,
            (
                ("真机 flutter run 热重载调试（零拍 Dev 共存）", ("run", "--fast")),
                ("查看真机零拍 logcat", ("logcat",)),
                ("抓取真机当前屏 zb.* 无障碍节点", ("a11y",)),
            ),
        ),
        ActionSpec("check", "", "一键运行 Go + Bindings + RPC + Flutter 全量检查", desktop.cmd_check,
                   (("运行全量 check（Go + Bindings + Flutter）", ()),)),
        ActionSpec(
            "emulator", "<list|start|stop|status|theme|shot> [--json]",
            "管理 Android 模拟器、切换主题、截图（子命令 --help 查看选项）", manager.cmd_emulator,
            (
                ("查看模拟器状态", ("status",)),
                ("启动或复用模拟器", ("start",)),
                ("模拟器截图", ("shot",)),
                ("停止由 zb 启动的模拟器", ("stop", "--all")),
            ),
        ),
        ActionSpec(
            "flutter-shot", "<integration_test_file> [--serial <id>] [--avd <name>] [--out-dir <dir>] "
            "[--theme light|dark|both] [--gpu auto|host|guest] [--headless] [--keep-emulator] "
            "[--timeout <sec>] [--no-pub] [--dart-define <k=v>] [--json]",
            "运行 Flutter 集成测试并保存截图与 manifest.json", flutter_shot.cmd_flutter_shot,
            (("截取曲库浅色与深色界面", ("integration_test/visual_smoke_test.dart", "--theme", "both")),),
        ),
        ActionSpec("proxy", "<start|presets> [--json]", "启动边界代理或查看故障预设", _service,
                   record_last=False),
        ActionSpec("media", "<start|list> [--json]", "启动离线媒体服务或查看样例曲目", _service,
                   record_last=False),
        ActionSpec("bench", "start [--control-port PORT] [--no-control] [--no-proxy] [--no-media] "
                   "[--reverse-emulator] [--json]", "启动控制台、边界代理与离线媒体服务",
                   _service, record_last=False),
        ActionSpec("snapshot", "<create|list|rollback> [--target <dir>] [--json]",
                   "创建、列出或恢复隔离快照", _snapshot, record_last=False),
        ActionSpec("timeline", "<list|clear> [--json]", "查看或清空开发事件时间线", _timeline,
                   record_last=False),
    )
}


def commands():
    """The stdio protocol is a CLI entry point outside the interactive action registry."""
    return {**ACTIONS, "mcp": ActionSpec(
        "mcp", "[--url URL | --standalone] [--target DIR]", "通过标准输入输出提供 MCP 工具",
        _mcp, record_last=False,
    )}
