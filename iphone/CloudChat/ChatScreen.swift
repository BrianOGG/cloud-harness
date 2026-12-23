import SwiftUI
import UniformTypeIdentifiers

struct ChatScreen: View {
    let api: CloudAPI
    let desk: DevDesk
    @Environment(HostLibrary.self) private var library
    @Environment(ChatWindow.self) private var window
    private var chat: Chat { desk.chat }
    @State private var history = false
    @State private var searching = false
    @State private var columns = NavigationSplitViewVisibility.all
    @State private var compactColumn = NavigationSplitViewColumn.detail
    @State private var fitsThreeColumns = false
    @State private var width: CGFloat = 1024
    @State private var benchWidth: CGFloat = 400
    @State private var bench = Workbench.Tab.files
    @State private var dropping = false
    @State private var dropProblem: String?
    @State private var palette = false
    @State private var inbox = false
    @State private var tasks = false
    @State private var sheetDestination: Conversation?
    @State private var navigationProblem: String?
    @Environment(\.supportsMultipleWindows) private var multipleWindows
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var restoreSidebar = false
    @Environment(\.horizontalSizeClass) private var horizontalSize
    private var pad: Bool { UIDevice.current.userInterfaceIdiom == .pad }
    @State private var options = false
    @State private var settings = false
    @State private var choosingModel = false
    @State private var catalog = ModelCatalog()
    @State private var confirmSwitch = false
    @State private var destination: Conversation?
    @FocusState private var focused: Bool
    @Environment(\.scenePhase) private var phase

    var body: some View {
        Group {
            if pad {
                let wide = horizontalSize == .regular
                let limit = max(320, width - 380)
                HStack(spacing: 0) {
                NavigationSplitView(columnVisibility: $columns, preferredCompactColumn: $compactColumn) {
                    conversations(sidebar: true)
                        .toolbar(removing: .sidebarToggle)
                        .navigationSplitViewColumnWidth(min: 280, ideal: 320, max: 400)
                } detail: {
                    conversation
                }
                .navigationSplitViewStyle(.balanced)
                if options && wide {
                    SplitHandle(width: $benchWidth, range: 320...limit, standard: 400)
                        .background(Color.cloudPaper)
                    Workbench(chat: chat, tab: $bench) { options = false }
                        .id(ObjectIdentifier(chat))
                        .frame(width: min(benchWidth, limit))
                        .transition(.move(edge: .trailing))
                }
                }
                .background(Color.cloudPaper)
                .animation(reduceMotion ? nil : .snappy(duration: 0.3), value: options)
                .sheet(isPresented: Binding(get: { options && !wide }, set: { options = $0 })) {
                    Workbench(chat: chat, tab: $bench, startInWorkspace: startInWorkspace) { options = false }
                }
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: {
                    width = $0
                    // Leave room for both side panels and a readable conversation.
                    fitsThreeColumns = $0 >= 1180
                }
                .background {
                    ForEach(Array(Workbench.Tab.allCases.enumerated()), id: \.offset) { index, tab in
                        Button(tab.rawValue) {
                            if options && bench == tab { options = false } else { bench = tab; options = true }
                        }
                        .keyboardShortcut(KeyEquivalent(Character("\(index + 1)")))
                    }
                    .opacity(0).accessibilityHidden(true)
                }
                .onChange(of: options && !fitsThreeColumns && horizontalSize == .regular) { _, collapse in
                    if collapse && columns != .detailOnly {
                        restoreSidebar = true
                        columns = .detailOnly
                    } else if !collapse && restoreSidebar {
                        restoreSidebar = false
                        columns = .all
                    }
                }
                .onChange(of: columns) { _, visible in
                    if visible == .all && !fitsThreeColumns && horizontalSize == .regular {
                        options = false
                    }
                }
            } else {
                Drawer(open: $history, enabled: !chat.busy && !chat.importing) {
                    NavigationStack { conversation }
                } panel: {
                    NavigationStack { conversations(sidebar: false) }
                }
                    .onChange(of: history) { _, open in
                        if open { focused = false }
                    }
                    .sheet(isPresented: $options) {
                        WorkspaceSheet(chat: chat, startInWorkspace: startInWorkspace) { options = false }
                    }
            }
        }
        .sheet(isPresented: $settings, onDismiss: {
            Task { await catalog.load(from: api) }
        }) {
            CloudSettings(api: api)
        }
        .sheet(isPresented: $choosingModel) {
            ModelChooser(chat: chat, catalog: catalog)
        }
        .sheet(isPresented: $inbox, onDismiss: openSheetDestination) {
            Inbox(api: api, open: resolveSheetSession)
        }
        .sheet(isPresented: $tasks, onDismiss: openSheetDestination) {
            TaskCenter(api: api, open: resolveSheetSession)
        }
        .alert("无法打开对话", isPresented: Binding(
            get: { navigationProblem != nil }, set: { if !$0 { navigationProblem = nil } }
        )) {
            Button("好", role: .cancel) {}
        } message: { Text(navigationProblem ?? "") }
        .overlay {
            if palette {
                Palette(api: api, commands: commands, open: { open($0) }) { palette = false }
            }
        }
        .alert("无法添加", isPresented: Binding(get: { dropProblem != nil }, set: { _ in dropProblem = nil })) {
            Button("好", role: .cancel) {}
        } message: { Text(dropProblem ?? "") }
        .alert("放弃未发送的内容？", isPresented: $confirmSwitch) {
            Button("放弃并切换", role: .destructive) { switchTo(destination, preserveDraft: false) }
            Button("保留草稿", role: .cancel) {}
        }
        .task { await catalog.load(from: api) }
        .onChange(of: phase) { _, next in
            if next == .active { chat.refresh() }
        }
    }

