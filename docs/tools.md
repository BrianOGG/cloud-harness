# Tool interface

Every tool call goes through one broker. The broker checks the JSON arguments, the scoped grant, and the run budget, and only then calls the executor. A child run and a script use that same broker. Their charges are applied to the parent budget in the same transaction.

## Spec

A spec carries the name, description, JSON schema, whether it is readonly, idempotent, and pollable, a side-effect class (`none`, `reversible`, `irreversible`, or `observation`), `DataClassification`, `extract_resources`, an optional `status_probe`, and `Execute`. `DataClassification` is one of `public`, `internal`, `sensitive`, or `secret`; empty means `internal` and `Broker.Register` rejects unknown values. `Broker.Lookup` exposes the normalized class as `Fact.DataClassification`. The model sees the name, description, and schema. It does not receive `Execute` or authorization metadata.

`read_file` is pollable. `poll_tool` may target only a pollable readonly tool with side-effect class `none`. It stops when `until` matches or when `max_attempts` is hit.

## Model instructions and approval modes

The default system instructions describe Cloud Harness, workspace boundaries,
command parsing, and fact-based identity reporting. On that path, each new run
includes its configured model name when available, the process hostname when
available, and the operating system. The instructions tell the assistant to use
those facts or tool observations and not invent unverified details. If no model
is configured, no model name is added. Resume requests keep the system message
frozen with the run. The tool catalog is supplied separately in the request's
tool definitions.

The second system message is generated from the run's approval mode. Explicit
policy decisions and existing grants still apply; these are the mode defaults:

| Mode | Behavior |
| --- | --- |
| `ask` | Read-only tools and safe commands run directly; file writes and other commands wait for approval unless already authorized. |
| `safe` | Auto-authorizes only read-only file and git tools. Writes and commands do not gain authorization from this mode and wait unless already authorized (including safe commands covered by the default workspace grant). |
| `workspace-write` | Also auto-authorizes workspace-scoped file writes; other commands still wait unless already authorized. |
| `full-auto` | Calls that would otherwise prompt execute directly; the assistant must not request approval. Policy denials, workspace boundaries, and control-file protections still apply. |

Do not repeat a call while it is waiting, or repeat a policy-denied call in
`full-auto`. A text-only response ends the turn. To provide a summary or memory
updates explicitly, use `finish_turn` with `final_answer` and optional
`turn_summary` and `memory_delta`. Both `finish_turn` and `ask_user` must be the
only tool call in their response.

Plan mode uses a separate read-only digest and the tools actually offered by its
filtered registry; it cannot write files or execute commands. Child runs use a
separate digest that asks them to report blockers instead of requesting a user
decision; their registry excludes `ask_user` and delegation.

## Workspace tools

`load_skill` (`readonly`, idempotent) loads one discovered
`.agents/skills/<name>/SKILL.md` by its `name` argument. The result is
`{name, content, truncated}`, where `content` includes frontmatter and body.
The workspace file takes precedence over a same-named global skill. Unlisted
names beyond the catalog cap can be loaded explicitly. Missing names return
`tool_error`. `content` has a 64 KiB cap including the truncation marker.

The workspace file and command tools below resolve paths through `resolveInside`, which evaluates symlinks on existing paths (and on the nearest existing parent directory for not-yet-existing targets) and denies any target that resolves outside the evaluated workspace root with `auth_denied`.

