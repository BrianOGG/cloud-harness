import SwiftUI

struct RoleSettings: Codable, Equatable {
    struct Choice: Codable, Equatable {
        var modelId: String
        var fallbackModelId: String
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
            RoleEditor(api: api, models: result.0.filter { $0.category != "other" }, roles: result.1)
        }
        .navigationTitle("模型角色")
        .navigationBarTitleDisplayMode(.inline)
    }
}

private struct RoleEditor: View {
    let api: CloudAPI
    let models: [Model]
    @State var roles: RoleSettings
    @State private var action = SettingsAction()
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        Form {
            role("规划", choice: $roles.planner)
            role("执行", choice: $roles.executor)
            role("快速响应", choice: $roles.fast)
            Text("保存后对云端后续角色调用生效。对话模型在聊天页顶部选择。")
                .font(.footnote).foregroundStyle(.secondary).listRowBackground(Color.clear)
        }
        .toolbar {
            Button("保存") {
                action.run {
                    _ = try await api.write("PUT", "settings/model-roles", body: roles)
                    dismiss()
                }
            }.fontWeight(.semibold)
        }
        .settingsAction(action)
    }

    private func role(_ title: String, choice: Binding<RoleSettings.Choice>) -> some View {
        Section(title) {
            picker("主模型", value: choice.modelId, choices: models)
                .onChange(of: choice.wrappedValue.modelId) { _, _ in choice.wrappedValue.fallbackModelId = "" }
            let primary = models.first { $0.id == choice.wrappedValue.modelId || $0.legacyId == choice.wrappedValue.modelId }
            if let primary {
                let alternatives = models.filter { $0.id != primary.id && $0.providerId == primary.providerId }
                picker("备用模型", value: choice.fallbackModelId, choices: alternatives)
            }
        }
    }

    private func picker(_ label: String, value: Binding<String>, choices: [Model]) -> some View {
        Picker(label, selection: value) {
            Text("沿用云端配置").tag("")
            if !value.wrappedValue.isEmpty && !choices.contains(where: { $0.id == value.wrappedValue }) {
                Text(value.wrappedValue).tag(value.wrappedValue)
            }
            ForEach(choices) { model in
                Text("\(model.label) · \(model.source)").tag(model.id)
            }
        }
    }
}

struct ServiceModel: Codable, Identifiable {
    let id: String
    let displayName, thinking, reasoningType, category, specSource: String?
    let reasoningValues, inputModalities: [String]?
    let contextWindow, maxOutputTokens: Int?
    let inputCost, outputCost, cachedCost: Double?
}

struct ModelService: Codable, Identifiable {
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

    mutating func enable(_ id: String) {
        if models == nil { models = model.isEmpty ? [] : [model] }
        if models?.contains(id) == false { models?.append(id) }
        if model.isEmpty { model = id }
    }
}

struct ProvidersPage: View {
    let api: CloudAPI
    @State private var editor: ModelService?
    @State private var reloadID = UUID()

    var body: some View {
        CloudPage {
            let providers: [ModelService]? = try await api.get("providers")
            return providers ?? []
        } content: { providers in
            List {
                Section {
                    ForEach(providers) { provider in
                        Button { editor = provider } label: {
                            HStack(spacing: 12) {
                                Image(systemName: "server.rack").foregroundStyle(.secondary)
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(provider.name).fontWeight(.medium)
                                    Text(provider.model).font(.footnote).foregroundStyle(.secondary)
                                }
                                Spacer()
                                Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(.tertiary)
                            }
                            .padding(.vertical, 5)
                            .contentShape(Rectangle())
                        }
                    }
                    Button("添加模型服务", systemImage: "plus.circle") { editor = ModelService() }
                } footer: {
                    Text("这里管理云端的自定义服务。启用的模型会出现在聊天页的模型列表中。")
                }
            }
            .sheet(item: $editor) { service in
                ProviderEditor(api: api, existing: providers.contains { $0.id == service.id }, service: service) {
                    editor = nil
                    reloadID = UUID()
                }
            }
        }
        .id(reloadID)
        .navigationTitle("模型服务")
    }
}

private struct ProviderEditor: View {
    struct Detection: Decodable {
        let models: [ServiceModel]
        let fetchedAt: String
    }

    let api: CloudAPI
    let existing: Bool
    @State var service: ModelService
    let saved: () -> Void
    @State private var key = ""
    @State private var manual = ""
    @State private var search = ""
    @State private var confirm = false
    @State private var action = SettingsAction()
    @Environment(\.dismiss) private var dismiss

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
                    TextField("服务名称", text: $service.name)
                    TextField("API 地址 · https://…", text: $service.baseUrl).keyboardType(.URL)
                    SecureField(existing ? "API Key · 留空沿用原密钥" : "API Key", text: $key)
                    Picker("协议", selection: $service.protocol) {
                        Text("OpenAI 兼容").tag("openai")
                        Text("Anthropic").tag("anthropic")
                        Text("Gemini").tag("gemini")
                    }
                    .onChange(of: service.protocol) { _, _ in service.protocolSource = "manual" }
                    Button("获取模型列表", systemImage: "arrow.clockwise") { detect() }
                        .disabled(service.baseUrl.isEmpty || (!existing && key.isEmpty))
                }
                Section("已启用") {
                    if !service.model.isEmpty {
                        Picker("默认模型", selection: $service.model) {
                            ForEach(service.models ?? [service.model], id: \.self) { id in
                                Text(id).tag(id)
                            }
                        }
                    }
                    ForEach(service.models ?? [], id: \.self) { id in
                        HStack {
                            Text(id).font(.subheadline)
                            Spacer()
                            if service.model == id {
                                Image(systemName: "star.fill").foregroundStyle(.orange).accessibilityLabel("默认模型")
                            } else {
                                Button("停用", systemImage: "minus.circle") { service.models?.removeAll { $0 == id } }
                                    .labelStyle(.iconOnly).frame(width: 44, height: 44)
                            }
                        }
                    }
                    HStack {
                        TextField("手动输入模型 ID", text: $manual)
                        Button("添加") {
                            service.enable(manual.trimmingCharacters(in: .whitespacesAndNewlines))
                            manual = ""
                        }
                        .disabled(manual.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                        .buttonStyle(.borderless)
                    }
                }
                if service.catalog?.isEmpty == false {
                    Section("模型目录") {
                        TextField("搜索模型", text: $search)
                        ForEach(catalog) { item in
                            Toggle(isOn: Binding(get: {
                                service.models?.contains(item.id) == true
                            }, set: { enabled in
                                if enabled { service.enable(item.id) }
                                else { service.models?.removeAll { $0 == item.id } }
                            })) {
                                Text(item.displayName ?? item.id)
                                if item.displayName != nil { Text(item.id).font(.caption) }
                            }
                            .disabled(item.id == service.model)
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
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存") {
                        action.run {
                            var body = service
                            if !key.isEmpty { body.apiKey = key }
                            _ = try await api.write("PUT", "providers", body: body)
                            saved()
                        }
                    }
                    .disabled(service.name.isEmpty || service.baseUrl.isEmpty || service.model.isEmpty
                              || (!existing && key.isEmpty))
                }
            }
            .settingsAction(action)
        }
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
