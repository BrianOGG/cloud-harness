import XCTest
@testable import CloudChat

final class CloudChatTests: XCTestCase {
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
