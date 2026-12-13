import AppKit
import Observation
import SwiftUI

struct MCPServerStatus: Decodable, Identifiable, Hashable {
    var name: String
    var transport: String
    var auth: String
    var readonly: Bool
    var state: String
    var tools: [String]?
    var warnings: [String]?
    var error: String?
    var id: String { name }

    /// Local commands and environment tokens belong to operator configuration.
    var isOperator: Bool { transport == "stdio" || auth == "token_env" }
    var stateLabel: String { ["running": "已连接", "failed": "连接失败", "auth_required": "需要授权", "disconnected": "已断开"][state] ?? state }
    var stateTint: Color { state == "running" ? .green : state == "failed" ? .red : state == "auth_required" ? .orange : .secondary }
    var summary: String {
        (transport == "stdio" ? "本地 stdio" : "Streamable HTTP") + " · " + (readonly ? "只读" : "可写")
            + (auth == "oauth" ? " · OAuth" : auth == "token_env" ? " · 环境令牌" : "")
    }
}

struct MCPOAuth: Codable, Hashable {
    var issuer: String
    var clientId: String
    var redirectUri: String
    var scopes: [String]?
}

struct MCPForm: Codable, Hashable {
    var name: String
    var url: String?
    var command: String?
    var args: [String]?
    var readonly: Bool
    var oauth: MCPOAuth?
}

struct MCPManagement: Decodable {
    var canEdit = false
    var canEditOperator = false
    var canEditLocal: Bool?
}

extension APIClient {
    private static func mcp(_ name: String) -> String { "/v1/mcp/servers/" + segment(name) }

    func mcpServerStatuses() async throws -> [MCPServerStatus] { try await fetch("/v1/mcp/servers") }
    func mcpManagement() async throws -> MCPManagement { try await fetch("/v1/mcp/management") }
    func mcpConfiguration(_ name: String) async throws -> MCPForm { try await fetch(Self.mcp(name)) }
    func createMCP(_ form: MCPForm) async throws { try await run("POST", "/v1/mcp/servers", body: form) }
    func editMCP(_ form: MCPForm) async throws { try await run("PUT", Self.mcp(form.name), body: form) }
    func removeMCP(_ name: String) async throws { try await run("DELETE", Self.mcp(name)) }
    func connectMCP(_ name: String) async throws { try await run("POST", Self.mcp(name) + "/connect") }
    func disconnectMCP(_ name: String) async throws { try await run("POST", Self.mcp(name) + "/disconnect") }

    /// One-time launch link for the system browser; the provider returns through `cloudharness://mcp`.
    func authorizeMCP(_ name: String) async throws -> URL {
        struct Launch: Decodable { var url: String }
        let launch: Launch = try await call("POST", Self.mcp(name) + "/authorize", json: ["desktop": true])
        guard let base = request("/").url, let url = URL(string: launch.url, relativeTo: base)?.absoluteURL,
              url.scheme == base.scheme, url.host == base.host, url.port == base.port,
              url.path == "/v1/mcp/oauth/launch" else {
            throw APIError(status: 0, message: "服务返回了无法识别的授权地址。")
        }
        return url
    }
}

@MainActor
@Observable
final class MCPModel {
    let api: APIClient
    var servers: [MCPServerStatus] = []
    var access = MCPManagement()
    var loading = true
    var working = false
    var error: String?
    var listError: String?
    var notice: String?
    var busy: Bool { loading || working }

    init(api: APIClient) { self.api = api }

    func load() async {
        loading = true
        do {
            async let items = api.mcpServerStatuses()
            async let permissions = api.mcpManagement()
            (servers, access) = try await (items, permissions)
            listError = nil
        } catch { if !isCancellation(error) { listError = settingsErrorText(error) } }
        loading = false
    }

    /// Rereads connection states when the app comes back from the browser.
    func refreshQuietly() async {
        guard !busy, let items = try? await api.mcpServerStatuses() else { return }
        servers = items
    }

    func update(_ action: (() async throws -> Void)? = nil) async {
        working = true
        error = nil
        notice = nil
        do { try await action?() } catch { self.error = settingsErrorText(error) }
        await load()
        working = false
    }

    func configuration(_ server: MCPServerStatus) async -> MCPForm? {
        working = true
        error = nil
        notice = nil
        defer { working = false }
        do { return try await api.mcpConfiguration(server.name) } catch { self.error = settingsErrorText(error); return nil }
    }

