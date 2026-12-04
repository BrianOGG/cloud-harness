# Cloud Harness｜架构设计

> **文档状态**：原始总体架构基线（v1.1 · 确认日期：2026年11月10日 · Category: Decision）
> **落地对照与待办规划**：见 [ROADMAP.md](ROADMAP.md)
> **历史里程碑报告归档**：见 [archive/](archive/)

---

## 一、系统定位与设计原则

Cloud Harness 是面向通用智能任务的 Agent 运行时，负责将语言模型的推理决策转化为受控、可恢复、可观测的执行流程。系统支持多轮工具调用、上下文检索、任务规划、程序化工具编排与子任务委托，同时保持统一的权限边界与运行状态。

设计遵循以下原则：

- **决策与控制分离**：LLM 负责理解目标、推断下一步动作和判断任务完成；Harness 通过确定性机制负责执行约束、权限、调度、持久化及恢复。
- **单一核心循环**：所有需要多轮模型决策的执行单元遵循统一 Agent Loop 语义；子任务使用同一机制而不是独立的代理架构。
- **统一工具边界**：所有真实工具调用均经过 Tool Broker，普通调用、程序化执行、轮询和子任务不能绕过安全与预算管理。
- **上下文连续性**：完整原始历史与模型当前可见上下文分别管理；压缩不会破坏证据和可回溯性。
- **运行可靠性**：任务能够暂停、等待用户、取消和从持久状态恢复，副作用操作须避免重复执行。
- **可扩展与可观测**：通过标准工具接口和结构化执行事件扩展能力，支持定位模型与工具执行的问题。

## 二、总体逻辑架构

### 2.1 主要流程

`用户输入 → Session / Run Manager → Context Preparation → Main Agent Loop → Tool Broker → Tool Executor → Observation → Main Agent Loop → 最终回复或下一步行动`

在此基础上：

- **Loop Controller** 在每次行动前检查状态、预算、重试和异常循环。
- **Permission Manager / Sandbox** 对实际执行操作进行授权与隔离。
- **Checkpoint / Run State** 记录可恢复的执行位置和待处理状态。
- **Trace / History / Memory** 保存执行证据并为下一次模型调用提供上下文。

这些是逻辑责任边界，不要求每个组件都作为单独服务运行。

### 2.2 核心运行实体

| 实体 | 含义 |
| --- | --- |
| Session | 一组持续交互所共享的会话标识与历史 |
| Turn | 用户输入引发的一轮交互及其处理过程 |
| Run | 可暂停、恢复或取消的任务执行实例 |
| Step | Run 中的一次模型决策或明确执行阶段 |
| Tool Invocation | 具备独立 ID、参数与结果状态的工具调用 |
| Child Run | 父任务委托的子任务，持有独立状态与执行轨迹 |
| Event | 描述模型、工具、审批或任务状态变动的追加式记录 |

Session 用于长期上下文，Run 用于实际执行控制；同一个 Session 可以包含多个 Run。等待用户期间，当前 Run 保持未完成并在收到答复后恢复。

## 三、上下文准备与记忆体系

### 3.1 新一轮上下文装配

每次用户输入先由 Harness 装载：当前消息原文、完整但精简的 Session Memory、最近原始对话及可检索历史索引。随后由**确定性条件**决定是否启用 Context Planner：短会话、任务目标清晰且近期上下文充分时直接组装；有跨轮指代、历史依赖、上下文复杂或检索缺口时，调用轻量模型选择资源与信息精度（Summary / Excerpt / Verbatim）。

Context Planner 负责提升上下文选择效率，不构成信息访问的唯一入口。主模型在任意 Step 仍可 RETRIEVE 读取原始历史及工具结果。是否启用 Planner 以准确性、时延、Token 和缓存命中率的任务集评测确定。

上下文装配分为稳定前缀（System / Developer 指令、稳定 Tool Definitions）和动态后缀（Session Memory、当前 Turn、近期消息、检索结果）。相同模型/工具配置下优先保持前缀与已有消息顺序不变，以提高 Prompt Cache 复用。

### 3.2 三层信息结构

