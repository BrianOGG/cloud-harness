# Cloud Harness macOS 桌面端

## 运行开发版

在装有 Xcode Command Line Tools 和仓库要求的 Go 版本的 Mac 上运行：

```sh
scripts/build-macos.sh
open "bin/macos/Cloud Harness.app"
```

打包脚本构建当前架构的应用、ZIP 和 DMG。应用包含 Go 服务和已提交的 Web 生产构建，运行时只需要 macOS 14 或更新系统。修改 Web 源码后，先在 `web/` 运行 `npm ci && npm run build`。CI 在 macOS runner 上通过打包后的原生窗口加载工作区，并将 ZIP 上传到 **Cloud-Harness-macOS** 构建产物。未配置证书时开发版使用 ad-hoc 签名；配置 `CLOUD_HARNESS_SIGN_IDENTITY` 和 `CLOUD_HARNESS_NOTARY_PROFILE` 后，同一脚本执行 Developer ID hardened-runtime 签名、Apple 公证、票据装订并生成 DMG。

## 窗口与运行时

DeepSeek Harness 的官方桌面版在原生窗口内运行完整 Web 应用，并负责本地 Host 生命周期。Cloud Harness 采用同样的本地 Host 分工，但主工作区已改写为 SwiftUI/AppKit 原生界面；聊天、模型、项目记忆、审批、快照、Skills 与 MCP 管理仍复用相同的 HTTP 接口。[DeepSeek Harness Desktop](https://github.com/deepseek-ai/deepseek-harness/blob/master/apps/desktop/README.md)

选定项目后，随包服务在该目录中运行，默认使用项目的 `.cloud-harness/harness.db`。原生窗口通过匿名管道提供本次启动的凭据并接收实际监听端口，验证受保护的 API 后再打开工作区。管道关闭或进程收到退出信号时，服务沿用 CLI 的停止与恢复逻辑。每次启动的凭据只保存在应用进程内存中。模型服务沿用现有的用户级配置。

## 从开发版到公开分发的里程碑

| 阶段 | 交付与工作量 | 验收条件 |
| --- | --- | --- |
| M0 · 真机原型 | 2–3 天。原生应用打包 Go helper，绑定回环动态端口，握手成功后打开内嵌 Web。 | 在干净的 Apple Silicon Mac 上无需安装 Node、Go 或 CLI。选择含空格的目录，使用测试 Provider 完成一轮流式对话。强制终止 helper 后能看见失败原因并重新启动。 |
| M1 · 可日用的工作区 | 3–5 天。最近项目、菜单与快捷键、数据库选择、启动及退出管理、回合恢复。 | 从 Finder 打开应用后选择两个项目，分别验证历史和项目记忆隔离。用真实 provider 完成流式回复；批准及拒绝各一次，重启后核对历史、文件内容和等待状态。 |
| M2 · 凭据与扩展 | 3–5 天。接入 Keychain，完成系统浏览器 OAuth 回跳、GUI 下的 stdio 可执行文件选择，复用 Web 扩展管理。 | Finder 启动时不依赖终端环境。能添加 Skill 并从聊天调用；远程 MCP 授权、断开、重连成功；本地 MCP 缺少可执行文件时能定位配置并修正。 |
| M3 · 可分发内测版 | 3–5 天。macOS runner 构建应用和 helper，Developer ID 签名、公证、装订票据并生成 DMG。 | 在未安装开发工具的另一台 Mac 从下载目录安装，通过 Gatekeeper 检查；覆盖升级、备份恢复、休眠唤醒、网络中断、中文输入、深浅主题和窄窗口。 |

**M2 现状（已实现）。** 桌面应用中新填写的模型服务 API key 写入登录钥匙串（服务名 `com.cloudharness.provider-key`），`compatible-providers.json` 只保留 `key_storage: keychain` 引用；已有的文件密钥可在设置页“移入钥匙串”，钥匙串不可用时回退到 0600 文件。远程 MCP 授权在系统浏览器完成后，通过 `cloudharness://mcp` 回到应用并刷新连接状态；该链接不携带任何数据。本地 MCP 的可执行文件在桌面应用中用原生面板选择并保存绝对路径，所在目录自动加入子进程 PATH；Web 部署仍只能由运维在配置文件中修改命令。签名、公证与 DMG 流水线已并入 M3 构建脚本，真正的 Apple 公证仍取决于 Developer ID 证书和 notarytool 凭据。

从零到可分发内测版的原估计为 **11–18 个工程日**。最低系统版本定为 macOS 14。Apple Silicon 和 Intel 的分发包需分别构建并验收。Apple 开发者账号、签名证书和公证权限在 M3 前准备；M0–M2 可使用本地开发签名推进。首个公开版先做手动升级，后续根据分发范围决定是否加入签名自动更新。

## 三个需要先跑通的边界

1. **服务启动和退出。** 桌面启动先绑定 `127.0.0.1:0`，通过父子进程专用管道报告实际端口、协议版本和就绪状态，再访问受保护的 API 验证服务身份。每次启动生成独立凭据，只向本窗口主框架的同源 API 提供内存中的授权。外链交给系统浏览器。关窗、退出、崩溃分别测试；正常退出沿用现有优雅停止语义，重连时按持久事件序号补读。
2. **项目与凭据。** 以项目规范路径关联数据库和最近会话，优先识别已有 CLI 项目的数据库。桌面配置及日志放在用户的 Application Support 和 Logs 目录；检测共享配置的写入冲突。模型密钥交给 Keychain，Go 配置保存引用。现有文件中的密钥由用户选择迁移，验证新凭据可用后再清理旧值。目录访问被拒或工作区已移动时，让用户重新选择并验证项目身份。[Keychain Services](https://developer.apple.com/documentation/security/keychain_services)
3. **MCP 登录和本地工具。** 桌面端通过一次性启动票据在系统浏览器设置状态 Cookie。助手使用本次启动的监听端口生成回调，例如 `http://127.0.0.1:49152/v1/mcp/oauth/callback`。授权服务器须支持 RFC 8252 的回环 IP 动态端口；重启后无需编辑 MCP 配置。仅接受预注册固定端口的服务请使用固定地址的 Web 端。助手校验 state、Cookie 和 PKCE，应用随后读取连接状态。Finder 启动下通过用户选择的可执行文件定位 stdio 服务，沿用工具审批和工作区沙箱。[RFC 8252 §7.3](https://www.rfc-editor.org/rfc/rfc8252#section-7.3)

## 后续分发验收

- 在独立 Mac 下载 ZIP，选择带空格的路径，开两个不同的项目并重启，检查会话和本地技能作用域。
- 使用真实模型运行一轮文件修改，批准及拒绝各一次。覆盖系统浏览器 OAuth、端口被占用、休眠唤醒和中文输入。
- 如需公开发布，先签 helper 再签应用，启用 hardened runtime，用 `notarytool` 提交并装订票据，最后在未安装开发工具的设备验收 Gatekeeper。[Apple 公证流程](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution)

## 原生界面

桌面端主工作区使用 SwiftUI/AppKit 原生界面，最低系统版本为 macOS 14；默认构建当前机器架构，设置 `CLOUD_HARNESS_UNIVERSAL=1` 可构建 Apple Silicon + Intel universal 包。源码在 `desktop/macos/Native/`：

- `APIClient.swift`、`Models.swift`：通过回环地址和本次启动的 bearer 访问随包服务，含运行事件流。
- `WorkspaceStore.swift`：一个工作区的全部界面状态；视图只读状态，只有 store 调接口。
- `RootView.swift`：`NavigationSplitView` 窗口骨架和 `NativeRegistry` 扩展点（运行详情检查器、输入框上方的附加区、工具栏项、设置面板）。新功能以新文件注册到扩展点，避免改动骨架。
- `Runs/`：计划评审、审批、待发消息、持久目标、回滚与运行详情检查器（轨迹、用量、文件更改、子任务、记忆召回）。`RunsFeature.register()` 通过 `NativeRegistry` 接入；`RunsStore` 依附于 `WorkspaceStore`，只保存这一区域需要的运行详情。
- `SidebarView.swift`、`ChatView.swift`、`ComposerView.swift`、`MarkdownText.swift`：会话列表、流式对话、输入区和 Markdown 渲染。
- `Settings/`：独立的原生设置窗口（⌘, 打开，侧栏分组导航），通过 `NativeRegistry.settingsPanes` 注册模型服务与角色路由、模型用量（Swift Charts）、记忆中心、Skills、MCP 服务、任务中心、观测和外观面板。各面板的接口调用以 `extension APIClient` 写在本目录内；MCP 授权在系统浏览器完成后经 `cloudharness://mcp` 返回，本地 stdio 可执行文件用 `NSOpenPanel` 选择。

WKWebView 外壳已移除；桌面 smoke 通过同一个 `WorkspaceStore` 驱动原生界面（加载会话、发送消息、等待回复、截图）。

### 原生界面验收状态

上一轮实机测试发现的原生 parity 缺口已补齐到代码层：审批理由进入运行详情检查器；问题卡片支持结构化选项；文件更改支持按 unified-diff hunk 选择并安全回写；文件面板支持文本编辑和下载；浏览器面板支持前进/后退；压缩失败显示原因并可重试；推理强度改为滑块；审批/运行结果事件和浅色对比度做了本地化与可读性处理；侧栏和详情列的最小宽度也已收紧。

仍待专项实机验收或外部条件：

- 窄窗口、深浅主题、VoiceOver 和后台系统通知需要逐项实机验收。
- 真实模型测试（规划质量、计费、摘要质量）仍需覆盖。
- Developer ID 签名、Apple 公证和干净机器 Gatekeeper 验收需要 Apple 证书、notarytool 凭据及另一台未安装开发工具的 Mac。
- `execute_program` 在 macOS 仍禁用；`run_command` 已有 Seatbelt 沙箱，但 Starlark worker 的进程隔离尚未实现/验证。
