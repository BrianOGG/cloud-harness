import SwiftUI

/// Sheet for adding or editing one model service.
struct ProviderEditor: View {
    let provider: CustomProvider?
    let model: ProvidersModel
    let close: () -> Void

    @State private var name: String
    @State private var baseURL: String
    @State private var key = ""
    @State private var proto: String
    @State private var source: String
    @State private var catalog: [CatalogModel]
    @State private var fetchedAt: String?
    @State private var enabled: [String]

    @State private var modelQuery = ""
    @State private var detecting = false
    @State private var detected = false
    @State private var detectError: String?
    @State private var alternatives: [String] = []
    @State private var specOpen: String?
    @State private var showOther = false
    @State private var error: String?
    @State private var saving = false
    /// Bumped whenever the inputs change so late detection results are dropped.
    @State private var generation = 0

    init(provider: CustomProvider?, model: ProvidersModel, close: @escaping () -> Void) {
        self.provider = provider
        self.model = model
        self.close = close
        _name = State(initialValue: provider?.name ?? "")
        _baseURL = State(initialValue: provider?.baseUrl ?? "")
        _proto = State(initialValue: provider?.protocol ?? "openai")
        _source = State(initialValue: provider?.protocolSource ?? "auto")
        _catalog = State(initialValue: provider?.catalog ?? [])
        _fetchedAt = State(initialValue: provider?.catalogFetchedAt)
        _enabled = State(initialValue: provider?.enabledIDs ?? [])

    }

    private static func origin(_ text: String) -> String? {
        guard let url = URL(string: text.trimmingCharacters(in: .whitespaces)), let scheme = url.scheme?.lowercased(),
              scheme == "http" || scheme == "https", let host = url.host, !host.isEmpty else { return nil }
        return scheme + "://" + host.lowercased() + (url.port.map { ":\($0)" } ?? "")
    }

    private var origin: String? { Self.origin(baseURL) }
    private var needsNewKey: Bool { provider?.hasApiKey == true && (origin == nil || origin != Self.origin(provider?.baseUrl ?? "")) }
    private var keyRequired: Bool { provider == nil || needsNewKey }
    private var canDetect: Bool { origin != nil && !(key.isEmpty && keyRequired) && !saving && !detecting }

    private var keyPrompt: String {
        if needsNewKey { return "服务来源已更改，请输入新密钥" }
        if provider?.hasApiKey == true { return "已保存；留空保留原值" }
        return keyRequired ? "输入 API key" : "可留空"
    }

    private var choices: [CatalogModel] {
        var seen = Set<String>(), result: [CatalogModel] = []
        let listed = enabled.map { CatalogModel(id: $0) }
        for item in listed + catalog {
            if seen.insert(item.id).inserted { result.append(item) }
            else if let index = result.firstIndex(where: { $0.id == item.id }) { result[index] = item }
        }
        let text = modelQuery.trimmingCharacters(in: .whitespaces).lowercased()
        return text.isEmpty ? result : result.filter { ($0.id + " " + ($0.displayName ?? "")).lowercased().contains(text) }
    }

