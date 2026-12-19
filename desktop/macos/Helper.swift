import Foundation
import Darwin
import Security

struct HelperOrigin {
    let url: URL
    let port: Int

    init?(_ raw: String, requestedPort: Int) {
        guard let parts = URLComponents(string: raw), let port = parts.port,
              (1...65535).contains(port), requestedPort == 0 || requestedPort == port,
              raw == "http://127.0.0.1:\(port)", let url = parts.url else { return nil }
        self.url = url
        self.port = port
    }

    func owns(_ candidate: URL?) -> Bool {
        guard let candidate, let parts = URLComponents(url: candidate, resolvingAgainstBaseURL: false) else { return false }
        return parts.scheme == "http" && parts.host == "127.0.0.1" && parts.port == port
            && parts.user == nil && parts.password == nil
    }
}

private final class NoRedirects: NSObject, URLSessionTaskDelegate {
    func urlSession(_ session: URLSession, task: URLSessionTask,
                    willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
                    completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}

@MainActor
final class Helper {
    private struct Ready: Decodable {
        let url: String
        let version: Int
        enum CodingKeys: String, CodingKey { case url, version = "protocol" }
    }

    let process = Process()
    private let stdinPipe = Pipe()
    private let stdoutPipe = Pipe()
    private var probe: URLSession?
    private var stopCallbacks: [() -> Void] = []
    private var stopping = false
    private var reported = false
    private var receivedOrigin = false
    private var verified = false
    private var switchAvailable = true
    private var launched = false
    private var onFailure: ((String, Bool) -> Void)?

    func start(workspace: URL, port: Int, onReady: @escaping (HelperOrigin, String) -> Void,
               onFailure: @escaping (String, Bool) -> Void) {
        self.onFailure = onFailure
        var random = [UInt8](repeating: 0, count: 32)
        guard SecRandomCopyBytes(kSecRandomDefault, random.count, &random) == errSecSuccess else {
            fail("无法生成本次连接凭证。")
            return
        }
        let token = random.map { String(format: "%02x", $0) }.joined()
        let executable = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/cloud-harness")
        guard FileManager.default.isExecutableFile(atPath: executable.path) else {
            fail("没有找到应用内的 cloud-harness 可执行文件。")
            return
        }
        process.executableURL = executable
        process.currentDirectoryURL = workspace
        process.arguments = ["serve", "--desktop", "--workspace", workspace.path, "--addr", "127.0.0.1:\(port)"]
        process.standardInput = stdinPipe
        process.standardOutput = stdoutPipe
        process.standardError = FileHandle.standardError
        // The child must never inherit a writer for its own parent-liveness pipe.
        let writer = stdinPipe.fileHandleForWriting.fileDescriptor
        guard fcntl(writer, F_SETFD, FD_CLOEXEC) != -1 else {
            fail("无法保护工作区服务的输入管道。")
            return
        }
        process.terminationHandler = { [weak self] _ in
            DispatchQueue.main.async { [weak self] in self?.didExit() }
        }
        do {
            try process.run()
            launched = true
            try stdinPipe.fileHandleForWriting.write(contentsOf: Data((token + "\n").utf8))
        } catch {
            fail("无法启动工作区服务或写入连接凭证。")
            return
        }
        let output = stdoutPipe.fileHandleForReading
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let line = Self.firstLine(from: output)
            DispatchQueue.main.async { [weak self] in
                guard let self, self.active else { return }
                guard let line, let ready = try? JSONDecoder().decode(Ready.self, from: line),
                      ready.version == 1, let origin = HelperOrigin(ready.url, requestedPort: port) else {
                    self.fail("工作区服务未返回有效的启动信息。", retryPort: line == nil)
                    return
                }
                self.receivedOrigin = true
                self.verify(origin: origin, token: token) { onReady(origin, token) }
            }
        }
        // The Go host allows up to 30 seconds for initial MCP discovery.
        DispatchQueue.main.asyncAfter(deadline: .now() + 45) { [weak self] in
            guard let self, self.active, !self.verified else { return }
            self.fail("工作区服务启动超时。", retryPort: !self.receivedOrigin)
        }
    }

    nonisolated private static func firstLine(from output: FileHandle) -> Data? {
        var line = Data()
        while line.count < 2048 {
            let chunk = output.availableData
            guard !chunk.isEmpty else { return nil }
            if let newline = chunk.firstIndex(of: 10) {
                line.append(chunk[..<newline])
                return line.count <= 2048 ? line : Data()
            }
            line.append(chunk)
        }
        return Data()
    }

    private var active: Bool { !stopping && !reported && launched && process.isRunning }

