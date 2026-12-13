import SwiftUI

struct ChatScreen: View {
    let api: CloudAPI
    let disconnect: () -> Void
    @State private var chat: Chat
    @State private var history = false
    @State private var options = false
    @State private var settings = false
    @State private var choosingModel = false
    @State private var models: [Model] = []
    @State private var catalogFailure: String?
    @State private var confirmSwitch = false
    @State private var destination: Conversation?
    @State private var drafts: [String: String] = [:]
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.scenePhase) private var phase

    init(api: CloudAPI, disconnect: @escaping () -> Void) {
        self.api = api
        self.disconnect = disconnect
        _chat = State(initialValue: Chat(api: api))
    }

    var body: some View {
        NavigationStack {
            Timeline(chat: chat)
                .id(ObjectIdentifier(chat))
                .safeAreaInset(edge: .bottom) {
                    Composer(chat: chat, options: $options, supportsImages: selected?.supportsImages != false)
                        .id(ObjectIdentifier(chat))
                }
                .navigationBarTitleDisplayMode(.inline)
                .toolbarBackground(.visible, for: .navigationBar)
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        Button("历史对话", systemImage: "sidebar.left") { history = true }
                            .disabled(chat.busy || chat.importing)
                    }
                    ToolbarItem(placement: .principal) { modelMenu }
                    ToolbarItemGroup(placement: .topBarTrailing) {
                        Button("设置", systemImage: "gearshape") { settings = true }
                            .disabled(chat.busy || chat.importing)
                        Button("新对话", systemImage: "square.and.pencil") {
                            open(nil)
                        }
                        .disabled(chat.busy || chat.importing)
                    }
                }
                .sheet(isPresented: $history) {
                    History(api: api, current: chat.id, select: open) { id in
                        drafts[id] = nil
                        if chat.id == id { chat = Chat(api: api) }
                    }
                }
                .confirmationDialog("放弃未发送的内容？", isPresented: $confirmSwitch, titleVisibility: .visible) {
                    Button("放弃并切换", role: .destructive) { switchTo(destination) }
                    Button("保留草稿", role: .cancel) {}
                }
                .sheet(isPresented: $options) {
                    WorkspaceSheet(chat: chat)
                }
                .sheet(isPresented: $settings, onDismiss: {
                    Task { await loadModels() }
                }) {
                    CloudSettings(api: api, disconnect: disconnect)
                }
                .sheet(isPresented: $choosingModel) {
                    ModelChooser(chat: chat, models: models, selected: selected, failure: catalogFailure,
                                 refresh: loadModels)
                        .presentationDetents(typeSize.isAccessibilitySize || models.count > 6 ? [.large] : [.medium, .large])
                        .presentationDragIndicator(.visible)
                }
                .task { await loadModels() }
        }
        .environment(\.locale, Locale(identifier: "zh-Hans"))
        .onChange(of: phase) { _, next in
            if next == .active { chat.refresh() }
        }
    }

    private func open(_ row: Conversation?) {
        if let row, row.id == chat.id { chat.refresh(); return }
        if !chat.answer.isEmpty || !chat.attachments.isEmpty || chat.skill != nil || chat.plan
            || (chat.id == nil && !chat.draft.isEmpty) {
            destination = row
            confirmSwitch = true
        } else {
            if let id = chat.id, !chat.draft.isEmpty { drafts[id] = chat.draft }
            switchTo(row)
        }
    }

    private func switchTo(_ row: Conversation?) {
        let next = Chat(api: api, conversation: row)
        if let row { next.draft = drafts.removeValue(forKey: row.id) ?? "" }
        chat = next
    }

    private var modelMenu: some View {
        Button { choosingModel = true } label: {
            VStack(spacing: 1) {
                HStack(spacing: 5) {
                    Text(selected?.label ?? (chat.modelId == "default" ? "Cloud Harness" : chat.modelId))
                        .font(.headline)
                    Image(systemName: "chevron.down").font(.caption2.bold()).foregroundStyle(.secondary)
                }
                if let selected, !selected.efforts.isEmpty {
                    Text("思考 · \(selected.effortLabel(chat.effort))")
                        .font(.caption.weight(.medium)).foregroundStyle(.secondary)
                }
            }
            .lineLimit(1)
            .truncationMode(.middle)
            .minimumScaleFactor(0.85)
            .frame(minHeight: 44)
            .contentShape(Rectangle())
        }
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
        .accessibilityHint("选择模型和思考强度")
        .disabled(!chat.ready || chat.busy)
    }

    private var selected: Model? {
        models.first { $0.id == chat.modelId || $0.legacyId == chat.modelId }
            ?? (chat.modelId == "default" || chat.modelId.isEmpty ? models.first : nil)
    }

    private func loadModels() async {
        do {
            let catalog: [Model] = try await api.get("models")
            models = catalog.filter { $0.category != "other" }
            catalogFailure = nil
        } catch {
            catalogFailure = error.localizedDescription
        }
    }
}