    func authorize(_ server: MCPServerStatus) async {
        await update {
            let url = try await self.api.authorizeMCP(server.name)
            guard NSWorkspace.shared.open(url) else { throw APIError(status: 0, message: "无法打开系统浏览器。") }
            self.notice = "已在浏览器中打开授权页面，完成后会自动返回。"
        }
    }

    func editable(_ server: MCPServerStatus) -> Bool { access.canEdit && (!server.isOperator || access.canEditOperator) }
}

struct MCPEditorTarget: Identifiable {
    let id = UUID()
    var initial: MCPForm
    var editing: Bool
    var isOperator: Bool
}

struct MCPPane: View {
    @State private var model: MCPModel
    @State private var query = ""
    @State private var editor: MCPEditorTarget?
    @State private var deleting: MCPServerStatus?
    @State private var discovering = false

    init(store: WorkspaceStore) { _model = State(initialValue: MCPModel(api: store.api)) }

    var body: some View {
        SettingsPage(search: model.servers.isEmpty ? nil : $query, prompt: "搜索工具名称", actions: {
            SettingsHeaderButton("刷新状态", systemImage: "arrow.clockwise", help: "刷新状态（⌘R）") { Task { await model.update() } }
                .disabled(model.busy)
                .keyboardShortcut("r")
            if !model.servers.isEmpty || model.listError != nil {
                SettingsHeaderButton("发现 MCP", systemImage: "globe", help: "在 MCP Registry 中发现服务") { discovering = true }
                    .disabled(model.busy)
                SettingsHeaderButton("添加 MCP 服务", systemImage: "plus", help: "添加 MCP 服务") { add() }
                    .disabled(model.busy || !model.access.canEdit)
                    .keyboardShortcut("n", modifiers: [.command, .shift])
            }
        }) {
            if let error = model.error { SettingsBanner(kind: .error, text: error) }
            if let error = model.listError { SettingsBanner(kind: .error, text: error) { Task { await model.update() } } }
            if let notice = model.notice { SettingsBanner(kind: .notice, text: notice) }
            if !model.busy && model.error == nil && model.listError == nil && !model.access.canEdit {
                Text("请从本机回环地址打开，或启用 HTTP 令牌后管理服务。").foregroundStyle(.secondary)
            }
            if model.servers.isEmpty {
                if model.busy {
                    ProgressView("正在读取服务…").frame(maxWidth: .infinity).padding(.vertical, 40)
                } else if model.listError == nil {
                    SettingsEmptyState(
                        title: "暂无 MCP 服务",
                        systemImage: "powerplug",
                        detail: "连接 MCP 服务，让对话可以调用它提供的工具。"
                    ) {
                        Button("添加 MCP 服务") { add() }.buttonStyle(.borderedProminent).disabled(!model.access.canEdit)
                            .keyboardShortcut("n", modifiers: [.command, .shift])
                        Button("发现 MCP") { discovering = true }
                    }
                }
            }
            ForEach(model.servers) { server in
                MCPServerCard(server: server, model: model, query: query, edit: { edit(server) }, delete: { deleting = server })
            }
        }
        .task { await model.load() }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            Task { await model.refreshQuietly() }
        }
        .sheet(item: $editor) { target in
            MCPEditor(target: target, model: model) { editor = nil }
        }
        .sheet(isPresented: $discovering) {
            CatalogBrowser(kind: .mcp, api: model.api, canEdit: model.access.canEdit, close: { discovering = false }, configure: { id, url in
                let name = String((id.split(separator: "/").last.map(String.init) ?? "")
                    .replacingOccurrences(of: "[^A-Za-z0-9_-]", with: "-", options: .regularExpression).prefix(64))
                discovering = false
                // Present the editor after the catalog sheet has gone away.
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.4) {
                    editor = MCPEditorTarget(initial: MCPForm(name: name, url: url, readonly: false), editing: false, isOperator: false)
                }
            }, done: { _ in })
        }
        .deleteConfirmation({ (item: MCPServerStatus) in "删除「\(item.name)」？" }, message: "将断开连接并移除已保存的配置。", item: $deleting) { item in
            Task { await model.update { try await model.api.removeMCP(item.name); model.notice = "已删除服务。" } }
        }
    }

    private func add() {
        model.notice = nil
        model.error = nil
        editor = MCPEditorTarget(initial: MCPForm(name: "", readonly: false), editing: false, isOperator: false)
    }

    private func edit(_ server: MCPServerStatus) {
        Task {
            guard let initial = await model.configuration(server) else { return }
            editor = MCPEditorTarget(initial: initial, editing: true, isOperator: server.isOperator)
        }
    }
}

