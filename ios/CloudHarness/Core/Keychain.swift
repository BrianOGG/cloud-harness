import Foundation
import Security

enum Keychain {
    private static let service = "com.cloudharness.ios.http-token"

    private static func query(_ account: String) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: service,
         kSecAttrAccount as String: account]
    }

    static func set(_ value: String, account: String) throws {
        let key = query(account)
        var status: OSStatus
        if value.isEmpty {
            status = SecItemDelete(key as CFDictionary)
            if status == errSecItemNotFound { return }
        } else {
            let fields = [kSecValueData as String: Data(value.utf8)]
            status = SecItemUpdate(key as CFDictionary, fields as CFDictionary)
            if status == errSecItemNotFound {
                var item = key
                item[kSecValueData as String] = Data(value.utf8)
                item[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
                status = SecItemAdd(item as CFDictionary, nil)
            }
        }
        guard status == errSecSuccess else {
            throw APIError(status: 0, code: nil, message: "无法将连接凭据保存到钥匙串（\(status)）。")
        }
    }

    static func get(account: String) -> String? {
        var item = query(account)
        item[kSecReturnData as String] = true
        item[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: AnyObject?
        guard SecItemCopyMatching(item as CFDictionary, &result) == errSecSuccess, let data = result as? Data else { return nil }
        return String(data: data, encoding: .utf8)
    }

    static func delete(account: String) {
        SecItemDelete(query(account) as CFDictionary)
    }
}
