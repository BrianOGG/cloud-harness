import SwiftUI

struct ModelRolesView: View {
    let client: APIClient
    @State private var loaded: Loaded?
    @State private var draft: ModelRoles?
    @State private var error: String?
    @State private var saveError: String?
    @State private var saving = false
    @State private var saved = false

    struct Loaded {
        var models: [ModelOption]
        var roles: ModelRoles
    }

    private static let roles: [(path: WritableKeyPath<ModelRoles, ModelRoleConfig>, key: String, label: String, detail: String)] = [
        (\.executor, "executor", "执行器", "处理工具调用与代码修改等执行任务。"),
        (\.fast, "fast", "快速任务", "处理轻量、低延迟任务。"),
        (\.planner, "planner", "规划器", "制定计划并拆分复杂任务。"),
    ]

    var body: some View {
        Loadable(value: loaded, error: error, retry: load) { loaded in
            if loaded.models.isEmpty {
                ContentUnavailableView("还没有可分配的模型", systemImage: "server.rack",
                                       description: Text("请先在模型服务中启用模型。"))
            } else {
                form(loaded.models)
            }
        }
        .navigationTitle("角色路由")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button(saving ? "保存中…" : "保存") { Task { await save() } }
                    .disabled(saving || draft == nil || draft == loaded?.roles)
                    .accessibilityIdentifier("roles-save")
            }
        }
        .task { await load() }
    }

    private func form(_ models: [ModelOption]) -> some View {
        Form {
            ForEach(Self.roles, id: \.key) { role in
                Section {
                    picker("主模型", role.path.appending(path: \.modelId), models: models, primary: nil)
                    picker("Fallback", role.path.appending(path: \.fallbackModelId), models: models,
                           primary: draft?[keyPath: role.path].modelId)
                } header: {
                    Text("\(role.label) · \(role.key)")
                } footer: {
                    Text(role.detail)
                }
            }
            Section {
                if let saveError { Text(saveError).foregroundStyle(.red).font(.callout) }
                if saved { Text("角色路由已保存").foregroundStyle(.secondary).font(.callout) }
            } footer: {
                Text("留空表示不配置；fallback 需与主模型来自同一服务。保存后不会改变当前会话的模型选择。")
            }
        }
    }

    private func picker(
        _ title: String, _ path: WritableKeyPath<ModelRoles, String>, models: [ModelOption], primary: String?
    ) -> some View {
        let value = draft?[keyPath: path] ?? ""
        let main = primary.flatMap { id in models.first { $0.id == id } }
        let options = models.filter { candidate in main.map { Self.sameProvider($0, candidate) } ?? true }
        return Picker(title, selection: Binding(get: { value }, set: { draft?[keyPath: path] = $0; saved = false; saveError = nil })) {
            Text("未配置").tag("")
            ForEach(options) { Text($0.label).tag($0.id) }
            if !value.isEmpty, !options.contains(where: { $0.id == value }) {
                let known = models.first { $0.id == value }
                Text("\(known?.label ?? value)（\(known == nil ? "已不可用" : "服务不同")）").tag(value)
            }
        }
    }

    static func sameProvider(_ left: ModelOption, _ right: ModelOption) -> Bool {
        if left.providerId != nil || right.providerId != nil { return left.providerId != nil && left.providerId == right.providerId }
        return left.provider == right.provider
    }

    private func load() async {
        do {
            async let models = client.listModels()
            async let roles = client.modelRoles()
            let value = Loaded(models: try await models, roles: try await roles)
            loaded = value
            draft = value.roles
            error = nil
        } catch { self.error = errorText(error) }
    }

    private func save() async {
        guard let draft else { return }
        saving = true
        defer { saving = false }
        do {
            let updated = try await client.saveModelRoles(draft)
            loaded?.roles = updated
            self.draft = updated
            saved = true
            saveError = nil
        } catch let failure as APIError where failure.status == 409 {
            // Another client saved first: keep only the roles edited here, take the rest from it.
            if let latest = try? await client.modelRoles() {
                if let base = loaded?.roles {
                    for role in [\ModelRoles.executor, \.fast, \.planner] where draft[keyPath: role] == base[keyPath: role] {
                        self.draft?[keyPath: role] = latest[keyPath: role]
                    }
                }
                loaded?.roles = latest
                self.draft?.version = latest.version
                saveError = "角色路由已被其他客户端更新。已加载最新版本（v\(latest.version)），请核对后重新保存。"
            } else {
                saveError = "角色路由配置版本冲突，请重新加载后重试。"
            }
        } catch {
            saveError = "保存角色路由失败：" + errorText(error)
        }
    }
}