    // The caller serializes workspace selections. An idle reply has already
    // reserved shutdown inside the helper, so no run can start in the gap.
    enum SwitchState { case idle, busy, unavailable }
    func prepareSwitch(_ completion: @escaping (SwitchState) -> Void) {
        guard active, verified, switchAvailable else { completion(.unavailable); return }
        do {
            try stdinPipe.fileHandleForWriting.write(contentsOf: Data([63])) // "?"
        } catch {
            completion(.unavailable)
            return
        }
        let output = stdoutPipe.fileHandleForReading
        DispatchQueue.global(qos: .userInitiated).async {
            let deadline = ProcessInfo.processInfo.systemUptime + 5
            var channel = pollfd(fd: output.fileDescriptor, events: Int16(POLLIN), revents: 0)
            var data = Data()
            var reply: String?
            while data.count < 32 {
                let remaining = Int32((deadline - ProcessInfo.processInfo.systemUptime) * 1000)
                guard remaining > 0, poll(&channel, 1, remaining) > 0,
                      let byte = try? output.read(upToCount: 1)?.first else { break }
                if byte == 10 {
                    reply = String(data: data, encoding: .utf8)
                    break
                }
                data.append(byte)
            }
            let response = reply
            DispatchQueue.main.async {
                switch response {
                case "idle": completion(.idle)
                case "busy": completion(.busy)
                default:
                    self.switchAvailable = false
                    completion(.unavailable)
                }
            }
        }
    }

    private func verify(origin: HelperOrigin, token: String, ready: @escaping () -> Void) {
        let endpoint = origin.url.appendingPathComponent("v1/sessions")
        let config = URLSessionConfiguration.ephemeral
        config.urlCache = nil
        config.httpCookieStorage = nil
        config.urlCredentialStorage = nil
        config.connectionProxyDictionary = [:]
        config.timeoutIntervalForRequest = 5
        let session = URLSession(configuration: config, delegate: NoRedirects(), delegateQueue: nil)
        probe = session
        session.dataTask(with: endpoint) { [weak self] _, response, error in
            let http = response as? HTTPURLResponse
            DispatchQueue.main.async { [weak self] in
                guard let self, self.active else { return }
                guard error == nil, http?.statusCode == 401, origin.owns(http?.url) else {
                    self.fail("工作区服务未要求身份验证。")
                    return
                }
                var request = URLRequest(url: endpoint)
                request.setValue("Bearer " + token, forHTTPHeaderField: "Authorization")
                self.authenticate(request, session: session, origin: origin, ready: ready)
            }
        }.resume()
    }

    private func authenticate(_ request: URLRequest, session: URLSession, origin: HelperOrigin,
                              ready: @escaping () -> Void) {
        session.dataTask(with: request) { [weak self] data, response, error in
            let http = response as? HTTPURLResponse
            let matches = error == nil && http?.statusCode == 200 && origin.owns(http?.url)
                && data.flatMap { try? JSONSerialization.jsonObject(with: $0) } is [Any]
            DispatchQueue.main.async { [weak self] in
                guard let self, self.active else { return }
                self.probe?.finishTasksAndInvalidate()
                self.probe = nil
                guard matches else { self.fail("工作区服务身份验证失败。"); return }
                self.verified = true
                ready()
            }
        }.resume()
    }

    private func fail(_ reason: String, retryPort: Bool = false) {
        guard !reported, !stopping else { return }
        reported = true
        onFailure?(reason, retryPort)
    }

    private func didExit() {
        if !stopping {
            fail(verified ? "工作区服务已退出。" : "工作区服务在启动时退出。", retryPort: !receivedOrigin)
        }
        let callbacks = stopCallbacks
        stopCallbacks.removeAll()
        callbacks.forEach { $0() }
    }

    // Closing the only parent write end also handles an abrupt native app exit.
    // Escalate only against this still-running Process if graceful EOF stalls.
    func stop(_ completion: @escaping () -> Void) {
        probe?.invalidateAndCancel()
        probe = nil
        if !stopping {
            stopping = true
            onFailure = nil
            try? stdinPipe.fileHandleForWriting.close()
        }
        guard launched, process.isRunning else { completion(); return }
        stopCallbacks.append(completion)
        guard stopCallbacks.count == 1 else { return }
        // Allow the host to cancel running work and drain its HTTP connections.
        DispatchQueue.main.asyncAfter(deadline: .now() + 8) { [weak self] in
            guard let self, self.process.isRunning else { return }
            self.process.terminate()
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + 10) { [weak self] in
            guard let self, self.process.isRunning else { return }
            kill(self.process.processIdentifier, SIGKILL)
        }
    }
}
