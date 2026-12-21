import SwiftUI

struct RoleSettings: Codable, Equatable {
    struct Choice: Codable, Equatable {
        var modelId: String
        var fallbackModelId: String

        func alternatives(in models: [Model]) -> [Model] {
            guard !modelId.isEmpty,
                  let primary = models.first(where: { $0.id == modelId || $0.legacyId == modelId }) else { return [] }
            return models.filter { $0.id != primary.id && $0.providerId == primary.providerId }
        }

        mutating func clearIncompatibleFallback(in models: [Model]) -> Bool {
            guard !fallbackModelId.isEmpty, !alternatives(in: models).contains(where: {
                $0.id == fallbackModelId || $0.legacyId == fallbackModelId
            }) else { return false }
            fallbackModelId = ""
            return true
        }
    }
    let version: Int
    var planner, executor, fast: Choice
}

struct RolesPage: View {
    let api: CloudAPI

    var body: some View {
        CloudPage {
            async let models: [Model] = api.get("models")
            async let roles: RoleSettings = api.get("settings/model-roles")
            return try await (models, roles)
        } content: { result in
            RoleEditor(api: api, models: result.0.filter { $0.category != "other" }, roles: result.1, original: result.1)
        }
        .navigationTitle("角色路由")
        .navigationBarTitleDisplayMode(.inline)
    }
}

private struct RoleEditor: View {
    let api: CloudAPI
    let models: [Model]
    @State var roles: RoleSettings
    let original: RoleSettings
    @State private var action = SettingsAction()
    @State private var cleared: Set<String> = []
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        Form {
            role("规划", symbol: "list.bullet.clipboard", choice: $roles.planner)
            role("执行", symbol: "play.circle", choice: $roles.executor)
            role("快速响应", symbol: "bolt", choice: $roles.fast)
        }
        .toolbar {
            Button("保存") {
                action.run {
                    _ = try await api.write("PUT", "settings/model-roles", body: roles)
                    dismiss()
                }
            }.fontWeight(.semibold).disabled(roles == original)
        }
        .settingsAction(action)
        .navigationBarBackButtonHidden(roles != original)
        .toolbar {
            if roles != original {
                ToolbarItem(placement: .cancellationAction) { CancelEdit(dirty: true) }
            }
        }
        .interactiveDismissDisabled(roles != original || action.busy)
    }

    private func role(_ title: String, symbol: String, choice: Binding<RoleSettings.Choice>) -> some View {
        Section {
            picker("主模型", value: choice.modelId, choices: models)
                .onChange(of: choice.wrappedValue.modelId) { _, _ in
                    if choice.wrappedValue.clearIncompatibleFallback(in: models) { cleared.insert(title) }
                }
            if cleared.contains(title) && choice.wrappedValue.fallbackModelId.isEmpty {
                Text("原备用模型与当前选择不兼容，已移除。")
                    .font(.footnote).foregroundStyle(.secondary)
            }
            if !choice.wrappedValue.modelId.isEmpty {
                let alternatives = choice.wrappedValue.alternatives(in: models)
                if alternatives.isEmpty && choice.wrappedValue.fallbackModelId.isEmpty {
                    Text("同一服务下暂无备用模型").font(.footnote).foregroundStyle(.secondary)
                } else {
                    picker("备用模型", value: choice.fallbackModelId, choices: alternatives)
                }
            }
        } header: {
            Label(title, systemImage: symbol).foregroundStyle(.secondary)
        }
    }

    private func picker(_ label: String, value: Binding<String>, choices: [Model]) -> some View {
        var options = [("", "未配置")]
        if !value.wrappedValue.isEmpty && !choices.contains(where: { $0.id == value.wrappedValue }) {
            let legacy = choices.first { $0.legacyId == value.wrappedValue }
            options.append((value.wrappedValue, legacy?.label ?? value.wrappedValue))
        }
        return CloudMenu(title: label, options: options + choices.map { ($0.id, $0.label) }, selection: value) { id in
            choices.first { $0.id == id }?.source
        }
    }
}

struct ServiceModel: Codable, Identifiable, Equatable {
    let id: String
    let displayName, thinking, reasoningType, category, specSource: String?
    let reasoningValues, inputModalities: [String]?
    let contextWindow, maxOutputTokens: Int?
    let inputCost, outputCost, cachedCost: Double?
}

struct ModelService: Codable, Identifiable, Equatable {
    var id = UUID().uuidString.lowercased()
    var name = ""
    var baseUrl = ""
    var apiKey: String?
    var model = ""
    var `protocol` = "openai"
    var protocolSource = "manual"
    var models: [String]?
    var catalog: [ServiceModel]?
    var catalogFetchedAt: String?

    var origin: String? {
        guard let url = URL(string: baseUrl), let scheme = url.scheme?.lowercased(),
              ["http", "https"].contains(scheme), let host = url.host()?.lowercased(), !host.isEmpty else { return nil }
        return "\(scheme)://\(host):\(url.port ?? (scheme == "https" ? 443 : 80))"
    }

