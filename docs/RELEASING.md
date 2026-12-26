# Releasing ProjectManager

Everything is in one public repository, `MShokry/ProjectManager`: the code, and under
Releases the programs. People download from there and updates come from there.

Go is not on PATH here. In every new terminal, first:
`export PATH="$HOME/sdk/go1.27.5/bin:$PATH"`

## Set up once

1. The repository must be public, or nobody else can download or update.
2. In the project folder run `go run ./cmd/pmrelease keygen`. The private key goes to
   `~/.projectmanager-release/signing.key`; the public key goes into
   `internal/update/release.json`.
3. Back up the private key in the Apple Passwords app (it syncs, encrypted, through iCloud):
   `pbcopy < ~/.projectmanager-release/signing.key`, then Passwords, New, paste it into the
   notes of an entry called "ProjectManager signing key", then `pbcopy < /dev/null`.
   Never put it in iCloud Drive, a repository, a chat or an e-mail.
4. Commit `internal/update/release.json`. Programs built before this step cannot update
   themselves, so do it before giving the program to people.

## Publish each version

1. Commit everything and push. Write the notes in a text file outside the project, for example
   `~/Desktop/notes.txt`: a few plain lines that users will read.
2. `scripts/release.sh 0.3.1 ~/Desktop/notes.txt` (a higher number each time, without `v`).
   It tests, builds, signs the list of files, and uploads nothing.
3. `scripts/package.sh 0.3.1` makes the three zip files for people.
4. `git tag -a v0.3.1 -m "ProjectManager 0.3.1" && git push origin main v0.3.1`
5. `scripts/publish.sh 0.3.1 ~/Desktop/notes.txt` uploads the eight files over SSH to a
   temporary branch. GitHub Actions checks them, creates the release and deletes the branch.
   Then look at the Releases page. For the first minute after that, "Check now" in the
   program can still answer 404.

For Windows only, run step 2 as
`PM_TARGETS=windows/amd64 scripts/release.sh VERSION NOTES_FILE`; the other steps do not change.
Mac programs are then not offered the version, and "Check now" on a Mac says there is no download
for this platform. The latest release then has no Mac zip, so point Mac users to an earlier one.

By hand instead of step 5: Releases, Draft a new release, tag `v0.3.1`, drop in every file of
`dist/release/0.3.1/`, publish as the latest release. The files `pm-*`, `manifest.json` and
`manifest.json.sig` serve the updates; the zip files are for people.

People choose the zip for their system: `windows`, `mac-apple` (M1 and later) or `mac-intel`.

## What the signatures do

ProjectManager's release key protects updates by authenticating the list of
programs and their checksums. Set `PM_CODESIGN_IDENTITY` for Apple Developer ID
signing and `PM_NOTARY_PROFILE` to submit the signed programs for notarization.
Set `PM_WINDOWS_SIGN` to the path of a Windows signing command or wrapper that
takes the executable path as its argument. Apple signing and notarization and
Microsoft-trusted signing remove the corresponding system warnings when the
platform accepts the signature. ProjectManager's update signature is separate.

If you lose the private key, existing installations will only accept releases
signed with the lost key. Generate a new key and have users install a new build
manually. If the key leaks, anyone with it can sign releases those installations
will trust. Secure the download account, alert users, rotate the key and have
users manually install a build with the new public key.
