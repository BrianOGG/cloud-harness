# Release artifacts

Cloud Harness releases provide Linux and macOS command-line programs, a macOS desktop app, Windows CLI archives, and a container image. New macOS installations target Apple silicon (arm64).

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

On Apple silicon, choose **Cloud Harness → 检查更新…** in the older universal app. The legacy updater downloads the universal ZIP. After restarting, the new updater selects the arm64 ZIP for subsequent releases. The compatibility ZIP includes both architectures because older Intel clients request the same filename. Further in-app updates require Apple silicon.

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

Build and verify each batch locally, merge it into local `dev`, then push `dev` once. Keep working branches local. Each push to `dev` starts one CI run for the whole batch. Version selection, tagging and publishing run inside that same run after all selected checks pass. Releases are serialized. If a newer release already includes the commit, the queued run skips publication. A retry of the latest tagged commit reuses its version.

Client-only changes run the corresponding platform checks, including Go embed tests for the Web UI. Go changes run standard tests and race tests for changed packages and their transitive importers. Shared runtime, storage, schema, dependency and unclassified changes trigger the full race suite. The validation range includes earlier unreleased code. Manual CI runs include all checks on the selected ref and never publish, even on `dev`. CI files named `Cloud-Harness-macOS-smoke-test-only` are for debugging, not installation.

Changes confined to CI selection and dev release coordination run the scope tests and result check only. Packaging changes in `release.yml` still require platform checks.

The tag job compares the unreleased `dev` range since the latest reachable semver tag before choosing a version. It skips releases for changes confined to CI coordination, documentation, `iphone/` and `scripts/test-ios.sh`. Documentation includes Markdown/reStructuredText documents, `README`/`CHANGELOG`/`LICENSE`/`NOTICE`/`CONTRIBUTING`/`SECURITY` files, and files under `docs/`. Any other changed path triggers a release, including earlier unreleased code from superseded pushes.

The `release` workflow also runs on manually pushed `v*` tags and through `workflow_dispatch` for validation. Tag pushes publish release assets and container images; the verified `dev` release job can also invoke the workflow to publish CLI and macOS assets. A manual dispatch is validation-only even when opened on a tag.

### CloudChat for iOS

A `dev` push can publish CloudChat only when iOS source, tests or packaging files differ from the version in the AltStore feed. The IPA job requires successful simulator tests and all other selected checks from **that same workflow run**, with both iOS jobs checking out the pushed commit. A failed, cancelled, or skipped simulator job does not permit publication. The desktop release tag is not the iOS testing baseline.

To recover from a cancelled simulator or IPA job, open the **original dev push** under Actions → ci and choose **Re-run failed jobs**. A successful simulator gate for that push may be reused; a failed or cancelled gate must first succeed. Rerunning the original publishing job reuses that run's iOS version. Starting a fresh manual CI run only validates.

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
- `Cloud-Harness-macOS-universal.zip` (legacy updater)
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

Set `CLOUD_HARNESS_LEGACY_OTA=1` for release builds to include the compatibility ZIP. Both app ZIPs must be present before the release workflow generates checksums.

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

Run the HTTP server with persistent volumes. Docker listens on all interfaces **inside** the container, so an HTTP management token is mandatory even when the published host port is loopback-only. The token is separate from any model API key. Generate it once and keep it in private local storage to reuse it on later starts:

```bash
export CLOUD_HARNESS_HTTP_TOKEN="$(openssl rand -hex 32)"
docker run --rm -p 127.0.0.1:19421:19421 \
  -v cloud-harness-workspace:/workspace \
  -v cloud-harness-data:/data \
  -e CLOUD_HARNESS_HTTP_TOKEN \
  cloud-harness
```

In another terminal, check the public health endpoint and, with the **same** token made available in that terminal, verify the authenticated API:

```bash
curl -fsS http://127.0.0.1:19421/healthz
curl -fsS -H "Authorization: Bearer $CLOUD_HARNESS_HTTP_TOKEN" http://127.0.0.1:19421/v1/models
```

Open `http://127.0.0.1:19421/ui`, enter the management token under **设置 → 服务连接**, then configure a model under Model Services. The image ships with no model provider configured by default. Alternatively, export `CLOUD_HARNESS_PROVIDER` and the matching provider variables on the host and forward them with Docker's `-e NAME` option. Do not put live tokens or provider credentials in your Dockerfile, shell history, or repository.

The data volume holds SQLite in `/data/harness.db` and user configuration (including saved model services) in `/data/config/cloud-harness`. Reuse it across container replacements and treat its contents/backups as private. This layout does not migrate configuration from an older container's unmounted home directory; save any such settings before removing it. To work on an existing host directory instead, replace the workspace volume with `-v "/absolute/local/path:/workspace"` and ensure the container user (UID 10001) can access it. Override command arguments after the image name when needed, for example `docker run --rm cloud-harness version`.

The same `release` workflow builds and pushes `ghcr.io/brianogg/cloud-harness` for `linux/amd64` and `linux/arm64` on manually pushed `v*` tags, with semver, major.minor, sha, and latest tags. Automatic dev patch releases publish the CLI, installer, and macOS app assets but do not move mutable container tags, so rerunning an older dev workflow cannot roll back `latest`.
