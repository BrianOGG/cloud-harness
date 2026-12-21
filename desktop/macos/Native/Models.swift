import Foundation

struct SessionView: Codable, Identifiable, Hashable {
    let id: String
    var bot: Bool?
    var createdAt: String?
    var title: String?
    var workspace: String?
    var projectWorkspace: String?
    var groupPath: String? { projectWorkspace ?? workspace }
    var updatedAt: String
    var archivedAt: String?
    var runCount: Int
    var latestRunStatus: String?

    enum CodingKeys: String, CodingKey {
        case id, title, workspace, bot
        case createdAt = "created_at"
        case projectWorkspace = "project_workspace"
        case updatedAt = "updated_at", archivedAt = "archived_at"
        case runCount = "run_count", latestRunStatus = "latest_run_status"
    }
}

struct SessionMessage: Codable, Identifiable, Hashable {
    var createdAt: String?
    let id: String
    let runId: String?
    let role: String
    let kind: String
    let status: String
    let content: String

    enum CodingKeys: String, CodingKey {
        case id, role, kind, status, content
        case createdAt = "created_at"
        case runId = "run_id"
    }
}

struct MessagesPage: Codable {
    let messages: [SessionMessage]
    var nextCursor: String?

    enum CodingKeys: String, CodingKey {
        case messages
        case nextCursor = "next_cursor"
    }
}

/// Arbitrary JSON, kept so approval surfaces can show tool arguments verbatim.
enum JSONValue: Codable, Hashable {
    case null, bool(Bool), number(Double), string(String), array([JSONValue]), object([String: JSONValue])

    init(from decoder: Decoder) throws {
        let value = try decoder.singleValueContainer()
        if value.decodeNil() { self = .null }
        else if let bool = try? value.decode(Bool.self) { self = .bool(bool) }
        else if let number = try? value.decode(Double.self) { self = .number(number) }
        else if let string = try? value.decode(String.self) { self = .string(string) }
        else if let array = try? value.decode([JSONValue].self) { self = .array(array) }
        else { self = .object(try value.decode([String: JSONValue].self)) }
    }

    func encode(to encoder: Encoder) throws {
        var value = encoder.singleValueContainer()
        switch self {
        case .null: try value.encodeNil()
        case .bool(let bool): try value.encode(bool)
        case .number(let number): try value.encode(number)
        case .string(let string): try value.encode(string)
        case .array(let array): try value.encode(array)
        case .object(let object): try value.encode(object)
        }
    }

    subscript(key: String) -> String? {
        if case .object(let object) = self, case .string(let text)? = object[key] { return text }
        return nil
    }
}

struct PendingInvocation: Codable, Hashable {
    var name: String?
    var tool: String?
    var argsSummary: String?
    var resources: [String]?
    var arguments: JSONValue?
    var reason: String?
    /// Effects that outlast the call, such as a write to AGENTS.md. Every approval surface must show them.
    var warnings: [String]?

    enum CodingKeys: String, CodingKey {
        case name, tool, resources, arguments, reason, warnings
        case argsSummary = "args_summary"
    }

    /// The content a write would store, so it can be reviewed before approving.
    var proposedContent: String? {
        // Carriage returns are drawn as ␍ so a line-ending change is visible.
        if let removed = arguments?["old_string"], !removed.isEmpty {
            let lines = { (text: String, sign: String) in text.replacingOccurrences(of: "\r", with: "␍").split(separator: "\n", omittingEmptySubsequences: false).map { sign + $0 }.joined(separator: "\n") }
            let added = arguments?["new_string"] ?? ""
            return added.isEmpty ? lines(removed, "- ") : lines(removed, "- ") + "\n" + lines(added, "+ ")
        }
        for key in ["content", "new_string", "patch", "diff"] {
            if let text = arguments?[key], !text.isEmpty { return text }
        }
        return nil
    }

    var operation: String {
        let label = name ?? tool ?? "工具调用"
        if label == "run_command", let command = arguments?["command"], !command.isEmpty { return command }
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
    var finalAnswer: String?
    var error: RunError?

    enum CodingKeys: String, CodingKey {
        case id, status, question, error
        case sessionId = "session_id", parentId = "parent_id", waitReason = "wait_reason"
        case finalAnswer = "final_answer"
        case pendingInvocation = "pending_invocation", planMode = "plan_mode"
    }

    var active: Bool { status == "RUNNING" || status == "WAITING" }
}

struct ModelOption: Codable, Identifiable, Hashable {
    let id: String
    let name: String
    var legacyID: String?
    var model: String?
    var displayName: String?
    var providerName: String?
    var provider: String?
    var thinking: String?
    var reasoningType: String?
    var reasoningValues: [String]?

    enum CodingKeys: String, CodingKey {
        case id, name, model
        case legacyID = "legacy_id"
        case displayName = "display_name", providerName = "provider_name"
        case provider, thinking
        case reasoningType = "reasoning_type", reasoningValues = "reasoning_values"
    }

    var label: String {
        if provider == "mock" { return "模拟服务" }
        if let displayName, !displayName.isEmpty { return displayName }
        if providerName != nil, let model, !model.isEmpty { return model }
        return name
    }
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

    var symbol: String {
        switch id {
        case "safe": "eye"
        case "workspace-write": "folder.badge.gearshape"
        case "full-auto": "bolt.fill"
        default: "checkmark.shield"
        }
    }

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
