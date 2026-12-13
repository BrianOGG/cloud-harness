import Foundation

struct Conversation: Decodable, Identifiable {
    let id: String
    let title: String?
    let workspace: String?
    let archivedAt: String?
    let updatedAt: String
    let latestRunStatus: String?

    var label: String {
        if let title, !title.isEmpty { return title }
        return "对话 · " + String(id.suffix(6))
    }
}

struct Model: Decodable, Identifiable {
    let id: String
    let name: String
    let model: String
    let displayName: String?
    let legacyId: String?
    let category: String?
    let provider: String?
    let providerId: String?
    let providerName: String?
    let thinking: String?
    let reasoningType: String?
    let reasoningValues: [String]?

    var source: String { providerName ?? provider ?? name }
    var toggleOnly: Bool { thinking == "supported" && reasoningType == "toggle" }

    var efforts: [Effort] {
        if thinking == "unsupported" { return [] }
        if toggleOnly { return [.off, .standard] }
        guard thinking == "supported", reasoningType == "effort" else {
            return [.standard, .off, .low, .medium, .high]
        }
        let values = Set(reasoningValues ?? [])
        return Effort.allCases.filter {
            $0 == .standard || values.contains($0.rawValue) || ($0 == .off && values.contains("none"))
        }
    }

    func effortLabel(_ effort: Effort) -> String {
        if toggleOnly { return effort == .off ? "关闭" : "开启" }
        if effort == .low && !efforts.contains(.low) && efforts.contains(.minimal) { return "极低" }
        return efforts.contains(effort) ? effort.label : "默认"
    }

    var label: String {
        if let displayName, !displayName.isEmpty { return displayName }
        return model.isEmpty ? name : model
    }
}

enum Effort: String, CaseIterable {
    case standard = "default"
    case off, minimal, low, medium, high, xhigh, max

    var label: String {
        switch self {
        case .standard: "默认"
        case .off: "关闭"
        case .minimal: "极低"
        case .low: "低"
        case .medium: "中"
        case .high: "高"
        case .xhigh: "超高"
        case .max: "最高"
        }
    }
}

struct Workspaces: Decodable {
    struct Root: Decodable { let path: String }
    struct Recent: Decodable {
        let path: String
        let exists: Bool
    }

    let roots: [Root]?
    let recent: [Recent]?
    let `default`: String

    var paths: [String] {
        let candidates = [self.default] + (recent ?? []).filter(\.exists).map(\.path) + (roots ?? []).map(\.path)
        var seen: Set<String> = []
        return candidates.filter { !$0.isEmpty && seen.insert($0).inserted }
    }
}

struct Preferences: Decodable {
    let modelId: String
    let reasoningEffort: String?
    let approvalMode: String
    let workMode: String?
}

struct Message: Decodable, Identifiable {
    let id: String
    let sessionId: String
    let createdAt: String
    let runId: String?
    var turnId: String?
    let role: String
    let kind: String
    let content: String
    let status: String
}

struct Run: Decodable, Identifiable {
    let id: String
    let turnId: String?
    let parentId: String?
    let status: String
    let waitReason: String?
    let question: String?
    var pendingInvocation: Invocation?
    let workspace: String?
    let version: Int

    var active: Bool { status == "RUNNING" || status == "WAITING" }
    var waiting: Bool { status == "WAITING" }
}

struct Invocation: Decodable {
    let invocationId: String
    let tool: String
    let argsSummary: String
    let resources: [String]?
    let warnings: [String]?
    var details: String?
}
