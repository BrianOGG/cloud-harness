import AppKit
import SwiftUI

struct HostsPane: View {
    let store: WorkspaceStore
    @State private var editing: ConnectionEditor.Kind?
    @State private var removing: ServiceHost?
    @State private var reconnect = false
    @State private var busy = false
    @State private var error: String?
    @State private var limit = ""
    private var app: DesktopApp? { NSApp.delegate as? DesktopApp }

    var body: some View {
        SettingsPage {
            if busy { ProgressView().controlSize(.small) }
            SettingsHeaderButton("重新检测", systemImage: "arrow.clockwise") {
                perform { await refresh() }
            }
        } content: {
            if let error { SettingsBanner(kind: .error, text: error) }
            connections
            Divider()
            mainBot
            if let issue = store.botIssue { SettingsBanner(kind: .error, text: issue) }
            if let settings = store.botSettings {
                bot(settings)
                if settings.enabled {
                    Divider()
                    peers(settings)
                }
            }
            if store.api.local {
                Divider()
                DeviceTokens(api: store.api)
            }
        }
        .disabled(busy)
        .task { await refresh() }
        .sheet(item: $editing, onDismiss: {
            guard reconnect else { return }
            reconnect = false
            app?.present(store.host, bot: store.isBot, settingsPane: NativeSettings.hosts)
        }) { kind in
            ConnectionEditor(kind: kind, hosts: store.hosts, api: store.api) { paired in
                reconnect = paired?.id == store.host.id
                editing = nil
                if !reconnect { perform { await refresh() } }
            }
        }
        .deleteConfirmation({ "移除“" + $0.label + "”的连接？" },
                            message: "将清除此连接的本地令牌与草稿。远程任务会继续运行。", item: $removing) { host in
            perform { try app?.forget(host) }
        }
    }

    private var connections: some View {
        SettingsCard {
            HStack {
                SettingsSectionTitle("开发主机")
                Spacer()
                Button("添加主机…", systemImage: "plus") { editing = .client }
            }
            ForEach(store.hosts.known) { host in
                HStack {
                    Image(systemName: host.remote == nil ? "desktopcomputer" : "server.rack")
                    VStack(alignment: .leading) {
                        Text(host.label).lineLimit(1)
                        Text(host.id).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                            .truncationMode(.middle).textSelection(.enabled)
                    }
                    Spacer()
                    if store.host.id == host.id {
                        Text("当前").foregroundStyle(.secondary)
                    } else {
                        Button("切换") { app?.present(host) }
                    }
                    if host.remote != nil {
                        Button("移除", role: .destructive) { removing = host }
                    }
                }
            }
        }
    }

    private var mainBot: some View {
        SettingsCard {
            SettingsSectionTitle("日常助手", detail: "主 Bot 独立于开发主机。切换主 Bot 后，仍可从助手侧栏查看其他主机的历史话题。")
            LabeledContent("主 Bot") {
                Menu(store.hosts.main?.label ?? "未连接") {
                    ForEach(store.hosts.known) { host in
                        if let id = host.botID {
                            Button(host.label) {
                                perform {
                                    let failed = try await store.hosts.chooseMain(id, active: store.host, api: store.api)
                                    if !failed.isEmpty { error = "已保存到本机。同步失败的主机：" + failed.joined(separator: "、") }
                                }
                            }
                        }
                    }
                }
                .frame(maxWidth: 280)
            }
        }
    }

    private func bot(_ settings: BotSettings) -> some View {
        SettingsCard {
            Toggle("在“" + store.host.label + "”启用 Bot", isOn: Binding(
                get: { settings.enabled }, set: { patch(["enabled": $0]) }
            )).toggleStyle(.switch)
            Text("服务 ID · " + settings.id).font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
            if settings.enabled {
                LabeledContent("自动接收文件上限") {
                    TextField("大小", text: $limit).frame(width: 80)
                    Text("MB")
                    Button("保存") {
                        if let value = Int(limit) { patch(["auto_fetch_mb": value]) }
                    }.disabled(!(1...1024).contains(Int(limit) ?? 0) || Int(limit) == settings.autoFetchMB)
                }
                Button("打开此 Bot") { app?.showAssistant(from: store, host: store.host) }
            }
        }
    }

