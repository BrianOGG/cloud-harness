import Foundation

struct BotConfig: Decodable {
    struct Peer: Decodable, Identifiable {
        let id, name, url: String
        let workspace, capabilities: String?
    }

    let id, name: String
    let enabled: Bool
    let mainId: String
    let peers: [Peer]?
    let autoFetchMb: Int
}

struct BotPatch: Encodable {
    var enabled: Bool?
    var mainId: String?
    var autoFetchMb: Int?
}

struct BotPost: Decodable, Identifiable, Equatable {
    struct File: Decodable, Equatable {
        let name, state: String
        let size: Int64
    }
    struct Job: Decodable, Equatable, Identifiable {
        struct Approval: Decodable, Equatable {
            let id, operation, details: String
        }
        let id, hostId, host, status, project: String
        let approval: Approval?
        let question: String?

        var finished: Bool {
            ["completed", "failed", "cancelled", "canceled", "done", "succeeded", "denied"].contains(status.lowercased())
        }

        var label: String {
            switch status.lowercased() {
            case "running", "active": "进行中"
            case "waiting": "等待处理"
            case "waiting_approval", "approval": "等待审批"
            case "waiting_user", "question": "等待回答"
            case "canceling", "cancelling": "正在取消"
            case "queued", "pending": "排队中"
            case "offline": "主机离线，等待重连"
            case "completed", "done", "succeeded": "已完成"
            case "failed": "失败"
            case "cancelled", "canceled": "已取消"
            case "denied": "已拒绝"
            default: status
            }
        }
    }
    let id, runId, createdAt, text: String
    let replyTo: String?
    let file: File?
    let task: Job?
}

enum JobAction: String {
    case approve, deny, answer, append, cancel
    var needsApproval: Bool { self == .approve || self == .deny }
    var title: String {
        switch self {
        case .approve: "批准"
        case .deny: "拒绝"
        case .answer: "回答"
        case .append: "补充说明"
        case .cancel: "取消任务"
        }
    }
}

func serverDate(_ value: String) -> Date {
    (try? Date(value, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true)))
        ?? (try? Date(value, strategy: .iso8601)) ?? .distantPast
}

extension Conversation {
    var topicTitle: String? {
        guard let title, !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return nil }
        return label
    }

    static func topics(_ sessions: [Conversation]) -> [Conversation] {
        sessions.filter { $0.bot == true && $0.archivedAt == nil }.sorted {
            (serverDate($0.createdAt ?? $0.updatedAt), $0.id) < (serverDate($1.createdAt ?? $1.updatedAt), $1.id)
        }
    }
}

struct BotRow: Identifiable {
    enum Content {
        case message(Message)
        case post(BotPost)
    }
    let id: String
    let date: Date
    let content: Content
}

extension Transcript {
    func botRows(runs: [Run], feed: [BotPost]) -> [BotRow] {
        let roots = runs.filter { $0.parentId == nil }
        let children = runs.filter { $0.parentId != nil }
        let childIDs = Set(children.map(\.id))
        let childTurns = Set(children.compactMap(\.turnId)).subtracting(roots.compactMap(\.turnId))
        let completed = Dictionary(roots.filter { $0.status == "COMPLETED" }.map { ($0.id, $0) },
                                   uniquingKeysWith: { _, last in last })
        let rows = displayMessages(runs: runs)
        var finalIDs = [String: String]()
        // A finish_turn may point to an existing response instead of adding msg_answer_<run>.
        for row in rows where row.role == "assistant" {
            guard let run = row.runId, let result = completed[run] else { continue }
            if row.kind == "final_answer" || (row.kind == "response" &&
                (row.id == "msg_answer_" + run || row.content == result.finalAnswer)) {
                finalIDs[run] = row.id
            }
        }
        var items = [String: BotRow]()
        for row in rows {
            if let run = row.runId {
                if childIDs.contains(run) { continue }
            } else if let turn = row.turnId, childTurns.contains(turn) { continue }
            switch (row.role, row.kind) {
            case ("user", "input"), ("user", "answer"), ("user", "steer"), ("assistant", "question"),
                 ("system", "approval_requested"), ("system", "approval_decision"), ("system", "approval_result"):
                break
            case ("assistant", "response"), ("assistant", "final_answer"):
                guard let run = row.runId, finalIDs[run] == row.id else { continue }
            case (_, "run_status") where row.status == "failed" || row.status == "cancelled", (_, "error"): break
            default: continue
            }
            items[row.id] = BotRow(id: row.id, date: serverDate(row.createdAt), content: .message(row))
        }
        for post in feed {
            items[post.id] = BotRow(id: post.id, date: serverDate(post.createdAt), content: .post(post))
        }
        return items.values.sorted { ($0.date, $0.id) < ($1.date, $1.id) }
    }
}
