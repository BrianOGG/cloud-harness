<img src="docs/assets/cloud-harness-logo.svg" width="64" alt="Cloud Harness logo" />

# Cloud Harness

Cloud Harness is a standalone Go agent runtime. One run manager, one tool broker, and one permission check sit in front of one SQLite record of what happened.

This tree runs the tool loop, resumes a waiting run, retrieves history, polls, runs a pre-authorized Starlark worker, and delegates child runs. No provider is configured by default. Open `/ui` → **设置 → 模型服务** to add a real API.

Set `agent` in a `delegate_task` call to select `explorer`, `reviewer`, or a definition from `.agents/agents/*.md`. The definition can narrow the child's tools, cap its budget, and set its model and system instructions. A child that needs approval, user input, budget, or reconciliation keeps its run id and checkpoint; resume it through the existing run endpoints and the parent resumes automatically with the child result. Independent auto-authorized delegates in one response can run concurrently up to `max_child_concurrency` (default 4), with atomic parent/child budgets; mixed or approval-gated batches stay serial. [Child agent reference](docs/cli.md#select-an-agent-with-delegate_task)

## Install and update

Linux installs the command-line program; macOS installs both the CLI and the universal desktop app:

```bash
curl -fsSL https://github.com/BrianOGG/cloud-harness/releases/latest/download/install.sh | sh
```

The installer verifies release checksums. After installation, CLI builds update over the air with `cloud-harness update`; the macOS app also has **Cloud Harness → 检查更新…**. Releases from validated `dev` commits start at `v0.0.1` and increment patch versions automatically. See [release artifacts](docs/release.md).

## Requirements

