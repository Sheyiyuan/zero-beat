#!/bin/sh
# Build libzero.so / libzero.dylib from cmd/lib.
# Android 15+ 16 KB pages need the linker flag below. This script does not build an APK.
set -eu
cd "$(dirname "$0")/.."
out="${1:-build/libzero.so}"
mkdir -p "$(dirname "$out")"
export CGO_ENABLED=1

core_ver="${ZERO_CORE_VERSION:-}"
if [ -z "$core_ver" ] && command -v git >/dev/null 2>&1; then
	core_ver="$(git describe --tags --always --dirty 2>/dev/null || git describe --tags --abbrev=0 2>/dev/null || true)"
	core_ver="${core_ver#v}"
fi

gui_ver="${ZERO_GUI_VERSION:-}"
if [ -z "$gui_ver" ] && [ -f app/pubspec.yaml ]; then
	gui_ver="$(sed -n 's/^version:[[:space:]]*//p' app/pubspec.yaml | head -n 1 | sed 's/[[:space:]]*#.*$//; s/[[:space:]]*$//')"
fi

# -s -w belong to the Go linker. The page-size flag must reach the external linker.
extld="${ZERO_LIB_EXTLDFLAGS:--Wl,-z,max-page-size=16384}"
ldflags="-s -w -extldflags=${extld}"
if [ -n "$core_ver" ]; then
	ldflags="${ldflags} -X github.com/sheyiyuan/zero-beat/core/session.CoreVersion=${core_ver}"
fi
if [ -n "$gui_ver" ]; then
	ldflags="${ldflags} -X github.com/sheyiyuan/zero-beat/mobile/rpc.GUIVersion=${gui_ver}"
fi
exec "${GO:-go}" build -buildmode=c-shared -ldflags "$ldflags" -o "$out" ./cmd/lib
