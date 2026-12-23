# Cloud Harness 架构落地对照与演进规划（ROADMAP）

> **最后更新**：2026-12-06
> **对照基线**：[总体架构设计 v1.1](architecture.md)
> **用途**：记录各架构章节的真实落地状态、已超出原设计的增量能力，以及尚未开发到位的缺口与分阶段演进计划，作为后续开发与验收的统一清单。

---

## 一、原始架构 v1.1 逐章落地对照

| 章节 | 核心能力 | 当前状态 | 主要实现路径 | 备注 / 缺口 |
| :--- | :--- | :--- | :--- | :--- |
| **§2 核心实体与主流程** | Session / Turn / Run / Step / Invocation / Child Run / Event | **已完成** | `internal/domain/`, `internal/agent/`, `internal/storage/sqlite/` | 完整落地 |
| **§3.1 上下文装配与 Context Planner** | 稳定前缀 + 动态后缀、确定性触发 Planner、三档精度 | **已完成** | `internal/context/assemble.go`, `internal/context/planner.go`, `internal/agent/memory.go` | 缺真实模型任务集收益校准（见 P2） |
| **§3.2 三层信息结构与历史检索** | `history_docs` / `turn_summaries` / `session_memories` + FTS5/精确索引 | **部分完成** | `migrations/001_init.sql`, `internal/history/`, `internal/storage/sqlite/history.go` | Metadata 过滤已完成（M3）；仍缺**可选 Embedding 混合检索**，中文分词仍为 bigram |
| **§3.3 记忆维护机制** | `finish_turn` 独占提交、`memory_delta` 版本合并、后置轻量摘要 | **已完成** | `internal/agent/loop.go`, `internal/agent/memory.go`, `internal/context/memory.go` | M2：生产 `Summarizer` 已装配，摘要异步执行并可重试 |
| **§3.4 上下文窗口与压缩** | 单轮 `compactContext`、多轮 `CompactSession`、Opaque 保护、Cache 友好排序 | **已完成** | `internal/agent/compaction.go`, `internal/context/compact.go`, `internal/context/assemble.go` | M2：自动阈值触发，HTTP / Web 手动压缩入口 |
| **§4.1–4.2 主循环与协议** | 5 类行动语义、Opaque Reasoning 原样存储与回传、`update_plan` | **已完成** | `internal/domain/action.go`, `internal/agent/loop.go`, `internal/provider/` | 完整落地 |
| **§4.3–4.4 暂停恢复与多工具批次** | 有序 Batch、审批/拒绝/跳过、崩溃不重放 | **已完成** | `internal/agent/loop.go`, `internal/agent/resume.go`, `internal/agent/child.go` | M5：子 Run 支持审批 / 提问 / 预算挂起后原地恢复 |
| **§5.1–5.2 直接调用与 Starlark 脚本** | Direct Tool Calling、`execute_program` 预授权沙箱、安全重放 | **部分完成** | `internal/tools/broker.go`, `internal/program/`, `internal/agent/script.go` | Linux 可用（cgroup 不可写时退化 `RLIMIT_AS` 8 GiB）；**macOS / Windows 仍禁用**，待 Seatbelt / Job Objects 沙箱 |
| **§5.3 Sub-Agent Delegation** | `delegate_task` 独立轨迹/预算向上归集/禁止嵌套委托 | **已完成** | `internal/agent/child.go`, `internal/agents/` | M5：子任务暂停恢复与受控并发扇出 |
| **§6 Loop Controller** | 预算账本、3 次重复提醒、`A→B→A→B` 无进展阻断、`poll_tool` | **已完成** | `internal/domain/budget.go`, `internal/runtime/repeat.go`, `internal/tools/poll.go` | M1 / M8：预算与阈值全部配置化，`MaxDurationSec` 运行时长上限 |
| **§7 权限管理与隔离** | Broker 统一入口、分层策略、工作区信任、敏感数据+外发组合拦截 | **已完成** | `internal/security/`, `internal/tools/broker.go`, `internal/agent/authorizer.go` | M4：`Spec.DataClassification` 参与外发策略校验 |
| **§8 状态机、租约与一致性** | Run/Invocation 状态机、Lease/Heartbeat、`IdempotencyKey`、`StatusProbe`、`UNKNOWN` 核实 | **已完成** | `internal/domain/state.go`, `internal/storage/sqlite/`, `internal/tools/local.go` | M8：外部 MCP 工具经 `_meta["idempotency-key"]` 透传幂等键 |
| **§9 Trace 与可观测性** | 持久 Event 与 SSE `stream.delta` 分离、`Last-Event-ID`、Trace 树 | **已完成** | `internal/trace/`, `internal/transport/events.go` | M4：统一脱敏管道与按数据分类的保留周期 |
| **§11 真实评测与配置化** | `eval suite`、参数可配置、MCP 接入 | **部分完成** | `internal/eval/`, `internal/config/`, `internal/tools/stdio_mcp.go` | 已有真实模型评测基线（M8）；基于真实任务的阈值校准尚未常态化 |