private struct MCPServerCard: View {
    let server: MCPServerStatus
    let model: MCPModel
    let query: String
    let edit: () -> Void
    let delete: () -> Void
    @State private var expanded = false
    @State private var shown = 50

    var body: some View {
        let text = query.trimmingCharacters(in: .whitespaces).lowercased()
        let tools = server.tools ?? []
        let matches = text.isEmpty ? tools : tools.filter { $0.lowercased().contains(text) }
        let editable = model.editable(server)
        let relocate = editable && model.access.canEditLocal == true && server.transport == "stdio" && server.state == "failed"
        SettingsCard {
            HStack {
                Text(server.name).font(.headline)
                SettingsChip(server.stateLabel, tint: server.stateTint)
                Spacer()
            }
            Text(server.summary).font(.callout).foregroundStyle(.secondary)
            if let error = server.error, !error.isEmpty {
                Text(error).font(.callout).foregroundStyle(.red).textSelection(.enabled)
            }
            ForEach(server.warnings ?? [], id: \.self) { Text($0).font(.callout).foregroundStyle(.secondary) }
            if server.state == "running" && tools.isEmpty { Text("此服务没有提供工具。").font(.callout).foregroundStyle(.secondary) }
            if !tools.isEmpty {
                DisclosureGroup("工具列表（\(text.isEmpty ? "" : "\(matches.count)/")\(tools.count)）", isExpanded: Binding(get: { expanded || !text.isEmpty }, set: { expanded = $0 })) {
                    if matches.isEmpty {
                        Text("没有匹配的工具。").foregroundStyle(.secondary)
                    } else {
                        SettingsFlowLayout(spacing: 6) {
                            ForEach(matches.prefix(shown), id: \.self) { Text($0).font(.caption.monospaced()).padding(.horizontal, 6).padding(.vertical, 2).background(.quaternary, in: RoundedRectangle(cornerRadius: 4)) }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading).padding(.top, 4)
                        if shown < matches.count { Button("显示更多") { shown += 50 }.controlSize(.small) }
                    }
                }
                .font(.callout)
            }
            HStack {
                Button(server.state == "running" ? "重新连接" : "连接") { Task { await model.update { try await model.api.connectMCP(server.name) } } }
                if server.state != "disconnected" {
                    Button("断开") { Task { await model.update { try await model.api.disconnectMCP(server.name) } } }
                }
                if server.auth == "oauth" {
                    Button(server.state == "running" ? "重新授权" : "授权") { Task { await model.authorize(server) } }
                        .help("在系统浏览器中完成授权")
                }
                if relocate { Button("重新选择可执行文件", action: edit).buttonStyle(.borderedProminent) }
                else { Button("编辑配置", action: edit).disabled(!editable) }
                Spacer()
                Button("删除", role: .destructive, action: delete).disabled(!editable)
            }
            .controlSize(.small)
            .disabled(model.busy)
            if server.isOperator && !editable {
                Text("此服务由本地配置管理。启用 HTTP 令牌后可修改只读设置或删除服务。").font(.caption).foregroundStyle(.secondary)
            }
        }
    }
}

/// Sheet for adding or editing one MCP connector.
private struct MCPEditor: View {
    let target: MCPEditorTarget
    let model: MCPModel
    let close: () -> Void

    @State private var name: String
    @State private var url: String
    @State private var local: Bool
    @State private var command: String
    @State private var args: String
    @State private var auth: String
    @State private var issuer: String
    @State private var client: String
    @State private var scopes: String
    @State private var readonly: Bool
    @State private var saving = false
    @State private var error: String?

    init(target: MCPEditorTarget, model: MCPModel, close: @escaping () -> Void) {
        self.target = target
        self.model = model
        self.close = close
        let initial = target.initial
        _name = State(initialValue: initial.name)
        _url = State(initialValue: initial.url ?? "")
        _local = State(initialValue: target.editing && model.access.canEditLocal == true && initial.command != nil)
        _command = State(initialValue: initial.command ?? "")
        _args = State(initialValue: initial.args?.joined(separator: "\n") ?? "")
        _auth = State(initialValue: initial.oauth == nil ? "none" : "oauth")
        _issuer = State(initialValue: initial.oauth?.issuer ?? "")
        _client = State(initialValue: initial.oauth?.clientId ?? "")
        _scopes = State(initialValue: initial.oauth?.scopes?.joined(separator: " ") ?? "")
        _readonly = State(initialValue: initial.readonly)
    }

