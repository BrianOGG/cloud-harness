import os
import Foundation

struct APIError: LocalizedError {
    let status: Int
    let message: String
    var errorDescription: String? { message }
}

/// Authenticated client for one validated origin.
final class APIClient: Sendable {
    private let origin: URL
    private let token: String
    let local: Bool
    let session: URLSession
    private let closed = OSAllocatedUnfairLock(initialState: false)

    init(origin: URL, token: String, local: Bool) {
        self.local = local
        self.origin = origin
        self.token = token
        let config = URLSessionConfiguration.ephemeral
        config.urlCache = nil
        config.httpCookieStorage = nil
        config.urlCredentialStorage = nil
        if local { config.connectionProxyDictionary = [:] }
        config.timeoutIntervalForRequest = 60
        config.timeoutIntervalForResource = 60 * 60 * 24
        session = URLSession(configuration: config, delegate: NoRedirects(), delegateQueue: nil)
    }

    deinit { session.invalidateAndCancel() }

    /// Refuse late requests without invalidating a session still held by a disappearing view.

    func invalidate() {
        closed.withLock { $0 = true }
        session.getAllTasks { $0.forEach { $0.cancel() } }
    }

    func request(_ path: String, method: String = "GET", body: Data? = nil) -> URLRequest {
        guard path.hasPrefix("/"), !path.hasPrefix("//"),
              let url = URL(string: path, relativeTo: origin)?.absoluteURL,
              url.scheme == origin.scheme, url.host == origin.host, url.port == origin.port,
              url.user == nil, url.password == nil else {
            // Never construct a credentialed request for a different origin.
            return URLRequest(url: URL(string: "about:blank")!)
        }
        var request = URLRequest(url: url)
        request.httpMethod = method
        request.setValue("Bearer " + token, forHTTPHeaderField: "Authorization")
        if let body {
            request.httpBody = body
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        return request
    }

    static func failure(_ http: HTTPURLResponse, _ data: Data) -> APIError {
        var message = "\(http.statusCode) 请求失败"
        if let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
            if let text = object["error"] as? String { message = text }
            else if let nested = object["error"] as? [String: Any], let text = nested["message"] as? String { message = text }
        }
        return APIError(status: http.statusCode, message: message)
    }

    @discardableResult
    func send(_ request: URLRequest) async throws -> Data {
        if closed.withLock({ $0 }) { throw CancellationError() }
        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse else { throw APIError(status: 0, message: "服务没有响应") }
        guard (200..<300).contains(http.statusCode) else {
            let failure = Self.failure(http, data)
            let message = failure.message.replacingOccurrences(of: token, with: "•••")
            throw APIError(status: failure.status, message: message)
        }
        return data
    }

    func get<T: Decodable>(_ path: String) async throws -> T {
        try JSONDecoder().decode(T.self, from: try await send(request(path)))
    }

    func post<T: Decodable>(_ path: String, _ body: [String: Any] = [:], method: String = "POST") async throws -> T {
        let data = try JSONSerialization.data(withJSONObject: body)
        return try JSONDecoder().decode(T.self, from: try await send(request(path, method: method, body: data)))
    }

    static func escape(_ id: String) -> String {
        id.addingPercentEncoding(withAllowedCharacters: .alphanumerics.union(.init(charactersIn: "-_."))) ?? id
    }

    func sessions() async throws -> [SessionView] { try await get("/v1/sessions") }

    func createSession(isolated: Bool = false, bot: Bool = false) async throws -> String {
        struct Created: Decodable { let id: String }
        let path = isolated && !bot ? "/v1/sessions?workspace_mode=isolated" : "/v1/sessions"
        let created: Created = try await post(path, bot ? ["bot": true] : [:])
        return created.id
    }

    func setArchived(_ id: String, _ archived: Bool, stop: Bool = false) async throws {
        var body: [String: Any] = ["archived": archived]
        if archived { body["run_policy"] = stop ? "stop_active" : "require_idle" }
        let data = try JSONSerialization.data(withJSONObject: body)
        try await send(request("/v1/sessions/" + Self.escape(id), method: "PATCH", body: data))
    }

    func deleteSession(_ id: String) async throws {
        try await send(request("/v1/sessions/" + Self.escape(id), method: "DELETE"))
    }

    func messages(_ id: String) async throws -> [SessionMessage] {
        var all: [SessionMessage] = []
        var cursor = ""
        repeat {
            var path = "/v1/sessions/" + Self.escape(id) + "/messages?limit=200"
            if !cursor.isEmpty { path += "&cursor=" + Self.escape(cursor) }
            let page: MessagesPage = try await get(path)
            all += page.messages
            cursor = page.messages.isEmpty ? "" : page.nextCursor ?? ""
        } while !cursor.isEmpty
        return all
    }

