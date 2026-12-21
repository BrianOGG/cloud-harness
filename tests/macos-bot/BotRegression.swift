// Run from desktop/macos with:
// xcrun swiftc -target arm64-apple-macosx14.0 $(rg --files -g '*.swift' -g '!main.swift') ../../tests/macos-bot/BotRegression.swift -o /tmp/test-bot && /tmp/test-bot
import Foundation

@main
enum BotRegression {
    static func main() throws {
        try checkTimeline()
        try checkCredentials()
        print("Bot transcript and host credential checks passed")
    }

    private static func checkTimeline() throws {
        let fixture = #"""
        [
          {"id":"done","run_id":"r","text":"完成","created_at":"2026-01-01T00:00:04Z","reply_to":"task"},
          {"id":"card","run_id":"r","text":"原始任务","created_at":"2026-01-01T08:00:02+08:00",
           "task":{"id":"task","host_id":"local","host":"本机","project":"demo","status":"running"}},
          {"id":"file","run_id":"r","text":"","created_at":"2026-01-01T00:00:04.123456Z","reply_to":"task",
           "file":{"name":"result.txt","size":100,"state":"ready"}},
          {"id":"card","run_id":"r","text":"原始任务","created_at":"2026-01-01T08:00:02+08:00",
           "task":{"id":"task","host_id":"local","host":"本机","project":"demo","status":"completed"}}
        ]
        """#
        let feed = try APIClient.settingsDecoder.decode([BotMessage].self, from: Data(fixture.utf8))
        let runs = [
            RunView(id: "r", sessionId: "s", status: "COMPLETED", finalAnswer: "最终回复"),
            RunView(id: "child", sessionId: "s", parentId: "r", status: "COMPLETED", finalAnswer: "内部结果")
        ]
        func message(_ kind: String, _ content: String, user: Bool = false) -> SessionMessage {
            SessionMessage(createdAt: user ? "2026-01-01T00:00:01Z" : "2026-01-01T00:00:03Z",
                           id: content, runId: "r", role: user ? "user" : "assistant",
                           kind: kind, status: "recorded", content: content)
        }
        let rows = BotRow.timeline(messages: [
            message("input", "提问", user: true), message("response", "过程"),
            message("tool", "工具"), message("response", "最终回复")
        ], runs: runs, feed: feed)
        precondition(rows.map(\.text) == ["提问", "原始任务", "最终回复", "完成", ""])
        precondition(rows[1].feed?.task?.finished == true)
        precondition(rows[3].feed?.replyTo == "task" && rows[4].feed?.replyTo == "task")
        precondition(rows[4].feed?.file?.size == 100)
    }

    private static func checkCredentials() throws {
        for invalid in ["http://example.com", "https://user@example.com", "https://a/b", "https://a?query"] {
            precondition((try? ServiceHost.origin(invalid)) == nil)
        }
        let origin = try ServiceHost.origin("https://example.com/")
        let client = APIClient(origin: origin, token: UUID().uuidString, local: false)
        precondition(client.request("//other.example").value(forHTTPHeaderField: "Authorization") == nil)
        let token = UUID().uuidString
        for target in ["peer", "local"] {
            let job = BotMessage.Job(id: "task", hostId: target, host: target, status: "waiting", project: "demo",
                                     approval: .init(id: "approval", operation: "write", details: nil), question: nil)
            for action in [BotAction.approve, .deny, .answer, .cancel, .append] {
                let request = try client.taskRequest(job, action: action, text: "补充", token: token)
                let approval = request.value(forHTTPHeaderField: "X-Approval-Token")
                precondition(approval == (action.decision && target != "local" ? token : nil))
                let payload = try JSONDecoder().decode([String: String].self, from: request.httpBody!)
                precondition(!payload.values.contains(token))
                precondition(payload["approval_id"] == (action.decision ? "approval" : nil))
                precondition(payload["text"] == (action == .answer || action == .append ? "补充" : nil))
            }
            if target != "local" {
                precondition((try? client.taskRequest(job, action: .approve, text: "", token: nil)) == nil)
            }
        }
    }
}
