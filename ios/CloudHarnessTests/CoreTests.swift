import XCTest
@testable import CloudHarness

final class EventStreamDecoderTests: XCTestCase {
    func testParsesPersistentAndLiveEvents() {
        var decoder = EventStreamDecoder()
        let events = decoder.push(Array("id: 7\nevent: run.started\ndata: {\"a\":1}\n\nevent: stream.delta\ndata: {\"text\":\"你好\"}\n\n".utf8))
        XCTAssertEqual(events, [
            HarnessEvent(seq: 7, type: "run.started", data: "{\"a\":1}"),
            HarnessEvent(seq: 0, type: "stream.delta", data: "{\"text\":\"你好\"}"),
        ])
        XCTAssertFalse(decoder.incomplete)
    }

    func testHandlesCRLFSplitAcrossChunksAndMultilineData() {
        var decoder = EventStreamDecoder()
        let bytes = Array("id: 3\r\nevent: x\r\ndata: one\r\ndata: two\r\n\r\n".utf8)
        var events: [HarnessEvent] = []
        for byte in bytes { events += decoder.push([byte]) }
        XCTAssertEqual(events, [HarnessEvent(seq: 3, type: "x", data: "one\ntwo")])
    }

    func testSplitsMultibyteCharactersAcrossChunks() {
        var decoder = EventStreamDecoder()
        let bytes = Array("event: stream.delta\ndata: {\"text\":\"流式\"}\n\n".utf8)
        let cut = bytes.count - 8
        var events = decoder.push(bytes[..<cut])
        events += decoder.push(bytes[cut...])
        XCTAssertEqual(events.first?.json()?["text"]?.stringValue, "流式")
    }

    func testReplayCompleteAndIncomplete() {
        var decoder = EventStreamDecoder()
        XCTAssertTrue(decoder.push(Array(": replay-complete\n\n".utf8)).isEmpty)
        XCTAssertTrue(decoder.replayComplete)
        _ = decoder.push(Array("id: 9\nevent: run.completed\n".utf8))
        XCTAssertTrue(decoder.incomplete)
    }
}

final class MarkdownBlocksTests: XCTestCase {
    func testParsesCommonBlocks() {
        let blocks = MarkdownBlocks.parse("# 标题\n\n正文\n第二行\n\n- a\n- b\n\n```swift\nlet x = 1\n```\n\n| A | B |\n|---|---|\n| 1 | 2 |\n\n---\n> 引用")
        XCTAssertEqual(blocks, [
            .heading(level: 1, text: "标题"),
            .paragraph("正文\n第二行"),
            .list(items: [.init(marker: "•", indent: 0, text: "a"), .init(marker: "•", indent: 0, text: "b")]),
            .code(language: "swift", text: "let x = 1"),
            .table(header: ["A", "B"], rows: [["1", "2"]]),
            .rule,
            .quote("引用"),
        ])
    }

    func testUnclosedFenceWhileStreaming() {
        XCTAssertEqual(MarkdownBlocks.parse("前文\n```go\nfunc main() {"), [.paragraph("前文"), .code(language: "go", text: "func main() {")])
    }
}