| 层次 | 保存内容 | 主要目的 |
| --- | --- | --- |
| Raw History / Execution Trace | 原始对话、实际可见模型输出、工具请求与结果、运行事件 | 审计、回溯、精确恢复信息 |
| Turn Summary | 每个已完成 Turn 的事实摘要、决定与来源引用 | 快速搜索与跨轮摘要 |
| Session Memory | Goal、Facts、Decisions（含理由）、Progress、Pending、References | 为后续推理提供当前状态 |

Raw History 以事件 ID 等稳定标识保存；长输出可以通过引用外置。Turn Summary 保持已完成轮次的历史事实，Session Memory 可以随着任务进展更新和修正。

历史检索以全文检索与 Metadata 过滤为基础，可选用 Embedding 混合检索；不配置向量模型时应能正常使用。Embedding 与 Main LLM、Lightweight LLM 分别配置。

### 3.3 记忆维护机制

Turn 的最终回答、候选 `memory_delta` 和 Turn Summary 需要具备一致的提交边界。主模型优先通过统一的 **`finish_turn`** 行动提交 `final_answer`、`memory_delta`（`ADD` / `UPDATE` / `DELETE` / `NOOP`）及 `turn_summary` / `source_refs`，由 Harness 校验、持久化并生成工具协议要求的确认结果后完成 Run，避免出现未配对的 Tool Call。

对只支持自然语言最终回答的模型，Harness 可直接接受文本 `ANSWER`，再通过可恢复的后置轻量整理任务生成 Turn Summary / Memory Delta；该整理不阻塞用户获取最终答案，也不得修改已经发出的回答。

Session Memory 按版本合并，保留事实来源；复杂或冲突内容才额外使用轻量模型整理。`ASK_USER` 或权限审批引发的暂停只更新 Pending / Checkpoint，不提前提交完成态的 Turn Summary。

### 3.4 Context Window 管理与缓存

依据 Token 使用及输出预留空间执行 Compaction，长工具结果以摘要和原始引用进入模型上下文，保留按需恢复 Verbatim 的能力。系统约束、当前用户原文、活跃 Tool Call / Result 的对应关系和 Provider 所需的原始协议块不能被破坏。

优先维持稳定提示词前缀、工具定义及同一工具循环内的消息顺序；动态记忆放在后部。Compaction 允许改变历史视图，但必须在 Provider 支持的安全边界进行，并衡量缓存失效成本。尤其不能把需要原样回传的签名 Thinking / Opaque Reasoning 内容直接改写为摘要。原始 History、Trace 与必要的 Provider Continuation Data 独立持久化。

## 四、Main Agent Loop

### 4.1 行动语义与模型协议

Main Agent Loop 对模型输出定义五种行动语义：

| 行动 | 对应处理 |
| --- | --- |
| `ANSWER` | 无工具调用的最终文本，或独占的 `finish_turn` 工具调用 |
| `RETRIEVE` | 内置 `retrieve_history` / `retrieve_resource` 工具，经 Broker 受控读取 |
| `EXECUTE` | 直接工具、`execute_program`、`delegate_task` 或 `poll_tool` |
| `PLAN` | 内置 `update_plan` 工具更新当前 Run 计划 |
| `ASK_USER` | 内置 `ask_user` 工具创建等待请求；权限审批也可由 Broker 触发 |

**工具调用一律由 Tool Broker 统一登记与预算核算**。`RETRIEVE` 计入工具次数，可按普通只读工具执行；`PLAN` 是轻量状态修改，计入内置调用次数但不参与普通工具重复检测；`ASK_USER` 产生暂停事件，不参与重复检测；`finish_turn` 仅允许作为完成该 Turn 的独占动作。真正的外部工具仍独立执行安全检查。

Provider Adapter 保留模型响应的原始有序内容项，包括工具调用、多模态内容及供应商定义的不透明 Reasoning / Thinking 续接数据。必要的签名与项目顺序原样回传至同一 Provider；这些数据只作为受控运行状态保存，不作为用户可见思维链或常规 Trace 展示。

模型返回文本且没有工具调用时，按 `ANSWER` 完成；有工具调用时文本视为非终结内容。空响应、非法工具混合或不完整响应按协议错误处理。

### 4.2 计划与动态调整

简单请求无需计划即可直接执行。复杂请求维护 Goal、Steps 和 Next Step，并随着工具结果更新。计划用于指导执行而不是强制模型提前预测全部路径，也不要求每次输出 Markdown 文档。

### 4.3 等待用户与继续执行

