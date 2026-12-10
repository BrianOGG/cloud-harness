import Foundation

// MARK: Models

struct WorkspaceFileEntry: Decodable, Identifiable, Hashable {
    let name: String
    let path: String
    let isDir: Bool
    let size: Int64
    let modTime: String
    var mimeType: String?
    let kind: String

    var id: String { path }
}

struct WorkspaceTree: Decodable {
    let workspace: String
    let path: String
    var parent: String?
    let hasParent: Bool
    let entries: [WorkspaceFileEntry]
    var truncated: Bool?
}

struct WorkspaceFileContent: Decodable {
    let workspace: String
    let path: String
    let name: String
    let size: Int64
    let modTime: String
    let mimeType: String
    let kind: String
    var content: String?
    var truncated: Bool?
    var binary: Bool?
}

struct ProjectFileMatches: Decodable {
    let files: [String]
    let truncated: Bool
}

struct TerminalSessionInfo: Decodable {
    let id: String
    let workspace: String
    let shell: String
    let cols: Int
    let rows: Int
    let running: Bool
    let exitCode: Int
}

enum TerminalStreamEvent {
    case snapshot(Data, running: Bool, exitCode: Int)
    case output(Data)
    case exit(Int)
}

struct BrowserControlState: Decodable, Equatable {
    var owner: String
    var controlToken: String?
    var expiresAt: String?
}

struct BrowserPanelStatus: Decodable, Equatable {
    var enabled: Bool
    var available: Bool
    var active: Bool
    var starting: Bool?
    var ready: Bool
    var url: String?
    var title: String?
    var error: String?
    var control: BrowserControlState?
}

struct BrowserPanelPage: Decodable {
    let url: String
    let title: String
    let ok: Bool
}

struct BrowserFrame {
    let data: Data
    let viewportWidth: Double
    let viewportHeight: Double
    let imageWidth: Double
    let imageHeight: Double
}

struct ListeningPort: Decodable, Identifiable, Hashable {
    let port: Int
    var process: String?
    let address: String

    var id: Int { port }
}

struct PreviewStatus: Decodable {
    let enabled: Bool
    var publicUrl: String?
    var previewUrl: String?
    let activePort: Int
    var activePath: String?
    let listeningPorts: [ListeningPort]
}

struct SessionWorktreeStatus: Decodable, Equatable {
    let mode: String
    var state: String?
    var branch: String?
    var baseSha: String?
    var worktreePath: String?
    var testResult: String?
    var active: Bool?
    var cleanupPending: Bool?

    var closed: Bool { state == "merged" || state == "discarded" }
}

struct WorktreeDiff: Decodable {
    var files: [String]?
    var stat: String?
    var diff: String?
    var truncated: Bool?
    var error: String?
}

// MARK: Requests

extension APIClient {
    private static let panelDecoder: JSONDecoder = {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return decoder
    }()

    private static func panelQuery(_ items: [(String, String?)]) -> String {
        let allowed = CharacterSet.alphanumerics.union(.init(charactersIn: "-_.~"))
        let pairs = items.compactMap { name, value -> String? in
            guard let value, !value.isEmpty else { return nil }
            return name + "=" + (value.addingPercentEncoding(withAllowedCharacters: allowed) ?? value)
        }
        return pairs.isEmpty ? "" : "?" + pairs.joined(separator: "&")
    }

    private func panel<T: Decodable>(_ path: String, method: String = "GET", body: [String: Any]? = nil) async throws -> T {
        let data = try body.map { try JSONSerialization.data(withJSONObject: $0) }
        return try Self.panelDecoder.decode(T.self, from: try await send(request(path, method: method, body: data)))
    }

    private static func compact(_ body: [String: Any?]) -> [String: Any] {
        body.compactMapValues { value in
            if let text = value as? String, text.isEmpty { return nil }
            return value
        }
    }

    // Workspace files

    func fileTree(session: String?, path: String, search: String = "", showHidden: Bool = false) async throws -> WorkspaceTree {
        try await panel("/v1/workspace-files/tree" + Self.panelQuery([
            ("session_id", session), ("path", path), ("q", search), ("show_hidden", showHidden ? "1" : nil),
        ]))
    }