    private func conversations(sidebar: Bool) -> some View {
        History(api: api, chat: chat, sidebar: sidebar, searching: $searching,
                drafts: desk.drafts, select: open, inbox: { inbox = true }, tasks: { tasks = true }) { id in
            desk.drafts[id] = nil
            if chat.id == id { switchTo(nil, preserveDraft: false) }
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            if !sidebar && !searching {
                Button {
                    history = false
                    settings = true
                } label: {
                    Label("设置", systemImage: "gearshape").padding(.horizontal, 20)
                        .frame(maxWidth: .infinity, minHeight: 50, alignment: .leading)
                        .contentShape(Rectangle())
                }
                .buttonStyle(CloudPress()).background(.bar).keyboardShortcut(",")
            }
        }
        .disabled(chat.busy || chat.importing)
    }

    private var showNewChat: Bool {
        pad || (!history && (chat.id != nil || !chat.draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
            !chat.attachments.isEmpty || chat.skill != nil || chat.plan || chat.workspace != nil ||
            chat.approvalOverride != nil || chat.modelOverride != nil || chat.effortOverride != nil))
    }

    private func headerButton(_ title: LocalizedStringKey, icon: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Label(title, systemImage: icon)
                .labelStyle(.iconOnly)
                .frame(width: 44, height: 44)
                .contentShape(Rectangle())
        }
        .disabled(chat.busy || chat.importing)
    }

    private var header: some View {
        HStack(spacing: 4) {
            headerButton("历史对话", icon: pad ? "sidebar.leading" : "line.3.horizontal") {
                if !pad {
                    history = true
                } else if horizontalSize == .compact {
                    compactColumn = .sidebar
                } else {
                    columns = columns == .detailOnly ? .all : .detailOnly
                }
            }
            headerButton("日常助手", icon: "sparkles") { window.showingAssistant = true }
            modelMenu
                .frame(minWidth: 0, maxWidth: .infinity)
            if pad {
                headerButton("设置", icon: "gearshape") { settings = true }
                    .keyboardShortcut(",")
            }
            // Balance the two leading buttons even when the phone has no trailing action.
            if !pad {
                Color.clear.frame(width: showNewChat ? 44 : 92, height: 44)
                    .allowsHitTesting(false)
            }
            if showNewChat {
                headerButton("新对话", icon: "square.and.pencil") { open(nil) }
                    .keyboardShortcut("n")
            }
        }
        .font(.title3)
        .buttonStyle(.plain)
        .padding(.horizontal, 8)
        .padding(.vertical, 6)
        .padding(.top, window.headerTopInset)
        .background(Color.cloudPaper, ignoresSafeAreaEdges: .top)
    }

    private var conversation: some View {
        VStack(spacing: 0) {
            header
            timeline
        }
        .toolbar(.hidden, for: .navigationBar)
    }

    private var timeline: some View {
        Timeline(chat: chat, focused: $focused)
            .id(ObjectIdentifier(chat))
            .safeAreaInset(edge: .bottom) {
                Composer(chat: chat, options: $options, supportsImages: selected?.supportsImages != false,
                         focused: $focused)
                    .id(ObjectIdentifier(chat))
            }
            .onDrop(of: [.item], isTargeted: $dropping) { providers in
                guard chat.root == nil, chat.ready, !chat.busy, !chat.importing else { return false }
                receive(providers)
                return true
            }
            .overlay {
                if dropping {
                    RoundedRectangle(cornerRadius: 24).strokeBorder(Color.cloudBlue, lineWidth: 2)
                        .background(Color.cloudBlue.opacity(0.05), in: RoundedRectangle(cornerRadius: 24))
                        .padding(8).allowsHitTesting(false)
                }
            }
            .background {
                Button("命令面板") {
                    focused = false
                    palette.toggle()
                }
                .keyboardShortcut("k")
                .opacity(0)
                .accessibilityHidden(true)
                Button("任务中心") { tasks = true }
                    .keyboardShortcut("t", modifiers: [.command, .shift])
                    .opacity(0)
                    .accessibilityHidden(true)
                Button("搜索对话") {
                    focused = false
                    if pad {
                        if !fitsThreeColumns { options = false }
                        columns = .all
                        if horizontalSize == .compact { compactColumn = .sidebar }
                    } else {
                        history = true
                    }
                    searching = true
                }
                .keyboardShortcut("f")
                .disabled(chat.busy || chat.importing)
                .opacity(0)
                .accessibilityHidden(true)
            }
    }

    private var commands: [Command] {
        let idle = !chat.busy && !chat.importing
        var list: [Command] = []
        if idle {
            list.append(Command(id: "new", title: "新对话", symbol: "square.and.pencil", keys: "⌘N") { open(nil) })
        }
        if chat.pending != nil {
            list.append(Command(id: "stop", title: "停止任务", symbol: "stop.fill", keys: "⌘.") { Task { await chat.stop() } })
        }
        list.append(Command(id: "inbox", title: "待处理看板", symbol: "tray.full", keys: "⇧⌘I") { inbox = true })
        list.append(Command(id: "tasks", title: "任务中心", symbol: "calendar.badge.clock", keys: "⇧⌘T") { tasks = true })
        if pad {
            for (index, tab) in Workbench.Tab.allCases.enumerated() {
                list.append(Command(id: "bench-\(index)", title: "工作台 · " + tab.rawValue, symbol: tab.symbol, keys: "⌘\(index + 1)") {
                    bench = tab
                    options = true
                })
            }
        }
        if multipleWindows {
            list.append(Command(id: "window", title: "新窗口", symbol: "macwindow.badge.plus") {
                UIApplication.shared.requestSceneSessionActivation(nil, userActivity: nil, options: nil)
            })
        }
        list.append(Command(id: "model", title: "模型", symbol: "cpu") { choosingModel = true })
        if idle {
            list.append(Command(id: "settings", title: "设置", symbol: "gearshape", keys: "⌘,") { settings = true })
        }
        return list
    }

    private func resolveSheetSession(_ id: String) async throws {
        let rows: [Conversation] = try await api.get("sessions")
        guard let row = rows.first(where: { $0.id == id }) else {
            throw CloudError("找不到该对话，可能已被删除。")
        }
        if row.bot == true {
            let config: BotConfig = try await api.get("bot")
            guard config.enabled, row.archivedAt == nil else {
                throw CloudError("该助手话题不可打开。启用该主机的日常助手，并确认话题未归档后重试。")
            }
        }
        guard window.desk === desk, !chat.busy, !chat.importing else {
            throw CloudError("当前对话正在处理操作，请稍后再打开目标对话。")
        }
        sheetDestination = row
    }

    private func openSheetDestination() {
        guard let row = sheetDestination else { return }
        sheetDestination = nil
        guard window.desk === desk, !chat.busy, !chat.importing else {
            navigationProblem = "当前对话正在处理操作，请稍后从任务或待办中重试。"
            return
        }
        if row.bot == true {
            window.assistantOverride = window.host
            window.selectedTopics[window.host] = row.id
            window.showingAssistant = true
        } else {
            open(row)
        }
    }

    /// Accepts workbench file references, plain text, and files or images dragged in from other apps.
    private func receive(_ providers: [NSItemProvider]) {
        chat.importing = true
        Task {
            defer { chat.importing = false }
            do {
                var items: [Attachment] = []
                for provider in providers {
                    let image = provider.hasItemConformingToTypeIdentifier(UTType.image.identifier)
                    if !image, provider.suggestedName == nil, provider.canLoadObject(ofClass: String.self) {
                        let text = await withCheckedContinuation { done in
                            _ = provider.loadObject(ofClass: String.self) { value, _ in done.resume(returning: value ?? "") }
                        }
                        if text.hasPrefix(WorkspaceEntry.reference) {
                            let path = String(text.dropFirst(WorkspaceEntry.reference.count))
                            if !(chat.attachments + items).contains(where: { $0.path == path }) {
                                items.append(Attachment(reference: path))
                            }
                        } else {
                            chat.draft += text
                        }
                        continue
                    }
                    let type = image ? UTType.image.identifier
                                     : provider.registeredTypeIdentifiers.first ?? UTType.data.identifier
                    let copy: URL = try await withCheckedThrowingContinuation { done in
                        _ = provider.loadFileRepresentation(forTypeIdentifier: type) { url, error in
                            guard let url else {
                                done.resume(throwing: error ?? CloudError("无法读取拖入的内容。"))
                                return
                            }
                            // The provided file disappears when this callback returns.
                            let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
                            let target = folder.appending(path: url.lastPathComponent)
                            do {
                                try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
                                try FileManager.default.copyItem(at: url, to: target)
                                done.resume(returning: target)
                            } catch {
                                done.resume(throwing: error)
                            }
                        }
                    }
                    defer { try? FileManager.default.removeItem(at: copy.deletingLastPathComponent()) }
                    items.append(try await Attachment.read(copy))
                    try Attachment.validate(chat.attachments + items)
                }
                guard selected?.supportsImages != false || !items.contains(where: \.isImage) else {
                    throw CloudError("请切换到支持图片的模型后再添加。")
                }
                try chat.add(items)
            } catch {
                dropProblem = error.localizedDescription
            }
        }
    }

    private func showDetail() {
        history = false
        compactColumn = .detail
    }

    private func open(_ row: Conversation?) {
        guard !chat.busy, !chat.importing else { return }
        if let row, row.id == chat.id {
            showDetail()
            chat.refresh()
            return
        }
        history = false
        if chat.needsSwitchConfirmation {
            destination = row
            confirmSwitch = true
        } else {
            switchTo(row)
        }
    }

    private func switchTo(_ row: Conversation?, workspace: String? = nil, preserveDraft: Bool = true) {
        focused = false
        options = false
        showDetail()
        desk.chat = chat.switching(to: row, workspace: workspace, drafts: &desk.drafts, preserveDraft: preserveDraft)
    }

    private func startInWorkspace(_ path: String, discard: Bool) {
        guard !chat.busy, !chat.importing else { return }
        options = false
        if chat.id == nil {
            chat.workspace = path
        } else if chat.workspace != path {
            switchTo(nil, workspace: path, preserveDraft: !discard)
        }
    }

    private var modelMenu: some View {
        Button { choosingModel = true } label: {
            VStack(spacing: 1) {
                HStack(spacing: 5) {
                    Text(selected?.label ?? (chat.modelId == "default" ? "Cloud Harness" : chat.modelId))
                        .font(.headline)
                    Image(systemName: "chevron.down").font(.caption2.bold()).foregroundStyle(.secondary)
                        .fixedSize()
                }
                HStack(spacing: 6) {
                    if library.list.hosts.count > 1, let current = library.host(window.host) {
                        Text(current.label)
                    }
                    if let selected, !selected.efforts.isEmpty && chat.effort != .standard {
                        Text("思考 · \(selected.effortLabel(chat.effort))")
                            .layoutPriority(1)
                    }
                }
                .font(.caption.weight(.medium)).foregroundStyle(.secondary)
            }
            .lineLimit(1)
            .truncationMode(.middle)
            .minimumScaleFactor(0.85)
            .frame(minWidth: 0, maxWidth: .infinity, minHeight: 44)
            .contentShape(Rectangle())
        }
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
        .accessibilityHint("选择模型和思考强度")
        .disabled(!chat.ready || chat.busy)
    }

    private var selected: Model? { catalog.selected(for: chat) }
}

