# Cloud Harness 未实现规划开发计划

> **归档说明**：这是 2026-12-05 的里程碑计划快照；当前落地状态与剩余工作以 [ROADMAP](../ROADMAP.md) 为准。

> **文档状态**：待评审（Draft）
> **编制日期**：2026-12-05
> **当前基线**：`dev` 分支，提交 `beffe54`
> **规划来源**：[架构设计 v1.1](../architecture.md)、[落地对照与演进规划](../ROADMAP.md)
> **用途**：将 ROADMAP 中的 P0/P1/P2 未完成项转化为可执行、可验收、可并行排期的开发清单。本文件不替代 ROADMAP；里程碑完成后应回写 ROADMAP 的实际状态。

---

## 1. 目标与边界

### 1.1 开发目标

按风险与依赖关系补齐以下能力：

1. **P0：记忆与整理闭环**
   - 生产级异步 Summarizer。
   - 多轮自动压缩、HTTP API 与 Web 手动压缩入口。
   - 长期记忆整理器、持久化任务队列、按需召回与归档恢复。
   - Web 端模型角色路由配置。
2. **P1：核心编排与通用 Agent 执行力**
   - 子 Run 审批/提问/预算暂停后的原地恢复。
   - 受控子任务并发。
   - 浏览器自主点击、输入、滚动与 DOM 读取工具。
   - 定时 Skill 任务中心前端。
3. **P2：可靠性、安全治理与工程化**
   - 单 Run 运行时间上限与预算参数全面配置化。
   - 事件/历史统一脱敏与 DataClassification 策略落地。
   - 外部工具幂等增强、Provider 协议能力补齐。
   - 真实模型评测基线、跨平台沙箱调研与 macOS 正式分发。

### 1.2 非目标

本计划不包含以下内容，避免范围失控：

- 重写现有 Agent Loop、状态机或 SQLite 存储架构。
- 用向量数据库替换 SQLite；Embedding 仅保留接口与后续演进空间。
- 改变现有审批模式语义或默认安全策略。
- 对 Web UI 做无关的整体视觉重构。
- 在 P0 完成前引入复杂的多 Agent 自动编排体系。

### 1.3 AI 执行方式

- 本计划不估算人日或日历周期，以工作包、依赖关系和验收结果驱动。
- 每个里程碑拆成可独立审查的 PR 或变更集，完成测试与文档后进入下一项。
- 可由多个 AI 子代理并行处理互不冲突的后端、前端、安全、测试与文档任务；主代理负责集成、审查最终 diff 并运行门禁。
- 真实模型凭据、Apple 账号/证书、Chromium、macOS/Windows 运行环境等外部依赖单独标记，不转化为 AI 编码周期。
- 所有新增能力默认向后兼容；数据库迁移必须支持从旧版本升级。

---

## 2. 优先级与依赖调整

ROADMAP 的 P0/P1/P2 是业务优先级，但实施顺序需要服从技术依赖：

| 规划项 | 业务优先级 | 实施顺序调整 | 原因 |
| --- | --- | --- | --- |
| P0-3 模型角色路由 | P0 | **最先冻结后端契约** | 异步摘要、记忆反思与压缩都需要稳定的 `fast` 模型角色；Web UI 可与 P0-1 并行 |
| P0-1 异步 Summarizer 与压缩 | P0 | 紧随 P0-3 | 依赖模型角色与后台任务生命周期 |
| P0-2 长期记忆整理 | P0 | 紧随 P0-1 | 复用后台任务队列与轻量模型调用模式 |
| P2-2 脱敏与数据分类 | P2 | **提前到浏览器工具之前** | 浏览器自主工具扩大数据外发面，必须先补齐安全门禁 |
| P1-1 子任务恢复与并发 | P1 | P0 后实施 | 涉及核心状态机、审批队列与预算不变量，风险较高 |
| P1-2 浏览器自主工具 | P1 | P2-2 后实施 | 依赖 CDP 执行层、审批策略与人工接管互斥 |
| P1-3 定时任务中心 | P1 | 可与 P0 后端并行 | 后端 API 已存在，主要是前端增量 |
| P2-1 时间上限与配置化 | P2 | **配置骨架前移到 M1，时长上限后置到 M8** | 子任务并发依赖 `MaxChildConcurrency` 等配置；时长上限需与预算状态机一起改造 |
| P2-3 协议与幂等增强 | P2 | P1 核心编排稳定后实施 | 避免在核心恢复语义未稳定时引入额外协议变量 |
| P2-4 评测与分发 | P2 | 贯穿始终，最终集中验收 | 每个里程碑都需回归评测，正式分发依赖全部功能稳定 |

