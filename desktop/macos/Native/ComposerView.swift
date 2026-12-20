import SwiftUI

struct ComposerView: View {
    @Bindable var store: WorkspaceStore
    var centered = false
    @FocusState private var focused: Bool
    @State private var showActions = false
    @State private var dismissedSlash: String?
    @State private var selectedAction: ComposerAction?
    @State private var pickingFile = false
    @Environment(\.workspaceWindowSize) private var window
    @State private var showingApproval = false
    @State private var confirmingFullAuto = false
    @Environment(\.colorScheme) private var colorScheme

    private var key: String { store.selection ?? "" }
    private var draft: Binding<String> {
        Binding(get: { store.drafts[key] ?? "" }, set: { value in
            // TextField can write its current value again when committing with Return.
            guard value != (store.drafts[key] ?? "") else { return }
            store.drafts[key] = value
            dismissedSlash = nil
            selectedAction = nil
            showActions = false
        })
    }
    private var waitingApproval: RunView? {
        guard let run = store.blockedRun, run.waitReason == "APPROVAL" else { return nil }
        return run
    }
    private var reviewablePlan: RunView? {
        guard let run = store.latestRun, run.planMode == true, run.status == "COMPLETED" else { return nil }
        return run
    }
    private var canSend: Bool {
        !draft.wrappedValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !store.sending
    }

