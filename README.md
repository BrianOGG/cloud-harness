<img src="docs/assets/cloud-harness-logo.svg" width="64" alt="Cloud Harness logo" />

# Cloud Harness

Cloud Harness is a standalone Go agent runtime. It runs model/tool loops, approvals, child runs, scheduled tasks, browser/terminal/file workspaces, and a Web UI on top of one auditable SQLite record.

No model provider is configured by default. Add an OpenAI-compatible API in the Web UI under **设置 → 模型服务**, or configure provider/model endpoints through the config file and API keys through the environment variables documented in [docs/config.md](docs/config.md).

## Install and update

On Linux the installer sets up the CLI. On Macs with Apple silicon it installs both the CLI and the desktop app.

```bash
curl -fsSL https://github.com/BrianOGG/cloud-harness/releases/latest/download/install.sh | sh
```

The installer verifies release checksums. After installation:

```bash
cloud-harness update --check   # check only
cloud-harness update           # update Linux/macOS CLI installs
```

To switch from the universal Mac app to the Apple silicon build, run the installer above once. Subsequent updates are available under **Cloud Harness → 检查更新…**. Windows archives are updated manually from the release page. See [release artifacts](docs/release.md).

## Quick start

```bash
# Start the local server and Web UI
cloud-harness serve

# Run one task in the current workspace
cloud-harness run --provider openai --message "Inspect this project"

# Interactive terminal chat
cloud-harness chat --provider openai

# List, inspect, resume, or recover runs
cloud-harness runs list
cloud-harness runs inspect RUN_ID
cloud-harness runs resume --decision approve RUN_ID
cloud-harness runs recover RUN_ID
```