### 2.1 代码核对结论

本节结论来自 2026-12-05 的前后端只读静态核对；未运行测试、未修改业务代码。

| 规划项 | 当前真实状态 | 关键证据 | 计划处理 |
| --- | --- | --- | --- |
| **P0-1** | 部分实现：未注入 Summarizer，摘要仍同步；仅单轮自动压缩 | [main.go:338–339](../../cmd/cloud-harness/main.go#L338-L339)、[loop.go:638–648](../../internal/agent/loop.go#L638-L648)、[compaction.go:57–88](../../internal/agent/compaction.go#L57-L88) | M2 补齐后台任务、跨轮压缩、HTTP/UI 与关停收口 |
| **P0-2** | 部分实现：有单轮异步反思，但只读取前 30 条；注入按限量截断 | [memory_reflect.go:245–277](../../internal/agent/memory_reflect.go#L245-L277)、[project_memory.go:85–112](../../internal/agent/project_memory.go#L85-L112)、[history.go:163–177](../../internal/storage/sqlite/history.go#L163-L177) | M3 增加持久化整理队列、FTS、预览/应用与软归档 |
| **P0-3** | 后端角色配置已存在，Web 配置界面缺失 | [config.md:373–417](../config.md#L373-L417)、[Settings.tsx:20–45](../../web/src/Settings.tsx#L20-L45) | M1 暴露角色 API 与 Web 绑定器 |
| **P1-1** | 未实现：子 Run 等待即失败，批次驱动串行 | [child.go:333–365](../../internal/agent/child.go#L333-L365)、[batch.go:457–513](../../internal/domain/batch.go#L457-L513) | M5 实现挂起恢复、父唤醒与受控并发 |
| **P1-2** | 未实现：Agent 仅有导航/截图；人工 CDP 输入已存在 | [browser.go:13–35](../../internal/tools/browser.go#L13-L35)、[input_cdp.go:9–31](../../internal/browser/input_cdp.go#L9-L31) | M6 复用 CDP 执行层新增四类工具；无需专用前端页面 |
| **P1-3** | 后端 API 已存在，Web 无入口 | [skill_schedules.go:19–24](../../internal/transport/skill_schedules.go#L19-L24)、[App.tsx:53–71](../../web/src/App.tsx#L53-L71) | M7 复用 API 建设任务中心 |
| **P2-1** | 部分实现：仅 Token/成本可配置，Budget 无时长字段 | [config.go:132–137](../../internal/config/config.go#L132-L137)、[budget.go:63–97](../../internal/domain/budget.go#L63-L97) | M1 前移配置骨架，M8 补时长上限 |
| **P2-2** | 部分实现：分类字段仅声明，Trace/索引原样写入 | [broker.go:31–41](../../internal/tools/broker.go#L31-L41)、[event.go:15–21](../../internal/trace/event.go#L15-L21)、[memory.go:147–155](../../internal/agent/memory.go#L147-L155) | M4 建统一脱敏、分类外发与保留策略 |
| **P2-3** | 部分实现：无 `previous_response_id`，MCP 不透传幂等键 | [openai_responses.go:120–127](../../internal/provider/openai_responses.go#L120-L127)、[stdio_mcp.go:549–554](../../internal/tools/stdio_mcp.go#L549-L554) | M8 实现可选协议增强与幂等契约 |
| **P2-4** | 部分实现：live eval 已有；macOS 仅控制文件隔离，Windows 直接运行 | [live.go:17–46](../../internal/eval/live.go#L17-L46)、[command_limits_darwin.go:75–122](../../internal/tools/command_limits_darwin.go#L75-L122)、[command_limits_other.go:14–20](../../internal/tools/command_limits_other.go#L14-L20) | M8 补真实基线、Job Objects 与正式分发 |

---

## 3. 里程碑总览

| 里程碑 | 范围 | 主要依赖 | AI 执行产出 | 退出条件 |
| --- | --- | --- | --- | --- |
| **M0 基线与契约** | 现状回归测试、API/Schema 契约、迁移与特性开关规范 | 无 | 基线测试 + API/Schema 草案 | 未实现行为有测试锚点；后续 API 与迁移方案确认 |
| **M1 模型角色与运行配置基础** | P0-3 + P2-1a：角色配置 API/UI、运行参数配置骨架 | M0 | 角色 API/UI + 运行参数配置 | `executor` / `fast` / `planner` 与备用模型可在 Web 配置；Loop 参数具备统一默认值与校验 |
| **M2 异步摘要与压缩** | P0-1：Summarizer、后台任务、自动/手动压缩、HTTP/UI + 基础脱敏兜底 | M1 | Summarizer + 压缩 API/UI + 基础脱敏 + 生命周期测试 | `serve`/`chat` 使用模型摘要；压缩不阻塞最终答复；可重试可恢复 |
| **M3 长期记忆整理** | P0-2：memory_jobs、Consolidator、FTS/元数据过滤、预览/应用/归档 + 基础脱敏复用 | M1、M2 | 迁移/队列 + Consolidator + 记忆中心 UI | 记忆整理可预览、可应用、可恢复；召回与作用域隔离正确 |
| **M4 安全治理** | P2-2：在基础脱敏上扩展统一管道、DataClassification、外发策略与分类保留 | M0 | 统一脱敏管道 + 分类策略 + 保留测试 | 敏感数据不进入 Trace/索引/默认导出；分类策略有负向测试 |
| **M5 子任务恢复与并发** | P1-1：子 Run 挂起恢复、统一审批、受控并发与预算归集 | M1、M2 | 子 Run 恢复 + 并发调度 + 竞态测试 | 子任务审批/提问可原地恢复；父 Run 正确唤醒；并发不突破预算 |
| **M6 浏览器自主工具** | P1-2：click/type/scroll/read_dom、审批、接管互斥、审计 | M4、M5 | 四类浏览器工具 + Chromium 集成测试 | 四类工具在 Chromium 中可用；人工接管时安全互斥 |
| **M7 定时任务中心** | P1-3：Schedule 管理、运行记录收件箱、Web 入口 | M0 | 任务中心 UI + API 客户端 + 前端测试 | 可创建/编辑/暂停/恢复定时 Skill，并查看运行结果 |
| **M8 收尾演进** | P2-1b、P2-3、P2-4：时长上限、协议/幂等、真实评测校准、跨平台沙箱与 macOS 分发 | M3、M5、M6、M7 | 时长预算 + 幂等契约 + 评测报告 + 分发工作流 | 超时安全终止或可续跑；真实评测无回归；目标平台沙箱失败关闭；macOS 可分发验收 |

> M0 为开发前基线工作包，路线图里程碑编号为 M1–M8。M4 与 M7 可由独立 AI 工作流与 M1–M3 并行推进；M8 的真实评测应从 M1 开始持续采集，最终阶段只做汇总与发布验收。

---

## 4. 详细工作包

### M0｜基线与契约

**目标**：在改动核心行为前建立可回归的现状基线。

**任务**

1. 为以下现状补充 characterization tests：
   - `summary_jobs` 的本地截断回退。
   - 子 Run 进入 `WAITING` 时的当前失败行为。
   - 浏览器工具当前仅支持导航与截图。
   - 定时 Skill API 的现有请求/响应契约。
2. 整理新增 API 的请求/响应 Schema、错误码与鉴权要求。
3. 明确迁移编号、回滚策略与旧数据库升级测试规范。
4. 为高风险能力增加特性开关，默认保持现有行为。
5. 建立“后端契约 → 前端测试脚本 → 集成测试”的协作模板。

**验收**

- 新增测试在旧行为上通过，并明确标注后续里程碑需要改变的断言。
- API 文档草案覆盖鉴权、错误响应、分页与幂等语义。
- 无生产行为变化。

---

### M1｜P0-3 模型角色路由与 P2-1a 运行配置基础

**目标**：将已有 `model_profiles` / `model_roles` 配置能力安全地暴露到 Web，并前移子任务并发所需的运行参数配置骨架。

**任务**

1. 梳理现有模型 Profile、Provider 与角色解析代码，确认可复用的设置 API。
2. 增加或扩展角色配置接口，支持：
   - `planner`、`executor`、`fast` 三类角色。
   - 每个 Profile 的 `fallback_model`。
   - 角色引用校验、Provider 能力校验与冲突提示。
3. 在「设置 → 模型服务」增加角色路由配置区，明确提供 `executor` / `fast` / `planner` 三个角色选择器及 `fallback_model` 配置。
4. 明确配置作用域：全局/用户配置，不隐式改变当前会话选择。
5. 补充配置导出/导入兼容性与敏感信息处理。
6. 新增统一的运行参数配置结构与校验，至少覆盖：
   - `MaxModelCalls`、`MaxToolCalls`、`MaxScriptCalls`、`MaxChildRuns`。
   - `MaxChildConcurrency`、`RepeatWarningThreshold`、`NoProgressLimit`。
7. 将上述硬编码常量替换为配置读取，并保持默认值不变。
8. 为配置缺失、非法范围、负数与并发上限冲突添加测试和文档。

> M2 只依赖角色解析与 `fast` 角色的后端契约，不等待 M1 的 Web UI 全部完成；M5 依赖本里程碑的 `MaxChildConcurrency` 等配置骨架。前后端可在同一里程碑内并行。

**建议 API**

- 若现有设置接口可承载，则优先扩展；否则新增：
  - `GET /v1/settings/model-roles`
  - `PUT /v1/settings/model-roles`

**验收**

- Web 可分别绑定 `executor`、`fast`、`planner` 与备用模型；M2/M3 可直接使用用户配置的快速整理模型。
- 非法 Profile 引用返回 400，并可定位到具体字段。
- 未配置角色时保持现有默认模型与重试行为。
- 保存配置不改变当前会话已选模型。
- 运行参数具备统一默认值、范围校验与配置测试；未配置时行为与当前版本一致。
- `MaxChildConcurrency` 可被 M5 直接读取，无需再次修改配置层。
- Go 配置测试、HTTP 契约测试、Web 组件测试全部通过。

---

### M2｜P0-1 生产级异步 Summarizer 与压缩

**目标**：让摘要、反思与压缩使用稳定的轻量模型，并且不阻塞用户获得最终答复。

**任务**

1. 抽象并装配 `Summarizer`：
   - 优先使用 `fast` 角色。
   - 未配置 `fast` 时回退当前模型，但测试脚本不触发模型摘要。
   - 记录模型、Token、成本与失败原因。
2. 将 `runModelSummary` 改为后台非阻塞执行：
   - 复用并扩展 `summary_jobs`。
   - 支持排队、重试、退避、取消与幂等提交。
   - 使用 `WaitGroup` 或等价生命周期管理，在 `Shutdown` 时收口。
3. 实现多轮自动压缩：
   - 根据未压缩轮次数、上下文估算与输出预留空间触发。
   - 保护系统前缀、当前用户消息、活跃 Tool Call/Result 与 Opaque Reasoning。
   - 压缩后仍可按需检索原始历史。
4. 增加 HTTP API：
   - `POST /v1/sessions/{id}/compact`：手动触发，返回任务状态。
   - 提供任务状态查询与失败重试入口。
5. Web 对话页增加手动压缩入口、进度与结果提示。
6. 更新上下文、缓存命中率与 Token 统计口径。
7. 将 `memory_reflect.go` 中的 `containsPotentialSecret` 抽取为公共基础脱敏函数，先在摘要任务、`turn_summaries`、`history_docs` 与相关事件写入处复用；完整 Trace 管道、DataClassification 外发策略与分级保留留到 M4 收口。

**验收**

- 最终答复不等待摘要任务完成。
- 摘要失败不会导致 Run 失败，可在任务中心或 API 中重试。
- 自动压缩阈值可配置，且不会破坏工具调用配对。
- 服务退出时后台任务要么完成，要么持久化为可恢复状态。
- 基础脱敏函数覆盖摘要与历史写入，种子密钥不会进入 `turn_summaries` / `history_docs`。
- 覆盖：测试脚本回退、角色路由、重试、取消、关机恢复、Opaque 数据保护、缓存前缀稳定性、基础脱敏正反例。

---

### M3｜P0-2 L3 长期记忆整理器与按需召回

**目标**：解决记忆长期积累后的重复、截断、跨项目模式未提炼与零命中记忆堆积问题。

**任务**

1. 新增 `memory_jobs` 持久化队列，复用摘要任务的生命周期与重试模式。
2. 为 `project_memories` 增加 FTS5 索引与 `metadata_json` 过滤能力。
3. 实现 Consolidator：
   - 语义合并去重与长条目压缩。
   - 跨项目共性发现，并建议提升为 `global`。
   - 长期零命中/过时记忆软归档。
   - 所有变更生成可审计 Diff。
4. 实现「预览 → 应用」流程：
   - 预览不修改正式记忆。
   - 应用按版本号乐观并发控制，重复提交幂等。
   - 支持撤销或从归档恢复。
5. 实现按需召回：
   - 置顶约束常驻注入。
   - 长尾记忆按当前输入召回 Top-K。
   - 保持全局 16 条 / 4 KiB、项目 12 条 / 4 KiB 的上限。
   - 保留可选 Embedding 混合检索接口，但本阶段不强制引入 Embedding 服务。
6. 记忆中心增加「AI 整理记忆」、预览、应用、归档与恢复入口。
7. 为 `SearchHistoryByScope` 补齐 `kind` / 时间窗等元数据过滤。
8. 复用 M2 的公共基础脱敏函数，覆盖记忆反思、整理预览/应用、`history_docs` 与相关事件写入；M4 再扩展为统一脱敏管道与完整分类策略。

**建议 API**

- `POST /v1/project-memories/consolidations/preview`
- `POST /v1/project-memories/consolidations/{id}/apply`
- `GET /v1/project-memories/jobs`
- `POST /v1/project-memories/{id}/restore`

**验收**

- 整理任务崩溃后可恢复，不会重复应用同一版本。
- 预览结果包含新增、合并、归档与提升为全局的建议及理由。
- 应用后全局/项目作用域严格隔离，密钥内容被拒绝或脱敏。
- 记忆反思、整理结果与历史检索写入均复用基础脱敏函数，种子密钥不会落库到普通索引或摘要。
- 置顶记忆始终注入；长尾召回不突破条数字节上限。
- 覆盖：重复记忆、超长记忆、跨项目提升、零命中归档、恢复、并发修改、FTS 中文检索。

---

### M4｜P2-2 统一脱敏与 DataClassification 策略

**目标**：在开放浏览器自主工具和更多外部 MCP 能力前，建立数据外发与留存的安全边界。

**任务**

1. 统一数据分级枚举：`public` / `internal` / `sensitive` / `secret`。
2. 在 Tool Spec、MCP 工具适配与浏览器工具中补齐分类来源。
3. 在 M2/M3 基础脱敏函数之上扩展为统一脱敏管道，覆盖：
   - API Key、Bearer Token、Private Key、常见凭证字段。
   - Trace 持久化、历史索引、默认导出与可观测展示边界。
   - 显式 `raw` 导出保留为受控审计能力，需独立授权并记录访问审计。
4. 将 `DataClassification` 接入策略执行：
   - 敏感数据读取与外部网络发送的组合风险拦截。
   - 子任务与脚本不得提升授权。
5. 设计分类保留周期，并接入 `retain`。
6. 明确原始敏感证据的保存方式：受控保存、访问审计与可恢复引用，避免在普通 Trace 中形成第二份明文副本。

**验收**

- 含密钥的测试数据不会出现在 Trace、历史索引、默认导出文件或普通日志中；`raw` 导出需显式授权并留痕。
- `secret` 数据外发默认拒绝，`sensitive` 数据按策略要求审批。
- 旧事件缺少分类字段时按保守策略处理。
- 脱敏不破坏事件 ID、Tool Call/Result 配对与审计链路。
- 覆盖：正则误杀/漏杀、Unicode、分块输出、MCP 参数、浏览器 DOM、导出与保留清理。

---

### M5｜P1-1 子任务暂停恢复与受控并发

**目标**：让子 Run 与根 Run 一样具备可靠的暂停、恢复和并发调度能力。

**任务**

1. 修改子 Run 状态处理：
   - `WAITING(APPROVAL/USER/BUDGET/RECONCILIATION)` 不再直接转为 `FAILED`。
   - 子任务等待请求进入统一审批/提问队列。
2. 打通恢复链：
   - 用户批准或回答后，恢复同一个子 Run。
   - 子 Run 完成后唤醒父 Run：`WAITING(CHILD) → RUNNING`。
   - 保留父子关系、租约、事件与预算归集。
3. 实现受控并发：
   - 同一批次独立只读子任务可并发执行。
   - 默认上限建议 2–4，可配置。
   - 父 Run 总预算原子扣减，子任务不得突破父预算。
4. 处理取消、超时、重复完成与父任务先结束等边界。
5. 增加 Web 审批队列中的子任务来源展示。

**验收**

- 子任务发起审批、提问或预算暂停后保持等待，不失败。
- 恢复后继续原子 Run，不重复已完成副作用。
- 父任务只在子任务真正完成后唤醒。
- 并发数不超过配置上限，预算账本在竞态下保持守恒。
- 覆盖：父子同时取消、子任务失败、重复审批、服务重启、并发预算竞争、`WAITING(CHILD)` 唤醒。

---

### M6｜P1-2 浏览器自主交互工具集

**目标**：复用现有 CDP 执行层，为 Agent 增加受控浏览器操作能力。

**任务**

1. 新增工具：
   - `browser_click`
   - `browser_type`
   - `browser_scroll`
   - `browser_read_dom`
2. 为每个工具声明只读性、副作用等级、资源范围与数据分类。
3. 接入统一 Broker、审批、预算、Hooks 与审计。
4. 实现人工接管租约互斥：
   - 人工接管期间 Agent 输入工具默认拒绝。
   - 明确释放或重新获取租约后才能继续。
5. DOM 输出进行大小限制、结构精简与敏感信息脱敏。
6. 增加 Chromium 集成测试；现有通用工具轨迹已能展示新工具，DOM 结果友好展示与审批摘要作为可选前端增量，不新建专用页面。

**验收**

- 四类工具可在真实 Chromium 中完成点击、输入、滚动与文本提取。
- 未授权调用进入审批；拒绝后不产生副作用。
- 人工接管期间不会发生 Agent 与用户输入竞争。
- DOM 读取有长度上限，敏感字段按分类策略处理。
- 覆盖：元素不存在、导航导致上下文失效、弹窗、iframe、超时、接管切换、审计记录。

---

### M7｜P1-3 定时 Skill 任务中心前端

**目标**：将已有定时 Skill 后端能力接入 Web，形成完整管理闭环。

**任务**

1. 复用现有 `/v1/tasks/schedules` 与 `/v1/tasks/inbox` API。
2. 新增任务中心视图或设置分区，包含：
   - 定时任务列表、创建、编辑、暂停、恢复与删除。
   - Cron/时区配置与下次运行时间展示。
   - 运行记录收件箱、失败原因与重试入口。
3. 在 Focus Canvas 体系内复用现有 Dialog、Tabs、Toast、Skeleton 等组件。
4. 同步更新 Web 应用台账与 API 客户端类型。

**验收**

- 可创建一个定时 Skill 并成功执行。
- 暂停后不再触发，恢复后按原计划继续。
- 运行记录可见，失败原因可读且支持重试。
- 覆盖 Loading/Empty/Error/成功反馈四态，390px 与 1440px 布局无溢出。
- 不新增重复入口，不引入原生 `alert` / `confirm` / `prompt`。

---

### M8｜收尾演进：时长上限、协议/幂等、真实评测与 macOS 分发

**目标**：在 M1 运行参数配置骨架之上补齐时长硬限制，完成协议与外部副作用增强，用真实评测校准收益，并完成可分发交付。

**任务**

1. **P2-1b 运行时长上限**
   - 在 `domain.Budget` 增加 `MaxDurationSec`。
   - 推荐超时进入 `WAITING(BUDGET)`，记录 `limit_kind=duration`，支持扩展运行时长后恢复；无法安全恢复的任务安全终止。
   - 复核 M1 接入的全部 Loop 参数，补充时长维度后的整体边界测试。
2. **P2-3 多协议与外部工具幂等**
   - 为外部 MCP 工具约定可选幂等键透传方式，并在支持时接入 `StatusProbe`。
   - 评估并实现 OpenAI Responses API 的 `previous_response_id` 可选续接。
   - 形成 Gemini 原生 REST/SSE Transport 的技术决策：实现，或明确保持 OpenAI 兼容层并记录能力边界。
3. **P2-4 真实模型评测校准**
   - 固定 Provider、模型、运行时配置与任务集，至少进行两组配对运行并保存 JSON 报告。
   - 比较完成率、Token、成本、时延、缓存命中率、工具重复率与恢复成功率。
   - 根据结果校准 Context Planner 触发条件、Token 估算系数、默认预算与无进展阈值。
4. **P2-4 跨平台沙箱**
   - 完成 macOS Seatbelt 与 Windows Job Objects 下的 `execute_program` 技术验证。
   - 无法应用沙箱时失败关闭，绝不静默降级为无保护执行。
5. **P2-4 macOS 正式分发**
   - Keychain 凭据托管与旧凭据迁移。
   - 系统浏览器 OAuth 回跳与 stdio 可执行文件选择。
   - Developer ID 签名、Hardened Runtime、Apple 公证与 DMG 生成。
   - 更新 Release Workflow 与分发文档。
6. **最终回归**
   - Go 全量测试、Race、Lint、Govulncheck。
   - Web Lint、Test、Build、Dist 一致性。
   - macOS 真机与干净设备验收。

**验收**

- 所有预算参数均有默认值、校验范围与配置测试；超时不会留下“仍在执行但已不可控”的后台任务。
- 恢复运行不会重置已消耗预算或重复副作用。
- MCP 幂等键在支持的服务上可透传；不支持时明确降级为拒绝或审批。
- Provider 协议增强在特性开关后保持旧行为不变。
- 真实评测报告可复现，关键指标无不可解释回归。
- macOS/Windows 上沙箱不可用时按设计拒绝执行。
- 未安装开发工具的 Mac 可通过 Gatekeeper 安装并运行，并覆盖升级、备份恢复、休眠唤醒、网络中断、中文输入、深浅主题与窄窗口。

---

## 5. AI 并行执行策略

### 5.1 工作流拆分

| 工作流 | 可委派子代理 | 里程碑 |
| --- | --- | --- |
| **核心后端** | backend 子代理 | M0 → M1 后端/配置 → M2 → M3 → M5 → M8 |
| **前端与扩展** | frontend 子代理 | M0 → M1 UI → M7 → M3 UI → M6 可选展示 |
| **安全与平台** | security/platform 子代理 | M4 → M6 安全审查 → M8 评测/分发 |
| **测试与文档** | test/docs 子代理 | 贯穿 M0–M8，与对应功能同步交付 |

关键路径为：

```text
M0 → M1 → M2 → M5 → M6 → M8
M3 ─────────────────→ M8
M4 ───────────→ M6
```

M4 必须在 M6 前完成；M7 可在 P0 期间并行交付，并在 M8 最终验收前汇合。

**集成约束**

- 先冻结 API/Schema 契约，再并行前后端实现。
- 子代理只修改分配路径，主代理避免并发覆盖并负责最终 diff 审查。
- 涉及状态机、预算、审批与脱敏的变更由主代理串行集成。
- 每个工作包必须同时提交测试与文档，不以“代码已生成”替代验收。

### 5.2 串行执行

当上下文容量或风险要求串行时，按以下顺序推进：

```text
M0 → M1 → M2 → M3 → M4 → M5 → M6 → M7 → M8
```

若需要更早获得用户价值，可在 M2 后插入 M7，但不要跳过 M4 直接开放浏览器自主工具。

---

## 6. 建议 PR 拆分

每个 PR 保持单一职责，并附测试、文档与迁移说明：

1. **chore/tests**：M0 现状回归与契约测试。
2. **feat/model-roles-api**：模型角色配置 API 与校验。
3. **feat/model-roles-ui**：模型服务设置页角色路由。
4. **feat/runtime-limits-config**：Loop 参数配置骨架与默认值兼容。
5. **feat/basic-redaction**：抽取公共基础脱敏函数，先覆盖摘要与历史写入。
6. **feat/async-summarizer**：Summarizer 装配与后台任务生命周期。
7. **feat/session-compact**：自动压缩、HTTP API 与 Web 入口。
8. **feat/memory-jobs**：`memory_jobs`、FTS5 与元数据过滤。
9. **feat/memory-consolidator**：记忆整理预览/应用/归档/恢复与 UI。
10. **feat/data-classification**：在基础脱敏上补齐统一管道、DataClassification 与保留策略。
11. **feat/child-run-resume**：子 Run 挂起恢复与父任务唤醒。
12. **feat/child-concurrency**：受控并发与预算原子归集。
13. **feat/browser-agent-tools**：浏览器自主工具与接管互斥。
14. **feat/task-center**：定时 Skill 任务中心。
15. **feat/budget-duration**：运行时长上限与可续跑语义。
16. **feat/provider-idempotency**：MCP 幂等与 Provider 协议增强。
17. **chore/live-eval-release**：真实评测校准、跨平台沙箱与 macOS 分发。

---

## 7. 统一验收门禁

每个里程碑合并前必须满足：

### 7.1 后端

- `gofmt -l .` 无输出。
- `go build ./...`、`go vet ./...` 通过。
- `go test ./... -count=1` 通过。
- `go test -race ./... -count=1` 通过。
- `golangci-lint run ./...` 无新增问题。
- `govulncheck` 无新增高危漏洞。
- 数据库迁移从旧版本升级测试通过。

### 7.2 前端

- `npm run lint`、`npm test`、`npm run build` 通过。
- `npm run check:dist` 通过，`web/dist/` 与源码一致。
- 浏览器 Console 无错误、无未捕获 Promise、无 404 资源。
- 1440px 与 390px 布局无重叠、截断或异常横向滚动。
- Loading、Empty、Error、成功反馈四态完整。
- 更新 [web/APP_MAP.md](../../web/APP_MAP.md) 与相关 API 类型。

### 7.3 文档

按里程碑更新：

- [README.md](../../README.md)
- [architecture.md](../architecture.md)
- [ROADMAP.md](../ROADMAP.md)
- [config.md](../config.md)
- [api.md](../api.md)
- [tools.md](../tools.md)
- [state-machine.md](../state-machine.md)
- [web/APP_MAP.md](../../web/APP_MAP.md)

---

## 8. 风险与应对

| 风险 | 影响 | 应对 |
| --- | --- | --- |
| 异步摘要与 Turn 完成竞争 | 摘要丢失或重复提交 | 事务性任务队列、幂等键、版本化提交 |
| 自动压缩破坏工具调用配对 | 后续模型请求失败 | 保护活跃 Tool Call/Result，增加协议不变量测试 |
| 记忆整理误删有用信息 | 长期记忆质量下降 | 预览/应用分离、软归档、版本号、恢复与审计 |
| 子任务恢复出现死锁 | 父任务永久等待 | 明确父子状态转换、租约、超时与取消测试 |
| 浏览器工具与人工接管竞争 | 用户输入被覆盖 | 租约互斥、失败关闭、输入审计 |
| 脱敏漏杀或误杀 | 数据泄露或证据不可读 | 分类分级、测试语料、原始证据受控保存 |
| 跨平台沙箱不可用 | 程序化执行失去保护 | 失败关闭，明确平台能力边界 |
| 真实模型评测波动 | 收益无法证明 | 固定模型与配置、配对运行、重复采样 |
| Apple 签名/公证延迟 | 发布延期 | M1 开始即准备开发者账号与证书，分发作为 M8 独立工作流 |

---

## 9. 首批落地建议

评审通过后，建议按以下顺序启动：

1. **先执行 M0**：建立现状测试、API 契约与迁移规范。
2. **并行启动 M1**：后端冻结模型角色与运行参数契约，前端同步实现角色路由 UI。
3. **M1 后端契约完成后启动 M2**：实现异步 Summarizer，再交付手动压缩闭环。
4. **并行项**：在 M2 开发期间推进 M7 定时任务中心，风险低、用户可见度高。
5. **安全门禁**：在 M6 浏览器工具编码前完成 M4 的脱敏与分类策略。
6. **持续评测**：从 M1 开始保留真实模型配对报告，M8 统一完成校准与发布验收。

---

## 10. 完成定义

本计划完成后应满足：

- ROADMAP 中 P0/P1/P2 各项均标记为完成，或明确记录为有意延后并说明原因。
- 所有新增能力有单元测试、集成测试、API 契约与用户文档。
- 默认配置下保持现有安全边界，新能力通过显式配置或审批启用。
- 真实模型评测证明上下文、记忆与编排改进没有不可接受的回归。
- Web、CLI、HTTP API 与 macOS 桌面端在相同数据库与权限语义下工作。