final class APIDecodingTests: XCTestCase {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return try decoder.decode(type, from: Data(json.utf8))
    }

    func testDecodesWaitingRun() throws {
        let run = try decode(RunView.self, """
        {"id":"r1","session_id":"s1","status":"WAITING","wait_reason":"APPROVAL",
         "pending_invocation":{"id":"i1","tool":"write_file","arguments":{"path":"a.txt","n":1,"deep":[true,null]},"reason":"需要确认"}}
        """)
        XCTAssertTrue(run.needsUser)
        XCTAssertEqual(run.pendingInvocation?.toolName, "write_file")
        XCTAssertEqual(run.pendingInvocation?.arguments?["path"]?.stringValue, "a.txt")
    }

    func testChildWaitIsNotUserResolvable() throws {
        let run = try decode(RunView.self, #"{"id":"r1","session_id":"s1","status":"WAITING","wait_reason":"CHILD"}"#)
        XCTAssertTrue(run.isActive)
        XCTAssertFalse(run.needsUser)
    }

    func testHostConfigNormalizesAddress() {
        XCTAssertEqual(HostConfig.normalize(" 192.168.1.5:19421/ ")?.absoluteString, "http://192.168.1.5:19421")
        XCTAssertEqual(HostConfig.normalize("https://h.example.com/proxy")?.absoluteString, "https://h.example.com/proxy")
        XCTAssertEqual(HostConfig.normalize("h.example.com:19421")?.absoluteString, "https://h.example.com:19421")
        XCTAssertEqual(HostConfig.normalize("mac.local:19421")?.absoluteString, "http://mac.local:19421")
        XCTAssertEqual(HostConfig.normalize("100.101.1.2:19421")?.scheme, "http")
        XCTAssertEqual(HostConfig.normalize("172.32.0.1")?.scheme, "https")
        XCTAssertEqual(HostConfig.normalize("[fd00::1]:19421")?.scheme, "http")
        XCTAssertNil(HostConfig.normalize("  "))
        XCTAssertNil(HostConfig.normalize("ftp://host"))
    }

    func testConnectionURLRequiresHTTPSForPublicHosts() throws {
        for address in ["http://h.example.com", "HTTP://h.example.com:19421/proxy", "http://8.8.8.8"] {
            XCTAssertThrowsError(try HostConfig.connectionURL(address)) { error in
                XCTAssertTrue(errorText(error).contains("https://"))
            }
        }
        XCTAssertEqual(try HostConfig.connectionURL("h.example.com").scheme, "https")
        XCTAssertEqual(try HostConfig.connectionURL("https://h.example.com/proxy").path, "/proxy")
        for host in ["localhost", "mac.local", "10.0.0.2", "100.101.1.2", "[fd00::1]"] {
            XCTAssertEqual(try HostConfig.connectionURL("http://" + host + ":19421").scheme, "http")
        }
    }
}

final class TimelineTests: XCTestCase {
    private func message(_ id: String, _ kind: String, _ content: String, run: String = "r1", status: String = "") -> SessionMessage {
        SessionMessage(id: id, sessionId: "s1", runId: run, turnId: nil, role: "", kind: kind, status: status, content: content, event: "", createdAt: "")
    }

    private func run(_ status: String, wait: String? = nil) -> RunView {
        RunView(id: "r1", sessionId: "s1", status: status, waitReason: wait)
    }

    func testToolsSitBeforeTheAnswer() {
        let call = TraceCall(id: "c1", name: "read_file", status: "SUCCEEDED")
        let trace = TraceRun(id: "r1", steps: [TraceStep(id: "s1", batches: [TraceBatch(id: "b1", calls: [call])])])
        let items = Timeline.build(messages: [message("m1", "input", "hi"), message("m2", "response", "done"), message("m3", "run_status", "COMPLETED", status: "recorded")], runs: [run("COMPLETED")], traces: ["r1": trace], liveText: "")
        XCTAssertEqual(items, [.user(id: "m1", text: "hi"), .tools(runID: "r1", calls: [call]), .assistant(id: "m2", text: "done")])
    }

    func testTerminalStatusRows() {
        let failed = Timeline.build(messages: [message("m1", "run_status", "provider unavailable", status: "failed")], runs: [], traces: [:], liveText: "")
        XCTAssertEqual(failed, [.notice(id: "m1", text: "运行失败：provider unavailable", isError: true)])
        let cancelled = Timeline.build(messages: [message("m1", "run_status", "CANCELLED", status: "cancelled")], runs: [], traces: [:], liveText: "")
        XCTAssertEqual(cancelled, [.notice(id: "m1", text: "已停止", isError: false)])
    }

    func testLiveTextWorkingAndWaitRows() {
        let input = [message("m1", "input", "hi")]
        XCTAssertEqual(Timeline.build(messages: input, runs: [run("RUNNING")], traces: [:], liveText: "").last, .working)
        XCTAssertEqual(Timeline.build(messages: input, runs: [run("RUNNING")], traces: [:], liveText: "部分").last, .live(text: "部分"))
        let waiting = run("WAITING", wait: "APPROVAL")
        XCTAssertEqual(Timeline.build(messages: input, runs: [waiting], traces: [:], liveText: "").last, .wait(run: waiting))
        XCTAssertEqual(Timeline.build(messages: input, runs: [run("COMPLETED")], traces: [:], liveText: "旧").count, 1)
    }
}
