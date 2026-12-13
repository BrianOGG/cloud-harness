import Foundation
import Observation

@MainActor @Observable
final class Chat {
    let api: CloudAPI
    private(set) var id: String?
    var workspace: String?
    private(set) var modelOverride: String?
    var effortOverride: Effort?
    private(set) var preferences: Preferences?
    private(set) var transcript = Transcript()
    private(set) var runs: [Run] = []
    private(set) var live = ""
    private(set) var revision = 0
    private(set) var busy = false
    private(set) var ready: Bool
    private(set) var error: String?
    var draft = ""
    var answer = ""
    var attachments: [Attachment] = []
    var importing = false
    var skill: String?
    var plan = false
    var approvalOverride: ApprovalMode?
    private(set) var uploadProgress: Double?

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
        id = conversation?.id
        workspace = conversation?.workspace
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
    var canSend: Bool {
        guard ready, !busy, !importing else { return false }
        if answering { return !answer.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        return root == nil && (!draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                                || !attachments.isEmpty || skill != nil)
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
                guard generation == revision, !Task.isCancelled else { return }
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
                    let current: Run = try await api.get("runs/\(active.id)")
                    if current.version != active.version || current.status != active.status { break }
                } while !Task.isCancelled && generation == revision
            } catch {
                guard !Task.isCancelled, generation == revision else { return }
                self.error = error.localizedDescription
                ready = false
                failures += 1
                if failures >= 3 { return }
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
        }
        busy = false
    }
}
