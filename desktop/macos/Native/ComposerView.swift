import SwiftUI

struct ComposerView: View {
    @Bindable var store: WorkspaceStore
    var centered = false
    @FocusState private var focused: Bool
    @State private var confirmingFullAuto = false
    @Environment(\.colorScheme) private var colorScheme

    private var key: String { store.selection ?? "" }
    private var draft: Binding<String> {
        Binding(get: { store.drafts[key] ?? "" }, set: { store.drafts[key] = $0 })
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
        .onChange(of: store.selection) {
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
                .onSubmit(submit)
                .disabled(store.sending)
                .padding(.horizontal, 17)
                .padding(.top, 15)
                .padding(.bottom, 10)
                .contentShape(Rectangle())
                .onTapGesture { focused = true }

            HStack(spacing: 5) {
                ForEach(Array(NativeRegistry.composerLeading.enumerated()), id: \.offset) { _, item in item(store) }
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
                Spacer(minLength: 0)
                if !store.models.isEmpty {
                    Menu {
                        Picker("模型", selection: Binding(
                            get: { store.preferences?.modelId ?? "" },
                            set: setModel
                        )) {
                            Text("默认模型").tag("")
                            ForEach(store.models) { model in
                                Text(model.label).tag(model.id)
                            }
                        }
                        .pickerStyle(.inline)
                        .labelsHidden()
                    } label: {
                        Text(modelName)
                            .font(.system(size: 13))
                            .lineLimit(1)
                            .truncationMode(.middle)
                            .foregroundStyle(.secondary)
                            .frame(minHeight: 28)
                            .contentShape(Rectangle())
                    }
                    .menuStyle(.borderlessButton).menuIndicator(.visible)
                    .frame(maxWidth: 150, alignment: .trailing)
                    .layoutPriority(-1)
                    .accessibilityLabel("模型")
                    .accessibilityValue(modelName)
                    .help("下一轮使用的模型 · " + modelName)
                }
                Menu {
                    Picker("审批方式", selection: Binding(get: { approvalMode.id }, set: requestApprovalMode)) {
                        ForEach(ApprovalMode.all) { mode in
                            Text(mode.label).tag(mode.id).help(mode.detail)
                        }
                    }
                    .pickerStyle(.inline)
                    .labelsHidden()
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "shield")
                        if approvalMode.id != "ask" {
                            Text(approvalMode.label).font(.callout)
                        }
                    }
                    .foregroundStyle(approvalMode.id == "ask" ? Color.secondary : Color.primary)
                    .frame(minWidth: 26, minHeight: 28)
                    .contentShape(Rectangle())
                }
                .menuStyle(.borderlessButton).menuIndicator(.visible).fixedSize()
                .accessibilityLabel("审批方式")
                .accessibilityValue(approvalMode.label)
                .help(approvalMode.label + " · " + approvalMode.detail)
                .confirmationDialog("启用完全自主？", isPresented: $confirmingFullAuto) {
                    Button("我了解风险，启用", role: .destructive) { setApprovalMode("full-auto") }
                    Button("取消", role: .cancel) {}
                } message: {
                    Text("之后的对话将自动执行原本需要你确认的命令和文件写入；拒绝规则仍然生效。仅在你信任当前任务时使用。")
                }
                ForEach(Array(NativeRegistry.composerControls.enumerated()), id: \.offset) { _, item in item(store) }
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
    }

    private func previewHeight(_ content: String) -> CGFloat {
        let columns = 88.0
        let lines = content.components(separatedBy: "\n").reduce(0) { total, line in
            total + max(1, Int(ceil(Double(line.count) / columns)))
        }
        return min(180, max(36, CGFloat(lines) * 18 + 16))
    }

    private var modelName: String {
        store.models.first { $0.id == (store.preferences?.modelId ?? "") }?.label ?? "默认模型"
    }

    private var approvalMode: ApprovalMode {
        ApprovalMode.all.first { $0.id == (store.preferences?.approvalMode ?? "ask") } ?? ApprovalMode.all[0]
    }

    private func setModel(_ id: String) {
        var next = store.preferences ?? SessionPreferences(approvalMode: "ask", modelId: "", reasoningEffort: nil)
        next.modelId = id
        store.savePreferences(next)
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
        return store.planMode ? "描述要规划的任务…" : "输入任务或问题…"
    }

    private func submit() {
        let text = draft.wrappedValue
        guard !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, store.activeRun?.status != "RUNNING" else { return }
        let origin = key
        Task {
            guard await store.send(text) else { return }
            if store.drafts[origin] == text { store.drafts[origin] = nil }
        }
    }
}
