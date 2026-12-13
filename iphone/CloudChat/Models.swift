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

    var label: String {
        if let displayName, !displayName.isEmpty { return displayName }
        return model.isEmpty ? name : model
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
