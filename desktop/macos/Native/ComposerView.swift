import SwiftUI

struct ComposerView: View {
    @Bindable var store: WorkspaceStore
    var centered = false
    @FocusState private var focused: Bool
    @State private var showActions = false
    @State private var dismissedSlash: String?
    @State private var selectedAction: ComposerAction?
    @State private var clippedActionEdges: Edge.Set = []
    @State private var skills: [SettingsSkillSummary] = []
    @State private var skillRevision = 0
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
        .onReceive(NotificationCenter.default.publisher(for: .skillCatalogChanged)) { _ in skillRevision += 1 }
        .task(id: "\(key):\(skillRevision):\(store.settingsVisible)") {
            skills = []
            guard !store.settingsVisible, !store.botChat else { return }
            let path = "/v1/skills" + APIClient.query([("session_id", store.selection)])
            do {
                let rows: [SettingsSkillSummary] = try await store.api.fetch(path)
                if !Task.isCancelled { skills = rows }
            } catch {
                if !Task.isCancelled { skills = [] }
            }
        }
        .onChange(of: store.drafts[""]) { _, text in
            if centered, text?.isEmpty == false { focused = true }
        }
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
                        .foregroundStyle(.secondary).lineLimit(3).truncationMode(.middle).textSelection(.enabled)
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
                if !store.botChat {
                    if store.planMode {
                        Button {
                            store.planMode = false
                        } label: {
                            Image(systemName: "list.bullet.clipboard.fill")
                                .font(.system(size: 15)).frame(width: 30, height: 30)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(NativeQuietButtonStyle())
                        .accessibilityLabel("关闭计划模式")
                        .fixedSize()
                        .help("计划模式已开启；点击关闭")
                    }
                    Button {
                        showingApproval.toggle()
                    } label: {
                        Label(approvalMode.label, systemImage: approvalMode.symbol)
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(approvalMode.id == "full-auto" ? Color.orange : .secondary)
                            .padding(.horizontal, 7).frame(height: 28)
                            .background(.quaternary.opacity(0.5), in: Capsule())
                            .contentShape(Capsule())
                    }
                    .buttonStyle(NativeQuietButtonStyle()).fixedSize()
                    .popover(isPresented: $showingApproval) {
                        NativeChoiceList(options: ApprovalMode.all.map { ($0.id, $0.label) }, selection: approvalMode.id,
                                         detail: { id in ApprovalMode.all.first { $0.id == id }?.detail },
                                         detailLineLimit: nil) { id in
                            showingApproval = false
                            requestApprovalMode(id)
                        }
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
                }
                Spacer(minLength: 0)
                if !store.botChat { ModelControl(store: store) }
                if store.activeRun?.status == "RUNNING" {
                    ComposerRoundButton(systemImage: "stop.fill", help: "停止当前运行（⌘.）") {
                        Task { await store.cancelActiveRun() }
                    }
                    .keyboardShortcut(".", modifiers: .command)
                } else {
                    if store.blockedRun?.waitReason == "USER" {
                        ComposerRoundButton(systemImage: "stop.fill", help: "停止当前运行（⌘.）") {
                            Task { await store.cancelActiveRun() }
                        }
                        .keyboardShortcut(".", modifiers: .command)
                    }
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
        .background {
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
                    let items = actions
                    let dividers = showActions ? items.filter { $0 == .goal || $0 == .structure }.count : 0
                    let fullHeight = CGFloat(items.count * 34 + dividers * 9 + 12)
                    let height = min(max(48, available), fullHeight)
                    actionMenu(items, height: height, scrollable: height < fullHeight)
                        .frame(width: min(showActions ? 248 : 320, geometry.size.width))
                        .offset(y: -height - 6)
                }
            }
        }
        .background {
            Button("回滚上一轮") { if !store.botChat { perform(.rewind) } }
                .keyboardShortcut("z", modifiers: [.command, .shift, .option])
                .hidden()
        }
    }

    private var runs: RunsStore { RunsStore.of(store) }

    private var slashActions: [ComposerAction] {
        guard !store.botChat, dismissedSlash != draft.wrappedValue else { return [] }
        let text = draft.wrappedValue
        let commands = ComposerAction.matches(text)
        guard store.activeRun == nil, text.hasPrefix("/") else { return commands }
        let query = String(text.dropFirst(text.hasPrefix("/skill ") ? 7 : 1))
        guard !query.contains(where: \.isWhitespace) else { return commands }
        return commands + skills.filter { query.isEmpty || $0.name.localizedCaseInsensitiveContains(query) }.map(ComposerAction.skill)
    }

