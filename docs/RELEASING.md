# Releasing ProjectManager

## Set up once

1. Create the public GitHub repository `mshokry/projectmanager-app` for downloads.
   Keep the source and the private key out of that repository.
2. In the source checkout, run `go run ./cmd/pmrelease keygen`. This saves the
   private key in `~/.projectmanager-release/signing.key` and puts the public key
   in `internal/update/release.json`. Use `--key FILE` to choose a different path.
3. Back up the private key securely, separately from the source checkout and this
   computer. Commit `internal/update/release.json` in the source repository.

## Publish each version

1. Commit the release source and write a plain-text notes file. Choose a semantic
   version greater than the last release, without the `v` prefix.
2. Run `scripts/release.sh 0.2.0 /path/to/notes.txt` from a clean checkout using
   the project Go toolchain. If the key is elsewhere, set `PM_RELEASE_KEY`. The
   script runs vet and tests, builds the three programs and signs the manifest
   after any platform signing.
3. Create a standard GitHub Release at tag `v0.2.0` in the downloads repository.
   Upload exactly the five files printed by the script, then publish it as the
   latest release. The script only prepares local files.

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
