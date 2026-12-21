import SwiftUI

struct Host: Identifiable, Codable, Equatable {
    let id: UUID
    let connection: Connection
    var serviceID: String?
    var name: String?
    var approvalTokens: [String: String]?

    init(_ connection: Connection) {
        self.id = UUID()
        self.connection = connection
    }

    var label: String {
        if let name, !name.isEmpty { return name }
        return connection.endpoint.host ?? connection.endpoint.absoluteString
    }

    var api: CloudAPI { CloudAPI(connection: connection) }
}

struct HostList: Codable, Equatable {
    var hosts: [Host] = []
    var selected: UUID?
    var mainID: String?
    var pendingMain: Set<UUID>?

    func defaultBot(active: UUID) -> Host? {
        if let mainID { return paired(mainID) }
        return hosts.first { $0.id == active }
    }

    static func restore(_ data: Data) throws -> Self {
        let decoder = JSONDecoder()
        // Upgrade the previous single item in place on the next successful save.
        var list: HostList
        if let old = try? decoder.decode(Connection.self, from: data) {
            list = HostList(hosts: [Host(old)])
        } else {
            list = try decoder.decode(Self.self, from: data)
        }
        for host in list.hosts {
            _ = try Connection(address: host.connection.endpoint.absoluteString, token: host.connection.token)
        }
        return list
    }

    func paired(_ service: String) -> Host? {
        guard !service.isEmpty else { return nil }
        return hosts.first { $0.serviceID == service }
    }
}

@MainActor @Observable
final class HostLibrary {
    private(set) var list = HostList()
    private(set) var configs: [UUID: BotConfig] = [:]
    private(set) var failures: [UUID: String] = [:]
    private var reads: [UUID: UUID] = [:]
    private(set) var syncing = false
    private(set) var syncFailure: String?

    var preferred: Host? { host(list.selected) ?? list.hosts.first }

    func host(_ id: UUID?) -> Host? { list.hosts.first { $0.id == id } }

    func restore() throws {
        if let saved = try Connection.load() { list = saved }
    }

    private func persist(_ next: HostList) throws {
        guard next != list else { return }
        try Connection.save(next)
        list = next
    }

    func add(_ connection: Connection) throws -> Host {
        var next = list
        let new = Host(connection)
        let address = connection.endpoint.standardized.absoluteString.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        guard !list.hosts.contains(where: {
            $0.connection.endpoint.standardized.absoluteString.trimmingCharacters(in: CharacterSet(charactersIn: "/")) == address
        }) else { throw CloudError("主机已经添加。如需更新令牌，请先移除此主机。") }
        next.hosts.append(new)
        next.selected = new.id
        try persist(next)
        return new
    }

    func select(_ id: UUID) throws {
        guard host(id) != nil else { return }
        var next = list
        next.selected = id
        try persist(next)
    }

    func rememberApproval(_ token: String, source: UUID, target: String) throws {
        var next = list
        guard let index = next.hosts.firstIndex(where: { $0.id == source }),
              configs[source]?.peers?.contains(where: { $0.id == target }) == true else { return }
        var tokens = next.hosts[index].approvalTokens ?? [:]
        tokens[target] = token
        next.hosts[index].approvalTokens = tokens
        try persist(next)
    }

    func remove(_ id: UUID) throws {
        var next = list
        next.hosts.removeAll { $0.id == id }
        if next.selected == id { next.selected = next.hosts.first?.id }
        next.pendingMain?.remove(id)
        if next.hosts.isEmpty { next.mainID = nil }
        try persist(next)
        configs[id] = nil
        failures[id] = nil
        reads[id] = nil
    }

    @discardableResult
    func refresh(_ id: UUID, syncMain: Bool = false) async -> BotConfig? {
        guard let current = host(id) else { return nil }
        let read = UUID()
        reads[id] = read
        do {
            let config: BotConfig = try await current.api.get("bot")
            guard reads[id] == read, !Task.isCancelled else { return nil }
            try accept(config, for: id, syncMain: syncMain && !syncing)
            return config
        } catch {
            guard reads[id] == read, !Task.isCancelled else { return nil }
            failures[id] = (error as? CloudError)?.status == 404
                ? "此主机暂不支持日常助手。" : error.localizedDescription
            return nil
        }
    }

