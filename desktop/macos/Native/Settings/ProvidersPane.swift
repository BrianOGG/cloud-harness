import Observation
import SwiftUI

@MainActor
@Observable
final class ProvidersModel {
    struct Check { var busy = false; var message: String?; var error: String? }

    let store: WorkspaceStore
    var providers: [CustomProvider] = []
    var loading = true
    var listError: String?
    var error: String?
    var notice: String?
    var mutating = false
    var checks: [String: Check] = [:]

    var roleModels: [RoleModel] = []
    var roles: ModelRoles?
    private(set) var savedRoles: ModelRoles?
    var rolesLoading = true
    var rolesError: String?
    var rolesSaveError: String?
    var rolesNotice: String?
    var rolesSaving = false

    init(store: WorkspaceStore) { self.store = store }
    private var api: APIClient { store.api }

    func load() async {
        loading = true
        listError = nil
        do { providers = try await api.providers() } catch { if !isCancellation(error) { listError = settingsErrorText(error) } }
        loading = false
    }

    func reload() async {
        error = nil
        checks = [:]
        await load()
    }

    /// The composer's model list follows provider edits.
    private func modelsChanged() async {
        if let models = try? await api.models() {
            store.models = models
            store.needsProvider = models.isEmpty
        }
        await loadRoles()
    }

    private func check(_ id: String, _ work: () async throws -> String) async {
        checks[id] = Check(busy: true)
        do { checks[id] = Check(message: try await work()) } catch { checks[id] = Check(error: settingsErrorText(error)) }
    }

    func test(_ id: String) async {
        await check(id) {
            let result = try await api.testProvider(id)
            return result.modelAvailable ? "连接成功，模型已列出" : "连接成功，未列出此模型；请核对模型 ID"
        }
    }

    func refreshCatalog(_ id: String) async {
        await check(id) {
            let updated = try await api.refreshProviderModels(id)
            replace(updated)
            await modelsChanged()
            return "已刷新模型列表"
        }
    }

    func moveKey(_ id: String) async {
        await check(id) {
            replace(try await api.moveProviderKeyToKeychain(id))
            return "密钥已移入钥匙串，配置文件中的副本已清除"
        }
    }

    private func replace(_ provider: CustomProvider) {
        if let index = providers.firstIndex(where: { $0.id == provider.id }) { providers[index] = provider }
    }

    func remove(_ provider: CustomProvider) async {
        mutating = true
        error = nil
        notice = nil
        do {
            try await api.deleteProvider(provider.id)
            notice = "已删除模型服务。"
            await reload()
            await modelsChanged()
        } catch { self.error = settingsErrorText(error) }
        mutating = false
    }

    /// Throws so the editor sheet can show the failure and stay open.
    func save(_ value: ProviderInput) async throws {
        mutating = true
        defer { mutating = false }
        _ = try await api.saveProvider(value)
        notice = "已保存。"
        checks[value.id] = nil
        await reload()
        await modelsChanged()
    }

    // MARK: Role routing

    func loadRoles() async {
        rolesLoading = true
        rolesError = nil
        do {
            async let models = api.roleModels()
            async let roles = api.modelRoles()
            (roleModels, self.roles) = try await (models, roles)
            savedRoles = self.roles
        } catch { if !isCancellation(error) { rolesError = settingsErrorText(error) } }
        rolesLoading = false
    }

    func saveRoles() async {
        guard let draft = roles, !rolesSaving else { return }
        rolesSaving = true
        rolesSaveError = nil
        rolesNotice = nil
        do {
            roles = try await api.saveModelRoles(draft)
            savedRoles = roles
            rolesNotice = "角色路由已保存"
        } catch let failure as APIError where failure.status == 409 {
            rolesSaveError = "角色路由配置版本冲突，请重新加载最新配置后重试。"
            if let latest = try? await api.modelRoles() {
                savedRoles = latest
                roles?.version = latest.version
                rolesSaveError = "角色路由配置已被其他页面更新。已加载最新版本（v\(latest.version)），请核对后重新保存。"
            }
        } catch let failure as APIError where failure.status == 400 {
            rolesSaveError = "模型 ID 无效，请从列表重新选择。" + failure.message
        } catch {
            rolesSaveError = "保存角色路由失败：" + settingsErrorText(error)
        }
        rolesSaving = false
    }
}

