import AppKit
import Observation

struct RewindRequest: Identifiable {
    let run: RunDetail
    let retry: Bool
    var id: String { run.id + (retry ? ":retry" : ":rewind") }
}

/// State of the Runs area for one workspace. It rides on `WorkspaceStore`, which stays the owner of the
/// conversation; this store only adds what plan review, follow-ups, goals and the inspector need.
@MainActor
@Observable
final class RunsStore {
    @ObservationIgnored private static let table = NSMapTable<WorkspaceStore, RunsStore>.weakToStrongObjects()

    static func of(_ store: WorkspaceStore) -> RunsStore {
        if let existing = table.object(forKey: store) { return existing }
        let created = RunsStore(store)
        table.setObject(created, forKey: store)
        return created
    }

    @ObservationIgnored private unowned let store: WorkspaceStore
    func thumbnails(for id: String) -> [NSImage] {
        WorkspacePanels.state(for: store)?.attachments.sentThumbnails.object(forKey: id as NSString) as? [NSImage] ?? []
    }

    private var api: APIClient { store.api }

    private(set) var session: String?
    var details: [RunDetail] = []
    var traces: [String: RunTrace] = [:]
    var inspected: String?
    var goal: SessionGoal?
    var goalRuns: [GoalRunLink] = []
    var followUps: [FollowUpItem] = []
    private struct FollowUpSubmission: Equatable {
        let session, run, mode, content: String
    }
    @ObservationIgnored private var followUpAttempt: (submission: FollowUpSubmission, id: String)?
    var compaction: CompactionJob?

    var busy: Set<String> = []
    var notice: String?
    var rewind: RewindRequest?
    var editingGoal = false

    @ObservationIgnored private var loadingTraces: Set<String> = []
    @ObservationIgnored private var tracing: Set<String> = []
    @ObservationIgnored private var noticeTask: Task<Void, Never>?

    private init(_ store: WorkspaceStore) { self.store = store }

    // MARK: Derived

    var roots: [RunDetail] { details.filter { $0.parentId == nil } }
    var latestRoot: RunDetail? { roots.last }
    var activeRoot: RunDetail? { roots.last { $0.active } }
    func detail(_ id: String?) -> RunDetail? { id.flatMap { id in details.first { $0.id == id } } }
    func children(of id: String) -> [RunDetail] { details.filter { $0.parentId == id } }
    var inspectedRun: RunDetail? { detail(inspected) ?? activeRoot ?? latestRoot }

    /// The plan the composer offers for review: the latest root run when it is a finished plan.
    var reviewablePlan: RunDetail? {
        guard let run = latestRoot, run.planMode == true, run.status == "COMPLETED" else { return nil }
        return run
    }

    var followUpTargets: [RunDetail] { roots.filter(\.active) }

    // MARK: Refresh

    /// Polls while the session is open; faster while something is running.
    func watch(_ id: String?) async {
        if session != id { reset(id) }
        guard id != nil else { return }
        while !Task.isCancelled {
            await refresh()
            let lively = compacting || activeRoot != nil || goal?.running == true || followUps.contains(where: \.pending)
            try? await Task.sleep(for: .milliseconds(lively ? 1500 : 6000))
        }
    }

    private func reset(_ id: String?) {
        session = id
        details = []
        traces = [:]
        inspected = nil
        goal = nil
        goalRuns = []
        followUps = []
        compaction = nil
        notice = nil
        rewind = nil
        loadingTraces = []
        tracing = []
    }

    func refresh() async {
        guard let id = session else { return }
        async let nextDetails = try? api.runDetails(id)
        async let nextGoal = fetchGoal(id)
        async let nextFollowUps = try? api.followUps(id)
        let (loaded, goalResult, queue) = await (nextDetails, nextGoal, nextFollowUps)
        guard session == id, !Task.isCancelled else { return }
        if let loaded, loaded != details {
            let previous = latestRoot?.id
            details = loaded
            if previous != latestRoot?.id, compaction?.status == "done" { compaction = nil }
        }
        if goalResult.loaded, goalResult.goal != goal {
            goal = goalResult.goal
            goalRuns = goalResult.goal == nil ? [] : ((try? await api.goalRuns(id)) ?? goalRuns)
        }
        if let queue, queue != followUps { followUps = queue }
        // A goal or a queued follow-up starts runs on its own; hand them to the shell's event stream.
        // A turn may also start and finish between two polls, so any unknown root reloads the transcript.
        let known = Set(store.runs.map(\.id))
        if !store.sending, store.selection == id, roots.contains(where: { !known.contains($0.id) }) {
            await store.reloadConversation(id)
            if let active = activeRoot, store.selection == id { store.follow(active.id, in: id) }
        }
        var active = Set(roots.filter(\.active).map(\.id))
        if let inspectedRun, inspectedRun.active { active.insert(inspectedRun.id) }
        // A run that just finished is read once more for its final tool results.
        let wanted = active.union(tracing)
        tracing = active
        for run in wanted { await loadTrace(run, force: true) }
        if let job = compaction, compacting, let next = try? await api.compaction(job.id), compaction == job {
            await updateCompaction(next, sessionID: id)
        }
    }

