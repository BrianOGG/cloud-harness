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
    @State private var catalogRequest = UUID()
    @State private var confirmSwitch = false
    @State private var destination: Conversation?
    @State private var drafts: [String: String] = [:]
    @FocusState private var focused: Bool
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.scenePhase) private var phase

    init(api: CloudAPI, disconnect: @escaping () -> Void) {
        self.api = api
        self.disconnect = disconnect
        _chat = State(initialValue: Chat(api: api))
    }

    var body: some View {
        NavigationStack {
            Timeline(chat: chat, focused: $focused)
                .id(ObjectIdentifier(chat))
                .safeAreaInset(edge: .bottom) {
                    Composer(chat: chat, options: $options, supportsImages: selected?.supportsImages != false,
                             focused: $focused)
                        .id(ObjectIdentifier(chat))
                }
                .navigationBarTitleDisplayMode(.inline)
                .toolbarBackground(Color.cloudPaper, for: .navigationBar)
                .toolbarBackground(.visible, for: .navigationBar)
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        Button("历史对话", systemImage: "line.3.horizontal") { history = true }
                            .disabled(chat.busy || chat.importing)
                    }
                    ToolbarItem(placement: .principal) { modelMenu }
                    ToolbarItemGroup(placement: .topBarTrailing) {
                        Button("设置", systemImage: "gearshape") { settings = true }
                            .disabled(chat.busy || chat.importing)
                        if chat.id != nil || !chat.draft.isEmpty || !chat.attachments.isEmpty ||
                            chat.skill != nil || chat.plan || chat.workspace != nil || chat.approvalOverride != nil ||
                            chat.modelOverride != nil || chat.effortOverride != nil {
                            Button("新对话", systemImage: "square.and.pencil") {
                                open(nil)
                            }
                            .disabled(chat.busy || chat.importing)
                        }
                    }
                }
                .sheet(isPresented: $history) {
                    History(api: api, current: chat.id, drafts: drafts, select: open) { id in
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
                        .presentationDetents(typeSize >= .xxLarge || models.count > 3 ? [.large] : [.medium, .large])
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
        focused = false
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
                if let selected, !selected.efforts.isEmpty && chat.effort != .standard {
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
        let request = UUID()
        catalogRequest = request
        do {
            let catalog: [Model] = try await api.get("models")
            guard request == catalogRequest, !Task.isCancelled else { return }
            models = catalog.filter { $0.category != "other" }
            catalogFailure = nil
        } catch {
            guard request == catalogRequest, !Task.isCancelled else { return }
            catalogFailure = error.localizedDescription
        }
    }
}

private struct Timeline: View {
    let chat: Chat
    @FocusState.Binding var focused: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.scenePhase) private var phase
    @State private var following = true
    @State private var bottomVisible = true
    @State private var contentTop: CGFloat?

    private var hasConversation: Bool {
        !chat.transcript.messages.isEmpty || chat.root != nil
    }

    private var streamKey: String {
        guard chat.ready, let run = chat.root, !run.waiting, phase != .background else { return "" }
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
                                if bounds.size.height > 210 {
                                    ConversationStart(compact: focused || !chat.draft.isEmpty || chat.importing ||
                                                      !chat.attachments.isEmpty || chat.skill != nil) { prompt in
                                        guard chat.draft.isEmpty else { return }
                                        chat.draft = prompt
                                        focused = true
                                    }
                                }
                            } else {
                                CloudLoading(title: chat.busy ? "正在处理…" : "正在同步对话…")
                            }
                        }
                        .frame(maxWidth: .infinity, minHeight: max(0, bounds.size.height - 26))
                    }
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
                .overlay(alignment: .bottom) {
                    if !bottomVisible && (chat.pending?.waitReason == "APPROVAL" || chat.answering) {
                        Button(chat.answering ? "查看问题" : "查看待审批请求",
                               systemImage: chat.answering ? "bubble.left" : "hand.raised") {
                            following = true
                            withAnimation(reduceMotion ? nil : .snappy) { proxy.scrollTo("bottom", anchor: .bottom) }
                        }
                        .controlSize(.large).buttonStyle(.borderedProminent)
                        .padding(.bottom, 8)
                    } else if hasConversation && !following && !bottomVisible {
                        Button {
                            following = true
                            withAnimation(reduceMotion ? nil : .snappy) { proxy.scrollTo("bottom", anchor: .bottom) }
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
                    if following && hasConversation { proxy.scrollTo("bottom", anchor: .bottom) }
                }
                .onChange(of: chat.live.count) { _, _ in
                    if following { proxy.scrollTo("bottom", anchor: .bottom) }
                }
                .onChange(of: chat.busy) { _, busy in
                    if busy { following = true }
                }
                .onChange(of: bounds.size.height) { _, _ in
                    if following && hasConversation { proxy.scrollTo("bottom", anchor: .bottom) }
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
    @FocusState.Binding var focused: Bool
    @Environment(\.verticalSizeClass) private var verticalSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var showingError = false
    @State private var editingApproval = false

    private var stopping: Bool { chat.root != nil && !chat.answering }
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
            if let error = chat.error, chat.root != nil || !chat.transcript.messages.isEmpty {
                HStack(spacing: 8) {
                    Button { showingError = true } label: {
                        Label(error, systemImage: "exclamationmark.circle")
                            .lineLimit(2).multilineTextAlignment(.leading)
                            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                    }
                    .accessibilityHint("查看完整错误信息")
                    Button("刷新", systemImage: "arrow.clockwise") { chat.refresh() }
                        .labelStyle(.iconOnly).frame(width: 44, height: 44).foregroundStyle(Color.cloudBlue)
                }
                .font(.footnote)
                .padding(.leading, 12)
                .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 16))
                .alert("操作未完成", isPresented: $showingError) {
                    Button("刷新") { chat.refresh() }
                    Button("关闭", role: .cancel) {}
                } message: { Text(error) }
            }
            if chat.root == nil {
                if chat.approval != .ask || chat.preferences?.workMode == "plan" {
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
            let empty = chat.answering ? chat.answer.isEmpty : chat.draft.isEmpty
            let compact = verticalSize == .compact || stopping ||
                (empty && !focused && !typeSize.isAccessibilitySize && chat.attachments.isEmpty && chat.skill == nil)
            let layout = compact ? AnyLayout(HStackLayout(spacing: 2)) : AnyLayout(VStackLayout(spacing: 4))
            HStack(alignment: .bottom, spacing: 2) {
                if chat.root == nil {
                    AttachmentMenu(chat: chat, supportsImages: supportsImages)
                } else if chat.answering {
                    Button {
                        Task { await chat.stop() }
                    } label: {
                        Image(systemName: "stop.circle").font(.title2)
                            .frame(width: 44, height: 44).contentShape(Rectangle())
                    }
                    .buttonStyle(CloudPress())
                    .accessibilityLabel("停止任务")
                    .disabled(chat.busy)
                }
                layout {
                    if stopping {
                        Text(taskStatus).font(.callout.weight(.medium))
                            .padding(.leading, 12)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    } else {
                        TextField(chat.answering ? "输入回答" : "发送消息",
                                  text: chat.answering ? $chat.answer : $chat.draft, axis: .vertical)
                            .focused($focused)
                            .font(.body)
                            .tint(.cloudBlue)
                            .autocorrectionDisabled()
                            .textInputAutocapitalization(.never)
                            .lineLimit(1...(typeSize.isAccessibilitySize || compact ? 2 : 5))
                            .padding(.horizontal, 6)
                            .padding(.top, compact ? 0 : 9)
                            .padding(.bottom, compact ? 0 : 5)
                            .frame(maxWidth: .infinity, minHeight: 44)
                            .contentShape(Rectangle())
                            .onTapGesture { focused = true }
                            .disabled(chat.busy || !chat.ready)
                    }
                    HStack(spacing: 2) {
                        Button { focused = false; options = true } label: {
                            HStack(spacing: 6) {
                                Image(systemName: chat.workspace == nil ? "folder" : "folder.fill")
                                    .font(.body)
                                    .foregroundStyle(chat.workspace == nil ? Color.secondary : .cloudBlue)
                                if !compact && !typeSize.isAccessibilitySize {
                                    Text(chat.workspace.map { URL(fileURLWithPath: $0).lastPathComponent } ?? "工作区")
                                        .font(.subheadline.weight(.medium))
                                        .lineLimit(1).truncationMode(.middle)
                                }
                            }
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 6)
                            .frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
                        }
                        .accessibilityLabel("云端工作区与文件")
                        .accessibilityValue(chat.workspace ?? "默认工作区")
                        .buttonStyle(CloudPress())
                        .disabled(chat.busy || chat.importing)
                        if !compact { Spacer(minLength: 0) }
                        if focused && !compact {
                            Button { focused = false } label: {
                                Image(systemName: "keyboard.chevron.compact.down")
                                    .frame(width: 44, height: 44).contentShape(Rectangle())
                            }
                            .foregroundStyle(.secondary)
                            .buttonStyle(CloudPress())
                            .accessibilityLabel("收起键盘")
                        }
                        submitButton
                    }
                    .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                }
            }
            .padding(7)
            .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 29))
            .overlay {
                RoundedRectangle(cornerRadius: 29)
                    .strokeBorder(focused ? Color.cloudBlue.opacity(0.55) : Color.primary.opacity(0.12))
            }
            .shadow(color: .black.opacity(0.08), radius: 12, y: 3)
            .animation(reduceMotion ? nil : .smooth(duration: 0.23), value: compact)
            .animation(reduceMotion ? nil : .smooth(duration: 0.26), value: stopping)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 6)
        .background(Color.cloudPaper)
        .animation(reduceMotion ? nil : .snappy(duration: 0.24), value: chat.attachments.count)
        .animation(reduceMotion ? nil : .snappy(duration: 0.24), value: chat.plan)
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
            .background(disabled ? Color.primary.opacity(0.08) : stopping ? .primary : .cloudBlue, in: Circle())
            .frame(width: 44, height: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(CloudPress())
        .accessibilityLabel(chat.busy ? "正在处理" : stopping ? "停止运行" : (chat.answering ? "发送回答" : "发送"))
        .disabled(disabled)
        .animation(reduceMotion ? nil : .easeOut(duration: 0.18), value: disabled)
        .animation(reduceMotion ? nil : .snappy(duration: 0.22), value: stopping)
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
                        Label(chat.id == nil ? "新建会话并浏览文件" : "浏览文件", systemImage: "folder.fill")
                            .frame(minHeight: 38)
                            .foregroundStyle(Color.primary, Color.cloudBlue)
                    }
                    if let latest = chat.runs.last(where: { $0.parentId == nil }) {
                        NavigationLink {
                            RunChanges(api: chat.api, run: latest)
                                .onAppear { size = .large }
                        } label: {
                            Label("最近一轮变更", systemImage: "doc.badge.clock")
                                .foregroundStyle(Color.primary, Color.cloudBlue).frame(minHeight: 38)
                        }
                    }
                }
                Section {
                    if chat.id != nil {
                        Label(chat.workspace ?? "默认工作区", systemImage: "folder")
                            .foregroundStyle(Color.primary, Color.cloudBlue).textSelection(.enabled)
                    } else if let roots {
                        ForEach(roots.paths, id: \.self) { path in
                            Button {
                                chat.workspace = path
                            } label: {
                                HStack {
                                    VStack(alignment: .leading, spacing: 3) {
                                        HStack {
                                            Text(URL(fileURLWithPath: path).lastPathComponent).fontWeight(.medium)
                                            if path == roots.default {
                                                Text("默认").font(.caption.weight(.medium)).foregroundStyle(Color.cloudBlue)
                                                    .padding(.horizontal, 8).padding(.vertical, 3)
                                                    .background(Color.cloudBlue.opacity(0.09), in: Capsule())
                                                    .fixedSize()
                                            }
                                        }
                                        Text(path).font(.footnote).foregroundStyle(.secondary)
                                    }
                                    .multilineTextAlignment(.leading)
                                    Spacer()
                                    if path == (chat.workspace ?? roots.default) {
                                        Image(systemName: "checkmark.circle.fill").foregroundStyle(Color.cloudBlue)
                                    }
                                }
                                .frame(minHeight: 44)
                                .contentShape(Rectangle())
                            }
                            .accessibilityAddTraits(path == (chat.workspace ?? roots.default) ? .isSelected : [])
                        }
                    } else if let failure {
                        RetryNotice(message: failure) { reload += 1 }
                    } else {
                        CloudLoading(title: "正在读取工作区…")
                    }
                }
            }
            .sensoryFeedback(.selection, trigger: chat.workspace)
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
        .presentationDragIndicator(.visible)
        .onAppear { if typeSize.isAccessibilitySize { size = .large } }
        .settingsAction(action)
    }
}
