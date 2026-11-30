# 分层权限策略（policy.json）

权限策略由 `internal/security` 独立读取，不需要在主配置中增加字段。每个 run
启动时读取一次两层文件，按以下顺序找到第一条匹配规则后停止：

0. 内置的控制文件保护：文件工具读写 `.cloud-harness/**` 一律拒绝，任何规则都不能覆盖
   （见[内置基线](#效果与内置基线)第 3 条）。
1. 工作区：`<workspace>/.cloud-harness/policy.json`，按文件内顺序。该文件需要用户
   [显式信任](#工作区文件的信任)；未信任时只有其中的 `deny` 规则参与求值。
2. 全局：`<配置目录>/policy.json`，按文件内顺序。
3. 其余内置基线规则。
4. 默认 `ask`。

配置目录沿用 `CLOUD_HARNESS_CONFIG` 指向的主配置文件的所在目录。没有设置
`CLOUD_HARNESS_CONFIG` 时，使用 Go `os.UserConfigDir()` 下的 `cloud-harness`
目录；Linux 上通常为 `$XDG_CONFIG_HOME/cloud-harness`，未设置 XDG 时通常为
`~/.config/cloud-harness`。工作区路径与工具实际执行的工作区一致；使用 worktree
隔离时，为该 run 的 worktree 路径。

工作区文件需要显式信任后才完全生效，见[工作区文件的信任](#工作区文件的信任)。
策略文件缺失表示该层没有规则。文件存在但 JSON、字段类型、必填字段、effect、
glob 或未知字段有误时，run 启动失败，错误指出文件路径和问题，规则错误还包含
从 1 开始的规则序号。空策略写成 `{"rules":[]}`。

## 文件格式与规则字段

```json
{
  "rules": [
    {"tool": "read_file", "path_glob": "fixtures/.env", "effect": "allow"},
    {"tool": "write_file", "path_glob": "generated/**", "effect": "allow"},
    {"tool": "run_command", "command_prefix": "go test", "effect": "allow"},
    {"tool": "write_file", "path_glob": "protected/**", "effect": "deny"},
    {"tool": "*", "effect": "ask"}
  ]
}
```

| 字段 | 必填 | 含义 |
| --- | --- | --- |
| `tool` | 是 | 工具全名或 `*`；不支持 `read_*` 这样的部分通配。 |
| `path_glob` | 否 | 目标路径模式；相对模式以执行工作区为根，绝对模式匹配绝对路径。 |
| `command_prefix` | 否 | 命令或脚本前缀，`tool` 须为 `*` 或命令工具：`run_command`、`execute_program`、`shell`、`bash`、`exec_command`。当前 `execute_program` 的命令内容是 `script` 参数。 |
| `effect` | 是 | `allow`、`ask`、`deny` 之一，区分大小写。 |
| `origin` | 否 | 浏览器工具的精确源，例如 `https://example.com` 或 `http://localhost:3000`；不得包含凭据、路径、查询或 fragment。 |
| `origin_glob` | 否 | 浏览器源通配；`*`/`?` 不跨 DNS label，完整 label `**` 匹配零个或多个 label。不能与 `origin` 同用。 |

同一条规则中的选择条件必须同时满足。路径分隔符使用 `/`；`*`、`?`、`[abc]`
遵循标准库 `path.Match` 语义，不跨目录。独立路径段 `**` 匹配零个或多个目录，
因此 `**/.env` 同时匹配 `.env` 和 `a/b/.env`，`generated/**` 匹配任意深度。
路径会规范化，并检查可解析的符号链接目标；工作区外路径应使用绝对模式。
一个调用有多个文件目标时，`allow` 的路径条件必须覆盖全部目标；`deny`、`ask`
命中任意目标即匹配。没有路径的调用不会匹配带 `path_glob` 的规则。

命令和前缀去除首尾空白后比较；前缀之后必须是空白或命令结束。例如 `go test`
匹配 `go test ./...`，不匹配 `go testevil`。命令内容不会作为文件路径进行匹配；
命令工具的 `path_glob` 使用显式 `cwd`。规则可以同时指定 `cwd` 模式和命令前缀。

复合 shell 命令会对 `;`、`&&`、`||`、`|`、`&`、换行、`$(...)` 和反引号
中的命令段尽力匹配 `command_prefix` 拒绝规则；任一段命中即拒绝，即使外层命令匹配了
允许规则。此检查会保守处理引号内的分隔符，并非完整 shell 语法分析器。
`allow` 和 `ask` 仍只匹配整串命令，普通命令的分层、首条匹配顺序保持不变。

`full-auto` 使用当前回合快照中的审批模式，自动授予精确命令权限，可执行工作区外路径、
shell 管道、重定向及通配符展开；其他模式仍要求既有命令审批，且不执行 shell 语法。
仅 `full-auto` 的 `cwd` 可指定已存在的工作区外绝对目录，仍拒绝控制文件目录及其别名；
相对路径越界不放宽。所有危险命令仍经过资源限制和控制文件隐藏沙箱，沙箱不可用时不启动。
文件工具的工作区边界保持不变：`write_file`/`edit_file` 不能借此写工作区外文件。
人工批准后若资源仍无法解析，该调用返回 `auth_denied`，回合把结果交给模型继续处理。


## 浏览器源审批

`browser_navigate` 和 `browser_screenshot` 使用 `origin`/`origin_glob` 选择器；URL 不会塞进 `path_glob`。审批后的源 Grant 属于当前 Cloud Harness session，并覆盖该源上的导航与截图，但不会授予子任务。四种模式语义为：`ask` 对新源询问；`safe` 不自动允许导航或截图，只接受已有源 Grant；`workspace-write` 只自动允许字面 loopback（`localhost`、`127.0.0.1`、`[::1]`）上的浏览器访问，不通过 DNS 判断，`localhost.attacker.test` 和重绑定域名不符合；`full-auto` 自动允许未被策略 `deny` 的源，但仍受敏感读取后的外发限制。

## 效果与内置基线

`allow` 自动放行当前工具调用，跳过人工审批。调用仍须通过 Broker 的参数校验、
预算检查、资源解析、工作区边界和敏感信息外发等既有约束。自动放行产生的权限只
绑定当前 run、session、invocation 和目标资源，不会变成后续调用的通用 Grant。
子任务仍受 `childGrants` 和工具交集限制，显式空工具集仍为空；策略不会增加子任务
原本没有的权限。Starlark 和轮询的既有预授权、确认要求也继续生效，其内部调用
同样检查策略拒绝。

`deny` 硬拦截，工具不执行、不消耗工具预算，也不会进入人工审批。工具结果包含
`auth_denied`、来源层和规则摘要，例如：

```text
policy deny (builtin): file read matches **/.env or **/.env.* (except .env.example)
```

这个结果会发送给模型，模型可以选择其他工具或路径。批次中的后续调用继续遵循
既有拒绝后的跳过规则。

`ask` 将控制权交回现有 Permission/Grant 门控：需要审批的调用继续进入
`WAITING(APPROVAL)`，已有有效 Grant 或原本允许的只读调用继续按既有行为处理。
因此，两层文件都不存在时，除下列基线拒绝外，行为与引入策略前一致。

内置基线共 3 条：

1. 文件读取目标名为 `.env` 或 `.env.*` 时拒绝；准确命名为 `.env.example` 的文件除外。
   例如 `.env.local` 和 `.env.example.local` 会被拒绝。
2. 文件写入目标位于执行工作区之外时拒绝，包括 `..` 越界和符号链接指向工作区外的目标。
3. 文件工具读取或写入执行工作区的 `.cloud-harness/**` 时拒绝。该目录保存 harness 的
   控制文件：`hooks.json`、`policy.json`、默认数据库 `harness.db`、快照和 worktree
   元数据。目录名不区分大小写，路径先规范化并解析符号链接，因此 `a/../.cloud-harness/x`
   和指向该目录的符号链接同样被拒绝；`.cloud-harness` 本身是符号链接时，它指向的目录按真实
   路径同样受保护。`list_dir`、`list_files` 和 `grep` 遍历工作区时跳过该目录，以及解析后位于该目录内
   的符号链接。结果为
   `policy deny (builtin): file access to .cloud-harness/** (harness control files)`。

第 1、2 条位于用户规则之后，用户规则可以显式覆盖，比如示例中的 `fixtures/.env`。
覆盖基线仍然遵循工具自身的硬约束；本地文件工具原有的工作区外写入限制不会被
`allow` 取消。第 3 条在所有用户规则之前求值，工作区和全局的 `allow`（包括
`{"tool":"*","effect":"allow"}`）都不能覆盖：agent 不应通过文件工具修改决定自身权限的
文件，也不应读取保存其他会话内容的数据库。需要修改这些文件时，由用户在 harness 之外
编辑。消息中的 `@文件` 引用使用同一判定，同样不能引用该目录下的文件。

文件基线针对文件工具的目标路径。`run_command` 不解析 shell 命令内部的文件访问，
但在 Linux 且支持非特权用户命名空间时，命令运行在私有用户/挂载命名空间中，
`.cloud-harness` 和 harness 配置目录被替换为空目录，不能读写 `.cloud-harness/**`
或 `trust.json`；`--worktree` 运行时，原工作区的 `.cloud-harness` 同样被掩盖，
只有当前 worktree 被保留绑定，因此看不到共享的运行数据库或其他 worktree。
如果配置目录包含工作区，无法在不隐藏工作区的情况下掩盖它，`run_command` 会直接失败；
受限 Linux 内核无法应用该掩盖时，
已批准的危险命令不会启动，只读安全命令仍走仅资源限制路径。
macOS 上命令通过系统自带的 `/usr/bin/sandbox-exec` 在 Seatbelt 沙箱中运行，
配置文件拒绝对同样这些目录的一切文件操作（读、写、stat、硬链接、克隆、改名、删除，
均返回 `Operation not permitted`），`--worktree` 运行时同样只保留当前 worktree；
这些目录之上的各级目录在命令运行期间不能被改名或删除，否则控制文件会换一个不受规则
约束的路径。尚不存在的控制目录会在命令启动前被创建为空目录并保留，命令留下的后台进程
因此也无法以其他大小写创建它。命令启动前，harness 在沙箱内确认每个受保护路径确实被内核拒绝，无法确认
（`sandbox-exec` 不存在、harness 自身已在另一个沙箱内、路径无法写入配置文件、
尚不存在的控制目录无法由 harness 预先创建等）时命令
不会启动；沙箱完全不可用时与受限 Linux 内核相同：已批准的危险命令不启动，安全命令照常
运行。两种平台上这都只约束命令自己的进程树：命令若让沙箱外的服务（launchd、
`open` 启动的应用、Apple 事件、ssh、Docker 守护进程）代为访问文件，不在隔离范围内。
Windows 没有这层隔离。允许集中的 `ls`/`pwd`/`wc`
参数若直接指向该目录也会被拒绝。工作区 `hooks.json`、`policy.json` 仍按内容信任，
见下一节。`git_diff`、`git_status` 在未指定路径时输出整个仓库的结果；如果仓库跟踪了
`.cloud-harness/` 下的文件，其差异会出现在输出中。

示例最后的通配 `ask` 会停止后续层和第 1、2 条基线的求值，只希望为少数操作增加规则时，
应省略这一条，使其他调用继续经过全局规则和基线。

## 工作区文件的信任

工作区的 `.cloud-harness/policy.json` 和 `.cloud-harness/hooks.json` 位于 agent 可以
通过已审批命令写入的目录中，而它们的内容能够放行工具调用、运行 shell 命令。因此这两个
文件只有在用户信任其**当前内容**后才生效：

- 信任按文件内容的 SHA-256 记录，一条记录对应一个工作区的一个文件。内容有任何变化
  （包括空白字符）后，状态变为 `changed`，需要重新确认；改回已信任的内容则恢复为
  `trusted`。
- 记录保存在 `<配置目录>/trust.json`（权限 `0600`），与全局 `policy.json`、`hooks.json`
  同目录，位于工作区之外，文件工具无法写入。`trust approve` 和 `trust revoke` 修改记录时
  通过同目录的 `trust.json.lock` 串行化，并发执行不会互相覆盖；该文件由操作系统级锁保护，
  进程异常退出后留下的锁文件会在下次命令中被复用，不需要手动删除。命令最多等待 5 秒；
  仍被其他进程占用时会报错并给出锁文件路径。如果配置目录位于工作区内部，信任记录会
  暴露给 agent，此时工作区文件一律视为未信任，`trust approve` 也会拒绝写入，并提示把
  配置目录移到工作区之外。
- 使用 `--worktree` 时，run 的 worktree 位于 `<workspace>/.cloud-harness/worktrees/<run>`，
  沿用原工作区的信任记录；worktree 中文件的内容哈希仍须与记录一致。
- 全局层文件不需要信任，它们本来就只能由用户在工作区之外编辑。

| 状态 | 含义 | `policy.json` 的效果 |
| --- | --- | --- |
| `missing` | 文件不存在 | 该层没有规则 |
| `trusted` | 当前内容已被信任 | 全部规则生效 |
| `untrusted` | 文件存在，从未被信任 | 只有 `deny` 规则生效；`allow` 和 `ask` 规则被跳过 |
| `changed` | 被信任的是另一份内容 | 同 `untrusted` |

未信任文件中的 `deny` 只会进一步收紧权限，所以继续生效；`allow` 会跳过人工审批，`ask`
会截断后面的全局规则和基线，二者都可能放宽权限，所以被跳过，调用继续交给全局层、基线
和默认的 `ask`。未信任的文件仍然会被校验，格式错误同样导致 run 启动失败。

存在未信任或已变更的文件时：

- `run`、`chat`、`serve` 启动时在 stderr 输出 `warning: workspace policy.json is not
  trusted: ...`，说明哪些内容未生效以及如何确认。
- 每个 run 记录持久事件 `config.untrusted`，包含文件名、路径、状态、内容哈希和同样的
  说明，不包含文件正文。
- `doctor` 的 `policy` 和 `workspace_trust` 检查为 `warn`。

用 CLI 查看和确认：

```sh
cloud-harness trust status  [--workspace dir] [--json]
cloud-harness trust approve [--workspace dir] [--yes]
cloud-harness trust revoke  [--workspace dir]
```

`trust approve` 先校验两个文件，再逐个显示待确认文件的路径、哈希和完整内容，在终端上
询问 `Trust this content for <workspace>? [y/N]`，默认为否。被记录的哈希就是所显示内容
的哈希。非终端环境必须显式传入 `--yes`，否则不写入任何记录并以退出码 1 结束。
`trust revoke` 删除该工作区的全部信任记录。详见 [CLI 参考](cli.md#trust)。

策略快照中保存了装载时的信任状态；恢复 run 时沿用快照，不会因为之后的确认而改变。
引入信任机制之前保存的快照没有信任状态，其中的工作区规则在恢复时按未信任处理。

## 装载快照与事件

run 启动后修改或删除策略文件，只影响以后启动的 run。策略快照写入已有 checkpoint；
审批、预算和用户等待恢复时继续使用原快照，包括由新进程恢复。引入策略前生成、
没有策略快照的旧 checkpoint 在首次恢复时装载策略。

每次实际策略判定记录持久事件 `policy.decided`，包含 `effect`、`source`
（`workspace` / `global` / `builtin` / `default`）、工具名、规则摘要和可选规则序号。
同一 invocation 的预检查、执行和审批恢复共用一个事件，不重复记录。
事件不包含文件正文、工具参数或命令全文；命令内容与规则中的 `command_prefix`
只以 SHA-256 哈希记录。嵌套轮询或脚本目标检查有自己的判定事件。

## 查询决策审计

```sh
cloud-harness policy decisions
cloud-harness policy decisions --run run_123 --tool write_file
cloud-harness policy decisions --effect deny --since 2026-11-19T00:00:00Z
cloud-harness policy decisions --limit 100 --db /path/to/harness.db --json
```

默认按事件时间倒序返回最近 50 条 `policy.decided`。`--limit` 必须为正整数，
超过 500 时按 500 处理。先过滤，再排序并应用条数限制；时间相同时按 run ID
升序、同一 run 的事件序号倒序，保证输出稳定。

| 参数 | 含义 |
| --- | --- |
| `--run ID` | 精确匹配 run ID。 |
| `--tool NAME` | 精确匹配工具名。 |
| `--effect allow\|ask\|deny` | 只显示指定效果。 |
| `--since RFC3339` | 只显示该时刻及之后的事件，包含边界；支持时区偏移和小数秒。 |
| `--limit N` | 返回条数，默认 50，最多 500。 |
| `--db path` | 沿用已有配置选择数据库，可显式覆盖。 |
| `--workspace dir` | 解析默认相对数据库路径时使用的工作区，默认当前目录。 |
| `--json` | 输出 JSON 数组；没有匹配记录时为 `[]`。 |

文本输出每条包括时间、run、工具名、效果、来源层和规则摘要。来源层为
`workspace`、`global`、`builtin` 或 `default`；用户规则摘要包括匹配的工具名、
可选 `path_glob`，命令前缀仍只显示已有哈希。内置和默认规则显示其现有说明。
JSON 额外保留 invocation ID 和可选规则序号，便于关联同一次调用。
审计只投影已有决策字段，不展开工具参数、文件正文、工具结果或完整命令。

查询使用只读数据库连接，不执行迁移，不启动 provider 或 MCP，不重新装载当前
策略文件。即使策略文件随后变更，仍可查询历史判定。空库、数据库尚未创建、
不存在的 run 或无匹配记录均返回空列表，不创建数据库。参数错误退出码为 2，
数据库或决策事件损坏等读取错误退出码为 1。

## doctor 策略汇总

`cloud-harness doctor [--workspace dir] [--db path] [--json]` 的 `policy` 检查列出：

- workspace、global 的策略文件路径、是否加载及规则数；缺失文件显示 0，空规则
  文件显示已加载且为 0。路径沿用上文配置目录约定。
- workspace 层的文件存在但未被信任或内容已变更时，该项附带
  `[untrusted: allow and ask rules are not applied; run `cloud-harness trust approve`]`
  （或 `changed`），`policy` 检查为 `warn`。JSON 汇总中对应层带有 `trust` 字段。
- builtin 基线为内置规则（`embedded`），共 3 条，没有对应的磁盘规则文件。
- 从全部保留的 `policy.decided` 事件统计的 `allow`、`ask`、`deny` 次数。
  不受查询的 50/500 条限制；空库或数据库尚未创建时各项为 0。

规则文件汇总描述当前配置，历史决策计数描述 run 实际使用的策略快照；二者可能
因配置变更而不同。doctor 不输出规则正文或命令前缀，不读取工具参数、结果、
checkpoint 或模型内容来推断决策；汇总的事件读取只访问决策事件正文和关联 ID。
整个检查保持只读。策略文件加载失败或事件不可读时，`policy` 检查报告失败。

## 会话审批模式

输入框可选择 `ask`、`safe`、`workspace-write` 或 `full-auto`（完全自主）。偏好保存在当前 serve 数据库的
`session_preferences` 表中；每次运行还把所选模式写入 checkpoint，暂停恢复不受
之后的会话选择影响。模式不改写 `policy.json`。

| 模式 | 新增自动放行范围 |
| --- | --- |
| `ask` | 不额外授权，沿用现有 policy 和工具权限 |
| `safe` | `read_file`、`list_dir`、`list_files`、`grep`、`git_status`、`git_diff`、`git_log`；已有 policy allow 仍生效 |
| `workspace-write` | 在 safe 基础上，允许工作区内的 `write_file`、`edit_file` |
| `full-auto` | 将 policy 返回的 Ask 自动提升为 Allow，包括命令、写入和其他工具；policy 返回的 Deny 仍为终态 |

所有模式都先检查 policy；内置或用户规则返回的 deny 不可覆盖。`full-auto` 的选取
需要确认风险勾选并按完全自主处理；误操作或提示注入可能修改文件、执行命令或对外发送数据，
既有拒绝规则仍生效，但不构成安全保障。模式只对下一轮生效，进行中的回合继续使用 checkpoint
中的模式快照。工作区写入必须同时满足词法路径和符号链接解析后路径均在工作区内，且不属于
`.cloud-harness/**`。`ask`、`safe`、`workspace-write` 不会自动批准 `run_command` 或工作区外写入：
没有其他有效许可时仍按原权限询问；内置边界或用户规则已经 deny 的请求继续拒绝。敏感数据
外发防护、子任务权限、工具参数校验与预算仍参与执行检查。有效模式授权记录在 `policy.decided`
事件中，来源为 `session_mode`。新迁移 012 扩展偏好表校验并保留既有会话偏好。

审批通知打开 `/ui?run=<id>` 对应会话，批准/拒绝在 WaitCard 中完成；旧 `/approval`
只做兼容重定向，不再提供独立审批页。观测页保持可用。