    private func accept(_ config: BotConfig, for id: UUID, syncMain: Bool) throws {
        var next = list
        guard let index = next.hosts.firstIndex(where: { $0.id == id }) else { return }
        let pinned = next.hosts[index].serviceID
        guard !config.id.isEmpty, pinned == nil || pinned == config.id else {
            throw CloudError("服务身份已变更，请核对地址后重新添加主机。")
        }
        next.hosts[index].serviceID = config.id
        next.hosts[index].name = config.name
        let peers = Set((config.peers ?? []).map(\.id))
        next.hosts[index].approvalTokens = next.hosts[index].approvalTokens?.filter { peers.contains($0.key) }
        if config.mainId == next.mainID {
            next.pendingMain?.remove(id)
        } else if syncMain, !config.mainId.isEmpty, next.pendingMain?.contains(id) != true {
            next.mainID = config.mainId
            next.pendingMain = nil
        }
        try persist(next)
        failures[id] = nil
        configs[id] = config
    }

    func update(_ id: UUID, _ patch: BotPatch) async throws {
        guard let current = host(id), current.serviceID != nil, failures[id] == nil else {
            throw CloudError("请先确认主机连接。")
        }
        let updated = try await current.api.patchBot(patch)
        reads[id] = nil
        try accept(updated, for: id, syncMain: false)
    }

    func makeMain(_ id: UUID, via active: UUID) async throws {
        guard !syncing, let target = host(id), let service = target.serviceID,
              configs[id]?.enabled == true, failures[id] == nil else {
            throw CloudError("请先连接并启用此助手。")
        }
        var next = list
        next.mainID = service
        let verified = next.hosts.filter { $0.serviceID != nil }.map(\.id)
        next.pendingMain = Set(verified)
        try persist(next)
        syncing = true
        defer { syncing = false }
        syncFailure = nil
        // Only contact endpoints the user paired and whose service identity is pinned.
        await withTaskGroup(of: Void.self) { group in
            for recipient in [active] + verified.filter({ $0 != active }) where verified.contains(recipient) {
                group.addTask { await self.syncMain(to: recipient, service: service) }
            }
        }
        if let remaining = list.pendingMain, !remaining.isEmpty || !verified.contains(active) {
            syncFailure = "已在本机选择，部分主机暂未同步。连接恢复后可再次选择。"
        }
    }

    private func syncMain(to id: UUID, service: String) async {
        guard let pinned = host(id)?.serviceID,
              let config = await refresh(id), config.id == pinned,
              config.mainId != service, list.mainID == service else { return }
        try? await update(id, BotPatch(mainId: service))
    }
}

struct WindowTarget: Codable, Hashable {
    let host: UUID
    let conversation: Conversation
}

@MainActor @Observable
final class DevDesk {
    var chat: Chat
    var drafts: [String: String] = [:]

    init(_ host: Host, conversation: Conversation? = nil) {
        chat = Chat(api: host.api, conversation: conversation)
    }
}

// Window restoration must never resolve a session ID against a different server.
@MainActor @Observable
final class ChatWindow {
    var showingAssistant: Bool
    var windowed = false
    var headerTopInset: CGFloat { windowed ? 48 : 0 }
    private(set) var host: UUID
    private(set) var desk: DevDesk
    private var desks: [UUID: DevDesk] = [:]
    var assistantOverride: UUID?
    var botChats: [UUID: [String: Chat]] = [:]
    var selectedTopics: [UUID: String] = [:]

    init(first: Host, target: WindowTarget?) {
        showingAssistant = target == nil
        host = first.id
        desk = DevDesk(first, conversation: target?.host == first.id ? target?.conversation : nil)
        desks[first.id] = desk
    }

