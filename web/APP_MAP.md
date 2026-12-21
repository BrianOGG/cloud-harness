# Cloud Harness Web UI 应用台账（APP_MAP.md）

> 最后同步：开发主机切换、日常助手话题与后台任务、设备令牌管理
> 变更页面、核心入口或公共组件后，必须按 `web/FRONTEND_RULES.md` 同步更新本文件。

---

## 1. 路由与一级视图入口

当前路由通过 `window.location.hash` + Query 参数（`?session=<id>&run=<id>`）在 `src/App.tsx` 中调度，构建基址为 `/ui/`。布局采用 **Focus Canvas 三浮层画布（Three-Sheet Floating Stage）**：极简左侧悬浮会话栏（`.sidebar`）+ 主内容悬浮画布（`.main`）+ 右侧互斥悬浮分屏（运行详情 `.inspector` 或可拖拽实时预览侧边栏 `.browser-dock`）。

| 视图 Key | Hash / 路径 | 入口位置（单一入口） | 核心组件 | 职责 |
| :--- | :--- | :--- | :--- | :--- |
| `chat` | `/ui/`（无 hash） | 左侧栏「新对话」/ 会话列表 / ⌘K | `App.tsx`（编排）, `sessionState.ts`, `SessionRow.tsx`, `SessionDialogs.tsx`, `RunDrawerPanels.tsx`, `Chat.tsx`, `SessionHistory.tsx` | 欢迎页、多轮对话转录、内联审批/提问/补预算（含增加运行时长）/对账、Goal 灵动岛、单层 Codex 风格底部输入框与顶栏单一「压缩上下文」入口（状态轮询、失败重试、409 冲突提示、摘要查看） |
| `chat`（日常助手） | `#bot=<服务 ID>` 或 `?session=<话题 ID>` | 侧栏「日常助手」和话题菜单 | `BotNavigation.tsx`, `BotHistory.tsx`, `botTimeline.ts`, `botApi.ts` | 主助手最早活跃话题、新建话题、对话与后台消息合并、任务操作与文件取回、切换工作台 |
| `settings`（模型服务） | `#settings` | 左侧栏页脚「设置（含服务连接状态）」/ ⌘K | `Settings.tsx`, `ModelRoleSettings.tsx` | 自定义模型服务（Providers）与模型发现配置；executor / fast / planner 角色路由主模型及 fallback 模型选择、同 provider 非自身 fallback 过滤与联动清理、长列表搜索、未配置状态、版本化保存与冲突重试 |
| `settings`（模型用量） | `#usage` | 设置 → 核心配置 → 模型用量 / ⌘K | `ModelUsage.tsx`, `usageHeatmap.ts` | Codex/Magpie 风格日历活动热力图、Token 消耗总览、缓存命中率、平均输出速度与按模型筛选分布 |
| `settings`（记忆中心） | `#memory` | 设置 → 记忆中心 / ⌘K | `ProjectMemory.tsx` | 统一管理跨项目的全局偏好/约束与当前项目记忆，支持全部/全局/当前项目筛选、手动添加、置顶优先注入、自动学习/命中次数展示、一键项目↔全局升降级、编辑与删除；「AI 整理记忆」单一入口支持范围选择、后台任务轮询、可审计 before/after 预览、勾选应用、applied 结果、409 冲突刷新与失败重试；有效/归档列表切换，归档展示原因并支持恢复 |
| `settings`（服务连接） | `#connection` | 设置 → 服务连接 | `HostConnection.tsx`, `BotSettings.tsx`, `useHosts.ts`, `credentials.ts` | 同源凭据、开发主机书签与侧栏切换、主助手选择与执行主机关联、本机设备令牌生成与撤销 |
| `settings`（Skills） | `#skills` | 设置 → 扩展 → Skills / ⌘K | `SkillSettings.tsx`, `ExtensionDiscovery.tsx`, `ClawHubReview.tsx` | 项目级与全局 Skills 管理、`SKILL.md` 导入与扩展发现 |
| `settings`（MCP 服务） | `#mcp` | 设置 → 扩展 → MCP 服务 / ⌘K | `MCPSettings.tsx`, `MCPConnectorForm.tsx` | MCP 连接器列表、配置与管理 |
| `settings`（任务中心） | `#tasks` | 设置 → 运行状态 → 任务中心 / ⌘K | `TaskCenter.tsx` | 定时 Skill 列表、新建/编辑、启用/停用、删除确认、固定间隔与下次运行展示、运行收件箱与失败原因；当前后端无 Cron、独立时区或立即运行 API |
| `settings`（观测） | `#observability` | 设置 → 运行状态 → 观测 / ⌘K | `Observability.tsx` | Focus Canvas 指标卡、策略放行分布、Doctor 系统体检与失败运行跳转 |

