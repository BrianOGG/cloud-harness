import Foundation
import Observation

struct BotMessage: Decodable, Identifiable, Equatable {
    struct File: Decodable, Equatable {
        let name, state: String
        let size: Int64
    }

    struct Job: Decodable, Identifiable, Equatable {
        struct Approval: Decodable, Equatable {
            let id, operation: String
            let details: JSONValue?
        }
        let id, hostId, host, status, project: String
        let approval: Approval?
        let question: String?
        var finished: Bool {
            ["completed", "succeeded", "cancelled", "canceled", "failed", "denied", "done", "stopped"].contains(status.lowercased())
        }
        var label: String {
            if !finished, approval != nil { return "等待批准" }
            if !finished, question?.isEmpty == false { return "等待回答" }
            switch status.lowercased() {
            case "completed", "succeeded", "done": return "已完成"
            case "cancelled", "canceled", "stopped": return "已停止"
            case "failed": return "失败"
            case "denied": return "已拒绝"
            case "pending", "queued": return "排队中"
            case "offline": return "主机离线，等待重连"
            case "cancelling": return "正在取消"
            case "waiting": return "等待处理"
            default: return "进行中"
            }
        }
    }
    let id, runId, createdAt, text: String
    let replyTo: String?
    let file: File?
    let task: Job?
}

struct BotRow: Identifiable {
    let id: String
    let date: Date
    let text: String
    var failure = false
    var feed: BotMessage?
    var prompt: SessionMessage?

    /// Model response rows also contain intermediate reasoning. Only project
    /// the root run's final answer, using its durable row for chronological order.
    static func timeline(messages: [SessionMessage], runs: [RunView], feed: [BotMessage]) -> [BotRow] {
        var result: [BotRow] = []
        var seen = Set<String>()
        let roots = runs.filter { $0.parentId == nil }
        let children = Set(runs.filter { $0.parentId != nil }.map(\.id))
        let turns = Dictionary(grouping: messages, by: { $0.runId ?? "" })
        for message in messages {
            guard !children.contains(message.runId ?? ""), seen.insert(message.id).inserted else { continue }
            let failure = message.kind == "error" || (message.kind == "run_status" && message.status == "failed")
            let user = message.role == "user"
            guard user || failure || ["approval_requested", "approval_decision", "question"].contains(message.kind) else { continue }
            result.append(BotRow(id: message.id, date: SettingsFormat.date(message.createdAt) ?? .distantPast,
                                 text: message.content, failure: failure, prompt: user ? message : nil))
        }
        for run in roots {
            let turn = turns[run.id] ?? []
            if run.status == "COMPLETED", let answer = run.finalAnswer, !answer.isEmpty {
                let source = turn.last { $0.role == "assistant" && $0.kind == "response" && $0.content == answer }
                result.append(BotRow(id: "answer." + run.id,
                                     date: SettingsFormat.date((source ?? turn.last)?.createdAt) ?? .distantPast, text: answer))
            }
            if run.status == "FAILED", let error = run.error?.message,
               !turn.contains(where: { $0.kind == "error" || $0.status == "failed" }) {
                result.append(BotRow(id: "failure." + run.id, date: SettingsFormat.date(turn.last?.createdAt) ?? .distantPast,
                                     text: error, failure: true))
            }
        }
        // Later snapshots of the same task/file update the original bubble.
        let latest = Dictionary(feed.map { ($0.id, $0) }, uniquingKeysWith: { _, new in new })
        for item in feed where seen.insert(item.id).inserted {
            guard let value = latest[item.id] else { continue }
            result.append(BotRow(id: item.id, date: SettingsFormat.date(item.createdAt) ?? .distantPast,
                                 text: value.task == nil ? value.text : item.text, feed: value))
        }
        return result.sorted { $0.date < $1.date }
    }
}

enum BotAction: String {
    case approve, deny, answer, cancel, append
    var decision: Bool { self == .approve || self == .deny }
}