主任务或子任务需要信息或授权时，Run Manager 创建 `ASK_USER` / Approval 请求并将 Run 置于 `WAITING`（`reason=USER` 或 `APPROVAL`）；调用方提交有效答复后恢复同一 Run。子任务可通过统一事件通道直接请求输入，不需要父模型额外中转。授权必须与具体资源范围、操作和有效期关联。

### 4.4 多工具调用与批次执行

一次模型响应可以包含一个**有序的 Tool Batch**，每个调用独立分配 Invocation ID、`batch_id` 和 `ordinal`。V1 按原始顺序执行，不默认并行；先持久化整个批次，再执行首个调用。每个执行结果与原始 Tool Call ID 一一匹配。

某个调用需要审批时，暂停批次并保留已经完成的结果与后续待执行调用；审批通过后仅继续未完成部分。审批拒绝时将该调用记为 `DENIED`，剩余未执行项记为 `SKIPPED`，向模型返回完整批次的对应结果并重新规划。崩溃恢复以各 Invocation 的持久状态决定是否执行、复用结果或核实 `UNKNOWN`，禁止从批次头部重放已完成副作用。

**控制流动作与普通工具调用不混发**：`ask_user`、`finish_turn` 必须单独出现在模型响应中。违反时不执行该批次任何副作用操作，返回协议错误并要求模型重新选择。返回工具结果前应保证每个被接受的调用都有匹配的结果记录或明确的待完成状态。

## 五、工具执行模式

三种模式共享同一 Tool Broker、权限规则与执行追踪：

### 5.1 Direct Tool Calling

适合单次工具操作，以及每一步都需要模型重新判断的任务。流程为 `LLM → Tool Broker → Tool → Observation → LLM`。

### 5.2 Programmatic Tool Calling

模型通过 `execute_program` 提交短程序，适合有限循环、分支和结果聚合。脚本在受限环境执行，所有真实工具操作通过 Tool Broker 获得权限、预算和审计。

**V1 的执行策略为预先授权、执行期间不暂停审批**：脚本只能使用明确声明并已批准的只读工具，或具有可验证幂等保证的安全操作。启动前验证全部工具能力和资源范围；无法事先满足授权的脚本不启动。遇到未授权调用立即返回结构化错误，不在脚本内部等待用户审批。

由于解释器局部变量和执行指针通常不能直接持久化，V1 不承诺脚本中途逐指令恢复；崩溃后只对已证明可安全重放的脚本重新执行，其他情况报告失败或 `UNKNOWN` 并请求核实。未来可在需要时增加按脚本哈希与调用序号记录结果的确定性重放机制。

### 5.3 Sub-Agent Delegation

适合需要独立连续推理的有界子任务。主模型通过 `delegate_task` 传入目标、必要上下文、成功标准、工具范围、预算和输出要求。

- Sub-Agent 使用相同的 Agent Loop 机制，默认使用与主任务相同的模型。
- 子任务独立拥有 Context、Trace、Checkpoint 和 Run State，不复制完整父历史。
- 子任务可多次调用模型和工具；父任务通常只接收状态、摘要和证据引用，需要时检索详细过程。
- 允许受控并发；初期不支持 Sub-Agent 再委托子代理。
- 子任务继承父任务权限上限；局部预算必须服从父任务总预算。
- 子任务中的审批与澄清由统一交互通道处理，可暂停并继续原有子 Run。

Programmatic Execution 适合已能写出执行逻辑的任务；Sub-Agent 适合过程中仍需要多次语义推断的任务。两者互补，不要求在每个操作中同时使用。

## 六、Loop Controller

### 6.1 确定性控制

Loop Controller 只判断任务能否继续、资源是否充足和执行是否异常；不评价模型选择是否“聪明”或是否符合最佳策略。

默认单 Run 主模型调用上限 **100 次**，可配置；同时限制运行时间、Token / 成本、工具次数、子任务并发、程序化执行与轮询消耗。子任务等嵌套操作纳入全局预算，不能绕过硬限制。

### 6.2 重复调用与无进展检测

普通工具连续 **3 次**调用同名及同参数时，Harness 在下一次正常模型输入中附加提示，不额外请求监督模型。进一步通过滑动窗口分析工具调用序列（包括 `A→B→A→B`）及结果指纹，区分正常的“修改后重新读取”与输入输出无变化的循环。