struct Timeline: View {
    let chat: Chat
    @FocusState.Binding var focused: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.scenePhase) private var phase
    @State private var following = true
    @State private var bottomVisible = true
    @State private var contentTop: CGFloat?

    private var hasConversation: Bool {
        !chat.transcript.messages.isEmpty || chat.root != nil || !chat.feed.isEmpty
    }

    private var streamKey: String {
        guard !chat.bot, chat.ready, let run = chat.root, !run.waiting, phase != .background else { return "" }
        return "\(run.id)-\(chat.revision)"
    }

    var body: some View {
        GeometryReader { bounds in
            ScrollViewReader { proxy in
                ScrollView {
                    if !hasConversation {
                        Group {
                            if let error = chat.error {
                                RetryNotice(message: error, retry: chat.refresh).padding(24)
                            } else if chat.ready && !chat.busy {
                                if chat.bot {
                                    VStack(spacing: 12) {
                                        HarnessMark(size: 48)
                                        Text("今天聊点什么？").font(.title2.weight(.medium))
                                    }
                                } else if bounds.size.height > 210 {
                                    let hasDraft = !chat.draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                                    ConversationStart(compact: focused || hasDraft || chat.importing ||
                                                      !chat.attachments.isEmpty || chat.skill != nil)
                                }
                            } else {
                                CloudLoading(title: chat.busy ? "正在处理…" : "正在同步对话…")
                            }
                        }
                        .frame(maxWidth: .infinity, minHeight: max(0, bounds.size.height - 26))
                    }
                    LazyVStack(alignment: .leading, spacing: 22) {
                        if chat.bot {
                            ForEach(chat.transcript.botRows(runs: chat.runs, feed: chat.feed)) { row in
                                switch row.content {
                                case .message(let message):
                                    if !coveredByApproval(message) { MessageRow(message: message, chat: chat) }
                                case .post(let post):
                                    BotPostRow(post: post, chat: chat)
                                }
                            }
                        } else {
                            developmentRows
                        }
                        if let run = chat.pending {
                            if run.waiting && (!chat.bot || run.waitReason != "CHILD") {
                                WaitingView(run: run, chat: chat)
                            } else if chat.bot && chat.live.isEmpty {
                                if !chat.feed.contains(where: { $0.runId == run.id }) {
                                    ThinkingStatus().id(run.id)
                                }
                            } else if chat.live.isEmpty {
                                HStack(spacing: 10) {
                                    CloudWave(active: true).frame(width: 36, height: 30)
                                    Text("正在处理…").font(.subheadline).foregroundStyle(.secondary)
                                }
                            } else {
                                Reply(text: chat.live)
                            }
                        }
                        Color.clear.frame(height: 1).id("bottom")
                    }
                    .frame(maxWidth: 760)
                    .frame(maxWidth: .infinity)
                    .padding(.horizontal, 20)
                    .padding(.top, 18)
                    .onGeometryChange(for: CGRect.self) { geometry in
                        geometry.frame(in: .named("timeline"))
                    } action: { current in
                        bottomVisible = current.maxY <= bounds.size.height + 140
                        if bottomVisible {
                            following = true
                        } else if let contentTop, current.minY > contentTop + 1 {
                            following = false
                        }
                        contentTop = current.minY
                    }
                }
                .coordinateSpace(name: "timeline")
                .scrollDismissesKeyboard(.interactively)
                .onTapGesture {
                    if focused { focused = false }
                }
                .refreshable { chat.refresh(); chat.refreshFeed() }
                .simultaneousGesture(DragGesture().onChanged { value in
                    if value.translation.height > 8 { following = false }
                })
                .overlay(alignment: .bottomTrailing) {
                    if !bottomVisible && !following && (chat.pending?.waitReason == "APPROVAL" || chat.answering) {
                        Button {
                            following = true
                            withAnimation(reduceMotion ? nil : .snappy) { proxy.scrollTo("bottom", anchor: .bottom) }
                        } label: {
                            Label(chat.answering ? "查看问题" : "待审批",
                                  systemImage: "arrow.down")
                                .font(.footnote.weight(.medium))
                                .padding(.horizontal, 12)
                                .padding(.vertical, 8)
                        }
                        .foregroundStyle(Color.cloudPaper)
                        .background(Color.cloudBlue, in: Capsule())
                        .shadow(color: .black.opacity(0.18), radius: 6, y: 2)
                        .padding(.trailing, 16)
                        .padding(.bottom, 10)
                    } else if hasConversation && !following && !bottomVisible {
                        Button {
                            following = true
                            withAnimation(reduceMotion ? nil : .snappy) { proxy.scrollTo("bottom", anchor: .bottom) }
                        } label: {
                            Image(systemName: "arrow.down")
                                .font(.subheadline.weight(.semibold))
                                .foregroundStyle(.primary)
                                .frame(width: 36, height: 36).contentShape(Circle())
                        }
                        .accessibilityLabel("回到底部")
                        .background(.regularMaterial, in: Circle())
                        .overlay { Circle().strokeBorder(Color.primary.opacity(0.12)) }
                        .shadow(color: .black.opacity(0.12), radius: 4, y: 2)
                        .padding(.trailing, 16)
                        .padding(.bottom, 10)
                    }
                }
                .onAppear {
                    if hasConversation && following { proxy.scrollTo("bottom", anchor: .bottom) }
                }
                .onChange(of: chat.transcript.cursor) { _, _ in
                    if following && hasConversation { proxy.scrollTo("bottom", anchor: .bottom) }
                }
                .onChange(of: chat.feed) { _, _ in
                    if following && hasConversation { proxy.scrollTo("bottom", anchor: .bottom) }
                }
                .onChange(of: chat.live.count) { _, _ in
                    if following { proxy.scrollTo("bottom", anchor: .bottom) }
                }
                .onChange(of: chat.busy) { _, busy in
                    if busy { following = true }
                }
                .onChange(of: bounds.size) { _, _ in
                    if following && hasConversation { proxy.scrollTo("bottom", anchor: .bottom) }
                }
            }
        }
        .task(id: phase == .background ? -1 : chat.revision) {
            if phase != .background { await chat.observe() }
        }
        .task(id: phase == .background ? -1 : chat.feedRevision) {
            if phase != .background { await chat.observeFeed() }
        }
        .task(id: streamKey) {
            if !streamKey.isEmpty { await chat.listen() }
        }
    }

    @ViewBuilder private var developmentRows: some View {
        let intermediate = chat.transcript.intermediateReplyIDs(runs: chat.runs)
        ForEach(chat.transcript.displayMessages(runs: chat.runs)) { message in
            if intermediate.contains(message.id) {
                DisclosureGroup("查看过程回复") {
                    MessageRow(message: message, chat: chat)
                }
                .font(.subheadline)
            } else if !coveredByApproval(message) {
                MessageRow(message: message, chat: chat)
            }
        }
        if chat.root == nil, let run = chat.runs.last(where: { $0.parentId == nil }),
           run.planMode == true, run.status == "COMPLETED" {
            Button("批准并实施计划", systemImage: "checkmark.circle") {
                Task { await chat.implement(run) }
            }
            .buttonStyle(.borderedProminent)
            .tint(.primary)
            .foregroundStyle(Color.cloudPaper)
            .controlSize(.large)
            .disabled(chat.busy || !chat.ready)
        }
    }

    private func coveredByApproval(_ message: Message) -> Bool {
        guard message.kind == "approval_requested", let run = chat.pending,
              run.pendingInvocation != nil, message.runId == run.id else { return false }
        return chat.transcript.messages.last { $0.runId == run.id && $0.kind == "approval_requested" }?.id == message.id
    }
}

