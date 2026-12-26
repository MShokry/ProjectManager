#!/bin/sh
# Packs the programs of one release for people: program, guide, sample files, licences.
# Usage: scripts/package.sh VERSION [FOLDER]   (default folder: dist/release/VERSION)
set -eu
version=${1:?Usage: scripts/package.sh VERSION [FOLDER]}
cd "$(dirname "$0")/.."
root=$PWD
dir=${2:-dist/release/$version}
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
made=0
for pair in darwin-arm64:mac-apple darwin-amd64:mac-intel windows-amd64.exe:windows; do
    program=pm-${pair%%:*}
    name=ProjectManager-$version-${pair#*:}.zip
    test -f "$dir/$program" || continue # a system left out of this release
    made=1
    work=$(mktemp -d)
    top=$work/ProjectManager
    mkdir -p "$top/cedar-tower" "$top/clinic"
    cp "$dir/$program" LICENSE THIRD_PARTY_NOTICES.md "$top/"
    cp examples/cedar-tower/* "$top/cedar-tower/"
    cp testdata/pmcase/docs/* "$top/clinic/"
    # Notepad needs the mark to show Arabic.
    { printf '\357\273\277'; cat docs/TESTERS-AR.md; } > "$top/README-AR.txt"
    (cd "$work" && zip -qr -9 package.zip ProjectManager)
    cp "$work/package.zip" "$dir/$name"
    cd "$root"
    echo "$dir/$name"
done
test "$made" = 1 || { echo "No program in $dir" >&2; exit 1; }
