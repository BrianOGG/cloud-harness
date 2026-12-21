import SwiftUI

struct MCPAccess: Decodable {
    let canEdit, canEditOperator: Bool
}

struct MCPServer: Decodable, Identifiable {
    let name, transport, auth, state: String
    let readonly: Bool
    let tools, warnings: [String]?
    let error: String?
    var id: String { name }
    var path: String { "mcp/servers/\(name)" }
    var managed: Bool { transport == "stdio" || auth == "token_env" }

    var status: String {
        ["running": "已连接", "disconnected": "已断开", "failed": "连接失败",
         "auth_required": "需要授权"][state] ?? state
    }
}

struct MCPConfig: Codable, Equatable {
    struct OAuth: Codable, Equatable {
        var issuer = ""
        var clientId = ""
        var redirectUri = ""
        var scopes: [String]?
    }
    var name = ""
    var url: String?
    var readonly = true
    var oauth: OAuth?

    var validationError: String? {
        func validURL(_ value: String) -> Bool {
            guard let address = URL(string: value), let scheme = address.scheme?.lowercased(),
                  let host = address.host(), !host.isEmpty else { return false }
            return scheme == "https" || scheme == "http"
        }
        guard name.range(of: #"^[A-Za-z0-9_-]{1,64}$"#, options: .regularExpression) != nil else {
            return "名称限 1 至 64 个字母、数字、下划线或短横线。"
        }
        guard validURL(url ?? "") else { return "请填写完整的服务地址。" }
        guard let oauth else { return nil }
        guard validURL(oauth.issuer) else { return "请填写完整的授权服务器地址。" }
        guard !oauth.clientId.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return "请填写客户端 ID。" }
        guard validURL(oauth.redirectUri) else { return "请填写完整的回调地址。" }
        return nil
    }
}

struct MCPPage: View {
    let api: CloudAPI
    @State private var reloadID = UUID()
    @State private var creating = false
    @State private var editing: MCPServer?
    @State private var action = SettingsAction()
    @State private var disconnect: MCPServer?
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        CloudPage {
            async let access: MCPAccess = api.get("mcp/management")
            async let servers: [MCPServer]? = api.get("mcp/servers")
            return try await (access, servers ?? [])
        } content: { result in
            List {
                if !result.0.canEdit {
                    Label("云端未开放配置编辑。", systemImage: "lock")
                        .font(.footnote).foregroundStyle(.secondary).listRowBackground(Color.clear)
                }
                if result.1.isEmpty {
                    EmptySettings(symbol: "powerplug", title: "暂无 MCP 服务",
                                  button: result.0.canEdit ? "添加服务" : nil) { creating = true }
                }
                ForEach(result.1) { server in
                    section(server, access: result.0)
                }
            }
            .refreshable { reloadID = UUID() }
            .toolbar {
                if result.0.canEdit && !result.1.isEmpty {
                    Button("添加服务", systemImage: "plus") { creating = true }
                }
            }
        }
        .id(reloadID)
        .navigationTitle("MCP 服务")
        .navigationBarTitleDisplayMode(.inline)
        .settingsAction(action)
        .confirmationDialog("断开后云端将清除这项服务的连接凭据。", isPresented: Binding(
            get: { disconnect != nil }, set: { if !$0 { disconnect = nil } }
        ), titleVisibility: .visible, presenting: disconnect) { server in
            Button("断开 \(server.name)", role: .destructive) { change(server, "disconnect") }
        }
        .sheet(isPresented: $creating) {
            NavigationStack {
                MCPEditor(api: api, server: nil, config: MCPConfig(), saved: reload)
            }
        }
        .sheet(item: $editing) { server in
            NavigationStack {
                CloudPage {
                    let config: MCPConfig = try await api.get(server.path)
                    return config
                } content: { config in
                    MCPEditor(api: api, server: server, config: config, saved: reload, original: config)
                }
            }
        }
    }

    private func reload() {
        creating = false
        editing = nil
        reloadID = UUID()
    }

    private func change(_ server: MCPServer, _ command: String) {
        action.run {
            do {
                try await api.action("POST", "\(server.path)/\(command)")
            } catch {
                reload()
                throw error
            }
            reload()
        }
    }

    private func section(_ server: MCPServer, access: MCPAccess) -> some View {
        let large = typeSize.isAccessibilitySize
        let layout = large ? AnyLayout(VStackLayout(alignment: .leading, spacing: 8))
                           : AnyLayout(HStackLayout(spacing: 14))
        return Section {
            layout {
                VStack(alignment: .leading, spacing: 6) {
                    Text(server.name).font(.headline)
                    let transport = server.transport == "stdio" ? "云端 stdio" : "HTTP"
                    Text("\(transport) · \(server.readonly ? "只读" : "可写")")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                if !large { Spacer(minLength: 0) }
                let connected = server.state == "running"
                let failed = server.state == "failed"
                Label(server.status, systemImage: connected ? "checkmark.circle" : failed ? "exclamationmark.circle" : "circle.dashed")
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(failed ? Color.red : .secondary)
            }
            .padding(.vertical, 4)
            if let error = server.error, !error.isEmpty { Text(error).font(.footnote).foregroundStyle(.red) }
            ForEach(server.warnings ?? [], id: \.self) { Text($0).font(.footnote).foregroundStyle(.secondary) }
            if server.state == "running" && server.tools?.isEmpty != false {
                Text("当前服务未提供工具").font(.footnote).foregroundStyle(.secondary)
            } else if let tools = server.tools, !tools.isEmpty {
                DisclosureGroup("工具 · \(tools.count)") {
                    ForEach(tools, id: \.self) { Text($0).font(.footnote.monospaced()).textSelection(.enabled) }
                }
            }
            if server.auth == "oauth" && server.state != "running" {
                Link("在云端网页版完成 OAuth 授权", destination: api.connection.endpoint.appending(path: "ui/"))
            }
            layout {
                Button { change(server, "connect") } label: {
                    Text(server.state == "running" ? "重新连接" : "连接").frame(minWidth: 44, minHeight: 44)
                }
                .tint(.cloudBlue)
                if server.state != "disconnected" {
                    Button(role: .destructive) { disconnect = server } label: {
                        Text("断开").frame(minWidth: 44, minHeight: 44)
                    }
                }
                if !large { Spacer(minLength: 0) }
                if access.canEdit && (!server.managed || access.canEditOperator) {
                    Button { editing = server } label: {
                        Label("编辑", systemImage: "slider.horizontal.3").frame(minHeight: 44)
                    }
                }
            }
            .buttonStyle(.borderless)
            .frame(minHeight: 40)
        }
    }
}