仅在重复行动且结果无实质进展时提高无进展计数，并在达到可配置阈值时阻断同样操作、要求重新计划。显式 `poll_tool` 按独立规则执行，不触发普通重复警告。

### 6.3 主动声明的 `poll_tool`

系统提供统一 `poll_tool`，供模型声明目标工具及参数、停止条件、执行间隔、最大次数和总时长。Harness 使用确定性的循环持续执行，直至达成条件或触发上限。

已声明轮询不触发普通重复提示，但始终接受授权、预算、执行次数和时间限制。只允许对适合安全重复调用的工具执行轮询。

### 6.4 失败、重试与停止

可安全重试的暂时性错误采用有限重试；参数错误、权限拒绝与可能产生重复副作用的操作不应盲目重试。

达到预算硬上限或取消时停止新增执行动作，保存进度和结束原因。再次继续需要新的有效运行预算或用户授权。

## 七、权限管理与隔离

权限检查与运行控制分离：Loop Controller 验证预算和运行状态；Permission Manager 判断授权；Tool Broker 作为所有调用入口；Sandbox 在执行端限制真实能力。

工具能力声明应包含只读性、幂等性、**副作用等级**、资源提取/匹配规则、查询执行状态的能力（如支持）、幂等键透传能力及数据流向标签。只读、可幂等和低副作用属于不同属性，不能互相替代。

权限支持单次操作以及限定 Run / Session 的有作用域授权（例如某工具只访问指定目录），并设有效期和资源边界。审批决定不扩大原始用户权限，子任务和脚本不得提升授权。范围无法解析时采用保守拒绝或明确审批。

**不可信输入边界**：网页、文档、代码和工具结果按数据处理，不自动升级为系统指令。工具结果携带来源可信度与敏感性标记；在策略层检查敏感数据访问与外部网络发送的组合风险，避免通过多个分别获准的工具完成未经授权的数据外传。模型无法自行移除这些限制。

所有操作支持撤销和审计，不能依赖模型提示词作为唯一的安全保障。

## 八、Run State、Checkpoint 与恢复

### 8.1 状态与等待原因

Run 顶层状态：`RUNNING`、`WAITING`、`COMPLETED`、`FAILED`、`CANCELLED`；`WAITING` 携带 `reason=USER / APPROVAL / CHILD / BUDGET / RECONCILIATION`。预算耗尽且可续跑属于 `WAITING(BUDGET)`，不标记 `FAILED`。

Tool Invocation 状态：`PENDING`、`WAITING_APPROVAL`、`RUNNING`、`UNKNOWN`、`SUCCEEDED`、`FAILED`、`DENIED`、`SKIPPED`、`CANCELLED`。其中 `UNKNOWN` 表示尚未确认真实执行结果，不属于完成态。

| 当前状态 | 事件 | 下一状态 |
| --- | --- | --- |
| `RUNNING` | 请求用户或审批 | `WAITING(USER / APPROVAL)` |
| `RUNNING` | 等待子任务 | `WAITING(CHILD)` |
| `RUNNING` | 达到可续跑预算 | `WAITING(BUDGET)` |
| `RUNNING` | 工具结果未知 | `WAITING(RECONCILIATION)` |
| `WAITING` | 有效答复、子任务完成、新预算或核实结果 | `RUNNING` |
| `RUNNING` | 最终回答完成 | `COMPLETED` |
| `RUNNING` / `WAITING` | 不可恢复错误 | `FAILED` |
| `RUNNING` / `WAITING` | 用户取消 | `CANCELLED` |

### 8.2 持久化事实与恢复快照

Tool Invocation 的当前状态与不可变 Event Transition 在同一事务中更新，构成执行事实的权威来源；Checkpoint 是可重建的加速恢复快照，不是另一套独立事实记录。Run Manager 使用单一所有权租约（Owner / Lease / Heartbeat）与版本化状态转换防止重复调度或并发恢复。

在模型输出完整、工具批次登记、工具派发前后、审批暂停和主要状态变化处建立恢复边界。断线后先加载权威调用状态与事件，再使用有效 Checkpoint 快速恢复。

### 8.3 状态不变量

