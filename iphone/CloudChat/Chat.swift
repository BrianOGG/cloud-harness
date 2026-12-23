import Foundation
import Observation

/// A lost response is not permission to create a second queue item.
struct FollowUpSubmission: Equatable {
    let session, run, mode, content: String
}

struct FollowUpAttempt {
    private var pending: (submission: FollowUpSubmission, id: String)?

    mutating func requestID(for submission: FollowUpSubmission) -> String {
        if let pending, pending.submission == submission { return pending.id }
        let id = UUID().uuidString
        pending = (submission, id)
        return id
    }

    mutating func clear() { pending = nil }
}

@MainActor @Observable
final class Chat {
    let api: CloudAPI
    let bot: Bool
    private(set) var feed: [BotPost] = []
    private(set) var feedError: String?
    private(set) var feedRevision = 0

    func refreshFeed() { feedRevision += 1 }

    func observeFeed() async {
        guard bot, let id else { return }
        let generation = feedRevision
        while !Task.isCancelled && generation == feedRevision {
            do {
                let posts: [BotPost] = try await api.get("sessions/\(id)/bot-feed")
                guard !Task.isCancelled, generation == feedRevision else { return }
                if posts != feed { feed = posts }
                feedError = nil
            } catch {
                guard !Task.isCancelled, generation == feedRevision else { return }
                feedError = "后台动态暂不可用。\(error.localizedDescription)"
                if !CloudError.canRetryRead(after: error) { return }
            }
            try? await Task.sleep(for: .seconds(feedError == nil ? 4 : 10))
        }
    }
    private(set) var id: String?
    var workspace: String?
    let projectWorkspace: String?
    var workspaceLabel: String {
        if let projectWorkspace { return "隔离工作树 · " + URL(fileURLWithPath: projectWorkspace).lastPathComponent }
        return workspace.map { URL(fileURLWithPath: $0).lastPathComponent } ?? "默认工作区"
    }
    private(set) var modelOverride: String?
    var effortOverride: Effort?
    private(set) var preferences: Preferences?
    private(set) var transcript = Transcript()
    private(set) var runs: [Run] = []
    private(set) var followUps: [FollowUp] = []
    private(set) var followUpSyncFailed = false
    @ObservationIgnored private var followUpAttempt = FollowUpAttempt()
    private(set) var goal: Goal?
    /// Turns the goal started by itself, by run; their generated prompts are not shown.
    private(set) var goalTurns: [String: GoalTurn] = [:]
    private(set) var live = ""
    private(set) var revision = 0
    private(set) var busy = false
    private(set) var ready: Bool
    private(set) var error: String?
    var draft = ""
    var recoveredFollowUpDraft: String?
    var answer = ""
    var attachments: [Attachment] = []
    var importing = false
    var skill: String?
    var plan = false
    var approvalOverride: ApprovalMode?
    private(set) var uploadProgress: Double?

    var needsSwitchConfirmation: Bool {
        !answer.isEmpty || recoveredFollowUpDraft != nil || !attachments.isEmpty || skill != nil || plan || (id == nil && !draft.isEmpty)
    }

    func switching(to row: Conversation?, workspace: String?, drafts: inout [String: String], preserveDraft: Bool = true) -> Chat {
        if preserveDraft, let id, !draft.isEmpty { drafts[id] = draft }
        let next = Chat(api: api, conversation: row)
        if preserveDraft { next.followUpAttempt = followUpAttempt }
        if let row {
            next.draft = drafts.removeValue(forKey: row.id) ?? ""
        } else if let workspace {
            next.workspace = workspace
        }
        return next
    }

    var approval: ApprovalMode {
        approvalOverride ?? preferences.flatMap { ApprovalMode(rawValue: $0.approvalMode) } ?? .ask
    }

    func add(_ items: [Attachment]) throws {
        try Attachment.validate(attachments + items)
        attachments += items
    }

    func bindWorkspace() async throws {
        guard id == nil, !busy else { return }
        busy = true
        defer { busy = false }
        id = try await api.create(workspace: workspace)
        ready = false
        revision += 1
    }

    init(api: CloudAPI, conversation: Conversation? = nil) {
        self.api = api
        bot = conversation?.bot == true
        id = conversation?.id
        workspace = conversation?.workspace
        projectWorkspace = conversation?.projectWorkspace
        ready = conversation == nil
    }

    var modelId: String { modelOverride ?? preferences?.modelId ?? "default" }
    var effort: Effort {
        effortOverride ?? preferences?.reasoningEffort.flatMap(Effort.init(rawValue:)) ?? .standard
    }

