import Foundation
import Observation

/// App-wide state for one open workspace. Views read it; only the store calls the API.
@MainActor
@Observable
final class WorkspaceStore {
    let api: APIClient
    let hosts: Hosts
    let host: ServiceHost
    let isBot: Bool
    var workspace: URL { host.workspace }
    var scope: String { (isBot ? "bot." : "") + host.id }
    let feed: BotFeed
    var botSettings: BotSettings?
    var botIssue: String?
    var botDetails = false
    var botReady: Bool { botSettings?.enabled == true && botIssue == nil }
    var botChat: Bool { isBot && !botDetails }
    @ObservationIgnored private var settingsRequest = 0

    var sessions: [SessionView] = []
    var pendingArchive: SessionView?
    private var archiving: Set<String> = []
    @ObservationIgnored private var selectionRevision = 0
    var selection: String? {
        didSet { if oldValue != selection { selectionRevision += 1 } }
    }
    var messages: [SessionMessage] = []
    var runs: [RunView] = []
    var models: [ModelOption] = []
    private var savedPreferences: SessionPreferences?
    var preferences: SessionPreferences? {
        get {
            guard let first = models.first else { return savedPreferences }
            if var saved = savedPreferences,
               let option = models.first(where: { $0.id == saved.modelId || $0.legacyID == saved.modelId }) {
                saved.modelId = option.id
                return saved
            }
            return SessionPreferences(approvalMode: savedPreferences?.approvalMode ?? "ask",
                                      modelId: first.id, reasoningEffort: "default")
        }
        set { savedPreferences = newValue }
    }
    var liveText = ""
    var stoppedReplies: [String: String] = [:]
    var needsProvider = false
    @ObservationIgnored private var committed = false
    @ObservationIgnored private var lastDelta = ""
    @ObservationIgnored private var pendingRender: Task<Void, Never>?

    private func resetLiveText() {
        pendingRender?.cancel()
        pendingRender = nil
        lastDelta = ""
        liveText = ""
    }

