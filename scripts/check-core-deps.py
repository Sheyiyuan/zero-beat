#!/usr/bin/env python3
"""Enforce the portable core boundary on every supported Go target."""
import os
from pathlib import Path
import subprocess

HOST_SUFFIXES = ('/sysmedia', '/tray', '/notify', '/audio', '/audio/dsp', '/daemon')
FORBIDDEN_DEPS = (
    'zero-beat/tui',
    'zero-beat/mobile',
    'bubbletea',
    'lipgloss',
    'ebitengine/oto',
    'godbus/dbus',
    'zero-beat/core/sysmedia',
    'zero-beat/core/tray',
    'zero-beat/core/notify',
    'zero-beat/core/audio',
    'zero-beat/core/daemon',
)

root = Path(__file__).resolve().parent.parent
for target in ('linux', 'darwin', 'windows', 'android'):
    env = dict(os.environ, GOOS=target, GOARCH='arm64', CGO_ENABLED='0')
    packages = subprocess.check_output([os.environ.get('GO', 'go'), 'list', './core/...'],
                                       cwd=root, env=env, text=True).splitlines()
    # Host/daemon adapters (sysmedia, tray, notify, audio, daemon) are Linux-first runtime
    # packages in v1. Portable core packages must never depend on them or UI/OS deps.
    portable = [p for p in packages if not any(p.endswith(s) for s in HOST_SUFFIXES)]
    deps = subprocess.check_output([os.environ.get('GO', 'go'), 'list', '-deps', *portable],
                                   cwd=root, env=env, text=True)
    forbidden = [p for p in deps.splitlines() if any(s in p for s in FORBIDDEN_DEPS)]
    if forbidden:
        raise SystemExit(f'{target}: forbidden core dependencies: {forbidden}')
    if target == 'linux':
        subprocess.run([os.environ.get('GO', 'go'), 'build', './core/...'],
                       cwd=root, env=env, check=True)
    else:
        adapters = subprocess.check_output([os.environ.get('GO', 'go'), 'list', '-deps', './core/sysmedia', './core/tray', './core/notify'],
                                           cwd=root, env=env, text=True)
        if 'godbus/dbus' in adapters:
            raise SystemExit(f'{target}: Linux D-Bus leaked into platform stub')
        subprocess.run([os.environ.get('GO', 'go'), 'build', *portable, './core/sysmedia', './core/tray', './core/notify'],
                       cwd=root, env=env, check=True)
    print(f'{target}: core dependency boundary and build passed')