    /// A session without a goal is a successful answer, not a failed read.
    private func fetchGoal(_ id: String) async -> (loaded: Bool, goal: SessionGoal?) {
        do { return (true, try await api.goal(id)) } catch { return (false, nil) }
    }

    func loadTrace(_ run: String, force: Bool = false) async {
        if !force, traces[run] != nil || loadingTraces.contains(run) { return }
        loadingTraces.insert(run)
        defer { loadingTraces.remove(run) }
        let id = session
        guard let trace = try? await api.trace(run), session == id else { return }
        if traces[run] != trace { traces[run] = trace }
    }

    func show(_ text: String) {
        notice = text
        noticeTask?.cancel()
        noticeTask = Task { [weak self] in
            try? await Task.sleep(for: .seconds(4))
            if !Task.isCancelled { self?.notice = nil }
        }
    }

    func inspect(_ run: String) {
        inspected = run
        NotificationCenter.default.post(name: .nativeCommand, object: "inspector")
    }

    /// Runs one action at a time per key and reports failures through the shell's alert.
    @discardableResult
    func perform(_ key: String, _ work: () async throws -> Void) async -> Bool {
        guard !busy.contains(key) else { return false }
        busy.insert(key)
        defer { busy.remove(key) }
        do { try await work(); return true } catch { store.report(error); return false }
    }

    private func started(_ run: RunView) async {
        await store.reloadConversation(run.sessionId)
        store.follow(run.id, in: run.sessionId)
        await refresh()
    }

    // MARK: Plans

    func implement(_ plan: RunDetail) async {
        await perform("plan:" + plan.id) {
            let run = try await api.startRun(plan.sessionId, message: "开始实施", preferences: store.preferences, planRun: plan.id)
            store.planMode = false
            await started(run)
        }
    }

    /// Asks for a new read-only plan. The request never names the reviewed plan as `plan_run_id`
    /// (that would turn it into an implementation); an older plan is quoted so the model revises
    /// that text instead of the latest one in the conversation.
    func revise(_ plan: RunDetail, feedback: String) async -> Bool {
        let note = feedback.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !note.isEmpty else { return false }
        var message = note
        if plan.id != latestRoot?.id, let text = plan.finalAnswer, !text.isEmpty {
            let quoted = text.components(separatedBy: "\n").map { "> " + $0 }.joined(separator: "\n")
            message = "请基于下面这份较早的计划修改，而不是最新的计划：\n\n" + quoted + "\n\n修改意见：\n" + note
        }
        return await perform("plan:" + plan.id) {
            let run = try await api.startRun(plan.sessionId, message: message, preferences: store.preferences, plan: true)
            store.planMode = true
            await started(run)
        }
    }

    // MARK: Waiting runs

    func reconcile(_ run: String, session: String, decision: String) async {
        await perform("approval:" + run + ":reconcile") {
            _ = try await api.respond(run, decision: decision)
            await store.reloadConversation(session)
            if let root = store.activeRun { store.follow(root.id, in: session) }
            await refresh()
        }
    }

    func extendBudget(_ run: RunDetail, _ value: BudgetExtension) async {
        await perform("budget:" + run.id) {
            let next = try await api.extendBudget(run.id, value)
            if run.parentId == nil { await started(next) } else { await refresh() }
        }
    }

    func cancel(_ run: String) async {
        await perform("cancel:" + run) {
            try await api.cancel(run)
            await refresh()
        }
    }

    // MARK: Follow-ups

    func sendFollowUp(_ text: String, mode: String, target: RunDetail) async -> Bool {
        let content = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !content.isEmpty, mode != "steer" || target.status == "RUNNING" else { return false }
        return await perform("follow-up") {
            let submission = FollowUpSubmission(session: target.sessionId, run: target.id, mode: mode, content: content)
            let id = followUpAttempt.flatMap { $0.submission == submission ? $0.id : nil } ?? UUID().uuidString
            followUpAttempt = (submission, id)
            do {
                let item = try await api.sendFollowUp(target.sessionId, run: target.id, id: id, mode: mode, content: content)
                if session == target.sessionId { merge(item) }
                followUpAttempt = nil
            } catch {
                let status = (error as? APIError)?.status
                if let status, (400..<500).contains(status), status != 408 { followUpAttempt = nil }
                throw error
            }
        }
    }