---

## 二、已超出原 v1.1 设计的增量能力

下列能力在原 v1.1 架构文档之后逐步落地，目前已成为产品的核心体验：

1. **跨项目自主记忆体系（Phase 1）**
   - 迁移 `031_memory_scopes_and_learning.sql` 引入 `Global（跨项目）+ Project（单项目隔离）` 双作用域、5 类语义类型、自动学习来源、置顶与命中计数。
   - 内置 `save_memory` 工具、跨会话 `retrieve_history(scope="session"|"project"|"all")` 与轮后异步 Mem0 风格反思（`ADD/UPDATE/DELETE/NOOP` + 密钥拦截）。
   - Web 设置页升级为「记忆中心」（[ProjectMemory.tsx](../web/src/ProjectMemory.tsx)）。
2. **Focus Canvas Web 工作台与右侧四标签工作区侧边栏**
   - 极简三浮层画布、模型用量日历热力图、会话归档/回退（Rewind）与 Git 影子快照、扩展思考强度配置、回复指标与缓存命中率显示。
   - 独立隔离端口预览代理（`:19448` / Tailscale `:8448`）、工作区文件浏览/HTML 实时预览与管理、会话级 Chromium 实时画面与人工接管、真实 PTY（Linux 与 macOS） 交互式工作区终端。
3. **Goal 自主续跑与独立验证闭环**
   - 支持会话级 Goal 定义、预算内自动续跑、独立验证器验收与灵动岛状态控制。
4. **Skills 与 MCP 扩展体系**
   - 渐进式 Skill 发现与导入（含 ClawHub 审查），本地 stdio 与远程 Streamable HTTP MCP 服务及 OAuth 2.0 PKCE 授权。
5. **macOS 原生桌面壳（开发版）**
   - `desktop/macos/` 原生 SwiftUI / AppKit 界面、随应用封装的本地 Go helper 与 CI 冒烟验证（详见 [macos-desktop-plan.md](macos-desktop-plan.md)）。

---

## 三、未完成项与后续演进规划

### P0｜通用自进化 Agent 的记忆与整理闭环

#### P0-1（M2，已完成）：生产级异步 `Summarizer` 与多轮自动压缩 `/compact`
- **对应架构**：§3.3、§3.4
- **原缺口**：`cmd/cloud-harness/main.go` 未装配 `Summarizer`，导致 `summary_jobs` 默认走本地字符串截断；`CompactSession` 仅在 CLI 可手动运行。
- **已实现**：生产 Summarizer（优先 `fast` 角色）、异步 turn summary、持久化 compact job、自动阈值、HTTP/Web 手动压缩、失败重试与重启恢复；基础脱敏同步接入摘要和历史写入。
- **目标实现**：
  1. 在 `serve` / `chat` 启动时按配置自动装配轻量模型 `Summarizer`（优先走 `RoleFast`，未配置则回退当前模型且跳过测试脚本）。
  2. 将 `runModelSummary` 改为后台非阻塞协程执行（受 `WaitGroup` 管理并在 `Shutdown` 时收口），失败保留 `summary_jobs` 重试语义。
  3. 暴露 `POST /v1/sessions/{id}/compact` HTTP 接口并在 Web 对话页提供手动压缩入口；支持当未压缩轮次或上下文估算超过阈值时自动触发 `CompactSession`。
  4. 将 `memory_reflect.go` 中的 `containsPotentialSecret` 抽取为公共基础脱敏函数，先覆盖摘要任务、`turn_summaries`、`history_docs` 与相关事件写入；完整 Trace 管道、DataClassification 外发策略与分级保留周期留到 M4 收口。
- **涉及模块**：`cmd/cloud-harness/main.go`、`internal/agent/loop.go`、`internal/agent/memory.go`、`internal/agent/memory_reflect.go`、`internal/transport/server.go`、`web/src/App.tsx`