extension APIClient {
    func taskRequest(_ job: BotMessage.Job, action: BotAction, text: String, token: String?) throws -> URLRequest {
        var body = ["action": action.rawValue]
        if action == .answer || action == .append { body["text"] = text }
        if action.decision {
            guard let approval = job.approval else { throw APIError(status: 0, message: "审批已失效。") }
            body["approval_id"] = approval.id
        }
        var req = request("/v1/bot/tasks/" + Self.escape(job.id), method: "POST", body: try JSONSerialization.data(withJSONObject: body))
        if action.decision, job.hostId != "local" {
            req.setValue(try Self.checkedToken(token ?? ""), forHTTPHeaderField: "X-Approval-Token")
        }
        return req
    }

    func saveBotFile(_ id: String, to target: URL) async throws {
        let (temporary, response) = try await session.download(for: request("/v1/bot/files/" + Self.escape(id)))
        defer { try? FileManager.default.removeItem(at: temporary) }
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode) else {
            throw APIError(status: (response as? HTTPURLResponse)?.statusCode ?? 0, message: "下载失败，请重试。")
        }
        try Task.checkCancellation()
        let fm = FileManager.default
        if fm.fileExists(atPath: target.path) { _ = try fm.replaceItemAt(target, withItemAt: temporary) }
        else { try fm.moveItem(at: temporary, to: target) }
    }
}

@MainActor @Observable
final class BotFeed {
    private(set) var messages: [BotMessage] = []
    private(set) var issue: String?
    private var revision = 0
    private(set) var session: String?
    private let hosts: Hosts
    private let origin: String
    private var approvalTokens: [String: String] {
        get { hosts.approvalTokens[origin] ?? [:] }
        set { hosts.saveApprovals(newValue, origin: origin) }
    }

    init(hosts: Hosts, origin: String) {
        self.hosts = hosts
        self.origin = origin
    }

    func watch(_ store: WorkspaceStore, id: String?) async {
        if session != id {
            session = id
            messages = []
            issue = nil
        }
        guard let id else { return }
        while !Task.isCancelled && store.selection == id {
            await refresh(store.api, id: id)
            do { try await Task.sleep(for: .seconds(issue == nil ? 3 : 8)) } catch { return }
        }
    }

    func refresh(_ api: APIClient, id: String) async {
        guard session == id else { return }
        revision += 1
        let request = revision
        do {
            let rows: [BotMessage] = try await api.fetch("/v1/sessions/" + APIClient.escape(id) + "/bot-feed")
            guard session == id, request == revision, !Task.isCancelled else { return }
            if messages != rows { messages = rows }
            issue = nil
        } catch {
            guard session == id, request == revision, !isCancellation(error) else { return }
            issue = WorkspaceStore.hostError(error)
        }
    }

    func needsToken(_ job: BotMessage.Job) -> Bool {
        job.hostId != "local" && approvalTokens[job.hostId] == nil
    }

    func act(on job: BotMessage.Job, action: BotAction, api: APIClient, text: String, token: String) async throws {
        guard let session, messages.contains(where: { $0.task == job }), !job.finished else {
            throw APIError(status: 0, message: "任务状态已更新，请重新确认。")
        }
        if action.decision, job.hostId != "local" {
            let settings = try await api.bot()
            guard settings.enabled, settings.id == hosts.host(origin)?.botID,
                  settings.peers?.contains(where: { $0.id == job.hostId }) == true else {
                throw APIError(status: 0, message: "请检查助手和执行主机的连接。")
            }
        }
        let key = approvalTokens[job.hostId] ?? token.trimmingCharacters(in: .whitespacesAndNewlines)
        let req = try api.taskRequest(job, action: action, text: text, token: key)
        do {
            try await api.send(req)
            if action.decision, job.hostId != "local" { approvalTokens[job.hostId] = key }
        } catch {
            await refresh(api, id: session)
            if action.decision {
                approvalTokens[job.hostId] = nil
                throw APIError(status: 0, message: "审批未成功，请检查审批令牌和任务状态。")
            }
            throw error
        }
        await refresh(api, id: session)
    }
}
