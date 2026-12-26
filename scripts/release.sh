#!/bin/sh
set -eu
if [ "$#" -ne 2 ]; then
    echo "Usage: scripts/release.sh VERSION NOTES_FILE" >&2
    exit 1
fi
version=$1
case $2 in
    /*) notes=$2 ;;
    *) notes=$PWD/$2 ;;
esac
cd "$(dirname "$0")/.."
GO=${GO:-go}
key=${PM_RELEASE_KEY:-"$HOME/.projectmanager-release/signing.key"}
export CGO_ENABLED=0 GOPROXY=off GOTOOLCHAIN=local
# PM_TARGETS=windows/amd64 makes a release for Windows only. Computers of a
# system that is left out are not offered this version.
targets=${PM_TARGETS:-darwin/arm64 darwin/amd64 windows/amd64}
if [ -n "$(git status --porcelain)" ]; then
    echo "Commit the release source and release.json before building." >&2
    exit 1
fi
test -f "$notes"
work=$(mktemp -d)
stage=
trap 'rm -rf "$work"; if [ -n "$stage" ]; then rm -rf "$stage"; fi' EXIT
trap 'exit 1' HUP INT TERM
export PM_HOME="$work/home"
"$GO" run ./cmd/pmrelease check --version "$version" --key "$key"
"$GO" vet ./...
"$GO" test ./...
dir="dist/release/$version"
mkdir -p dist/release
if [ -e "$dir" ]; then
    echo "Release output already exists: $dir" >&2
    exit 1
fi
stage=$(mktemp -d "dist/release/.build-XXXXXXXX")
for target in $targets; do
    os=${target%/*}
    arch=${target#*/}
    bin="$stage/pm-$os-$arch"
    if [ "$os" = windows ]; then bin="$bin.exe"; fi
    GOOS=$os GOARCH=$arch "$GO" build -trimpath -ldflags "-s -w -X main.version=$version" -o "$bin" ./cmd/pm
    if [ "$os" = darwin ]; then
        if [ -n "${PM_CODESIGN_IDENTITY:-}" ]; then
            codesign --force --options runtime --timestamp --sign "$PM_CODESIGN_IDENTITY" "$bin"
        fi
        if [ -n "${PM_NOTARY_PROFILE:-}" ]; then
            archive="$work/$(basename "$bin").zip"
            ditto -c -k "$bin" "$archive"
            xcrun notarytool submit --wait --keychain-profile "$PM_NOTARY_PROFILE" "$archive"
        fi
    elif [ -n "${PM_WINDOWS_SIGN:-}" ]; then
        "$PM_WINDOWS_SIGN" "$bin"
    fi
done
"$GO" run ./cmd/pmrelease manifest --version "$version" --notes "$notes" --dir "$stage" --targets "$targets" --key "$key"
mv "$stage" "$dir"
stage=
repo=$(sed -n 's/.*"repo"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' internal/update/release.json)
printf 'Upload these files to https://github.com/%s/releases/tag/v%s\n' "$repo" "$version"
ls "$dir"/pm-* "$dir"/manifest.json*