struct ProvidersPane: View {
    @State private var model: ProvidersModel
    @State private var query = ""
    @State private var editor: ProviderEditorTarget?
    @State private var deleting: CustomProvider?

    init(store: WorkspaceStore) { _model = State(initialValue: ProvidersModel(store: store)) }

    private var filtered: [CustomProvider] {
        let text = query.trimmingCharacters(in: .whitespaces).lowercased()
        return text.isEmpty ? model.providers : model.providers.filter { ($0.name + " " + $0.model).lowercased().contains(text) }
    }

    var body: some View {
        if let target = editor {
            ProviderEditor(provider: target.provider, model: model) { editor = nil }
        } else {
            providerList
        }
    }

    private var providerList: some View {
        SettingsPage(search: model.providers.isEmpty ? nil : $query, prompt: "搜索名称或模型", actions: {
            SettingsHeaderButton("刷新", systemImage: "arrow.clockwise", help: "刷新模型服务（⌘R）") { Task { await model.reload(); await model.loadRoles() } }
                .disabled(model.loading || model.mutating)
                .keyboardShortcut("r")
            if !model.providers.isEmpty || model.listError != nil {
                SettingsHeaderButton("添加模型服务", systemImage: "plus", help: "添加模型服务") { add() }
                    .disabled(model.mutating)
                    .keyboardShortcut("n", modifiers: [.command, .shift])
            }
        }) {
            if let error = model.error { SettingsBanner(kind: .error, text: error) }
            if let error = model.listError { SettingsBanner(kind: .error, text: error) { Task { await model.reload() } } }
            if let notice = model.notice { SettingsBanner(kind: .notice, text: notice) }
            if model.loading && model.providers.isEmpty {
                ProgressView("正在加载模型服务…").frame(maxWidth: .infinity).padding(.vertical, 40)
            } else if model.providers.isEmpty && model.listError == nil {
                SettingsEmptyState(
                    title: "还没有自定义模型服务",
                    systemImage: "cpu",
                    detail: "接入服务并启用模型后，就能在对话中切换模型。"
                ) {
                    Button("添加模型服务") { add() }.buttonStyle(.borderedProminent)
                        .disabled(model.mutating)
                        .keyboardShortcut("n", modifiers: [.command, .shift])
                }
                .padding(.vertical, 16)
            } else if filtered.isEmpty && !model.providers.isEmpty {
                Text("没有匹配的模型服务。").foregroundStyle(.secondary)
            }
            ForEach(filtered) { provider in
                ProviderCard(provider: provider, model: model, edit: { editor = ProviderEditorTarget(provider: provider) }, delete: { deleting = provider })
            }
            if model.rolesError != nil || model.savedRoles?.unconfigured == false || !model.providers.isEmpty {
                Divider().padding(.vertical, 4)
                SettingsSectionTitle("角色路由")
                ModelRolesSection(model: model)
            } else if !model.roleModels.isEmpty {
                DisclosureGroup("角色路由（可用模型 \(model.roleModels.count)）") {
                    VStack(alignment: .leading, spacing: 12) {
                        ModelRolesSection(model: model)
                    }
                    .padding(.top, 8)
                }
            }
        }
        .task { await model.load(); await model.loadRoles() }
        .deleteConfirmation({ (item: CustomProvider) in "删除「\(item.name)」？" }, message: "当前模型可能不可用，请重新选择。", item: $deleting) { item in
            Task { await model.remove(item) }
        }
    }

    private func add() {
        model.notice = nil
        editor = ProviderEditorTarget(provider: nil)
    }
}

struct ProviderEditorTarget: Identifiable {
    let provider: CustomProvider?
    var id: String { provider?.id ?? "new" }
}

