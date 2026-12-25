#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/pm-ocr.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
sdk=$(xcrun --sdk macosx --show-sdk-path)

for arch in arm64 x86_64; do
    xcrun swiftc -Osize -whole-module-optimization -target "$arch-apple-macosx13.0" \
        -sdk "$sdk" -module-cache-path "$work/modules-$arch" \
        "$root/helper/macos/main.swift" -o "$work/$arch"
done
xcrun lipo -create "$work/arm64" "$work/x86_64" -output "$work/pm-ocr"
xcrun strip -x "$work/pm-ocr"
chmod 0755 "$work/pm-ocr"
codesign --force --sign - "$work/pm-ocr"
codesign --verify --strict --all-architectures "$work/pm-ocr"
mkdir -p "$root/internal/ocr/assets"
stage=$(mktemp "$root/internal/ocr/assets/pm-ocr.XXXXXXXX")
trap 'rm -rf "$work"; rm -f "$stage"' EXIT
install -m 0755 "$work/pm-ocr" "$stage"
mv -f "$stage" "$root/internal/ocr/assets/pm-ocr"
