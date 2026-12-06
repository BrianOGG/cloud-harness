# FRONTEND_RULES.md

> **执行等级：强制（HARD CONSTRAINT）**
> 本规范对 `web/` 下所有前端代码生成、重构与修复任务生效。任何违反本规范的产出均视为任务未完成，不得提交。

---

## 1. 技术栈与组件库约束（禁止重复造轮子）

* **技术栈锁定**：`React 19 / TypeScript / Vite 8 / Tailwind CSS 3 / shadcn/ui (Radix Primitives + CVA) / Lucide Icons / Motion / react-markdown`
  * 前端源码位于 `web/src/`，以 `base: '/ui/'` 构建到 `web/dist/`，并由 `web/embed.go`（`//go:embed all:dist`）内嵌进 Go 二进制。**严禁手动编辑 `web/dist/`**。
  * 明暗主题通过根节点 `[data-theme="dark"]` 切换（对应 `web/tailwind.config.js` 的 `darkMode: ['selector', '[data-theme="dark"]']`）。
* **基础组件强制复用**：
  * 弹窗（Dialog / AlertDialog / Sheet）、下拉菜单（DropdownMenu / Popover / Select）、提示（Toast）、标签页（Tabs）、表格（Table）、骨架屏（Skeleton）、提示气泡（Tooltip）、表单控件等**必须**直接使用 `web/src/components/ui/` 下的组件。
  * 若 `web/src/components/ui/` 中尚未安装对应基础组件（当前仅有 `button`、`select`、`segmented-control`），**必须**按 shadcn/ui + Radix Primitives 规范补齐到 `web/src/components/ui/` 后再复用，并同步维护 `web/scripts/radix-test-shims.ts` 以兼容 `npm test`（JSDOM）。
  * **严禁**使用原生 `alert()`、`confirm()`、`prompt()`，以及新增原生 `<dialog>` 裸弹窗。
  * **严禁**手搓自定义模态框、手写下拉菜单定位逻辑或自行引入未批准的第三方 UI 库。
* **样式与 Token 约束**：
  * **严禁**新建 `.css` / `.scss` 文件或编写内联 `style={{ ... }}`（仅动态计算坐标/宽高时例外）；重构旧模块时应逐步清除历史散装 `.css` 文件。
  * **严禁**硬编码任意十六进制颜色（如 `#3b82f6`）或随意使用 Tailwind 原始色值（如 `bg-blue-500`）；必须使用在 `web/tailwind.config.js` 与入口样式中注册的语义化 Design Token（`bg-background`、`bg-card`、`text-foreground`、`text-muted-foreground`、`bg-primary`、`border-border`、`text-destructive`）。
  * **间距节制**：卡片内边距统一使用 `p-4` 或 `p-6`，区块间距统一使用 `space-y-4` 或 `space-y-6`。
  * **字号与圆角只走 Token**：字号 5 级 `--fs-2xs/xs/sm/base/xl`（11/12/13/15/21px，对应 `text-2xs`、`text-xs`、`text-sm`、`text-base`、`text-xl`）；圆角 4 级 `--radius-sm/md/lg/pill`（6/10/14px/胶囊，对应 `rounded-sm`、`rounded-md`、`rounded-lg`、`rounded-full`）。**严禁**在 CSS 中写 `px` 字号或圆角，也不得使用 `text-[13px]`、`rounded-[9px]` 这类任意值；`scripts/test-design-tokens.ts` 会拦截。
* **图标规范**：仅使用 `lucide-react`（统一通过 `web/src/Icon.tsx` 或直接按需引入），按钮内图标固定 `h-4 w-4`，禁止混用 Emoji 作为功能性 UI 图标。

---

## 2. 防重复与信息架构红线（Anti-Duplication）

在编写任何代码之前，**必须先读取 `web/APP_MAP.md` 与 `web/FRONTEND_MODULES.md`，并扫描 `web/src/components/`**：

1. **先查后写（Reuse First）**：
   * 若现有组件已实现 70% 以上相似能力，**必须通过扩展 Props 复用**，禁止复制粘贴新建 `ComponentV2` 或 `NewXxxModal`。
   * 若需要新增通用业务组件，必须放入 `web/src/components/shared/` 并保证无特定页面硬编码依赖。
2. **单一入口原则（Single Source of Truth）**：
   * 同一项功能在当前视图中**只允许存在一个明确入口**。
   * 新增功能前必须评估：它属于**新建独立入口**、**合并进现有面板/设置项**，还是**替代旧功能**。严禁在已有相似按钮旁边再堆叠一个功能重叠的按钮或 Tab。
