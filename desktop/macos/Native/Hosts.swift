import Foundation
import Observation
import Security

/// A remote endpoint is the origin itself. The address, never a name supplied
/// by a service, selects both the credential and the local drafts.
struct ServiceHost: Identifiable, Codable, Equatable {
    var name: String
    let workspace: URL
    let remote: URL?
    var botID: String?
    var id: String { remote?.absoluteString ?? workspace.path }
    var label: String { remote == nil ? "本机 · " + name : name }

    static func origin(_ raw: String) throws -> URL {
        let address = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard var parts = URLComponents(string: address, encodingInvalidCharacters: false),
              let host = parts.host, !host.isEmpty, parts.user == nil, parts.password == nil,
              parts.query == nil, parts.fragment == nil, ["", "/"].contains(parts.percentEncodedPath),
              !address.contains("%"), !address.contains("\\"),
              (1...65535).contains(parts.port ?? 443),
              parts.scheme == "https" || (parts.scheme == "http" && ["127.0.0.1", "[::1]"].contains(host)) else {
            throw APIError(status: 0, message: "请输入 HTTPS 服务地址，仅本机回环地址可使用 HTTP。")
        }
        parts.path = ""
        parts.host = host.lowercased()
        guard let url = parts.url else { throw APIError(status: 0, message: "服务地址无效。") }
        return url
    }
}

private enum ClientCredentials {
    private static func query(_ origin: URL) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: "CloudHarness.desktop.client",
         kSecAttrAccount as String: origin.absoluteString]
    }

    static func token(_ origin: URL) throws -> String {
        var request = query(origin)
        request[kSecReturnData as String] = true
        var value: CFTypeRef?
        guard SecItemCopyMatching(request as CFDictionary, &value) == errSecSuccess,
              let data = value as? Data, let token = String(data: data, encoding: .utf8) else {
            throw APIError(status: 0, message: "无法读取钥匙串，请重新添加主机。")
        }
        return token
    }

    static func save(_ token: String, for origin: URL) throws {
        var item = query(origin)
        let data = Data(token.utf8)
        item[kSecValueData as String] = data
        item[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        var status = SecItemAdd(item as CFDictionary, nil)
        if status == errSecDuplicateItem {
            status = SecItemUpdate(query(origin) as CFDictionary, [kSecValueData as String: data] as CFDictionary)
        }
        guard status == errSecSuccess else { throw APIError(status: 0, message: "无法将连接令牌存入钥匙串。") }
    }

    static func remove(_ origin: URL) throws {
        let status = SecItemDelete(query(origin) as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else {
            throw APIError(status: 0, message: "无法从钥匙串删除连接令牌。")
        }
    }
}

struct BotSettings: Decodable {
    struct Peer: Decodable, Identifiable {
        let id, name, url, workspace, capabilities: String
    }
    let id, name, mainID: String
    let enabled: Bool
    let peers: [Peer]?
    let autoFetchMB: Int

    enum CodingKeys: String, CodingKey {
        case id, name, enabled, peers
        case mainID = "main_id", autoFetchMB = "auto_fetch_mb"
    }
}

@MainActor @Observable
final class Hosts {
    private let defaults: UserDefaults
    private(set) var known: [ServiceHost]
    private(set) var mainID: String
    var developerID: String?
    private(set) var approvalTokens: [String: [String: String]] = [:]
    private var localConnections: [String: (HelperOrigin, String)] = [:]

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        mainID = defaults.string(forKey: "mainBotID") ?? ""
        let saved = defaults.data(forKey: "pairedHosts") ?? Data()
        known = ((try? JSONDecoder().decode([ServiceHost].self, from: saved)) ?? []).filter {
            guard let origin = $0.remote else { return false }
            return (try? ServiceHost.origin(origin.absoluteString)) == origin
        }
    }

    func host(_ id: String?) -> ServiceHost? { known.first { $0.id == id } }

    var main: ServiceHost? {
        guard !mainID.isEmpty else { return host(developerID) }
        return known.first { $0.botID == mainID }
    }

    // A local main Bot may belong to a different project than the one
    // restored at launch. Reopen only the exact previously verified folder.
    var savedMainProject: URL? {
        guard let saved = defaults.dictionary(forKey: "localMainBot") as? [String: String],
              saved["id"] == mainID, let path = saved["path"], path.hasPrefix("/") else { return nil }
        let folder = URL(fileURLWithPath: path, isDirectory: true)
        guard folder.resolvingSymlinksInPath().path == path else { return nil }
        return folder
    }

    private func rememberMainProject() {
        if let host = main, host.remote == nil, host.botID == mainID {
            defaults.set(["id": mainID, "path": host.workspace.path], forKey: "localMainBot")
        }
    }

    private func selectMain(_ serviceID: String) {
        mainID = serviceID
        defaults.set(serviceID, forKey: "mainBotID")
        rememberMainProject()
    }

    func registerLocal(_ folder: URL, origin: HelperOrigin, token: String, expected: String? = nil) -> ServiceHost {
        let host = ServiceHost(name: folder.lastPathComponent, workspace: folder, remote: nil, botID: expected)
        localConnections[host.id] = (origin, token)
        known.insert(host, at: 0)
        return host
    }

    func forget(_ host: ServiceHost) throws {
        if let account = approvalAccount(host.id) { try ClientCredentials.remove(account) }
        if let origin = host.remote { try ClientCredentials.remove(origin) }
        approvalTokens[host.id] = nil
        localConnections[host.id] = nil
        known.removeAll { $0.id == host.id }
        persist()
    }

    // Use a separate Keychain account per pinned Bot and origin. This URL
    // is a local account identifier only, never a request destination.
    private func approvalAccount(_ origin: String) -> URL? {
        guard let service = host(origin)?.botID else { return nil }
        var account = URLComponents()
        account.scheme = "cloud-harness-approvals"
        account.queryItems = [URLQueryItem(name: "origin", value: origin), URLQueryItem(name: "service", value: service)]
        return account.url
    }

    func saveApprovals(_ tokens: [String: String], origin: String) {
        guard let account = approvalAccount(origin) else { return }
        approvalTokens[origin] = tokens
        if tokens.isEmpty {
            try? ClientCredentials.remove(account)
        } else if let data = try? JSONEncoder().encode(tokens) {
            try? ClientCredentials.save(String(decoding: data, as: UTF8.self), for: account)
        }
    }

    private func persist() {
        defaults.set(try? JSONEncoder().encode(known.filter { $0.remote != nil }), forKey: "pairedHosts")
    }

    func pair(name: String, url: String, token: String) async throws -> ServiceHost {
        let origin = try ServiceHost.origin(url)
        let key = try APIClient.checkedToken(token)
        let client = APIClient(origin: origin, token: key, local: false)
        defer { client.invalidate() }
        let sessions = try await client.sessions()
        let settings = try? await client.bot()
        let root = try? await client.fileTree(session: nil, path: "").workspace
        let workspace = root ?? sessions.first?.groupPath ?? "/"
        try Task.checkCancellation()
        let host = ServiceHost(name: name.isEmpty ? origin.absoluteString : name,
                               workspace: URL(fileURLWithPath: workspace, isDirectory: true),
                               remote: origin, botID: settings?.id)
        if let old = self.host(host.id)?.botID, old != host.botID {
            throw APIError(status: 0, message: "主机身份已变更或无法确认，请先移除原连接。")
        }
        try ClientCredentials.save(key, for: origin)
        known.removeAll { $0.id == host.id }
        known.append(host)
        persist()
        return host
    }

    func connection(_ host: ServiceHost) throws -> (origin: HelperOrigin?, token: String) {
        if let url = host.remote { return (nil, try ClientCredentials.token(url)) }
        guard let value = localConnections[host.id] else { throw APIError(status: 0, message: "请重新打开本地项目。") }
        return value
    }

    /// Resolve the service ID only through a connection the user has paired.
    /// A preference from another client must never implicitly pair an address.
    func observe(_ settings: BotSettings, for host: ServiceHost, sync: Bool) throws {
        guard let index = known.firstIndex(where: { $0.id == host.id }) else { throw CancellationError() }
        guard !settings.id.isEmpty, known[index].botID == nil || known[index].botID == settings.id else {
            throw APIError(status: 0, message: "服务身份已改变，请重新配对。")
        }
        if known[index].botID == nil {
            known[index].botID = settings.id
            rememberMainProject()
            persist()
        }
        if approvalTokens[host.id] == nil, let account = approvalAccount(host.id) {
            let saved = (try? ClientCredentials.token(account)) ?? ""
            approvalTokens[host.id] = (try? JSONDecoder().decode([String: String].self, from: Data(saved.utf8))) ?? [:]
        }
        if let tokens = approvalTokens[host.id], !tokens.isEmpty {
            let peers = Set((settings.peers ?? []).map(\.id))
            let valid = tokens.filter { peers.contains($0.key) }
            if valid.count != tokens.count { saveApprovals(valid, origin: host.id) }
        }
        if sync && !settings.mainID.isEmpty && mainID != settings.mainID { selectMain(settings.mainID) }
    }
}