    private var initial: MCPForm { target.initial }
    private var localForm: Bool { model.access.canEditLocal == true && (!target.editing || initial.command != nil) }
    private var instructions: Bool { (local && !localForm) || (!local && auth == "token_env") }
    /// The helper origin is loopback HTTP, which providers accept for public clients.
    private var callback: String {
        if target.editing, let registered = initial.oauth?.redirectUri, !registered.isEmpty { return registered }
        return model.api.absoluteURL("/v1/mcp/oauth/callback")
    }

    private var valid: Bool {
        // The name of an existing service cannot change, so only new names are checked here.
        let trimmed = name.trimmingCharacters(in: .whitespaces)
        if !target.editing {
            guard !trimmed.isEmpty, trimmed.count <= 64, trimmed.range(of: "^[A-Za-z0-9_-]+$", options: .regularExpression) != nil else { return false }
        }
        if local {
            let path = command.trimmingCharacters(in: .whitespaces)
            // An unchanged command saved by operator configuration may rely on PATH.
            return path.hasPrefix("/") || (target.editing && !path.isEmpty && path == initial.command)
        }
        if target.isOperator { return true }
        guard URL(string: url.trimmingCharacters(in: .whitespaces))?.host != nil else { return false }
        return auth != "oauth" || (URL(string: issuer.trimmingCharacters(in: .whitespaces))?.host != nil && !client.trimmingCharacters(in: .whitespaces).isEmpty)
    }