#### P0-2（M3，已完成）：L3 长期记忆全量整理器（Consolidator）与按需召回
- **对应架构**：§3.2、§3.3（向通用自主学习 Agent 演进的 Phase 2）
- **原缺口**：单轮异步反思仅看前 30 条记忆，长期积累后会出现语义重复、跨项目共性未提炼、超过 16/12 条注入上限的记忆被截断丢失；反思任务无持久化队列。
- **已实现**：`memory_jobs` 持久队列、FTS 动态召回、置顶约束常驻、可审计预览/选择应用、跨项目升全局建议、软归档/幂等恢复、历史 Metadata 过滤与记忆中心 UI。
- **目标实现**：
  1. 新增持久化 `memory_jobs` 队列（复用 `summary_jobs` 模式）记录后台反思与整理任务、重试状态和审计日志。
  2. 新增全量记忆整理器（支持阈值自动触发 + 「记忆中心」手动「AI 整理记忆」预览/应用）：
     - 语义合并去重与长条目压缩；
     - 跨项目模式发现（识别多个项目重复出现的习惯/约束并建议提升为 `global`）；
     - 长期零命中/过时记忆软归档（可恢复）。
  3. 为 `project_memories` 建 SQLite FTS5 索引（并预留可选 Embedding 混合检索接口）：置顶约束常驻注入，其余长尾记忆按当前用户输入动态召回 Top-K。
  4. 为 `SearchHistoryByScope` 补齐 `metadata_json` 过滤能力（按 `kind` / 时间窗筛选）。
  5. 复用 M2 的公共基础脱敏函数，覆盖记忆反思、整理预览/应用、`history_docs` 与相关事件写入；M4 再扩展为统一脱敏管道与完整分类策略。
- **涉及模块**：`migrations/032_*.sql`、`internal/storage/sqlite/`、`internal/agent/memory_reflect.go`、`internal/transport/project_memory.go`、`web/src/ProjectMemory.tsx`

#### P0-3（M1，已完成）：Web 端「模型角色路由」配置界面
- **对应架构**：§3.1、§3.2、§3.3
- **原缺口**：`model_profiles` / `model_roles`（`planner` / `executor` / `fast` + `fallback_model`）仅支持改 JSON/环境变量，Web 设置页无法直接指定哪个快速模型负责摘要、反思、压缩与规划。
- **已实现**：「设置 → 模型服务」提供 `executor` / `fast` / `planner` 主模型与 fallback 绑定、同 provider 校验、版本化保存与 409 冲突处理；配置持久化到用户配置目录并由 CLI/HTTP 运行共同加载。
- **涉及模块**：`internal/config/model_roles.go`、`internal/transport/model_roles.go`、`web/src/ModelRoleSettings.tsx`

---

### P1｜核心编排与通用 Agent 执行力补齐

#### P1-1（M5，已完成）：子任务（Sub-Agent）暂停审批/提问与受控并发
- **对应架构**：§4.3、§5.3、§11
- **原缺口**：子 Run 进入 `WAITING(APPROVAL/USER/BUDGET)` 时在 `internal/agent/child.go` 被直接判为 `FAILED`；且单轮多次 `delegate_task` 只能顺序阻塞执行。
- **已实现**：Child 审批/提问/预算/对账原地恢复，父 invocation 保持 RUNNING 并由 `child.done` 幂等唤醒；重启补写恢复；独立 delegate 受控并发、预算原子守恒，混合/审批批次回退串行。
- **目标实现**：
  1. 打通子 Run 挂起恢复链：子 Run 进入 `WAITING` 时保持挂起并出现在统一 `/v1/approvals` 队列；用户批准/回答后原地恢复子 Run，子 Run 完成后唤醒父 Run（`WAITING(CHILD) → RUNNING`）。
  2. 支持同一批多个只读/独立 `delegate_task` 受控并发执行，并发数上限可配置（默认 2~4），严格遵守父 Run 总预算原子扣减。
- **涉及模块**：`internal/agent/child.go`、`internal/agent/resume.go`、`internal/agent/loop.go`、`internal/transport/approvals.go`