    mutating func enable(_ id: String) {
        if models == nil { models = model.isEmpty ? [] : [model] }
        if models?.contains(id) == false { models?.append(id) }
        if model.isEmpty { model = id }
    }
}

struct ProvidersPage: View {
    private struct Provider: Decodable, Identifiable {
        let service: ModelService
        let hasApiKey: Bool
        var id: String { service.id }

        private enum CodingKeys: CodingKey { case hasApiKey }
        init(from decoder: Decoder) throws {
            service = try ModelService(from: decoder)
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            hasApiKey = try fields.decodeIfPresent(Bool.self, forKey: .hasApiKey) ?? true
        }
    }
    let api: CloudAPI
    @State private var editor: ModelService?
    @State private var reloadID = UUID()

    var body: some View {
        CloudPage {
            let providers: [Provider]? = try await api.get("providers")
            return providers ?? []
        } content: { providers in
            List {
                if providers.isEmpty {
                    EmptySettings(symbol: "cpu", title: "暂无自定义服务",
                                  button: "添加模型服务") { editor = ModelService() }
                }
                Section {
                    ForEach(providers) { row in
                        let provider = row.service
                        Button { editor = provider } label: {
                            HStack(spacing: 12) {
                                Image(systemName: "server.rack").foregroundStyle(Color.cloudBlue)
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(provider.name).fontWeight(.medium)
                                    Text(provider.model).font(.footnote).foregroundStyle(.secondary)
                                    let count = provider.models?.count ?? (provider.model.isEmpty ? 0 : 1)
                                    Text("\(provider.protocol) · 已启用 \(count) 个模型")
                                        .font(.caption).foregroundStyle(.secondary)
                                }
                                Spacer()
                                Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(.tertiary)
                            }
                            .padding(.vertical, 5)
                            .multilineTextAlignment(.leading)
                            .contentShape(Rectangle())
                        }
                    }
                    if !providers.isEmpty {
                        Button("添加模型服务", systemImage: "plus.circle") { editor = ModelService() }
                            .tint(.cloudBlue)
                    }
                }
            }
            .refreshable { reloadID = UUID() }
            .sheet(item: $editor) { service in
                let provider = providers.first { $0.id == service.id }
                ProviderEditor(api: api, existing: provider != nil, hasKey: provider?.hasApiKey == true,
                               original: service, service: service) {
                    editor = nil
                    reloadID = UUID()
                }
            }
        }
        .id(reloadID)
        .navigationTitle("模型服务")
        .navigationBarTitleDisplayMode(.inline)
    }
}

private struct ProviderEditor: View {
    struct Detection: Decodable {
        let models: [ServiceModel]
        let fetchedAt: String
    }