    func changeFollowUp(_ item: FollowUpItem, content: String?) async -> Bool {
        await perform("follow-up:" + item.key) {
            let updated = try await api.changeFollowUp(item, content: content)
            merge(updated)
            if content == nil, updated.status == "cancelled" { show("已撤回待发消息") }
        }
    }

    private func merge(_ item: FollowUpItem) {
        if let index = followUps.firstIndex(where: { $0.key == item.key }) {
            if followUps[index].revision <= item.revision { followUps[index] = item }
        } else {
            followUps.append(item)
        }
    }

    // MARK: Goal

    func reloadGoal() async {
        guard let id = session else { return }
        let next = await fetchGoal(id)
        if next.loaded, session == id {
            goal = next.goal
            goalRuns = next.goal == nil ? [] : ((try? await api.goalRuns(id)) ?? [])
        }
    }

    func setGoalPaused(_ paused: Bool) async {
        guard let goal else { return }
        await perform("goal") {
            defer { Task { await self.reloadGoal() } }
            self.goal = try await api.setGoalPaused(goal.sessionId, paused, version: goal.version)
            show(paused ? "已暂停持久目标" : "已继续执行目标")
        }
    }

    /// Creates a goal in the open session, creating the session first when none is open.
    func createGoal(_ body: [String: Any]) async throws {
        var id = store.selection
        if id == nil {
            let created = try await api.createSession(isolated: store.isolateNewSession)
            store.isolateNewSession = false
            await store.reloadSessions()
            if let objective = body["objective"] as? String { store.rename(created, to: WorkspaceStore.suggestedTitle(objective)) }
            store.selection = created
            id = created
        }
        guard let id else { return }
        let created = try await api.createGoal(id, body)
        if session == id { goal = created }
        await refresh()
    }

    func patchGoal(_ body: [String: Any], resume: Bool) async throws {
        guard let goal else { return }
        var next = try await api.patchGoal(goal.sessionId, body)
        if resume { next = try await api.setGoalPaused(goal.sessionId, false, version: next.version) }
        self.goal = next
    }

    func clearGoal() async throws {
        guard let goal else { return }
        self.goal = try await api.clearGoal(goal.sessionId)
    }

    // MARK: Rewind and compaction

    func rewindPreview(_ run: RunDetail) async throws -> RewindPreview { try await api.rewindPreview(run.sessionId, run: run.id) }

    func rewind(_ request: RewindRequest, mode: String) async throws {
        let run = request.run
        let result = try await api.rewind(run.sessionId, run: run.id, mode: mode)
        traces = traces.filter { key, _ in key != run.id }
        if inspected == run.id { inspected = nil }
        await store.reloadConversation(run.sessionId)
        await store.reloadSessions()
        await refresh()
        let prompt = result.prompt ?? ""
        let restored = result.restoredFiles ?? 0
        if request.retry {
            show(restored > 0 ? "已还原 \(restored) 个文件并重新生成" : "正在重试本轮")
            guard !prompt.isEmpty, store.selection == run.sessionId else { return }
            let source = run.planSourceRunId.flatMap { $0.isEmpty ? nil : $0 }
            let next = try await api.startRun(run.sessionId, message: prompt, preferences: store.preferences, plan: run.planMode == true, planRun: source)
            await started(next)
        } else {
            let draft = store.drafts[run.sessionId] ?? ""
            let unsent = !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && draft != prompt
            if !prompt.isEmpty { store.drafts[run.sessionId] = unsent ? prompt + "\n\n" + draft : prompt }
            let placement = !unsent || prompt.isEmpty ? "原消息已放回输入框" : "原消息已放回输入框，排在未发送的草稿之前"
            show(restored > 0 ? "已回滚并还原 \(restored) 个文件，" + placement : "已回滚到此轮，" + placement)
        }
    }

    var compacting: Bool { compaction?.status == "pending" || compaction?.status == "running" }

    private func updateCompaction(_ job: CompactionJob, sessionID: String) async {
        guard session == sessionID else { return }
        compaction = job
        if job.status == "done" {
            await store.reloadConversation(sessionID)
        }
    }

    func compact() async {
        guard let id = session, !compacting else { return }
        await perform("compact") {
            try await updateCompaction(api.compact(id), sessionID: id)
        }
    }

    func retryCompaction() async {
        guard let id = session, let job = compaction, job.status == "failed" else { return }
        await perform("compact") {
            try await updateCompaction(api.retryCompaction(job.id), sessionID: id)
        }
    }
}