### 浮层 / 抽屉级入口（非独立路由）

| 入口 | 触发方式 | 核心组件 | 职责 |
| :--- | :--- | :--- | :--- |
| **全局命令中心（⌘K）** | 快捷键 `Cmd/Ctrl+K`（顶栏已精简移除按钮） | `components/ui/command.tsx` | 快速搜索并跳转会话、启动 Goal 模式、切换分屏与所有设置分区（含任务中心） |
| **运行详情** | 对话「运行详情」/ ChangesCard / `?run=<id>` / ⌘K | `RunInspector.tsx`, `RunChanges.tsx`, `ReviewPatch.tsx`, `RunBudget.tsx`, `RuleSources.tsx` | 宽窗并排，窄窗浮层。顶栏切换代码变更、运行轨迹、子代理。轨迹显示运行状态、预算与可展开的 Token 明细、规则来源、执行步骤与事件流。 |
| **右侧工作区侧边栏** | 对话页顶栏唯一右侧边栏展开按钮 / 回复内文件与 URL 链接 / `⌘K`（与运行详情分屏互斥，支持拖拽宽度） | `BrowserEntry.tsx` (`BrowserPanel`), `WorkspaceFilesPanel.tsx`, `WorkspaceTerminalPanel.tsx`, `terminalEmulator.ts`, `browserInput.ts` | 按会话持久化的多标签 Dock，可同时保留文件/端口/浏览器/终端内容并关闭标签；文件支持目录浏览、搜索、HTML/SVG 独立源实时渲染、Markdown/图片/PDF/代码预览、源码行号、50–300% 缩放与上传/新建/重命名/删除/下载；端口自动发现与手动输入；浏览器为服务端 Chromium 实时画面与人工接管；终端为真实 Linux PTY，支持 ANSI、resize、断线回放与快捷按键 |
| **工作区选择器** | 欢迎页工作区胶囊 | `WorkspacePicker.tsx`, `SessionWorkspace.tsx`, `SessionDirectory.tsx` | 浏览/选择项目目录、隔离工作树配置与目录缺失提示 |

---

## 2. 基础 UI 组件库（`web/src/components/ui/`）

| 组件文件 | 导出组件 | 底层原语 | 说明 |
| :--- | :--- | :--- | :--- |
| `src/lib/cn.ts` | `cn` | `clsx` + `tailwind-merge` | Tailwind 类名合并工具 |
| `src/components/ui/button.tsx` | `Button` | `@radix-ui/react-slot` + `cva` | `primary` / `secondary` / `outline` / `ghost` / `destructive`，支持 `asChild` |
| `src/components/ui/badge.tsx` | `Badge` | `cva` | `default` / `ok` / `warn` / `blue` / `red` 语义状态胶囊 |
| `src/components/ui/select.tsx` | `Select` | `@radix-ui/react-select` | 表单和侧栏工作区筛选共用，支持校验、键盘导航及长选项换行 |
| `src/components/ui/segmented-control.tsx` | `SegmentedControl` | `@radix-ui/react-radio-group` + `motion/react` | 带弹簧滑块的分段切换控件 |
| `src/components/ui/dialog.tsx` | `Dialog*` | `@radix-ui/react-dialog` | 居中毛玻璃遮罩模态对话框 |
| `src/components/ui/alert-dialog.tsx` | `AlertDialog*` | `@radix-ui/react-alert-dialog` | 不可逆/高风险操作二次确认弹窗 |
| `src/components/ui/popover.tsx` | `Popover*` | `@radix-ui/react-popover` | 浮层弹出菜单与详情气泡 |
| `src/components/ui/tabs.tsx` | `Tabs*` | `@radix-ui/react-tabs` | 语义化标签页切换 |
| `src/components/ui/tooltip.tsx` | `Tooltip*` | `@radix-ui/react-tooltip` | 悬停/聚焦文字提示气泡 |
| `src/components/ui/separator.tsx` | `Separator` | `@radix-ui/react-separator` | 水平/垂直语义分隔线 |
| `src/components/ui/skeleton.tsx` | `Skeleton` | Tailwind 语义 Token | 匹配真实布局的骨架屏加载态（对话列表、历史、观测、设置、轨迹） |
| `src/components/ui/toast.tsx` / `toastContext.ts` | `ToastProvider`, `useToast` | React Context + `aria-live` | 底部悬浮胶囊全局操作反馈；支持语义 tone、操作按钮、常驻/悬停暂停与稳定 anchor 更新（复制、保存、归档撤销、目标控制） |
| `src/components/ui/command.tsx` | `CommandDialog` | `Dialog` + 键盘导航 | `⌘K` 全局命令中心与模糊搜索面板 |

