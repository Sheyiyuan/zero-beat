"""Command-line options shared by the TTY and direct command paths."""
from __future__ import annotations

import argparse
from pathlib import Path

from ..core.actions import commands as command_specs
from ..core.config import DEFAULT_CONTROL_PORT, DEFAULT_MEDIA_PORT, DEFAULT_PROXY_PORT, ISOLATED_ROOT
from ..launcher.android import ABIS
from ..proxy.faults import BUILTIN_PRESETS


def positive(value: str) -> int:
    number = int(value)
    if number <= 0:
        raise argparse.ArgumentTypeError("expected a positive integer")
    return number


def even_port(value: str) -> int:
    port = positive(value)
    if port % 2 or port >= 65535:
        raise argparse.ArgumentTypeError("expected an even port between 2 and 65534")
    return port


def define(value: str) -> str:
    if "=" not in value or value.startswith("="):
        raise argparse.ArgumentTypeError("expected KEY=VALUE")
    return value


def start_options(parser: argparse.ArgumentParser, *, emulator: bool) -> None:
    modes = ["auto", "host", "guest"]
    if emulator:
        modes.append("swiftshader_indirect")
    parser.add_argument("--gpu", choices=modes, default="auto")
    parser.add_argument("--avd")
    parser.add_argument("--headless", "--no-window", action="store_true")
    parser.add_argument("--timeout", type=positive, default=180, help="seconds (default 180)")


def emulator_options(parser: argparse.ArgumentParser) -> None:
    actions = parser.add_subparsers(dest="action", required=True)
    for name in ("list", "start", "stop", "status", "theme", "shot"):
        sub = actions.add_parser(name, allow_abbrev=False)
        sub.add_argument("--json", action="store_true")
        if name == "start":
            start_options(sub, emulator=True)
            sub.add_argument("--port", type=even_port)
            sub.add_argument("--reverse", action="append", nargs="+", metavar="SPEC",
                             help="tcp:19793:tcp:19793 or tcp:19793 tcp:19793 (repeatable)")
            sub.add_argument("--fresh", action="store_true")
        elif name == "stop":
            targets = sub.add_mutually_exclusive_group()
            targets.add_argument("--serial", help="explicit emulator-* serial")
            targets.add_argument("--all", action="store_true", help="stop all managed emulators (default)")
        elif name in ("theme", "shot"):
            sub.add_argument("--serial")
            if name == "theme":
                sub.add_argument("theme", choices=("light", "dark"))
            else:
                sub.add_argument("--out", type=Path)


def service_port(value: str) -> int:
    port = int(value)
    if not 0 <= port <= 65535:
        raise argparse.ArgumentTypeError("expected a port between 0 and 65535")
    return port


WORKBENCH_COMMANDS = {
    "proxy": ("start", "presets"), "media": ("start", "list"), "bench": ("start",),
    "snapshot": ("create", "list", "rollback"), "timeline": ("list", "clear"),
}


