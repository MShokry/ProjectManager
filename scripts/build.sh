#!/bin/sh
# Builds pm for macOS (Apple silicon and Intel) and Windows into dist/.
# Uses the go command on PATH; set GO to use another one. No CGO.
set -eu
cd "$(dirname "$0")/.."
GO="${GO:-go}"
VERSION="${VERSION:-0.1.0}"
export CGO_ENABLED=0
mkdir -p dist
for target in darwin/arm64 darwin/amd64 windows/amd64; do
	os=${target%/*}
	arch=${target#*/}
	out="dist/pm-$os-$arch"
	if [ "$os" = windows ]; then out="$out.exe"; fi
	GOOS=$os GOARCH=$arch "$GO" build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$out" ./cmd/pm
	bytes=$(wc -c <"$out" | tr -d ' ')
	echo "$out  $((bytes / 1048576)) MiB ($bytes bytes)"
done
