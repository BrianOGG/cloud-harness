import CryptoKit
import Foundation

struct Transcript {
    var messages: [Message] = []
    var cursor = "0.0"

    func intermediateReplyIDs(runs: [Run]) -> Set<String> {
        let completed = Set(runs.filter { $0.status == "COMPLETED" && $0.parentId == nil }.map(\.id))
        var seen = Set<String>()
        var intermediate = Set<String>()
        for row in messages.reversed() where row.role == "assistant" && row.kind == "response" {
            guard let run = row.runId, completed.contains(run) else { continue }
            if !seen.insert(run).inserted { intermediate.insert(row.id) }
        }
        return intermediate
    }

    private var groupedApprovals: [Message] {
        // SQLite uses the approval ID for both rows. Backfilled decisions may sort before requests.
        var requests: [String: Message] = [:]
        for row in messages where row.kind == "approval_requested" && row.id.hasSuffix("_requested") {
            requests[String(row.id.dropLast("_requested".count)) + "_decision"] = row
        }
        guard !requests.isEmpty else { return messages }
        var paired: Set<String> = []
        var rows = messages
        for (index, row) in messages.enumerated() where row.kind == "approval_decision" {
            guard let request = requests[row.id], request.runId == row.runId else { continue }
            paired.insert(request.id)
            rows[index] = Message(id: row.id, sessionId: row.sessionId, createdAt: row.createdAt,
                                  runId: row.runId, turnId: row.turnId, role: "system", kind: "approval_result",
                                  content: request.content, status: row.content)
        }
        return rows.filter { !paired.contains($0.id) }
    }

    // Some runs finish without a run_status message. Derive a display row after
    // their last visible message, keeping the server's sync snapshot untouched.
    func displayMessages(runs: [Run]) -> [Message] {
        let completed = Set(runs.filter { $0.status == "COMPLETED" }.map(\.id))
        var finalByRun = [String: String]()
        for row in messages where row.role == "assistant" && row.kind == "response" {
            if let id = row.runId, completed.contains(id), row.id == "msg_answer_" + id {
                finalByRun[id] = row.content
            }
        }
        let messages = groupedApprovals.filter { row in
            guard row.kind == "response", row.id.hasPrefix("msg_response_"), let id = row.runId else { return true }
            return finalByRun[id] != row.content
        }
        let cancelled = runs.filter { $0.status == "CANCELLED" && $0.parentId == nil }
        var missing = Set(cancelled.map(\.id))
        guard !missing.isEmpty else { return messages }
        // The input is saved before its run exists, so it carries only a turn ID.
        var runByTurn: [String: String] = [:]
        for run in cancelled {
            if let turn = run.turnId { runByTurn[turn] = run.id }
        }
        for message in messages where message.kind == "run_status" {
            if let id = message.runId { missing.remove(id) }
        }
        var result: [Message] = []
        for message in messages.reversed() {
            let runId = message.runId ?? message.turnId.flatMap { runByTurn[$0] }
            if let id = runId, missing.remove(id) != nil {
                result.append(Message(id: "cancelled-\(id)", sessionId: message.sessionId,
                                      createdAt: message.createdAt, runId: id, role: "system",
                                      kind: "run_status", content: "CANCELLED", status: "cancelled"))
            }
            result.append(message)
        }
        return result.reversed()
    }

    struct Page: Decodable {
        let messages: [Message]
        let sync: String
        let more: Bool
        let reset: Bool
    }

    mutating func merge(_ page: Page, session: String) throws {
        guard page.messages.allSatisfy({ $0.sessionId == session }) else {
            throw CloudError("云端返回的消息与当前对话不匹配。")
        }
        cursor = page.sync
        if page.reset { messages.removeAll() }
        guard !page.messages.isEmpty else { return }
        var rows = Dictionary(uniqueKeysWithValues: messages.map { ($0.id, $0) })
        for message in page.messages { rows[message.id] = message }
        messages = rows.values.sorted { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }
    }
}

struct LiveReply {
    private(set) var text = ""
    private var event = ""
    private var completed = false

    // The Go stream emits a single JSON data line per event.
    mutating func accept(_ line: String) throws {
        if line.hasPrefix("event:") {
            event = line.dropFirst(6).trimmingCharacters(in: .whitespaces)
        } else if line.hasPrefix("data:") {
            switch event {
            case "stream.delta":
                struct Delta: Decodable { let text: String }
                let delta = try JSONDecoder().decode(Delta.self, from: Data(line.dropFirst(5).utf8))
                if completed { text = "" }
                completed = false
                text.append(delta.text)
            case "stream.reset": text = ""
            case "model.completed": completed = true
            default: break
            }
            event = ""
        }
    }
}

private final class NoRedirect: NSObject, URLSessionTaskDelegate {
    func urlSession(_ session: URLSession, task: URLSessionTask,
                    willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest,
                    completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}

struct CloudAPI: Sendable {
    let connection: Connection
    private static let session: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.urlCache = nil
        config.httpCookieStorage = nil
        config.timeoutIntervalForRequest = 30
        return URLSession(configuration: config, delegate: NoRedirect(), delegateQueue: nil)
    }()

