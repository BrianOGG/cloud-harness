import Foundation

extension JSONValue {
    var pretty: String {
        if case .string(let value) = self { return value }
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        guard let data = try? encoder.encode(self) else { return "" }
        return String(decoding: data, as: UTF8.self)
    }

    var isObject: Bool { if case .object = self { return true } else { return false } }
}

struct RunBudget: Codable, Hashable {
    struct ReplyUsage: Codable, Hashable {
        let input: Int
        let output: Int
        let cached: Int
        let latency: Int
        let cacheReported: Bool

        enum CodingKeys: String, CodingKey {
            case input = "used_input_tokens", output = "used_output_tokens"
            case cached = "used_cached_input_tokens", latency = "used_model_latency_ms"
            case cacheReported = "cache_reported"
        }
    }

    var replyUsage: ReplyUsage?
    var maxModelCalls: Int?
    var usedModelCalls: Int?
    var maxToolCalls: Int?
    var usedToolCalls: Int?
    var maxScriptCalls: Int?
    var usedScriptCalls: Int?
    var maxChildRuns: Int?
    var usedChildRuns: Int?
    var maxTokens: Int?
    var usedInputTokens: Int?
    var usedOutputTokens: Int?
    var usedCachedInputTokens: Int?
    var usedCacheCreationInputTokens: Int?
    var usedReasoningTokens: Int?
    var usedModelLatencyMs: Int?
    var cacheReported: Bool?
    var reasoningReported: Bool?
    var maxCostUsd: Double?
    var maxDurationSec: Int?
    var usedCostUsd: Double?
    var pricedModelCalls: Int?

    enum CodingKeys: String, CodingKey {
        case replyUsage = "reply_usage"
        case maxModelCalls = "max_model_calls", usedModelCalls = "used_model_calls"
        case maxToolCalls = "max_tool_calls", usedToolCalls = "used_tool_calls"
        case maxScriptCalls = "max_script_calls", usedScriptCalls = "used_script_calls"
        case maxChildRuns = "max_child_runs", usedChildRuns = "used_child_runs"
        case maxTokens = "max_tokens", usedInputTokens = "used_input_tokens", usedOutputTokens = "used_output_tokens"
        case usedCachedInputTokens = "used_cached_input_tokens", usedCacheCreationInputTokens = "used_cache_creation_input_tokens"
        case usedReasoningTokens = "used_reasoning_tokens", usedModelLatencyMs = "used_model_latency_ms"
        case cacheReported = "cache_reported", reasoningReported = "reasoning_reported"
        case maxCostUsd = "max_cost_usd", usedCostUsd = "used_cost_usd", pricedModelCalls = "priced_model_calls"
        case maxDurationSec = "max_duration_sec"
    }
}

struct PendingCall: Codable, Hashable {
    var id: String?
    var invocationId: String?
    var name: String?
    var tool: String?
    var argsSummary: String?
    var arguments: JSONValue?
    var resources: [String]?
    var ordinal: Int?
    var warnings: [String]?
    var reason: String?

    enum CodingKeys: String, CodingKey {
        case id, name, tool, arguments, resources, ordinal, warnings, reason
        case invocationId = "invocation_id", argsSummary = "args_summary"
    }

    var toolName: String { tool ?? name ?? "工具调用" }

    /// Identity of one approval request; a run can wait more than once.
    var key: String { invocationId ?? id ?? ordinal.map { "ordinal:\($0)" } ?? argsSummary ?? toolName }

    var operation: String {
        if toolName == "run_command", let command = arguments?["command"].flatMap({ $0.trimmingCharacters(in: .whitespaces).isEmpty ? nil : $0 }) { return command }
        let target = ["path", "file_path", "directory", "url"].compactMap { arguments?[$0] }.first { !$0.trimmingCharacters(in: .whitespaces).isEmpty }
            ?? resources?.first(where: { !$0.isEmpty })
        return target.map { toolName + " · " + $0 } ?? toolName
    }
}

