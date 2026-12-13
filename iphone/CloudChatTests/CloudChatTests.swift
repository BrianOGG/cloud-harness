import XCTest
@testable import CloudChat

final class CloudChatTests: XCTestCase {
    func testApprovalGroupingKeepsDifferentRunsSeparate() {
        func row(_ id: String, _ run: String, _ kind: String, _ value: String) -> Message {
            Message(id: id, sessionId: "s", createdAt: "1", runId: run, role: "system",
                    kind: kind, content: value, status: "recorded")
        }
        let transcript = Transcript(messages: [
            row("1_requested", "a", "approval_requested", "write_file"),
            row("1_decision", "a", "approval_decision", "approve"),
            row("2_decision", "a", "approval_decision", "deny"),
            row("2_requested", "a", "approval_requested", "write_file"),
            row("3_requested", "b", "approval_requested", "write_file"),
            row("3_decision", "a", "approval_decision", "deny")
        ])
        let rows = transcript.displayMessages(runs: [])
        XCTAssertEqual(rows.map(\.kind), ["approval_result", "approval_result", "approval_requested", "approval_decision"])
        XCTAssertEqual(rows.prefix(2).map(\.status), ["approve", "deny"])
        XCTAssertEqual(transcript.messages.count, 6)
    }

    func testListsKeepIndentAndCode() {
        XCTAssertEqual(ReplyBlock.parse("1. First\n  - Nested\n~~~\n- raw\n~~~"), [
            .listItem(depth: 0, marker: "1.", text: "First"), .listItem(depth: 1, marker: "•", text: "Nested"),
            .code(language: "", body: "- raw")
        ])
    }

