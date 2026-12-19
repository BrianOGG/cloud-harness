# Release artifacts

Cloud Harness releases provide Linux and macOS command-line programs, a macOS desktop app, Windows CLI archives, and a container image. Both macOS downloads require Apple silicon (arm64).

## Installing

Linux installs the CLI. macOS installs the CLI and `Cloud Harness.app` by default:

```bash
curl -fsSL https://github.com/BrianOGG/cloud-harness/releases/latest/download/install.sh | sh
```

Useful variants:

```bash
# CLI only
curl -fsSL https://github.com/BrianOGG/cloud-harness/releases/latest/download/install.sh | sh -s -- --cli

# macOS app only
curl -fsSL https://github.com/BrianOGG/cloud-harness/releases/latest/download/install.sh | sh -s -- --app-only

# Custom CLI directory
curl -fsSL https://github.com/BrianOGG/cloud-harness/releases/latest/download/install.sh | sh -s -- --dir "$HOME/bin"
```

The installer verifies every archive against the release `checksums.txt` before installing it. The CLI is installed to `~/.local/bin/cloud-harness` unless `--dir` or `CLOUD_HARNESS_INSTALL_DIR` chooses another directory. On macOS the app is installed in `/Applications` when writable, otherwise `~/Applications`.

To migrate from the universal app on Apple silicon, quit Cloud Harness and run the latest installer once from a native arm64 shell, or install the arm64 DMG. The older in-app updater looks for the previous universal archive name. The arm64 app can update itself from then on.

### Database location in v0.0.3+

Starting with v0.0.3, the default SQLite store is `<workspace>/.cloud-harness/harness.db`. Earlier releases interpreted `.cloud-harness/harness.db` relative to the process launch directory. Old databases are deliberately not migrated automatically. When a different launch-directory database exists, commands print the candidate and new paths, the consequence of not migrating, and a copyable `cloud-harness migrate-db` command. Inspect the candidate first because it may belong to the launch directory or another workspace. Migration validates the source as a Cloud Harness SQLite database, consolidates committed WAL data, and copies any existing destination database set to a timestamped backup before replacement. Use `--db /path/to/launch-dir/.cloud-harness/harness.db` when you need to inspect or resume runs recorded there without migrating.

## OTA updates

Release versions use `<semver>+<12-character commit>` (for example `0.0.1+0123456789ab`). The leading `v` in a Git tag is not embedded.

Installed Linux and macOS CLI programs update in place from the latest GitHub release (Windows archives are updated manually):

```bash
cloud-harness update --check
cloud-harness update
```

Use `cloud-harness update --yes` for a non-interactive update and `--json` for machine-readable output. The updater selects the asset for the current OS and CPU architecture, downloads `checksums.txt`, verifies the archive SHA-256 before installation, and atomically replaces the installed executable.

The macOS desktop app includes the same updater in its bundled helper. Choose **Cloud Harness → 检查更新…** in the app menu. The app asks before installing, verifies the signed release archive checksum, replaces `Cloud Harness.app`, and offers to restart into the new version.

Downgrading or replacing release assets is not treated as an update. Checksum verification protects the transport and release asset integrity, but users should install only releases published in the `BrianOGG/cloud-harness` repository.

## Dev-based release cadence

Each push to `dev` starts validation immediately. After the selected checks pass, version selection, tagging and publishing run in one queue. If a newer release already includes the commit, the queued run skips publication. A retry of the latest tagged commit reuses its version.

PRs test the merge preview. Client-only changes run the corresponding platform checks, including Go embed tests for the Web UI. Go changes run standard tests and race tests for changed packages and their transitive importers. Shared runtime, storage, schema, dependency and unclassified changes trigger the full race suite. Manual CI runs include all checks. The nightly schedule targets the full race suite on `dev` at 02:37 Asia/Shanghai. GitHub activates schedules only when the workflow is present on the default branch.

The `dev` workflow can reuse successful checks from a same-repository PR when the head, base commit and tested Git tree match. If the verification record is missing, it runs the selected checks again. Earlier unreleased changes are included in the validation range. Publishing requires success from every selected job.

