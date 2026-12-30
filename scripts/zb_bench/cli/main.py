"""Interactive and non-interactive launcher dispatch."""
from __future__ import annotations

import json
import shlex
import subprocess
import sys

from ..core.actions import ACTIONS, commands
from ..core.config import Toolchain, detect_toolchain, load_last_action, save_last_action
from ..core.redact import redact_text
from .parser import WORKBENCH_COMMANDS, parse_args


def print_help() -> None:
    print("./zb — zero-beat 本地开发、打包与设备调试入口（纯 Python 3 标准库）")
    print("\n用法:\n  ./zb    交互式菜单（TTY）")
    for spec in commands().values():
        print(f"  ./zb {spec.name} {spec.usage}".rstrip())
        print(f"      {spec.summary}")


def menu_items() -> list[tuple[str, list[str]]]:
    return [(label, [spec.name, *args]) for spec in ACTIONS.values() for label, args in spec.menu_entries]


def run_menu(tc: Toolchain) -> None:
    ACTIONS["status"].handler(tc, parse_args(["status"]))
    last = load_last_action()
    items = menu_items()
    print("\n选择操作:")
    for idx, (label, _) in enumerate(items, 1):
        print(f"  {idx}. {label}")
    if last:
        print(f"  0. 复跑上次命令: ./zb {shlex.join(last)}")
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
    if not ans.isdecimal() or not (1 <= int(ans) <= len(items)):
        print("无效选项")
        return
    dispatch(tc, items[int(ans) - 1][1])


def dispatch(tc: Toolchain, argv: list[str], *, record: bool = True) -> None:
    if not argv and sys.stdin.isatty():
        run_menu(tc)
        return
    if not argv or argv[0] in ("help", "-h", "--help"):
        print_help()
        return
    args = parse_args(argv)
    spec = commands()[args.command]
    if record and spec.record_last:
        save_last_action(argv)
    json_mode = getattr(args, "json", False)
    if spec.name not in ("last", "mcp"):
        command = spec.command(argv[1:])
        if spec.name in WORKBENCH_COMMANDS:
            command = redact_text(command)
        print(f"==> {command}", file=sys.stderr if json_mode else sys.stdout, flush=True)
    try:
        replay = spec.handler(tc, args)
    except (RuntimeError, OSError, ValueError, subprocess.SubprocessError) as exc:
        if json_mode:
            message = redact_text(str(exc)) if spec.name in WORKBENCH_COMMANDS else str(exc)
            print(json.dumps({"ok": False, "errors": [message]}, ensure_ascii=False))
        raise
    if replay:
        dispatch(tc, replay, record=False)


def main() -> None:
    try:
        dispatch(detect_toolchain(), sys.argv[1:])
    except (RuntimeError, OSError, ValueError, subprocess.SubprocessError) as err:
        message = redact_text(str(err)) if sys.argv[1:2] and sys.argv[1] in WORKBENCH_COMMANDS else str(err)
        print(f"错误: {message}", file=sys.stderr)
        sys.exit(1)
    except KeyboardInterrupt:
        sys.exit(130)