extension APIClient {
    static func checkedToken(_ raw: String) throws -> String {
        let value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty, value.utf8.allSatisfy({ (33...126).contains($0) }) else {
            throw APIError(status: 0, message: "请检查令牌。")
        }
        return value
    }

    func bot() async throws -> BotSettings {
        var req = request("/v1/bot")
        req.timeoutInterval = 8
        return try JSONDecoder().decode(BotSettings.self, from: try await send(req))
    }
}

extension Hosts {
    /// Write through the active host first. Recheck each saved service's
    /// identity before updating its preference, including after a DNS change.
    func chooseMain(_ id: String, active: ServiceHost, api: APIClient) async throws -> [String] {
        guard let candidate = known.first(where: { $0.botID == id }) else { throw CancellationError() }
        let access = try connection(candidate)
        guard let origin = access.origin?.url ?? candidate.remote else { throw CancellationError() }
        let targetAPI = APIClient(origin: origin, token: access.token, local: access.origin != nil)
        defer { targetAPI.invalidate() }
        let settings = try await targetAPI.bot()
        guard settings.id == id, settings.enabled, host(candidate.id)?.botID == id else {
            throw APIError(status: 0, message: "请先连接并启用目标主机上的 Bot。")
        }
        selectMain(id)
        var failed: [String] = []
        let targets = known.filter { $0.botID != nil && $0.id != active.id }
        for target in [active] + targets {
            guard mainID == id, let current = host(target.id) else { continue }
            guard let expected = current.botID else {
                failed.append(target.label)
                continue
            }
            do {
                let client: APIClient
                if target.id == active.id {
                    client = api
                } else {
                    let access = try connection(current)
                    guard let origin = access.origin?.url ?? current.remote else { continue }
                    client = APIClient(origin: origin, token: access.token, local: access.origin != nil)
                }
                let verified = try await client.bot()
                guard mainID == id, verified.id == expected, host(target.id)?.botID == expected else {
                    failed.append(target.label)
                    continue
                }
                var request = client.request("/v1/bot", method: "PATCH", body: try JSONSerialization.data(withJSONObject: ["main_id": id]))
                request.timeoutInterval = 8
                try await client.send(request)
            } catch { failed.append(target.label) }
        }
        return failed
    }
}
