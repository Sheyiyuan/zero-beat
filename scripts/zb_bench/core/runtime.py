"""Shared DevBench services, local daemon access and screenshot gallery."""
from __future__ import annotations

import json
from pathlib import Path
import re
import socket
import subprocess
import sys
from threading import RLock

from .config import (
    BIN_ZERO, DEFAULT_CONTROL_PORT, DEFAULT_MEDIA_PORT, DEFAULT_PROXY_PORT, ISOLATED_ROOT,
    STATE_DIR, build_isolated_env, detect_toolchain,
)
from .events import EventBus, TIMELINE_PATH
from .redact import redact_value
from .snapshot import SnapshotManager
from ..emulator import manager
from ..media.server import MediaFixtureServer
from ..proxy.faults import FaultEngine
from ..proxy.server import BoundaryProxyServer


class DaemonError(RuntimeError):
    def __init__(self, message, status=502):
        super().__init__(message)
        self.status = status


def daemon_rpc(tc, method, params=None, isolated=False):
    if not isinstance(method, str) or not re.fullmatch(r"[a-zA-Z][\w.-]*", method):
        raise ValueError("Expected an RPC method name")
    if not BIN_ZERO.is_file():
        raise DaemonError("Missing bin/zero. Run make build first.", 503)
    cmd = [str(BIN_ZERO), "rpc", method]
    if params is not None:
        if not isinstance(params, dict):
            raise ValueError("Expected an RPC params object")
        cmd.append(json.dumps(params, ensure_ascii=False, allow_nan=False))
    env = build_isolated_env(tc["env"], isolated)
    if isolated:
        # The daemon checks this override before consulting the XDG directories.
        env["ZERO_DATA_DIR"] = str(ISOLATED_ROOT / "config" / "zero-beat")
    if not _daemon_status(env)["running"]:
        raise DaemonError("Daemon offline. Start it with ./zb daemon start"
                          + (" --isolated" if isolated else ""), 503)
    try:
        proc = subprocess.run(cmd, env=env, capture_output=True, text=True,
                              stdin=subprocess.DEVNULL, timeout=30)
    except (OSError, subprocess.TimeoutExpired) as exc:
        raise DaemonError("Cannot reach the local daemon via bin/zero", 503) from exc
    if proc.returncode:
        raise DaemonError("Daemon offline or RPC failed. Check ./zb daemon status.")
    try:
        return json.loads(proc.stdout)
    except ValueError as exc:
        raise DaemonError("Invalid JSON from bin/zero rpc") from exc


def _daemon_status(env):
    # Calling "zero rpc core.info" can launch the daemon. Inspection must be passive.
    home = Path(env.get("HOME") or Path.home())
    base = (home / "Library/Application Support" if sys.platform == "darwin"
            else Path(env.get("XDG_CONFIG_HOME") or home / ".config"))
    data = Path(env.get("ZERO_DATA_DIR", "").strip() or base / "zero-beat")
    try:
        with socket.socket(socket.AF_UNIX) as probe:
            probe.settimeout(0.3)
            probe.connect(str(data / "control.sock"))
    except (OSError, AttributeError):
        return dict(running=False, available=BIN_ZERO.is_file())
    return dict(running=True, available=BIN_ZERO.is_file())


def _segment(name):
    return isinstance(name, str) and ".." not in name and re.fullmatch(r"[a-zA-Z0-9_-][\w.-]*", name)


