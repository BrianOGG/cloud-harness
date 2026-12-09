import Foundation

extension APIClient {
    private static func session(_ id: String) -> String { "/v1/sessions/" + escape(id) }
    private static func run(_ id: String) -> String { "/v1/runs/" + escape(id) }
    private static func query(_ items: [String: String]) -> String {
        var parts = URLComponents()
        parts.queryItems = items.sorted { $0.key < $1.key }.map { URLQueryItem(name: $0.key, value: $0.value) }
        return parts.percentEncodedQuery.map { "?" + $0.replacingOccurrences(of: "+", with: "%2B") } ?? ""
    }

    func runDetails(_ session: String) async throws -> [RunDetail] { try await get(Self.session(session) + "/runs") }
    func runDetail(_ run: String) async throws -> RunDetail { try await get(Self.run(run)) }
    func trace(_ run: String) async throws -> RunTrace { try await get(Self.run(run) + "/trace") }
    func memoryRecall(_ run: String) async throws -> [MemoryRecallItem] { try await get(Self.run(run) + "/memory-recall") }
    func modelReasoning() async throws -> [ModelReasoning] { try await get("/v1/models") }

    /// Starts a run with every option the plan and retry flows need.
    func startRun(_ session: String, message: String, preferences: SessionPreferences?, plan: Bool = false, planRun: String? = nil) async throws -> RunView {
        var body: [String: Any] = ["message": message]
        if let preferences {
            if !preferences.modelId.isEmpty { body["model_id"] = preferences.modelId }
            if !preferences.approvalMode.isEmpty { body["approval_mode"] = preferences.approvalMode }
            if let effort = preferences.reasoningEffort, !effort.isEmpty { body["reasoning_effort"] = effort }
        }
        // serve rejects a request that is both a read-only plan and an implementation.
        if let planRun { body["plan_run_id"] = planRun } else if plan { body["plan"] = true }
        return try await post(Self.session(session) + "/runs?wait=0", body)
    }

    func extendBudget(_ run: String, _ value: BudgetExtension) async throws -> RunView {
        try await post(Self.run(run) + "/budget?wait=0", value.body)
    }

    // MARK: Changes

    func changes(_ run: String) async throws -> RunChangeList { try await get(Self.run(run) + "/changes") }

    func diff(_ run: String, _ file: ReviewedPath) async throws -> FilePatch {
        try await get(Self.run(run) + "/changes/diff" + Self.query(["before": file.before, "after": file.after, "path": file.path]))
    }

    func restore(_ run: String, _ file: ReviewedPath, hunks: [Int]? = nil) async throws -> String {
        struct Receipt: Decodable { let safety_snapshot: String? }
        var body: [String: Any] = ["before": file.before, "after": file.after, "path": file.path, "confirm": true]
        if let hunks { body["hunks"] = hunks }
        let receipt: Receipt = try await post(Self.run(run) + "/changes/restore", body)
        return receipt.safety_snapshot ?? ""
    }

    // MARK: Follow-ups

    func followUps(_ session: String) async throws -> [FollowUpItem] { try await get(Self.session(session) + "/follow-ups") }

    func sendFollowUp(_ session: String, run: String, id: String, mode: String, content: String) async throws -> FollowUpItem {
        try await post(Self.session(session) + "/runs/" + Self.escape(run) + "/follow-ups", ["id": id, "mode": mode, "content": content])
    }

    /// Edits a queued follow-up, or withdraws it when `content` is nil.
    func changeFollowUp(_ item: FollowUpItem, content: String?) async throws -> FollowUpItem {
        var body: [String: Any] = ["revision": item.revision]
        if let content { body["content"] = content }
        let path = Self.session(item.sessionId) + "/runs/" + Self.escape(item.runId) + "/follow-ups/" + Self.escape(item.id)
        return try await post(path, body, method: content == nil ? "DELETE" : "PUT")
    }

    // MARK: Goal

    func goal(_ session: String) async throws -> SessionGoal? {
        do {
            let data = try await send(request(Self.session(session) + "/goal"))
            return try JSONDecoder().decode(SessionGoal?.self, from: data)
        } catch let error as APIError where error.status == 404 {
            return nil
        }
    }

    func goalRuns(_ session: String) async throws -> [GoalRunLink] { try await get(Self.session(session) + "/goal/runs") }
    func createGoal(_ session: String, _ body: [String: Any]) async throws -> SessionGoal { try await post(Self.session(session) + "/goal", body) }
    func patchGoal(_ session: String, _ body: [String: Any]) async throws -> SessionGoal { try await post(Self.session(session) + "/goal", body, method: "PATCH") }
    func clearGoal(_ session: String) async throws -> SessionGoal { try await post(Self.session(session) + "/goal", [:], method: "DELETE") }

    func setGoalPaused(_ session: String, _ paused: Bool, version: Int) async throws -> SessionGoal {
        try await post(Self.session(session) + (paused ? "/goal/pause" : "/goal/resume"), ["version": version])
    }

    // MARK: Rewind and compaction

    func rewindPreview(_ session: String, run: String) async throws -> RewindPreview {
        try await get(Self.session(session) + "/rewind" + Self.query(["run_id": run]))
    }

    func rewind(_ session: String, run: String, mode: String) async throws -> RewindResult {
        try await post(Self.session(session) + "/rewind", ["run_id": run, "mode": mode])
    }

    func compact(_ session: String) async throws -> CompactionJob { try await post(Self.session(session) + "/compact") }
    func compaction(_ id: String) async throws -> CompactionJob { try await get("/v1/compactions/" + Self.escape(id)) }
    func retryCompaction(_ id: String) async throws -> CompactionJob { try await post("/v1/compactions/" + Self.escape(id) + "/retry") }
}