    private var decoder: JSONDecoder {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return decoder
    }

    func request(_ path: String, query: [URLQueryItem] = [], post: [String: String]? = nil) throws -> URLRequest {
        var url = connection.endpoint.appending(path: "v1/" + path)
        if !query.isEmpty {
            var components = URLComponents(url: url, resolvingAgainstBaseURL: false)
            components?.queryItems = query
            // Go's net/url treats a literal plus in a query as a space.
            let encoded = components?.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
            components?.percentEncodedQuery = encoded
            guard let resolved = components?.url else { throw URLError(.badURL) }
            url = resolved
        }
        var request = URLRequest(url: url)
        request.setValue("Bearer \(connection.token)", forHTTPHeaderField: "Authorization")
        if let post {
            request.httpMethod = "POST"
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = try JSONEncoder().encode(post)
        }
        return request
    }

    private func validate(_ response: URLResponse, data: Data? = nil) throws {
        struct Envelope: Decodable {
            struct Detail: Decodable { let message: String }
            let error: Detail
        }
        guard let http = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        switch http.statusCode {
        case 200..<300: return
        case 401: throw CloudError("令牌无效，请检查云端连接。")
        case 403: throw CloudError("服务器拒绝访问，请核对地址和访问权限。")
        case 300..<400: throw CloudError("请直接填写重定向后的服务地址。")
        default:
            let detail = data.flatMap { try? decoder.decode(Envelope.self, from: $0) }
            throw CloudError(detail?.error.message ?? "请求失败（HTTP \(http.statusCode)）", status: http.statusCode)
        }
    }

    private func data(_ request: URLRequest) async throws -> Data {
        let (data, response) = try await Self.session.data(for: request)
        try validate(response, data: data)
        return data
    }

    func get<T: Decodable>(_ path: String, query: [URLQueryItem] = []) async throws -> T {
        let body = try await data(request(path, query: query))
        return try decoder.decode(T.self, from: body)
    }

    func write<Body: Encodable>(_ method: String, _ path: String, body: Body,
                                query: [URLQueryItem] = []) async throws -> Data {
        var request = try request(path, query: query)
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        let encoder = JSONEncoder()
        encoder.keyEncodingStrategy = .convertToSnakeCase
        request.httpBody = try encoder.encode(body)
        return try await data(request)
    }

    func send(_ request: URLRequest) async throws {
        _ = try await data(request)
    }

    func action(_ method: String, _ path: String) async throws {
        var request = try request(path)
        request.httpMethod = method
        _ = try await data(request)
    }

    func post<Body: Encodable, Result: Decodable>(_ path: String, body: Body) async throws -> Result {
        let response = try await write("POST", path, body: body)
        return try decoder.decode(Result.self, from: response)
    }

    func updateGoal(_ id: String, edit: Goal.Edit) async throws -> Goal {
        let data = try await write("PATCH", "sessions/\(id)/goal", body: edit)
        return try decoder.decode(Goal.self, from: data)
    }

    func create(workspace: String?) async throws -> String {
        struct Created: Decodable { let id: String }
        let body = try await data(request("sessions", post: workspace.map { ["workspace": $0] } ?? [:]))
        return try decoder.decode(Created.self, from: body).id
    }

    /// Arbitrary tool arguments keep their own key names, so these stay untyped.
    func json(_ path: String) async throws -> Any {
        try JSONSerialization.jsonObject(with: try await data(request(path)), options: .fragmentsAllowed)
    }

    /// Atomically replaces a text file; the server rejects the write if the file changed since `original` was read.
    func save(session: String?, path: String, text: String, replacing original: String) async throws {
        struct Chunk: Encodable {
            let sessionId: String?
            let path: String
            let offset, totalSize: Int
            let data: Data
            var atomic = true
            let writeId: String
            let expectedSha256: Data
        }
        let bytes = Data(text.utf8)
        let hash = Data(SHA256.hash(data: Data(original.utf8)))
        let id = UUID().uuidString
        var offset = 0
        repeat {
            let end = min(bytes.count, offset + 512 * 1024)
            _ = try await write("POST", "workspace-files/upload", body: Chunk(
                sessionId: session, path: path, offset: offset, totalSize: bytes.count,
                data: bytes.subdata(in: offset..<end), writeId: id, expectedSha256: hash))
            offset = end
        } while offset < bytes.count
    }

    func rawFile(query: [URLQueryItem]) async throws -> Data {
        try await data(request("workspace-files/raw", query: query))
    }

    func mutate(_ path: String, fields: [String: String]) async throws -> Run {
        let query = path.hasSuffix("/cancel") ? [] : [URLQueryItem(name: "wait", value: "0")]
        let body = try await data(request(path, query: query, post: fields))
        return try decoder.decode(Run.self, from: body)
    }

