#!/usr/bin/env bash
set -euo pipefail
script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
gui_dir="$(dirname -- "$script_dir")"
modes="${ZERO_APK_MODES:-release debug}"
abi="${ZERO_ANDROID_ABI:-arm64-v8a}"
for mode in $modes; do
    case "$mode" in
        debug) ;;
        release)
            if [[ "$abi" != arm64-v8a ]]; then
                echo "release APK strictly requires arm64-v8a" >&2
                exit 1
            fi ;;
        *) echo "Unsupported APK mode: $mode (expected debug or release)" >&2; exit 1 ;;
    esac
done
case "$abi" in
    arm64-v8a)
        goarch=arm64
        ndk_clang=aarch64-linux-android24-clang
        flutter_platform=android-arm64 ;;
    x86_64)
        goarch=amd64
        ndk_clang=x86_64-linux-android24-clang
        flutter_platform=android-x64 ;;
    *) echo "Unsupported Android ABI: $abi" >&2; exit 1 ;;
esac
export ZERO_ANDROID_ABI="$abi"
source "$gui_dir/tool/dev-env.sh"
# Every APK is built from current native sources unless explicitly skipped for fast Dart-only iteration.
jni_dir="$gui_dir/app/android/app/src/main/jniLibs/$abi"
if [[ "${ZERO_SKIP_NATIVE:-0}" == "1" ]]; then
    if [[ ! -f "$jni_dir/libzero.so" || ! -f "$jni_dir/libzeroremux.so" ]]; then
        echo "ZERO_SKIP_NATIVE=1 requires existing $jni_dir/libzero.so and libzeroremux.so" >&2
        exit 1
    fi
    echo "Skipping native rebuild (ZERO_SKIP_NATIVE=1)"
else
    "$gui_dir/scripts/build-android-remux.sh"
    CC="$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/linux-x86_64/bin/$ndk_clang" \
    CGO_ENABLED=1 GOOS=android GOARCH="$goarch" \
    "$gui_dir/scripts/build-lib.sh" "$jni_dir/libzero.so"
fi
mkdir -p "$GRADLE_USER_HOME/init.d"
init_link="$GRADLE_USER_HOME/init.d/zero-beat-maven.gradle"
if [[ -e "$init_link" && ! -L "$init_link" ]]; then
    if ! cmp -s "$gui_dir/tool/dev-env-maven.init.gradle" "$init_link"; then
        echo "Existing Gradle init file differs: $init_link" >&2
        exit 1
    fi
elif [[ -L "$init_link" ]] && [[ "$(basename -- "$(readlink -- "$init_link")")" != dev-env-maven.init.gradle ]]; then
    echo "Existing Gradle init link belongs to another configuration: $init_link" >&2
    exit 1
fi
ln -sfn "$gui_dir/tool/dev-env-maven.init.gradle" "$init_link"
cd "$gui_dir/app"
readelf_bin="$ANDROID_NDK_HOME/toolchains/llvm/prebuilt/linux-x86_64/bin/llvm-readelf"
zipalign_bin="${ZERO_ZIPALIGN:-$ANDROID_HOME/build-tools/36.0.0/zipalign}"
if [[ ! -x "$zipalign_bin" ]]; then
    zipalign_bin="$(ls -1 "$ANDROID_HOME"/build-tools/*/zipalign 2>/dev/null | sort -V | tail -n 1 || true)"
fi
if [[ ! -x "$zipalign_bin" ]]; then
    echo "zipalign not found under $ANDROID_HOME/build-tools" >&2
    exit 1
fi

out_dir="${ZERO_APK_OUT_DIR:-}"
apk_ver="${ZERO_APK_VERSION:-}"
if [[ -n "$out_dir" ]]; then
    mkdir -p "$out_dir"
    if [[ -z "$apk_ver" ]]; then
        apk_ver="$(sed -nE 's/^version:[[:space:]]*([^+[:space:]]+).*/\1/p' "$gui_dir/app/pubspec.yaml" | head -n 1)"
    fi
fi

for mode in $modes; do
    if [[ "$mode" == debug ]]; then
        export ZERO_ANDROID_DEBUG_ABI="$abi"
    else
        unset ZERO_ANDROID_DEBUG_ABI
    fi
    extra_args=()
    if [[ "${ZERO_FLUTTER_NO_PUB:-0}" == "1" ]]; then
        extra_args+=(--no-pub)
    fi
    if [[ -n "${ZERO_FLUTTER_DART_DEFINES:-}" ]]; then
        for def in ${ZERO_FLUTTER_DART_DEFINES//,/ }; do
            [[ -n "$def" ]] && extra_args+=(--dart-define="$def")
        done
    fi
    if [[ -n "${ZERO_FLUTTER_BUILD_ARGS:-}" ]]; then
        # shellcheck disable=SC2206
        extra_args+=(${ZERO_FLUTTER_BUILD_ARGS})
    fi
    flutter --no-version-check build apk --"$mode" --target-platform "$flutter_platform" "${extra_args[@]}"
    apk_path="$gui_dir/app/build/app/outputs/flutter-apk/app-$mode.apk"
    python3 "$gui_dir/scripts/check-apk.py" "$apk_path" \
      --abi "$abi" \
      --readelf "$readelf_bin" \
      --zipalign "$zipalign_bin"
    if [[ -n "$out_dir" ]]; then
        name="zero-beat-gui-${apk_ver}-${flutter_platform}-${mode}.apk"
        cp "$apk_path" "$out_dir/$name"
        (cd "$out_dir" && sha256sum "$name" > "$name.sha256")
    fi
done
