import Foundation

struct SessionView: Codable, Identifiable, Hashable {
    let id: String
    var title: String?
    var workspace: String?
    var updatedAt: String
    var archivedAt: String?
    var runCount: Int
    var latestRunStatus: String?

    enum CodingKeys: String, CodingKey {
        case id, title, workspace
        case updatedAt = "updated_at", archivedAt = "archived_at"
        case runCount = "run_count", latestRunStatus = "latest_run_status"
    }
}

struct SessionMessage: Codable, Identifiable, Hashable {
    let id: String
    let runId: String?
    let role: String
    let kind: String
    let status: String
    let content: String

    enum CodingKeys: String, CodingKey {
        case id, role, kind, status, content
        case runId = "run_id"
    }
}

struct MessagesPage: Codable {
    let messages: [SessionMessage]
}

struct PendingInvocation: Codable, Hashable {
    var name: String?
    var tool: String?
    var argsSummary: String?
    var resources: [String]?

    enum CodingKeys: String, CodingKey {
        case name, tool, resources
        case argsSummary = "args_summary"
    }

    var operation: String {
        let label = name ?? tool ?? "工具调用"
        if let target = resources?.first, !target.isEmpty { return label + " · " + target }
        if let summary = argsSummary, !summary.isEmpty { return label + " · " + summary }
        return label
    }
}

struct RunError: Codable, Hashable {
    var message: String?
}

struct RunView: Codable, Identifiable, Hashable {
    let id: String
    let sessionId: String
    var parentId: String?
    var status: String
    var waitReason: String?
    var question: String?
    var pendingInvocation: PendingInvocation?
    var planMode: Bool?
    var error: RunError?

    enum CodingKeys: String, CodingKey {
        case id, status, question, error
        case sessionId = "session_id", parentId = "parent_id", waitReason = "wait_reason"
        case pendingInvocation = "pending_invocation", planMode = "plan_mode"
    }

    var active: Bool { status == "RUNNING" || status == "WAITING" }
}

struct ModelOption: Codable, Identifiable, Hashable {
    let id: String
    let name: String
    var displayName: String?
    var providerName: String?

    enum CodingKeys: String, CodingKey {
        case id, name
        case displayName = "display_name", providerName = "provider_name"
    }

    var label: String { displayName ?? name }
}

struct SessionPreferences: Codable, Hashable {
    var approvalMode: String
    var modelId: String
    var reasoningEffort: String?

    enum CodingKeys: String, CodingKey {
        case approvalMode = "approval_mode", modelId = "model_id", reasoningEffort = "reasoning_effort"
    }
}

struct ApprovalMode: Identifiable, Hashable {
    let id: String
    let label: String
    let detail: String

    static let all = [
        ApprovalMode(id: "ask", label: "按策略确认", detail: "按已有规则询问或拒绝。"),
        ApprovalMode(id: "safe", label: "读取自动", detail: "读文件和查看 Git 自动执行，写入和命令仍需确认。"),
        ApprovalMode(id: "workspace-write", label: "工作区自动", detail: "工作区内读写自动执行，命令仍需确认。"),
        ApprovalMode(id: "full-auto", label: "完全自主", detail: "自动执行本会询问的调用；拒绝规则仍生效。"),
    ]
}

struct ServerEvent {
    let seq: Int
    let type: String
    let data: String
}