struct Composer: View {
    @Bindable var chat: Chat
    @Binding var options: Bool
    let supportsImages: Bool
    @FocusState.Binding var focused: Bool
    @Environment(\.verticalSizeClass) private var verticalSize
    private var phone: Bool { UIDevice.current.userInterfaceIdiom == .phone }
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var showingError = false
    @State private var editingApproval = false

    private var locked: Bool { chat.root != nil && !chat.answering && chat.steerable == nil }
    private var stopping: Bool {
        chat.root != nil && !chat.answering && (locked || chat.draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
    }
    private var taskStatus: String {
        switch chat.pending?.waitReason {
        case "APPROVAL": "等待审批"
        case "CHILD": "等待子任务"
        case "BUDGET": "预算已用尽"
        default: chat.pending?.waiting == true ? "任务已暂停" : "任务进行中"
        }
    }
    private var blockedImage: Bool {
        chat.root == nil && !supportsImages && chat.attachments.contains(where: \.isImage)
    }

    var body: some View {
        VStack(spacing: 8) {
            if let error = chat.error, chat.root != nil || !chat.transcript.messages.isEmpty || !chat.feed.isEmpty {
                HStack(spacing: 8) {
                    Button { showingError = true } label: {
                        Label(error, systemImage: "exclamationmark.circle")
                            .lineLimit(2).multilineTextAlignment(.leading)
                            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                    }
                    .accessibilityHint("查看完整错误信息")
                    Button("重试", action: chat.refresh)
                        .fixedSize().frame(minWidth: 44, minHeight: 44)
                        .accessibilityHint("同步会话，不会重新发送消息")
                }
                .font(.footnote)
                .padding(.leading, 12)
                .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 16))
                .alert("操作未完成", isPresented: $showingError) {
                    Button("重试", action: chat.refresh)
                    Button("关闭", role: .cancel) {}
                } message: { Text(error) }
            }
            FollowUpStrip(chat: chat)
            if let error = chat.feedError {
                RetryNotice(message: error, retry: chat.refreshFeed)
            }
            if !chat.bot { GoalBar(chat: chat) }
            if chat.root == nil {
                if !chat.bot && (chat.approval != .ask || chat.preferences?.workMode == "plan") {
                    HStack {
                        if chat.preferences?.workMode == "plan" {
                            Label("计划模式", systemImage: "list.bullet.clipboard")
                        }
                        if chat.approval != .ask {
                            Button {
                                focused = false
                                editingApproval = true
                            } label: {
                                Label(chat.approval.label, systemImage: chat.approval.icon)
                                    .padding(.horizontal, 12).padding(.vertical, 6)
                                    .background(Color.cloudSurface, in: Capsule())
                                    .frame(minHeight: 44)
                            }
                            .buttonStyle(CloudPress())
                            .disabled(chat.busy || chat.importing || !chat.ready)
                            .accessibilityHint("更改审批模式")
                            .sheet(isPresented: $editingApproval) {
                                NavigationStack {
                                    ApprovalPicker(chat: chat) { editingApproval = false }
                                }
                            }
                        }
                    }
                    .font(.footnote.weight(.medium))
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                if !chat.attachments.isEmpty || chat.skill != nil || chat.plan {
                    DraftStrip(chat: chat)
                }
                if let progress = chat.uploadProgress {
                    ProgressView("正在上传 · \(progress.formatted(.percent))", value: progress)
                        .font(.footnote.monospacedDigit()).tint(.cloudBlue)
                        .animation(reduceMotion ? nil : .linear(duration: 0.15), value: progress)
                } else if chat.importing {
                    ProgressView("正在读取附件…").font(.footnote)
                } else if blockedImage {
                    Text("请切换到支持图片的模型，或移除图片。").font(.footnote)
                } else if chat.attachments.contains(where: { !$0.isImage && $0.data != nil }) {
                    Text("发送时保存到云端 Uploads")
                        .font(.footnote).foregroundStyle(.secondary)
                }
            }
            let empty = (chat.answering ? chat.answer : chat.draft).trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            let compact = verticalSize == .compact || locked ||
                (empty && !focused && !typeSize.isAccessibilitySize && chat.attachments.isEmpty && chat.skill == nil)
            let inline = chat.bot || compact || (phone && chat.root == nil && !typeSize.isAccessibilitySize)
            let layout = inline ? AnyLayout(HStackLayout(alignment: .bottom, spacing: 2)) : AnyLayout(VStackLayout(spacing: 4))
            HStack(alignment: .bottom, spacing: 2) {
                if chat.root == nil {
                    AttachmentMenu(chat: chat, supportsImages: supportsImages, openWorkspace: phone && !chat.bot ? {
                        focused = false
                        options = true
                    } : nil, focusDraft: { focused = true })
                } else if chat.answering || !stopping {
                    Button {
                        Task { await chat.stop() }
                    } label: {
                        Image(systemName: "stop.circle").font(.title2)
                            .frame(width: 44, height: 44).contentShape(Rectangle())
                    }
                    .buttonStyle(CloudPress())
                    .keyboardShortcut(".")
                    .accessibilityLabel("停止任务")
                    .disabled(chat.busy)
                }
                layout {
                    if locked {
                        Text(taskStatus).font(.callout.weight(.medium))
                            .padding(.leading, 12)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    } else {
                        let hint = chat.answering ? "输入回答" : chat.root == nil ? "发送消息" : "补充说明"
                        TextField(hint, text: chat.answering ? $chat.answer : $chat.draft,
                                  prompt: Text(hint).foregroundColor(.cloudHint), axis: .vertical)
                            .focused($focused)
                            .font(.body)
                            .tint(.cloudBlue)
                            .autocorrectionDisabled()
                            .textInputAutocapitalization(.never)
                            .lineLimit(1...(typeSize.isAccessibilitySize || compact ? 2 : 5))
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.horizontal, 6)
                            .padding(.top, inline ? 0 : 9)
                            .padding(.bottom, inline ? 0 : 5)
                            .frame(maxWidth: .infinity, minHeight: 44)
                            .contentShape(Rectangle())
                            .onTapGesture { focused = true }
                            .disabled(chat.busy || !chat.ready)
                    }
                    HStack(spacing: 2) {
                        if !chat.bot && (!phone || chat.root != nil) {
                            Button { focused = false; options.toggle() } label: {
                                HStack(spacing: 6) {
                                    Image(systemName: "folder")
                                    if !compact && !typeSize.isAccessibilitySize {
                                        Text(chat.workspaceLabel).font(.subheadline.weight(.medium))
                                            .lineLimit(1).truncationMode(.middle)
                                    }
                                }
                                .foregroundStyle(.secondary)
                                .padding(.horizontal, 6)
                                .frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
                            }
                            .keyboardShortcut("o")
                            .accessibilityLabel("云端工作区与文件")
                            .accessibilityValue(chat.workspaceLabel)
                            .buttonStyle(CloudPress())
                            .disabled(chat.busy || chat.importing)
                        }
                        if !inline { Spacer(minLength: 0) }
                        submitButton
                    }
                    .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                }
            }
            .padding(7)
            .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 29))
            .overlay {
                RoundedRectangle(cornerRadius: 29)
                    .strokeBorder(Color.primary.opacity(focused ? 0.28 : 0.12))
            }
            .animation(reduceMotion ? nil : .smooth(duration: 0.23), value: inline)
            .animation(reduceMotion ? nil : .smooth(duration: 0.26), value: locked)
        }
        .frame(maxWidth: 760)
        .frame(maxWidth: .infinity)
        .padding(.horizontal, 14)
        .padding(.vertical, 6)
        .background(Color.cloudPaper)
        .animation(reduceMotion ? nil : .snappy(duration: 0.24), value: chat.attachments.count)
        .animation(reduceMotion ? nil : .snappy(duration: 0.24), value: chat.plan)
        .animation(reduceMotion ? nil : .snappy(duration: 0.24), value: chat.followUps.filter(\.open).count)
    }

    private var submitButton: some View {
        let disabled = stopping ? chat.busy : !chat.canSend || blockedImage
        return Button {
            focused = false
            if stopping {
                Task { await chat.stop() }
            } else {
                Task { await chat.submit() }
            }
        } label: {
            Group {
                if chat.busy {
                    ProgressView().tint(.secondary)
                } else {
                    Image(systemName: stopping ? "stop.fill" : "arrow.up")
                        .font(.title3.bold())
                        .contentTransition(reduceMotion ? .identity : .symbolEffect(.replace))
                }
            }
            .foregroundStyle(disabled ? Color.secondary : .cloudPaper)
            .frame(width: 40, height: 40)
            .background(disabled ? Color.primary.opacity(0.08) : .primary, in: Circle())
            .frame(width: 44, height: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(CloudPress())
        .contextMenu {
            if chat.steerable != nil && !stopping {
                Button("立即插话", systemImage: "arrow.turn.down.right") { Task { await chat.follow("steer") } }
                Button("排到下一轮", systemImage: "clock") { Task { await chat.follow("next") } }
            }
        }
        .keyboardShortcut(stopping ? "." : .return, modifiers: .command)
        .accessibilityLabel(chat.busy ? "正在处理" : stopping ? "停止运行" : (chat.answering ? "发送回答" : "发送"))
        .disabled(disabled)
        .animation(reduceMotion ? nil : .snappy(duration: 0.22), value: stopping)
    }
}

struct WorkspaceSheet: View {
    let chat: Chat
    var embedded = false
    var startInWorkspace: ((String, Bool) -> Void)? = nil
    let close: () -> Void
    @State private var roots: Workspaces?
    @State private var failure: String?
    @State private var files = false
    @State private var size = PresentationDetent.large
    @State private var action = SettingsAction()
    @State private var creating = false
    @State private var newName = ""
    @State private var newParent = ""
    @State private var createdPath: String?
    @State private var proposedPath: String?
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var reload = 0

    private struct CreateBody: Encodable {
        let parent: String
        let name: String
    }

    private var parentCandidates: [String] {
        guard let roots else { return [] }
        let raw = (roots.roots ?? []).map(\.path) + [roots.default]
        var seen: Set<String> = []
        return raw.filter { !$0.isEmpty && seen.insert($0).inserted }
    }

    private func selectWorkspace(_ path: String) {
        if path == (chat.workspace ?? roots?.default) {
            close()
        } else if chat.id != nil && chat.needsSwitchConfirmation {
            proposedPath = path
        } else if let startInWorkspace {
            startInWorkspace(path, false)
        } else if chat.id == nil {
            chat.workspace = path
        }
    }

    var body: some View {
        NavigationStack {
            List {
                if chat.id != nil {
                    Section("当前会话工作区") {
                        Label(chat.projectWorkspace == nil ? (chat.workspace ?? "默认工作区") : chat.workspaceLabel,
                              systemImage: chat.projectWorkspace == nil ? "folder" : "arrow.triangle.branch")
                            .foregroundStyle(Color.primary, Color.secondary).textSelection(.enabled)
                    }
                }
                Section(chat.id == nil ? "选择工作区" : "切换工作区（新对话）") {
                    if let roots {
                        ForEach(roots.paths, id: \.self) { path in
                            Button { selectWorkspace(path) } label: {
                                HStack {
                                    VStack(alignment: .leading, spacing: 3) {
                                        HStack {
                                            Text(URL(fileURLWithPath: path).lastPathComponent).fontWeight(.medium)
                                            if path == roots.default {
                                                Text("默认").font(.caption.weight(.medium)).foregroundStyle(.secondary)
                                                    .fixedSize()
                                            }
                                        }
                                        Text(path).font(.footnote).foregroundStyle(.secondary)
                                    }
                                    .multilineTextAlignment(.leading)
                                    Spacer()
                                    if path == (chat.workspace ?? roots.default) {
                                        Image(systemName: "checkmark").font(.subheadline.weight(.semibold))
                                    }
                                }
                                .frame(minHeight: 44)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .disabled(chat.busy || chat.importing)
                            .accessibilityAddTraits(path == (chat.workspace ?? roots.default) ? .isSelected : [])
                        }
                    } else if let failure {
                        RetryNotice(message: failure) { reload += 1 }
                    } else {
                        CloudLoading(title: "正在读取工作区…")
                    }
                }
                Section {
                    Button {
                        action.run {
                            try await chat.bindWorkspace()
                            size = .large
                            files = true
                        }
                    } label: {
                        Label(chat.id == nil ? "新建会话并浏览文件" : "浏览文件", systemImage: "folder")
                            .frame(minHeight: 38)
                            .foregroundStyle(Color.primary, Color.secondary)
                    }
                    Button {
                        if newParent.isEmpty {
                            newParent = parentCandidates.min(by: { $0.count < $1.count }) ?? roots?.default ?? ""
                        }
                        newName = ""
                        creating = true
                    } label: {
                        Label("新建工作区", systemImage: "folder.badge.plus")
                            .frame(minHeight: 38)
                            .foregroundStyle(Color.primary, Color.secondary)
                    }
                    .disabled(roots == nil || chat.busy || chat.importing)
                    if let latest = chat.runs.last(where: { $0.parentId == nil }) {
                        NavigationLink {
                            RunChanges(api: chat.api, run: latest)
                                .onAppear { size = .large }
                        } label: {
                            Label("最近一轮变更", systemImage: "doc.badge.clock")
                                .foregroundStyle(Color.primary, Color.secondary).frame(minHeight: 38)
                        }
                    }
                }
            }
            .sensoryFeedback(.selection, trigger: chat.workspace)
            .navigationDestination(isPresented: $files) {
                FileBrowser(chat: chat, path: "", close: close)
            }
            .navigationTitle("云端工作区")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { if !embedded { Button("完成", action: close) } }
            .task(id: reload) {
                failure = nil
                do {
                    let loaded: Workspaces = try await chat.api.get("workspace-roots")
                    roots = loaded
                    if newParent.isEmpty {
                        newParent = parentCandidates.min(by: { $0.count < $1.count }) ?? loaded.default
                    }
                } catch {
                    failure = error.localizedDescription
                }
            }
            .alert("放弃未发送的内容？", isPresented: Binding(
                get: { proposedPath != nil }, set: { if !$0 { proposedPath = nil } }
            ), presenting: proposedPath) { path in
                Button("保留草稿", role: .cancel) { close() }
                Button("放弃并切换", role: .destructive) { startInWorkspace?(path, true) }
            }
            .sheet(isPresented: $creating, onDismiss: {
                guard let path = createdPath else { return }
                createdPath = nil
                selectWorkspace(path)
            }) {
                NavigationStack {
                    Form {
                        if parentCandidates.count > 1 {
                            Section {
                                CloudMenu(title: "位置", options: parentCandidates.map { ($0, URL(fileURLWithPath: $0).lastPathComponent) },
                                          selection: $newParent, detail: { $0 })
                            } header: {
                                Text("父目录")
                            } footer: {
                                if !newParent.isEmpty {
                                    let preview = newName.trimmingCharacters(in: .whitespacesAndNewlines)
                                    Text(verbatim: preview.isEmpty ? newParent : (newParent as NSString).appendingPathComponent(preview))
                                        .font(.footnote.monospaced())
                                }
                            }
                        } else if !newParent.isEmpty {
                            Section("位置") {
                                Text(newParent).font(.footnote).foregroundStyle(.secondary)
                            }
                        }
                        Section("工作区名称") {
                            TextField("例如 my-project", text: $newName)
                                .autocorrectionDisabled()
                                .textInputAutocapitalization(.never)
                        }
                    }
                    .navigationTitle("新建工作区")
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button("取消") { creating = false }
                        }
                        ToolbarItem(placement: .confirmationAction) {
                            Button("创建") {
                                let name = newName.trimmingCharacters(in: .whitespacesAndNewlines)
                                let parent = newParent.isEmpty ? (roots?.default ?? "") : newParent
                                guard !name.isEmpty else { return }
                                action.run {
                                    let created: Workspaces.Root = try await chat.api.post(
                                        "workspace-dirs",
                                        body: CreateBody(parent: parent, name: name)
                                    )
                                    createdPath = created.path
                                    creating = false
                                    reload += 1
                                }
                            }
                            .disabled(newName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || action.busy)
                        }
                    }
                }
                .presentationDetents(typeSize.isAccessibilitySize ? [.large] : [.medium, .large])
                .presentationDragIndicator(.visible)
            }
        }
        .presentationDetents(typeSize.isAccessibilitySize ? [.large] : [.medium, .large], selection: $size)
        .presentationDragIndicator(.visible)
        .onAppear { if typeSize.isAccessibilitySize { size = .large } }
        .settingsAction(action)
    }
}