private struct Timeline: View {
    let chat: Chat
    @Environment(\.scenePhase) private var phase
    @State private var following = true
    @State private var bottomVisible = true
    @State private var contentTop: CGFloat?

    private var streamKey: String {
        guard chat.ready, let run = chat.root, !run.waiting, phase != .background else { return "" }
        return "\(run.id)-\(chat.revision)"
    }

    var body: some View {
        GeometryReader { bounds in
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 22) {
                        ForEach(chat.transcript.displayMessages(runs: chat.runs)) { message in
                            if !coveredByApproval(message) {
                                MessageRow(message: message, chat: chat)
                            }
                        }
                        if chat.root == nil, let run = chat.runs.last(where: { $0.parentId == nil }),
                           run.planMode == true, run.status == "COMPLETED" {
                            Button("批准并实施计划", systemImage: "checkmark.circle") {
                                Task { await chat.implement(run) }
                            }
                            .buttonStyle(.borderedProminent)
                            .controlSize(.large)
                            .disabled(chat.busy || !chat.ready)
                        }
                        if let run = chat.pending {
                            if run.waiting {
                                WaitingView(run: run, chat: chat)
                            } else if chat.live.isEmpty {
                                ProgressView("正在处理…").font(.subheadline).foregroundStyle(.secondary)
                            } else {
                                Reply(text: chat.live)
                            }
                        }
                        Color.clear.frame(height: 1).id("bottom")
                    }
                    .padding(.horizontal, 20)
                    .padding(.top, 18)
                    .onGeometryChange(for: CGRect.self) { geometry in
                        geometry.frame(in: .named("timeline"))
                    } action: { current in
                        bottomVisible = current.maxY <= bounds.size.height + 60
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
                .refreshable { chat.refresh() }
                .simultaneousGesture(DragGesture().onChanged { value in
                    if value.translation.height > 8 { following = false }
                })
                .overlay {
                    if chat.transcript.messages.isEmpty && chat.root == nil && chat.error == nil && bounds.size.height > 220 {
                        if chat.ready && !chat.busy {
                            VStack(spacing: 16) {
                                HarnessMark(size: 54)
                                Text("今天想做点什么？").font(.title2.weight(.semibold))
                                    .multilineTextAlignment(.center)
                                    .padding(.horizontal, 20)
                            }
                            .allowsHitTesting(false)
                        } else {
                            ProgressView()
                        }
                    }
                }
                .overlay(alignment: .bottom) {
                    if !bottomVisible && chat.pending?.waitReason == "APPROVAL" {
                        Button("查看待审批请求", systemImage: "hand.raised") {
                            following = true
                            proxy.scrollTo("bottom", anchor: .bottom)
                        }
                        .controlSize(.large).buttonStyle(.borderedProminent)
                        .padding(.bottom, 8)
                    } else if !following && !bottomVisible {
                        Button {
                            following = true
                            proxy.scrollTo("bottom", anchor: .bottom)
                        } label: {
                            Image(systemName: "arrow.down")
                                .frame(width: 44, height: 44).contentShape(Circle())
                        }
                        .accessibilityLabel("回到底部")
                        .background(.regularMaterial, in: Circle())
                        .padding(.bottom)
                    }
                }
                .onChange(of: chat.transcript.cursor) { _, _ in
                    if following { proxy.scrollTo("bottom", anchor: .bottom) }
                }
                .onChange(of: chat.live.count) { _, _ in
                    if following { proxy.scrollTo("bottom", anchor: .bottom) }
                }
                .onChange(of: chat.busy) { _, busy in
                    if busy { following = true }
                }
                .onChange(of: bounds.size.height) { _, _ in
                    if following { proxy.scrollTo("bottom", anchor: .bottom) }
                }
            }
        }
        .task(id: phase == .background ? -1 : chat.revision) {
            if phase != .background { await chat.observe() }
        }
        .task(id: streamKey) {
            if !streamKey.isEmpty { await chat.listen() }
        }
    }

    private func coveredByApproval(_ message: Message) -> Bool {
        guard message.kind == "approval_requested", let run = chat.pending,
              run.pendingInvocation != nil, message.runId == run.id else { return false }
        return chat.transcript.messages.last { $0.runId == run.id && $0.kind == "approval_requested" }?.id == message.id
    }
}