    private var actions: [ComposerAction] {
        guard showActions else { return slashActions }
        if store.botChat { return [.file, .upload, .image, .paste] }
        let commands = ComposerAction.builtins.filter { item in
            if item.prompt != nil { return store.selection == nil && draft.wrappedValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
            return store.selection != nil || (item != .compact && item != .rewind)
        }
        return store.activeRun == nil && draft.wrappedValue.isEmpty ? commands + skills.map(ComposerAction.skill) : commands
    }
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

    private func actionMenu(_ items: [ComposerAction], height: CGFloat, scrollable: Bool) -> some View {
        let highlighted = selectedAction ?? items.first(where: enabled)
        // Keep the scroll hints outside the clickable rows, even in a short window.
        let inset: CGFloat = scrollable ? min(12, (height - 32) / 2) : 7
        let viewport = height - 2 * inset
        return ScrollViewReader { proxy in
            ScrollView {
                VStack(spacing: 2) {
                    ForEach(items, id: \.self) { item in
                        if showActions && (item == .goal || item == .structure) {
                            Divider().padding(.vertical, 3)
                        }
                        Button { perform(item) } label: {
                            HStack(spacing: 10) {
                                Image(systemName: item.icon).frame(width: 18).foregroundStyle(.secondary)
                                Text(item == .plan && store.planMode ? "关闭计划模式" : item.title)
                                Spacer(minLength: 4)
                                if !showActions { Text(item.shortcut).font(.callout).foregroundStyle(.secondary) }
                            }
                            .lineLimit(1)
                            .padding(.horizontal, 10).frame(height: 32)
                            .background(highlighted == item ? NativeDesign.hoverFill(colorScheme: colorScheme) : .clear,
                                        in: RoundedRectangle(cornerRadius: 10))
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .help(item.hint)
                        .disabled(!enabled(item))
                        .onHover { if $0 && enabled(item) { selectedAction = item } }
                    }
                }
                .onGeometryChange(for: Edge.Set.self) { geometry in
                    let bounds = geometry.frame(in: .scrollView)
                    var edges: Edge.Set = []
                    if bounds.minY < -0.5 { edges.insert(.top) }
                    if bounds.maxY > viewport + 0.5 { edges.insert(.bottom) }
                    return edges
                } action: { clippedActionEdges = $0 }
            }
            .frame(height: viewport)
            .padding(.vertical, inset)
            .overlay(alignment: .top) {
                if scrollable && clippedActionEdges.contains(.top) { scrollHint("chevron.up") }
            }
            .overlay(alignment: .bottom) {
                if scrollable && clippedActionEdges.contains(.bottom) { scrollHint("chevron.down") }
            }
            .onChange(of: selectedAction) { if let selectedAction { proxy.scrollTo(selectedAction) } }
        }
        .padding(.horizontal, 7)
        .nativeFloatingCard(radius: 17)
    }

    private func scrollHint(_ symbol: String) -> some View {
        Image(systemName: symbol)
            .font(.system(size: 10, weight: .semibold))
            .frame(height: 10)
            .foregroundStyle(.secondary)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
    }

    private func perform(_ action: ComposerAction) {
        guard enabled(action), let model = WorkspacePanels.state(for: store)?.attachments else { return }
        if exactCommand == action || (!showActions && slashActions.contains(action)) { draft.wrappedValue = "" }
        hideActions()
        switch action {
        case .skill(let skill):
            draft.wrappedValue = "/skill \(skill.name) "
            focused = true
        case .file: pickingFile = true
        case .upload: model.chooseUploads()
        case .image: model.chooseImages()
        case .paste: model.paste()
        case .plan: store.planMode.toggle()
        case .goal: runs.editingGoal = true
        case .compact: Task { await runs.compact() }
        case .rewind:
            if let run = runs.latestRoot { runs.rewind = RewindRequest(run: run, retry: false) }
        case .structure, .review, .outline:
            if let prompt = action.prompt { draft.wrappedValue = prompt; focused = true }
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
        if let run = store.blockedRun, run.waitReason == "USER" { return "输入自定义回答…" }
        if store.botChat { return "发消息给助手…" }
        return store.planMode ? "描述要规划的任务…" : "输入任务或问题"
    }

    private var exactCommand: ComposerAction? {
        let text = draft.wrappedValue.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !store.botChat, text.hasPrefix("/") else { return nil }
        return ComposerAction.builtins.first { $0.prompt == nil && $0.shortcut == text.lowercased() }
    }

    private func submit() {
        if let command = exactCommand, !showActions {
            if enabled(command) {
                perform(command)
            } else {
                runs.show("当前无法使用「\(command.title)」，请检查会话和运行状态。")
            }
            return
        }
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

enum ComposerAction: Hashable {
    case file, upload, image, paste, goal, plan, compact, rewind
    case structure, review, outline
    case skill(SettingsSkillSummary)

    static let builtins: [Self] = [.file, .upload, .image, .paste, .goal, .plan, .compact, .rewind, .structure, .review, .outline]

    var shortcut: String {
        if case .skill = self { return "/skill" }
        return "/" + String(describing: self)
    }

    var hint: String {
        if case .skill(let skill) = self { return skill.description ?? skill.name }
        return prompt ?? title + " · " + shortcut
    }

    var prompt: String? {
        switch self {
        case .structure: "梳理当前项目的目录结构，说明核心模块和入口。"
        case .review: "审查最近的代码改动，列出潜在问题和对应的测试建议。"
        case .outline: "先帮我制定一份分步实现计划，需求是："
        default: nil
        }
    }

    private var display: (title: String, icon: String) {
        switch self {
        case .file: ("引用工作区文件", "paperclip")
        case .skill(let skill): (skill.name, "wand.and.stars")
        case .upload: ("上传文件或文件夹", "square.and.arrow.up")
        case .image: ("添加图片", "photo")
        case .paste: ("粘贴图片", "doc.on.clipboard")
        case .goal: ("设定持久目标", "target")
        case .plan: ("计划模式", "list.bullet.clipboard")
        case .compact: ("压缩上下文", "arrow.down.right.and.arrow.up.left")
        case .rewind: ("回滚上一轮对话", "arrow.uturn.backward")
        case .structure: ("项目结构", "folder")
        case .review: ("审查改动", "arrow.triangle.branch")
        case .outline: ("制定计划", "checklist")
        }
    }

    var title: String { display.title }
    var icon: String { display.icon }

    static func matches(_ text: String) -> [Self] {
        guard text.first == "/", !text.contains(where: \.isWhitespace) else { return [] }
        let query = String(text.dropFirst()).lowercased()
        return builtins.filter { $0.prompt == nil && ($0.shortcut.dropFirst().hasPrefix(query) || $0.title.contains(query)) }
    }
}
