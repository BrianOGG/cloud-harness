import Foundation

struct APIError: LocalizedError, Equatable {
    var status: Int
    var code: String?
    var message: String

    var errorDescription: String? { message }
    var isUnauthorized: Bool { status == 401 }
}

struct HostConfig: Equatable {
    var baseURL: URL
    var token: String

    /// Loopback, private LAN, link-local, CGNAT (Tailscale) and mDNS hosts: the networks
    /// where `serve` is normally reached directly, without a TLS proxy.
    static func isLocal(_ host: String) -> Bool {
        let host = host.lowercased().trimmingCharacters(in: CharacterSet(charactersIn: "[]"))
        if host == "localhost" || host == "::1" || host.hasSuffix(".local") { return true }
        if host.hasPrefix("fe80:") || host.hasPrefix("fc") || host.hasPrefix("fd") { return host.contains(":") }
        let parts = host.split(separator: ".", omittingEmptySubsequences: false).map { UInt8($0) }
        guard parts.count == 4, let a = parts[0], let b = parts[1], parts[2] != nil, parts[3] != nil else { return false }
        switch (a, b) {
        case (10, _), (127, _), (192, 168), (169, 254), (172, 16...31), (100, 64...127): return true
        default: return false
        }
    }

    /// Check both saved and newly entered addresses before loading or sending a token.
    static func connectionURL(_ input: String) throws -> URL {
        guard let url = normalize(input) else {
            throw APIError(status: 0, code: nil, message: "地址无效。示例：http://192.168.1.10:19421")
        }
        if url.scheme?.lowercased() == "http", !isLocal(url.host ?? "") {
            throw APIError(status: 0, code: nil, message: "公网地址需要 HTTPS，请使用 https:// 开头的主机地址。")
        }
        return url
    }

    /// Accepts `host:port`, `http://host:port` or a URL with a proxy path prefix.
    /// Without a scheme, a local host gets HTTP and any other host HTTPS.
    static func normalize(_ input: String) -> URL? {
        var text = input.trimmingCharacters(in: .whitespacesAndNewlines)
        if text.isEmpty { return nil }
        if !text.contains("://") {
            let host = URLComponents(string: "http://" + text)?.host ?? ""
            text = (isLocal(host) ? "http://" : "https://") + text
        }
        while text.hasSuffix("/") { text.removeLast() }
        guard let components = URLComponents(string: text),
              let scheme = components.scheme?.lowercased(), scheme == "http" || scheme == "https",
              let host = components.host, !host.isEmpty,
              components.query == nil, components.fragment == nil else { return nil }
        return components.url
    }
}

final class APIClient: Sendable {
    let config: HostConfig
    private let session: URLSession
    private let onUnauthorized: (@MainActor @Sendable (APIClient) -> Void)?

    init(config: HostConfig, session: URLSession? = nil, onUnauthorized: (@MainActor @Sendable (APIClient) -> Void)? = nil) {
        self.onUnauthorized = onUnauthorized
        self.config = config
        if let session {
            self.session = session
        } else {
            let configuration = URLSessionConfiguration.ephemeral
            configuration.timeoutIntervalForRequest = 30
            configuration.waitsForConnectivity = false
            configuration.httpCookieStorage = nil
            configuration.urlCache = nil
            self.session = URLSession(configuration: configuration)
        }
    }

    private static let decoder: JSONDecoder = {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return decoder
    }()

    private static let encoder: JSONEncoder = {
        let encoder = JSONEncoder()
        encoder.keyEncodingStrategy = .convertToSnakeCase
        return encoder
    }()

    static func decode<T: Decodable>(_ type: T.Type, from data: Data) throws -> T {
        try decoder.decode(type, from: data)
    }

