import Foundation

/// Arbitrary JSON, used for tool arguments and results.
enum JSONValue: Codable, Hashable {
    case null
    case bool(Bool)
    case number(Double)
    case string(String)
    case array([JSONValue])
    case object([String: JSONValue])

    init(from decoder: Decoder) throws {
        let container = try decoder.singleValueContainer()
        if container.decodeNil() { self = .null }
        else if let value = try? container.decode(Bool.self) { self = .bool(value) }
        else if let value = try? container.decode(Double.self) { self = .number(value) }
        else if let value = try? container.decode(String.self) { self = .string(value) }
        else if let value = try? container.decode([JSONValue].self) { self = .array(value) }
        else { self = .object(try container.decode([String: JSONValue].self)) }
    }

    func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        switch self {
        case .null: try container.encodeNil()
        case .bool(let value): try container.encode(value)
        case .number(let value): try container.encode(value)
        case .string(let value): try container.encode(value)
        case .array(let value): try container.encode(value)
        case .object(let value): try container.encode(value)
        }
    }

    var pretty: String {
        if case .string(let value) = self { return value }
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        guard let data = try? encoder.encode(self), let text = String(data: data, encoding: .utf8) else { return "" }
        return text
    }

    subscript(key: String) -> JSONValue? {
        if case .object(let value) = self { return value[key] }
        return nil
    }

    var stringValue: String? {
        if case .string(let value) = self { return value }
        return nil
    }
}

struct Health: Decodable {
    let status: String
    let provider: String?
}

struct SessionView: Decodable, Identifiable, Hashable {
    let id: String
    var title: String?
    var workspace: String?
    var workspaceExists: Bool?
    var createdAt: String
    var updatedAt: String
    var archivedAt: String?
    var runCount: Int
    var latestRunStatus: String?
    var latestRunAt: String?

    var displayTitle: String {
        let text = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return text.isEmpty ? "新对话" : text
    }

    var workspaceName: String? {
        guard let workspace, !workspace.isEmpty else { return nil }
        return (workspace as NSString).lastPathComponent
    }
}

struct CreatedSession: Decodable { let id: String }

struct PendingInvocation: Decodable, Hashable {
    var invocationId: String?
    var id: String?
    var tool: String?
    var name: String?
    var argsSummary: String?
    var arguments: JSONValue?
    var resources: [String]?
    var reason: String?
    var warnings: [String]?
    var status: String?

    var toolName: String { tool ?? name ?? "工具调用" }
}

struct RunError: Decodable, Hashable {
    var code: String?
    var message: String?
}

struct Budget: Decodable, Hashable {
    var maxModelCalls: Int?
    var usedModelCalls: Int?
    var maxDurationSec: Int?
    var maxTokens: Int?
    var usedInputTokens: Int?
    var usedOutputTokens: Int?
    var maxCostUsd: Double?
    var usedCostUsd: Double?

    /// Raises every limit the run has reached, as the Web UI does. A token or cost
    /// limit goes to half of the limit above what is used, since the last call may have crossed it.
    var raise: (label: String, body: APIClient.Response) {
        var body = APIClient.Response()
        var labels: [String] = []
        let tokens = (usedInputTokens ?? 0) + (usedOutputTokens ?? 0)
        if let limit = maxTokens, limit > 0, tokens >= limit {
            let extra = tokens - limit + (limit + 1) / 2
            body.extraTokens = extra
            labels.append("\(Format.integer(extra)) 个 token")
        }
        if let limit = maxCostUsd, limit > 0, let cost = usedCostUsd, cost >= limit {
            let extra = max(((cost - limit + limit / 2) * 100).rounded(.up) / 100, 0.01)
            body.extraCostUsd = extra
            labels.append(Format.cost(extra) + " 费用上限")
        }
        if labels.isEmpty || (usedModelCalls ?? 0) >= (maxModelCalls ?? 0) {
            body.extraModelCalls = 10
            labels.insert("10 次模型调用", at: 0)
        }
        return ("增加 " + labels.joined(separator: "、") + "并继续", body)
    }
}

struct RunView: Decodable, Identifiable, Hashable {
    let id: String
    let sessionId: String
    var turnId: String?
    var parentId: String?
    var approvalMode: String?
    var workspace: String?
    var status: String
    var waitReason: String?
    var waitKind: String?
    var limitKind: String?
    var question: String?
    var pendingInvocation: PendingInvocation?
    var unknownInvocations: [PendingInvocation]?
    var budget: Budget?
    var finalAnswer: String?
    var error: RunError?