    // Coalesce token bursts before reparsing and laying out the transcript.
    private func appendDelta(_ text: String) {
        lastDelta += text
        guard pendingRender == nil else { return }
        pendingRender = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(100))
            guard !Task.isCancelled, let self else { return }
            self.liveText = self.lastDelta
            self.pendingRender = nil
        }
    }

    var planMode = false
    var isolateNewSession = false
    var showArchived = false
    var search = ""
    var loadingSessions = true
    var loadingMessages = false
    var sending = false
    var errorMessage: String?
    var titles: [String: String]
    var drafts: [String: String] = [:]
    /// Measured width of the split-view sidebar, used to mirror the reference three-column layout.
    var sidebarWidth: Double?
    /// One-shot sidebar edit requests posted by menu commands.
    var renameRequestID: String?
    var deleteRequestID: String?
    /// Settings live inside the workspace window, following the reference desktop UI.
    var settingsVisible = false
    var settingsPane: String?

    /// Lets a composer accessory start the run itself so it can add attached files and images.
    /// Sidebar keyboard navigation must not hand focus back to the composer after every row move.
    @ObservationIgnored var focusComposerOnSelection = true
    @ObservationIgnored var runStarter: ((_ session: String, _ message: String, _ preferences: SessionPreferences?, _ plan: Bool, _ draftSession: String?) async throws -> RunView)?
    @ObservationIgnored private var stream: Task<Void, Never>?
    @ObservationIgnored private var refresh: Task<Void, Never>?
    @ObservationIgnored private var preferenceWrite: Task<Void, Never>?
    @ObservationIgnored private var following: String?
    @ObservationIgnored private var streamTurn: UUID?
    @ObservationIgnored private var sessionRequest = 0
    @ObservationIgnored private var appliedSessionRequest = 0
    @ObservationIgnored private let defaults = UserDefaults.standard
    @ObservationIgnored private var titlesKey: String { "nativeTitles." + scope }

    init(api: APIClient, host: ServiceHost, hosts: Hosts, bot: Bool) {
        self.api = api
        self.host = host
        self.hosts = hosts
        self.isBot = bot
        feed = BotFeed(hosts: hosts, origin: host.id)
        titles = [:]
        titles = defaults.dictionary(forKey: titlesKey) as? [String: String] ?? [:]
    }

    func refreshBot(sync: Bool = false) async {
        settingsRequest += 1
        let revision = settingsRequest
        do {
            let settings = try await api.bot()
            guard revision == settingsRequest, !Task.isCancelled else { return }
            try hosts.observe(settings, for: host, sync: sync && !isBot)
            botSettings = settings
            botIssue = nil
        } catch {
            guard revision == settingsRequest, !isCancellation(error) else { return }
            botSettings = nil
            botIssue = Self.hostError(error)
        }
    }

    static func hostError(_ error: Error) -> String {
        switch (error as? APIError)?.status {
        case 401, 403: return "连接令牌无效或权限不足，请重新配对。"
        case 404, 405: return "当前服务暂不支持此功能，请更新服务。"
        default:
            if error is DecodingError { return "服务返回的格式不兼容，请检查版本。" }
            if error is URLError { return "无法连接主机，请检查网络和服务地址。" }
            return error.localizedDescription
        }
    }

    func reportSidebarWidth(_ width: CGFloat) {
        let rounded = Double(width.rounded())
        if sidebarWidth != rounded { sidebarWidth = rounded }
    }

    func selectSession(_ id: String?, focusComposer: Bool = true) {
        focusComposerOnSelection = focusComposer
        selection = id
    }

    func requestRenameSelected() {
        guard let selection else { return }
        renameRequestID = selection
    }

    func requestDeleteSelected() {
        guard let selection else { return }
        deleteRequestID = selection
    }

    func shutdown() {
        settingsRequest += 1
        stream?.cancel()
        refresh?.cancel()
        api.invalidate()
    }

    // MARK: Sessions

    var visibleSessions: [SessionView] {
        let query = search.trimmingCharacters(in: .whitespaces).lowercased()
        return sessions
            .filter { ($0.archivedAt != nil) == showArchived }
            .filter { query.isEmpty || title(for: $0).lowercased().contains(query) }
            .sorted { $0.updatedAt > $1.updatedAt }
    }

    func title(for session: SessionView) -> String {
        if let custom = titles[session.id], !custom.isEmpty { return custom }
        if let title = session.title, !title.isEmpty { return title }
        return "新对话"
    }

    var selectedSession: SessionView? { sessions.first { $0.id == selection } }
    var currentDirectory: URL {
        guard let path = selectedSession?.workspace, !path.isEmpty else { return workspace }
        return URL(fileURLWithPath: path, isDirectory: true)
    }
    var activeRun: RunView? { runs.last { $0.parentId == nil && $0.active } }
    var latestRun: RunView? { runs.last { $0.parentId == nil } }
    /// The run blocked on the user, which may be a delegated child while its parent waits on it.
    var blockedRun: RunView? {
        // Several delegated runs can wait at once; what the user can answer comes before a pause.
        for reason in ["APPROVAL", "USER", "BUDGET", "RECONCILIATION"] {
            if let run = runs.first(where: { $0.status == "WAITING" && $0.waitReason == reason }) { return run }
        }
        return nil
    }
    /// The top-level run that a possibly delegated run belongs to.
    func turn(of run: RunView) -> RunView {
        var current = run
        while let parent = current.parentId, let next = runs.first(where: { $0.id == parent }), next.id != current.id {
            current = next
        }
        return current
    }
    private var runningRun: RunView? { runs.last { $0.status == "RUNNING" } }

    var opensNewChat = false
    var restoredSelection: String?
    var restoredPanels: PanelsState.Snapshot?

    func start() async {
        if isBot {
            loadingSessions = true
            await refreshBot()
            guard botReady else { loadingSessions = false; return }
        } else {
            Task { await refreshBot(sync: true) }
        }
        await reloadSessions()
        if let restoredSelection, !opensNewChat, selection == nil,
           sessions.contains(where: { $0.id == restoredSelection && $0.archivedAt == nil }) {
            selection = restoredSelection
        }
        if isBot, selection == nil, !opensNewChat {
            selection = sessions.filter { $0.archivedAt == nil }.min {
                (SettingsFormat.date($0.createdAt ?? $0.updatedAt) ?? .distantFuture)
                    < (SettingsFormat.date($1.createdAt ?? $1.updatedAt) ?? .distantFuture)
            }?.id
        }
        if let options = try? await api.models() {
            models = options
            needsProvider = options.isEmpty
        }
        let hasNewDraft = drafts[""] != nil || WorkspacePanels.state(for: self)?.attachments.drafts[""] != nil
        if !isBot && selection == nil && !hasNewDraft && !opensNewChat { selection = visibleSessions.first?.id }
        // A deleted or archived session can fall back to a different workspace.
        if let restoredPanels, !opensNewChat, selection == restoredSelection {
            WorkspacePanels.state(for: self)?.restore(restoredPanels)
        }
        restoredPanels = nil
        restoredSelection = nil
    }

    func reloadSessions(silent: Bool = false) async {
        guard !isBot || botReady else { return }
        sessionRequest += 1
        let request = sessionRequest
        let previous = Set(sessions.map(\.id))
        do {
            let rows = try await api.sessions().filter { ($0.bot == true) == isBot }
            guard request > appliedSessionRequest, !Task.isCancelled else { return }
            appliedSessionRequest = request
            let removed = previous.subtracting(rows.map(\.id))
            if !removed.isEmpty {
                for id in removed {
                    titles[id] = nil
                    drafts[id] = nil
                    WorkspacePanels.state(for: self)?.attachments.drafts[id] = nil
                }
                defaults.set(titles, forKey: titlesKey)
                if let selection, removed.contains(selection) { newChat() }
            }
            if rows != sessions { sessions = rows }
        } catch { if !silent && request > appliedSessionRequest { report(error) } }
        loadingSessions = false
    }

    static func suggestedTitle(_ message: String) -> String {
        let line = message.split(whereSeparator: \.isNewline).first ?? ""
        guard line.count > 80 else { return String(line) }
        let prefix = line.prefix(79)
        if let space = prefix.lastIndex(where: \.isWhitespace), prefix[..<space].count >= 60 {
            return String(prefix[..<space]) + "…"
        }
        return String(prefix) + "…"
    }

    func rename(_ id: String, to title: String) {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        titles[id] = trimmed.isEmpty ? nil : trimmed
        defaults.set(titles, forKey: titlesKey)
    }

    func newChat() {
        if isBot {
            botDetails = false
            WorkspacePanels.state(for: self)?.close()
        }
        opensNewChat = true
        if selection == nil { selectionRevision += 1 }
        selection = nil
        planMode = false
    }

    func showSettings(pane: String? = nil) {
        if let pane { settingsPane = pane }
        settingsVisible = true
    }

    func closeSettings() {
        settingsVisible = false
    }

    func setArchived(_ id: String, _ archived: Bool, stop: Bool = false) async {
        guard !archiving.contains(id) else { return }
        let session = sessions.first { $0.id == id }
        if archived, !stop, let session,
           session.latestRunStatus == "RUNNING" || session.latestRunStatus == "WAITING" {
            pendingArchive = session
            return
        }
        archiving.insert(id)
        defer { archiving.remove(id) }
        do {
            try await api.setArchived(id, archived, stop: stop)
            if selection == id { selection = nil }
            await reloadSessions()
        } catch let error as APIError where archived && !stop && error.status == 409 && session != nil {
            pendingArchive = session
        } catch let error as APIError where archived && error.status == 400 && error.localizedDescription.contains("run_policy") {
            report(APIError(status: 400, message: "此服务版本不支持安全归档，请先更新服务。"))
        } catch where stop {
            report(APIError(status: (error as? APIError)?.status ?? 0, message: "未能确认停止并归档：\(error.localizedDescription)"))
        } catch { report(error) }
    }

    func delete(_ id: String) async {
        do {
            try await api.deleteSession(id)
            if selection == id { selection = nil }
            rename(id, to: "")
            drafts[id] = nil
            await reloadSessions()
        } catch { report(error) }
    }

    // MARK: Conversation

    /// Called when the sidebar selection changes.
    func open(_ id: String?) async {
        stream?.cancel()
        refresh?.cancel()
        committed = false
        resetLiveText()
        messages = []
        runs = []
        preferences = nil
        guard let id else { return }
        loadingMessages = true
        await reloadConversation(id)
        loadingMessages = false
        guard selection == id else { return }
        let loaded = try? await api.preferences(id)
        guard selection == id else { return }
        preferences = loaded
        if let run = runningRun ?? activeRun { follow(run.id, in: id) }
    }

    func reloadConversation(_ id: String) async {
        do {
            async let nextMessages = api.messages(id)
            async let nextRuns = api.runs(id)
            let (loadedMessages, loadedRuns) = try await (nextMessages, nextRuns)
            guard selection == id else { return }
            messages = loadedMessages
            runs = loadedRuns
            if let index = sessions.firstIndex(where: { $0.id == id }) {
                let latest = loadedRuns.last(where: { $0.parentId == nil }) ?? loadedRuns.last
                sessions[index].latestRunStatus = latest?.status
            }
        } catch {
            guard selection == id, !Task.isCancelled else { return }
            if (error as? APIError)?.status == 404 {
                await reloadSessions(silent: true)
                guard selection == id else { return }
            }
            report(error)
        }
    }

    /// Returns whether the server accepted the message, so the caller keeps the draft otherwise.
    @discardableResult
    func send(_ text: String) async -> Bool {
        let message = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !message.isEmpty, !sending, !isBot || botReady else { return false }
        if needsProvider && blockedRun == nil {
            showSettings(pane: NativeSettings.providers)
            return false
        }
        sending = true
        defer { sending = false }
        let origin = selection
        let originRevision = selectionRevision
        let draftPlan = planMode
        let answering = blockedRun
        let savedWrite = preferenceWrite
        var runPreferences = preferences
        if origin != nil, let saved = savedPreferences,
           models.contains(where: { $0.id == saved.modelId || $0.legacyID == saved.modelId }) {
            // Existing sessions already store reasoning server-side. Omitting the cached
            // value lets the server honor a newer preference saved by another client.
            runPreferences?.reasoningEffort = nil
        }
        do {
            let id: String
            if let origin {
                id = origin
            } else {
                let isolated = isolateNewSession && !isBot
                id = try await api.createSession(isolated: isolated, bot: isBot)
                await reloadSessions()
                if selectionRevision == originRevision {
                    isolateNewSession = false
                    selection = id
                }
                if titles[id] == nil { rename(id, to: Self.suggestedTitle(message)) }
            }
            if origin != nil, let run = answering, run.waitReason == "USER" {
                _ = try await api.respond(run.id, answer: message)
                await reloadConversation(id)
                follow(run.id, in: id)
                return true
            }
            await savedWrite?.value
            let run = if let runStarter {
                try await runStarter(id, message, runPreferences, draftPlan, origin)
            } else {
                try await api.createRun(id, message: message, preferences: runPreferences, plan: draftPlan)
            }
            await reloadConversation(id)
            follow(run.id, in: id)
            return true
        } catch {
            report(error)
            return false
        }
    }

    func decide(_ run: RunView, approve: Bool) async {
        do {
            _ = try await api.respond(run.id, decision: approve ? "approve" : "deny")
            await reloadConversation(run.sessionId)
            follow(run.id, in: run.sessionId)
        } catch { report(error) }
    }

    func implement(_ plan: RunView) async {
        do {
            await preferenceWrite?.value
            let run = try await api.implementPlan(plan.sessionId, planRun: plan.id, preferences: preferences)
            planMode = false
            await reloadConversation(plan.sessionId)
            follow(run.id, in: plan.sessionId)
        } catch { report(error) }
    }

    func cancelActiveRun() async {
        guard let run = activeRun else { return }
        do { try await api.cancel(run.id) } catch { report(error) }
    }

    func cancel(_ run: RunView) async {
        do {
            try await api.cancel(run.id)
            await reloadConversation(run.sessionId)
        } catch { report(error) }
    }

    func savePreferences(_ value: SessionPreferences) {
        preferences = value
        guard let id = selection else { return }
        let previous = preferenceWrite
        preferenceWrite = Task { [weak self, previous] in
            _ = await previous?.value
            guard let self else { return }
            do { try await self.api.save(value, for: id) } catch { self.report(error) }
        }
    }

    /// Follows one run's event stream, reconnecting from the last durable event.
    func follow(_ run: String, in session: String) {
        guard selection == session else { return }
        // Callers ask again on every poll; restarting would replay the run and drop the text shown so far.
        if following == run, let stream, !stream.isCancelled { return }
        stream?.cancel()
        following = run
        refresh?.cancel()
        committed = false
        resetLiveText()
        let turn = UUID()
        streamTurn = turn
        stream = Task { [weak self] in
            defer { if let self, self.streamTurn == turn { self.following = nil } }
            var after = 0
            var attempts = 0
            while !Task.isCancelled, let self {
                do {
                    // Each connection starts with the complete in-flight delta.
                    var replay = true
                    for try await event in self.api.events(run, after: after) {
                        guard !Task.isCancelled, self.streamTurn == turn, self.selection == session else { return }
                        if replay && event.type == "stream.delta" {
                            self.resetLiveText()
                            replay = false
                        }
                        attempts = 0
                        if event.seq > after { after = event.seq }
                        self.apply(event, session: session)
                    }
                } catch {
                    if Task.isCancelled { return }
                }
                await self.reloadConversation(session)
                await self.reloadSessions()
                guard !Task.isCancelled, self.streamTurn == turn, self.selection == session else { return }
                guard let current = self.runs.first(where: { $0.id == run }), current.status == "RUNNING" else {
                    self.finishStream(run)
                    // Work moves between a parent and its delegated runs; keep streaming whichever is running.
                    if let next = self.runningRun, next.id != run { self.follow(next.id, in: session) }
                    return
                }
                attempts += 1
                try? await Task.sleep(for: .milliseconds(min(4000, 300 * attempts)))
            }
        }
    }

    private func finishStream(_ run: String) {
        if runs.first(where: { $0.id == run })?.status == "CANCELLED", !lastDelta.isEmpty {
            stoppedReplies[run] = lastDelta
        }
        committed = false
        resetLiveText()
    }

    private func apply(_ event: ServerEvent, session: String) {
        switch event.type {
        case "stream.delta":
            guard let object = try? JSONSerialization.jsonObject(with: Data(event.data.utf8)) as? [String: Any] else { return }
            if committed {
                committed = false
                resetLiveText()
            }
            appendDelta((object["text"] ?? object["delta"] ?? object["content"]) as? String ?? "")
        case "stream.reset":
            resetLiveText()
        default:
            // Durable facts changed: reread once the burst settles, then drop the committed live text.
            if event.type == "model.completed" {
                pendingRender?.cancel()
                pendingRender = nil
                liveText = lastDelta
                lastDelta = ""
                committed = true
            }
            refresh?.cancel()
            refresh = Task { [weak self] in
                try? await Task.sleep(for: .milliseconds(120))
                guard !Task.isCancelled, let self else { return }
                await self.reloadConversation(session)
                guard !Task.isCancelled, self.selection == session else { return }
                if let run = self.following, self.runs.contains(where: { $0.id == run && !$0.active }) {
                    self.finishStream(run)
                } else if self.committed {
                    self.committed = false
                    self.liveText = ""
                }
                if let followed = self.following, self.runs.first(where: { $0.id == followed })?.status != "RUNNING",
                   let next = self.runningRun { self.follow(next.id, in: session) }
            }
        }
    }

    func report(_ error: Error) {
        if error is CancellationError || (error as? URLError)?.code == .cancelled { return }
        errorMessage = api.local ? error.localizedDescription : Self.hostError(error)
    }
}
