# Cloud Harness for iPhone

这套独立的 SwiftUI 客户端支持 iOS 17 及以上。Linux 服务运行 Agent、调用模型和工具，并保存工作区、对话与任务进度。iPhone 负责发送请求、显示回复和处理需要用户决定的事项。

## 连接与运行

1. 在云端启动 Cloud Harness，配置模型和 HTTP 令牌。用手机可访问的 HTTPS 地址提供服务。反向代理需要转发 Authorization、允许长连接并关闭事件流缓冲。详见 [HTTP API](../docs/api.md)。
2. 用 Xcode 16 或更新版本打开 [CloudChat.xcodeproj](CloudChat.xcodeproj)，选中 CloudChat 和一台 iPhone 模拟器运行。安装到真机时，在 Signing & Capabilities 选择自己的 Team 并使用可用的 Bundle Identifier。
3. 首次启动时填写服务根地址，例如 `https://harness.example.com`，以及 Cloud Harness HTTP 令牌。应用自动追加 `/v1` 路径，使用会话列表接口验证连接。令牌和地址保存在本机钥匙串。
4. 点左上角打开对话列表。在列表底部点服务地址可断开并移除本机凭据，再连接其他服务。断开连接后，云端任务继续运行。

## Linux 功能在手机上的安排

| 场景 | 首版入口与行为 |
| --- | --- |
| 发起任务 | 默认进入空白对话。点标题选择云端模型，点文件夹选择默认、最近或允许的根工作区。发送首条消息时创建会话。 |
| 继续工作 | 左上角按标题或工作区搜索，查看归档、运行中和待处理的对话。右上角开启新对话。 |
| 查看进度 | 流式输出、轻量 Markdown、表格、引语与代码复制。前台空闲对话每 10 秒同步一次，下拉刷新或回到前台时立即同步。点停止后，云端确认取消时显示“已停止”。 |
| 人工介入 | 在原对话回答追问，核对工具参数、工作区与警告后批准或拒绝。预算和状态核对等待交由 Linux 端处理。 |
| 连接中断 | 重连后以服务端事件和已保存消息为准。写入结果不确定时，先刷新确认云端状态再决定是否重发。 |

## 后续规划

- **第二版** 优先支持图片与文件输入、按文件查看代码差异、任务完成和审批提醒。通知需要云端接入 APNs，并支持按设备撤销和按会话静音。
- **第三版** 按手机使用频率补充任务中心、预算和用量、项目记忆管理。运行详情以按需展开的摘要为主。
- **Linux 端保留** 终端、浏览器控制、端口预览、模型服务与 MCP 管理。对话会沿用云端保存的审批模式与计划模式。

## 验证

在本目录运行以下命令，将设备 ID 换成 `xcrun simctl list devices available` 中的 iPhone UUID。

```sh
xcodebuild test -project CloudChat.xcodeproj -scheme CloudChat \
  -destination "platform=iOS Simulator,id=$IOS_SIMULATOR_ID"
```

单元测试覆盖服务地址与请求、事件流重置、增量消息合并、工作区选择、取消状态、代码块、表格和引语。保留 Xcode 默认的模拟器签名，确保钥匙串可用。Debug 模拟器另支持 `http://127.0.0.1:19421`，可配合仓库的演示模型和单独启动的 Go 服务验证审批与追问。真机和 Release 构建使用 HTTPS。