/// The full run view; `RunView` in the shell only carries what the transcript needs.
struct RunDetail: Codable, Identifiable, Hashable {
    let id: String
    let sessionId: String
    var turnId: String?
    var parentId: String?
    var planMode: Bool?
    var planSourceRunId: String?
    var approvalMode: String?
    var reasoningEffort: String?
    var workspace: String?
    var status: String
    var waitReason: String?
    var limitKind: String?
    var waitKind: String?
    var question: String?
    var pendingInvocation: PendingCall?
    var unknownInvocations: [PendingCall]?
    var budget: RunBudget?
    var finalAnswer: String?
    var error: RunError?
    var version: Int?

    enum CodingKeys: String, CodingKey {
        case id, status, question, budget, error, version, workspace
        case sessionId = "session_id", turnId = "turn_id", parentId = "parent_id"
        case planMode = "plan_mode", planSourceRunId = "plan_source_run_id"
        case approvalMode = "approval_mode", reasoningEffort = "reasoning_effort"
        case waitReason = "wait_reason", limitKind = "limit_kind", waitKind = "wait_kind"
        case pendingInvocation = "pending_invocation", unknownInvocations = "unknown_invocations", finalAnswer = "final_answer"
    }

    var active: Bool { status == "RUNNING" || status == "WAITING" }
    var shortId: String { RunsFormat.shortId(id) }
}

struct TraceCall: Codable, Identifiable, Hashable {
    struct Outcome: Codable, Hashable {
        var ok: Bool?
        var data: JSONValue?
        var error: RunError?
    }
    let id: String
    var name: String
    var status: String
    var arguments: JSONValue?
    var result: Outcome?

    // run_command can complete transport successfully while the process
    // itself exits nonzero. Classify the call, never the enclosing turn.
    var failed: Bool {
        if result?.ok == false || result?.error != nil ||
            ["failed", "error", "denied", "rejected"].contains(status.lowercased()) { return true }
        if name == "run_command", case .object(let fields)? = result?.data,
           case .number(let code)? = fields["exit_code"] { return code != 0 }
        return false
    }
}

struct TraceBatch: Codable, Identifiable, Hashable {
    let id: String
    var status: String?
    var action: String?
    var calls: [TraceCall]?
}

struct TraceStep: Codable, Identifiable, Hashable {
    let id: String
    var action: String?
    var batches: [TraceBatch]?

    var calls: [TraceCall] { (batches ?? []).flatMap { $0.calls ?? [] } }
    var title: String {
        let name = [action ?? ""] + (batches ?? []).compactMap(\.action)
        let actionName = name.first { !$0.trimmingCharacters(in: .whitespaces).isEmpty } ?? ""
        switch actionName.uppercased() {
        case "ANSWER": return "回复"
        case "RETRIEVE": return "检索"
        case "EXECUTE": return "执行工具"
        case "PLAN": return "制定计划"
        case "ASK_USER": return "询问用户"
        case "PROTOCOL_ERROR": return "协议错误"
        case "COMPACT": return "压缩上下文"
        default: return actionName
        }
    }
}

struct TraceChild: Codable, Identifiable, Hashable {
    let id: String
    var status: String
    var waitReason: String?
    enum CodingKeys: String, CodingKey { case id, status; case waitReason = "wait_reason" }
}

struct RunTrace: Codable, Hashable {
    struct Node: Codable, Hashable {
        let id: String
        var status: String?
        var planMode: Bool?
        var planSourceRunId: String?
        var steps: [TraceStep]?
        var children: [TraceChild]?
        enum CodingKeys: String, CodingKey {
            case id, status, steps, children
            case planMode = "plan_mode", planSourceRunId = "plan_source_run_id"
        }
    }
    let run: Node
    var calls: [TraceCall] { (run.steps ?? []).flatMap(\.calls) }
}

struct ChangedFile: Codable, Hashable {
    let path: String
    let status: String
}

struct ChangeBatch: Codable, Hashable, Identifiable {
    let number: Int
    let before: String
    let after: String
    var files: [ChangedFile]
    var id: String { after }
}

struct RunChangeList: Codable, Hashable {
    var batches: [ChangeBatch]
    var incomplete: Bool?
    var terminal: Bool?
    var revisionUnavailable: String?
    var fileCount: Int { Set(batches.flatMap { $0.files.map(\.path) }).count }
    enum CodingKeys: String, CodingKey { case batches, incomplete, terminal; case revisionUnavailable = "revision_unavailable" }
}