#### P1-2（M6，已完成）：通用 Agent 浏览器自主交互工具集
- **对应架构**：§1（通用智能任务定位）、§7（浏览器隔离与授权）
- **原缺口**：当前 Agent 仅拥有 `browser_navigate` 和 `browser_screenshot` 两个工具，无法自主点击、输入或提取页面 DOM，尽管后端已为人工接管实现了完整 CDP 输入执行器。
- **已实现**：`browser_click` / `browser_type` / `browser_scroll` / `browser_read_dom`，复用 CDP 输入执行层，具备 origin 审批、敏感分类、人工接管互斥、DOM 边界限制与结构化脱敏。
- **目标实现**：复用 `internal/browser/` 的 CDP 执行层，在统一权限审批和人工接管租约互斥保护下，为 Agent 新增受控工具：`browser_click`、`browser_type`、`browser_scroll`、`browser_read_dom`（精简可访问性树/文本提取）。
- **涉及模块**：`internal/browser/`、`internal/tools/browser.go`、`internal/security/`

#### P1-3（M7，已完成）：自动化任务中心前端接入（定时 Skill 调度）
- **原缺口**：后端已完成 `migrations/023_tasks.sql`、`internal/transport/skill_schedules.go`（`/v1/tasks/schedules`）且 `serve` 已启动 `StartSkillScheduler`，但 Web 前端无入口。
- **已实现**：设置「任务中心」与 `#tasks` 路由，支持固定间隔或五字段 Cron（可选 IANA 时区）定时 Skill 新建/编辑、启用/停用、删除确认、下次运行展示与运行收件箱。可通过「立即运行」发起一次独立运行（`POST /v1/tasks/schedules/{id}/run`）；失败运行可在运行详情查看原因。
- **涉及模块**：`web/src/TaskCenter.tsx`、`web/src/api.ts`、`web/src/App.tsx`

---

### P2｜可靠性加固、安全治理与工程化

#### P2-1（M1 / M8，已完成）：Loop Controller 运行时间上限与全参数配置化
- **对应架构**：§6.1、§6.2、§11
- **当前状态**：调用次数、子任务并发、重复/无进展阈值与 `MaxDurationSec` 均已配置化；时长按 Run 总 wall-clock 计入等待时间，超时进入 `WAITING(BUDGET)` 并支持 `extra_duration_seconds` 原地续跑。
- **目标实现**：
  - **M1**：将 `MaxModelCalls`、`MaxToolCalls`、`MaxScriptCalls`、`MaxChildRuns`、`MaxChildConcurrency`、`RepeatWarningThreshold`、`NoProgressLimit` 全部接入 `internal/config/` 支持配置覆盖，并保持默认值兼容；
  - **M8**：在 `domain.Budget` 增加 `MaxDurationSec`（单 Run 运行时长上限），超时进入可续跑状态或安全终止，并补齐时长维度的整体边界测试。

#### P2-2（M4，已完成）：事件与历史统一脱敏管道 & `DataClassification` 策略落地
- **对应架构**：§7、§9
- **已实现**：Trace/SSE/History/默认导出统一结构化脱敏；工具分类校验、run 内最高分类累积、sensitive 外发审批/egress grant、secret 外发拒绝；events 分类列与按分类保留周期。
- **目标实现**：
  - 在 M2/M3 基础脱敏函数之上，于 `trace.Persistent` 与 `indexDoc` 写入边界前接入统一脱敏管道（屏蔽 API Key / Bearer / Private Key / 常见凭证字段）；
  - 让 `Spec.DataClassification`（`public` / `internal` / `sensitive` / `secret`）真正参与外发策略校验、Trace 脱敏与分类保留周期（`retain`）。

#### P2-3（M8，已完成）：多协议与外部工具幂等增强
- **对应架构**：§7、§8.4
- **已实现**：stdio/Streamable HTTP MCP 通过 `_meta["idempotency-key"]` 透传 Broker 可信幂等键，无键保持旧形状；OpenAI Responses 支持默认关闭的 `previous_response_id` 续接且拒绝时显式诊断；Gemini 明确保留 OpenAI 兼容层并记录原生能力边界。
- **目标实现**：
  - 评估独立原生 Gemini REST/SSE Transport（或保持 OpenAI 兼容层并明示能力边界）；
  - 为 OpenAI Responses API 可选支持 `previous_response_id` 续接；
  - 为外部 MCP 工具约定可选幂等键透传（metadata / argument convention）。