- Go 1.27.4, pinned by the `go 1.27.4` line in `go.mod`. `go mod tidy` on this release deletes a redundant `toolchain go1.27.4` line, and `go test` then refuses the file until that line is gone. The `go` line is the pin that stays tidy. Go 1.27.3 has a `net/http` server vulnerability ([GO-2026-6859](https://pkg.go.dev/vuln/GO-2026-6859)) that `govulncheck` reports for `serve`.
- No C compiler. SQLite is the pure-Go driver `modernc.org/sqlite` v1.62.0 (SQLite 3.54.1, FTS5 enabled).
- Node.js 22 (22.12 or later) and npm to rebuild the Web UI. Go builds use the checked-in output in `web/dist/`.

## Run

```bash
go build -o cloud-harness ./cmd/cloud-harness

./cloud-harness run --provider openai --message "检索历史"
./cloud-harness run --worktree --provider openai --message "Review this Git project in isolation"
./cloud-harness chat --worktree --provider openai --message "Inspect this Git project"
./cloud-harness serve --worktree
./cloud-harness worktrees list --json
./cloud-harness worktrees diff RUN_ID
./cloud-harness worktrees merge RUN_ID
./cloud-harness worktrees discard RUN_ID --force
./cloud-harness eval suite
./cloud-harness isolation
./cloud-harness program check
./cloud-harness agents --workspace .
./cloud-harness repomap --dir .
```

`serve` listens on `127.0.0.1:19421`; loopback addresses can start without a token.
A non-loopback address requires `--http-token TOKEN`, `CLOUD_HARNESS_HTTP_TOKEN`,
or JSON `http_token` (at least 16 characters), checked before binding a port.
Legacy insecure/allow-external settings cannot bypass this requirement.
A loopback listener refuses a `Host` header that is not `localhost` or a
loopback IP address unless it is listed in `http_allowed_hosts`. Every listener
refuses a cross-origin `Origin` and requires `Content-Type: application/json`
on write requests with a body; see [request checks](docs/api.md#request-checks).
`serve` stops gracefully on `SIGINT` and `SIGTERM`: runs that are executing
are cancelled and recorded as `CANCELLED` before the store closes.
With a configured token, `/v1/` routes require `Authorization: Bearer <token>`.
`/healthz` and the static UI at `/ui` are public. Open `/ui` to chat,
inspect runs, select models and approval modes, or configure a compatible API.
Custom APIs are managed under **设置 → 模型服务** in the sidebar: add, edit,
delete, and test saved OpenAI-compatible connections there. Connections are
global/user configuration; saving one never changes the current conversation's
selection. Select the model in the **conversation header**. The composer keeps
the multiline draft, send/stop, and a compact approval-mode chip for the
current session / next run; it contains no API credentials form.
Connection tests only read the provider's model catalog, not inference.
The same settings page can bind `executor`, `fast`, and `planner` roles to
existing models, with per-role fallback selection; CLI runs load these bindings
from the user configuration directory.
Approval notifications open `/ui?run=<id>` at the corresponding conversation's
WaitCard. Old `/approval` links redirect into `/ui`. For protected servers,
open **设置 → 服务连接** and verify the HTTP token for this browser. API
calls use that token and never put it in notification URLs.

On Linux, `run_command` processes and their children run under kernel resource
limits (memory, CPU time, file size, open files, process count). The defaults
fit ordinary builds and tests; adjust or disable them with `command_limits`.
See [command resource limits](docs/config.md#command-resource-limits).
On Linux and macOS the same processes cannot read or write `.cloud-harness`
or the harness configuration directory; see
[control files on macOS](docs/config.md#control-files-on-macos) for the macOS
mechanism and its limits. On macOS the first command creates both directories,
empty, if they do not exist yet.

Harness control files are protected from the agent. File tools cannot read or
write anything under `.cloud-harness/` (hooks, policy, the default database,
worktree metadata); no policy rule can override this. The workspace
`.cloud-harness/hooks.json` and `.cloud-harness/policy.json` take effect only
after you trust their exact content with `cloud-harness trust approve`. Trust is
a content hash stored in the configuration directory, outside the workspace, so
any later change needs a new approval. Until then workspace hooks are not run
and workspace `allow` rules are not applied; `run`, `chat`, `serve`, and
`doctor` say so. Approvals for writes to `AGENTS.md` and `.agents/` carry a
warning that the write changes later runs. See [policy](docs/policy.md),
[hooks](docs/hooks.md), and [`trust`](docs/cli.md#trust).

`run`, `chat`, and `serve` optionally accept `--worktree` in a Git workspace. Each run
starts from its dispatch-time HEAD on `cloud-harness/<run-id>` under
`.cloud-harness/worktrees/<run-id>/`; files are isolated while the database
stays in the original workspace. A final `worktree.summary` event records the
base SHA, file list, stat, and capped diff (including pending edits). Worktrees
are retained for `worktrees list/diff/merge/discard`. Merge integrates main into
the agent branch first, allows two conflict-repair rounds, then gates integration
with tests and rolls main back on failure. Lifecycle mutations are serialized
within one process; do not run concurrent lifecycle CLI processes against one
repository. `doctor` reports orphans and `retain --prune-runs-days` can reclaim
them. See [worktree lifecycle](docs/cli.md#worktrees) for states and recovery.

Local stdio and remote Streamable HTTP MCP servers listed under `servers` are
connected by `serve`, `run`, `chat`, `runs resume`, and `runs recover`. Their tools
appear to the model as `mcp.<server>.<tool>` and go through the same policy,
approval, budget, hook, and audit path as built-in tools; by default every call
waits for approval. A server that fails to start is skipped with a warning, and
`doctor` shows each server's real state. See
[docs/config.md](docs/config.md#mcp-servers) and [docs/tools.md](docs/tools.md#mcp).

Resume flags come before the run id:

```bash
cloud-harness runs resume --decision deny RUN_ID
cloud-harness runs resume --answer "the user's reply" RUN_ID
cloud-harness runs resume --extra-model-calls 10 RUN_ID
cloud-harness runs resume --extra-tokens 200000 --extra-cost-usd 2 RUN_ID
```

Putting the run id first makes the flag parser stop early and return `run id required`.

Scripted evals, no key:

```bash
cloud-harness eval run --task batch-approval-skip
cloud-harness eval run --task recover-mid-batch
cloud-harness eval run --task retrieve-chinese-term
cloud-harness eval run --task retrieve-path-and-id
cloud-harness eval run --task planner-compare
cloud-harness eval run --task cache-baseline
cloud-harness eval run --task incident-wait-for-ready
```

`eval suite` runs that list and prints completion, correctness, wall time, model and tool call totals, token totals the tasks actually reported, cache hit rate, planner arms, repeated tool calls, and recovery.

For a real model, run the live subset with a configured provider:

```bash
cloud-harness eval suite --live --provider openai --out live-report.json
cloud-harness eval suite --live --provider openai --compare live-baseline.json
```

`--live` rejects the mock provider and uses the `live_tasks` list in [docs/eval/tasks.json](docs/eval/tasks.json); see [docs/eval/live-suite.md](docs/eval/live-suite.md).

## Repository symbol map

`cloud-harness repomap` scans the current directory (or `--dir PATH`) and
prints a deterministic, compact map for later context assembly and manual
inspection. The default output limit is 64 KiB; use `--max-bytes N` to change
it. Each supported source file is one tab-separated line:

```text
main.go	lines=6	package=main	symbols=type:App,func:NewApp,method:(*App).Run
script.py	lines=3	symbols=def:hello
```

The first field is the path relative to the scanned directory. Go files list
their package and top-level `type`, `func`, and receiver method declarations;
methods include the receiver type. Python, JavaScript, TypeScript, Rust, Java,
and Ruby files use lightweight top-level `def`/`function`/`fn`/`class` style
matching. A supported file with no matching definition still records its path
and line count. Symbols are de-duplicated within each file and retain source
order; files are sorted by path.

`.git`, `.cloud-harness`, `node_modules`, `vendor`, `dist`, and `__pycache__`
directories are skipped. A file that cannot be read or whose Go syntax is
invalid is skipped; the command continues and reports a diagnostic on stderr.
When the byte limit is reached, the map keeps the longest complete prefix of
file lines and ends with `# TRUNCATED omitted_files=N`, where `N` is the number
of files omitted from the map. An empty workspace produces an empty stdout map.
The limit includes the truncation marker; if it is too small to fit the marker
and its file count, the command exits with an error and does not print a partial
map.

A live OpenAI-compatible call uses `OPENAI_API_KEY` only from the environment. See [docs/config.md](docs/config.md).

```bash
export OPENAI_API_KEY=sk-...
export OPENAI_BASE_URL=https://api.openai.com/v1
export OPENAI_MODEL=gpt-4.1-mini
./cloud-harness run --provider openai --message "Say hello in one sentence."
./cloud-harness eval run --task batch-three-reads --provider openai
```

## Release artifacts

On macOS 14 or newer, run `scripts/build-macos.sh` with Go and Xcode Command Line Tools installed, then open `bin/macos/Cloud Harness.app`. The archive alongside it contains the app, the Go host, and the same embedded Web workspace. The macOS CI job builds a development-signed copy and uploads it as **Cloud-Harness-macOS**. Open the app and select your project folder. Sessions use the same database as running the CLI from that project. See [desktop architecture and distribution](docs/macos-desktop-plan.md).

Release builds produce Go binaries for Linux, macOS, and Windows plus a container image. The `release` workflow runs on `v*` tags; see [docs/release.md](docs/release.md) for local builds and `ghcr.io/brianogg/cloud-harness`.

```bash
go build -o cloud-harness ./cmd/cloud-harness
docker build -t cloud-harness .
```

## Context and run limits

A new turn in a session starts with the user and assistant messages of the last six turns, oldest first, within a third of the context limit. Post-hoc turn summaries run asynchronously after the answer is stored, using the configured `fast` role or the non-mock primary provider; mock and embedded managers keep the local fallback. Multi-turn compaction runs as a persistent background job, triggered automatically after 12 uncompressed turns by default (`auto_compact_turns`, `auto_compact_tokens`, `disable_auto_compact`) or manually through `POST /v1/sessions/{id}/compact`. Job status and retry are available at `GET /v1/compactions/{id}` and `POST /v1/compactions/{id}/retry`. When a run's context passes the limit, a model writes a summary of the turn's older work and that summary replaces it; the system prefix, the current user message, and the latest tool exchange are kept as they were. Common credential shapes are replaced with `[REDACTED]` before summaries, searchable history, and durable summary memory are saved. A run can also be limited by tokens and by estimated cost, on top of its call counts: it waits for budget when a limit is reached and continues after `runs resume --extra-tokens N` or `--extra-cost-usd USD`. See [docs/config.md](docs/config.md#conversation-history-and-compaction) and [docs/api.md](docs/api.md#session-compaction-and-background-summaries).

## Trace, events, and data governance

`cloud-harness trace RUN_ID` and `GET /v1/runs/{id}/trace` return Session → Run → Step → tool batch, plus child runs. `GET /v1/runs/{id}/events` replays persistent events after `Last-Event-ID`, then stays open and sends new ones as they are committed. Reconnecting does not execute tools again.

Persistent event payloads, trace arguments/results, searchable history, summaries,
and default exports share the `internal/security` redaction pipeline. Credential
shapes and credential-bearing JSON fields become `[REDACTED]`; trace reads also
redact legacy rows. Events are classified `public`, `internal`, `sensitive`, or
`secret` (legacy rows default to `internal`). A run carries its highest observed
class forward, including across checkpoint resumes: sensitive egress needs an
explicit `egress` grant or approval, while secret egress is always denied. The
legacy sensitive-file-read guard remains stricter and requires an `egress` grant;
approval alone does not bypass it. Readonly non-egress defaults are unchanged. Browser navigation and screenshots
are sensitive because they can send state or return page content.

`cloud-harness export RUN_ID` is redacted by default. `--raw` deliberately bypasses
redaction and is an operator-controlled export of potentially sensitive data;
protect the resulting file. See [configuration](docs/config.md#data-classification-and-egress),
[tools](docs/tools.md#permission), and the [HTTP API](docs/api.md#get-v1runsidevents).

A run created over HTTP executes in the server: closing the request does not stop it, and only `POST /v1/runs/{id}/cancel` does. `POST /v1/sessions/{id}/runs` returns as soon as the run is `RUNNING`; add `?wait=1` to have it answer once the run has stopped, as it did before M13-2. The same holds for `/responses`, `/answer`, and `/budget`. While the model generates a response, the event stream sends its text as `stream.delta` events. A `stream.delta` has no id and is not stored, so it is not replayed: after a reconnect, read the remaining persistent events and the run's `final_answer`. `cloud-harness chat` prints the same text in the terminal as it arrives (`--stream=false` turns that off); `cloud-harness run --stream` writes it to stderr and keeps stdout to its one JSON line. See [docs/api.md](docs/api.md#get-v1runsidevents) and [docs/cli.md](docs/cli.md#run--chat).

The authenticated `GET /v1/sessions` and `GET /v1/sessions/{id}/runs` API
routes list sessions with run aggregates and each session's runs. See the
[HTTP API reference](docs/api.md#get-v1-sessions).

Web 会话按 `turn_id` / `run_id` 投影为一轮：用户输入与根运行终态的
`final_answer` 默认显示，已处理审批、工具细节、中间文本与子运行收进默认关闭的过程摘要。
历史审计仍完整保留；刷新、重连和恢复使用相同规则。真正待审批的操作、用户提问、
预算暂停与结果待确认继续在折叠区外显示，失败或无最终答复时如实显示状态。

打开 **设置 → 记忆中心**（`#memory`）可以统一管理跨项目的**全局偏好与约束**以及当前工作区的**项目记忆**：支持手动添加、置顶优先注入、一键项目↔全局升降级、编辑与删除，也可由 Agent 通过内置 `save_memory` 工具及对话后的异步后台反思自动学习沉淀。全局记忆对所有项目与通用对话可见，项目记忆按工作区严格隔离；每轮根运行将置顶约束常驻，其余活跃记忆按当前输入做 FTS Top-K 召回（global 最多 16 条 / 4 KiB，project 最多 12 条 / 4 KiB）；`GET /v1/runs/{id}/memory-recall` 可查阅本轮召回及命中原因。

长期记忆整理通过 `POST /v1/project-memories/consolidations/preview` 异步生成可审计建议（语义合并、长条目压缩、跨项目共性提升、零命中/过时软归档），预览不会修改正式记忆。确认操作 ID 后调用 `POST /v1/project-memories/consolidations/{id}/apply` 原子应用，支持 before-content 乐观并发校验与重复应用幂等；任务状态在 `GET /v1/project-memories/jobs/{id}`，归档记忆可用 `POST /v1/project-memories/{id}/restore` 恢复。自动整理只创建预览任务（默认活跃记忆超过 32 条，可用 `memory_consolidation_threshold` / `disable_memory_consolidation` 配置），不会自动应用。详见 [记忆 API](docs/api.md#project-memories-and-long-term-consolidation) 与 [配置](docs/config.md#long-term-memory-recall-and-consolidation)。

对话页右侧可拖拽工作区侧边栏集成四类实时工具：**文件**（工作区目录浏览、HTML/SVG 独立源预览与上传下载管理）、**端口**（当前工作区本地端口自动发现与隔离代理预览）、**浏览器**（服务端 Chromium 实时画面与人工接管）与**终端**（真实 PTY（Linux 与 macOS） 交互式 Shell）。

Composer 的审批选择明确作用于**下一轮**；进行中的回合展示自己的运行快照，
切换偏好不会放行或重放当前调用。模式 ID 与后端权限不变：`ask` 显示“按策略确认”，
`safe` 显示“文件读取与 Git 查看自动”，`workspace-write` 显示“工作区文件编辑自动 · 命令另行确认”；`full-auto` 显示“完全自主”，经风险确认并勾选后对下一轮生效，自动放行策略要求询问的调用，既有拒绝仍生效。
`safe` 只自动授权既有七类文件读取 / Git 查看工具，`workspace-write` 另加通过边界校验的
`write_file` / `edit_file`。`ask`、`safe`、`workspace-write` 不因模式本身授予 `run_command`；`full-auto` 会自动放行本会询问的命令、写入与其他工具，既有拒绝仍生效；
既有允许 / 拒绝规则和
默认安全命令 `ls` / `pwd` / `wc` 仍按原规则处理。本版未增加受限诊断命令自动执行能力。

`cloud-harness retain --days 30` deletes history-index rows older than 30 days.
`sensitive_retention_days` and `secret_retention_days` (or the matching CLI
flags) also prune classified events; `0` falls back to `retention_days`, and
`retention_days: 0` disables cleanup. Run rows stay unless `--prune-runs-days`
is explicitly enabled.

## Layout

```
cmd/cloud-harness          CLI and the worker subprocess entry
internal/domain            state machine, batches, continuation (no I/O)
internal/agent             run manager, resume, child runs, scripts
internal/provider          mock and OpenAI-compatible HTTP adapter
internal/context           prefix, memory, planner, compaction
internal/history           Chinese bigrams, paths, identifiers
internal/tools             broker, poll, stdio MCP servers
internal/security          scoped grants, redaction, data classification
internal/program           Starlark worker and isolation gate
internal/storage           store interface
internal/storage/sqlite    migrations, WAL, FTS5
internal/trace             persistent events, SSE, trace view
internal/transport         HTTP API
migrations                 schema scripts
tests/architecture         import-boundary test
docs                       reports, config, tools, errors, eval tasks
web                        Web UI source and embedded Vite output
```

Rebuild the Web UI after changing its source, and include the updated
`web/dist/` in the change. The Go build embeds those assets into the executable.

```bash
(cd web && npm ci && npm run build)
go build -o cloud-harness ./cmd/cloud-harness
```

CI rebuilds the Web UI and fails when `web/dist/` differs from the result.
[web/README.md](web/README.md) covers frontend development, tests, and this rule.

## Tests

```bash
gofmt -l .                      # prints nothing when the tree is formatted
go build ./...
go vet ./...
go test ./... -count=1
go test -race ./... -count=1
golangci-lint run ./...         # v2.15.0, configured by .golangci.yml
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...
(cd web && npm ci && npm run lint && npm test && npm run check:dist)
```

Non-Linux builds compile and refuse programmatic execution. They do not interpret Starlark in the harness process.

### CI

`.github/workflows/ci.yml` runs the commands above on every pull request and on pushes to `main` and `dev`, in five jobs:

| Job | Runs |
|---|---|
| `go / test` | `gofmt -l .`, `go build`, `go vet`, `go test`, `go test -race` |
| `go / lint and govulncheck` | `golangci-lint` v2.15.0 and `govulncheck` v1.10.0 |
| `go / macOS command sandbox` | On a macOS runner, the `run_command` tests in `internal/tools`, including the Seatbelt isolation of control files; fails rather than skips if the sandbox cannot be applied |
| `go / build darwin/arm64`, `go / build windows/amd64` | `CGO_ENABLED=0 go build ./...` for each target |
| `web / lint, test, build, dist` | `npm ci`, `npm run lint`, `npm test`, `npm run check:dist` on Node.js 22 |

The Go jobs read the Go version from `go.mod`; the web job reads the Node.js version from `web/.nvmrc`. `govulncheck` reads the live vulnerability database, so a newly published advisory can fail CI on a commit that passed before.

### Lint baseline

`.golangci.yml` enables `govet`, `ineffassign`, `staticcheck`, `unused`, and `errcheck`. `errcheck` reports unchecked `fmt.Fprint*`/`io.WriteString` to CLI writers, deferred `Close` calls, and `rows.Close` calls; those are now assigned to `_` explicitly so the linter gates new code. The config still leaves these out:

- `staticcheck` quick-fix suggestions (`QF*`) are off. They report 11 style suggestions.
- 13 existing findings are excluded by file and message under `linters.exclusions.rules`: four uses of the deprecated `runtime.GOROOT` in `internal/hooks`, three unused declarations, two ineffectual assignments, and four smaller `staticcheck` findings. The same finding in any other file still fails. Delete a rule when its finding is fixed.

Cross-compiled targets are built, not vetted or tested: `GOOS=windows go vet ./...` fails because `internal/tools/stdio_mcp_test.go` calls `syscall.Kill`.

## License

Apache-2.0. See [LICENSE](LICENSE).

## Docs

- [docs/architecture.md](docs/architecture.md) 原始总体架构设计（v1.1 基线）
- [docs/ROADMAP.md](docs/ROADMAP.md) 架构逐章落地对照、增量演进与未完成规划（P0/P1/P2）
- [docs/cli.md](docs/cli.md) rewind modes, preview, confirmation, and safety snapshots
- [docs/config.md](docs/config.md) configuration
- [docs/policy.md](docs/policy.md) layered policy, builtin baseline, and workspace file trust
- [docs/hooks.md](docs/hooks.md) lifecycle hooks and workspace hook trust
- [docs/api.md](docs/api.md) approval queue and HTTP authentication
- [docs/tools.md](docs/tools.md) tool, poll, script, and stdio MCP servers
- [docs/errors.md](docs/errors.md) error codes
- [docs/state-machine.md](docs/state-machine.md) run and invocation transitions
- [docs/worker-starlark.md](docs/worker-starlark.md) worker isolation
- [docs/macos-desktop-plan.md](docs/macos-desktop-plan.md) macOS desktop architecture and distribution
- [ios/README.md](ios/README.md) iOS client for a remote host
- [docs/eval/tasks.json](docs/eval/tasks.json) task list
- [docs/eval/live-suite.md](docs/eval/live-suite.md) real-model eval subset
- [docs/release.md](docs/release.md) binaries and container image
- [web/APP_MAP.md](web/APP_MAP.md) Web UI 路由、浮层、公共组件与业务模块台账
- [web/FRONTEND_RULES.md](web/FRONTEND_RULES.md) Web UI 视觉与工程规范

Historical milestone reports (`m0-report.md` through `m5-report.md`, `m11-*`, and `agnes-acceptance.md`) are archived under [docs/archive/](docs/archive/).
