import SwiftUI

struct BotSettings: View {
    let host: UUID
    @Environment(HostLibrary.self) private var library
    @Environment(ChatWindow.self) private var window
    @State private var action = SettingsAction()
    @State private var linking = false
    @State private var removing: BotConfig.Peer?
    @State private var limit = ""

    var body: some View {
        Form {
            Section {
                ForEach(library.list.hosts) { item in
                    Button {
                        action.run { try await library.makeMain(item.id, via: window.host) }
                    } label: {
                        HStack {
                            VStack(alignment: .leading, spacing: 4) {
                                Text(item.label)
                                Text(item.connection.endpoint.absoluteString)
                                    .font(.caption).foregroundStyle(.secondary)
                                if let failure = library.failures[item.id] {
                                    Text(failure).font(.footnote).foregroundStyle(.secondary)
                                } else if library.configs[item.id]?.enabled == false {
                                    Text("未启用").font(.caption.weight(.medium))
                                        .padding(.horizontal, 8).padding(.vertical, 3)
                                        .background(Color.cloudSurface, in: Capsule())
                                }
                            }
                            Spacer()
                            if item.serviceID != nil && item.serviceID == library.list.mainID {
                                Image(systemName: "checkmark").foregroundStyle(Color.cloudBlue)
                                    .accessibilityLabel("当前主助手")
                            }
                        }
                        .multilineTextAlignment(.leading)
                    }
                    .buttonStyle(CloudPress())
                    .disabled(library.configs[item.id]?.enabled != true || library.failures[item.id] != nil || library.syncing)
                }
                if let id = library.list.mainID, library.list.paired(id) == nil {
                    Text("尚未连接主助手，请添加对应主机或重新选择。").font(.footnote)
                }
                if let failure = library.syncFailure {
                    Text(failure).font(.footnote).foregroundStyle(.secondary)
                }
            } header: { Text("主助手") } footer: {
                Text("切换开发主机后，日常对话仍使用主助手。每台主机的历史话题单独保留。")
            }
            if let current = library.host(host) {
                if let failure = library.failures[host] {
                    Section(current.label) {
                        RetryNotice(message: failure) { Task { await reload() } }
                    }
                } else if let config = library.configs[host] {
                    Section {
                        Toggle("启用助手", isOn: Binding(get: { config.enabled }, set: { enabled in
                            action.run { try await library.update(host, BotPatch(enabled: enabled)) }
                        })).tint(.cloudBlue)
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                Text("服务 ID")
                                Spacer()
                                CopyControl(label: "复制服务 ID", value: config.id)
                            }
                            Text(config.id).font(.footnote.monospaced())
                                .foregroundStyle(.secondary).textSelection(.enabled)
                        }
                        HStack {
                            Text("自动取件上限")
                            Spacer()
                            TextField("MB", text: $limit)
                                .keyboardType(.numberPad).multilineTextAlignment(.trailing)
                                .frame(maxWidth: 95)
                            Text("MB").foregroundStyle(.secondary)
                        }
                        if limit != String(config.autoFetchMb) {
                            Button("保存上限") {
                                guard let value = Int(limit), (1...1024).contains(value) else { return }
                                action.run {
                                    try await library.update(host, BotPatch(autoFetchMb: value))
                                    limit = String(library.configs[host]?.autoFetchMb ?? value)
                                }
                            }
                            .disabled(!(1...1024).contains(Int(limit) ?? 0))
                        }
                    } header: { Text(current.label) } footer: {
                        Text("上限为 1 到 1024 MB。更大的文件可在消息里手动获取。")
                    }
                    .onChange(of: config.autoFetchMb, initial: true) { _, value in limit = String(value) }
                    Section("执行主机") {
                        ForEach(config.peers ?? []) { peer in
                            HStack {
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(peer.name)
                                    Text(peer.url).font(.caption).foregroundStyle(.secondary)
                                    if let path = peer.workspace, !path.isEmpty { Text(path).font(.caption) }
                                    if let caps = peer.capabilities, !caps.isEmpty { Text(caps).font(.caption) }
                                }
                                Spacer()
                                Button("移除", systemImage: "trash", role: .destructive) { removing = peer }
                                    .labelStyle(.iconOnly).buttonStyle(.borderless)
                                    .frame(minWidth: 44, minHeight: 44)
                            }
                        }
                        Button("连接执行主机", systemImage: "plus") { linking = true }
                    }
                    .sheet(isPresented: $linking) { LinkPeer(host: current) }
                    .confirmationDialog("移除执行主机？", isPresented: Binding(
                        get: { removing != nil }, set: { _ in removing = nil }), presenting: removing
                    ) { peer in
                        Button("移除 \(peer.name)", role: .destructive) {
                            action.run {
                                try await current.api.action("DELETE", "bot/peers/\(CloudAPI.component(peer.id))")
                                await library.refresh(host)
                            }
                        }
                    }
                } else {
                    CloudLoading(title: "正在连接助手…")
                }
            }
        }
        .navigationTitle("日常助手")
        .navigationBarTitleDisplayMode(.inline)
        .task { await reload() }
        .refreshable { await reload() }
        .settingsAction(action)
    }

    private func reload() async {
        await withTaskGroup(of: Void.self) { group in
            for item in library.list.hosts {
                group.addTask { _ = await library.refresh(item.id) }
            }
        }
    }
}

private struct LinkPeer: View {
    let host: Host
    @Environment(HostLibrary.self) private var library
    @Environment(\.dismiss) private var dismiss
    @State private var address = ""
    @State private var name = ""
    @State private var token = ""
    @State private var workspace = ""
    @State private var capabilities = ""
    @State private var action = SettingsAction()

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("名称", text: $name)
                    TextField("HTTPS 服务地址", text: $address).keyboardType(.URL)
                    TextField("工作区", text: $workspace)
                    TextField("能力说明", text: $capabilities)
                    SecureField("调度令牌", text: $token).textContentType(.oneTimeCode)
                } footer: {
                    Text("请在执行主机本地创建 dispatch 令牌。令牌将交给 \(host.connection.endpoint.absoluteString) 调度任务。")
                }
            }
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .navigationTitle("连接执行主机")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("连接") { link() }.disabled(address.isEmpty || token.isEmpty || name.isEmpty)
                }
            }
            .settingsAction(action)
        }
    }

    private func link() {
        action.run {
            let peer = try Connection(address: address, token: token)
            guard !library.list.hosts.contains(where: { $0.connection.token == peer.token }) else {
                throw CloudError("请使用专用调度令牌。")
            }
            guard let config = await library.refresh(host.id), config.id == host.serviceID else {
                throw CloudError("无法确认助手身份，请重新连接。")
            }
            let request = try host.api.request("bot/peers", post: [
                "url": peer.endpoint.absoluteString, "name": name, "token": peer.token,
                "workspace": workspace, "capabilities": capabilities
            ])
            try await host.api.sendPrivate(request)
            token = ""
            await library.refresh(host.id)
            dismiss()
        }
    }
}