    var body: some View {
        let all = choices
        let chat = all.filter { !$0.isOther }, other = all.filter(\.isOther)
        VStack(spacing: 0) {
            Form {
                Section(provider == nil ? "添加模型服务" : "编辑模型服务") {
                    TextField("显示名称", text: $name, prompt: Text("例如 OpenAI")).formField("显示名称")
                    TextField("Base URL", text: $baseURL, prompt: Text("https://api.example.com/v1")).formField("Base URL")
                        .help("仅支持 HTTPS 或本机回环 HTTP")
                        .onChange(of: baseURL) { old, new in
                            invalidate()
                            if let previous = Self.origin(old), Self.origin(new) != previous { key = "" }
                            catalog = []
                            fetchedAt = nil
                        }
                        .onSubmit { Task { await detect() } }
                    SecureField("API key", text: $key, prompt: Text(keyPrompt)).formField("API key")
                        .onChange(of: key) { _, _ in invalidate() }
                        .onSubmit { Task { await detect() } }
                    HStack {
                        ProviderChoice(title: "协议", options: ModelSpec.protocols, selection: Binding(get: { proto }, set: { value in
                            invalidate()
                            proto = value
                            source = "manual"
                            catalog = []
                            fetchedAt = nil
                        }))
                        .help(alternatives.isEmpty ? "可手动更改自动识别结果" : "该服务也兼容 " + alternatives.map { ModelSpec.protocolName($0) }.joined(separator: "、") + "；可手动更改")
                        Button(detecting ? "识别中…" : "识别") { Task { await detect() } }
                            .disabled(!canDetect).help("识别协议并读取模型目录")
                    }
                    if detected { Text((source == "auto" ? "已识别：" : "已选择：") + ModelSpec.protocolName(proto)).font(.callout).foregroundStyle(.secondary) }
                    if let detectError { Text(detectError).font(.callout).foregroundStyle(.red) }
                }
                Section("模型") {
                    HStack {
                        TextField("模型", text: $modelQuery, prompt: Text("搜索名称或输入模型 ID"))
                            .labelsHidden().textFieldStyle(.roundedBorder).onSubmit(addModel)
                        Button("添加并勾选", action: addModel).disabled(modelQuery.trimmingCharacters(in: .whitespaces).isEmpty)
                    }
                    if all.isEmpty {
                        Text(modelQuery.isEmpty ? "识别模型目录或输入模型 ID 添加。" : "没有匹配的模型，可添加此 ID。").foregroundStyle(.secondary)
                    }
                    ForEach(chat) { row($0) }
                    if !other.isEmpty {
                        DisclosureGroup("其他（\(other.count)）", isExpanded: $showOther) { ForEach(other) { row($0) } }
                    }
                }
            }
            .formStyle(.grouped)
            .disabled(saving)
            Divider()
            HStack {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red).font(.callout).lineLimit(2) }
                Spacer()
                Button("取消", role: .cancel, action: close).keyboardShortcut(.cancelAction)
                Button(saving ? "保存中…" : "保存模型服务") { Task { await save() } }
                    .keyboardShortcut(.defaultAction)
                    .disabled(saving || name.trimmingCharacters(in: .whitespaces).isEmpty || origin == nil || (key.isEmpty && keyRequired))
            }
            .padding(12)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    @ViewBuilder private func row(_ item: CatalogModel) -> some View {
        let nonChat = item.isOther
        let isEnabled = enabled.contains(item.id)
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline) {
                Toggle(isOn: Binding(get: { isEnabled }, set: { on in
                    guard !nonChat else { return }
                    generation += 1
                    detecting = false
                    if on { if !enabled.contains(item.id) { enabled.append(item.id) } }
                    else { enabled.removeAll { $0 == item.id }; if specOpen == item.id { specOpen = nil } }
                })) {
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(item.title)
                            if item.title != item.id { Text(item.id).font(.caption.monospaced()).foregroundStyle(.secondary) }
                            if nonChat { Text("非对话模型，不可启用").font(.caption).foregroundStyle(.secondary) }
                        }
                        ModelSpecTags(item: item)
                    }
                }
                .toggleStyle(.checkbox)
                .disabled(nonChat)
                .accessibilityLabel("启用 " + item.id)
                Spacer()
                if isEnabled && !nonChat {
                    Button("规格") { specOpen = specOpen == item.id ? nil : item.id }.controlSize(.small).help("配置 \(item.id) 规格")
                }
            }
            if isEnabled && !nonChat && specOpen == item.id {
                ModelSpecEditor(item: item, change: upsert) { enrich(item.id, force: true) }
            }
        }
    }

    private func invalidate() {
        generation += 1
        detected = false
        detecting = false
        detectError = nil
        alternatives = []
    }

    private func upsert(_ item: CatalogModel) {
        if let index = catalog.firstIndex(where: { $0.id == item.id }) { catalog[index] = item } else { catalog.append(item) }
    }

    private func enrich(_ id: String, force: Bool = false) {
        let identity = generation
        Task {
            guard let found = try? await model.store.api.enrichModel(id, baseURL: baseURL, protocol: proto), identity == generation else { return }
            if let index = catalog.firstIndex(where: { $0.id == id }) {
                if force || catalog[index].specSource != "manual" { catalog[index] = found }
            } else { catalog.append(found) }
        }
    }

    private func detect() async {
        guard canDetect else { return }
        generation += 1
        let identity = generation
        detecting = true
        detectError = nil
        do {
            let result = try await model.store.api.detectProvider(baseURL: baseURL, apiKey: key, providerID: provider?.id, protocol: source == "manual" ? proto : nil)
            guard identity == generation else { return }
            proto = result.protocol
            let manual = Dictionary(catalog.filter { $0.specSource == "manual" }.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
            let models = result.models ?? []
            // Manual overrides of enabled models survive even when the provider no longer lists them.
            let listed = Set(models.map(\.id))
            catalog = models.map { manual[$0.id] ?? $0 }
                + catalog.filter { $0.specSource == "manual" && !listed.contains($0.id) && enabled.contains($0.id) }
            fetchedAt = result.fetchedAt
            detected = true
            alternatives = result.alternatives ?? []
        } catch {
            if identity == generation { detectError = "\(settingsErrorText(error))。可手填模型名并保存。" }
        }
        if identity == generation { detecting = false }
    }

    private func addModel() {
        let id = modelQuery.trimmingCharacters(in: .whitespaces)
        guard !id.isEmpty, id.count <= 200 else { return }
        let existing = catalog.first { $0.id == id }
        if existing?.isOther == true { error = "该模型不是对话模型，无法启用。"; return }
        generation += 1
        detecting = false
        error = nil
        if !enabled.contains(id) { enabled.append(id) }
        modelQuery = ""
        if existing?.hasAnySpec != true { enrich(id) }
    }

    private func save() async {
        guard !saving, !(key.isEmpty && keyRequired) else { return }
        let models = enabled.filter { id in catalog.first { $0.id == id }?.isOther != true }
        guard let first = models.first else {
            error = "请至少启用一个对话模型。"
            return
        }
        generation += 1
        detecting = false
        error = nil
        saving = true
        defer { saving = false }
        // The store accepts at most 1000 catalog entries; enabled models and manual overrides are kept first.
        var saved = catalog
        if saved.count > 1000 {
            let kept = Set(models).union(saved.filter { $0.specSource == "manual" }.map(\.id))
            let extra = saved.filter { !kept.contains($0.id) }.prefix(max(0, 1000 - saved.filter { kept.contains($0.id) }.count))
            let allowed = kept.union(extra.map(\.id))
            saved = Array(saved.filter { allowed.contains($0.id) }.prefix(1000))
        }
        let value = ProviderInput(id: provider?.id ?? UUID().uuidString.lowercased(), name: name.trimmingCharacters(in: .whitespaces),
                                  baseUrl: baseURL.trimmingCharacters(in: .whitespaces), model: first, apiKey: key.isEmpty ? nil : key,
                                  protocol: proto, protocolSource: source, models: models, catalog: saved, catalogFetchedAt: fetchedAt)
        do {
            try await model.save(value)
            key = ""
            close()
        } catch { self.error = settingsErrorText(error) }
    }
}

