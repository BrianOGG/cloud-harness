import Foundation

struct CatalogModel: Codable, Identifiable, Hashable {
    var id: String
    var displayName: String?
    var thinking: String?
    var reasoningType: String?
    var reasoningValues: [String]?
    var category: String?
    var contextWindow: Int?
    var maxOutputTokens: Int?
    var inputModalities: [String]?
    var specSource: String?

    var title: String { displayName?.isEmpty == false ? displayName! : id }

    /// Speech, embedding and other models that cannot hold a conversation.
    var isOther: Bool {
        if let category, !category.isEmpty { return category == "other" }
        let text = id + " " + (displayName ?? "")
        return text.range(of: "tts|asr|realtime|real-time|whisper|embedding|embed-|image|video|router|rerank|transcrib|speech",
                          options: [.regularExpression, .caseInsensitive]) != nil
    }

    var hasAnySpec: Bool {
        (contextWindow ?? 0) > 0 || (maxOutputTokens ?? 0) > 0 || !(inputModalities ?? []).isEmpty
            || thinking == "supported" || thinking == "unsupported"
    }

    var modalityLabels: [String] {
        guard let inputModalities, !inputModalities.isEmpty else { return [] }
        var labels: [String] = []
        for label in inputModalities.compactMap({ ModelSpec.modalityNames[$0.lowercased()] }) where !labels.contains(label) { labels.append(label) }
        if !labels.isEmpty { return labels }
        return inputModalities.contains("text") ? ["纯文本"] : []
    }

    var reasoningLabel: String {
        if thinking == "unsupported" { return "不支持思考" }
        guard thinking == "supported" else { return "" }
        if reasoningType == "toggle" { return "思考开关" }
        if reasoningType == "effort", let values = reasoningValues, !values.isEmpty {
            var levels: [String] = []
            for level in values.map({ ModelSpec.effortNames[$0] ?? $0 }) where !levels.contains(level) { levels.append(level) }
            return "思考 · " + levels.joined(separator: "/")
        }
        return "支持思考"
    }

    var sourceLabel: String {
        switch specSource {
        case "provider": return "供应商接口"
        case "models.dev": return "models.dev"
        case "mixed": return "接口 + models.dev"
        case "manual": return "手动配置"
        default: return ""
        }
    }
}

enum ModelSpec {
    static let modalities: [(id: String, label: String)] = [("image", "图片"), ("video", "视频"), ("audio", "音频"), ("pdf", "PDF")]
    static let modalityNames = Dictionary(uniqueKeysWithValues: modalities.map { ($0.id, $0.label) })
    static let efforts: [(id: String, label: String)] = [("none", "关"), ("low", "低"), ("medium", "中"), ("high", "高"), ("xhigh", "超高"), ("max", "最高")]
    static let effortNames = ["off": "关", "none": "关", "minimal": "极低", "low": "低", "medium": "中", "high": "高", "xhigh": "超高", "max": "最高"]
    static let protocols: [(id: String, label: String)] = [("openai", "OpenAI 兼容"), ("anthropic", "Anthropic"), ("gemini", "Gemini")]
    static func protocolName(_ id: String?) -> String { protocols.first { $0.id == (id ?? "openai") }?.label ?? (id ?? "") }
}

struct CustomProvider: Codable, Identifiable, Hashable {
    var id: String
    var name: String
    var baseUrl: String
    var model: String
    var hasApiKey: Bool
    var keyStorage: String?
    var keychainAvailable: Bool?
    var `protocol`: String?
    var protocolSource: String?
    var models: [String]?
    var catalog: [CatalogModel]?
    var catalogFetchedAt: String?

    var enabledIDs: [String] {
        var ids: [String] = []
        for id in (models ?? []) + (model.isEmpty ? [] : [model]) where !ids.contains(id) { ids.append(id) }
        return ids
    }

    var keySummary: String {
        if keyStorage == "keychain" { return hasApiKey ? "已配置 · 保存在钥匙串" : "钥匙串中的密钥不可读，请编辑后重新输入" }
        guard hasApiKey else { return "未配置" }
        return keychainAvailable == true ? "已配置 · 保存在配置文件" : "已配置"
    }

    var canMoveKey: Bool { hasApiKey && keyStorage == "file" && keychainAvailable == true }
}

struct ProviderInput: Encodable {
    var id: String
    var name: String
    var baseUrl: String
    var model: String
    var apiKey: String?
    var `protocol`: String
    var protocolSource: String
    var models: [String]
    var catalog: [CatalogModel]
    var catalogFetchedAt: String?
}

struct ModelDetection: Decodable {
    var `protocol`: String
    var models: [CatalogModel]?
    var fetchedAt: String?
    var alternatives: [String]?
}

