import XCTest
@testable import CloudChat

final class BotTests: XCTestCase {
    private func decode<T: Decodable>(_ json: String) throws -> T {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return try decoder.decode(T.self, from: Data(json.utf8))
    }

    private func connection(_ name: String) throws -> Connection {
        try Connection(address: "https://\(name).example.org", token: "client-\(name)")
    }

    func testLegacyKeychainAndUnpairedMain() throws {
        let legacy = try connection("first")
        var list = try HostList.restore(JSONEncoder().encode(legacy))
        let first = try XCTUnwrap(list.hosts.first)
        XCTAssertEqual(first.connection, legacy)
        XCTAssertEqual(list.defaultBot(active: first.id), first)
        list.mainID = "second"
        XCTAssertNil(list.defaultBot(active: first.id))
        var second = Host(try connection("second"))
        second.serviceID = "second"
        list.hosts.append(second)
        let restored = try HostList.restore(JSONEncoder().encode(list))
        XCTAssertEqual(restored.defaultBot(active: first.id), second)
        XCTAssertNil(restored.paired(""))
        XCTAssertThrowsError(try HostList.restore(Data(#"{"endpoint":"http://example.org","token":"a"}"#.utf8)))
    }

    @MainActor
    func testWindowScopesDraftsAndRestorationToHost() throws {
        let first = Host(try connection("first"))
        let second = Host(try connection("second"))
        let topic = Conversation(id: "same", title: nil, workspace: "/first", archivedAt: nil,
                                 updatedAt: "", latestRunStatus: nil)
        let target = WindowTarget(host: first.id, conversation: topic)
        let window = ChatWindow(first: first, target: target)
        XCTAssertTrue(ChatWindow(first: first, target: nil).showingAssistant)
        XCTAssertFalse(window.showingAssistant)
        window.desk.chat.draft = "first"
        window.desk.drafts["other"] = "saved"
        window.desk.chat.attachments = [Attachment(reference: "secret.md")]
        window.show(second)
        XCTAssertNil(window.desk.chat.id)
        XCTAssertTrue(window.desk.drafts.isEmpty)
        XCTAssertTrue(window.desk.chat.attachments.isEmpty)
        XCTAssertTrue(window.desk.chat.draft.isEmpty)
        window.desk.chat.draft = "second"
        window.show(first)
        XCTAssertEqual(window.desk.chat.id, topic.id)
        XCTAssertEqual(window.desk.chat.draft, "first")
        XCTAssertEqual(window.desk.drafts["other"], "saved")
        XCTAssertEqual(window.desk.chat.attachments.first?.path, "secret.md")
        XCTAssertNil(ChatWindow(first: second, target: target).desk.chat.id)
    }

    func testOldestActiveBotTopicUsesCreationTime() throws {
        let rows: [Conversation] = try decode("""
        [{"id":"z","updated_at":"2026-12-20T11:01:00Z","created_at":"2026-12-20T18:00:00+08:00","bot":true},
         {"id":"a","updated_at":"2026-12-20T10:00:01Z","created_at":"2026-12-20T10:00:00.123456789Z","bot":true},
         {"id":"archived","updated_at":"2024-01-01T00:00:00Z","archived_at":"2025-01-01T00:00:00Z","bot":true},
         {"id":"dev","updated_at":"2024-01-01T00:00:00Z"}]
        """)
        XCTAssertEqual(Conversation.topics(rows).map(\.id), ["z", "a"])
    }

    func testTimelineShowsStoppedRootButHidesStoppedChild() throws {
        let runs: [Run] = try decode("""
        [{"id":"root","status":"CANCELLED","version":2},
         {"id":"child","parent_id":"root","status":"CANCELLED","version":2}]
        """)
        let at = "2026-12-21T01:00:00Z"
        let transcript = Transcript(messages: [
            Message(id: "prompt", sessionId: "s", createdAt: at, runId: "root",
                    role: "user", kind: "input", content: "hello", status: "recorded"),
            Message(id: "stopped-child", sessionId: "s", createdAt: at, runId: "child",
                    role: "system", kind: "run_status", content: "CANCELLED", status: "cancelled"),
        ])
        let rows = transcript.botRows(runs: runs, feed: [])
        XCTAssertEqual(Set(rows.map(\.id)), ["prompt", "cancelled-root"])
        XCTAssertEqual(rows.count, 2)
    }

    func testTimelineHidesIntermediateToolChildAndPlanActivityButKeepsDistinctFeed() throws {
        let runs: [Run] = try decode("""
        [{"id":"run","status":"COMPLETED","version":2,"final_answer":"最终"},
         {"id":"child","parent_id":"run","status":"COMPLETED","version":2,"final_answer":"子任务"},
         {"id":"active","status":"RUNNING","version":1}]
        """)
        func message(_ id: String, _ kind: String, _ text: String, run: String = "run",
                     role: String = "assistant", at: Int = 1) -> Message {
            Message(id: id, sessionId: "s", createdAt: "2026-12-21T01:00:0\(at)Z",
                    runId: run, role: role, kind: kind, content: text, status: "recorded")
        }
        let transcript = Transcript(messages: [
            message("prompt", "input", "你好", role: "user", at: 0),
            message("tool", "tool_call", "命令"),
            message("plan", "plan", "计划"),
            message("working", "response", "中途"),
            message("c", "response", "子任务", run: "child"),
            message("pending", "response", "运行中", run: "active"),
            message("question", "question", "继续吗？"),
            message("approval", "approval_requested", "工具", role: "system", at: 2),
            message("final", "response", "最终", at: 3)
        ])
        let feed: [BotPost] = try decode("""
        [{"id":"file","run_id":"run","text":"最终","created_at":"2026-12-21T09:00:04+08:00","reply_to":"task"},
         {"id":"card","run_id":"run","text":"初始","created_at":"2026-12-21T01:00:01.001Z"},
         {"id":"card","run_id":"run","text":"目标","created_at":"2026-12-21T01:00:01.001Z",
          "task":{"id":"task","host":"Mac","host_id":"mac","status":"COMPLETED","project":"p"}}]
        """)
        let rows = transcript.botRows(runs: runs, feed: feed)
        XCTAssertEqual(rows.map(\.id), ["prompt", "question", "card", "approval", "final", "file"])
        guard case .post(let card) = rows[2].content else { return XCTFail("missing task") }
        XCTAssertTrue(card.task?.finished == true)
        XCTAssertEqual(card.text, "目标")
    }

    func testTaskSecretsAreOnlySentAsHeadersForRemoteDecisions() throws {
        let api = CloudAPI(connection: try connection("first"))
        func task(_ host: String) -> BotPost.Job {
            BotPost.Job(id: "task", hostId: host, host: host, status: "waiting", project: "p",
                        approval: .init(id: "decision", operation: "write", details: "file"), question: nil)
        }
        let remote = task("peer")
        for action in [JobAction.approve, .deny, .cancel, .append, .answer] {
            let request = try api.taskRequest(remote, action: action, text: "extra", approvalToken: "approval-secret")
            XCTAssertEqual(request.url?.absoluteString, "https://first.example.org/v1/bot/tasks/task")
            XCTAssertEqual(request.value(forHTTPHeaderField: "X-Approval-Token"), action.needsApproval ? "approval-secret" : nil)
            let body = try JSONDecoder().decode([String: String].self, from: XCTUnwrap(request.httpBody))
            XCTAssertEqual(body["action"], action.rawValue)
            XCTAssertEqual(body["approval_id"], action.needsApproval ? "decision" : nil)
            XCTAssertEqual(body["text"], action == .answer || action == .append ? "extra" : nil)
            XCTAssertFalse(body.values.contains("approval-secret"))
        }
        let local = try api.taskRequest(task("local"), action: .approve, text: "", approvalToken: nil)
        XCTAssertNil(local.value(forHTTPHeaderField: "X-Approval-Token"))
        for token in [nil, "", "a\nb", api.connection.token] {
            XCTAssertThrowsError(try api.taskRequest(remote, action: .deny, text: "", approvalToken: token))
        }
        for id in ["", "..", "a/b", "%2f", "a?query"] { XCTAssertThrowsError(try CloudAPI.component(id)) }
    }

    func testSettingsDecodeAndPartialPatch() throws {
        let config: BotConfig = try decode("""
        {"id":"host","name":"n","enabled":true,"main_id":"other","auto_fetch_mb":5,"peers":null}
        """)
        XCTAssertEqual(config.autoFetchMb, 5)
        XCTAssertEqual(config.mainId, "other")
        let encoder = JSONEncoder()
        encoder.keyEncodingStrategy = .convertToSnakeCase
        let changes = try encoder.encode(BotPatch(autoFetchMb: 0))
        XCTAssertEqual(try JSONDecoder().decode([String: Int].self, from: changes), ["auto_fetch_mb": 0])
    }
}