    func runs(_ id: String) async throws -> [RunView] { try await get("/v1/sessions/" + Self.escape(id) + "/runs") }
    func models() async throws -> [ModelOption] { try await get("/v1/models") }

    func preferences(_ id: String) async throws -> SessionPreferences {
        try await get("/v1/sessions/" + Self.escape(id) + "/preferences")
    }

    func save(_ value: SessionPreferences, for id: String) async throws {
        let data = try JSONEncoder().encode(value)
        try await send(request("/v1/sessions/" + Self.escape(id) + "/preferences", method: "PUT", body: data))
    }

    func createRun(_ id: String, message: String, preferences: SessionPreferences?, plan: Bool, extra: [String: Any] = [:]) async throws -> RunView {
        var body = extra
        if let command = message.wholeMatch(of: #/^\/skill[ \t]+([A-Za-z0-9_-]+)(?:\s([\s\S]*))?$/#) {
            body["skill"] = String(command.1)
            body["message"] = command.2.map(String.init) ?? ""
        } else {
            body["message"] = message
        }
        if let preferences {
            if !preferences.modelId.isEmpty { body["model_id"] = preferences.modelId }
            if !preferences.approvalMode.isEmpty { body["approval_mode"] = preferences.approvalMode }
            if let effort = preferences.reasoningEffort, !effort.isEmpty { body["reasoning_effort"] = effort }
        }
        if plan { body["plan"] = true }
        return try await post("/v1/sessions/" + Self.escape(id) + "/runs?wait=0", body)
    }

    func implementPlan(_ id: String, planRun: String, preferences: SessionPreferences?) async throws -> RunView {
        var body: [String: Any] = ["message": "按已确认的计划实施。", "plan_run_id": planRun]
        if let preferences {
            if !preferences.modelId.isEmpty { body["model_id"] = preferences.modelId }
        }
        return try await post("/v1/sessions/" + Self.escape(id) + "/runs?wait=0", body)
    }

    func respond(_ run: String, decision: String? = nil, answer: String? = nil) async throws -> RunView {
        var body: [String: Any] = [:]
        if let decision { body["decision"] = decision }
        if let answer { body["answer"] = answer }
        return try await post("/v1/runs/" + Self.escape(run) + "/responses?wait=0", body)
    }

    func cancel(_ run: String) async throws {
        try await send(request("/v1/runs/" + Self.escape(run) + "/cancel", method: "POST", body: Data("{}".utf8)))
    }

    /// Durable events and stream deltas for one run, resumed after `after`.
    func events(_ run: String, after: Int) -> AsyncThrowingStream<ServerEvent, Error> {
        var request = request("/v1/runs/" + Self.escape(run) + "/events")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        if after > 0 { request.setValue(String(after), forHTTPHeaderField: "Last-Event-ID") }
        let session = session, closed = closed
        return AsyncThrowingStream { continuation in
            let task = Task {
                do {
                    if closed.withLock({ $0 }) { throw CancellationError() }
                    let (bytes, response) = try await session.bytes(for: request)
                    guard let http = response as? HTTPURLResponse, http.statusCode == 200 else {
                        throw APIError(status: (response as? HTTPURLResponse)?.statusCode ?? 0, message: "事件流不可用")
                    }
                    var seq = 0, type = "", data: [String] = []
                    // `lines` drops empty lines, which delimit events, so split bytes here.
                    var line = [UInt8]()
                    for try await byte in bytes {
                        guard byte == 10 else { if byte != 13 { line.append(byte) }; continue }
                        let text = String(decoding: line, as: UTF8.self)
                        line.removeAll(keepingCapacity: true)
                        if text.isEmpty {
                            if !type.isEmpty { continuation.yield(ServerEvent(seq: seq, type: type, data: data.joined(separator: "\n"))) }
                            seq = 0; type = ""; data = []
                        } else if text.hasPrefix("id:") {
                            seq = Int(text.dropFirst(3).trimmingCharacters(in: .whitespaces)) ?? 0
                        } else if text.hasPrefix("event:") {
                            type = text.dropFirst(6).trimmingCharacters(in: .whitespaces)
                        } else if text.hasPrefix("data:") {
                            let value = text.dropFirst(5)
                            data.append(String(value.hasPrefix(" ") ? value.dropFirst() : value))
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
}
