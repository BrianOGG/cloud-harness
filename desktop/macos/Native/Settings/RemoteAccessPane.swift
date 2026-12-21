import AppKit
import SwiftUI

struct RemoteAccessPane: View {
    let store: WorkspaceStore
    private let endpoint = "/v1/settings/remote"

    private struct Status: Decodable {
        let enabled: Bool
        let mode: String?
        let port: Int?
        let address: String?
        let tailscale: String?
        let message: String?
        var token: String?
    }

    @State private var status: Status?
    @State private var mode = "tailscale"
    @State private var port = "8443"
    @State private var address = ""
    @State private var visibleToken: String?
    @State private var busy = false
    @State private var error: String?
    @State private var notice: String?
    @State private var confirmReset = false
    private var proxy: Bool { mode == "proxy" }

    var body: some View {
        SettingsPage {
            if busy { ProgressView().controlSize(.small) }
            SettingsHeaderButton("重新检测", systemImage: "arrow.clockwise") {
                Task { await perform("status") }
            }.disabled(busy)
        } content: {
            if let error { SettingsBanner(kind: .error, text: error) }
            if let notice { SettingsBanner(kind: .notice, text: notice) }
            if let status {
                if let message = status.message { SettingsBanner(kind: .error, text: message) }
                if status.enabled {
                    connected(status)
                } else {
                    setup(status)
                }
            }
        }
        .task { await perform("status") }
        .onDisappear { visibleToken = nil }
        .task(id: visibleToken != nil) {
            guard visibleToken != nil else { return }
            try? await Task.sleep(for: .seconds(30))
            if !Task.isCancelled { visibleToken = nil }
        }
        .alert("重置远程令牌？", isPresented: $confirmReset) {
            Button("取消", role: .cancel) {}
            Button("重置", role: .destructive) { Task { await perform("rotate") } }
        } message: {
            Text("使用此 HTTP 令牌的设备需要填写新令牌。")
        }
    }

    private func setup(_ status: Status) -> some View {
        SettingsCard {
            SettingsSectionTitle("连接其他设备", detail: "持有令牌的设备可操作当前工作区。切换工作区后继续运行，退出应用时关闭。")
            Picker("连接方式", selection: $mode) {
                Text("Tailscale").tag("tailscale")
                Text("反向代理").tag("proxy")
            }
            .pickerStyle(.segmented)
            .labelsHidden()
            .frame(maxWidth: 320)
            .onChange(of: mode) {
                port = proxy ? "19422" : "8443"
                error = nil
            }
            Divider()
            if proxy {
                LabeledContent("外部 HTTPS 地址") {
                    TextField("https://chat.example.com", text: $address)
                        .frame(maxWidth: 340)
                }
            } else {
                HStack {
                    switch status.tailscale {
                    case "ready":
                        Label("Tailscale 已连接", systemImage: "checkmark.circle.fill").foregroundStyle(.green)
                    case "offline":
                        Label("请启动并登录 Tailscale", systemImage: "network.slash")
                    default:
                        Label("未找到 Tailscale", systemImage: "network.slash")
                        Spacer()
                        Link("安装 Tailscale", destination: URL(string: "https://tailscale.com/download/mac")!)
                    }
                }
            }
            LabeledContent(proxy ? "本机转发端口" : "HTTPS 端口") {
                TextField("端口", text: $port).monospacedDigit().frame(width: 88)
            }
            if proxy {
                Text(verbatim: "将已有 HTTPS 反向代理指向 http://127.0.0.1:\(port)，保留 Authorization 请求头。")
                    .foregroundStyle(.secondary).textSelection(.enabled)
            }
            HStack {
                Spacer()
                Button("开启远程连接") { Task { await perform("start") } }
                    .buttonStyle(.borderedProminent)
                    .disabled(UInt16(port) == nil || UInt16(port) == 0 ||
                              (proxy ? address.isEmpty : status.tailscale != "ready"))
            }
        }.disabled(busy)
    }

    private func connected(_ status: Status) -> some View {
        SettingsCard {
            HStack {
                Image(systemName: "checkmark.shield.fill").font(.title2).foregroundStyle(.green)
                SettingsSectionTitle("已开启远程连接", detail: (proxy ? "反向代理 · 127.0.0.1:" : "Tailscale · HTTPS ") + port)
                Spacer()
                Button("关闭连接") { Task { await perform("stop") } }
            }
            Divider()
            Text(proxy ? "在客户端填写服务地址和专属令牌。" : "设备加入同一 Tailscale 网络后，在客户端填写服务地址和专属令牌。")
                .foregroundStyle(.secondary)
            Button("为设备生成独立令牌…") { store.showSettings(pane: NativeSettings.hosts) }
                .buttonStyle(.link)
            if let url = status.address {
                HStack {
                    Text("服务地址").frame(width: 76, alignment: .leading)
                    Text(url).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                    Spacer()
                    Button("复制地址") { copy(url, label: "地址") }
                }
            }
            HStack {
                Text("HTTP 令牌").frame(width: 76, alignment: .leading)
                Text(visibleToken ?? "••••••••••••")
                    .font(.system(.body, design: .monospaced))
                    .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                Spacer()
                Button(visibleToken == nil ? "显示" : "隐藏") {
                    if visibleToken == nil { Task { await perform("token", reveal: true) } }
                    else { visibleToken = nil }
                }.buttonStyle(.link)
                Button("复制令牌") { Task { await perform("token") } }
            }
            Divider()
            Button("重置令牌") { confirmReset = true }.buttonStyle(.link)
        }.disabled(busy)
    }

    private func copy(_ value: String, label: String) {
        let clipboard = NSPasteboard.general
        clipboard.clearContents()
        if clipboard.setString(value, forType: .string) {
            notice = label + "已复制"
        } else {
            error = "无法写入剪贴板，请手动复制。"
        }
    }

    private func perform(_ action: String, reveal: Bool = false) async {
        guard !busy else { return }
        busy = true
        error = nil
        notice = nil
        visibleToken = nil
        defer { busy = false }
        do {
            var next: Status
            if action == "status" {
                next = try await store.api.get(endpoint)
            } else {
                var body: [String: Any] = ["action": action]
                if action == "start" {
                    body["mode"] = mode
                    body["port"] = Int(port) ?? 0
                    if proxy { body["address"] = address }
                }
                next = try await store.api.post(endpoint, body)
            }
            let token = next.token
            next.token = nil
            status = next
            if next.enabled, let selected = next.mode, let number = next.port {
                mode = selected
                port = String(number)
                if selected == "proxy" { address = next.address ?? "" }
            }
            if action == "token", let token {
                if reveal { visibleToken = token }
                else if copyConnectionToken(token) { notice = "令牌已复制" }
                else { error = "无法写入剪贴板，请重试。" }
            }
            if action == "rotate" { notice = "令牌已重置，请重新复制" }
        } catch {
            if !isCancellation(error) { self.error = settingsErrorText(error) }
        }
    }
}