Changes confined to CI selection, branch cleanup and dev release coordination run the scope tests and result check only. Packaging changes in `release.yml` still require platform checks.

The tag job compares the unreleased `dev` range since the latest reachable semver tag before choosing a version. It skips releases for changes confined to CI coordination, documentation, `iphone/` and `scripts/test-ios.sh`. Documentation includes Markdown/reStructuredText documents, `README`/`CHANGELOG`/`LICENSE`/`NOTICE`/`CONTRIBUTING`/`SECURITY` files, and files under `docs/`. Any other changed path triggers a release, including earlier unreleased code from superseded pushes.

The `release` workflow also runs on manually pushed `v*` tags and through `workflow_dispatch` for validation. Only tag refs publish GitHub release assets or push container images.

## Binaries

Build the current platform binary:

```bash
go build -o cloud-harness ./cmd/cloud-harness
```

Cross-build release targets with `CGO_ENABLED=0` because SQLite is pure Go. The release workflow uses stable asset names consumed by the installer and updater:

- `cloud-harness-linux-amd64.tar.gz`
- `cloud-harness-linux-arm64.tar.gz`
- `cloud-harness-darwin-arm64.tar.gz`
- `cloud-harness-windows-amd64.zip`
- `Cloud-Harness-macOS-arm64.zip`
- `Cloud-Harness-macOS-arm64.dmg`
- `install.sh`
- `checksums.txt`

Build the macOS app locally on a Mac:

```bash
scripts/build-macos.sh
```

To set the release version:

```bash
CLOUD_HARNESS_VERSION=0.0.1 scripts/build-macos.sh
```

The build embeds the version in both the CLI helper and `Info.plist`, verifies the minimum macOS version, signs the app, validates the signature, and creates both zip and DMG archives. Without signing configuration it uses ad-hoc signing, which keeps the app locally runnable but is not Apple notarization; users may need to approve the app in macOS privacy and security settings on first launch.

For a Developer ID release, set the signing identity and a `notarytool` keychain profile before building:

```bash
export CLOUD_HARNESS_SIGN_IDENTITY='Developer ID Application: Example, Inc. (TEAMID)'
export CLOUD_HARNESS_NOTARY_PROFILE='cloud-harness-notary'
scripts/build-macos.sh
```

The signed build enables the hardened runtime. When both variables are present the script submits the app archive for Apple notarization, staples the app, rebuilds the zip, then notarizes and staples the DMG. If either variable is absent the script still produces local zip and DMG artifacts and prints the missing signing or notarization configuration.

## Container image

Build locally:

```bash
docker build -t cloud-harness .
```

The runtime image uses Alpine 3.22 and includes Chromium for the built-in browser tools. If you build a custom image without Chromium, install a Chromium/Chrome executable on `PATH` or set `CLOUD_HARNESS_CHROMIUM` to its absolute path; otherwise browser tools report an explicit prerequisite error.

Run the HTTP server with a workspace and persistent data directory mounted:

```bash
docker run --rm -p 19421:19421 \
  -v "$PWD:/workspace" \
  -v cloud-harness-data:/data \
  -e CLOUD_HARNESS_PROVIDER=openai \
  -e OPENAI_API_KEY=sk-... \
  -e OPENAI_MODEL=gpt-4.1-mini \
  cloud-harness
```

The image starts without a configured provider and an empty model list, listens on `0.0.0.0:19421`, stores SQLite in `/data/harness.db`, and serves the embedded Web UI. Set `CLOUD_HARNESS_PROVIDER` and the matching API key environment variables, or configure a compatible API in the Web UI. Override command arguments after the image name when needed, for example `docker run cloud-harness version`.

The same `release` workflow builds and pushes `ghcr.io/brianogg/cloud-harness` for `linux/amd64` and `linux/arm64` on manually pushed `v*` tags, with semver, major.minor, sha, and latest tags. Automatic dev patch releases publish the CLI, installer, and macOS app assets but do not move mutable container tags, so rerunning an older dev workflow cannot roll back `latest`.