- `read_file` (`readonly`, `pollable`, side-effect `none`): reads a UTF-8 file inside the workspace. Accepts required `path` and optional 1-based inclusive `start_line` and `end_line`. Returns `{path, content, total_lines, start_line, end_line, truncated}` and includes an explicit `notice` whenever content is truncated by the 1MiB cap or by the requested line range.
- `write_file` (side-effect `reversible`, `status_probe`): writes a UTF-8 file (up to 1MiB) inside the workspace. Subject to the session's approval mode.
- `edit_file` (side-effect `reversible`, `status_probe`): surgical string replacement in a UTF-8 file inside the workspace. Accepts required `path`, `old_string`, and `new_string`. Requires `old_string` to match exactly once in the file; zero or multiple matches return an error and leave the file untouched. Subject to the session's approval mode, using the same permission and status-probe machinery as `write_file`.
- `list_dir` (`readonly`, `pollable`, side-effect `none`): lists entries in one workspace directory without recursing. Accepts optional `path` (default `.`), skips `.git` and `.cloud-harness` entries, caps results at 200 entries, and returns `{path, entries, count, total, truncated}`. Each entry has `name`, workspace-relative `path`, `type` (`file`, `directory`, `symlink`, or `other`), and `size` for regular files.
- `list_files` (`readonly`, `pollable`, side-effect `none`): lists workspace-relative file paths, optionally filtered by `pattern` (glob). Skips `.git` and `.cloud-harness` directories, caps results at 200 files, and includes a truncation `notice` when capped.
- `grep` (`readonly`, `pollable`, side-effect `none`): pure-Go (`regexp` + `bufio`) search over workspace files, skipping `.git` and `.cloud-harness`. Accepts required `pattern`, optional `glob` file filter, optional `literal` boolean (treats `pattern` as literal text instead of regex), and optional `max_hits` (default 50, hard cap 200). Returns `file:line:content` matches with `truncated` and an explicit `notice` when capped.
- `git_status` (`readonly`, `pollable`, side-effect `none`): runs `git status --porcelain=v1 -b` in the workspace root using a fixed argument vector (never a shell). Takes no arguments and returns `{status, stdout, lines, clean, truncated}` (or a clean `tool_error` if git is unavailable or the workspace is not a git repository).
- `git_diff` (`readonly`, `pollable`, side-effect `none`): runs `git diff --no-color --no-ext-diff` in the workspace root with optional `staged` (`--staged`) and optional `path` (resolved inside the workspace via `resolveInside`). Returns `{diff, stdout, staged, path, truncated}` (or a clean `tool_error` outside a git repository).
- `git_log` (`readonly`, `pollable`, side-effect `none`): runs `git log -n <limit> --no-color` in the workspace root with optional `limit` (default 20, hard cap 100). Returns `{log, stdout, limit, truncated}` (or a clean `tool_error` outside a git repository).
- `run_command`: runs a single command in the workspace without a shell (default 120s timeout); whether dangerous commands need approval depends on the session approval mode. Only `ls`, `pwd`, and `wc` with workspace-contained path arguments are safe. Pipes, redirection, and shell operators require an exact approved command grant (or full-auto policy authority) and run through `/bin/sh -c`. Optional `cwd` must resolve inside the workspace via `resolveInside`. Passes only whitelisted environment variables (`PATH`, `HOME`, `LANG`, `LC_ALL`, `TERM`, plus any configured in `command_env_allow`). Returns `{argv, stdout, stderr, exit_code, truncated}` with an explicit truncation marker and `notice` when output reaches the 1MiB cap. On Linux, when unprivileged user namespaces are available, the command runs in a private user and mount namespace where `.cloud-harness` and the harness configuration directory are masked by empty tmpfs mounts, so it cannot read or write harness control files or the trust store there; for `--worktree` runs the original workspace control directory is masked the same way while the run worktree stays available, and when the configuration directory contains the workspace `run_command` fails closed; on a restricted kernel, approved dangerous commands are not started. On macOS the command runs under a Seatbelt profile (`/usr/bin/sandbox-exec`) that denies every file operation on the same directories, with the same worktree and fail-closed behavior; a command is not started unless the harness has confirmed from inside the sandbox that the kernel refuses them (see [Control files on macOS](config.md#control-files-on-macos)). Windows has neither protection. On Linux, the command and its child processes also run under kernel resource limits for memory, CPU time, file size, open files, and process count (see [Command resource limits](config.md#command-resource-limits)). A command the kernel kills at its CPU time or file size limit fails with `resource_limit` and a message naming the limit and its `command_limits` field. The data of a command that failed for a reason attributed to a limit carries `resource_limit: {resource, limit, certain, message}`; `certain` is `false` when the limit is inferred from the exit status, memory use, or error output (for example `Cannot fork`, `Too many open files`, `out of memory`) of a command that exited on its own.

`execute_program` runs only after the allowlist is granted. A side-effect tool must be listed in `confirm_side_effects` or the script does not start. When the `execute_program` invocation is approved, or allowed by the active policy/full-auto mode, Cloud Harness creates run-scoped grants for the declared nested tools before the script starts. During the script, a tool outside the allowlist returns `auth_denied`. The worker cannot open files, load modules, or open the network. See [worker-starlark.md](worker-starlark.md).

`delegate_task` starts a child run for `goal` (required), with optional `agent`, `relevant_context`, `success_criteria`, `output_contract`, `allowed_tools`, `max_model_calls`, and `max_tool_calls`. The named agent can narrow `allowed_tools`, cap the child's budget, override its model, and add system instructions. See the [child agent reference](cli.md#select-an-agent-with-delegate_task).

`success_criteria` tells the child what counts as done, and `output_contract` gives the expected output shape. The parent checks the child's summary and self-assessment against the criteria. It returns `{child_run_id, status, summary, success, unmet}` and adds `error` on failure. Unmet criteria set `success` to `false` in the result. The child has its own trace and checkpoint, and cancelling the parent cancels the child.

A child that needs user input, approval, more budget, or reconciliation is not
failed or orphaned. Its run stays `WAITING` with the same id and checkpoint, its
parent delegate invocation stays `RUNNING`, and the parent run enters
`WAITING (CHILD)`. Resume the child through the ordinary run response/answer/
budget/reconciliation endpoint. When the child becomes terminal, the harness
atomically stores the result on the parent invocation, appends `child.done`
(`decision: "child_done"`), and resumes the parent with the original batch's tool
results. Child failure and cancellation produce the same explicit parent result.
Service recovery scans these parent waits and retries an interrupted wake without
replaying an `UNKNOWN` tool call.

Multiple independent, valid, auto-authorized `delegate_task` calls in one model
response can run concurrently. `max_child_concurrency` (default `4`, from
`RuntimeLimits.MaxChildConcurrency`) bounds active children; all parent and child
budget charges remain atomic. The parent waits once for the group, allows
finished siblings to record results while another child is waiting, and continues
only when every child is terminal. A mixed batch, invalid delegate, or any call
that needs approval falls back to the existing ordered serial `Drive` path.

## Expert consultation

The main model can call `ask_oracle` to get a second opinion on a difficult
question. Supply a nonempty `question` and optionally a selected `code` snippet
and additional `context`. Code and context are limited to 8 KiB and 4 KiB,
respectively. Oversized fields carry a truncation notice within the limit. The
tool masks common credentials in the supplied text before forwarding it, using
text patterns from `export --sanitize` such as API keys, bearer <redacted>, and
credential assignments.

The consultation uses the `planner` [model profile](config.md#model-profiles)
or the default model if `planner` is unset. It returns `{ "answer": "…" }` as
untrusted advice for the main model. The consultation receives no tool
definitions. `delegate_task` excludes `ask_oracle` from child tool sets.

A run can start up to three consultations, even after resuming or rewinding
the same run. Each provider attempt uses one of the run's `model_calls`, including
429 and 5xx retries and the planner's fallback attempt. A call limit returns
`budget_exhausted` before sending another request. Reported token usage
contributes to the same `stats` estimates as other model responses.

`oracle_max_cost_usd` optionally sets a per-run estimated cost limit. Before a
new consultation request is sent, the run's existing `oracle.asked` events are
recounted using each event's model and input/output token counts, with prices
from `model_prices`. When that accumulated cost is at or above the limit, the
request is denied with `budget_exhausted`, and `oracle.failed` records
`reason: "budget"`. Zero or an omitted limit disables this cost check. Since a
consultation's token usage is unknown until its response arrives, one
consultation can put the run over the limit; that cost is recorded and the next
consultation is blocked before its request is sent. Models without an entry in
`model_prices` add zero to the oracle total and are governed only by the
three-consultation limit.

`oracle.asked` records the question length in characters, the code bytes sent,
the last model called, reported token counts, and elapsed milliseconds. A
failed consultation records `oracle.failed` with `budget_exhausted`, `budget`,
`upstream_error`, or `timeout`. These event payloads contain no prompt text.

## Browser

`browser_navigate(url)` drives the session-scoped, server-side Chromium browser. Only absolute HTTP and HTTPS URLs are accepted; credentials and schemes such as `file:`, `javascript:`, and `about:` are rejected before launch. Navigation is a reversible side effect and egress to the destination origin. The browser is started on demand, reused across turns of the same Cloud Harness session, and exits after an idle timeout. It uses a non-persistent profile under the harness configuration directory (`<config>/browser/<session-id>/`), never workspace storage.

`browser_screenshot` observes the current page. `full_page` defaults to `false`. Its JSON result contains `ok`, `url`, `title`, `image_persisted`, and—after successful persistence—an `image_artifacts` array with `id`, `sha256`, `media_type`, `width`, `height`, and `size_bytes`. Image bytes are never encoded into tool text, events, or checkpoints. The JPEG is stored out of line under the harness configuration directory and is scoped to the producing run; the chat process tool card uses that metadata to fetch and render it when `image_persisted` is true. For a vision-capable model the harness also attaches the bounded JPEG as image input subject to the normal image limits; a text-only model receives only the JSON metadata. If persistence fails the model must not tell the user that the image is visible. The screenshot is read-only on the target but is still origin-scoped egress because page content returns to the model.

`browser_click(x, y, button?, click_count?)`、`browser_type(text, clear?)` 和 `browser_scroll(delta_y, delta_x?, x?, y?)` 操作当前页面。有效的人工接管租约会暂停这些 Agent 输入；坐标、按钮、点击次数、文本长度和滚动增量都有边界校验。

`browser_read_dom(max_nodes?, max_bytes?)` 返回当前主框架的精简可访问性文本，包含 `url`、`title`、`text`、`truncated`、`nodes` 和 `data_classification`。脚本、样式、隐藏元素、密码值和嵌入框架文档会被过滤或明确标记省略；文本在页面侧和 Go 侧分别限制节点数与 UTF-8 字节数。它属于观察操作，在人工接管期间仍可读取，但同样受到 origin 授权约束。

所有浏览器工具都经过 Broker 并分类为 `sensitive`：导航和输入可能发送状态，截图和 DOM 读取会把页面内容返回给模型。它们需要有效的 origin-scoped `egress` grant 或显式审批；普通 call grant 不足。legacy 敏感文件读取守卫触发后，只有 `egress` grant 可以授权非 secret 外发；后续分类结果按 grant/审批矩阵处理，secret 结果始终拒绝。计划模式不暴露这些工具，子 Run 不继承父浏览器会话或浏览器授权。

## MCP

Local stdio MCP servers listed under `servers` in the configuration file (see
[config.md](config.md#mcp-servers)) are started by every command that executes a
run: `serve`, `run`, `chat`, `runs resume`, and `runs recover`. Each server is a
subprocess that speaks newline-delimited JSON-RPC 2.0 on stdin/stdout. The
harness sends `initialize`, `notifications/initialized`, and `tools/list`
(following `nextCursor` until the last page, at most 100 pages), then registers
every discovered tool in the broker as `mcp.<server>.<tool>`.

Streamable HTTP clients POST JSON-RPC messages, accept JSON or SSE responses,
and carry the negotiated protocol version and session ID across requests.
Connection controls under **扩展 → MCP 服务** open, close and refresh the inventory. A
session-expired response withdraws that connection's tools from all workspace
brokers. Pending approvals remain retryable after the user reconnects and
rediscovers the tools. The client supports MCP tool
requests over POST and server session termination over DELETE. It does not
subscribe to a standalone GET notification stream or the legacy SSE transport.

When the model supplies an `idempotency_key`, the Broker binds that trusted key
to the executor context and both stdio and Streamable HTTP `tools/call` requests
forward it as `params._meta["idempotency-key"]`. The key is never mixed into
model-controlled tool arguments. Requests without a key keep the legacy shape.
An `UNKNOWN` outcome is not replayed automatically; a server that does not
support the metadata key must reject or require approval rather than silently
retrying without it.

For up to 32 MCP tools in a run's filtered catalog, the provider sees the
individual schemas immediately. Above that threshold it sees
`search_mcp_tools` when the run permits that tool. Search by name or
description and page with `offset`. Up to eight matching schemas are offered
on the next step. Checkpoints save the selected names. Resume intersects them
with the current catalog, plan mode and child allowlist. Search is a charged
local metadata call. Invoking a selected tool still goes through the broker.

Lifecycle:

- Servers start concurrently when the command starts. Start plus discovery is
  limited to 30 seconds per server.
- A server that cannot start, does not answer, or returns an invalid tool list
  is skipped with a `warning: mcp server "<name>" is unavailable ...` line on
  stderr. The command and the other servers continue; the failed server's tools
  are not registered.
- A discovered tool is skipped with a warning when its name contains characters
  other than letters, digits, `_`, `-`, and `.`, or when the name is already
  registered.
- If a server exits later, its tools stay listed and the next call restarts the
  subprocess and repeats the initialize handshake. A server that stops reading
  its stdin is killed when a call's time limit passes.
- Approving a call whose tool is not registered in the current process (for
  example `runs resume --decision approve` while the server cannot start) is
  rejected and the run keeps waiting for approval, so the approval can be
  repeated after the server is back.
- When the command exits, every server's process group is killed and reaped. On
  Linux the subprocess also receives SIGKILL if the harness itself dies.
- The subprocess inherits the harness working directory and only `PATH`, `HOME`,
  `LANG`, `LC_ALL`, `TERM`, and `TMPDIR` from the environment. Its stderr is
  discarded.

Calls use the same path as built-in tools: arguments are checked against the
server's `inputSchema`, the call is charged to the tool budget, `policy.json`
rules match the full name (`{"tool": "mcp.files.search", "effect": "allow"}`),
`PreToolUse` / `PostToolUse` hooks run, and the invocation, policy decision, and
approval are stored like any other. Arguments are forwarded to the server byte
for byte. One call is limited to 15 seconds and 64 KiB of result.

Results reach the model as text. `text` blocks and the text of embedded
resources are passed on. Image, audio, and binary resource blocks are replaced
by a note with the kind, MIME type, and size, because the bytes are not
forwarded to the model.

A call that times out before the request was sent is recorded as a failed tool
call. For a non-readonly server, a call that was sent but did not return a
confirmed result is marked UNKNOWN and the run waits for reconciliation rather
than being recorded as an ordinary failure or replayed automatically.

| Server setting | Tool class | Default without a policy rule |
| --- | --- | --- |
| `readonly: false` (default) | reversible, egress scope = server name | waits for approval on every call |
| `readonly: true` | no side effect, HTTP still counts as egress | denied; needs a `policy.json` `allow` rule |

Every remote HTTP tool and each non-readonly stdio tool counts as egress: after the run has read
sensitive data it is denied unless an explicit egress grant exists.
`readonly` is a declaration by whoever wrote the configuration; the harness
cannot verify it.

Child runs started by `delegate_task` never receive an automatic grant for an
MCP tool, including when the tool is named in `allowed_tools`, and
`policy.json` `allow` rules do not widen a child's permissions. A child MCP call
that needs approval leaves the child in `WAITING (APPROVAL)` and the parent in
`WAITING (CHILD)`; the approval queue and response endpoint operate on the child
run id. After approval, the child resumes in place and its terminal result wakes
the parent. Agent definitions under `.cloud-harness/agents` cannot list MCP tools.

OpenAI-compatible endpoints only accept function names made of letters, digits,
`_`, and `-`, up to 64 characters. The provider adapter therefore sends
`mcp.files.search` as `mcp_files_search` (with a hash suffix if that would
collide or exceed the limit) and maps the model's calls back. Policy, grants,
events, and stored invocations always use the dotted name.

`doctor` reports the real state, see [cli.md](cli.md).

In-process mapping helpers remain: `ToMCPTool` maps a spec to `{name, description, inputSchema}`. `MCPErrorResult` maps a denial to an MCP tool result with `isError` and the domain code. `StaticMCP.Discover` returns the specs it was given without starting a process.

## Permission

A grant names the tool, the operation, the resource scope, the run, and the expiry. A grant for `/ws/project` does not cover `/ws/project-other` or `/etc`.

Egress authorization combines the tool spec class with the highest class observed
so far in the run. The legacy sensitive-file-read flag is evaluated first as a
hard guard and remains active across checkpoints; it requires an explicit
`egress` grant and cannot be bypassed by approval alone.

| Highest class | Egress rule |
| --- | --- |
| `public`, `internal` | Existing grant/policy/approval-mode rules; readonly non-egress defaults are unchanged. |
| `sensitive` | Requires an active grant with operation `egress`, or an explicit approval when the call supports approval. A call grant or policy allow alone does not authorize egress. The legacy `SensitiveSeen` file-read guard remains a hard denial unless an `egress` grant exists; approval alone does not bypass it. |
| `secret` | Denied even with an egress grant or approval. |

The broker also classifies returned JSON with the shared credential scanner, so
a tool cannot downgrade secret output by declaring `internal`. The run folds
that result into its observed maximum before the next tool or nested egress call.
