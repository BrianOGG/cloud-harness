import Foundation
import Observation

@MainActor
@Observable
final class ChatModel {
    let client: APIClient
    let sessionID: String

    private(set) var messages: [SessionMessage] = []
    private(set) var runs: [RunView] = []
    private(set) var traces: [String: TraceRun] = [:]
    private(set) var liveText = ""
    private(set) var loaded = false
    private(set) var busy = false
    private var actionError: String?
    private var refreshError: String?
    var errorMessage: String? { actionError ?? refreshError }

    private(set) var models: [ModelOption] = []
    var modelID = "default"
    var approvalMode = "ask"

    private var tracedStatus: [String: String] = [:]
    private var refreshing = false
    private var dirty = false
    private var clearLiveAfterRefresh = false
    private var followTask: Task<Void, Never>?
    private var followedRunID: String?

    init(client: APIClient, sessionID: String) {
        self.client = client
        self.sessionID = sessionID
    }

    var items: [ChatItem] { Timeline.build(messages: messages, runs: runs, traces: traces, liveText: liveText) }
    var activeRun: RunView? { runs.last { $0.parentId == nil && $0.isActive } }
    /// The question the composer answers: the first one shown, which is the only one that says so.
    var questionRun: RunView? { runs.first { $0.isWaiting && $0.waitReason == "USER" } }
    /// A new message can start a run, or answer a pending question.
    var canSend: Bool { loaded && !busy && (activeRun == nil || questionRun != nil) }
    var canStop: Bool { activeRun != nil }

    /// Loads the session and keeps it current until the task is cancelled.
    func run() async {
        async let preferences = try? client.preferences(sessionID)
        async let options = try? client.listModels()
        if let preferences = await preferences {
            modelID = preferences.modelId
            approvalMode = preferences.approvalMode
        }
        models = await options ?? []
        await refresh()
        loaded = true
        // Child-run waits are not announced on the parent's stream, and another client
        // can start a run in this session, so poll: quickly while active, slowly while idle.
        var idleTicks = 0
        while !Task.isCancelled {
            try? await Task.sleep(for: .seconds(3))
            if Task.isCancelled { break }
            idleTicks = activeRun != nil || refreshError != nil ? 0 : idleTicks + 1
            if idleTicks % 3 == 0 { await refresh() }
        }
        followTask?.cancel()
        followTask = nil
        followedRunID = nil
    }

    func refresh() async {
        if refreshing { dirty = true; return }
        refreshing = true
        defer { refreshing = false }
        repeat {
            dirty = false
            do {
                async let messagePage = client.listMessages(sessionID)
                async let runPage = client.listRuns(sessionID)
                let (newMessages, newRuns) = try await (messagePage, runPage)
                let newTraces = await loadTraces(for: newRuns)
                messages = newMessages
                runs = newRuns
                traces.merge(newTraces) { _, new in new }
                refreshError = nil
            } catch {
                if !Task.isCancelled { refreshError = errorText(error) }
            }
        } while dirty && !Task.isCancelled
        if clearLiveAfterRefresh && refreshError == nil {
            clearLiveAfterRefresh = false
            liveText = ""
        }
        follow()
    }

    private func loadTraces(for runs: [RunView]) async -> [String: TraceRun] {
        let wanted = runs.filter { $0.isActive || tracedStatus[$0.id] != $0.status }
        let client = self.client
        var result: [String: TraceRun] = [:]
        await withTaskGroup(of: (RunView, TraceRun?).self) { group in
            // A long session has many settled runs to read once; keep a few requests in flight.
            var pending = wanted.reversed().makeIterator()
            for _ in 0..<8 {
                guard let run = pending.next() else { break }
                group.addTask { (run, try? await client.trace(run.id).run) }
            }
            for await (run, trace) in group {
                if let next = pending.next() { group.addTask { (next, try? await client.trace(next.id).run) } }
                guard let trace else { continue }
                result[run.id] = trace
                tracedStatus[run.id] = run.status
            }
        }
        return result
    }

    private func follow() {
        let target = activeRun?.id
        guard target != followedRunID else { return }
        followTask?.cancel()
        followedRunID = target
        liveText = ""
        guard let target else { followTask = nil; return }
        followTask = Task { [weak self] in await self?.follow(runID: target) }
    }

    private func follow(runID: String) async {
        var last = 0
        while !Task.isCancelled {
            // A new connection resends the response in progress as one delta.
            liveText = ""
            do {
                for try await event in client.events(runID, after: last) {
                    if event.seq > 0 { last = event.seq }
                    handle(event)
                }
                if Task.isCancelled { return }
                await refresh()
                if followedRunID != runID { return }
            } catch {
                if Task.isCancelled { return }
            }
            try? await Task.sleep(for: .seconds(1.5))
        }
    }

    private func handle(_ event: HarnessEvent) {
        switch event.type {
        case "stream.delta":
            if clearLiveAfterRefresh {
                clearLiveAfterRefresh = false
                liveText = ""
            }
            liveText += event.json()?["text"]?.stringValue ?? ""
        case "stream.reset":
            liveText = ""
        default:
            guard event.seq > 0 else { return }
            // The finished response becomes a transcript row; drop the live copy once it is loaded.
            if event.type == "model.completed" { clearLiveAfterRefresh = true }
            Task { await refresh() }
        }
    }

    private func perform(_ action: () async throws -> Void) async {
        guard !busy else { return }
        busy = true
        defer { busy = false }
        do {
            try await action()
            actionError = nil
        } catch {
            actionError = errorText(error)
        }
        await refresh()
    }

    /// Returns false when the text was not accepted and should stay in the composer.
    func send(_ text: String) async -> Bool {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, canSend else { return false }
        var sent = false
        await perform {
            if let run = questionRun {
                _ = try await client.respond(run.id, .init(answer: text))
            } else {
                _ = try await client.createRun(sessionID, message: text, modelID: modelID, approvalMode: approvalMode)
            }
            sent = true
        }
        return sent
    }

    func decide(_ run: RunView, _ decision: String) async {
        await perform { _ = try await client.respond(run.id, .init(decision: decision)) }
    }

    func extendBudget(_ run: RunView, _ body: APIClient.Response) async {
        await perform { _ = try await client.respond(run.id, body) }
    }

    func stop() async {
        guard let run = activeRun else { return }
        await perform { _ = try await client.cancel(run.id) }
    }
}