    func fileContent(session: String?, path: String) async throws -> WorkspaceFileContent {
        try await panel("/v1/workspace-files/content" + Self.panelQuery([("session_id", session), ("path", path)]))
    }

    func fileData(session: String?, path: String) async throws -> Data {
        try await send(request("/v1/workspace-files/raw" + Self.panelQuery([("session_id", session), ("path", path)])))
    }

    @discardableResult
    func makeDirectory(session: String?, path: String) async throws -> WorkspaceFileEntry {
        try await panel("/v1/workspace-files/mkdir", method: "POST", body: Self.compact(["session_id": session, "path": path]))
    }

    @discardableResult
    func renameFile(session: String?, from: String, to: String) async throws -> WorkspaceFileEntry {
        try await panel("/v1/workspace-files/rename", method: "PATCH", body: Self.compact(["session_id": session, "from": from, "to": to]))
    }

    func deleteFile(session: String?, path: String) async throws {
        try await send(request("/v1/workspace-files" + Self.panelQuery([("session_id", session), ("path", path)]), method: "DELETE"))
    }

    /// Atomically replaces one text file through the chunked workspace upload path.
    func writeFile(session: String?, path: String, data: Data) async throws {
        let writeID = UUID().uuidString
        var offset = 0
        repeat {
            let end = min(data.count, offset + 512 * 1024)
            let chunk = data[offset..<end]
            let body = Self.compact(["session_id": session, "path": path]).merging([
                "offset": offset, "total_size": data.count, "data": chunk.base64EncodedString(),
                "atomic": true, "write_id": writeID,
            ]) { $1 }
            try await send(request("/v1/workspace-files/upload", method: "POST", body: try JSONSerialization.data(withJSONObject: body)))
            offset = end
        } while offset < data.count
    }

    /// Uploads one local file in chunks that stay under the server's JSON body limit.
    func uploadFile(session: String?, from url: URL, to path: String, progress: @Sendable (Double) -> Void = { _ in }) async throws {
        let handle = try FileHandle(forReadingFrom: url)
        defer { try? handle.close() }
        let total = Int((try url.resourceValues(forKeys: [.fileSizeKey])).fileSize ?? 0)
        var offset = 0
        repeat {
            try Task.checkCancellation()
            let chunk = total == 0 ? Data() : (try handle.read(upToCount: 512 * 1024) ?? Data())
            let body = Self.compact(["session_id": session, "path": path]).merging([
                "offset": offset, "total_size": total, "data": chunk.base64EncodedString(),
            ]) { $1 }
            try await send(request("/v1/workspace-files/upload", method: "POST", body: try JSONSerialization.data(withJSONObject: body)))
            offset += chunk.count
            progress(total == 0 ? 1 : Double(offset) / Double(total))
            if chunk.isEmpty { break }
        } while offset < total
    }

    // Composer context

    func projectFiles(session: String?, matching text: String) async throws -> ProjectFileMatches {
        try await panel("/v1/project-files?q=" + Self.escape(text) + (session.map { "&session_id=" + Self.escape($0) } ?? ""))
    }

    /// Stages one draft image for the next run and returns its upload id.
    func uploadImage(session: String, data: Data) async throws -> String {
        struct Chunk: Decodable { let id: String }
        var id: String?
        var offset = 0
        while offset < data.count {
            let end = min(data.count, offset + 512 * 1024)
            var body: [String: Any] = ["size": data.count, "offset": offset, "data": data[offset..<end].base64EncodedString()]
            if let id { body["id"] = id }
            let chunk: Chunk = try await panel("/v1/sessions/" + Self.escape(session) + "/images", method: "POST", body: body)
            id = chunk.id
            offset = end
        }
        guard let id else { throw APIError(status: 0, message: "图片不能为空") }
        return id
    }

    func discardImage(session: String, id: String) async {
        _ = try? await send(request("/v1/sessions/" + Self.escape(session) + "/images/" + Self.escape(id), method: "DELETE"))
    }