    var body: some View {
        VStack(spacing: 0) {
            Form {
                Section(target.editing ? "编辑 MCP 服务" : "添加 MCP 服务") {
                    if !target.editing {
                        Picker("连接方式", selection: $local) {
                            Text("远程 URL").tag(false)
                            Text("本地命令（stdio）").tag(true)
                        }
                    }
                    if !(local && !localForm) {
                        TextField("服务名称", text: $name, prompt: Text(local ? "例如 local_docs" : "例如 docs")).disabled(target.editing).formField("服务名称")
                    }
                    if local && localForm { localFields } else if !local && !target.isOperator { remoteFields }
                }
                if instructions {
                    Section { OperatorSetup(local: local) }
                } else {
                    Section {
                        if target.isOperator && !local { Text("命令、参数和环境令牌绑定仅可在本地配置中修改。").foregroundStyle(.secondary) }
                        Toggle("此服务的所有工具均为只读", isOn: $readonly)
                    } footer: {
                        Text(target.editing ? "保存后断开当前连接；重新连接后使用新配置。" : "保存后可连接并读取工具列表。").foregroundStyle(.secondary)
                    }
                }
            }
            .formStyle(.grouped)
            .disabled(saving)
            Divider()
            HStack {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red).font(.callout).lineLimit(3) }
                Spacer()
                Button(instructions ? "关闭" : "取消", role: .cancel, action: close).keyboardShortcut(.cancelAction)
                if !instructions {
                    Button("保存配置") { Task { await save() } }.keyboardShortcut(.defaultAction).disabled(saving || !valid)
                }
            }
            .padding(12)
        }
        .workspaceSheet(width: 560, height: 520)
    }

    @ViewBuilder private var localFields: some View {
        LabeledContent("可执行文件") {
            HStack {
                TextField("可执行文件", text: $command, prompt: Text("/opt/homebrew/bin/npx")).labelsHidden().autocorrectionDisabled()
                    .multilineTextAlignment(.leading).textFieldStyle(.roundedBorder)
                    .font(.body.monospaced())
                Button("选择…", action: pick)
            }
        }
        Text("填写绝对路径。从访达启动的应用不会读取终端的 PATH；所选程序所在目录会自动加入它的 PATH。").font(.caption).foregroundStyle(.secondary)
        LabeledContent("参数（每行一个，可选）") {
            TextEditor(text: $args).font(.body.monospaced()).frame(height: 70).autocorrectionDisabled()
                .overlay(RoundedRectangle(cornerRadius: 5).strokeBorder(.separator))
        }
    }

    @ViewBuilder private var remoteFields: some View {
        TextField("远程 MCP URL", text: $url, prompt: Text("https://example.com/mcp")).autocorrectionDisabled().formField("远程 MCP URL")
        Picker("认证方式", selection: $auth) {
            Text("无需认证").tag("none")
            Text("OAuth（公开客户端）").tag("oauth")
            if !target.editing { Text("环境令牌（运维配置）").tag("token_env") }
        }
        if auth == "oauth" {
            TextField("授权服务器 URL", text: $issuer).autocorrectionDisabled().formField("授权服务器 URL")
            TextField("公开客户端 ID", text: $client).autocorrectionDisabled().formField("公开客户端 ID")
            TextField("权限范围（空格分隔，可选）", text: $scopes).autocorrectionDisabled().formField("权限范围（空格分隔，可选）")
            LabeledContent("注册时填写的回调地址") {
                HStack {
                    Text(callback).font(.callout.monospaced()).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                    Button("拷贝", systemImage: "doc.on.doc") {
                        NSPasteboard.general.clearContents()
                        NSPasteboard.general.setString(callback, forType: .string)
                    }
                    .labelStyle(.iconOnly).buttonStyle(.borderless).help("拷贝回调地址")
                }
            }
        }
    }

    /// Same rules as the WKWebView bridge: a single executable file, starting where the current choice or Homebrew lives.
    private func pick() {
        let panel = NSOpenPanel()
        panel.title = "选择 MCP 服务的可执行文件"
        panel.message = "选择本地 MCP 服务的可执行文件，例如 npx、uvx 或服务自带的程序。"
        panel.prompt = "选择"
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = false
        panel.resolvesAliases = true
        panel.showsHiddenFiles = true
        panel.treatsFilePackagesAsDirectories = true
        let typed = command.trimmingCharacters(in: .whitespaces)
        let current = typed.hasPrefix("/") ? URL(fileURLWithPath: typed).deletingLastPathComponent().path : nil
        if let start = [current, "/opt/homebrew/bin", "/usr/local/bin"].compactMap({ $0 }).first(where: { FileManager.default.fileExists(atPath: $0) }) {
            panel.directoryURL = URL(fileURLWithPath: start, isDirectory: true)
        }
        let finish: (NSApplication.ModalResponse) -> Void = { response in
            guard response == .OK, let chosen = panel.url else { return }
            guard FileManager.default.isExecutableFile(atPath: chosen.path) else {
                error = "所选文件不可执行：「\(chosen.lastPathComponent)」没有执行权限，不能作为 MCP 服务启动。"
                return
            }
            error = nil
            command = chosen.path
        }
        if let window = NSApp.keyWindow { panel.beginSheetModal(for: window, completionHandler: finish) } else { panel.begin(completionHandler: finish) }
    }

    private func save() async {
        guard !instructions, !saving, valid else { return }
        var form = MCPForm(name: name.trimmingCharacters(in: .whitespaces), readonly: readonly)
        if local {
            form.command = command.trimmingCharacters(in: .whitespaces)
            // Untouched arguments go back verbatim; the editor cannot hold every value (an empty or multi-line argument).
            form.args = args == (initial.args?.joined(separator: "\n") ?? "") ? initial.args ?? [] : args.split(separator: "\n").map(String.init)
        } else if !target.isOperator {
            form.url = url.trimmingCharacters(in: .whitespaces)
            if auth == "oauth" {
                form.oauth = MCPOAuth(issuer: issuer.trimmingCharacters(in: .whitespaces), clientId: client.trimmingCharacters(in: .whitespaces),
                                      redirectUri: callback, scopes: scopes.split(whereSeparator: \.isWhitespace).map(String.init))
            }
        }
        saving = true
        defer { saving = false }
        do {
            if target.editing { try await model.api.editMCP(form) } else { try await model.api.createMCP(form) }
            close()
            await model.update()
            model.notice = "已保存配置。点击连接以读取工具列表。"
        } catch { self.error = settingsErrorText(error) }
    }
}

private struct OperatorSetup: View {
    let local: Bool

    var body: some View {
        let example = local
            ? "{\n  \"name\": \"local_docs\",\n  \"command\": \"/absolute/path/to/mcp-server\",\n  \"args\": []\n}"
            : "{\n  \"name\": \"docs\",\n  \"url\": \"https://example.com/mcp\",\n  \"token_env\": \"DOCS_MCP_TOKEN\"\n}"
        VStack(alignment: .leading, spacing: 6) {
            Text(local ? "由运维批准本地命令" : "由运维绑定令牌和地址").font(.headline)
            Text("1. 在 CLOUD_HARNESS_CONFIG 指向的 JSON 文件中，将以下条目追加到 servers 数组。使用 mcp_servers 的配置可继续沿用该字段。")
            Text(local ? "2. 将示例路径替换为已审核的本地程序绝对路径，并按需填写参数。" : "2. 填写受信任的目标地址，并在服务进程环境中设置对应令牌。")
            Text("3. 使用此配置重新启动 cloud-harness serve，刷新后即可管理连接。")
            Text(example).font(.callout.monospaced()).textSelection(.enabled)
                .padding(8).frame(maxWidth: .infinity, alignment: .leading)
                .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 6))
        }
        .font(.callout)
    }
}