private struct MCPEditor: View {
    let api: CloudAPI
    let server: MCPServer?
    @State var config: MCPConfig
    let saved: () -> Void
    @State private var action = SettingsAction()
    @State private var confirm = false
    @State private var oauthDraft: MCPConfig.OAuth?
    var original = MCPConfig()
    private var dirty: Bool { config != original }

    private var managed: Bool { server?.managed == true }

    var body: some View {
        Form {
            Section {
                if let server {
                    LabeledContent("名称", value: server.name)
                } else {
                    LabeledContent("名称") {
                        TextField("服务名称", text: $config.name).multilineTextAlignment(.trailing)
                    }
                }
                if !managed {
                    field("服务地址", value: Binding(
                        get: { config.url ?? "" }, set: { config.url = $0 }
                    ), address: true)
                }
                Toggle("只读", isOn: $config.readonly).tint(.cloudBlue)
                if config.readonly { Text("只读工具仍按审批策略执行").font(.footnote).foregroundStyle(.secondary) }
            } footer: {
                if managed {
                    Text("云端配置管理的服务可在这里调整只读权限。")
                } else if server != nil {
                    Text("保存后需要重新连接服务。")
                }
            }
            if !managed {
                Section("授权") {
                    Toggle("OAuth", isOn: Binding(get: { config.oauth != nil }, set: { enabled in
                        if enabled {
                            config.oauth = oauthDraft ?? MCPConfig.OAuth(
                                redirectUri: api.connection.endpoint.appending(path: "v1/mcp/oauth/callback").absoluteString
                            )
                        } else {
                            oauthDraft = config.oauth
                            config.oauth = nil
                        }
                    }))
                    .tint(.cloudBlue)
                    if let oauth = Binding($config.oauth) {
                        field("授权服务器地址", value: oauth.issuer, address: true)
                        field("客户端 ID", value: oauth.clientId)
                        field("回调地址", value: oauth.redirectUri, address: true)
                        field("授权范围（可选，逗号分隔）", value: Binding(
                            get: { oauth.wrappedValue.scopes?.joined(separator: ",") ?? "" },
                            set: { value in
                                oauth.wrappedValue.scopes = value.components(separatedBy: CharacterSet(charactersIn: ",，"))
                                    .map { $0.trimmingCharacters(in: .whitespaces) }
                            }
                        ))
                    }
                }
                if dirty, let problem = config.validationError {
                    Label(problem, systemImage: "info.circle")
                        .font(.footnote).foregroundStyle(.secondary).listRowBackground(Color.clear)
                }
            }
            if let server {
                Button("删除服务", role: .destructive) { confirm = true }
                    .confirmationDialog("断开并从云端删除「\(server.name)」？", isPresented: $confirm,
                                        titleVisibility: .visible) {
                        Button("删除服务", role: .destructive) {
                            action.run {
                                try await api.action("DELETE", server.path)
                                saved()
                            }
                        }
                    }
            }
        }
        .autocorrectionDisabled()
        .textInputAutocapitalization(.never)
        .navigationTitle(server == nil ? "添加 MCP 服务" : "编辑 MCP 服务")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { CancelEdit(dirty: dirty) }
            ToolbarItem(placement: .confirmationAction) {
                Button("保存") {
                    action.run {
                        var body = config
                        body.oauth?.scopes?.removeAll { $0.isEmpty }
                        _ = try await api.write(server == nil ? "POST" : "PUT", server?.path ?? "mcp/servers",
                                                body: body)
                        saved()
                    }
                }
                .disabled(!dirty || (!managed && config.validationError != nil))
            }
        }
        .settingsAction(action)
        .interactiveDismissDisabled(dirty || action.busy)
        .scrollDismissesKeyboard(.interactively)
    }

    private func field(_ title: String, value: Binding<String>, address: Bool = false) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.footnote).foregroundStyle(.secondary)
            TextField(address ? "https://…" : title, text: value, axis: .vertical)
                .accessibilityLabel(title)
                .lineLimit(1...4).keyboardType(address ? .URL : .default)
        }
    }
}