struct ModelSpecTags: View {
    let item: CatalogModel

    var body: some View {
        let context = SettingsFormat.tokenLimit(item.contextWindow), output = SettingsFormat.tokenLimit(item.maxOutputTokens)
        if item.hasAnySpec || !item.sourceLabel.isEmpty {
            SettingsFlowLayout(spacing: 4) {
                if !context.isEmpty { SettingsChip(context + " 上下文").monospacedDigit() }
                if !output.isEmpty { SettingsChip(output + " 输出").monospacedDigit() }
                ForEach(item.modalityLabels, id: \.self) { SettingsChip($0) }
                if !item.reasoningLabel.isEmpty { SettingsChip(item.reasoningLabel, tint: item.thinking == "supported" ? .accentColor : .secondary) }
                if !item.sourceLabel.isEmpty { Text(item.sourceLabel).font(.caption2).foregroundStyle(.tertiary).help("规格来源：" + item.sourceLabel) }
            }
        }
    }
}

private struct ProviderCard: View {
    let provider: CustomProvider
    let model: ProvidersModel
    let edit: () -> Void
    let delete: () -> Void

    var body: some View {
        let check = model.checks[provider.id]
        let busy = check?.busy == true
        SettingsCard {
            HStack {
                Text(provider.name).font(.headline)
                SettingsChip("\(ModelSpec.protocolName(provider.protocol)) · \(provider.enabledIDs.count) 个模型")
                Spacer()
                if busy { ProgressView().controlSize(.small) }
            }
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 12, verticalSpacing: 4) {
                GridRow {
                    Text("地址").foregroundStyle(.secondary)
                    Text(provider.baseUrl).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                }
                GridRow {
                    Text("密钥").foregroundStyle(.secondary)
                    HStack(spacing: 8) {
                        Label(provider.keySummary, systemImage: provider.keyStorage == "keychain" ? "key.fill" : "key")
                        if provider.canMoveKey {
                            Button("移入钥匙串") { Task { await model.moveKey(provider.id) } }.buttonStyle(.link).disabled(busy)
                        }
                    }
                }
            }
            .font(.callout)
            if !provider.enabledIDs.isEmpty {
                DisclosureGroup("已启用模型") {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(provider.enabledIDs, id: \.self) { id in
                            let spec = provider.catalog?.first { $0.id == id } ?? CatalogModel(id: id)
                            VStack(alignment: .leading, spacing: 3) {
                                HStack(spacing: 6) {
                                    Text(spec.title).fontWeight(.medium)
                                    if spec.title != id { Text(id).font(.caption.monospaced()).foregroundStyle(.secondary) }

                                }
                                ModelSpecTags(item: spec)
                            }
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.top, 4)
                }
                .font(.callout)
            }
            HStack {
                Button("编辑", action: edit).disabled(model.mutating)
                Button(busy ? "检测中…" : "连接检测") { Task { await model.test(provider.id) } }.disabled(busy || model.mutating)
                Button("刷新模型列表") { Task { await model.refreshCatalog(provider.id) } }.disabled(busy || model.mutating)
                Spacer()
                Button("删除", role: .destructive, action: delete).disabled(model.mutating)
            }
            .controlSize(.small)
            if let message = check?.message { Label(message, systemImage: "checkmark.circle").font(.callout).foregroundStyle(.green) }
            if let error = check?.error { Label(error, systemImage: "exclamationmark.triangle").font(.callout).foregroundStyle(.red).textSelection(.enabled) }
        }
        .contextMenu {
            Button("编辑", action: edit)
            Button("连接检测") { Task { await model.test(provider.id) } }
            Button("刷新模型列表") { Task { await model.refreshCatalog(provider.id) } }
            Divider()
            Button("删除", role: .destructive, action: delete)
        }
    }
}

// MARK: Role routing

private struct ModelRolesSection: View {
    @Bindable var model: ProvidersModel