    func runs(_ id: String) async throws -> [Run] {
        let body = try await data(request("sessions/\(id)/runs"))
        var rows = try decoder.decode([Run].self, from: body)
        // Keep the original argument keys, including arbitrary tool-specific names.
        if rows.contains(where: { $0.pendingInvocation != nil }),
           let raw = try JSONSerialization.jsonObject(with: body) as? [[String: Any]] {
            for index in rows.indices where rows[index].pendingInvocation != nil {
                guard let invocation = raw[index]["pending_invocation"] as? [String: Any],
                      let args = invocation["arguments"] else { continue }
                let json = try JSONSerialization.data(withJSONObject: args, options: [
                    .prettyPrinted, .sortedKeys, .withoutEscapingSlashes, .fragmentsAllowed
                ])
                rows[index].pendingInvocation?.details = String(decoding: json, as: UTF8.self)
            }
        }
        return rows
    }

    func sync(_ id: String, previous: Transcript) async throws -> Transcript {
        var snapshot = previous
        var seen = Set<String>()
        while seen.insert(snapshot.cursor).inserted {
            try Task.checkCancellation()
            let page: Transcript.Page = try await get("sessions/\(id)/messages", query: [
                URLQueryItem(name: "sync", value: snapshot.cursor),
                URLQueryItem(name: "limit", value: "200")
            ])
            try snapshot.merge(page, session: id)
            if !page.more { return snapshot }
        }
        throw CloudError("云端返回了重复的消息游标。")
    }

    /// Server-sent events of a long-lived endpoint, one element per event.
    func events(_ path: String) -> AsyncThrowingStream<(name: String, data: Data), Error> {
        AsyncThrowingStream { continuation in
            let task = Task {
                do {
                    var request = try request(path)
                    request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
                    request.timeoutInterval = 3600
                    let (bytes, response) = try await Self.session.bytes(for: request)
                    try validate(response)
                    var name = ""
                    for try await line in bytes.lines {
                        if line.hasPrefix("event:") {
                            name = line.dropFirst(6).trimmingCharacters(in: .whitespaces)
                        } else if line.hasPrefix("data:") {
                            continuation.yield((name, Data(line.dropFirst(5).utf8)))
                        }
                    }
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    func stream(_ id: String, update: @MainActor (String) -> Void) async throws {
        var request = try request("runs/\(id)/events")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        let (bytes, response) = try await Self.session.bytes(for: request)
        try validate(response)
        var reply = LiveReply()
        for try await line in bytes.lines {
            try Task.checkCancellation()
            try reply.accept(line)
            if line.hasPrefix("data:") { await update(reply.text) }
        }
    }
}

extension CloudAPI {
    static func component(_ id: String) throws -> String {
        guard !id.isEmpty, id != ".", id != "..",
              id.allSatisfy({ $0.isLetter || $0.isNumber || "-_.:".contains($0) }) else {
            throw CloudError("无效的服务标识。")
        }
        return id
    }

    func patchBot(_ changes: BotPatch) async throws -> BotConfig {
        try decoder.decode(BotConfig.self, from: await write("PATCH", "bot", body: changes))
    }

    func createTopic() async throws -> String {
        struct Created: Decodable { let id: String }
        let created: Created = try await post("sessions", body: ["bot": true])
        return try Self.component(created.id)
    }

    func taskRequest(_ task: BotPost.Job, action: JobAction, text: String, approvalToken: String?) throws -> URLRequest {
        var body = ["action": action.rawValue]
        if action == .answer || action == .append { body["text"] = text }
        if action.needsApproval {
            guard let approval = task.approval, !approval.id.isEmpty else { throw CloudError("审批已更新，请刷新。") }
            body["approval_id"] = approval.id
        }
        var request = try request("bot/tasks/\(Self.component(task.id))", post: body)
        if action.needsApproval, task.hostId != "local" {
            guard let token = approvalToken, !token.isEmpty, token != connection.token,
                  token.utf8.allSatisfy({ (33...126).contains($0) }) else {
                throw CloudError("请填写执行主机的专用审批令牌。")
            }
            request.setValue(token, forHTTPHeaderField: "X-Approval-Token")
        }
        return request
    }

    // Do not present arbitrary server error text for requests carrying a dedicated secret.
    func sendPrivate(_ request: URLRequest) async throws {
        let (_, response) = try await Self.session.data(for: request)
        try validate(response)
    }

    func download(_ post: BotPost) async throws -> URL {
        guard let file = post.file, file.state == "ready" else { throw CloudError("文件尚未就绪。") }
        let request = try request("bot/files/\(Self.component(post.id))")
        let (source, response) = try await Self.session.download(for: request)
        defer { try? FileManager.default.removeItem(at: source) }
        try validate(response)
        let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        let name = (file.name as NSString).lastPathComponent
        guard !["", "/", ".", ".."].contains(name) else { throw CloudError("文件名无效。") }
        let destination = folder.appending(component: name)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        do {
            try FileManager.default.moveItem(at: source, to: destination)
            return destination
        } catch {
            try? FileManager.default.removeItem(at: folder)
            throw error
        }
    }
}
