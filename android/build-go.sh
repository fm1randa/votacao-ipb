#!/usr/bin/env bash
# Compila o motor Go (BLE + Web/LAN + SQLite) + shim JNI como libvotacao_ble.so
# para Android (arm64-v8a e armeabi-v7a, compatível com Android 8..16).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
JNILIBS="$ROOT/android/app/src/main/jniLibs"
API=26
LDFLAGS="-s -w"
if [ -n "${VERSION:-}" ]; then
  LDFLAGS="$LDFLAGS -X votacao-ipb/internal/web.Version=$VERSION"
fi

find_ndk() {
  for cand in "${ANDROID_NDK_HOME:-}" "${ANDROID_NDK_LATEST_HOME:-}" "${ANDROID_NDK_ROOT:-}"; do
    if [ -n "$cand" ] && [ -d "$cand" ]; then
      echo "$cand"
      return
    fi
  done
  local sdk="${ANDROID_HOME:-${ANDROID_SDK_ROOT:-$HOME/Library/Android/sdk}}"
  if [ -d "$sdk/ndk" ]; then
    ls -d "$sdk/ndk"/* 2>/dev/null | sort -V | tail -n 1
    return
  fi
  return 1
}

NDK="$(find_ndk || true)"
if [ -z "$NDK" ] || [ ! -d "$NDK" ]; then
  echo "ERRO: Android NDK não encontrado. Defina ANDROID_NDK_HOME ou instale via sdkmanager." >&2
  exit 1
fi

HOST_TAG="$(ls "$NDK/toolchains/llvm/prebuilt" | head -n 1)"
BIN="$NDK/toolchains/llvm/prebuilt/$HOST_TAG/bin"

build_abi() {
  local abi="$1" goarch="$2" goarm="$3" cc="$4"
  local outdir="$JNILIBS/$abi"
  mkdir -p "$outdir"
  echo "==> Android $abi (GOARCH=$goarch)"
  (cd "$ROOT" && \
    CGO_ENABLED=1 GOOS=android GOARCH="$goarch" GOARM="$goarm" \
    CC="$BIN/$cc" \
    go build -buildmode=c-shared -trimpath -ldflags "$LDFLAGS" \
      -o "$outdir/libvotacao_ble.so" ./gobridge)
  rm -f "$outdir/libvotacao_ble.h"
}

build_abi arm64-v8a   arm64 "" aarch64-linux-android${API}-clang
build_abi armeabi-v7a arm   7  armv7a-linux-androideabi${API}-clang

echo "ok: $JNILIBS"
