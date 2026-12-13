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
                    Composer(chat: chat, options: $options)
                }
                .navigationBarTitleDisplayMode(.inline)
                .toolbarBackground(.visible, for: .navigationBar)
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        Button("历史对话", systemImage: "sidebar.left") { history = true }
                            .disabled(chat.busy)
                    }
                    ToolbarItem(placement: .principal) { modelMenu }
                    ToolbarItemGroup(placement: .topBarTrailing) {
                        Button("设置", systemImage: "gearshape") { settings = true }
                            .disabled(chat.busy)
                        Button("新对话", systemImage: "square.and.pencil") {
                            chat = Chat(api: api)
                        }
                        .disabled(chat.busy)
                    }
                }
                .sheet(isPresented: $history) {
                    History(api: api, current: chat.id, select: { row in
                        if row == nil || row?.id != chat.id {
                            chat = Chat(api: api, conversation: row)
                        } else {
                            chat.refresh()
                        }
                    }, disconnect: disconnect)
                }
                .sheet(isPresented: $options) {
                    WorkspaceSheet(chat: chat)
                        .presentationDetents([.medium, .large])
                }
                .sheet(isPresented: $settings, onDismiss: {
                    Task { await loadModels() }
                }) {
                    CloudSettings(api: api, disconnect: disconnect)
                }
                .sheet(isPresented: $choosingModel) {
                    ModelChooser(chat: chat, models: models, selected: selected, failure: catalogFailure,
                                 refresh: loadModels)
                        .presentationDetents([.medium, .large])
                        .presentationDragIndicator(.visible)
                }
                .task { await loadModels() }
        }
        .environment(\.locale, Locale(identifier: "zh-Hans"))
        .onChange(of: phase) { _, next in
            if next == .active { chat.refresh() }
        }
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
                        .font(.caption2.weight(.medium)).foregroundStyle(.secondary)
                }
            }
            .lineLimit(1)
            .minimumScaleFactor(0.85)
            .frame(minHeight: 44)
        }
        .accessibilityHint("选择模型和思考强度")
        .disabled(!chat.ready || chat.busy)
    }

    private var selected: Model? {
        models.first { $0.id == chat.modelId || $0.legacyId == chat.modelId }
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
                                MessageRow(message: message)
                            }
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
                    .onGeometryChange(for: Bool.self) { geometry in
                        geometry.frame(in: .named("timeline")).maxY <= bounds.size.height + 60
                    } action: { visible in
                        bottomVisible = visible
                        if visible { following = true }
                    }
                }
                .coordinateSpace(name: "timeline")
                .scrollDismissesKeyboard(.interactively)
                .refreshable { chat.refresh() }
                .simultaneousGesture(DragGesture().onChanged { value in
                    if value.translation.height > 8 { following = false }
                })
                .overlay {
                    if chat.transcript.messages.isEmpty && chat.root == nil && chat.error == nil {
                        if chat.ready && !chat.busy {
                            VStack(spacing: 16) {
                                HarnessMark(size: 54)
                                Text("今天想做点什么？").font(.title2.weight(.semibold))
                            }
                            .allowsHitTesting(false)
                        } else {
                            ProgressView()
                        }
                    }
                }
                .overlay(alignment: .bottom) {
                    if !following && !bottomVisible {
                        Button("回到底部", systemImage: "arrow.down") {
                            following = true
                            proxy.scrollTo("bottom", anchor: .bottom)
                        }
                        .labelStyle(.iconOnly)
                        .frame(width: 44, height: 44)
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
    @FocusState private var focused: Bool

    private var stopping: Bool { chat.root != nil && !chat.answering }

    var body: some View {
        VStack(spacing: 8) {
            if let error = chat.error {
                HStack {
                    Text(error).font(.footnote)
                    Spacer()
                    Button("刷新") { chat.refresh() }.fixedSize()
                }
                .padding(.horizontal)
            }
            if let workspace = chat.workspace, chat.id == nil {
                Button { options = true } label: {
                    Label(URL(fileURLWithPath: workspace).lastPathComponent, systemImage: "folder")
                        .font(.subheadline)
                }
            }
            if let mode = chat.preferences?.approvalMode, mode != "ask" || chat.preferences?.workMode == "plan" {
                Text(chat.preferences?.workMode == "plan" ? "计划模式" : "审批模式 · \(mode)")
                    .font(.footnote).foregroundStyle(.secondary)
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
                Button("云端工作区", systemImage: "folder") { options = true }
                    .labelStyle(.iconOnly)
                    .font(.title3)
                    .frame(width: 46, height: 46)
                    .background(Color(uiColor: .secondarySystemBackground), in: Circle())
                    .disabled(chat.busy)
                    .padding(.bottom, 3)
                HStack(alignment: .bottom, spacing: 4) {
                    TextField(chat.answering ? "输入回答" : "发送消息", text: $chat.draft, axis: .vertical)
                        .focused($focused)
                        .autocorrectionDisabled()
                        .textInputAutocapitalization(.never)
                        .lineLimit(1...6)
                        .padding(.leading, 17)
                        .padding(.vertical, 15)
                        .disabled(chat.busy || stopping || !chat.ready)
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
                            .foregroundStyle(Color(uiColor: .systemBackground))
                            .frame(width: 36, height: 36)
                            .background(Color.primary, in: Circle())
                            .opacity(!stopping && !chat.canSend ? 0.32 : 1)
                            .frame(width: 48, height: 52)
                            .contentShape(Rectangle())
                    }
                    .accessibilityLabel(stopping ? "停止运行" : "发送")
                    .disabled(stopping ? chat.busy : !chat.canSend)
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

    var body: some View {
        NavigationStack {
            List {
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
                } else {
                    ProgressView()
                }
            }
            .navigationTitle("云端工作区")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("完成") { dismiss() } }
            .task {
                guard chat.id == nil else { return }
                do { roots = try await chat.api.get("workspace-roots") }
                catch { failure = error.localizedDescription }
            }
        }
    }
}