    func show(_ next: Host) {
        if host == next.id { return }
        host = next.id
        desk = desks[next.id] ?? DevDesk(next)
        desks[next.id] = desk
        desk.chat.refresh()
    }

    func reconcile(_ library: HostLibrary) {
        if library.host(assistantOverride) == nil { assistantOverride = nil }
        desks = desks.filter { library.host($0.key) != nil }
        botChats = botChats.filter { library.host($0.key) != nil }
        selectedTopics = selectedTopics.filter { library.host($0.key) != nil }
        if library.host(host) == nil, let first = library.preferred { show(first) }
    }
}

// iPadOS 26 places its window controls over custom headers, inside the top safe area.
// Measure the whole scene, since a narrow detail column can also be full screen.
@available(iOS 26, *)
private struct WindowSizeReader: UIViewRepresentable {
    let window: ChatWindow

    final class Reader: UIView {
        weak var state: ChatWindow?

        override func layoutSubviews() {
            super.layoutSubviews()
            guard let scene = window?.windowScene else { return }
            let windowed = scene.effectiveGeometry.coordinateSpace.bounds.size != scene.screen.bounds.size
            if state?.windowed != windowed {
                DispatchQueue.main.async { [weak self] in self?.state?.windowed = windowed }
            }
        }
    }

    func makeUIView(context: Context) -> Reader { Reader() }

    func updateUIView(_ view: Reader, context: Context) {
        view.state = window
    }
}

struct HostRoot: View {
    @Environment(HostLibrary.self) private var library
    @State private var window: ChatWindow

    init(first: Host, target: WindowTarget?) {
        _window = State(initialValue: ChatWindow(first: first, target: target))
    }

    var body: some View {
        Group {
            if window.showingAssistant {
                BotScreen(selected: window.assistantOverride)
            } else {
                ChatScreen(api: window.desk.chat.api, desk: window.desk)
                    .id(window.host)
                    .task(id: window.host) {
                        await library.refresh(window.host, syncMain: true)
                    }
            }
        }
        .background {
            if #available(iOS 26, *), UIDevice.current.userInterfaceIdiom == .pad {
                WindowSizeReader(window: window)
            }
        }
        .environment(window)
        .environment(\.locale, Locale(identifier: "zh-Hans"))
        .onChange(of: library.list.hosts.map(\.id)) { window.reconcile(library) }
        .onChange(of: library.list.mainID) { window.assistantOverride = nil }
    }
}

struct HostPicker: View {
    @Environment(HostLibrary.self) private var library
    @Environment(ChatWindow.self) private var window
    @State private var adding = false
    @State private var error: String?

    var body: some View {
        Menu {
            ForEach(library.list.hosts) { host in
                Button {
                    do {
                        try library.select(host.id)
                        window.show(host)
                    } catch { self.error = error.localizedDescription }
                } label: {
                    Label(host.label, systemImage: host.id == window.host ? "checkmark" : "server.rack")
                    Text(host.connection.endpoint.absoluteString)
                }
            }
            Divider()
            Button("添加主机", systemImage: "plus") { adding = true }
        } label: {
            HStack {
                Label(library.host(window.host)?.label ?? "开发主机", systemImage: "server.rack")
                    .lineLimit(1).truncationMode(.middle)
                Spacer()
                Image(systemName: "chevron.up.chevron.down").font(.caption.weight(.medium)).foregroundStyle(.secondary)
            }
            .frame(minHeight: 44).contentShape(Rectangle())
        }
        .accessibilityLabel("开发主机")
        .accessibilityValue(library.host(window.host)?.label ?? "")
        .sheet(isPresented: $adding) {
            NavigationStack {
                ConnectView { connection in
                    let new = try library.add(connection)
                    adding = false
                    window.show(new)
                }
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("取消") { adding = false } }
                }
            }
        }
        .alert("无法切换主机", isPresented: Binding(get: { error != nil }, set: { _ in error = nil })) {
            Button("好", role: .cancel) {}
        } message: { Text(error ?? "") }
    }
}