struct ReviewedPath: Hashable {
    let before: String
    let after: String
    let path: String
    let status: String
}

struct FilePatch: Codable, Hashable {
    let diff: String
    var truncated: Bool?
}

struct MemoryRecallItem: Codable, Identifiable, Hashable {
    let id: String
    var scope: String
    var pinned: Bool?
    var score: Double?
    var reason: String?
}

struct FollowUpItem: Codable, Hashable, Identifiable {
    let id: String
    let runId: String
    let sessionId: String
    var mode: String
    var content: String
    var status: String
    var revision: Int
    var dispatchedRunId: String?
    var detail: String?

    enum CodingKeys: String, CodingKey {
        case id, mode, content, status, revision, detail
        case runId = "run_id", sessionId = "session_id", dispatchedRunId = "dispatched_run_id"
    }

    var key: String { runId + "/" + id }
    var pending: Bool { status == "pending" || status == "starting" }
}

struct SessionGoal: Codable, Hashable {
    let id: String
    let sessionId: String
    var objective: String
    var successCriteria: String?
    var status: String
    var maxTurns: Int
    var maxSeconds: Int
    var maxTokens: Int
    var turnsUsed: Int
    var secondsUsed: Int
    var tokensUsed: Int
    var lastBlocker: String?
    var lastRunId: String?
    var lastVerdict: String?
    var pauseReason: String?
    var version: Int

    enum CodingKeys: String, CodingKey {
        case id, objective, status, version
        case sessionId = "session_id", successCriteria = "success_criteria"
        case maxTurns = "max_turns", maxSeconds = "max_seconds", maxTokens = "max_tokens"
        case turnsUsed = "turns_used", secondsUsed = "seconds_used", tokensUsed = "tokens_used"
        case lastBlocker = "last_blocker", lastRunId = "last_run_id", lastVerdict = "last_verdict", pauseReason = "pause_reason"
    }

    var open: Bool { ["active", "waiting", "paused", "blocked", "budget_limited"].contains(status) }
    var running: Bool { status == "active" || status == "waiting" }
}

struct GoalRunLink: Codable, Hashable {
    let runId: String
    var seq: Int?
    var trigger: String?
    var verdict: String?
    var verdictReason: String?
    var verdictMissing: [String]?

    enum CodingKeys: String, CodingKey {
        case seq, trigger, verdict
        case runId = "run_id", verdictReason = "verdict_reason", verdictMissing = "verdict_missing"
    }
}

struct RewindPreview: Codable, Hashable {
    var prompt: String?
    var truncatedTurns: Int?
    var isLatestTurn: Bool?
    var hasCodeChanges: Bool?
    var codeUnavailable: Bool?
    var changedFiles: [ChangedFile]?
    var changedFilesTotal: Int?

    enum CodingKeys: String, CodingKey {
        case codeUnavailable = "code_unavailable"
        case prompt
        case truncatedTurns = "truncated_turns", isLatestTurn = "is_latest_turn", hasCodeChanges = "has_code_changes"
        case changedFiles = "changed_files", changedFilesTotal = "changed_files_total"
    }
}

struct RewindResult: Codable, Hashable {
    var prompt: String?
    var restoredFiles: Int?
    enum CodingKeys: String, CodingKey { case prompt; case restoredFiles = "restored_files" }
}

struct CompactionJob: Codable, Hashable {
    let id: String
    var status: String
    var lastError: String?
    enum CodingKeys: String, CodingKey { case id, status; case lastError = "last_error" }
}

struct BudgetExtension {
    var extraModelCalls: Int?
    var extraTokens: Int?
    var extraCostUsd: Double?
    var extraDurationSeconds: Int?

    var body: [String: Any] {
        var body: [String: Any] = [:]
        if let extraModelCalls { body["extra_model_calls"] = extraModelCalls }
        if let extraTokens { body["extra_tokens"] = extraTokens }
        if let extraCostUsd { body["extra_cost_usd"] = extraCostUsd }
        if let extraDurationSeconds { body["extra_duration_seconds"] = extraDurationSeconds }
        return body
    }
}
