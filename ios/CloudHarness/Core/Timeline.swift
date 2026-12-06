import Foundation

enum ChatItem: Identifiable, Equatable {
    case user(id: String, text: String)
    case assistant(id: String, text: String)
    case tools(runID: String, calls: [TraceCall])
    case notice(id: String, text: String, isError: Bool)
    case live(text: String)
    case wait(run: RunView)
    case working

    var id: String {
        switch self {
        case .user(let id, _), .assistant(let id, _), .notice(let id, _, _): return id
        case .tools(let runID, _): return "tools-" + runID
        case .live: return "live"
        case .wait(let run): return "wait-" + run.id
        case .working: return "working"
        }
    }
}

enum Timeline {
    /// Projects the durable transcript, run state and live text into display rows.
    static func build(messages: [SessionMessage], runs: [RunView], traces: [String: TraceRun], liveText: String) -> [ChatItem] {
        // A run's tool calls sit before its last answer or status row.
        var toolAnchor: [String: Int] = [:]
        var lastOfRun: [String: Int] = [:]
        for (index, message) in messages.enumerated() {
            guard let runID = message.runId else { continue }
            lastOfRun[runID] = index
            if message.kind == "response" { toolAnchor[runID] = index }
            else if message.kind == "run_status", toolAnchor[runID] == nil { toolAnchor[runID] = index }
        }
        var toolsBefore: [Int: String] = [:]
        var toolsAfter: [Int: String] = [:]
        var placed = Set<String>()
        for (runID, trace) in traces where !trace.calls.isEmpty {
            if let index = toolAnchor[runID] { toolsBefore[index] = runID; placed.insert(runID) }
            else if let index = lastOfRun[runID] { toolsAfter[index] = runID; placed.insert(runID) }
        }

        func tools(_ runID: String) -> ChatItem { .tools(runID: runID, calls: traces[runID]?.calls ?? []) }

        var items: [ChatItem] = []
        for (index, message) in messages.enumerated() {
            if let runID = toolsBefore[index] { items.append(tools(runID)) }
            switch message.kind {
            case "input", "steer", "answer":
                items.append(.user(id: message.id, text: message.content))
            case "response", "question":
                if !message.content.isEmpty { items.append(.assistant(id: message.id, text: message.content)) }
            case "approval_decision":
                items.append(.notice(id: message.id, text: message.content == "approve" ? "已批准" : "已拒绝", isError: false))
            case "run_status":
                if message.status == "failed" {
                    let detail = message.content == "FAILED" ? "" : message.content
                    items.append(.notice(id: message.id, text: detail.isEmpty ? "运行失败" : "运行失败：" + detail, isError: true))
                } else if message.status == "cancelled" {
                    items.append(.notice(id: message.id, text: "已停止", isError: false))
                }
            default:
                break
            }
            if let runID = toolsAfter[index] { items.append(tools(runID)) }
        }
        // Runs whose messages are not in the transcript yet.
        for run in runs where !placed.contains(run.id) && !(traces[run.id]?.calls.isEmpty ?? true) {
            items.append(tools(run.id))
        }

        let active = runs.last { $0.parentId == nil && $0.isActive }
        if active != nil, !liveText.isEmpty { items.append(.live(text: liveText)) }
        let waiting = runs.filter(\.needsUser)
        items.append(contentsOf: waiting.map { .wait(run: $0) })
        if waiting.isEmpty, liveText.isEmpty, active != nil { items.append(.working) }
        return items
    }
}
