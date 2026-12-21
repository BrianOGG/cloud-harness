import SwiftUI

struct BotScreen: View {
    @Environment(HostLibrary.self) private var library
    @Environment(ChatWindow.self) private var window
    @Environment(\.scenePhase) private var phase
    @State var selected: UUID?
    @State private var topics: [Conversation] = []
    @State private var chat: Chat?
    @State private var failure: String?
    @State private var settings = false
    @State private var previousMain: String?
    @State private var details = false
    @State private var choosingModel = false
    @State private var showingUsage = false
    @State private var catalog = ModelCatalog()
    @State private var tab = Workbench.Tab.run
    @State private var loading = false
    @State private var request = UUID()
    @State private var action = SettingsAction()
    @FocusState private var focused: Bool

    private var host: Host? { library.host(selected) }
    private var locked: Bool { loading || chat?.busy == true || chat?.importing == true }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                header
                if let failure {
                    ContentUnavailableView {
                        Label("日常助手暂不可用", systemImage: "bubble.left")
                    } description: {
                        Text(failure)
                    } actions: {
                        Button("重试") { request = UUID() }
                        Button("助手设置") { settings = true }
                    }
                } else if let chat, host != nil {
                    Timeline(chat: chat, focused: $focused)
                        .safeAreaInset(edge: .bottom) {
                            Composer(chat: chat, options: $details,
                                     supportsImages: catalog.selected(for: chat)?.supportsImages != false,
                                     focused: $focused)
                        }
                        .task(id: chat.transcript.cursor) {
                            await refreshUntitledTopic(chat)
                        }
                        .id(ObjectIdentifier(chat))
                        .sheet(isPresented: $details) {
                            Workbench(chat: chat, tab: $tab) { details = false }
                        }
                        .sheet(isPresented: $choosingModel) {
                            ModelChooser(chat: chat, catalog: catalog)
                        }
                        .sheet(isPresented: $showingUsage) {
                            NavigationStack {
                                UsagePage(api: chat.api)
                                    .toolbar {
                                        ToolbarItem(placement: .confirmationAction) {
                                            Button("完成") { showingUsage = false }
                                        }
                                    }
                            }
                        }
                } else {
                    CloudLoading(title: "正在连接助手…")
                        .frame(maxHeight: .infinity)
                }
            }
            .toolbar(.hidden, for: .navigationBar)
            .settingsAction(action)
        }
        .task(id: request) { await load() }
        .task(id: chat.map(ObjectIdentifier.init)) {
            catalog = ModelCatalog()
            if let chat { await catalog.load(from: chat.api) }
        }
        .onChange(of: settings) { _, open in
            if open { previousMain = library.list.mainID }
        }
        .sheet(isPresented: $settings, onDismiss: {
            if previousMain != library.list.mainID {
                switchBot(to: nil)
            } else if failure != nil || host.map({ library.configs[$0.id]?.enabled != true }) == true {
                request = UUID()
            }
        }) {
            NavigationStack {
                BotSettings(host: selected ?? window.host)
                    .toolbar { ToolbarItem(placement: .confirmationAction) { Button("完成") { settings = false } } }
            }
        }
        .onChange(of: phase) { _, state in
            if state == .active {
                chat?.refresh()
                chat?.refreshFeed()
            }
        }
        .onChange(of: host?.id) { _, current in
            if current == nil, selected != nil {
                chat = nil
                topics = []
                failure = "主机已移除，请重新选择。"
            }
        }
    }

    private var header: some View {
        HStack(spacing: 8) {
            Button {
                window.showingAssistant = false
            } label: {
                Label("开发对话", systemImage: "chevron.left.forwardslash.chevron.right")
                    .labelStyle(.iconOnly)
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            topicMenu
                .frame(minWidth: 0, maxWidth: .infinity)
                .disabled(locked)
            Menu {
                if chat != nil {
                    Button("新话题", systemImage: "square.and.pencil") {
                        guard let host else { return }
                        action.run { try await create(on: host) }
                    }
                    Button("模型与思考", systemImage: "slider.horizontal.3") { choosingModel = true }
                    Button("模型用量", systemImage: "chart.bar") { showingUsage = true }
                    Button("查看工作台", systemImage: "sidebar.trailing") { details = true }
                }
                Button("助手设置", systemImage: "gearshape") { settings = true }
            } label: {
                Label("更多", systemImage: "ellipsis.circle")
                    .labelStyle(.iconOnly)
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .disabled(locked)
        }
        .font(.title3)
        .buttonStyle(.plain)
        .padding(.horizontal, 12)
        .padding(.vertical, 6)
        .padding(.top, window.headerTopInset)
        .background(Color.cloudPaper, ignoresSafeAreaEdges: .top)
    }

    private var topicMenu: some View {
        Menu {
            Section("助手主机") {
                ForEach(library.list.hosts) { item in
                    Button {
                        switchBot(to: item.id)
                    } label: {
                        let label = item.label
                        let shortName = label.count > 30 ? "\(label.prefix(14))…\(label.suffix(16))" : label
                        Label(shortName, systemImage: item.id == selected ? "checkmark" : "server.rack")
                            .accessibilityLabel(label)
                        Text(item.connection.endpoint.absoluteString)
                    }
                }
            }
            if let host, !topics.isEmpty {
                Section("历史话题") {
                    ForEach(topics) { topic in
                        Button {
                            open(topic, on: host)
                        } label: {
                            Label(topic.topicTitle ?? "新话题", systemImage: topic.id == chat?.id ? "checkmark" : "bubble.left")
                        }
                    }
                    Button("刷新话题", systemImage: "arrow.clockwise") {
                        action.run {
                            let sessions: [Conversation] = try await host.api.get("sessions")
                            topics = Conversation.topics(sessions)
                        }
                    }
                }
            }
        } label: {
            VStack(spacing: 1) {
                HStack(spacing: 4) {
                    Text(host?.label ?? "日常助手").font(.headline)
                        .truncationMode(.middle)
                    Image(systemName: "chevron.down").font(.caption2.bold()).foregroundStyle(.secondary)
                        .fixedSize()
                }
                if let topic = topics.first(where: { $0.id == chat?.id }) {
                    Text(topic.topicTitle ?? "新话题").font(.caption).foregroundStyle(.secondary)
                }
            }
            .lineLimit(1)
            .frame(minWidth: 0, maxWidth: .infinity, minHeight: 44)
            .contentShape(Rectangle())
        }
        .accessibilityHint("切换助手或历史话题")
    }

    private func switchBot(to id: UUID?) {
        chat = nil
        topics = []
        window.assistantOverride = id
        selected = id
        request = UUID()
    }

    // The server derives titles from the first input or goal, after topic creation.
    private func refreshUntitledTopic(_ current: Chat) async {
        guard !current.transcript.messages.isEmpty,
              let topic = topics.first(where: { $0.id == current.id }), topic.topicTitle == nil else { return }
        guard let sessions: [Conversation] = try? await current.api.get("sessions"),
              !Task.isCancelled, chat === current,
              let updated = sessions.first(where: { $0.id == current.id && $0.bot == true }),
              let index = topics.firstIndex(of: topic) else { return }
        topics[index] = updated
    }

    private func load() async {
        let revision = request
        loading = true
        defer { if revision == request { loading = false } }
        chat = nil
        topics = []
        failure = nil
        var checkedHost: UUID?
        var config: BotConfig?
        if selected == nil {
            let source = library.list.defaultBot(active: window.host)?.id ?? window.host
            config = await library.refresh(source, syncMain: true)
            guard !Task.isCancelled, revision == request else { return }
            checkedHost = source
            selected = library.list.defaultBot(active: window.host)?.id
        }
        guard let candidate = host else {
            failure = "主助手尚未配对，请在设置中选择已连接的主机。"
            return
        }
        if candidate.id != checkedHost {
            config = await library.refresh(candidate.id)
        }
        guard !Task.isCancelled, revision == request else { return }
        guard let config, let current = library.host(candidate.id) else {
            failure = library.failures[candidate.id] ?? "无法确认服务身份，请重试。"
            return
        }
        guard config.enabled else {
            failure = "此主机尚未启用日常助手。"
            return
        }
        do {
            let sessions: [Conversation] = try await current.api.get("sessions")
            try Task.checkCancellation()
            guard revision == request else { return }
            topics = Conversation.topics(sessions)
            let last = window.selectedTopics[current.id]
            if let topic = topics.first(where: { $0.id == last }) ?? topics.first {
                open(topic, on: current)
            } else {
                try await create(on: current)
            }
        } catch {
            if !Task.isCancelled, revision == request { failure = error.localizedDescription }
        }
    }

    private func create(on host: Host) async throws {
        let id = try await host.api.createTopic()
        try Task.checkCancellation()
        guard selected == host.id, library.host(host.id) != nil else { return }
        let topic = Conversation(id: id, title: nil, workspace: nil, archivedAt: nil,
                                 updatedAt: Date().ISO8601Format(), latestRunStatus: nil, bot: true)
        topics.append(topic)
        open(topic, on: host)
    }

    private func open(_ topic: Conversation, on host: Host) {
        focused = false
        let next = window.botChats[host.id]?[topic.id] ?? Chat(api: host.api, conversation: topic)
        window.botChats[host.id, default: [:]][topic.id] = next
        window.selectedTopics[host.id] = topic.id
        next.refresh()
        chat = next
    }
}