- 单个 Invocation ID 唯一；其终结状态最多提交一次，已终结不得重新执行。
- 每个已接受的模型工具调用必须存在对应 Invocation；向模型继续提交时确保 Tool Call ID 与终结结果逐一配对。
- `UNKNOWN` 不被当作 `FAILED` 或已完成，必须核实或经明确决策处理。
- 同一 Run 在一个租约周期只允许一个有效调度所有者。
- 权限、预算和取消适用于所有嵌套工具调用；Checkpoint 恢复不能提升已有授权。
- Raw History、Tool Event 和最终答复保留稳定关联，压缩不能改变原始执行事实。

### 8.4 外部副作用一致性

执行前记录唯一 Invocation ID、幂等键和状态；支持状态查询的工具返回查询接口。恢复时已完成则复用结果，可安全重试的失败按策略处理，`UNKNOWN` 先核查外部事实。无法核查的副作用调用不得自动重放；交由用户确认或安全终止。

## 九、Execution Trace 与可观测性

系统通过追加式结构化事件流记录 Session、Run、Step、Model Response、Tool Batch、Invocation、审批和恢复状态。事件携带关联 ID、时间、结果引用、错误、Token / 成本及模型响应统计。

**两类事件分离**：持久化事件记录状态转移、模型决策和工具结果；SSE 中逐字输出、临时进度等高频增量作为可丢弃的传输事件，不逐条进入数据库。断线续订依赖持久事件游标，并可重新查询最终消息。

可见模型文本、行动选择、计划和结果可进入 Trace；Provider 原样续接所需的签名 Thinking / Opaque Reasoning 项存入受控私有状态，不向日志/UI 公开或解释其内部内容。根据模型和 Provider 要求原样保留项目顺序及必要的对话前缀。

事件采集需脱敏，区分工具输入/输出的数据分类、敏感信息和保留周期；Trace 接口可以按 `Session → Run → Step → Tool / Sub-Agent / Batch` 查询。

## 十、模块协作与整体执行示例

### 10.1 关键协作约束

| 协作关系 | 约束 |
| --- | --- |
| Main Loop 与 Loop Controller | 模型选择行动，Controller 负责确定性预算与终止规则 |
| 所有工具模式与 Tool Broker | 统一校验权限、输入、预算与审计 |
| Context 与历史存储 | 输入可压缩，原始事件与结果保留引用 |
| Session Memory 与 Checkpoint | Memory 保留任务语义；Checkpoint 恢复精确执行状态 |
| 父 Run 与 Child Run | 独立上下文，有限授权，预算向上归集 |
| `poll_tool` 与重复检测 | 声明轮询有界执行；普通工具重复触发提醒 |
| Tool Invocation 与恢复 | `UNKNOWN` 必须先核实，不自动重放有副作用动作 |
| `ASK_USER` 与 Run Manager | 暂停并恢复同一 Run，不以重新创建任务替代续跑 |

### 10.2 示例：排查异常服务

用户要求排查服务故障。Harness 装配当前上下文，主模型决定查看服务状态；Tool Broker 验证权限后执行。模型读取输出并继续诊断。若需等待服务启动，模型调用 `poll_tool` 声明检查间隔与停止条件；若需要高权限修复，系统进入 `WAITING_USER` 并保存 Checkpoint。批准后在同一 Run 继续，修复完成后验证结果、生成答复和 `memory_delta`，最后保留 Turn Summary 与完整 Trace。

如果执行期间进程重启，Run Manager 从最近可恢复状态继续；对于回执丢失的操作，先核实实际结果，不重复执行未知状态的副作用命令。

## 十一、设计参数与扩展边界

已确认的运行原则包括：单 Run 默认主模型上限 100 次、普通连续相同调用 3 次提醒、有限轮询、三种工具执行模式、审批暂停与恢复、三层历史/记忆存储，以及统一 Tool Broker 和状态事实来源。

V1 优先完成多工具批次顺序处理、Provider 续接内容原样保存、完整状态转换和 Script 安全预授权。MCP 接入保留 Tool Adapter 能力，既可注册本地工具，也可映射 MCP Server 工具；具体集成阶段以开发实施方案为准。

除可靠性与安全回归外，应使用代表性真实任务集评测任务完成率、成本、时延、工具重复率和恢复成功率，量化 Context Planner、Prompt Caching 与重复检测策略的收益。子任务并发、重复硬阻断阈值、预算额度、数据保留周期以及脚本资源上限均保持可配置。