class BenchRuntime:
    def __init__(self, host="127.0.0.1", *, control_port=DEFAULT_CONTROL_PORT,
                 proxy_port=DEFAULT_PROXY_PORT, media_port=DEFAULT_MEDIA_PORT,
                 mode="passthrough", upstreams=None, timeline_path=TIMELINE_PATH,
                 target=ISOLATED_ROOT, shadow_root=STATE_DIR / "shadow-git", allow_repo_root=False,
                 shots_dir=STATE_DIR / "flutter-shots", tc=None):
        self._lock = RLock()
        self._gallery_lock = RLock()
        self.shots_dir = Path(shots_dir).resolve()
        self.tc = tc or detect_toolchain()
        self._control_port = control_port
        self.control = None
        self.event_bus = EventBus(timeline_path)
        self.fault_engine = FaultEngine(mode)
        self.media = MediaFixtureServer(host, media_port, self.event_bus)
        self.proxy = BoundaryProxyServer(host, proxy_port, upstreams=upstreams,
                                         event_bus=self.event_bus, fault_engine=self.fault_engine)
        self._local_media = "media" not in (upstreams or {})
        self.snapshots = SnapshotManager(target, shadow_root=shadow_root, event_bus=self.event_bus,
                                         allow_repo_root=allow_repo_root)

    @property
    def control_port(self):
        return self.control.port if self.control else self._control_port

    def attach_control(self, service):
        with self._lock:
            if self.control and self.control.running:
                raise RuntimeError("Control service already running")
            self.control = service

    def start_services(self, *, control=False, proxy=True, media=True):
        with self._lock:
            started = []
            try:
                if media and not self.media.running:
                    started.append(self.media.start())
                    if self._local_media:
                        self.proxy.upstreams["media"] = self.media.base_url
                if proxy and not self.proxy.running:
                    started.append(self.proxy.start())
                if control and self.control is None:
                    from ..control.server import ControlServer
                    ControlServer(self, port=self.control_port)
                if control and not self.control.running:
                    started.append(self.control.start())
            except BaseException:
                for service in reversed(started):
                    service.stop()
                raise
            return self.status()

    def stop_services(self):
        with self._lock:
            if self.control:
                self.control.stop()
            self.proxy.stop()
            self.media.stop()

    def status(self):
        with self._lock:
            def describe(service):
                return dict(host=service.host, port=service.port, running=service.running,
                            url=service.base_url)

            control = describe(self.control) if self.control else dict(
                host="127.0.0.1", port=self.control_port, running=False,
                url=f"http://127.0.0.1:{self.control_port}")
            return dict(control_port=self.control_port, control=control, proxy=describe(self.proxy),
                        media=describe(self.media), faults=self.fault_engine.snapshot_state(),
                        target=str(self.snapshots.target))

    def combined_status(self):
        return dict(**self.status(), emulator_avds=manager.list_avds(self.tc),
                    daemon=_daemon_status(self.tc["env"]), shot_runs_count=len(self.list_shots()))

    def daemon_rpc(self, method, params=None, isolated=False):
        payload = redact_value(dict(method=method, params=params, isolated=isolated))
        try:
            result = daemon_rpc(self.tc, method, params, isolated)
        except DaemonError as exc:
            self.event_bus.emit("daemon.rpc", str(exc), {**payload, "ok": False})
            raise
        self.event_bus.emit("daemon.rpc", method, {**payload, "ok": True})
        return result

    def shot_path(self, run_id, filename):
        if not _segment(run_id) or not _segment(filename) or not filename.endswith(".png"):
            raise ValueError("Expected a run ID and PNG filename")
        path = self.shots_dir / run_id / filename
        if path.resolve() != path or not path.is_file():
            raise FileNotFoundError("Screenshot not found")
        return path

    def _run_info(self, directory):
        path = directory / "manifest.json"
        if not _segment(directory.name) or path.resolve() != path or not path.is_file():
            return None
        data = json.loads(path.read_text(encoding="utf-8"))
        if not isinstance(data, dict) or not isinstance(data.get("shots", []), list):
            return None
        shots = []
        for shot in data.get("shots", []):
            if not isinstance(shot, dict) or not isinstance(shot.get("path"), str):
                continue
            filename = Path(shot["path"]).name
            try:
                self.shot_path(directory.name, filename)
            except (OSError, ValueError):
                continue
            meta = {k: shot[k] for k in ("name", "theme", "width", "height", "captured_at") if k in shot}
            shots.append(dict(**meta, filename=filename,
                              url=f"/api/shots/file/{directory.name}/{filename}"))
        return dict(run_id=directory.name, ok=data.get("ok"), test_file=data.get("test_file"),
                    themes=data.get("themes", []), shots=shots)

    def list_shots(self):
        with self._gallery_lock:
            runs = []
            if self.shots_dir.is_dir():
                for directory in self.shots_dir.iterdir():
                    try:
                        info = self._run_info(directory)
                        if info:
                            runs.append(((directory / "manifest.json").stat().st_mtime_ns, info))
                    except (ValueError, OSError):
                        continue  # A separate CLI run may still be writing its manifest.
            runs.sort(key=lambda item: (item[0], item[1]["run_id"]), reverse=True)
            return [info for _, info in runs]