3. **强制清理（Leave No Dead Code）**：
   * 替换或重构旧功能时，必须同步删除废弃的路由、无用按钮、孤立组件文件、废弃的旧 `.css`、未使用的状态变量及临时 Mock 数据。
4. **同步台账**：
   * 每次新增/删除页面、核心入口或公共组件后，必须在任务结束前同步更新 `web/APP_MAP.md`。

---

## 3. 视觉层级与布局直觉

* **主操作唯一性（One Primary CTA）**：每个视口或独立弹窗内，**最多只能有 1 个**高强调主按钮（`variant="default"`）。其余操作按优先级降级为 `secondary`、`outline` 或 `ghost`。
* **拒绝“套娃卡片”**：禁止超过 2 层的卡片嵌套（Card 里套 Card 里再套带边框的 Box）。优先通过留白（whitespace）、分隔线（`Separator`）和字体字重区分层级，而非到处加边框和阴影。
* **信息密度与扫描效率**：
  * 表单字段垂直排列时，单列最大宽度不超过 `max-w-2xl`，避免宽屏下输入框被拉成一整条。
  * 列表/表格单行内容不得溢出或挤压操作按钮，长文本必须加 `truncate` 并配合 `Tooltip` 展示完整内容。
  * 操作按钮文案必须使用**“动词 + 名词”**（如“保存配置”、“删除项目”），禁止模糊文案（如“确定”、“提交”、“处理”）。
* **默认响应式**：所有页面必须同时在桌面端（`1440px`）与移动端（`390px`）正常显示，不得出现横向滚动条（宽表格须包裹 `overflow-x-auto` 容器）。

---

## 4. 交互完整度与“四态”铁律

任何涉及异步请求、列表渲染或用户输入的模块，**必须完整实现以下状态**，缺一不可：

| 状态 / 交互 | 强制实现标准 |
| :--- | :--- |
| **Loading 态** | 页面/区块加载必须使用匹配真实布局的 `Skeleton` 骨架屏，禁止全屏空白或仅显示一句 `"Loading..."`。 |
| **Empty 态** | 无数据时必须显示居中空状态块：简洁图标 + 一句话说明原因 + 引导操作的 CTA 按钮（如“创建第一个项目”）。 |
| **Error 态** | 请求失败必须展示可读的中文错误原因 + **“重试”按钮**，严禁静默吞掉错误或直接抛出白屏/原始 JSON。 |
| **操作反馈** | 异步按钮点击后立即进入 `disabled` + 局部 Loading 图标防连点；成功后通过 `Toast` 给出明确结果反馈。 |
| **破坏性操作** | 删除、清空、重置、覆盖等不可逆操作，必须经过 `AlertDialog` 二次确认，明确告知影响范围，确认按钮使用 `destructive` 样式。 |
| **表单体验** | 失焦或提交时在对应输入框下方内联报错；支持 `Enter` 提交、`Esc` 关闭弹窗。 |

---

## 5. 交付前 UX 验收清单（Hard Gates）

Agent 声称任务完成前，必须逐项完成以下自检（在 `web/` 目录下执行，Harness 将通过自动化脚本与视觉审查 Agent 复核）：

### 工程门禁（自动执行）
- [ ] `npm run build` 零报错（执行 `tsc -b && vite build`，类型检查与打包通过）
- [ ] `npm run lint` 零新增 Error（执行 `oxlint src`，无未使用导入与死代码）
- [ ] `npm test` 全部通过（覆盖 `tsx` 单元测试与契约回归）
- [ ] `npm run check:dist` 通过（确保 `web/dist/` 已同步构建且与源码一致）
- [ ] 浏览器 Console 零报错、零未捕获的 Promise Rejection、零 404 静态资源

### 视觉与 UX 门禁（结合截图审查）
- [ ] **无重叠与截断**：桌面端（1440×900）和移动端（390×844）均无元素重叠、按钮换行错位或异常横向滚动条
- [ ] **无功能重复**：页面中不存在作用重叠的按钮、菜单项、Tab 或多余的顶部/侧边栏入口
- [ ] **视觉焦点清晰**：第一眼能明确当前页面核心操作，无大面积高饱和度色彩冲突或多余边框堆砌
- [ ] **交互闭环**：所有可见按钮和链接均有真实行为，无点击无反应的“假按钮”或残留的 `TODO` 占位符
- [ ] **台账一致**：`web/APP_MAP.md` 已反映本次新增或移除的页面与组件
