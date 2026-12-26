#!/bin/sh
# Publishes a built and signed release on GitHub. Needs only the SSH access that
# "git push" uses: the files go to a temporary branch, GitHub Actions turns them
# into the release of the tag and deletes the branch.
# Usage: scripts/publish.sh VERSION NOTES_FILE   (after release.sh and package.sh)
set -eu
if [ "$#" -ne 2 ]; then
    echo "Usage: scripts/publish.sh VERSION NOTES_FILE" >&2
    exit 1
fi
version=$1
case $2 in
    /*) notes=$2 ;;
    *) notes=$PWD/$2 ;;
esac
cd "$(dirname "$0")/.."
dir=$PWD/dist/release/$version
test -f "$notes"
for f in manifest.json manifest.json.sig; do
    test -f "$dir/$f" || { echo "Missing $dir/$f" >&2; exit 1; }
done
# Each program that was built needs its zip file.
made=0
for pair in darwin-arm64:mac-apple darwin-amd64:mac-intel windows-amd64.exe:windows; do
    test -f "$dir/pm-${pair%%:*}" || continue
    made=1
    test -f "$dir/ProjectManager-$version-${pair#*:}.zip" || { echo "Missing the zip of ${pair#*:}" >&2; exit 1; }
done
test "$made" = 1 || { echo "No program in $dir" >&2; exit 1; }
origin=$(git remote get-url origin)
git ls-remote --exit-code --tags origin "refs/tags/v$version" >/dev/null || {
    echo "Push the tag first: git tag -a v$version -m \"ProjectManager $version\" && git push origin v$version" >&2
    exit 1
}
work=$(mktemp -d)
git init -q "$work"
mkdir -p "$work/files" "$work/.github/workflows"
cp "$dir"/* "$work/files/"
cp "$notes" "$work/notes.txt"
cat > "$work/.github/workflows/publish.yml" <<'YAML'
name: Publish release
on:
  push:
    branches: ['publish/**']
permissions:
  contents: write
jobs:
  publish:
    runs-on: ubuntu-latest
    timeout-minutes: 10
    steps:
      - uses: actions/checkout@v4
      - name: Check the files, create the release, delete this branch
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          set -eu
          version=${GITHUB_REF_NAME#publish/}
          python3 - "$version" <<'PY'
          import hashlib, json, sys
          m = json.load(open('files/manifest.json'))
          assert m['version'] == sys.argv[1], 'version'
          for f in m['files']:
              data = open('files/' + f['name'], 'rb').read()
              assert len(data) == f['size'] and hashlib.sha256(data).hexdigest() == f['sha256'], f['name']
          PY
          gh release create "v$version" files/* --verify-tag --latest --title "ProjectManager $version" --notes-file notes.txt
          gh api -X DELETE "repos/$GITHUB_REPOSITORY/git/refs/heads/$GITHUB_REF_NAME"
YAML
cd "$work"
git config user.name "ProjectManager release"
git config user.email "release@users.noreply.github.com"
git add -A
git commit -qm "Files of $version"
git push "$origin" "HEAD:refs/heads/publish/$version"
echo "Uploaded. GitHub is creating the release; look in a minute at the Releases page of the repository."