    /// `createRun` with the extra body fields contributed by composer accessories (`files`, `image_ids`).
    func createRun(_ id: String, message: String, preferences: SessionPreferences?, plan: Bool, extra: [String: Any]) async throws -> RunView {
        var body: [String: Any] = ["message": message]
        if let preferences {
            if !preferences.modelId.isEmpty { body["model_id"] = preferences.modelId }
            if !preferences.approvalMode.isEmpty { body["approval_mode"] = preferences.approvalMode }
            if let effort = preferences.reasoningEffort, !effort.isEmpty { body["reasoning_effort"] = effort }
        }
        if plan { body["plan"] = true }
        body.merge(extra) { $1 }
        return try await post("/v1/sessions/" + Self.escape(id) + "/runs?wait=0", body)
    }

    /// Models that are known not to accept image input.
    func modelsWithoutImages() async -> Set<String> {
        struct Model: Decodable { let id: String; var supportsImages: Bool? }
        let models: [Model] = (try? await panel("/v1/models")) ?? []
        return Set(models.filter { $0.supportsImages == false }.map(\.id))
    }

    // Server-sent events

    /// A plain event stream; unlike run events these carry no sequence ids.
    func eventStream(_ path: String) -> AsyncThrowingStream<ServerEvent, Error> {
        var request = request(path)
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        request.timeoutInterval = 60 * 60 * 24
        let session = session
        return AsyncThrowingStream { continuation in
            let task = Task {
                do {
                    let (bytes, response) = try await session.bytes(for: request)
                    guard let http = response as? HTTPURLResponse else { throw APIError(status: 0, message: "服务没有响应") }
                    guard http.statusCode == 200 else {
                        var body = Data()
                        for try await byte in bytes.prefix(64 * 1024) { body.append(byte) }
                        throw Self.failure(http, body)
                    }
                    var type = "", data: [String] = []
                    var line = [UInt8]()
                    for try await byte in bytes {
                        guard byte == 10 else { if byte != 13 { line.append(byte) }; continue }
                        if line.isEmpty {
                            if !type.isEmpty { continuation.yield(ServerEvent(seq: 0, type: type, data: data.joined(separator: "\n"))) }
                            type = ""; data = []
                            continue
                        }
                        let text = String(decoding: line, as: UTF8.self)
                        line.removeAll(keepingCapacity: true)
                        if text.hasPrefix("event:") {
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

    // Terminal

    func ensureTerminal(session: String?, cols: Int, rows: Int, restart: Bool = false) async throws -> TerminalSessionInfo {
        var body: [String: Any] = ["cols": cols, "rows": rows]
        if let session, !session.isEmpty { body["session_id"] = session }
        if restart { body["restart"] = true }
        return try await panel("/v1/terminal/sessions", method: "POST", body: body)
    }

    func terminalInput(_ id: String, _ text: String) async throws {
        let data = try JSONSerialization.data(withJSONObject: ["data": text])
        try await send(request("/v1/terminal/sessions/" + Self.escape(id) + "/input", method: "POST", body: data))
    }

    func terminalResize(_ id: String, cols: Int, rows: Int) async throws {
        let data = try JSONSerialization.data(withJSONObject: ["cols": cols, "rows": rows])
        try await send(request("/v1/terminal/sessions/" + Self.escape(id) + "/resize", method: "POST", body: data))
    }

    func closeTerminal(_ id: String) async {
        _ = try? await send(request("/v1/terminal/sessions/" + Self.escape(id), method: "DELETE"))
    }

    func terminalStream(_ id: String) -> AsyncThrowingStream<TerminalStreamEvent, Error> {
        let events = eventStream("/v1/terminal/sessions/" + Self.escape(id) + "/stream")
        return AsyncThrowingStream { continuation in
            let task = Task {
                do {
                    for try await event in events {
                        guard let object = try? JSONSerialization.jsonObject(with: Data(event.data.utf8)) as? [String: Any] else { continue }
                        let bytes = Data(base64Encoded: object["data"] as? String ?? "") ?? Data()
                        let code = object["exit_code"] as? Int ?? 0
                        switch event.type {
                        case "terminal.snapshot": continuation.yield(.snapshot(bytes, running: object["running"] as? Bool ?? false, exitCode: code))
                        case "terminal.output": continuation.yield(.output(bytes))
                        case "terminal.exit": continuation.yield(.exit(code))
                        default: break
                        }
                    }
                    continuation.finish()
                } catch { continuation.finish(throwing: error) }
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    // Built-in browser

    private func browserPath(_ session: String, _ tail: String = "") -> String {
        "/v1/sessions/" + Self.escape(session) + "/browser" + tail
    }

    func browserStatus(_ session: String) async throws -> BrowserPanelStatus { try await panel(browserPath(session)) }

    func browserNavigate(_ session: String, url: String, token: String?) async throws -> BrowserPanelPage {
        try await panel(browserPath(session, "/navigate"), method: "POST", body: Self.compact(["url": url, "control_token": token]))
    }

    func browserAcquire(_ session: String) async throws -> BrowserControlState {
        try await panel(browserPath(session, "/control/acquire"), method: "POST", body: [:])
    }

    func browserHeartbeat(_ session: String, token: String) async throws -> BrowserControlState {
        try await panel(browserPath(session, "/control/heartbeat"), method: "POST", body: ["control_token": token])
    }

    func browserRelease(_ session: String, token: String) async throws -> BrowserControlState {
        try await panel(browserPath(session, "/control/release"), method: "POST", body: Self.compact(["control_token": token]))
    }

    func browserInput(_ session: String, token: String, events: [[String: Any]]) async throws {
        let data = try JSONSerialization.data(withJSONObject: ["control_token": token, "events": events])
        try await send(request(browserPath(session, "/input"), method: "POST", body: data))
    }

    func browserViewport(_ session: String, width: Int, height: Int) async throws {
        let data = try JSONSerialization.data(withJSONObject: ["width": width, "height": height])
        try await send(request(browserPath(session, "/viewport"), method: "POST", body: data))
    }

    func browserFrames(_ session: String) -> AsyncThrowingStream<BrowserFrame, Error> {
        let events = eventStream(browserPath(session, "/frames"))
        return AsyncThrowingStream(bufferingPolicy: .bufferingNewest(2)) { continuation in
            let task = Task {
                do {
                    for try await event in events where event.type == "browser.frame" {
                        guard let object = try? JSONSerialization.jsonObject(with: Data(event.data.utf8)) as? [String: Any],
                              let data = Data(base64Encoded: object["data"] as? String ?? ""), !data.isEmpty else { continue }
                        func number(_ key: String) -> Double { (object[key] as? NSNumber)?.doubleValue ?? 0 }
                        continuation.yield(BrowserFrame(data: data, viewportWidth: number("viewport_width"), viewportHeight: number("viewport_height"),
                                                        imageWidth: number("image_width"), imageHeight: number("image_height")))
                    }
                    continuation.finish()
                } catch { continuation.finish(throwing: error) }
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    // Port preview

    func previewPorts(session: String?) async throws -> PreviewStatus {
        try await panel("/v1/preview/ports" + Self.panelQuery([("session_id", session)]))
    }

    func setPreviewTarget(session: String?, port: Int, path: String) async throws -> PreviewStatus {
        try await panel("/v1/preview/target", method: "PUT", body: Self.compact(["session_id": session, "port": port, "path": path.isEmpty ? "/" : path]))
    }

    // Session worktree

    func worktree(_ session: String) async throws -> SessionWorktreeStatus {
        try await panel("/v1/sessions/" + Self.escape(session) + "/worktree")
    }

    func worktreeDiff(_ session: String) async throws -> WorktreeDiff {
        try await panel("/v1/sessions/" + Self.escape(session) + "/worktree/diff")
    }

    func changeWorktree(_ session: String, action: String) async throws -> SessionWorktreeStatus {
        var request = request("/v1/sessions/" + Self.escape(session) + "/worktree", method: "POST",
                              body: try JSONSerialization.data(withJSONObject: ["action": action, "confirm": action != "retain"]))
        // Merging runs the test suite on both sides before it answers.
        request.timeoutInterval = 21 * 60
        return try Self.panelDecoder.decode(SessionWorktreeStatus.self, from: try await send(request))
    }
}
