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

struct MCPConfig: Codable {
    struct OAuth: Codable {
        var issuer = ""
        var clientId = ""
        var redirectUri = ""
        var scopes: [String]?
    }
    var name = ""
    var url: String?
    var readonly = true
    var oauth: OAuth?
}

struct MCPPage: View {
    let api: CloudAPI
    @State private var reloadID = UUID()
    @State private var creating = false
    @State private var editing: MCPServer?
    @State private var action = SettingsAction()
    @State private var disconnect: MCPServer?

    var body: some View {
        CloudPage {
            async let access: MCPAccess = api.get("mcp/management")
            async let servers: [MCPServer]? = api.get("mcp/servers")
            return try await (access, servers ?? [])
        } content: { result in
            List {
                if result.0.canEdit {
                    Button("添加服务", systemImage: "plus.circle") { creating = true }
                } else {
                    Text("云端未开放配置编辑。").foregroundStyle(.secondary)
                }
                if result.1.isEmpty {
                    ContentUnavailableView("暂无 MCP 服务", systemImage: "cable.connector")
                        .listRowBackground(Color.clear)
                }
                ForEach(result.1) { server in
                    section(server, access: result.0)
                }
            }
            .refreshable { reloadID = UUID() }
        }
        .id(reloadID)
        .navigationTitle("MCP 服务")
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
                    MCPEditor(api: api, server: server, config: config, saved: reload)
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
        Section {
            HStack {
                VStack(alignment: .leading, spacing: 6) {
                    Text(server.name).font(.headline)
                    let transport = server.transport == "stdio" ? "云端 stdio" : "HTTP"
                    Text("\(transport) · \(server.readonly ? "只读" : "可写")")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                Spacer()
                Text(server.status).font(.subheadline)
                    .foregroundStyle(server.state == "running" ? Color.green : Color.secondary)
            }
            .padding(.vertical, 4)
            if let error = server.error, !error.isEmpty { Text(error).font(.footnote).foregroundStyle(.red) }
            ForEach(server.warnings ?? [], id: \.self) { Text($0).font(.footnote).foregroundStyle(.secondary) }
            if let tools = server.tools, !tools.isEmpty {
                DisclosureGroup("工具 · \(tools.count)") {
                    ForEach(tools, id: \.self) { Text($0).font(.system(.footnote, design: .monospaced)) }
                }
            }
            if server.auth == "oauth" && server.state != "running" {
                Link("在云端网页版完成 OAuth 授权", destination: api.connection.endpoint.appending(path: "ui/"))
            }
            HStack(spacing: 18) {
                Button(server.state == "running" ? "重新连接" : "连接") { change(server, "connect") }
                if server.state != "disconnected" {
                    Button("断开") { disconnect = server }
                }
                Spacer()
                if access.canEdit && (!server.managed || access.canEditOperator) {
                    Button("编辑", systemImage: "slider.horizontal.3") { editing = server }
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
    @Environment(\.dismiss) private var dismiss

    private var managed: Bool { server?.managed == true }

    var body: some View {
        Form {
            Section {
                TextField("服务名称", text: $config.name).disabled(server != nil)
                if !managed {
                    TextField("服务地址 · https://…", text: Binding(
                        get: { config.url ?? "" }, set: { config.url = $0 }
                    )).keyboardType(.URL)
                }
                Toggle("只读", isOn: $config.readonly)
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
                        config.oauth = enabled ? MCPConfig.OAuth(
                            redirectUri: api.connection.endpoint.appending(path: "v1/mcp/oauth/callback").absoluteString
                        ) : nil
                    }))
                    if let oauth = Binding($config.oauth) {
                        TextField("签发方地址", text: oauth.issuer).keyboardType(.URL)
                        TextField("客户端 ID", text: oauth.clientId)
                        TextField("回调地址", text: oauth.redirectUri).keyboardType(.URL)
                        TextField("授权范围，用逗号分隔", text: Binding(
                            get: { oauth.wrappedValue.scopes?.joined(separator: ",") ?? "" },
                            set: { value in
                                oauth.wrappedValue.scopes = value.components(separatedBy: ",")
                                    .map { $0.trimmingCharacters(in: .whitespaces) }
                            }
                        ))
                    }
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
            ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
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
                .disabled(config.name.isEmpty || (!managed && (config.url ?? "").isEmpty))
            }
        }
        .settingsAction(action)
    }
}