struct ProviderTestResult: Decodable {
    var ok: Bool
    var modelAvailable: Bool
}

struct RoleModel: Decodable, Identifiable, Hashable {
    var id: String
    var legacyId: String?
    var providerName: String?
    var name: String?
    var displayName: String?
    var model: String?
    var provider: String?
    var providerId: String?

    var label: String {
        if let displayName, !displayName.isEmpty { return displayName }
        if let name, let providerName, name.hasPrefix(providerName + " · ") {
            return String(name.dropFirst(providerName.count + 3))
        }
        for text in [name, model] { if let text, !text.isEmpty { return text } }
        return id
    }

    func sameProvider(_ other: RoleModel) -> Bool {
        let left = providerId ?? "", right = other.providerId ?? ""
        if !left.isEmpty || !right.isEmpty { return !left.isEmpty && left == right }
        return provider == other.provider
    }
}

struct ModelRoleConfig: Codable, Hashable {
    var modelId: String
    var fallbackModelId: String

    func alternatives(_ models: [RoleModel]) -> [RoleModel] {
        guard let primary = models.first(where: { $0.id == modelId }) else { return [] }
        return models.filter { $0.id != primary.id && primary.sameProvider($0) }
    }

    mutating func normalize(_ models: [RoleModel]) {
        if !modelId.isEmpty, !models.contains(where: { $0.id == modelId }),
           let current = models.first(where: { $0.legacyId == modelId }) { modelId = current.id }
        guard !fallbackModelId.isEmpty else { return }
        let choices = alternatives(models)
        if !choices.contains(where: { $0.id == fallbackModelId }) {
            fallbackModelId = choices.first { $0.legacyId == fallbackModelId }?.id ?? ""
        }
    }
}

struct ModelRoles: Codable, Hashable {
    var version: Int
    var executor: ModelRoleConfig
    var fast: ModelRoleConfig
    var planner: ModelRoleConfig

    static let definitions: [(key: String, label: String, detail: String, path: WritableKeyPath<ModelRoles, ModelRoleConfig>)] = [
        ("executor", "执行器", "处理工具调用与代码修改等执行任务。", \.executor),
        ("fast", "快速任务", "处理轻量、低延迟任务。", \.fast),
        ("planner", "规划器", "制定计划并拆分复杂任务。", \.planner),
    ]

    var unconfigured: Bool {
        Self.definitions.allSatisfy { self[keyPath: $0.path].modelId.isEmpty && self[keyPath: $0.path].fallbackModelId.isEmpty }
    }
}

extension APIClient {
    func providers() async throws -> [CustomProvider] { try await fetch("/v1/providers") }
    func saveProvider(_ value: ProviderInput) async throws -> CustomProvider { try await call("PUT", "/v1/providers", body: value) }
    func deleteProvider(_ id: String) async throws { try await run("DELETE", "/v1/providers/" + Self.segment(id)) }

    func detectProvider(baseURL: String, apiKey: String?, providerID: String?, protocol proto: String?) async throws -> ModelDetection {
        var body: [String: Any] = ["base_url": baseURL]
        if let apiKey, !apiKey.isEmpty { body["api_key"] = apiKey } else if let providerID { body["provider_id"] = providerID }
        if let proto { body["protocol"] = proto }
        return try await call("POST", "/v1/providers/detect", json: body)
    }

    func enrichModel(_ id: String, baseURL: String, protocol proto: String) async throws -> CatalogModel? {
        struct Enriched: Decodable { var models: [CatalogModel]? }
        var body: [String: Any] = ["protocol": proto, "models": [["id": id]]]
        if !baseURL.isEmpty { body["base_url"] = baseURL }
        let result: Enriched = try await call("POST", "/v1/providers/enrich", json: body)
        return result.models?.first { $0.id == id }
    }

    func refreshProviderModels(_ id: String) async throws -> CustomProvider {
        try await call("POST", "/v1/providers/" + Self.segment(id) + "/refresh-models")
    }

    func moveProviderKeyToKeychain(_ id: String) async throws -> CustomProvider {
        try await call("POST", "/v1/providers/" + Self.segment(id) + "/keychain")
    }

    func testProvider(_ id: String) async throws -> ProviderTestResult {
        try await call("POST", "/v1/providers/" + Self.segment(id) + "/test")
    }

    func roleModels() async throws -> [RoleModel] { try await fetch("/v1/models") }
    func modelRoles() async throws -> ModelRoles { try await fetch("/v1/settings/model-roles") }
    func saveModelRoles(_ value: ModelRoles) async throws -> ModelRoles { try await call("PUT", "/v1/settings/model-roles", body: value) }
}