    private func peers(_ settings: BotSettings) -> some View {
        SettingsCard {
            HStack {
                SettingsSectionTitle("执行主机", detail: "允许当前 Bot 把任务派发到这些主机。")
                Spacer()
                Button("关联主机…", systemImage: "plus") { editing = .dispatch }
            }
            ForEach(settings.peers ?? []) { peer in
                HStack {
                    VStack(alignment: .leading) {
                        Text(peer.name)
                        Text([peer.url, peer.workspace, peer.capabilities].filter { !$0.isEmpty }.joined(separator: " · "))
                            .font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
                    }
                    Spacer()
                    Button("解除关联", role: .destructive) {
                        perform {
                            try await store.api.run("DELETE", "/v1/bot/peers/" + APIClient.escape(peer.id))
                            await refresh()
                        }
                    }
                }
            }
        }
    }

    private func refresh() async {
        await store.refreshBot()
        if let value = store.botSettings?.autoFetchMB { limit = String(value) }
    }

    private func patch(_ changes: [String: Any]) {
        perform {
            try await store.api.run("PATCH", "/v1/bot", json: changes)
            await refresh()
            if store.isBot, store.botReady, store.sessions.isEmpty { await store.start() }
        }
    }

    private func perform(_ work: @escaping @MainActor () async throws -> Void) {
        guard !busy else { return }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do { try await work() }
            catch { self.error = WorkspaceStore.hostError(error) }
        }
    }
}

struct ConnectionEditor: View {
    enum Kind: String, Identifiable {
        case client, dispatch
        var id: String { rawValue }
    }
    let kind: Kind
    let hosts: Hosts
    let api: APIClient?
    let done: (ServiceHost?) -> Void
    var cancel: (() -> Void)? = nil
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var address = ""
    @State private var token = ""
    @State private var workspace = ""
    @State private var capabilities = ""
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(kind == .client ? "添加开发主机" : "关联执行主机").font(.title2.weight(.medium))
            Form {
                TextField("名称", text: $name)
                TextField("服务地址", text: $address, prompt: Text("https://host.example.com"))
                SecureField(kind == .client ? "客户端令牌" : "派发令牌", text: $token)
                if kind == .dispatch {
                    TextField("工作区", text: $workspace)
                    TextField("能力描述", text: $capabilities)
                }
            }
            Text(kind == .client ? "从目标主机生成客户端令牌。此 Mac 将使用钥匙串保存连接。" : "请输入目标主机专用的派发令牌。审批令牌只在确认任务时使用。")
                .foregroundStyle(.secondary).font(.callout).fixedSize(horizontal: false, vertical: true)
            if let error { SettingsBanner(kind: .error, text: error) }
            HStack {
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                Button("取消") { if let cancel { cancel() } else { dismiss() } }.keyboardShortcut(.cancelAction)
                Button("连接") { Task { await connect() } }.keyboardShortcut(.defaultAction)
                    .disabled(address.isEmpty || token.isEmpty || name.isEmpty)
            }
        }
        .padding(24).frame(width: 460).disabled(busy).interactiveDismissDisabled(busy)
    }

    private func connect() async {
        busy = true
        defer { busy = false }
        do {
            let paired: ServiceHost?
            if kind == .dispatch, let api {
                let url = try ServiceHost.origin(address)
                try await api.run("POST", "/v1/bot/peers", json: [
                    "name": name, "url": url.absoluteString, "token": try APIClient.checkedToken(token),
                    "workspace": workspace, "capabilities": capabilities
                ])
                paired = nil
            } else {
                paired = try await hosts.pair(name: name, url: address, token: token)
            }
            token = ""
            done(paired)
        } catch {
            let secret = token.trimmingCharacters(in: .whitespacesAndNewlines)
            self.error = WorkspaceStore.hostError(error).replacingOccurrences(of: secret, with: "•••")
        }
    }
}