private struct Composer: View {
    @Bindable var chat: Chat
    @Binding var options: Bool
    let supportsImages: Bool
    @FocusState private var focused: Bool
    @Environment(\.dynamicTypeSize) private var typeSize

    private var stopping: Bool { chat.root != nil && !chat.answering }
    private var taskStatus: String {
        chat.pending?.waitReason == "APPROVAL" ? "等待审批" : "任务进行中"
    }
    private var blockedImage: Bool {
        chat.root == nil && !supportsImages && chat.attachments.contains(where: \.isImage)
    }

    var body: some View {
        VStack(spacing: 8) {
            if let error = chat.error {
                HStack {
                    Text(error).font(.footnote)
                    Spacer()
                    Button("刷新") { chat.refresh() }.frame(minWidth: 44, minHeight: 44)
                }
                .padding(.horizontal)
            }
            if let workspace = chat.workspace, chat.id == nil {
                Button { options = true } label: {
                    Label(URL(fileURLWithPath: workspace).lastPathComponent, systemImage: "folder")
                        .font(.subheadline)
                }
            }
            if chat.root == nil {
                if chat.approval != .ask || chat.approvalOverride != nil || chat.preferences?.workMode == "plan" {
                    HStack {
                        if chat.preferences?.workMode == "plan" { Text("计划模式") }
                        Label(chat.approval.label, systemImage: chat.approval.icon)
                    }
                    .font(.footnote).foregroundStyle(.secondary)
                }
                if !chat.attachments.isEmpty || chat.skill != nil || chat.plan {
                    DraftStrip(chat: chat)
                }
                if let progress = chat.uploadProgress {
                    ProgressView("正在上传 · \(progress.formatted(.percent))", value: progress).font(.footnote)
                } else if chat.importing {
                    ProgressView("正在读取附件…").font(.footnote)
                } else if blockedImage {
                    Text("请切换到支持图片的模型，或移除图片。").font(.footnote)
                } else if chat.attachments.contains(where: { !$0.isImage && $0.data != nil }) {
                    Text("发送时保存到云端 Uploads")
                        .font(.footnote).foregroundStyle(.secondary)
                }
            }
            if chat.answering {
                HStack {
                    Label("等待回答", systemImage: "bubble.left")
                        .foregroundStyle(.secondary)
                    Spacer()
                    Button {
                        Task { await chat.stop() }
                    } label: {
                        Label("停止任务", systemImage: "stop.circle")
                            .frame(minHeight: 44)
                    }
                    .disabled(chat.busy)
                }
                .font(.subheadline)
                .padding(.horizontal, 10)
            }
            HStack(alignment: .bottom, spacing: 8) {
                Button { focused = false; options = true } label: {
                    Image(systemName: "folder")
                        .font(.title3)
                        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                        .frame(width: 46, height: 46)
                        .background(Color(uiColor: .secondarySystemBackground), in: Circle())
                        .contentShape(Circle())
                }
                    .accessibilityLabel("云端工作区与文件")
                    .disabled(chat.busy || chat.importing)
                    .padding(.bottom, 3)
                HStack(alignment: .bottom, spacing: 4) {
                    TextField(chat.answering ? "输入回答" : (stopping ? taskStatus : "发送消息"),
                              text: chat.answering ? $chat.answer : $chat.draft, axis: .vertical)
                        .focused($focused)
                        .font(.body)
                        .autocorrectionDisabled()
                        .textInputAutocapitalization(.never)
                        .lineLimit(1...(typeSize.isAccessibilitySize ? 2 : 6))
                        .padding(.leading, 17)
                        .padding(.vertical, 15)
                        .disabled(chat.busy || stopping || !chat.ready)
                    if chat.root == nil {
                        AttachmentMenu(chat: chat, supportsImages: supportsImages)
                    }
                    Button {
                        focused = false
                        if stopping {
                            Task { await chat.stop() }
                        } else {
                            Task { await chat.submit() }
                        }
                    } label: {
                        Image(systemName: stopping ? "stop.fill" : "arrow.up")
                            .font(.body.bold())
                            .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                            .foregroundStyle(Color(uiColor: .systemBackground))
                            .frame(width: 36, height: 36)
                            .background(Color.primary, in: Circle())
                            .opacity(!stopping && (!chat.canSend || blockedImage) ? 0.32 : 1)
                            .frame(width: 48, height: 52)
                            .contentShape(Rectangle())
                    }
                    .accessibilityLabel(stopping ? "停止运行" : (chat.answering ? "发送回答" : "发送"))
                    .disabled(stopping ? chat.busy : !chat.canSend || blockedImage)
                    .padding(.trailing, 2)
                }
                .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 26))
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
        .background(Color(uiColor: .systemBackground))
    }
}

