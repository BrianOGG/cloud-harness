import Foundation

/// The editable state of the model service form.
struct ProviderDraft: Identifiable {
    let id: String
    let saved: CustomProvider?
    var name: String
    /// A key typed for one service must not reach another, and the catalog describes the old endpoint.
    var baseURL: String {
        didSet {
            guard Self.endpoint(baseURL) != Self.endpoint(oldValue) else { return }
            if let old = Self.origin(oldValue), old != origin { key = "" }
            catalog = []
            fetchedAt = nil
        }
    }
    var key = ""
    var model: String
    var proto: ProviderProtocol
    var manualProtocol: Bool
    var catalog: [CatalogModel]
    var fetchedAt: String?
    var enabled: [String]

    init(_ provider: CustomProvider?) {
        saved = provider
        id = provider?.id ?? UUID().uuidString.lowercased()
        name = provider?.name ?? ""
        baseURL = provider?.baseUrl ?? ""
        model = provider?.model ?? ""
        proto = ProviderProtocol(rawValue: provider?.protocol ?? "") ?? .openai
        manualProtocol = provider?.protocolSource == "manual"
        catalog = provider?.catalog ?? []
        fetchedAt = provider?.catalogFetchedAt
        enabled = provider?.enabled ?? []
    }

    /// The address as serve stores it: without surrounding spaces or trailing slashes.
    static func endpoint(_ text: String) -> String {
        var text = text.trimmingCharacters(in: .whitespaces)
        while text.hasSuffix("/") { text.removeLast() }
        return text
    }

    /// Scheme, host and effective port; serve keeps a saved key only for the same origin.
    static func origin(_ text: String) -> String? {
        guard let url = URLComponents(string: text.trimmingCharacters(in: .whitespaces)),
              let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https",
              let host = url.host?.lowercased(), !host.isEmpty else { return nil }
        return "\(scheme)://\(host):\(url.port ?? (scheme == "https" ? 443 : 80))"
    }

    var origin: String? { Self.origin(baseURL) }

    var keyRequired: Bool {
        guard let saved else { return true }
        return saved.hasApiKey && (origin == nil || origin != Self.origin(saved.baseUrl))
    }

    var canDetect: Bool { origin != nil && !(key.isEmpty && keyRequired) }

    /// Enabled and default ids first, then the fetched catalog.
    var choices: [CatalogModel] {
        let known = Dictionary(catalog.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let ids = CustomProvider.unique(enabled + (model.isEmpty ? [] : [model]) + catalog.map(\.id))
        return ids.map { known[$0] ?? CatalogModel(id: $0) }
    }

    func isEnabled(_ id: String) -> Bool { id == model || enabled.contains(id) }

    mutating func setEnabled(_ id: String, _ on: Bool) {
        if on {
            if !enabled.contains(id) { enabled.append(id) }
            if model.isEmpty { model = id }
        } else if id != model {
            enabled.removeAll { $0 == id }
        }
    }

    /// Returns a message when the id cannot be enabled.
    mutating func add(_ raw: String) -> String? {
        let id = raw.trimmingCharacters(in: .whitespaces)
        if id.isEmpty || id.count > 200 { return "请输入模型 ID。" }
        if let existing = catalog.first(where: { $0.id == id }), !existing.isChat { return "该模型不是对话模型，无法启用。" }
        setEnabled(id, true)
        return nil
    }

    mutating func apply(_ result: ModelDetection) {
        proto = ProviderProtocol(rawValue: result.protocol) ?? proto
        let manual = Dictionary(
            catalog.filter { $0.specSource == "manual" }.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first }
        )
        let listed = Set(result.models.map(\.id))
        // A model the service no longer lists but that stays enabled keeps its hand-set specs.
        let kept = catalog.filter { $0.specSource == "manual" && !listed.contains($0.id) && isEnabled($0.id) }
        // serve accepts at most 1000 catalog entries; the kept ones go first so they survive the cut.
        catalog = Array((kept + result.models.map { manual[$0.id] ?? $0 }).prefix(1000))
        fetchedAt = result.fetchedAt
        if model.isEmpty, let first = result.models.first(where: \.isChat) { setEnabled(first.id, true) }
    }

    var detectInput: DetectInput {
        DetectInput(
            baseUrl: baseURL, apiKey: key.isEmpty ? nil : key,
            providerId: key.isEmpty ? saved?.id : nil,
            protocol: manualProtocol ? proto.rawValue : nil
        )
    }

    enum Invalid: Error, Equatable {
        case message(String)
    }

    func input() throws -> ProviderInput {
        let chat = enabled.filter { id in catalog.first { $0.id == id }?.isChat ?? true }
        guard !model.isEmpty, chat.contains(model) else {
            let nonChat = catalog.first { $0.id == model }.map { !$0.isChat } ?? false
            throw Invalid.message(nonChat ? "默认模型不是对话模型，请选择对话模型。" : "请先启用模型并设为默认。")
        }
        return ProviderInput(
            id: id, name: name.trimmingCharacters(in: .whitespaces),
            baseUrl: baseURL.trimmingCharacters(in: .whitespaces), model: model,
            apiKey: key.isEmpty ? nil : key, protocol: proto.rawValue,
            protocolSource: manualProtocol ? "manual" : "auto",
            models: CustomProvider.unique([model] + chat), catalog: catalog, catalogFetchedAt: fetchedAt
        )
    }
}
