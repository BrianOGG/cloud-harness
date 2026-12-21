import Foundation
import Security

struct CloudError: LocalizedError {
    let message: String
    let status: Int?
    init(_ message: String, status: Int? = nil) {
        self.message = message
        self.status = status
    }
    var errorDescription: String? { message }

    static func canRetryRead(after error: Error) -> Bool {
        if let status = (error as? CloudError)?.status {
            return status == 408 || (500...599).contains(status)
        }
        guard let network = error as? URLError else { return false }
        switch network.code {
        case .timedOut, .cannotFindHost, .cannotConnectToHost, .networkConnectionLost,
             .dnsLookupFailed, .notConnectedToInternet, .dataNotAllowed:
            return true
        default:
            return false
        }
    }
}

struct Connection: Codable, Equatable {
    let endpoint: URL
    let token: String

    init(address: String, token: String) throws {
        let address = address.trimmingCharacters(in: .whitespacesAndNewlines)
        let token = token.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let url = URL(string: address, encodingInvalidCharacters: false),
              let host = url.host, !host.isEmpty,
              url.user == nil, url.password == nil, url.query == nil, url.fragment == nil,
              Self.allowed(url) else {
            throw CloudError("请填写完整的 HTTPS 服务地址，如 https://harness.example.com")
        }
        guard !token.isEmpty, token.utf8.allSatisfy({ (33...126).contains($0) }) else {
            throw CloudError("请填写有效的 HTTP 令牌。")
        }
        endpoint = url
        self.token = token
    }

    private static func allowed(_ url: URL) -> Bool {
        #if DEBUG && targetEnvironment(simulator)
        if url.scheme == "http", url.host == "127.0.0.1" { return true }
        #endif
        return url.scheme?.lowercased() == "https"
    }

    private static var key: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: "com.brianogg.cloudharness.chat",
         kSecAttrAccount as String: "endpoint"]
    }

    static func load() throws -> Connection? {
        var query = key
        query[kSecReturnData as String] = true
        var value: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &value)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = value as? Data else {
            throw CloudError("无法读取钥匙串，请解锁设备后重试。")
        }
        let saved = try JSONDecoder().decode(Self.self, from: data)
        return try Self(address: saved.endpoint.absoluteString, token: saved.token)
    }

    func save() throws {
        let attributes: [String: Any] = [
            kSecValueData as String: try JSONEncoder().encode(self),
            kSecAttrAccessible as String: kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        ]
        var status = SecItemUpdate(Self.key as CFDictionary, attributes as CFDictionary)
        if status == errSecItemNotFound {
            let item = Self.key.merging(attributes) { _, new in new }
            status = SecItemAdd(item as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw CloudError("无法保存到钥匙串。") }
    }

    static func forget() throws {
        let status = SecItemDelete(key as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else {
            throw CloudError("无法从钥匙串移除连接。")
        }
    }
}