`serve` binds to `127.0.0.1:19421` by default. Open `http://127.0.0.1:19421/ui`; `/` redirects to `/ui`, and `/healthz` is the health check. A non-loopback bind requires an HTTP token; see [HTTP request checks](docs/api.md#request-checks).

Resume flags must come before the run id. For budget or user-input waits use the matching flag, for example:

```bash
cloud-harness runs resume --answer "the user's reply" RUN_ID
cloud-harness runs resume --extra-model-calls 10 RUN_ID
cloud-harness runs resume --extra-tokens 200000 --extra-cost-usd 2 RUN_ID
```

## Database location and migration

Unless `--db` or `CLOUD_HARNESS_DB` selects another path, the SQLite store is:

```text
<workspace>/.cloud-harness/harness.db
```

Versions before v0.0.3 interpreted the default relative to the process launch directory. Cloud Harness detects a likely old launch-directory database and prints the candidate path, new path, consequences, and migration command. It never copies that database automatically because the candidate may belong to another workspace.

Inspect or resume old data without migrating by passing the old path explicitly:

```bash
cloud-harness runs inspect --db /path/to/launch-dir/.cloud-harness/harness.db RUN_ID
```

After verifying that the old database belongs in the target workspace, stop Cloud Harness processes using either database and run:

```bash
cloud-harness migrate-db \
  --from /path/to/launch-dir/.cloud-harness/harness.db \
  --to /path/to/workspace/.cloud-harness/harness.db \
  --force
```

Migration validates the source as a Cloud Harness SQLite database, consolidates committed WAL data into one file, and copies any existing destination database set into a timestamped backup before replacement. See [run and database selection](docs/cli.md#run).

## Approvals, policy, and trust

Tool calls go through one broker with policy checks, approvals, budgets, hooks, and audit records. Workspace hooks do not run, and workspace policy `allow`/`ask` rules are skipped, until you approve the exact content of `.cloud-harness/policy.json` and `.cloud-harness/hooks.json` with:

```bash
cloud-harness trust approve --workspace /path/to/workspace
```

Trust is stored outside the workspace as a content hash, so editing either file requires a new trust decision. Harness control files under `.cloud-harness/` are not readable or writable through workspace file tools.

The conversation composer exposes approval modes for the next run: `ask`, `safe`, `workspace-write`, and `full-auto`. Their exact automatic grants are documented in [docs/policy.md](docs/policy.md). When `cloud-harness run` leaves a run waiting for approval, it prints a copyable `runs resume` command; the Web UI shows the pending action in the conversation.

## What is included

- **Web workspace**: chat, run inspection, approvals, model and memory settings, task center, files, ports, browser control, and a real PTY terminal on Linux/macOS.
- **CLI**: one-shot runs, interactive chat, serve, resume/recover, export, trace, retention, diagnostics, migration, update, worktree lifecycle, eval, and policy/trust management.
- **Sub-agents and scripts**: `delegate_task` child runs with independent traces and budget aggregation, plus pre-authorized Starlark execution where supported.
- **Worktrees**: optional isolated Git worktrees for runs, with diff, merge, and discard lifecycle commands.
- **Memory**: global and project memory, recall, asynchronous learning, manual editing, and previewed long-term consolidation.
- **MCP and skills**: local stdio and remote Streamable HTTP MCP servers, OAuth where supported, skill discovery/import, and scheduled skill tasks.
- **macOS client**: the macOS app packages the Go host with a native SwiftUI workspace.
- **Cloud Chat for iPhone**: [open the standalone SwiftUI project](iphone/README.md) for chat, live updates and approvals on a remote Linux host.

## Development requirements

- Go 1.27.4, pinned by `go.mod`.
- Node.js 22 (22.12 or later) and npm when rebuilding the Web UI. Go builds use the checked-in `web/dist/` output.
- No C compiler for the Go build; SQLite uses the pure-Go `modernc.org/sqlite` driver.

Build from source:

```bash
go build -o cloud-harness ./cmd/cloud-harness
```

Rebuild the Web UI after changing frontend source, and include the updated `web/dist/` output:

```bash
(cd web && npm ci && npm run build)
go build -o cloud-harness ./cmd/cloud-harness
```

CI verifies that `web/dist/` matches the source build.

## Checks

```bash
gofmt -l .                      # prints nothing when formatted
go build ./...
go vet ./...
go test ./... -count=1
go test -race ./... -count=1
golangci-lint run ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...
(cd web && npm ci && npm run lint && npm test && npm run check:dist)
```

The GitHub Actions workflow also runs macOS sandbox/desktop smoke checks and the iOS build/test job. Cross-compiled targets are built, not vetted or tested.

## Repository layout

```text
cmd/cloud-harness          CLI and worker subprocess entry
internal/agent             run manager, resume, child runs, memory, scripts
internal/domain            state machine, batches, budgets, protocol types
internal/provider          model provider adapters and model catalog support
internal/tools             tool broker and built-in/MCP tools
internal/program           Starlark worker support
internal/storage/sqlite    SQLite persistence, migrations, WAL, FTS5
internal/transport         HTTP API, SSE, Web UI backend
internal/security          policy, grants, trust, redaction, classification
desktop/macos              native macOS shell
iphone                     Cloud Chat remote client for iPhone
migrations                 database schema migrations
web                        Web UI source and embedded build output
docs                       user, architecture, policy, API, release, and eval documentation
scripts                    release, evaluation, and platform test scripts
tests/architecture         Go import-boundary tests
```

## Documentation

- [docs/cli.md](docs/cli.md) — CLI commands, database migration, worktrees, trust, retention
- [docs/config.md](docs/config.md) — providers, policy file settings, limits, browser, MCP, memory
- [docs/policy.md](docs/policy.md) — layered policy and approval modes
- [docs/hooks.md](docs/hooks.md) — lifecycle hooks and workspace trust
- [docs/api.md](docs/api.md) — HTTP API and authentication
- [docs/tools.md](docs/tools.md) — built-in tools, MCP, scripts, browser tools
- [docs/architecture.md](docs/architecture.md) — original architecture design
- [docs/ROADMAP.md](docs/ROADMAP.md) — implementation status and remaining work
- [docs/release.md](docs/release.md) — release assets and OTA behavior
- [docs/eval/live-suite.md](docs/eval/live-suite.md) — real-model evaluation
- [web/README.md](web/README.md) — frontend development
- [web/APP_MAP.md](web/APP_MAP.md) — Web UI route and component map

Historical milestone reports are archived under [docs/archive/](docs/archive/).

## License

Apache-2.0. See [LICENSE](LICENSE).