---

## 3. 业务模块清单一览（`web/src/`）

- `components/shared/ConfirmAction.tsx`：通过 AlertDialog 确认移除主机、解除关联、撤销令牌和停止后台任务。
- `SettingsEmpty.tsx`：扩展设置共用空状态与悬停/键盘提示图标操作。技能和 MCP 配置编辑时替换列表，取消后返回列表。

### 对话与输入（Chat & Composer）
- `Chat.tsx`：回合渲染（`WorkBlock` 胶囊过程折叠、卡片式 WaitCard、时长等待时通过「增加运行时长（秒）」表单复用 `addBudget` 恢复、普通模型/Token/费用预算保持原操作、对账卡、胶囊式 `ChangesCard`、`ProcessCall`）、单层 Codex 风格底部 `Composer`（`[+ 添加上下文、计划、目标] [非普通模式状态] [审批模式] ... [模型·思考强度] [发送]`）待审批时由 `ApprovalTakeover` 接管 composer（Enter 批准 / Escape 拒绝、IME 与重复提交保护），并与 `CompactionControl` 手动压缩生命周期（单一顶栏入口、pending/running/done/failed、轮询、重试、409 指引、摘要 Dialog）
- `SessionHistory.tsx` / `MessageList.tsx`：统一转录列表（含骨架屏加载态）与原始审计消息列表；发送文本凭据默认遮罩并支持单值显示/复制原文
- `Markdown.tsx` / `workspaceLinkContext.ts`：Markdown 渲染、代码卡片与带 Toast 反馈的复制菜单；在对话页上下文中自动支持工作区文件链接一键侧边栏预览/下载、本地 URL 一键直连端口预览及外链内置打开
- `ToolImage.tsx` / `toolImageArtifacts.ts`：工具截图缩略图与大图预览、产物解析和地址生成
- `ComposerContext.tsx` / `composerAttachments.ts`：上下文文件/图片附件选择（`+` 入口）与芯片展示
- `SkillInput.tsx` / `skills.ts`：输入 `/` 触发 Skills 补全菜单
- `MCPContextPicker.tsx` / `mcpDraft.ts`：输入 `@` 附加 MCP 上下文资源
- `ApprovalMode.tsx` / `approval.ts` / `ApprovalTakeover.tsx`：下一轮审批策略选择器、「完全自主」风险确认弹窗，以及待审批 composer 接管与键盘安全决策
- `PlanReview.tsx`：已完成计划的持久评审卡（只含状态与操作，不重复计划正文和 run id）、完整计划 Dialog、修改意见生成新计划与批准实施
- `doctorText.ts`：把 Doctor 的英文诊断转成中文并给出修复入口；未知诊断原样保留
- `welcome.ts`：欢迎页空草稿时在「+」菜单展示建议（可继续的对话优先），无工作区且未打开会话时禁用右侧栏入口。隔离会话按 `project_workspace` 归组，文件操作仍使用 `workspace`。
- `draftStore.ts`：草稿文本与文件引用跨刷新持久化；图片字节仅保留在内存，发送成功后按版本清理草稿
- `ToolCallCard.tsx`：read/write/edit/search/command/web 等专用工具卡片，支持路径/命令/退出码、输出遮罩、右侧打开与调用详情
- `markdownIncremental.ts`：追加式 Markdown 块级增量解析，冻结稳定前缀并只重解析尾部；未闭合 fence 与引用后缀安全回退
- `SecretText.tsx` / `secretFormats.ts`：发送文本、会话标题、菜单与属性的展示层凭据遮罩；不改写模型/历史原文
- `ShortcutReference.tsx` / `shortcuts.ts`：可搜索快捷键目录、有效绑定/冲突展示、录制与命令注册基础
- `contextMenu.ts` / `ContextMenuRegistry.tsx`：捕获目标的统一右键菜单注册表，支持异步 provider、子菜单、键盘导航与失败 Toast
- `QuestionOptions.tsx`：从问题文本解析编号/项目符号选项与推荐标记，支持快速回答和跳过
- `MessageFeedback.tsx`：最终回答的顶/踩反馈、分类与备注，本地持久化且不改写模型输入
- `SubagentBoard.tsx`：运行详情中的子代理/团队任务面板，按进行中、等待中、已结束分组，支持详情、继续提问与停止
- 会话侧栏：支持工作区筛选、置顶排序、本地重命名、已读/未读标记与凭据遮罩标题
- `ModelPicker.tsx` / `ReasoningEffort.tsx`：模型搜索选择器与思考强度滑块
- `WorkModeSelector.tsx` / `GoalEditor.tsx` / `GoalCard.tsx` / `goalUtils.ts`：内嵌于对话框底部的普通/计划/目标模式切换、带模式退出的 Goal 编辑器与可折叠灵动岛状态控制卡
- `FollowUpPanel.tsx` / `useFollowUps.ts` / `followUpApi.ts`：运行中追问与排队发送
- `WorkspaceAppearance.tsx` / `Icon.tsx`：外观主题切换（浅色/深色/系统）与 Lucide 图标映射