#### P2-4（M8，已完成 / 平台边界明确）：跨平台隔离、真实评测基线与 macOS 分发
- **对应架构**：§5.2、§11、[macos-desktop-plan.md](macos-desktop-plan.md)
- **已实现**：真实模型配对评测脚本与 StepFun `step-5` 基线（两次 12/12，无任务回归）；脚本评测相对 M5/M6 基线 14/17 → 14/17，`has_regression=false`；Windows 交叉编译通过。
- **平台边界**：macOS 按用户要求排除；Windows Job Objects 运行时验收需要 Windows 设备/runner，当前 Linux ARM64 环境无法执行。详见 [2026-12-05 评测基线](eval/2026-12-05-baseline.md)。
- **目标实现**：
  - 定期运行真实模型 `eval suite --live`，基于真实任务数据校准 `Context Planner` 触发条件、`len/4` Token 估算系数、默认预算和无进展阈值；
  - 完成 macOS 桌面端 M3 实机验收（Developer ID 签名、Apple 公证、DMG 分发与干净机器 Gatekeeper）；
  - 调研 macOS Seatbelt / Windows Job Objects 下的 `execute_program` 安全沙箱支持。

#### M8 之后的增量（2026-12-06）
- 任务中心支持 5 段 Cron 表达式、独立时区与立即运行（`migrations/037_schedule_cron.sql`、`internal/schedule/`）。
- Go 自检扫描跳过 `node_modules` / `vendor`；macOS 本地 `go test ./...` 全绿。
- follow-up 与 Goal 队列改为事件唤醒，5 秒定时器仅作兜底；启动时回收被强杀的 harness 遗留的 Chromium 进程与会话目录。

### 仍未完成

| 项目 | 现状 | 阻塞 / 前置 |
| :--- | :--- | :--- |
| `execute_program` 跨平台沙箱 | macOS / Windows 禁用 | 需验证 Seatbelt / Job Objects 隔离 |
| 历史 Embedding 混合检索 | 未开始；中文仍为 bigram 分词 | 需选定 Embedding 来源 |
| 真实任务阈值校准 | 仅有一次性基线 | 需定期运行 `eval suite --live` |
| macOS 桌面端分发 | 原生界面与 DMG/签名/公证流水线已实现；本机可构建 ad-hoc 开发包 | Apple 公证与 Gatekeeper 验收需 Developer ID、notarytool 凭据和干净 Mac |
| Windows 运行时验收 | 仅交叉编译通过 | 需 Windows 设备或 runner |

---

## 四、开发里程碑编号（M1–M8）

> 详细任务、API 建议与验收门禁见 [archive/development-plan-2026-12-05.md](archive/development-plan-2026-12-05.md)。M0 为开发前基线工作包，不占用路线图里程碑编号。

| 里程碑 | 范围 | 对应规划 | 依赖 / 并行关系 |
| --- | --- | --- | --- |
| **M1** | 运行参数配置骨架 + Web 模型角色路由（`executor` / `fast` / `planner` / fallback） | P0-3、P2-1a | 前置里程碑；先冻结后端契约，Web UI 可并行 |
| **M2** | 异步摘要（生产 Summarizer）、自动/Web `/compact` 压缩、基础脱敏兜底 | P0-1 | 依赖 M1；基础脱敏供 M3 复用 |
| **M3** | L3 长期记忆整理闭环：`memory_jobs`、FTS 动态召回、预览/应用整理器、跨项目升全局推荐、归档恢复、历史 Metadata 过滤 | P0-2 | 依赖 M1、M2；复用 M2 基础脱敏 |
| **M4** | 安全治理：事件与历史统一脱敏管道、`Spec.DataClassification` 外发策略、分级保留周期 | P2-2 | 可与 M1–M3 并行；必须在 M6 前完成 |
| **M5** | Sub-Agent 暂停恢复（审批/提问/预算原地恢复）与受控并发 | P1-1 | 依赖 M1、M2 |
| **M6** | 浏览器自主交互工具：`browser_click` / `browser_type` / `browser_scroll` / `browser_read_dom` | P1-2 | 依赖 M4、M5 |
| **M7（可并行）** | 定时 Skill 任务中心 Web UI | P1-3 | 可在 P0 期间并行，M8 最终验收前汇合 |
| **M8（收尾演进）** | 运行时长上限、多协议与外部工具幂等增强、真实模型评测校准、跨平台沙箱、macOS 签名公证分发 | P2-1b、P2-3、P2-4 | 依赖 M3、M5、M6、M7 |