    var body: some View {
        if model.rolesLoading && model.roles == nil {
            ProgressView("正在加载角色路由与模型列表…").controlSize(.small)
        } else if let error = model.rolesError {
            SettingsBanner(kind: .error, text: "角色路由加载失败：" + error) { Task { await model.loadRoles() } }
        } else if model.roleModels.isEmpty {
            SettingsCard {
                Label("还没有可分配的模型", systemImage: "cpu").font(.headline)
                Text("请先在模型服务中启用模型，再为角色配置主模型和备用模型。").foregroundStyle(.secondary)
                Button("刷新模型列表") { Task { await model.loadRoles() } }
            }
        } else if let roles = model.roles {
            Text("主模型和备用模型需来自同一服务商。留空表示不指定模型，当前对话继续使用已选模型。")
                .font(.callout).foregroundStyle(.secondary)
            ForEach(ModelRoles.definitions, id: \.key) { definition in
                SettingsCard {
                    Text(definition.label).font(.headline)
                    Text(definition.detail).font(.caption).foregroundStyle(.secondary)
                    HStack(spacing: 16) {
                        rolePicker("主模型", definition.path.appending(path: \.modelId), fallbackOf: nil)
                        rolePicker("备用模型", definition.path.appending(path: \.fallbackModelId), fallbackOf: roles[keyPath: definition.path].modelId)
                    }
                }
            }
            .disabled(model.rolesSaving)
            if let error = model.rolesSaveError { SettingsBanner(kind: .error, text: error) { Task { await model.loadRoles() } } }
            if let notice = model.rolesNotice { SettingsBanner(kind: .notice, text: notice) }
            Button(model.rolesSaving ? "保存中…" : "保存角色路由") { Task { await model.saveRoles() } }
                .disabled(model.rolesSaving || model.rolesLoading || roles == model.savedRoles)
                .frame(maxWidth: .infinity, alignment: .trailing)
        }
    }

    private func rolePicker(_ title: String, _ path: WritableKeyPath<ModelRoles, String>, fallbackOf primaryID: String?) -> some View {
        let value = model.roles?[keyPath: path] ?? ""
        let primary = primaryID.flatMap { id in model.roleModels.first { $0.id == id } }
        let options = model.roleModels.filter { candidate in primary.map { $0.sameProvider(candidate) } ?? true }
        let binding = Binding<String>(get: { model.roles?[keyPath: path] ?? "" }, set: { model.roles?[keyPath: path] = $0; model.rolesSaveError = nil; model.rolesNotice = nil })
        var choices = [(id: "", label: "未配置")] + options.map { (id: $0.id, label: $0.label) }
        if !value.isEmpty, !options.contains(where: { $0.id == value }) {
            let selected = model.roleModels.first { $0.id == value }
            choices.append((value, "\(selected?.label ?? value)（\(selected == nil ? "已不可用" : "供应商不同")）"))
        }
        return ProviderChoice(title: title, options: choices, selection: binding)
    }
}

struct ProviderChoice: View {
    let title: String
    let options: [(id: String, label: String)]
    @Binding var selection: String
    @State private var showing = false

    var body: some View {
        Button { showing.toggle() } label: {
            HStack {
                Text(title).foregroundStyle(.secondary).fixedSize()
                Spacer(minLength: 4)
                Text(options.first { $0.id == selection }?.label ?? selection).lineLimit(1).truncationMode(.middle)
                Image(systemName: "chevron.down").font(.caption2)
            }
            .padding(.horizontal, 8).frame(height: 28)
            .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 7))
        }
        .buttonStyle(NativeQuietButtonStyle())
        .popover(isPresented: $showing) {
            ScrollView {
                LazyVStack(spacing: 2) {
                    ForEach(options, id: \.id) { option in
                        ChoiceRow(title: option.label, detail: nil, selected: option.id == selection) {
                            if selection != option.id { selection = option.id }
                            showing = false
                        }
                    }
                }
            }
            .frame(width: 262, height: min(260, CGFloat(options.count) * 36))
            .padding(8)
        }
    }
}
