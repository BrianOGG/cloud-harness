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

    /// Speech, embedding, image and similar models cannot serve a conversation.
    var isChat: Bool {
        if let category, !category.isEmpty { return category != "other" }
        let text = id + " " + (displayName ?? "")
        return text.range(
            of: "tts|asr|realtime|real-time|whisper|embedding|embed-|image|video|router|rerank|transcrib|speech",
            options: [.regularExpression, .caseInsensitive]
        ) == nil
    }

    var specs: [String] {
        var parts: [String] = []
        if let contextWindow, contextWindow > 0 { parts.append("上下文 " + Format.compact(contextWindow)) }
        if let maxOutputTokens, maxOutputTokens > 0 { parts.append("输出 " + Format.compact(maxOutputTokens)) }
        if thinking == "supported" { parts.append("思考") }
        if inputModalities?.contains("image") == true { parts.append("图片") }
        return parts
    }
}

enum ProviderProtocol: String, CaseIterable, Identifiable {
    case openai, anthropic, gemini

    var id: String { rawValue }
    var label: String {
        switch self {
        case .openai: "OpenAI 兼容"
        case .anthropic: "Anthropic"
        case .gemini: "Gemini"
        }
    }

    static func label(_ raw: String?) -> String { (ProviderProtocol(rawValue: raw ?? "") ?? .openai).label }
}

struct CustomProvider: Decodable, Identifiable, Hashable {
    let id: String
    var name: String
    var baseUrl: String
    var model: String
    var hasApiKey: Bool
    var `protocol`: String?
    var protocolSource: String?
    var models: [String]?
    var catalog: [CatalogModel]?
    var catalogFetchedAt: String?

    /// Enabled model ids; the default is always one of them.
    var enabled: [String] { Self.unique((models ?? []) + (model.isEmpty ? [] : [model])) }

    static func unique(_ ids: [String]) -> [String] {
        var seen = Set<String>()
        return ids.filter { seen.insert($0).inserted }
    }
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

struct DetectInput: Encodable, Equatable {
    var baseUrl: String
    var apiKey: String?
    var providerId: String?
    var `protocol`: String?
}

struct ModelDetection: Decodable {
    var `protocol`: String
    var models: [CatalogModel]
    var fetchedAt: String?
    var alternatives: [String]?
}

struct ProviderTest: Decodable {
    var ok: Bool
    var modelAvailable: Bool
}

struct ModelRoleConfig: Codable, Hashable {
    var modelId: String
    var fallbackModelId: String
}

struct ModelRoles: Codable, Hashable {
    var version: Int
    var executor: ModelRoleConfig
    var fast: ModelRoleConfig
    var planner: ModelRoleConfig
}

struct UsageSummary: Decodable, Hashable {
    var totalTokens: Int
    var inputTokens: Int
    var outputTokens: Int
    var cachedTokens: Int
    var reasoningTokens: Int
    var cacheHitRate: Double?
    var modelCalls: Int
    var activeDays: Int
    var currentStreak: Int
    var longestStreak: Int
    var peakDay: String?
    var peakDayTokens: Int
    var avgOutputTokPerSec: Double?
    var estimatedCostUsd: Double?
}

struct UsageDay: Decodable, Identifiable, Hashable {
    var date: String
    var totalTokens: Int
    var inputTokens: Int
    var outputTokens: Int
    var modelCalls: Int
    var estimatedCostUsd: Double?

    var id: String { date }
    var day: Date? { Format.day.date(from: date) }
}

struct UsageModel: Decodable, Identifiable, Hashable {
    var model: String
    var provider: String?
    var providerName: String?
    var totalTokens: Int
    var inputTokens: Int
    var outputTokens: Int
    var cachedTokens: Int
    var modelCalls: Int
    var avgOutputTokPerSec: Double?
    var estimatedCostUsd: Double?
    var share: Double

    var id: String { model + "\u{0}" + (provider ?? "") }
    var providerLabel: String {
        let name = providerName?.trimmingCharacters(in: .whitespaces) ?? ""
        return name.isEmpty ? (provider ?? "") : name
    }
}

struct UsageAnalytics: Decodable, Hashable {
    var days: Int
    var startDate: String
    var endDate: String
    var availableModels: [String]
    var summary: UsageSummary
    var daily: [UsageDay]
    var byModel: [UsageModel]
}

struct StatsView: Decodable, Hashable {
    struct Usage: Decodable, Hashable {
        var inputTokens: Int
        var outputTokens: Int
        var cachedTokens: Int
        var cacheHitRate: Double
        var cacheReported: Bool?
        var cost: Double?
    }
    struct Budget: Decodable, Hashable {
        var modelUsed: Int
        var modelMax: Int
        var toolUsed: Int
        var toolMax: Int
    }
    struct Policy: Decodable, Hashable {
        var allow: Int
        var ask: Int
        var deny: Int
    }
    struct Hooks: Decodable, Hashable {
        var total: Int
        var warnings: Int
        var blocked: Int
    }
    struct RecentError: Decodable, Hashable {
        var runId: String
        var sessionId: String
        var type: String
        var message: String
        var at: String
    }

    var sessions: Int
    var runs: Int
    var events: Int
    var activeRuns: Int
    var failedRuns: Int
    var modelCalls: Int
    var usage: Usage
    var budget: Budget
    var policy: Policy
    var hooks: Hooks
    var recentErrors: [RecentError]?
}

struct DoctorCheck: Decodable, Identifiable, Hashable {
    var name: String
    var status: String
    var detail: String
    var runId: String?

    var id: String { name }
}

enum Format {
    static let day: DateFormatter = {
        let formatter = DateFormatter()
        formatter.calendar = Calendar(identifier: .gregorian)
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.dateFormat = "yyyy-MM-dd"
        return formatter
    }()

    static func integer(_ value: Int) -> String { value.formatted(.number.locale(Locale(identifier: "en_US"))) }

    static func compact(_ value: Int) -> String {
        switch abs(value) {
        case 1_000_000...: trimmed(Double(value) / 1_000_000) + "M"
        case 1_000...: trimmed(Double(value) / 1_000) + "K"
        default: String(value)
        }
    }

    static func cost(_ value: Double?) -> String {
        guard let value else { return "未知" }
        return "$" + String(format: value != 0 && abs(value) < 1 ? "%.4f" : "%.2f", value)
    }

    static func percent(_ value: Double?) -> String {
        guard let value else { return "未上报" }
        return String(format: "%.1f%%", value * 100)
    }

    static func speed(_ value: Double?) -> String {
        guard let value, value > 0 else { return "—" }
        return String(format: "%.1f tok/s", value)
    }

    private static func trimmed(_ value: Double) -> String {
        let text = String(format: "%.1f", value)
        return text.hasSuffix(".0") ? String(text.dropLast(2)) : text
    }
}