    var body: some View {
        VStack(alignment: .leading, spacing: NativeDesign.space2) {
            if store.selection == nil {
                Toggle("新建隔离工作树", isOn: Binding(
                    get: { store.isolateNewSession },
                    set: { enabled in
                        if enabled && !FileManager.default.fileExists(atPath: store.workspace.appendingPathComponent(".git").path) {
                            store.errorMessage = "隔离工作树需要有提交记录的 Git 仓库。请打开仓库根目录，或直接在当前文件夹中开始对话。"
                            return
                        }
                        store.isolateNewSession = enabled
                    }
                ))
                    .toggleStyle(.checkbox)
                    .font(.callout)
                    .disabled(store.sending)
                    .help("从当前 Git 仓库的最新提交创建独立分支。发送后可在工作台审阅、合并或丢弃更改。")
            }
            ForEach(Array(NativeRegistry.composerAccessories.enumerated()), id: \.offset) { _, item in item(store) }
            if let run = waitingApproval {
                if let custom = NativeRegistry.approvalView { custom(store, run) } else { approval(run) }
            } else if let run = store.blockedRun, run.waitReason == "BUDGET" || run.waitReason == "RECONCILIATION" {
                // A new message would start another turn and leave this run paused.
                HStack(spacing: 10) {
                    Image(systemName: "pause.circle.fill").foregroundStyle(.orange)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(run.waitReason == "BUDGET" ? "运行已达预算上限" : "等待确认工具结果").font(.callout.weight(.medium))
                        Text("运行已暂停，进度不会丢失。").font(.callout).foregroundStyle(.secondary)
                    }
                    Spacer()
                    ForEach(Array(NativeRegistry.blockedRunActions.enumerated()), id: \.offset) { _, item in item(store, run) }
                    // Stopping only a delegated run would resume its parent; stop the whole turn.
                    Button("停止运行") { Task { await store.cancel(store.turn(of: run)) } }
                }
                .padding(NativeDesign.space3)
                .nativeFloatingCard(radius: NativeDesign.radiusMedium, shadow: false)
            } else {
                if let plan = reviewablePlan, NativeRegistry.composerAccessories.isEmpty {
                    HStack {
                        Label("计划待评审", systemImage: "list.bullet.clipboard").font(.callout.weight(.medium))
                        Spacer()
                        Button("批准并实施") { Task { await store.implement(plan) } }.buttonStyle(.borderedProminent)
                    }
                    .padding(NativeDesign.space3)
                    .nativeFloatingCard(radius: NativeDesign.radiusMedium, shadow: false)
                }
                editor
            }
        }
        .padding(.horizontal, centered ? NativeDesign.space5 : NativeDesign.space4)
        .padding(.bottom, centered ? 0 : NativeDesign.space4)
        .padding(.top, NativeDesign.space1)
        .frame(maxWidth: centered ? NativeDesign.emptyComposerWidth : NativeDesign.composerWidth)
        .frame(maxWidth: .infinity)
        .onAppear { focused = true }
        .onChange(of: store.settingsVisible) { if store.settingsVisible { hideActions() } }
        .onChange(of: store.selection) {
            hideActions()
            pickingFile = false
            if store.focusComposerOnSelection { focused = true }
            store.focusComposerOnSelection = true
        }
    }

    private func approval(_ run: RunView) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(run.pendingInvocation?.warnings ?? [], id: \.self) { warning in
                Label(warning, systemImage: "exclamationmark.triangle.fill")
                    .font(.callout).foregroundStyle(.red).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let content = run.pendingInvocation?.proposedContent {
                ScrollView {
                    Text(content).font(.system(.callout, design: .monospaced)).textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading).padding(8)
                }
                // Keep short writes compact while preserving a stable review area for larger content.
                .frame(height: previewHeight(content))
                .background(NativeDesign.subtleFill(colorScheme: colorScheme), in: RoundedRectangle(cornerRadius: NativeDesign.radiusSmall))
                .accessibilityLabel("将写入的内容")
            }
            HStack(spacing: 10) {
                Image(systemName: "shield.lefthalf.filled").foregroundStyle(.orange)
                VStack(alignment: .leading, spacing: 2) {
                    Text(run.parentId == nil ? "需要你的批准" : "子任务需要你的批准").font(.callout.weight(.medium))
                    Text(run.pendingInvocation?.operation ?? "工具调用").font(.system(.callout, design: .monospaced))
                        .foregroundStyle(.secondary).lineLimit(3).textSelection(.enabled)
                }
                Spacer()
                Button("拒绝") { Task { await store.decide(run, approve: false) } }.keyboardShortcut(.cancelAction)
                // A call with lasting effects must be approved deliberately, not with Return.
                if run.pendingInvocation?.warnings?.isEmpty == false {
                    Button("批准并继续") { Task { await store.decide(run, approve: true) } }
                } else {
                    Button("批准并继续") { Task { await store.decide(run, approve: true) } }
                        .buttonStyle(.borderedProminent).keyboardShortcut(.defaultAction)
                }
            }
        }
        .padding(NativeDesign.space3)
        .nativeFloatingCard(radius: NativeDesign.radiusMedium, shadow: false)
    }

    private var editor: some View {
        VStack(alignment: .leading, spacing: 0) {
            TextField(placeholder, text: draft, axis: .vertical)
                .textFieldStyle(.plain)
                .font(.system(size: 15))
                .lineLimit(1...8)
                .frame(minHeight: 42, alignment: .topLeading)
                .focused($focused)
                .onKeyPress(.downArrow) { moveAction(1) }
                .onKeyPress(.upArrow) { moveAction(-1) }
                .onKeyPress(.return) {
                    guard menuVisible else { return .ignored }
                    submit()
                    return .handled
                }
                .onKeyPress(.escape) {
                    guard menuVisible else { return .ignored }
                    hideActions()
                    return .handled
                }
                .onSubmit(submit)
                .disabled(store.sending)
                .padding(.horizontal, 17)
                .padding(.top, 15)
                .padding(.bottom, 10)
                .contentShape(Rectangle())
                .onTapGesture { focused = true }

            HStack(spacing: 5) {
                AttachmentControl(store: store, picking: $pickingFile, expanded: menuVisible) {
                    if menuVisible { hideActions() }
                    else { focused = true; showActions = true }
                }
                if store.planMode {
                    Button {
                        store.planMode = false
                    } label: {
                        Text("计划")
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(Color.accentColor)
                            .padding(.horizontal, 9).padding(.vertical, 5)
                            .background(Color.accentColor.opacity(0.13), in: Capsule())
                            .contentShape(Capsule())
                    }
                    .buttonStyle(.plain)
                    .fixedSize()
                    .help("计划模式已开启；点击关闭")
                }
                Button {
                    showingApproval.toggle()
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "shield")
                        if approvalMode.id != "ask" {
                            Text(approvalMode.label).font(.callout)
                        }
                        Image(systemName: "chevron.down").font(.caption2)
                    }
                    .foregroundStyle(approvalMode.id == "ask" ? Color.secondary : Color.orange)
                    .frame(minWidth: 26, minHeight: 28)
                    .contentShape(Rectangle())
                }
                .buttonStyle(NativeQuietButtonStyle()).fixedSize()
                .popover(isPresented: $showingApproval) {
                    VStack(spacing: 2) {
                        ForEach(ApprovalMode.all) { mode in
                            ChoiceRow(title: mode.label, detail: mode.detail, selected: mode.id == approvalMode.id) {
                                showingApproval = false
                                requestApprovalMode(mode.id)
                            }
                        }
                    }
                    .padding(8).frame(width: 280)
                }
                .accessibilityLabel("审批方式")
                .accessibilityValue(approvalMode.label)
                .help(approvalMode.label + " · " + approvalMode.detail)
                .confirmationDialog("启用完全自主？", isPresented: $confirmingFullAuto) {
                    Button("我了解风险，启用", role: .destructive) { setApprovalMode("full-auto") }
                    Button("取消", role: .cancel) {}
                } message: {
                    Text("之后的对话将自动执行原本需要你确认的命令和文件写入；拒绝规则仍然生效。仅在你信任当前任务时使用。")
                }
                Spacer(minLength: 0)
                ModelControl(store: store)
                if store.activeRun?.status == "RUNNING" {
                    ComposerRoundButton(systemImage: "stop.fill", help: "停止当前运行（⌘.）") {
                        Task { await store.cancelActiveRun() }
                    }
                    .keyboardShortcut(".", modifiers: .command)
                } else {
                    ComposerRoundButton(systemImage: "arrow.up", help: "发送（⌘↩）", enabled: canSend) { submit() }
                        .keyboardShortcut(.return, modifiers: .command)
                }
            }
            .padding(.horizontal, 12)
            .padding(.bottom, 12)
        }
        .background(NativeDesign.elevated, in: RoundedRectangle(cornerRadius: NativeDesign.radiusComposer, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: NativeDesign.radiusComposer, style: .continuous)
                .strokeBorder(Color.primary.opacity(focused ? 0.22 : 0.13), lineWidth: 1)
                .allowsHitTesting(false)
        }
        .contentShape(RoundedRectangle(cornerRadius: NativeDesign.radiusComposer, style: .continuous))
        .overlay {
            if menuVisible {
                Color.clear.contentShape(Rectangle())
                    .frame(width: window.width * 2, height: window.height * 2)
                    .onTapGesture { hideActions() }
                    .accessibilityHidden(true)
            }
        }
        .overlay {
            if menuVisible {
                GeometryReader { geometry in
                    let available = geometry.frame(in: .named("chat")).minY - 18
                    let height = min(max(48, available), CGFloat(actions.count * 34) + 14)
                    actionMenu(height: height)
                        .frame(width: min(340, geometry.size.width))
                        .offset(y: -height - 6)
                }
            }
        }
        .background {
            Button("回滚上一轮") { perform(.rewind) }
                .keyboardShortcut("z", modifiers: [.command, .shift, .option])
                .hidden()
        }
    }

    private var runs: RunsStore { RunsStore.of(store) }

    private var slashActions: [ComposerAction] {
        guard dismissedSlash != draft.wrappedValue else { return [] }
        return ComposerAction.matches(draft.wrappedValue)
    }

    private var actions: [ComposerAction] { showActions ? ComposerAction.allCases : slashActions }
    private var menuVisible: Bool { showActions || (focused && !slashActions.isEmpty) }

    private func hideActions() {
        showActions = false
        selectedAction = nil
        dismissedSlash = draft.wrappedValue
    }

    private func enabled(_ action: ComposerAction) -> Bool {
        guard !store.sending else { return false }
        switch action {
        case .compact: return store.selection != nil && runs.session == store.selection && !runs.compacting && store.activeRun == nil
        case .rewind: return runs.latestRoot != nil && runs.session == store.selection && store.activeRun == nil
        case .goal: return runs.goal?.open != true
        default: return true
        }
    }

    private func moveAction(_ delta: Int) -> KeyPress.Result {
        guard menuVisible else { return .ignored }
        let available = actions.filter(enabled)
        guard !available.isEmpty else { return .handled }
        let index = selectedAction.flatMap { available.firstIndex(of: $0) } ?? 0
        selectedAction = available[(index + delta + available.count) % available.count]
        return .handled
    }

    private func actionMenu(height: CGFloat) -> some View {
        let items = actions
        let highlighted = selectedAction ?? items.first(where: enabled)
        return ScrollViewReader { proxy in
            ScrollView {
                VStack(spacing: 2) {
                    ForEach(items, id: \.self) { item in
                        Button { perform(item) } label: {
                            HStack(spacing: 10) {
                                Image(systemName: item.icon).frame(width: 18).foregroundStyle(.secondary)
                                Text(item == .plan && store.planMode ? "关闭计划模式" : item.title)
                                Spacer(minLength: 4)
                                Text("/" + item.rawValue).font(.callout).foregroundStyle(.secondary)
                            }
                            .lineLimit(1)
                            .padding(.horizontal, 10).frame(height: 32)
                            .background(highlighted == item ? NativeDesign.hoverFill(colorScheme: colorScheme) : .clear,
                                        in: RoundedRectangle(cornerRadius: 10))
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .disabled(!enabled(item))
                        .onHover { if $0 && enabled(item) { selectedAction = item } }
                    }
                }
            }
            .frame(height: height - 14)
            .onChange(of: selectedAction) { if let selectedAction { proxy.scrollTo(selectedAction) } }
        }
        .padding(7)
        .nativeFloatingCard(radius: 17)
    }

    private func perform(_ action: ComposerAction) {
        guard enabled(action), let model = WorkspacePanels.state(for: store)?.attachments else { return }
        if !showActions && slashActions.contains(action) { draft.wrappedValue = "" }
        hideActions()
        switch action {
        case .file: pickingFile = true
        case .upload: model.chooseUploads()
        case .image: model.chooseImages()
        case .paste: model.paste()
        case .plan: store.planMode.toggle()
        case .goal: runs.editingGoal = true
        case .compact: Task { await runs.compact() }
        case .rewind:
            if let run = runs.latestRoot { runs.rewind = RewindRequest(run: run, retry: false) }
        }
    }

    private func previewHeight(_ content: String) -> CGFloat {
        let columns = 88.0
        let lines = content.components(separatedBy: "\n").reduce(0) { total, line in
            total + max(1, Int(ceil(Double(line.count) / columns)))
        }
        return min(180, max(36, CGFloat(lines) * 18 + 16))
    }

    private var approvalMode: ApprovalMode {
        ApprovalMode.all.first { $0.id == (store.preferences?.approvalMode ?? "ask") } ?? ApprovalMode.all[0]
    }

    private func requestApprovalMode(_ id: String) {
        guard id != approvalMode.id else { return }
        if id == "full-auto" {
            confirmingFullAuto = true
        } else {
            setApprovalMode(id)
        }
    }

    private func setApprovalMode(_ mode: String) {
        var next = store.preferences ?? SessionPreferences(approvalMode: "ask", modelId: "", reasoningEffort: nil)
        next.approvalMode = mode
        store.savePreferences(next)
    }

    private var placeholder: String {
        if let run = store.blockedRun, run.waitReason == "USER" { return run.question ?? "回答问题…" }
        return store.planMode ? "描述要规划的任务…" : "输入任务或问题，按 / 查看命令"
    }

    private func submit() {
        if menuVisible || !slashActions.isEmpty {
            if let item = selectedAction ?? actions.first(where: enabled) { perform(item) }
            return
        }
        let text = draft.wrappedValue
        guard !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, store.activeRun?.status != "RUNNING" else { return }
        let origin = key
        Task {
            guard await store.send(text) else { return }
            if store.drafts[origin] == text { store.drafts[origin] = nil }
        }
    }
}

enum ComposerAction: String, CaseIterable {
    case file, upload, image, paste, goal, plan, compact, rewind

    private var display: (title: String, icon: String) {
        switch self {
        case .file: ("引用工作区文件", "paperclip")
        case .upload: ("上传文件和文件夹到工作区", "folder.badge.plus")
        case .image: ("添加图片", "photo")
        case .paste: ("粘贴图片", "doc.on.clipboard")
        case .goal: ("设定持久目标", "target")
        case .plan: ("计划模式", "list.bullet.clipboard")
        case .compact: ("压缩上下文", "arrow.down.right.and.arrow.up.left")
        case .rewind: ("回滚上一轮对话", "arrow.uturn.backward")
        }
    }

    var title: String { display.title }
    var icon: String { display.icon }

    static func matches(_ text: String) -> [Self] {
        guard text.first == "/", !text.contains(where: \.isWhitespace) else { return [] }
        let query = String(text.dropFirst()).lowercased()
        return allCases.filter { $0.rawValue.hasPrefix(query) || $0.title.contains(query) }
    }
}