    func makeRequest(_ method: String, _ path: String, query: [URLQueryItem] = [], body: Data? = nil) -> URLRequest {
        var components = URLComponents(url: config.baseURL, resolvingAgainstBaseURL: false)!
        components.percentEncodedPath += path
        if !query.isEmpty {
            components.queryItems = query
            // URLComponents leaves "+" alone, and serve decodes it as a space.
            components.percentEncodedQuery = components.percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
        }
        var request = URLRequest(url: components.url!)
        request.httpMethod = method
        if !config.token.isEmpty { request.setValue("Bearer " + config.token, forHTTPHeaderField: "Authorization") }
        if let body {
            request.httpBody = body
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        return request
    }

    static func error(status: Int, data: Data) -> APIError {
        if status == 401 { return APIError(status: status, code: "auth_required", message: "HTTP token 无效或缺失，请重新连接。") }
        if let body = try? JSONDecoder().decode(JSONValue.self, from: data) {
            if let message = body["error"]?.stringValue { return APIError(status: status, code: nil, message: message) }
            if let message = body["error"]?["message"]?.stringValue {
                return APIError(status: status, code: body["error"]?["code"]?.stringValue, message: message)
            }
        }
        return APIError(status: status, code: nil, message: "请求失败（\(status)）")
    }

    private func requestError(status: Int, data: Data) async -> APIError {
        let error = Self.error(status: status, data: data)
        if error.isUnauthorized { await onUnauthorized?(self) }
        return error
    }

    private func send(_ request: URLRequest) async throws -> Data {
        let (data, response) = try await session.data(for: request)
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else { throw await self.requestError(status: status, data: data) }
        return data
    }

    private func get<T: Decodable>(_ path: String, query: [URLQueryItem] = []) async throws -> T {
        try Self.decode(T.self, from: try await send(makeRequest("GET", path, query: query)))
    }

    private func post<T: Decodable>(_ method: String = "POST", _ path: String, query: [URLQueryItem] = [], body: (any Encodable)? = nil) async throws -> T {
        let data = try body.map { try Self.encoder.encode($0) }
        return try Self.decode(T.self, from: try await send(makeRequest(method, path, query: query, body: data)))
    }

    private static func segment(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: .alphanumerics.union(CharacterSet(charactersIn: "-_.~"))) ?? value
    }

    // MARK: Host

    func health() async throws -> Health { try await get("/healthz") }

    // MARK: Sessions

    func listSessions() async throws -> [SessionView] { try await get("/v1/sessions") }

    func createSession(workspace: String?) async throws -> CreatedSession {
        struct Body: Encodable { let workspace: String }
        return try await post("POST", "/v1/sessions", body: workspace.map { Body(workspace: $0) })
    }

    func setArchived(_ sessionID: String, archived: Bool) async throws {
        struct Body: Encodable { let archived: Bool }
        _ = try await send(makeRequest("PATCH", "/v1/sessions/" + Self.segment(sessionID), body: Self.encoder.encode(Body(archived: archived))))
    }

    func deleteSession(_ sessionID: String) async throws {
        _ = try await send(makeRequest("DELETE", "/v1/sessions/" + Self.segment(sessionID)))
    }

    func workspaceRoots() async throws -> WorkspaceRoots { try await get("/v1/workspace-roots") }

    func workspaceDirs(path: String) async throws -> WorkspaceDirs {
        try await get("/v1/workspace-dirs", query: [URLQueryItem(name: "path", value: path)])
    }

    func preferences(_ sessionID: String) async throws -> SessionPreferences {
        try await get("/v1/sessions/" + Self.segment(sessionID) + "/preferences")
    }

    func listModels() async throws -> [ModelOption] { try await get("/v1/models") }

    func listApprovals() async throws -> [ApprovalView] { try await get("/v1/approvals") }

    /// Reads the whole retained transcript, oldest first.
    func listMessages(_ sessionID: String) async throws -> [SessionMessage] {
        var all: [SessionMessage] = []
        var cursor = ""
        repeat {
            var query = [URLQueryItem(name: "limit", value: "200")]
            if !cursor.isEmpty { query.append(URLQueryItem(name: "cursor", value: cursor)) }
            let page: MessagesPage = try await get("/v1/sessions/" + Self.segment(sessionID) + "/messages", query: query)
            all.append(contentsOf: page.messages)
            cursor = page.nextCursor
        } while !cursor.isEmpty
        return all
    }

    // MARK: Settings

    func listProviders() async throws -> [CustomProvider] { try await get("/v1/providers") }