private struct WorkspaceSheet: View {
    let chat: Chat
    @Environment(\.dismiss) private var dismiss
    @State private var roots: Workspaces?
    @State private var failure: String?
    @State private var files = false
    @State private var size = PresentationDetent.medium
    @State private var action = SettingsAction()
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var reload = 0

    var body: some View {
        NavigationStack {
            List {
                Section {
                    Button {
                        action.run {
                            try await chat.bindWorkspace()
                            size = .large
                            files = true
                        }
                    } label: {
                        Label("浏览工作区文件", systemImage: "folder.fill").frame(minHeight: 38)
                    }
                    if let latest = chat.runs.last(where: { $0.parentId == nil }) {
                        NavigationLink {
                            RunChanges(api: chat.api, run: latest)
                                .onAppear { size = .large }
                        } label: {
                            Label("最近一轮变更", systemImage: "doc.badge.clock")
                        }
                    }
                } footer: {
                    if chat.id == nil { Text("浏览文件会在选定工作区创建云端会话。") }
                }
                Section(chat.id == nil ? "选择工作区" : "当前工作区") {
                    if chat.id != nil {
                        Text(chat.workspace ?? "默认工作区").textSelection(.enabled)
                    } else if let roots {
                        ForEach(roots.paths, id: \.self) { path in
                            Button {
                                chat.workspace = path
                                dismiss()
                            } label: {
                                HStack {
                                    Text(path)
                                    Spacer()
                                    if path == (chat.workspace ?? roots.default) { Image(systemName: "checkmark") }
                                }
                                .frame(minHeight: 44)
                            }
                        }
                    } else if let failure {
                        Text(failure)
                        Button("重新加载", systemImage: "arrow.clockwise") { reload += 1 }
                    } else {
                        ProgressView()
                    }
                }
            }
            .navigationDestination(isPresented: $files) {
                FileBrowser(chat: chat, path: "") { dismiss() }
            }
            .navigationTitle("云端工作区")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("完成") { dismiss() } }
            .task(id: reload) {
                guard chat.id == nil else { return }
                failure = nil
                do { roots = try await chat.api.get("workspace-roots") }
                catch { failure = error.localizedDescription }
            }
        }
        .presentationDetents(typeSize.isAccessibilitySize ? [.large] : [.medium, .large], selection: $size)
        .onAppear { if typeSize.isAccessibilitySize { size = .large } }
        .settingsAction(action)
    }
}
