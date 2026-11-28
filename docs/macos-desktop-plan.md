# Cloud Harness macOS 桌面端开发计划

**首版目标**是用户双击应用、选择项目目录，就能开始对话、批准一次文件修改，并在重启后回到原会话。建议先交付 Apple Silicon 内测版，再做签名公证的 DMG。以下是开发计划，工期按一名熟悉 Go 和 Swift 的工程师估算。

## 技术选型

采用 **SwiftUI + WKWebView + 随包的 Go 可执行文件**。SwiftUI 负责窗口、菜单、目录选择、进程管理和系统通知。WKWebView 打开 Go 服务自带的聊天工作区。命令审批、SSE、SQLite、快照、Skills 和 MCP 各自继续使用同一套后端和界面。仓库已有 Darwin 两种架构的 CLI 发布流程和在 macOS 上执行的命令沙箱测试。[WKWebView](https://developer.apple.com/documentation/webkit/wkwebview)

首版每次打开一个项目。首次选目录时展示将使用的工作区、历史数据库和模型配置；再次打开时恢复最近项目和会话。关闭窗口保留本次应用进程；用户退出或切换项目时，若有正在运行的任务，先显示任务及其退出影响。等待审批的回合重开后应回到原等待点。

## 里程碑

| 阶段 | 交付与工作量 | 验收条件 |
| --- | --- | --- |
| M0 · 真机原型 | 2–3 天。Xcode 应用打包 Go helper，绑定回环动态端口，握手成功后打开内嵌 Web。 | 在干净的 Apple Silicon Mac 上无需安装 Node、Go 或 CLI。选择含空格的目录，使用 mock 完成一轮流式对话。强制终止 helper 后能看见失败原因并重新启动。 |
| M1 · 可日用的工作区 | 3–5 天。最近项目、菜单与快捷键、数据库选择、启动及退出管理、回合恢复。 | 从 Finder 打开应用后选择两个项目，分别验证历史和项目记忆隔离。用真实 provider 完成流式回复；批准及拒绝各一次，重启后核对历史、文件内容和等待状态。 |
| M2 · 凭据与扩展 | 3–5 天。接入 Keychain，完成系统浏览器 OAuth 回跳、GUI 下的 stdio 可执行文件选择，复用 Web 扩展管理。 | Finder 启动时不依赖终端环境。能添加 Skill 并从聊天调用；远程 MCP 授权、断开、重连成功；本地 MCP 缺少可执行文件时能定位配置并修正。 |
| M3 · 可分发内测版 | 3–5 天。macOS runner 构建应用和 helper，Developer ID 签名、公证、装订票据并生成 DMG。 | 在未安装开发工具的另一台 Mac 从下载目录安装，通过 Gatekeeper 检查；覆盖升级、备份恢复、休眠唤醒、网络中断、中文输入、深浅主题和窄窗口。 |

预计 **11–18 个工程日**。M0 同时确定最低 macOS 版本并收集 Intel 用户需求。Apple 开发者账号、签名证书和公证权限在 M3 前准备；M0–M2 可使用本地开发签名推进。首个公开版先做手动升级，后续根据分发范围决定是否加入签名自动更新。

## 三个需要先跑通的边界

1. **服务启动和退出。** 目前 `serve` 打印的是配置地址。桌面启动方式应先绑定 `127.0.0.1:0`，通过父子进程专用管道报告实际端口、协议版本和就绪状态，再访问受保护的 API 验证服务身份。每次启动生成独立凭据，只向本窗口主框架的同源 API 提供内存中的授权。外链交给系统浏览器。关窗、退出、崩溃分别测试；正常退出沿用现有优雅停止语义，重连时按持久事件序号补读。
2. **项目与凭据。** 以项目规范路径关联数据库和最近会话，优先识别已有 CLI 项目的数据库。桌面配置及日志放在用户的 Application Support 和 Logs 目录；检测共享配置的写入冲突。模型密钥交给 Keychain，Go 配置保存引用。现有文件中的密钥由用户选择迁移，验证新凭据可用后再清理旧值。目录访问被拒或工作区已移动时，让用户重新选择并验证项目身份。[Keychain Services](https://developer.apple.com/documentation/security/keychain_services)
3. **MCP 登录和本地工具。** 现有 OAuth 流程同时校验 state、浏览器 Cookie 和 PKCE。系统浏览器和 WKWebView 的 Cookie 容器独立。原型要先用一次性启动票据在系统认证浏览器中建立会话，再让 Go 处理已登记的回调，应用随后读取连接状态。对要求固定回调端口的服务使用预注册的专用回调监听，端口冲突时显示可操作的诊断。覆盖用户取消、过期和二次授权。Finder 启动下通过用户选择的可执行文件定位 stdio 服务，沿用工具审批和工作区沙箱。[ASWebAuthenticationSession](https://developer.apple.com/documentation/authenticationservices/aswebauthenticationsession)

## 第一批开发任务

- 在 `desktop/macos/` 建最小 SwiftUI 工程，为 arm64 构建并打包同版本 Go helper。实现打开目录、启动、就绪、错误和退出五个状态。
- 把 Go 的绑定与就绪通知提取为可测试的启动路径。复用现有 HTTP Handler，覆盖端口竞争、子进程退出以及同源鉴权。
- 在 macOS CI 加入应用构建和一条 XCUITest，走完「打开项目 → 发送消息 → 审批写入 → 退出重开」。发布任务单独使用 macOS 签名环境，先签 helper 再签应用，使用 hardened runtime 和 `notarytool` 完成公证。[Apple 公证流程](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution)