/// A panel that follows the finger in from the leading edge and settles by where the swipe was heading.
private struct Drawer<Content: View, Panel: View>: View {
    @Binding var open: Bool
    let enabled: Bool
    @ViewBuilder let content: Content
    @ViewBuilder let panel: Panel
    @GestureState private var drag: CGFloat = 0
    @State private var settling = false
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var motion: Animation { reduceMotion ? .easeOut(duration: 0.16) : .interpolatingSpring(duration: 0.34, bounce: 0) }

    var body: some View {
        GeometryReader { geometry in
            let width = min(360, geometry.size.width * 0.86)
            let offset = min(0, max(-width, (open ? 0 : -width) + drag))
            let progress = 1 + offset / width
            let pan = DragGesture(minimumDistance: 10)
                .updating($drag) { value, state, _ in state = value.translation.width }
                .onEnded { value in
                    let end = value.predictedEndTranslation.width
                    settling = true
                    withAnimation(motion) { open = open ? end > -width / 2 : end > width / 2 } completion: {
                        settling = false
                    }
                }
            ZStack(alignment: .leading) {
                content
                    .allowsHitTesting(!open)
                    .accessibilityHidden(open)
                Color.cloudPaper.opacity(progress)
                    .ignoresSafeArea().allowsHitTesting(false)
                Color.black.opacity(0.3 * progress)
                    .ignoresSafeArea()
                    .onTapGesture { withAnimation(motion) { open = false } }
                    .gesture(pan)
                    .allowsHitTesting(open)
                    .accessibilityHidden(true)
                if !open && enabled {
                    Color.clear
                        .frame(width: 18)
                        .padding(.top, 60)
                        .padding(.bottom, 84)
                        .contentShape(Rectangle())
                        .gesture(pan)
                        .accessibilityHidden(true)
                }
                if progress > 0 || settling {
                    let shape = UnevenRoundedRectangle(bottomTrailingRadius: 28, topTrailingRadius: 28)
                    panel
                        .frame(width: width)
                        .background(Color.cloudPaper)
                        .clipShape(shape)
                        .overlay {
                            if scheme == .dark {
                                shape.strokeBorder(Color.white.opacity(0.28)).allowsHitTesting(false)
                            }
                        }
                        .shadow(color: .black.opacity(0.12 * progress), radius: 24, x: 8)
                        .ignoresSafeArea(edges: .vertical)
                        .offset(x: offset)
                        .accessibilityAction(.escape) { open = false }
                        .accessibilityAddTraits(.isModal)
                }
            }
            .animation(motion, value: open)
        }
    }
}