    var isRunning: Bool { status == "RUNNING" }
    var isWaiting: Bool { status == "WAITING" }
    var isActive: Bool { isRunning || isWaiting }
    /// A wait the user can resolve from this app.
    var needsUser: Bool {
        isWaiting && ["APPROVAL", "USER", "BUDGET", "RECONCILIATION"].contains(waitReason ?? "")
    }
}

struct SessionMessage: Decodable, Identifiable, Hashable {
    let id: String
    let sessionId: String
    var runId: String?
    var turnId: String?
    var role: String
    var kind: String
    var status: String
    var content: String
    var event: String
    var createdAt: String
}

struct MessagesPage: Decodable {
    let messages: [SessionMessage]
    let nextCursor: String
}

struct ApprovalView: Decodable, Identifiable, Hashable {
    let runId: String
    let sessionId: String
    var status: String
    var waitReason: String
    var summary: String
    var waitingSince: String?

    var id: String { runId }
}

struct ModelOption: Decodable, Identifiable, Hashable {
    let id: String
    var name: String
    var model: String?
    var provider: String?
    var providerId: String?
    var providerName: String?
    var displayName: String?

    var label: String {
        for text in [name, displayName ?? "", model ?? ""] where !text.isEmpty { return text }
        return id
    }
}

struct SessionPreferences: Codable, Hashable {
    var approvalMode: String
    var modelId: String
    var reasoningEffort: String?
}

struct TraceError: Decodable, Hashable {
    var code: String?
    var message: String?
}

struct TraceResult: Decodable, Hashable {
    var ok: Bool
    var data: JSONValue?
    var error: TraceError?
}

struct TraceCall: Decodable, Identifiable, Hashable {
    let id: String
    var name: String
    var status: String
    var ordinal: Int?
    var arguments: JSONValue?
    var result: TraceResult?
}

struct TraceBatch: Decodable, Hashable {
    let id: String
    var status: String?
    var calls: [TraceCall]?
}

struct TraceStep: Decodable, Hashable {
    let id: String
    var batches: [TraceBatch]?
}

struct TraceRun: Decodable, Hashable {
    let id: String
    var status: String?
    var steps: [TraceStep]?

    var calls: [TraceCall] {
        (steps ?? []).flatMap { $0.batches ?? [] }.flatMap { $0.calls ?? [] }
    }
}

struct TraceView: Decodable {
    let sessionId: String
    let run: TraceRun
}

struct WorkspaceRoot: Decodable, Hashable {
    let path: String
    let label: String
}

struct WorkspaceRecent: Decodable, Hashable {
    let path: String
    let exists: Bool
}

struct WorkspaceRoots: Decodable {
    let roots: [WorkspaceRoot]
    let `default`: String
    let recent: [WorkspaceRecent]
}

struct WorkspaceDirEntry: Decodable, Hashable, Identifiable {
    let name: String
    let path: String
    let hidden: Bool
    let git: Bool
    let selectable: Bool

    var id: String { path }
}

struct WorkspaceDirs: Decodable {
    let path: String
    var parent: String?
    let entries: [WorkspaceDirEntry]
    let truncated: Bool
    let selectable: Bool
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

    static func label(_ id: String?) -> String {
        all.first { $0.id == id }?.label ?? id ?? "按策略确认"
    }
}

enum Timestamps {
    private static let formatter: ISO8601DateFormatter = {
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime]
        return formatter
    }()

    /// Parses RFC 3339 with any number of fractional digits; serve sends 0, 6 and 9.
    static func parse(_ text: String?) -> Date? {
        guard var text, !text.isEmpty else { return nil }
        if let dot = text.firstIndex(of: ".") {
            let end = text[dot...].firstIndex { $0 == "Z" || $0 == "+" || $0 == "-" } ?? text.endIndex
            text.removeSubrange(dot..<end)
        }
        return formatter.date(from: text)
    }

    static func relative(_ text: String?, now: Date = Date()) -> String {
        guard let date = parse(text) else { return "" }
        let formatter = RelativeDateTimeFormatter()
        formatter.locale = Locale(identifier: "zh_CN")
        formatter.unitsStyle = .short
        if abs(date.timeIntervalSince(now)) < 60 { return "刚刚" }
        return formatter.localizedString(for: date, relativeTo: now)
    }
}

enum StatusText {
    static func run(_ status: String?, waitReason: String? = nil) -> String {
        switch status {
        case "RUNNING": return "运行中"
        case "WAITING":
            switch waitReason {
            case "APPROVAL": return "等待审批"
            case "USER": return "等待回答"
            case "CHILD": return "等待子任务"
            case "BUDGET": return "预算用尽"
            case "RECONCILIATION": return "等待对账"
            default: return "等待中"
            }
        case "COMPLETED": return "已完成"
        case "FAILED": return "失败"
        case "CANCELLED": return "已停止"
        default: return status ?? ""
        }
    }
}
