import SwiftUI

struct ProvidersView: View {
    let client: APIClient
    @State private var providers: [CustomProvider]?
    @State private var error: String?
    @State private var actionError: String?
    @State private var checks: [String: String] = [:]
    @State private var busy: Set<String> = []
    @State private var editing: ProviderDraft?
    @State private var deleting: CustomProvider?

    var body: some View {
        Loadable(value: providers, error: error, retry: load) { providers in
            List {
                if let actionError {
                    Section { Text(actionError).foregroundStyle(.red).font(.callout) }
                }
                if providers.isEmpty {
                    ContentUnavailableView {
                        Label("还没有自定义模型服务", systemImage: "server.rack")
                    } description: {
                        Text("接入服务并启用模型后，就能在对话中切换模型。")
                    } actions: {
                        Button("添加模型服务") { editing = ProviderDraft(nil) }.buttonStyle(.borderedProminent)
                    }
                    .listRowBackground(Color.clear)
                }
                ForEach(providers) { provider in
                    Section { card(provider) }
                }
            }
            .refreshable { await load() }
        }
        .navigationTitle("模型服务")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button("添加", systemImage: "plus") { editing = ProviderDraft(nil) }
                    .accessibilityIdentifier("provider-add")
            }
        }
        .sheet(item: $editing) { draft in
            ProviderFormView(client: client, draft: draft) { saved in
                checks[saved.id] = nil
                await load()
            }
        }
        .confirmationDialog(
            "删除「\(deleting?.name ?? "")」？", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }),
            titleVisibility: .visible, presenting: deleting
        ) { provider in
            Button("删除", role: .destructive) { Task { await remove(provider) } }
        } message: { _ in
            Text("正在使用这个服务的会话需要重新选择模型。")
        }
        .task { await load() }
    }

    @ViewBuilder
    private func card(_ provider: CustomProvider) -> some View {
        let specs = Dictionary((provider.catalog ?? []).map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        VStack(alignment: .leading, spacing: 4) {
            Text(provider.name).font(.headline)
            Text("\(ProviderProtocol.label(provider.protocol)) · \(provider.enabled.count) 个模型")
                .font(.caption).foregroundStyle(.secondary)
        }
        LabeledContent("地址") { Text(provider.baseUrl).font(.callout).lineLimit(2).multilineTextAlignment(.trailing) }
        LabeledContent("密钥", value: provider.hasApiKey ? "已配置" : "未配置")
        ForEach(provider.enabled, id: \.self) { id in
            let spec = specs[id] ?? CatalogModel(id: id)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(spec.title).font(.callout)
                    if id == provider.model { Tag(text: "默认") }
                }
                if spec.title != id { Text(id).font(.caption.monospaced()).foregroundStyle(.secondary) }
                if !spec.specs.isEmpty { Text(spec.specs.joined(separator: " · ")).font(.caption).foregroundStyle(.secondary) }
            }
        }
        if let message = checks[provider.id] { Text(message).font(.callout).foregroundStyle(.secondary) }
        let working = busy.contains(provider.id)
        Button("编辑") { editing = ProviderDraft(provider) }
        Button(working ? "处理中…" : "连接检测") { Task { await test(provider) } }.disabled(working)
        Button("刷新模型列表") { Task { await refresh(provider) } }.disabled(working)
        Button("删除", role: .destructive) { deleting = provider }
    }

    private func load() async {
        do {
            providers = try await client.listProviders()
            error = nil
        } catch {
            if providers == nil { self.error = errorText(error) } else { actionError = errorText(error) }
        }
    }

    private func test(_ provider: CustomProvider) async {
        await act(provider) {
            let result = try await client.testProvider(provider.id)
            return result.modelAvailable ? "连接成功，模型已列出" : "连接成功，未列出此模型；请核对模型 ID"
        }
    }

    private func refresh(_ provider: CustomProvider) async {
        await act(provider) {
            let updated = try await client.refreshProviderModels(provider.id)
            if let index = providers?.firstIndex(where: { $0.id == updated.id }) { providers?[index] = updated }
            return "已刷新模型列表"
        }
    }

    private func act(_ provider: CustomProvider, _ work: () async throws -> String) async {
        busy.insert(provider.id)
        defer { busy.remove(provider.id) }
        do { checks[provider.id] = try await work() }
        catch { checks[provider.id] = errorText(error) }
    }

    private func remove(_ provider: CustomProvider) async {
        do {
            try await client.deleteProvider(provider.id)
            actionError = nil
        } catch { actionError = errorText(error) }
        await load()
    }
}

struct Tag: View {
    let text: String

    var body: some View {
        Text(text).font(.caption2.weight(.medium))
            .padding(.horizontal, 6).padding(.vertical, 2)
            .background(Color.accentColor.opacity(0.15), in: Capsule())
            .foregroundStyle(Color.accentColor)
    }
}