def workbench_options(parser: argparse.ArgumentParser, command: str) -> None:
    actions = parser.add_subparsers(dest="action", required=True)
    for action in WORKBENCH_COMMANDS[command]:
        sub = actions.add_parser(action, allow_abbrev=False)
        sub.add_argument("--json", action="store_true")
        if action == "start":
            sub.add_argument("--host", default="127.0.0.1")
            if command == "bench":
                sub.add_argument("--control-port", type=service_port, default=DEFAULT_CONTROL_PORT)
                for name in ("control", "proxy", "media"):
                    sub.add_argument(f"--no-{name}", action="store_true")
                sub.add_argument("--proxy-port", type=service_port, default=DEFAULT_PROXY_PORT)
                sub.add_argument("--media-port", type=service_port, default=DEFAULT_MEDIA_PORT)
                sub.add_argument("--reverse-emulator", action="store_true")
                sub.add_argument("--serial")
            else:
                default = DEFAULT_PROXY_PORT if command == "proxy" else DEFAULT_MEDIA_PORT
                sub.add_argument("--port", type=service_port, default=default)
            if command in ("proxy", "bench"):
                sub.add_argument("--mode", choices=("passthrough", "dry-run"), default="passthrough")
                sub.add_argument("--preset", choices=BUILTIN_PRESETS, action="append", default=[])
            if command == "proxy":
                sub.add_argument("--upstream", metavar="ID=URL", type=define, action="append", default=[])
                sub.add_argument("--dry-run-file", type=Path, help="JSON array of scripted responses")
        if command == "snapshot":
            sub.add_argument("--target", type=Path, default=ISOLATED_ROOT)
            sub.add_argument("--allow-repo-root", action="store_true")
            if action == "create":
                sub.add_argument("--reason", default="manual")
            elif action == "rollback":
                sub.add_argument("snapshot_id")
            else:
                sub.add_argument("--limit", type=positive, default=30)
        if command == "timeline" and action == "list":
            sub.add_argument("--limit", type=positive, default=50)
            sub.add_argument("--kind", metavar="PREFIX")


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="./zb", allow_abbrev=False)
    commands = parser.add_subparsers(dest="command", required=True)
    for name, action in command_specs().items():
        sub = commands.add_parser(name, description=action.summary, allow_abbrev=False)
        if name in ("daemon", "tui", "status"):
            sub.add_argument("--isolated", action="store_true")
        if name in ("daemon", "tui"):
            sub.add_argument("--rebuild", action="store_true")
        if name == "daemon":
            sub.add_argument("action", nargs="?", choices=("start", "stop", "restart", "status", "logs"))
            sub.add_argument("--fg", "--foreground", dest="foreground", action="store_true")
        elif name == "tui":
            sub.add_argument("--daemon", dest="with_daemon", action="store_true")
        elif name in ("apk", "debug"):
            sub.add_argument("--mode", choices=("debug", "release"))
            sub.add_argument("--abi", choices=ABIS)
            sub.add_argument("--serial")
            sub.add_argument("--fast", "--skip-native", action="store_true")
            sub.add_argument("--force-semantics", action="store_true")
            sub.add_argument("--offline", action="store_true")
            sub.add_argument("--no-pub", action="store_true")
            sub.add_argument("--rebuild-native", action="store_true")
            if name == "apk":
                sub.add_argument("variant", nargs="?", choices=("debug", "release"))
                sub.add_argument("--install", action="store_true")
                sub.add_argument("--install-only", action="store_true")
                sub.add_argument("--launch", action="store_true")
            else:
                sub.add_argument("action", nargs="?", choices=("run", "logcat", "a11y"))
                sub.add_argument("--all", action="store_true")
        elif name == "mcp":
            transport = sub.add_mutually_exclusive_group()
            transport.add_argument("--url", help="forward to a running /mcp endpoint")
            transport.add_argument("--standalone", action="store_true", help="skip local server discovery")
            sub.add_argument("--target", type=Path, default=ISOLATED_ROOT, help="standalone snapshot directory")
        elif name == "emulator":
            emulator_options(sub)
        elif name in WORKBENCH_COMMANDS:
            workbench_options(sub, name)
        elif name == "flutter-shot":
            sub.add_argument("test_file")
            sub.add_argument("--serial")
            sub.add_argument("--out-dir", type=Path)
            sub.add_argument("--theme", choices=("light", "dark", "both"), default="light")
            start_options(sub, emulator=False)
            sub.add_argument("--keep-emulator", action="store_true")
            sub.add_argument("--no-pub", action="store_true")
            sub.add_argument("--dart-define", action="append", type=define, default=[])
            sub.add_argument("--json", action="store_true")
    args = parser.parse_args(argv)
    if args.command == "emulator" and args.action == "start":
        args.reverse = [" ".join(parts) for parts in args.reverse or []]
    return args
