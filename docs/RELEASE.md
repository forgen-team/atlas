# Release procedure

[한국어](RELEASE.ko.md)

A release is a `vX.Y.Z` tag with a GitHub Release that holds the macOS binaries, plus a Homebrew cask in the tap repository. This page says what is in it and how it is made.

## What a release contains

- **GitHub Release `vX.Y.Z`** of this repository, with `atlas-vX.Y.Z-darwin-arm64.tar.gz`, `atlas-vX.Y.Z-darwin-amd64.tar.gz` (each holds the `atlas` binary, `LICENSE` and `README.md`) and `checksums.txt` (SHA-256). The release notes are the version's section of `CHANGELOG.md`.
- **Cask `Casks/atlas.rb`** in the `homebrew-tap` repository of the same account. It pins the version and the SHA-256 of both archives, so `brew install <owner>/tap/atlas` installs the binary from the release. The binary is not notarized yet, so the cask removes the download quarantine attribute (`com.apple.quarantine`) after install.
- No Linux binary is published: build it with `make linux`.

## Planned

| Item | Notes |
|---|---|
| Signing and notarization (Developer ID, `notarytool`) | Until then the cask removes the quarantine attribute. |
| Linux binaries and Homebrew on Linux | Until then, `make linux`. |

## Making a release

The release script the maintainers use does steps 2 to 6 in one go; the steps are listed so that they can be repeated by hand.

1. Put the version in `CHANGELOG.md`: turn `Unreleased` into `## X.Y.Z — <date>` (the release notes are read from that section) and check that `main` is clean and `make test` passes.
2. Build only from this repository's `main`, the tree users can read, never from another copy. The design packages are vendored in `web/vendor/*.tgz`, so `make web` needs no registry token. For each of `arm64` and `amd64`: `CGO_ENABLED=0 GOOS=darwin GOARCH=<arch> go build -trimpath -ldflags "-s -w -X main.version=vX.Y.Z" -o atlas ./cmd/atlas`.
3. Pack each binary with `LICENSE` and `README.md` as `atlas-vX.Y.Z-darwin-<arch>.tar.gz` and write `checksums.txt` with `shasum -a 256`.
4. Check the build you will ship: `atlas -version` prints `atlas vX.Y.Z`, `atlas init <small folder> --no-open` works, and the binary holds no path of the build machine (`-trimpath`).
5. Publish: `gh release create vX.Y.Z --target <commit of main> --notes-file <notes> <archives> checksums.txt`. GitHub creates the tag, so there is no separate `git tag`.
6. Update the cask in the tap: set `version` and both `sha256` values from `checksums.txt`, then push to the tap's `main`.
7. Check from a clean state: `brew install <owner>/tap/atlas && atlas -version`.

Do not move a published tag or force-push.

## Automatic collection (optional, Witems link)

`atlas collector --install-agent` installs a launchd agent on macOS and a systemd user timer on Linux (`~/.config/systemd/user/atlas-collect.{service,timer}`). Details: [HOST-MODE.md](HOST-MODE.md).