    func testRoleKeepsCompatibleFallback() throws {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        let data = Data(#"""
        [{"id":"a","name":"A","model":"a","provider_id":"one"},
         {"id":"b","name":"B","model":"b","provider_id":"one"},
         {"id":"c","name":"C","model":"c","provider_id":"two"}]
        """#.utf8)
        let models = try decoder.decode([Model].self, from: data)
        var choice = RoleSettings.Choice(modelId: "a", fallbackModelId: "b")
        XCTAssertFalse(choice.clearIncompatibleFallback(in: models))
        XCTAssertEqual(choice.fallbackModelId, "b")
        choice.modelId = "c"
        XCTAssertTrue(choice.clearIncompatibleFallback(in: models))
        XCTAssertTrue(choice.fallbackModelId.isEmpty)
    }

    func testMCPFieldsAndModelOrigin() {
        var config = MCPConfig(name: "docs", url: "https://example.org/mcp")
        XCTAssertNil(config.validationError)
        config.oauth = .init(redirectUri: "https://example.org/callback")
        XCTAssertNotNil(config.validationError)
        config.oauth?.issuer = "https://auth.example.org"
        XCTAssertNotNil(config.validationError)
        config.oauth?.clientId = "mobile"
        XCTAssertNil(config.validationError)
        var model = ModelService()
        model.baseUrl = "https://Example.org/v1"
        let origin = model.origin
        XCTAssertNotNil(origin)
        model.baseUrl = "https://example.org:443/v2"
        XCTAssertEqual(model.origin, origin)
        model.baseUrl = "https://example.org:9999/v1"
        XCTAssertNotEqual(model.origin, origin)
    }

    func testInputPreservesParagraphsAndOpensOriginalPath() {
        let path = "Uploads/\(UUID().uuidString)/资料 + 说明.md"
        let body = "文件 · 使用说明\n\n请读这份文件"
        let input = UserInput("\(body)\n\n文件 · \(path)\n文件 · 目录/其他.swift\n图片 · 2 张")
        XCTAssertEqual(input.text, body)
        XCTAssertEqual(input.files, [path, "目录/其他.swift"])
        XCTAssertEqual(input.images, "图片 · 2 张")
        XCTAssertEqual(UserInput(body).text, body)
        XCTAssertEqual(UserInput("文件 · \(path)").files, [path])
    }

    func testAttachmentHistoryUsesFilename() throws {
        let title = "文件 · Uploads/\(UUID().uuidString)/资料 + 说明.md\n图片 · 1 张"
        let row = Conversation(id: "session", title: title, workspace: nil, archivedAt: nil,
                               updatedAt: "2026-12-13T05:37:10.456Z", latestRunStatus: "COMPLETED")
        XCTAssertEqual(row.label, "文件 · 资料 + 说明.md")
        XCTAssertNotNil(row.updatedDate)
    }

    func testAttachmentPathsAndLimits() throws {
        let first = try Attachment(file: "测试+1.md", data: Data())
        let second = try Attachment(file: "测试+1.md", data: Data("内容".utf8))
        XCTAssertNotEqual(first.path, second.path)
        XCTAssertTrue(first.path?.hasSuffix("/测试+1.md") == true)
        XCTAssertThrowsError(try Attachment(file: "../a", data: Data()))
        XCTAssertThrowsError(try Attachment(file: "a", data: Data(count: 20 * 1024 * 1024 + 1)))
        let references = (0..<10).map { Attachment(reference: "src/\($0).swift") }
        XCTAssertNoThrow(try Attachment.validate(references))
        XCTAssertThrowsError(try Attachment.validate(references + [first]))
        XCTAssertThrowsError(try Attachment.validate([first, first]))
    }

    func testImageAttachmentValidation() async throws {
        let image = UIGraphicsImageRenderer(size: CGSize(width: 5, height: 5)).pngData { context in
            context.fill(CGRect(x: 0, y: 0, width: 5, height: 5))
        }
        let item = try await Attachment.photo(image)
        XCTAssertNotNil(item.thumbnail)
        XCTAssertNil(item.path)
        XCTAssertEqual(item.data, image)
        XCTAssertThrowsError(try Attachment.validate(Array(repeating: item, count: 11)))
    }

    func testTurnRequestMatchesCloudKeys() throws {
        var turn = TurnRequest(message: "", modelId: "model", reasoningEffort: "high",
                               approvalMode: "ask", plan: true, skill: "review")
        turn.files = ["src/a b.swift"]
        turn.imageIds = ["img_1"]
        let encoder = JSONEncoder()
        encoder.keyEncodingStrategy = .convertToSnakeCase
        let json = try XCTUnwrap(JSONSerialization.jsonObject(with: encoder.encode(turn)) as? [String: Any])
        XCTAssertEqual(json["files"] as? [String], turn.files)
        XCTAssertEqual(json["image_ids"] as? [String], turn.imageIds)
        XCTAssertEqual(json["approval_mode"] as? String, "ask")
        XCTAssertEqual(json["reasoning_effort"] as? String, "high")
        XCTAssertEqual(json["plan"] as? Bool, true)
        XCTAssertNil(json["plan_run_id"])
    }

    func testFollowUpChoicesAndMarkdownHeading() throws {
        let data = Data(#"{"id":"r","status":"WAITING","version":1,"question":"地区？\n1. cn-shanghai（推荐）\n2) us-west"}"#.utf8)
        let run = try JSONDecoder().decode(Run.self, from: data)
        XCTAssertEqual(run.answerChoices.map(\.value), ["cn-shanghai", "us-west"])
        XCTAssertEqual(ReplyBlock.parse("## 标题\n#123\n~~~\n# 原文\n~~~"), [
            .heading(level: 2, title: "标题"), .text("#123"), .code(language: "", body: "# 原文")
        ])
    }

    @MainActor
    func testDraftCanSendFileWithoutText() throws {
        let api = CloudAPI(connection: try Connection(address: "https://example.org", token: "test"))
        let chat = Chat(api: api)
        XCTAssertFalse(chat.canSend)
        try chat.add([Attachment(reference: "README.md")])
        XCTAssertTrue(chat.canSend)
        chat.importing = true
        XCTAssertFalse(chat.canSend)
        chat.importing = false
        chat.attachments.removeAll()
        XCTAssertFalse(chat.canSend)
    }

    func testUsageChartIncludesInactiveDates() throws {
        let data = Data(#"""
        {"start_date":"2024-02-28","end_date":"2024-03-01",
         "summary":{"total_tokens":23,"input_tokens":20,"output_tokens":3,"cached_tokens":0,
                    "reasoning_tokens":0,"model_calls":1,"active_days":1,"estimated_cost_usd":null},
         "daily":[{"date":"2024-03-01","total_tokens":23}],"by_model":[]}
        """#.utf8)
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        let report = try decoder.decode(UsageReport.self, from: data)
        XCTAssertEqual(report.calendarDays.map(\.date), ["2024-02-28", "2024-02-29", "2024-03-01"])
        XCTAssertEqual(report.calendarDays.map(\.totalTokens), [0, 0, 23])
    }

    func testReasoningControlsMatchAdvertisedCapabilities() throws {
        let data = Data(#"""
        [
          {"id":"a","name":"A","model":"a","thinking":"unsupported"},
          {"id":"b","name":"B","model":"b","thinking":"supported","reasoning_type":"toggle"},
          {"id":"c","name":"C","model":"c","thinking":"supported","reasoning_type":"effort",
           "reasoning_values":["minimal","medium","xhigh","none","max"]},
          {"id":"d","name":"D","model":"d","thinking":"unknown"}
        ]
        """#.utf8)
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        let models = try decoder.decode([Model].self, from: data)
        XCTAssertTrue(models[0].efforts.isEmpty)
        XCTAssertEqual(models[1].efforts, [.off, .standard])
        XCTAssertEqual(models[1].effortLabel(.standard), "开启")
        XCTAssertEqual(models[2].efforts, [.standard, .off, .minimal, .medium, .xhigh, .max])
        XCTAssertEqual(models[2].effortLabel(.low), "极低")
        XCTAssertEqual(models[3].efforts, [.standard, .off, .low, .medium, .high])
    }

    func testModelServiceEditPreservesMetadataAndOmitsStoredKey() throws {
        let data = Data(#"""
        {"id":"demo","name":"Demo","base_url":"https://demo.example/v1","has_api_key":true,
         "model":"a","models":["a"],"protocol":"openai","protocol_source":"auto",
         "catalog":[{"id":"a","context_window":12000,"input_cost":1.25,"reasoning_values":["low"]}]}
        """#.utf8)
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        var service = try decoder.decode(ModelService.self, from: data)
        service.enable("b")
        service.enable("b")
        let encoder = JSONEncoder()
        encoder.keyEncodingStrategy = .convertToSnakeCase
        let body = try JSONSerialization.jsonObject(with: encoder.encode(service)) as? [String: Any]
        XCTAssertNil(body?["api_key"])
        XCTAssertNil(body?["has_api_key"])
        XCTAssertEqual(body?["base_url"] as? String, "https://demo.example/v1")
        XCTAssertEqual(body?["models"] as? [String], ["a", "b"])
        let item = (body?["catalog"] as? [[String: Any]])?.first
        XCTAssertEqual(item?["input_cost"] as? Double, 1.25)
        XCTAssertEqual(item?["context_window"] as? Int, 12000)
    }

    func testCodeBodyPreservesEmbeddedFences() {
        let code = "printf '```\\n'\n```\necho done"
        let source = "````sh\n\(code)\n````\n~~~swift\nprint(1)\n~~~"
        XCTAssertEqual(ReplyBlock.parse(source), [
            .code(language: "sh", body: code),
            .code(language: "swift", body: "print(1)")
        ])
        XCTAssertEqual(ReplyBlock.parse("```sh\nprintf '```\\n'\necho done\n```"),
                       [.code(language: "sh", body: "printf '```\\n'\necho done")])
    }

    func testReplyTableAndQuote() {
        let source = "进度\n|状态|备注|\n|---|:---:|\n|完成|正常|\n\n> 第一行\n> 第二行"
        XCTAssertEqual(ReplyBlock.parse(source), [
            .text("进度"), .table([["状态", "备注"], ["完成", "正常"]]), .quote("第一行\n第二行")
        ])
    }

    func testCancelledStatusFollowsItsTurnAndDoesNotDuplicateServerMessage() throws {
        let data = Data(#"{"id":"r","turn_id":"t","status":"CANCELLED","version":2}"#.utf8)
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        let run = try decoder.decode(Run.self, from: data)
        let input = Message(id: "a", sessionId: "s", createdAt: "1", runId: nil, turnId: "t", role: "user",
                            kind: "input", content: "hello", status: "recorded")
        let next = Message(id: "b", sessionId: "s", createdAt: "3", runId: "other", role: "user",
                           kind: "input", content: "continue", status: "recorded")
        var history = Transcript(messages: [input, next])
        let rows = history.displayMessages(runs: [run])
        XCTAssertEqual(rows.map(\.status), ["recorded", "cancelled", "recorded"])
        XCTAssertEqual(history.messages.count, 2)
        history.messages.insert(rows[1], at: 1)
        XCTAssertEqual(history.displayMessages(runs: [run]).count, 3)
    }

    func testEndpointAndRequest() throws {
        for address in ["http://example.org", "https://me@example.org", "https://example.org/?key=test",
                        "https://example.org/#chat", "example.org"] {
            XCTAssertThrowsError(try Connection(address: address, token: "test"))
        }
        XCTAssertThrowsError(try Connection(address: "https://example.org", token: "bad\nheader"))
        let connection = try Connection(address: " https://example.org/harness/ ", token: " test ")
        let api = CloudAPI(connection: connection)
        let request = try api.request("sessions", post: ["workspace": "/project"])
        XCTAssertEqual(request.url?.absoluteString, "https://example.org/harness/v1/sessions")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer test")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Content-Type"), "application/json")
        XCTAssertEqual(request.httpMethod, "POST")
        let path = "项目 + 文档/a%2B&b#1.swift"
        let url = try XCTUnwrap(api.request("workspace-files/raw", query: [
            .init(name: "path", value: path), .init(name: "q", value: "C++")
        ]).url)
        XCTAssertFalse(url.absoluteString.contains("+"))
        XCTAssertTrue(url.absoluteString.contains("C%2B%2B"))
        XCTAssertEqual(URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first?.value, path)
    }

    func testStreamKeepsCompletedTextUntilNextResponse() throws {
        var reply = LiveReply()
        func event(_ type: String, _ text: String = "") throws {
            try reply.accept("event: \(type)")
            try reply.accept("data: {\"text\":\"\(text)\"}")
        }
        try event("stream.delta", "早")
        try reply.accept(": ping")
        try event("stream.delta", "安")
        try event("model.completed")
        XCTAssertEqual(reply.text, "早安")
        try event("stream.delta", "新回复")
        XCTAssertEqual(reply.text, "新回复")
        try event("stream.reset")
        XCTAssertEqual(reply.text, "")
    }

    func testIncrementalHistoryMergesByIdentityAndRespectsRetention() throws {
        var transcript = Transcript()
        func row(_ id: String, _ time: String, _ content: String) -> Message {
            Message(id: id, sessionId: "s", createdAt: time, runId: "r", role: "assistant",
                    kind: "response", content: content, status: "recorded")
        }
        try transcript.merge(.init(messages: [row("b", "2", "旧")], sync: "0.1", more: true, reset: false), session: "s")
        let updates = [row("b", "2", "新"), row("a", "1", "新")]
        try transcript.merge(.init(messages: updates, sync: "0.3", more: false, reset: false), session: "s")
        XCTAssertEqual(transcript.messages.map(\.id), ["a", "b"])
        XCTAssertEqual(transcript.messages.map(\.content), ["新", "新"])
        let reset = Transcript.Page(messages: [updates[0]], sync: "1.1", more: false, reset: true)
        XCTAssertThrowsError(try transcript.merge(reset, session: "different"))
        XCTAssertEqual(transcript.cursor, "0.3")
        try transcript.merge(reset, session: "s")
        XCTAssertEqual(transcript.messages.map(\.id), ["b"])
    }

    func testWorkspaceMenuOnlyOffersDistinctExistingPaths() {
        let roots = Workspaces(roots: [.init(path: "/project"), .init(path: "/projects")],
                               recent: [.init(path: "/gone", exists: false), .init(path: "/project", exists: true)],
                               default: "/project")
        XCTAssertEqual(roots.paths, ["/project", "/projects"])
    }
}
