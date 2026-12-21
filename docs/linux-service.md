# Linux 无桌面服务

从 Release 下载与主机匹配的 `cloud-harness-linux-amd64.tar.gz` 或 `cloud-harness-linux-arm64.tar.gz`，解压后将可执行文件放在固定路径。以下操作使用运行服务的普通用户，在已登录的 systemd 用户会话中执行。

```sh
install -Dm755 ./cloud-harness "$HOME/.local/bin/cloud-harness"
export PATH="$HOME/.local/bin:$PATH"
mkdir -p "$HOME/projects"
cloud-harness service install --workspace "$HOME/projects"
cloud-harness service status
```

安装命令将当前二进制和工作区的绝对路径写入用户单元，启用并重启服务。省略 `--workspace` 会选用当前目录。更新时替换同一路径的程序，再运行 `cloud-harness service restart`。如需更换路径或工作区，请重新安装。

```sh
cloud-harness service stop
cloud-harness service start
cloud-harness service restart
journalctl --user -u cloud-harness.service -n 50
```

服务跟随 systemd 用户管理器启动。需要开机即运行且退出登录后继续工作时，可由管理员为该用户开启 `loginctl enable-linger "$USER"`。若 systemctl 无法连接总线，请确认通过该用户的正常登录会话执行，并检查 `XDG_RUNTIME_DIR`。

服务用随机本机回环端口运行。默认管理令牌只在进程内生成和使用。命令通过 systemd 的 0700 运行目录内的 Unix 套接字管理实例。模型等配置由服务用户的配置目录和 systemd 用户环境决定，交互式 shell 变量只在当前 shell 生效。

## 连接 Tailscale

先在主机登录 Tailscale，启用 HTTPS 证书，确认服务用户能运行 `tailscale status` 和管理 Serve。首次运行默认关闭远程连接。显式开启后再查询实际状态。

```sh
cloud-harness remote enable --port 8443
cloud-harness remote status
cloud-harness devices issue --name 手机 --scope client
```

`autostart` 表示启动偏好已保存，`enabled` 表示远程监听器已就绪。将 `address` 返回的 HTTPS 地址和签发时一次性输出的 `token` 填入已加入同一 tailnet 的客户端。请直接在私密终端签发，避免录屏、日志或重定向到文件。

配置目录中的 `tailscale-*.port` 仅记录 HTTPS 端口，按工作区、数据库与桌面模式区分。服务通过前台 Tailscale Serve 转发到专用回环监听器。开机时网络尚未就绪会自动重试，重试间隔逐步延长至 64 秒。运行时每 15 秒检查登录、域名及转发目标，短暂故障会再次确认。进程退出时关闭映射，再次启动时读取已保存的端口。旧式临时配对令牌随进程结束失效。每台客户端应使用独立设备令牌。

```sh
cloud-harness devices list
cloud-harness devices revoke DEVICE_ID
cloud-harness remote disable
```

`remote disable` 关闭当前 Tailscale 连接并移除自启动选择。若正在使用手动配置的反向代理，请先通过原设置入口关闭反向代理。

## Bot 与设备

```sh
cloud-harness bot enable
cloud-harness bot status
cloud-harness bot configure --main-id SERVICE_ID --auto-fetch-mb 10
cloud-harness bot configure --main-id="" --auto-fetch-mb 25
cloud-harness bot disable
```

`--main-id` 使用默认 Bot 的稳定服务 ID，空字符串清除选择。只传一个选项时仅更新该项。普通成品默认自动回传至发起任务的 Bot，超过 25 MB 的成品可点文件卡取回。`--auto-fetch-mb` 支持 1 到 1024 MB。

在执行机上为发起任务的 Bot 签发 `dispatch` 凭据，并为使用审批功能的客户端单独签发 `approve` 凭据。执行机可以关闭本机 Bot，继续接收委派。

```sh
cloud-harness devices issue --name LinuxBot --scope dispatch
cloud-harness devices issue --name PhoneApproval --scope approve
```

在主 Bot 的设备设置中添加执行机的 HTTPS 地址、派单凭据和目标工作区。首次在对话中审批时输入执行机签发的审批凭据。每张审批卡只对应当前操作，过期后刷新再决定。切换主 Bot 后，已有任务和文件仍在发起任务的对话中。

## 手动运行与 macOS

Linux 和 macOS 的独立 `serve` 进程也可使用上述管理命令。为服务及 CLI 在各自环境中提供相同的 `CLOUD_HARNESS_HTTP_TOKEN`，通过 `--addr` 指定本机管理端口，例如 `cloud-harness bot status --addr 127.0.0.1:19421`。管理命令仅连接回环地址，拒绝重定向。显式指定地址会跳过用户服务套接字。

macOS 桌面端手动开启 Tailscale 后，本次运行期间会检查连接并自动重连。切换工作区或关闭窗口后，已打开项目的服务仍在运行。手动关闭远程访问会取消重连，退出应用会停止本机项目服务。反向代理按原有方式手动管理。

## 移除服务

```sh
cloud-harness remote disable
systemctl --user disable --now cloud-harness.service
rm "${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/cloud-harness.service"
systemctl --user daemon-reload
```