### 任务中心
- `TaskCenter.tsx`：独立设置分区，包含定时 Skill 列表、新建/编辑 Dialog、启用/停用、删除 AlertDialog、Cron 能力边界与本地时区/下次运行展示、运行记录 Tabs 与失败原因读取重试；复用现有 Dialog/Tabs/Select/Button/Skeleton/Toast/Tooltip，不新增暂停/恢复或立即运行接口
- 契约边界：当前 schedule 仅有 `skill/prompt/minutes/paused/last_at/next_at`（时间为 Unix 毫秒），`configure` 只更新 `skill/prompt/minutes`，启用/停用使用 `PUT {paused}`；inbox 不返回错误详情，`FAILED` 通过现有 `GET /v1/runs/{id}` 补充，`START_FAILED`/`INTERRUPTED` 展示状态原因

### 记忆中心
- `ProjectMemory.tsx`：记忆 CRUD、置顶与作用域升降级；AI 整理 Dialog 读取当前范围的持久化任务，pending/running 每 800ms 轮询，done 展示类型/理由/before-after/来源审计并按勾选 operation_ids 应用，applied 展示持久化结果，failed 在尝试上限内重试，409 自动重新生成预览并清空选择
- 契约边界：默认记忆列表仅返回 active；归档视图使用 `include_archived=true` 后按 `status` 过滤，恢复调用 `POST /v1/project-memories/{id}/restore`。`GET /v1/runs/{id}/memory-recall` 仅返回 `id/scope/pinned/score/reason`，不包含记忆正文，因此当前只提供只读 API 封装与契约测试，不新增重复的记忆内容页面

### 协议、数据与状态逻辑层（纯 TS，受 `npm test` 回归保护）
- `api.ts`：核心 HTTP API 客户端与类型定义（含 `GET/PUT /v1/settings/model-roles` 角色路由契约，`POST /v1/sessions/{id}/compact`、`GET /v1/compactions/{id}`、`POST /v1/compactions/{id}/retry` 压缩任务契约，`GET/POST /v1/tasks/schedules`、`POST /v1/tasks/schedules/{id}/configure`、`PUT /v1/tasks/schedules/{id}`、`DELETE /v1/tasks/schedules/{id}`、`GET /v1/tasks/inbox` 任务中心契约，以及记忆整理 preview/jobs/retry/apply、记忆 restore、`GET /v1/runs/{id}/memory-recall` 契约，并包含 M8 `max_duration_sec`、`extra_duration_seconds`、`wait_kind`/`limit_kind` 与两个预算恢复端点的类型契约）
- `sse.ts` / `timeline.ts` / `eventReads.ts`：SSE 增量事件流（`Last-Event-ID` 续传）、`stream.delta` / `stream.reset` 与步骤投影
- `history.ts` / `transcript.ts`：游标分页历史同步与根/子运行统一转录投影
- `budget.ts` / `format.ts` / `workspacePaths.ts` / `modelSpecs.ts` / `usageHeatmap.ts`：预算扩展、回复指标统计、状态文案/时间格式化、工作区路径处理、模型规格格式化与用量热力图日历网格构建
- `runChangesApi.ts` / `workspaceFileApi.ts` / `terminalApi.ts` / `projectMemoryApi.ts` / `skillSettingsApi.ts` / `skillDocument.ts` / `mcpApi.ts`：各领域 API 封装

### 样式文件收敛现状（已从 19 个散装 CSS 收敛至 4 个核心文件）
- `codex.css`：Focus Canvas 双主题语义 Design Token 与三浮层画布布局
- `index.css`：Tailwind 指令、全局基础重置与 `SegmentedControl`
- `App.css`：全站业务组件与双栏统一设置中心样式（保留 `test-skills.tsx` 直接读取契约）
- `BrowserPreview.css`：右侧预览侧边栏、本地端口预览与独立弹窗回退样式（保留 `test-browser-preview.tsx` 直接读取契约）
