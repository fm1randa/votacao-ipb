#!/usr/bin/env bash
# Compila o motor BLE Go (internal/blebridge + internal/bleproto + internal/store)
# como biblioteca estática (c-archive) para iOS (aparelho arm64 + simulador arm64)
# e monta spike/ble/ios/VotacaoBle.xcframework.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT="$ROOT/spike/ble/ios/build/go"
XCF="$ROOT/spike/ble/ios/VotacaoBle.xcframework"
MIN_IOS=17.0
LDFLAGS="-s -w"

build() {
  local sdk="$1" target="$2" dir="$OUT/$3"
  local sysroot cc
  sysroot="$(xcrun --sdk "$sdk" --show-sdk-path)"
  cc="$(xcrun --sdk "$sdk" --find clang)"
  mkdir -p "$dir/include"
  echo "==> iOS $3 ($target)"
  (cd "$ROOT" && \
    CGO_ENABLED=1 GOOS=ios GOARCH=arm64 \
    CC="$cc" \
    CGO_CFLAGS="-isysroot $sysroot -target $target -fembed-bitcode=off" \
    CGO_LDFLAGS="-isysroot $sysroot -target $target" \
    go build -buildmode=c-archive -trimpath -ldflags "$LDFLAGS" \
      -o "$dir/libvotacao_ble.a" ./spike/ble/cbridge)
  cat > "$dir/include/module.modulemap" <<'EOF'
module VotacaoBle {
    header "libvotacao_ble.h"
    link "resolv"
    export *
}
EOF
  mv "$dir/libvotacao_ble.h" "$dir/include/"
}

rm -rf "$OUT" "$XCF"
build iphoneos        "arm64-apple-ios$MIN_IOS"           ios-arm64
build iphonesimulator "arm64-apple-ios$MIN_IOS-simulator" ios-arm64-simulator

xcodebuild -create-xcframework \
  -library "$OUT/ios-arm64/libvotacao_ble.a"           -headers "$OUT/ios-arm64/include" \
  -library "$OUT/ios-arm64-simulator/libvotacao_ble.a" -headers "$OUT/ios-arm64-simulator/include" \
  -output "$XCF"

echo "ok: $XCF"