    let api: CloudAPI
    let existing: Bool
    let hasKey: Bool
    let original: ModelService
    @State var service: ModelService
    let saved: () -> Void
    @State private var key = ""
    @State private var manual = ""
    @State private var search = ""
    @State private var confirm = false
    @State private var action = SettingsAction()
    private var dirty: Bool { service != original || !key.isEmpty || !manual.isEmpty }
    private var newKeyRequired: Bool { hasKey && original.origin != service.origin }
    private var trimmedName: String { service.name.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var modelInput: String { manual.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var canConnect: Bool {
        service.origin != nil && ((existing && !newKeyRequired) || !key.trimmingCharacters(in: .whitespaces).isEmpty)
    }

    private func resetCatalog() {
        service.catalog = nil
        service.catalogFetchedAt = nil
        search = ""
    }

    private var catalog: [ServiceModel] {
        (service.catalog ?? []).filter {
            $0.category != "other" && (search.isEmpty || $0.id.localizedCaseInsensitiveContains(search)
                || $0.displayName?.localizedCaseInsensitiveContains(search) == true)
        }
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("服务") {
                    LabeledContent("名称") {
                        TextField("服务名称", text: $service.name, prompt: Text("服务名称").foregroundColor(.secondary)).multilineTextAlignment(.trailing)
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        Text("API 地址").font(.footnote).foregroundStyle(.secondary)
                        TextField("API 地址", text: $service.baseUrl, prompt: Text("https://…").foregroundColor(.secondary), axis: .vertical)
                            .keyboardType(.URL).lineLimit(1...4)
                            .onChange(of: service.baseUrl) { _, _ in resetCatalog() }
                            .onChange(of: service.origin) { _, _ in key = "" }
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        Text("API Key").font(.footnote).foregroundStyle(.secondary)
                        let hint = hasKey && !newKeyRequired ? "留空沿用原密钥" : "输入密钥"
                        SecureField("API Key", text: $key, prompt: Text(hint).foregroundColor(.secondary))
                        if newKeyRequired {
                            Text("服务来源已更改，请填写新密钥。").font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                    CloudMenu(title: "协议", options: [("openai", "OpenAI 兼容"), ("anthropic", "Anthropic"), ("gemini", "Gemini")],
                              selection: $service.protocol)
                    .onChange(of: service.protocol) { _, _ in
                        service.protocolSource = "manual"
                        resetCatalog()
                    }
                    Button("获取模型列表", systemImage: "arrow.clockwise") { detect() }
                        .tint(.cloudBlue)
                        .disabled(!canConnect)
                    if !service.baseUrl.isEmpty && service.origin == nil {
                        Label("请填写包含 http:// 或 https:// 的完整地址。", systemImage: "info.circle")
                            .font(.footnote).foregroundStyle(.secondary)
                    } else if service.catalog?.isEmpty == true {
                        Text("服务未返回模型，可手动输入模型 ID。").font(.footnote).foregroundStyle(.secondary)
                    }
                    if existing && service.catalog == nil &&
                        (original.baseUrl != service.baseUrl || original.protocol != service.protocol) {
                        Text("地址或协议已变更，请重新获取模型列表。").font(.footnote).foregroundStyle(.secondary)
                    }
                }
                Section {
                    if !service.model.isEmpty {
                        CloudMenu(title: "默认模型", options: (service.models ?? [service.model]).map { ($0, $0) },
                                  selection: $service.model, stacksValue: true)
                    }
                    ForEach(service.models ?? [], id: \.self) { id in
                        HStack {
                            Text(id).font(.subheadline)
                            Spacer()
                            if service.model == id {
                                Image(systemName: "star.fill").foregroundStyle(.orange).accessibilityLabel("默认模型")
                            } else {
                                Button { service.models?.removeAll { $0 == id } } label: {
                                    Image(systemName: "minus.circle")
                                        .frame(width: 44, height: 44).contentShape(Rectangle())
                                }
                                .buttonStyle(.borderless)
                                .accessibilityLabel("停用 \(id)")
                            }
                        }
                    }
                    HStack {
                        TextField("手动输入模型 ID", text: $manual, prompt: Text("手动输入模型 ID").foregroundColor(.secondary))
                            .submitLabel(.done).onSubmit(addModel)
                        Button("添加", action: addModel)
                            .tint(.cloudBlue)
                            .disabled(modelInput.isEmpty)
                            .buttonStyle(.borderless)
                    }
                } header: {
                    Text("已启用")
                } footer: {
                    if service.model.isEmpty {
                        Text("首个启用的模型将设为默认")
                    }
                }
                if service.catalog?.isEmpty == false {
                    Section("模型目录") {
                        TextField("搜索模型", text: $search, prompt: Text("搜索模型").foregroundColor(.secondary))
                        if catalog.isEmpty {
                            Text("没有匹配的对话模型").foregroundStyle(.secondary)
                        }
                        ForEach(catalog) { item in
                            Toggle(isOn: Binding(get: {
                                service.model == item.id || service.models?.contains(item.id) == true
                            }, set: { enabled in
                                if enabled { service.enable(item.id) }
                                else { service.models?.removeAll { $0 == item.id } }
                            })) {
                                Text(item.displayName ?? item.id)
                                if item.displayName != nil { Text(item.id).font(.caption) }
                            }
                            .disabled(item.id == service.model)
                            .tint(.cloudBlue)
                        }
                    }
                }
                if existing {
                    Button("删除服务", role: .destructive) { confirm = true }
                        .confirmationDialog("从云端删除「\(service.name)」及其模型？", isPresented: $confirm,
                                            titleVisibility: .visible) {
                            Button("删除服务", role: .destructive) {
                                action.run {
                                    try await api.action("DELETE", "providers/\(service.id)")
                                    saved()
                                }
                            }
                        }
                }
            }
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .navigationTitle(existing ? "编辑服务" : "添加模型服务")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { CancelEdit(dirty: dirty) }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存") {
                        action.run {
                            var body = service
                            body.name = trimmedName
                            if !key.isEmpty { body.apiKey = key }
                            _ = try await api.write("PUT", "providers", body: body)
                            saved()
                        }
                    }
                    .disabled(!dirty || !modelInput.isEmpty || trimmedName.isEmpty || !canConnect || service.model.isEmpty)
                }
            }
            .settingsAction(action)
            .interactiveDismissDisabled(dirty || action.busy)
            .scrollDismissesKeyboard(.interactively)
        }
    }

    private func addModel() {
        guard !modelInput.isEmpty else { return }
        service.enable(modelInput)
        manual = ""
    }

    private func detect() {
        action.run {
            var body = ["base_url": service.baseUrl, "protocol": service.protocol]
            if existing { body["provider_id"] = service.id }
            if !key.isEmpty { body["api_key"] = key }
            let detection: Detection = try await api.post("providers/detect", body: body)
            service.catalog = detection.models
            service.catalogFetchedAt = detection.fetchedAt
        }
    }
}