    func choose(_ model: Model) {
        guard modelId != model.id, modelId != model.legacyId else { return }
        modelOverride = model.id
        effortOverride = .standard
    }
    var root: Run? { runs.last { $0.active && $0.parentId == nil } }
    var pending: Run? {
        runs.last { $0.waiting && ["USER", "APPROVAL"].contains($0.waitReason ?? "") } ?? root
    }
    var answering: Bool { pending?.waitReason == "USER" }
    /// The top-level run can take extra instructions while it works or waits for its children.
    var steerable: Run? {
        guard let root, pending?.id == root.id, !root.waiting || root.waitReason == "CHILD" else { return nil }
        return root
    }
    var canSend: Bool {
        guard ready, !busy, !importing else { return false }
        if answering { return !answer.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        let text = !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return root == nil ? text || !attachments.isEmpty || skill != nil : text && steerable != nil
    }

    func refresh() {
        guard !busy else { return }
        if id != nil { ready = false }
        error = nil
        revision += 1
    }

    // Each revision owns its reads. A send or foreground refresh invalidates older responses.
    func observe() async {
        guard let id, !busy else { return }
        let generation = revision
        var failures = 0
        while !Task.isCancelled && generation == revision {
            do {
                if !ready {
                    let saved: Preferences = try await api.get("sessions/\(id)/preferences")
                    guard generation == revision, !Task.isCancelled else { return }
                    preferences = saved
                }
                let rows = try await api.runs(id)
                let messages = try await api.sync(id, previous: transcript)
                let queue: [FollowUp]? = try? await api.get("sessions/\(id)/follow-ups")
                // A null response clears the goal. A failed read should keep the last known state.
                let target: Goal?
                do {
                    target = try await api.get("sessions/\(id)/goal")
                } catch {
                    target = goal
                }
                let links: [GoalTurn]? = target == nil ? [] : (try? await api.get("sessions/\(id)/goal/runs"))
                guard generation == revision, !Task.isCancelled else { return }
                followUpSyncFailed = queue == nil
                if let queue { followUps = queue }
                goal = target
                if let links {
                    goalTurns = Dictionary(links.filter { $0.trigger != "user" }.map { ($0.runId, $0) },
                                           uniquingKeysWith: { first, _ in first })
                }
                let oldPending = pending
                runs = rows
                if oldPending?.waitReason == "USER",
                   oldPending?.version != pending?.version || oldPending?.id != pending?.id {
                    answer = ""
                }
                transcript = messages
                ready = true
                error = nil
                failures = 0
                guard let active = root else {
                    // Other clients can start work while this conversation stays open.
                    try await Task.sleep(for: .seconds(10))
                    continue
                }
                // While generating, check only this run. Child waits can change independently.
                repeat {
                    try await Task.sleep(for: .seconds(3))
                    if active.waitReason == "CHILD" { break }
                    if followUpSyncFailed || followUps.contains(where: \.open) {
                        let queue: [FollowUp]? = try? await api.get("sessions/\(id)/follow-ups")
                        guard generation == revision, !Task.isCancelled else { return }
                        followUpSyncFailed = queue == nil
                        if let queue { followUps = queue }
                    }
                    let current: Run = try await api.get("runs/\(active.id)")
                    if current.version != active.version || current.status != active.status { break }
                } while !Task.isCancelled && generation == revision
            } catch {
                guard !Task.isCancelled, generation == revision else { return }
                self.error = error.localizedDescription
                ready = false
                guard CloudError.canRetryRead(after: error) else { return }
                failures = min(failures + 1, 5)
                try? await Task.sleep(for: .seconds(2 * failures))
            }
        }
    }

    func listen() async {
        live = ""
        guard let run = root, !run.waiting, !busy else { return }
        let generation = revision
        while !Task.isCancelled && generation == revision && root?.status == "RUNNING" && root?.id == run.id {
            do {
                try await api.stream(run.id) { text in
                    guard !Task.isCancelled, generation == self.revision, self.root?.id == run.id else { return }
                    self.live = text
                }
                try Task.checkCancellation()
                let current: Run = try await api.get("runs/\(run.id)")
                guard generation == revision, !Task.isCancelled else { return }
                if current.status != "RUNNING" {
                    refresh()
                    return
                }
            } catch {
                if Task.isCancelled { return }
                // The independent status read still recovers the durable answer if SSE is unavailable.
            }
            try? await Task.sleep(for: .seconds(2))
        }
    }

    func submit() async {
        guard canSend else { return }
        let message = (answering ? answer : draft).trimmingCharacters(in: .whitespacesAndNewlines)
        if let run = pending, answering {
            await respond(run, fields: ["answer": message])
            return
        }
        if steerable != nil {
            await follow("steer")
            return
        }
        await perform {
            if id == nil { id = try await api.create(workspace: workspace) }
            guard let id else { return }
            let turn = TurnRequest(message: message, modelId: modelOverride, reasoningEffort: effortOverride?.rawValue,
                                   approvalMode: approvalOverride?.rawValue, plan: plan, skill: skill)
            if attachments.contains(where: { $0.data != nil }) { uploadProgress = 0 }
            defer { uploadProgress = nil }
            try await api.send(turn, session: id, attachments: attachments) { self.uploadProgress = $0 }
            draft = ""
            attachments = []
            skill = nil
            plan = false
            approvalOverride = nil
            modelOverride = nil
            effortOverride = nil
        }
    }

    func respond(_ run: Run, fields: [String: String]) async {
        guard ready else { return }
        await perform {
            let current: Run = try await api.get("runs/\(run.id)")
            guard current.waiting, current.version == run.version, current.waitReason == run.waitReason,
                  current.pendingInvocation?.invocationId == run.pendingInvocation?.invocationId else {
                throw CloudError("这项请求已更新，请刷新对话。")
            }
            _ = try await api.mutate("runs/\(run.id)/responses", fields: fields)
            if fields["answer"] != nil { answer = "" }
        }
    }

    func stop() async {
        guard let root else { return }
        await perform {
            _ = try await api.mutate("runs/\(root.id)/cancel", fields: [:])
            answer = ""
        }
    }

    func implement(_ run: Run) async {
        guard let id, ready, root == nil, run.planMode == true, run.status == "COMPLETED" else { return }
        await perform {
            let turn = TurnRequest(message: "开始实施", modelId: modelOverride,
                                   reasoningEffort: effortOverride?.rawValue,
                                   approvalMode: approvalOverride?.rawValue, planRunId: run.id)
            try await api.send(turn, session: id, attachments: []) { _ in }
            modelOverride = nil
            effortOverride = nil
            approvalOverride = nil
        }
    }

    func follow(_ mode: String) async {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let id, let run = steerable, !busy, !text.isEmpty else { return }
        busy = true
        revision += 1
        defer {
            busy = false
            revision += 1
        }
        let submission = FollowUpSubmission(session: id, run: run.id, mode: mode, content: text)
        let requestID = followUpAttempt.requestID(for: submission)
        do {
            let item: FollowUp = try await api.post("sessions/\(id)/runs/\(run.id)/follow-ups",
                                                    body: ["id": requestID, "mode": mode, "content": text])
            followUpAttempt.clear()
            draft = ""
            followUps.removeAll { $0.id == item.id && $0.runId == item.runId }
            followUps.append(item)
            self.error = nil
        } catch {
            let status = (error as? CloudError)?.status
            if let status, (400..<500).contains(status), status != 408 { followUpAttempt.clear() }
            self.error = error.localizedDescription
        }
    }

    @discardableResult
    func withdraw(_ item: FollowUp, edit: Bool = false) async -> Bool {
        guard !busy, !edit || (draft.isEmpty && recoveredFollowUpDraft == nil) else { return false }
        // Do not let the editor/switcher go ahead while a destructive queue
        // change is pending; the exact withdrawn text can always be recovered.
        busy = true
        revision += 1
        defer {
            busy = false
            revision += 1
        }
        do {
            _ = try await api.write("DELETE", "sessions/\(item.sessionId)/runs/\(item.runId)/follow-ups/\(item.id)",
                                    body: ["revision": item.revision])
            followUps.removeAll { $0.id == item.id && $0.runId == item.runId }
            if edit {
                if draft.isEmpty { draft = item.content }
                else { recoveredFollowUpDraft = item.content }
            }
            self.error = nil
            return true
        } catch {
            self.error = error.localizedDescription
            return false
        }
    }

    func extend(_ run: Run) async {
        await perform {
            _ = try await api.write("POST", "runs/\(run.id)/budget", body: run.topUp.fields,
                                    query: [URLQueryItem(name: "wait", value: "0")])
        }
    }

    func saveGoal(_ body: Goal.Edit) async throws {
        if id == nil { try await bindWorkspace() }
        guard let id else { return }
        var body = body
        if let goal, goal.open {
            body.version = goal.version
            self.goal = try await api.updateGoal(id, edit: body)
        } else {
            goal = try await api.post("sessions/\(id)/goal", body: body)
        }
        refresh()
    }

    func goalAction(_ verb: String) async throws {
        guard let id, let goal else { return }
        if verb == "clear" {
            try await api.action("DELETE", "sessions/\(id)/goal")
            self.goal = nil
        } else {
            self.goal = try await api.post("sessions/\(id)/goal/\(verb)", body: ["version": goal.version])
        }
        refresh()
    }

    func rewind(to run: String, mode: String) async throws {
        guard let id else { return }
        struct Result: Decodable { let prompt: String }
        let result: Result = try await api.post("sessions/\(id)/rewind", body: ["run_id": run, "mode": mode])
        transcript = Transcript()
        runs = []
        draft = result.prompt
        refresh()
    }

    private func perform(_ operation: () async throws -> Void) async {
        guard !busy else { return }
        busy = true
        revision += 1
        error = nil
        do {
            try await operation()
            ready = false
            revision += 1
        } catch {
            // Do not replay writes after a dropped response. Reconcile before another submission.
            ready = id == nil
            self.error = error.localizedDescription
            if id != nil, CloudError.canRetryRead(after: error) { revision += 1 }
        }
        busy = false
    }
}
