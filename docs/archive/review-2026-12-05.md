# Cloud Harness 代码审查报告

> - 审查基准：`dev` 分支 @ `2bdedaf`（`feat: finalize provider workflows and browser reliability`）
> - 审查日期：2026-12-05
> - 审查方式：静态源码阅读。**未运行测试、构建或基准测试**；性能类结论均为代码推演，落地修复前建议先实测验证。
> - 覆盖范围：agent 循环、SQLite 存储、HTTP transport、tools、security、provider、前端主干、CI / Docker / 发布工程。
> - 未覆盖：`desktop/macos`（Swift）、`internal/eval`、`internal/program`（Starlark 沙箱）、worktree 生命周期细节、MCP OAuth、skill 管理。这些目录可能还存在同类问题。

## 目录

- [高优先级](#高优先级)
  - [H1. 分类规则误伤普通源码：读取代码后整轮禁用 `run_command`](#h1-分类规则误伤普通源码读取代码后整轮禁用-run_command)
  - [H2. Go 自检在每次工具调用前后各全量扫描一遍工作区](#h2-go-自检在每次工具调用前后各全量扫描一遍工作区)
  - [H3. `grep` / `list_files` 工具遍历成本高，且不响应取消](#h3-grep--list_files-工具遍历成本高且不响应取消)
  - [H4. SQLite：热路径缺索引，单连接让读写互相排队](#h4-sqlite热路径缺索引单连接让读写互相排队)
  - [H5. `runView` 每次读取并解析完整 checkpoint](#h5-runview-每次读取并解析完整-checkpoint)
- [中优先级](#中优先级)
  - [M1. `sessionTurns` 是 N+1 查询](#m1-sessionturns-是-n1-查询)
  - [M2. 历史索引同步执行且不批量，检索无上限](#m2-历史索引同步执行且不批量检索无上限)
  - [M3. Provider 重试有两套实现，策略不一致](#m3-provider-重试有两套实现策略不一致)
  - [M4. 前端流式输出时整棵树重渲染](#m4-前端流式输出时整棵树重渲染)
  - [M5. 轮询偏多，部分代价高](#m5-轮询偏多部分代价高)
  - [M6. Chromium 在非 Linux 上会成为孤儿进程](#m6-chromium-在非-linux-上会成为孤儿进程)
- [工程化与小项](#工程化与小项)
- [建议处理顺序](#建议处理顺序)

---

## 高优先级

### H1. 分类规则误伤普通源码：读取代码后整轮禁用 `run_command`

**机制链路**

1. 每个工具结果都会被 `classifyToolData` 扫描，命中凭据正则即把整轮 run 标记为 `secret`（`internal/tools/broker.go:176`、`internal/agent/loop.go:261-266`）。
2. `run_command` 被归入外发工具（`internal/agent/loop.go:1336-1338`）；run 一旦为 `secret`，外发工具一律硬拒绝，无审批通道（`internal/agent/authorizer.go:160-166`）。
3. 该标记随 checkpoint 持久化，resume 之后依然生效（`internal/agent/checkpoint.go:30`、`internal/agent/resume.go:419`）。
4. 拒绝原因不会传给模型：gate 只为 policy / command guard 记录原因（`internal/agent/loop.go:750-753`），分类拒绝最终只呈现通用的 "approval denied"（`internal/domain/batch.go:291`）。

**误伤证据**（用同一条正则在本仓库 grep 即可复现）：

- `internal/security/redact.go:9-14` 的 `api_key|password` 赋值模式命中：
  - `cmd/cloud-harness/main.go:526` — `APIKey: cfg.OpenAIAPIKey,`
  - `internal/provider/anthropic.go:132` — `APIKey: p.APIKey,`
- `Bearer` 模式命中 `internal/transport/server.go:168` 注释（"bearer authentication"）以及 `docs/api.md` 的 8 处文本。

即：agent 只要 `read_file` 读过这些正常源码，本轮后续的 `go test`、浏览器、`ask_oracle` 都会被拒绝。`sensitive` 档同理：任意邮箱地址或 "sensitive" / "restricted" 等单词即触发（`internal/security/classification.go:22-27`），之后连 `pwd` 都需要审批——`internal/security/classification_test.go:45` 的用例印证了这一行为。

**反方向的漏网**：

- 私钥正则只替换 `-----BEGIN … PRIVATE KEY-----` 头行，**密钥正文原样留在历史与事件里**。
- `https://user:pass@host` 形式的 URL 凭据不覆盖。
- `internal/hooks/engine.go:157-162` 的规则两者都处理了——同类正则目前共有四套，另外两套在 `internal/tools/ask_oracle.go:100-111` 与 `cmd/cloud-harness/export.go:42-53`，覆盖面各不相同。

**建议**

- 四套规则收敛到 `internal/security` 的一张规则表。
- 将"脱敏"与"阻断外发"分离：脱敏可以从宽；阻断应要求值像真正的字面量（带引号字符串、已知密钥前缀、熵值判断）。
- 补 PEM 正文与 URL userinfo 的覆盖。
- 把拒绝原因传给模型，而不是通用的 "approval denied"。
- 先补一个回归测试：读取真实源码文件后 `run_command` 仍可执行。

### H2. Go 自检在每次工具调用前后各全量扫描一遍工作区

`invokeHooked` 在调用前执行 `SnapshotGo`、调用后 `CheckGo` 再执行一次（`internal/agent/hooks.go:201-223`）。`SnapshotGo` 遍历整个工作区（只跳过 `.git` 和 `.cloud-harness`），对每个 `.go` 文件计算 SHA-256（`internal/hooks/go_check.go:26-77`）。

- `GoCheck` 为 nil 即开启（`internal/hooks/config.go:46`），**默认对所有工作区、所有工具生效**，包括 `read_file`、`grep` 等只读工具；非 Go 项目也要把 `node_modules` 之类的目录走两遍。
- 扫描超时只有 10 秒（`internal/hooks/go_check.go:33`），超时判为 Blocked，会把一次本来成功的工具调用改写为 `hook_blocked` 错误——大仓库里表现为工具随机失败。

**建议**

- 只在可能写文件的工具前后做快照（只读工具跳过）。
- 工作区没有 `go.mod` 时直接跳过。
- 先比 size / mtime，再决定是否哈希。
- 跳过 `node_modules`、`vendor` 等依赖目录。
- 把上一次调用的 after 快照复用为下一次的 before 快照，省掉一半扫描。

### H3. `grep` / `list_files` 工具遍历成本高，且不响应取消

证据（`internal/tools/local.go`）：

- `matchGlob` 对含 `**` 的模式**每个文件重新编译一次正则**（`local.go:1397-1402`）。
- `resolveInside` 对每个条目重新解析根目录和目标的符号链接，另加一次 `os.Stat`。
- 遍历只跳过 `.git` 和 `.cloud-harness`，不看 `.gitignore`，会扫完整个 `node_modules`（`local.go:659-724`）。
- `Execute` 丢弃了 `ctx`，取消 run 打断不了正在进行的遍历。
- grep 达到 `max_hits` 后仍扫完全部文件来统计 total，且不识别二进制文件。

**建议**

- glob 正则只编译一次；根目录只解析一次。
- 遍历循环内检查 `ctx.Err()`，让取消生效。
- 尊重 `.gitignore` 或至少跳过常见依赖目录。
- Dockerfile 运行镜像已安装 ripgrep，可用时直接委托给 `rg`。

### H4. SQLite：热路径缺索引，单连接让读写互相排队

**缺失 / 冗余索引**

| 表 | 调用方 | 问题 |
|---|---|---|
| `scoped_grants` | `ListGrants`（每次工具调用 2–4 次） | 无索引，全表扫描；每个根 run 写入约 16 行，仅在删会话 / rewind / prune 时清理 |
| `model_responses` | `ListVisibleResponses` | 无 `run_id` 索引，且逐条再查 items（N+1） |
| `tool_batches` | `LoadBatches` | 无 `run_id` 索引，且逐批再查 invocations（N+1） |
| `approvals` | `ListApprovals` | 无 `run_id` 索引 |
| `turns` | `CountTurns`、`RecentTurnSummaries` | 无 `session_id` 索引 |
| `runs` | `ListRunsByStatus`、`ListExpiredRunningRuns` | 无 `status` 索引 |
| `events` | 每次写事件 | `idx_events_run` 与 `UNIQUE(run_id, seq)` 重复，最热的表多维护一棵 B 树 |
| `history_exact` | 每次索引写入 | `idx_history_exact_term` 是主键前缀，冗余 |

证据：`internal/storage/sqlite/model.go:561-565`（`ListGrants` 全表扫）、`internal/agent/loop.go:1043-1083`（每次授权读 grants）、`migrations/001_init.sql:190-193`（events 冗余索引）。

**单连接**

`SetMaxOpenConns(1)`（`internal/storage/sqlite/open.go:64`）让所有 HTTP 读请求排在 agent 写入后面，也逼出了多处"先全量读入内存再逐条查"的写法。WAL 模式支持并发读——可以保留单写连接、另开一个只读连接池。

**事务默认 deferred**

`insertEvent` 这类"先读 `MAX(seq)` 再写"的逻辑，在 CLI 与 `serve` 同时操作同一个数据库文件时，可能遇到不经 `busy_timeout` 重试的 `SQLITE_BUSY`。在 DSN 加 `_txlock=immediate` 可规避。

### H5. `runView` 每次读取并解析完整 checkpoint

`runView` 为了拿 `approval_mode`、`reasoning_effort` 和 workspace 三个字段，读出整份 `snapshot_json`（内含全部消息与工具结果）再做 `json.Unmarshal`（`internal/transport/server.go:1104-1122`）。

它被两处高频调用：

- `listSessionRuns` 对会话里的每个 run 各调一次；
- 前端对每个活跃 run 每秒轮询一次 `GET /v1/runs/{id}`（`web/src/App.tsx:739-748`）。

**建议**

- 把这三个字段落到 `runs` 表的列上（加 migration），或至少改用 `json_extract`。
- checkpoint 本身是全量快照、不压缩（`internal/agent/checkpoint.go:16-43`），审批多的 run 会存下多份完整对话，可一并考虑压缩或裁剪。

---

## 中优先级

### M1. `sessionTurns` 是 N+1 查询

每轮开始只需要最近 6 轮 turn，但它先 `ListRuns` 取出会话的**全部** run，再对每个根 run 调 `GetHistory`；每次读还要重跑一遍脱敏正则（`internal/agent/memory.go:286-322`）。每轮结束时 `scheduleAutoCompaction` 又调一次。

**建议**：改为 `ORDER BY created_at DESC LIMIT n` 的联表查询；脱敏在写入边界做一次即可。

### M2. 历史索引同步执行且不批量，检索无上限

- 索引：`indexDoc` 在 agent 循环里同步执行，`writeIndex` 对每个精确词单独执行一条 INSERT；`Analyze` 无词数上限，而工具结果最大 1 MiB（`internal/storage/sqlite/history.go:68-78`）。
- 检索：`SearchHistory` 的 FTS 查询没有 `LIMIT` 和排序，逐条回表后才截断；带 scope 的版本先全局匹配再在 Go 里按会话过滤（`history.go:120-157`）。

**建议**：预编译语句或多行 INSERT；限制单文档索引长度；把会话过滤、`LIMIT`、bm25 排序下推到 SQL。

### M3. Provider 重试有两套实现，策略不一致

- `internal/provider/openai.go:341-448` 自带重试循环，会重试传输层错误。
- `internal/provider/http_retry.go:74-98` 只重试 429 和 5xx——Anthropic 和 Responses 走这条。
- 两处各有一份 jitter 函数，**都不读 `Retry-After`**。
- 默认 2 次重试、基准 500ms，持续超过约 1.5 秒的限流就会让 run 进入 FAILED（`internal/agent/loop.go:451-464`）。注：未读 `profile.go`，配置角色 profile 时外层策略可能不同。

**建议**：合并为一个实现；支持 `Retry-After`；限流耗尽时进入可恢复的等待状态而不是直接 FAILED。

### M4. 前端流式输出时整棵树重渲染

- `web/src/App.tsx` 共 2030 行，`App()` 单个组件从第 201 行到第 1957 行，文件内 132 处 hook 调用。
- `web/src` 里没有任何 `memo`、`lazy` 或动态 `import`。
- 流式增量按帧合并后 `setLive`，每帧触发 `App` 及全部子组件重渲染。
- `Markdown` 每次渲染都新建 `remarkPlugins` 和 `components`（`web/src/Markdown.tsx:185-198`），历史消息被逐帧重新解析。

**建议**

- `Markdown` 加 `memo`，两个常量提到模块级。
- live 状态下沉到叶子组件，避免每帧重渲整棵树。
- 设置页、终端、浏览器面板按需加载（`React.lazy`）。
- 顺势拆分 `App.tsx` / `Chat.tsx`（826 行）/ `api.ts`（约 800 行）。

### M5. 轮询偏多，部分代价高

- 前端每 8 秒拉一次 `/healthz` 和会话列表（`web/src/App.tsx:690-693`），页面隐藏时也不停；`ListSessions` 是无分页的全量聚合 SQL。
- 浏览器面板每 4 秒查一次端口（`web/src/BrowserEntry.tsx:422-428`）；服务端无缓存，macOS 上每次都启动 `lsof`、Linux 上扫 `/proc`（`internal/transport/preview_proxy.go:152-172`）。
- 服务端 follow-up 队列和 goal 队列各有一个 1 秒 ticker。
- `WaitCompaction` / `WaitMemoryJob` 以 10ms 间隔轮询数据库（`internal/agent/compaction_jobs.go:229-246`、`internal/agent/memory_jobs.go:337-354`）。

**建议**：页面隐藏时暂停轮询；端口发现加几秒 TTL 缓存；等待类轮询改为事件唤醒 + 长间隔兜底。

### M6. Chromium 在非 Linux 上会成为孤儿进程

`browser.Manager.Close()` 在 `cmd/` 里没有任何调用点（`cmd/cloud-harness/main.go:355-363` 附近只有 DB / MCP / terminal 的关闭）。Linux 靠 `Pdeathsig` 兜底（`internal/browser/chromium_linux.go`），其他平台的 `SysProcAttr` 是空的（`internal/browser/chromium_other.go:7`）——macOS 上 `serve` 退出后 Chromium 进程和 profile 目录会残留。

**建议**：`cmdServe` 加 `defer browserManager.Close()`；非 Linux 平台评估等价的父死亡机制（macOS 可考虑 `proc_pidinfo` 轮询或 launcher 子进程模式）。

---

## 工程化与小项

| 项 | 位置 | 说明 |
|---|---|---|
| 基础镜像已停止维护 | `Dockerfile:12` | Alpine 3.21 官方支持已于 2026-11-01 结束，应升级 3.22+ |
| 镜像缺 Chromium | `Dockerfile:13-16` | 浏览器工具在官方镜像里不可用，需安装或在文档说明 |
| 版本号格式不一致 | `.github/workflows/release.yml:30,38` vs `:91-93` | 二进制为 `1.2.3+12位sha`，镜像为 `v1.2.3+40位sha` |
| 测试跑两遍 | `.github/workflows/ci.yml:45-46` | 普通与 `-race` 串行执行，可拆并行 job 或只留 `-race` |
| 两个前端测试从不执行 | `web/scripts/test-a11y-controls.tsx`、`test-session-deeplink.tsx` | 未被 `package.json`、CI 或任何脚本引用 |
| `npm test` 是 30+ 条命令的 `&&` 链 | `web/package.json:10` | 换 `node --test` 或 vitest，可并行并自动发现文件 |
| PATCH 请求体不限大小 | `internal/transport/server.go:311-313` | `MaxBytesReader` 只套在 POST 和 PUT 上 |
| 死代码 | `internal/agent/loop.go:310`、`internal/tools/local.go:1474` | `Manager.loop` 与 `commandResources` 无调用方，靠 lint 豁免保留 |
| 恢复逻辑重复 | `internal/transport/server.go:176`、`cmd/cloud-harness/main.go:709` | `Handler()` 里带副作用再跑一次 `RecoverExpired`，错误被忽略 |
| 为找 fallback 事件读全部事件 | `internal/agent/model_routing.go:119` | 应按事件类型查询 |
| 超大函数 / 结构体 | `manager.go:35-149`、`manager.go:433-774`、`loop.go:314-663`、`main.go:557-811` | `Manager` 约 60 个字段；三个函数各 250–350 行，建议按阶段拆分 |
| CI action 未固定 SHA | `.github/workflows/*.yml` | 供应链加固可选项，按团队风险偏好决定 |

---

## 建议处理顺序

1. **H1（分类误伤 + 规则表统一）**——影响正常开发流程且涉及密钥泄露风险，建议最先做，并配套回归测试。
2. **H2（Go 自检扫描）**——改动小、收益直接，大仓库体验立即可感。
3. **H4（SQLite 索引）+ M1（sessionTurns）**——migration 成本低，随数据量增长收益放大。
4. **H5（runView）+ M4 / M5（前端渲染与轮询）**—— UI 流畅度相关，可作为一个前端专项。
5. **H3（遍历工具）+ M2（历史索引）**——工具层性能专项。
6. **M3（provider 重试）、M6（Chromium 孤儿）**——健壮性专项。
7. **工程化表格项**——随日常迭代顺手清理。

> 注：本文档为一次性静态审查快照（dev @ 2bdedaf）。修复过程中行号会漂移，请以符号名为准。
