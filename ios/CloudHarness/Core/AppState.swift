import Foundation
import Observation

@MainActor
@Observable
final class AppState {
    private static let urlKey = "host.url"

    private(set) var client: APIClient?
    /// Why the saved host was dropped, shown on the connect screen.
    private(set) var notice: String?
    private(set) var savedAddress = UserDefaults.standard.string(forKey: AppState.urlKey) ?? ""

    private func makeClient(config: HostConfig) -> APIClient {
        APIClient(config: config) { [weak self] source in
            guard self?.client === source else { return }
            self?.tokenRejected()
        }
    }

    init() {
        let defaults = UserDefaults.standard
        guard let saved = defaults.string(forKey: Self.urlKey), let url = HostConfig.normalize(saved) else { return }
        var token = Keychain.get(account: url.absoluteString) ?? ""
        #if DEBUG
        // Lets simulator automation launch straight into a host.
        if let override = ProcessInfo.processInfo.environment["CLOUD_HARNESS_HTTP_TOKEN"] { token = override }
        #endif
        client = makeClient(config: HostConfig(baseURL: url, token: token))
    }

    /// Verifies the address and token against a protected route before saving them.
    func connect(address: String, token: String) async throws {
        guard let url = HostConfig.normalize(address) else {
            throw APIError(status: 0, code: nil, message: "地址无效。示例：http://192.168.1.10:19421")
        }
        let candidate = makeClient(config: HostConfig(baseURL: url, token: token.trimmingCharacters(in: .whitespacesAndNewlines)))
        _ = try await candidate.listSessions()
        try Keychain.set(candidate.config.token, account: url.absoluteString)
        UserDefaults.standard.set(url.absoluteString, forKey: Self.urlKey)
        savedAddress = url.absoluteString
        notice = nil
        client = candidate
    }

    /// The host rejected the saved token: ask for it again, keeping the address.
    func tokenRejected() {
        guard let client else { return }
        Keychain.delete(account: client.config.baseURL.absoluteString)
        notice = "HTTP token 已失效，请重新输入。"
        self.client = nil
    }

    func disconnect() {
        if let client { Keychain.delete(account: client.config.baseURL.absoluteString) }
        UserDefaults.standard.removeObject(forKey: Self.urlKey)
        savedAddress = ""
        notice = nil
        client = nil
    }
}

func errorText(_ error: Error) -> String {
    if let error = error as? APIError { return error.message }
    if let error = error as? URLError {
        switch error.code {
        case .cannotConnectToHost, .cannotFindHost, .timedOut, .networkConnectionLost, .notConnectedToInternet:
            return "无法连接到主机，请检查地址和网络。"
        case .appTransportSecurityRequiresSecureConnection:
            return "系统拒绝了不安全的连接。"
        default:
            return error.localizedDescription
        }
    }
    return error.localizedDescription
}