/// Manual override of what the catalog says about one model.
private struct ModelSpecEditor: View {
    let item: CatalogModel
    let change: (CatalogModel) -> Void
    let reset: () -> Void

    private var reasoningMode: String {
        if item.thinking == "unsupported" { return "unsupported" }
        if item.thinking == "supported" { return item.reasoningType == "toggle" ? "toggle" : "effort" }
        return "unknown"
    }

    private func update(_ edit: (inout CatalogModel) -> Void) {
        var next = item
        edit(&next)
        next.specSource = "manual"
        change(next)
    }

    private func tokens(_ label: String, _ path: WritableKeyPath<CatalogModel, Int?>, prompt: String) -> some View {
        let text = Binding<String>(get: { item[keyPath: path].map(String.init) ?? "" }, set: { raw in
            let value = Int(raw.filter(\.isNumber)) ?? 0
            update { $0[keyPath: path] = value > 0 ? min(value, 100_000_000) : nil }
        })
        let limit = SettingsFormat.tokenLimit(item[keyPath: path])
        return LabeledContent(label + (limit.isEmpty ? "" : "（\(limit)）")) {
            TextField(label, text: text, prompt: Text(prompt)).labelsHidden().frame(width: 140).monospacedDigit()
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text("模型规格").font(.subheadline.weight(.semibold))
                if !item.sourceLabel.isEmpty { Text("来源：" + item.sourceLabel).font(.caption).foregroundStyle(.secondary) }
                Spacer()
                Button("重新匹配", systemImage: "arrow.clockwise", action: reset).controlSize(.small)
            }
            tokens("上下文窗口", \.contextWindow, prompt: "例如 200000")
            tokens("最大输出", \.maxOutputTokens, prompt: "例如 65536")
            LabeledContent("输入模态") {
                HStack {
                    ForEach(ModelSpec.modalities, id: \.id) { option in
                        Toggle(option.label, isOn: Binding(get: { item.inputModalities?.contains(option.id) == true }, set: { on in
                            update { next in
                                var values = next.inputModalities ?? []
                                if !values.contains("text") { values.insert("text", at: 0) }
                                values.removeAll { $0 == option.id }
                                if on { values.append(option.id) }
                                next.inputModalities = values
                            }
                        })).toggleStyle(.button)
                    }
                }
            }
            LabeledContent("思考能力") {
                SettingsSegments(title: "思考能力", selection: Binding(get: { reasoningMode }, set: { mode in
                    update { next in
                        switch mode {
                        case "unsupported": next.thinking = "unsupported"; next.reasoningType = nil; next.reasoningValues = nil
                        case "toggle": next.thinking = "supported"; next.reasoningType = "toggle"; next.reasoningValues = nil
                        case "effort":
                            next.thinking = "supported"; next.reasoningType = "effort"
                            if next.reasoningValues?.isEmpty != false { next.reasoningValues = ["low", "medium", "high"] }
                        default: next.thinking = "unknown"; next.reasoningType = nil; next.reasoningValues = nil
                        }
                    }
                }), options: [
                    ("unknown", "自动"), ("unsupported", "不支持"), ("toggle", "开关"), ("effort", "多档位")
                ])
            }
            if reasoningMode == "effort" {
                LabeledContent("思考档位") {
                    HStack {
                        ForEach(ModelSpec.efforts, id: \.id) { option in
                            Toggle(option.label, isOn: Binding(get: { item.reasoningValues?.contains(option.id) == true }, set: { on in
                                update { next in
                                    var chosen = Set(next.reasoningValues ?? [])
                                    if on { chosen.insert(option.id) } else { chosen.remove(option.id) }
                                    let ordered = ModelSpec.efforts.map(\.id).filter(chosen.contains)
                                    next.thinking = "supported"
                                    next.reasoningType = "effort"
                                    next.reasoningValues = ordered.isEmpty ? nil : ordered
                                }
                            })).toggleStyle(.button)
                        }
                    }
                }
            }
        }
        .controlSize(.small)
        .padding(10)
        .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
    }
}
