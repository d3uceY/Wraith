# Publishing

How `wraith` reaches GitHub Releases, the Homebrew tap and npm.

> **No secrets live in this document.** Only secret *names* and where to create
> them. Never paste a token into a file, a commit, an issue, or a chat.

## 1. How the pieces fit

```mermaid
flowchart LR
    tag["git tag vX.Y.Z"] --> ci["release.yaml"]
    ci --> gr["GoReleaser<br/>6 pure-Go binaries"]
    gr --> rel["GitHub Release<br/>vX.Y.Z + archives + checksums"]
    ci --> stamp["npm version X.Y.Z"]
    stamp --> pub["npm publish"]
    rel -.->|install.js downloads| pub
```

GoReleaser runs first. `npm/install.js` resolves the binary URL from the
package version, so the GitHub release for that exact tag must exist before
someone installs the package.

| Path | Role |
| --- | --- |
| `.goreleaser.yaml` | Cross-compiles linux/windows/darwin × amd64/arm64 with `CGO_ENABLED=0`, publishes the cask. |
| `.github/workflows/release.yaml` | Release + npm publish, triggered by a tag. |
| `.github/workflows/test.yaml` | Tests on Linux, macOS and Windows. |
| `npm/package.json` | Package metadata, `bin` entry, `files` allowlist. |
| `npm/install.js` | `postinstall`: downloads and unpacks the binary. |
| `npm/bin/wraith.js` | The `wraith` command; spawns the binary, retries the download once. |
| `npm/lib/platform.js` | Maps Node `platform`/`arch` to GoReleaser asset names. |

## 2. Conditions to publish

- [ ] The npm scope belongs to the account that owns `@deuce/wraith`.
- [ ] The repo has an `NPM_TOKEN`.
- [ ] The repo has a `PUBLISHER_TOKEN` secret that can create releases and
      write to the `wraith-homebrew-cask` repository.
- [ ] The version has never been published to npm.
- [ ] `go test ./...` is green on all three operating systems.
- [ ] The tag is `vX.Y.Z` and all six binaries build with `CGO_ENABLED=0`.

The Go build is pure Go on every target. Wraith does not need a C compiler, so
GoReleaser can cross-compile from a single Linux runner.

## 3. Tokens

### NPM_TOKEN

Create a Granular Access Token for `@deuce/wraith` with **Read and write** and
**Bypass two-factor authentication** enabled. Add it as the repository secret
`NPM_TOKEN`. Without the 2FA bypass, CI fails with `EOTP`.

### PUBLISHER_TOKEN

A GitHub token with `contents: write` on this repository and on
`d3uceY/wraith-homebrew-cask`. Add it as `PUBLISHER_TOKEN`. GoReleaser uses
it to create the release and update the cask.

## 4. Release checklist

```sh
# 1. On main, clean tree, tests green
go test ./...
go vet ./...

# 2. Confirm the npm version is unused — MUST be empty
npm view @deuce/wraith versions --json

# 3. Tag and push
git tag -a vX.Y.Z -m "vX.Y.Z"
git push origin vX.Y.Z
```

Then verify:

```sh
gh release view vX.Y.Z
npm view @deuce/wraith version dist-tags
brew info --cask d3uceY/wraith-homebrew-cask/wraith
```

Install in a throwaway directory:

```sh
npm install @deuce/wraith
npx wraith version
```

## 5. Error → cause → fix

| Error | Cause | Fix |
| --- | --- | --- |
| `404 Not Found - PUT ...` | Publishing to a scope you do not own | Rescope or log in as the owner |
| `ENEEDAUTH` / `need auth` | `NPM_TOKEN` missing or expired | Refresh the secret |
| `EOTP` | Token cannot bypass 2FA | Recreate it with 2FA bypass |
| `EPUBLISHCONFLICT` | Version already exists | Bump the tag; never reuse a version |
| Install downloads HTTP 404 | No release for the package version | Run GoReleaser for that tag first |
| `npm warn install-scripts` | npm 11.4+ blocks dependency scripts | Users allow it, or the shim downloads on first run |
| Cask update fails | `PUBLISHER_TOKEN` cannot write the tap | Grant access or use a token that can |
| `go: ... unsupported version` | Runner Go is too old | `go.mod` needs Go 1.25+; `setup-go@v5` with `stable` is enough |

### npm's install-script gate

The package must not depend on `postinstall` running. `install.js` treats
every failure as a warning, and `bin/wraith.js` awaits a fresh download on
first run. Keep that property: a blocked postinstall is a slower first run, not
a broken install.

## 6. Undoing a bad release

- You cannot unpublish a version after npm's restriction window, and
  unpublishing breaks everyone who already installed it.
- Publish a new patch (`vX.Y.(Z+1)`) with the fix.
- Move the `latest` dist-tag if a bad version is the default:
  `npm dist-tag add @deuce/wraith@X.Y.Z latest`.
- Deleting a GitHub release or tag does not remove the npm version.

## 7. Local publish (fallback)

CI is the normal path. To publish from a laptop:

```sh
cd npm
npm login
npm version X.Y.Z --no-git-tag-version
npm publish --access public
```

The GitHub release must already exist. `--provenance` will not produce an
attestation outside GitHub Actions; that is expected.

## 8. Things worth keeping tidy

- `project_name: wraith` is lowercase. Asset names are
  `wraith_<Os>_<x86_64|arm64>.(zip|tar.gz)`, and
  `npm/lib/platform.js` must match `.goreleaser.yaml`.
- Only `x64` and `arm64` ship. `npm/package.json` declares the same via
  `os`/`cpu`, so other architectures fail with a clear message.
- `npm/files` is an allowlist: only `bin/`, `lib/` and `install.js` ship.
- `vendor/` and logs are ignored by both git and npm.