    func saveProvider(_ value: ProviderInput) async throws -> CustomProvider {
        try await post("PUT", "/v1/providers", body: value)
    }

    func deleteProvider(_ id: String) async throws {
        _ = try await send(makeRequest("DELETE", "/v1/providers/" + Self.segment(id)))
    }

    func detectProvider(_ value: DetectInput) async throws -> ModelDetection {
        try await post("POST", "/v1/providers/detect", body: value)
    }

    func refreshProviderModels(_ id: String) async throws -> CustomProvider {
        try await post("POST", "/v1/providers/" + Self.segment(id) + "/refresh-models")
    }

    func testProvider(_ id: String) async throws -> ProviderTest {
        try await post("POST", "/v1/providers/" + Self.segment(id) + "/test")
    }

    func modelRoles() async throws -> ModelRoles { try await get("/v1/settings/model-roles") }

    func saveModelRoles(_ value: ModelRoles) async throws -> ModelRoles {
        try await post("PUT", "/v1/settings/model-roles", body: value)
    }

    func usage(days: Int, model: String?) async throws -> UsageAnalytics {
        var query = [
            URLQueryItem(name: "days", value: String(days)),
            URLQueryItem(name: "tz_offset", value: String(TimeZone.current.secondsFromGMT() / 60)),
        ]
        if let model, !model.isEmpty { query.append(URLQueryItem(name: "model", value: model)) }
        return try await get("/v1/usage", query: query)
    }

    func stats() async throws -> StatsView { try await get("/v1/stats") }

    func doctor() async throws -> [DoctorCheck] { try await get("/v1/doctor") }

    // MARK: Runs

    func listRuns(_ sessionID: String) async throws -> [RunView] {
        try await get("/v1/sessions/" + Self.segment(sessionID) + "/runs")
    }

    func createRun(_ sessionID: String, message: String, modelID: String?, approvalMode: String?) async throws -> RunView {
        struct Body: Encodable { let message: String; let modelId: String?; let approvalMode: String? }
        return try await post("POST", "/v1/sessions/" + Self.segment(sessionID) + "/runs",
                              query: [URLQueryItem(name: "wait", value: "0")],
                              body: Body(message: message, modelId: modelID, approvalMode: approvalMode))
    }

    struct Response: Encodable {
        var decision: String?
        var answer: String?
        var extraModelCalls: Int?
        var extraDurationSeconds: Int?
        var extraTokens: Int?
        var extraCostUsd: Double?
    }

    func respond(_ runID: String, _ body: Response) async throws -> RunView {
        try await post("POST", "/v1/runs/" + Self.segment(runID) + "/responses",
                       query: [URLQueryItem(name: "wait", value: "0")], body: body)
    }

    func cancel(_ runID: String) async throws -> RunView {
        try await post("POST", "/v1/runs/" + Self.segment(runID) + "/cancel")
    }

    func trace(_ runID: String) async throws -> TraceView {
        try await get("/v1/runs/" + Self.segment(runID) + "/trace")
    }

    /// Follows a run's event stream until serve closes it. Live text arrives with seq 0.
    func events(_ runID: String, after: Int) -> AsyncThrowingStream<HarnessEvent, Error> {
        var request = makeRequest("GET", "/v1/runs/" + Self.segment(runID) + "/events")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        if after > 0 { request.setValue(String(after), forHTTPHeaderField: "Last-Event-ID") }
        // serve sends ": ping" while idle, so a silent stream is a dead one.
        request.timeoutInterval = 90
        let session = self.session
        return AsyncThrowingStream { continuation in
            let task = Task {
                do {
                    let (bytes, response) = try await session.bytes(for: request)
                    let status = (response as? HTTPURLResponse)?.statusCode ?? 0
                    guard (200..<300).contains(status) else {
                        var data = Data()
                        for try await byte in bytes { data.append(byte) }
                        throw await self.requestError(status: status, data: data)
                    }
                    var decoder = EventStreamDecoder()
                    for try await byte in bytes {
                        if let event = decoder.push(byte) { continuation.yield(event) }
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
