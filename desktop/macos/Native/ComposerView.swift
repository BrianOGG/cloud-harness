import SwiftUI

struct ComposerView: View {
    @Bindable var store: WorkspaceStore
    @FocusState private var focused: Bool
    @State private var confirmingFullAuto = false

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

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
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
            } else {
                if let plan = reviewablePlan, NativeRegistry.composerAccessories.isEmpty {
                    HStack {
                        Label("计划待评审", systemImage: "list.bullet.clipboard").font(.callout.weight(.medium))
                        Spacer()
                        Button("批准并实施") { Task { await store.implement(plan) } }.buttonStyle(.borderedProminent)
                    }
                }
                editor
            }
        }
        .padding(12)
        .frame(maxWidth: 820)
        .frame(maxWidth: .infinity)
        .background(.bar)
        .overlay(alignment: .top) { Divider() }
        .onAppear { focused = true }
        .onChange(of: store.selection) { focused = true }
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
                // A scroll view gives up all its height in a short window, which would hide what is being approved.
                .frame(minHeight: 64, maxHeight: 180)
                .background(Color(nsColor: .controlBackgroundColor), in: RoundedRectangle(cornerRadius: 8))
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
    }

    private var editor: some View {
        VStack(alignment: .leading, spacing: 6) {
            TextField(placeholder, text: draft, axis: .vertical)
                .textFieldStyle(.plain)
                .lineLimit(1...10)
                .focused($focused)
                .onSubmit(submit)
                .disabled(store.sending)
                .padding(.horizontal, 10).padding(.vertical, 8)
                .background(Color(nsColor: .controlBackgroundColor), in: RoundedRectangle(cornerRadius: 10))
                .overlay { RoundedRectangle(cornerRadius: 10).strokeBorder(focused ? AnyShapeStyle(.tint) : AnyShapeStyle(.separator)) }
            HStack(spacing: 10) {
                Toggle("计划", systemImage: "list.bullet.clipboard", isOn: $store.planMode)
                    .toggleStyle(.button).controlSize(.small).help("先形成只读计划，批准后再实施")
                if !store.models.isEmpty {
                    Picker("模型", selection: Binding(get: { store.preferences?.modelId ?? "" }, set: { id in
                        var next = store.preferences ?? SessionPreferences(approvalMode: "ask", modelId: "", reasoningEffort: nil)
                        next.modelId = id
                        store.savePreferences(next)
                    })) {
                        Text("默认模型").tag("")
                        ForEach(store.models) { Text($0.label).tag($0.id) }
                    }
                    .labelsHidden().controlSize(.small).fixedSize()
                }
                Picker("审批", selection: Binding(get: { store.preferences?.approvalMode ?? "ask" }, set: { mode in
                    if mode == "full-auto", store.preferences?.approvalMode != "full-auto" {
                        confirmingFullAuto = true
                    } else {
                        setApprovalMode(mode)
                    }
                })) {
                    ForEach(ApprovalMode.all) { Text($0.label).tag($0.id).help($0.detail) }
                }
                .labelsHidden().controlSize(.small).fixedSize()
                .confirmationDialog("启用完全自主？", isPresented: $confirmingFullAuto) {
                    Button("我了解风险，启用", role: .destructive) { setApprovalMode("full-auto") }
                    Button("取消", role: .cancel) {}
                } message: {
                    Text("之后的对话将自动执行原本需要你确认的命令和文件写入；拒绝规则仍然生效。仅在你信任当前任务时使用。")
                }
                ForEach(Array(NativeRegistry.composerControls.enumerated()), id: \.offset) { _, item in item(store) }
                Spacer()
                if store.activeRun?.status == "RUNNING" {
                    Button("停止", systemImage: "stop.fill") { Task { await store.cancelActiveRun() } }
                        .controlSize(.small).keyboardShortcut(".", modifiers: .command).help("停止当前运行（⌘.）")
                } else {
                    Button("发送", systemImage: "arrow.up") { submit() }
                        .buttonStyle(.borderedProminent).controlSize(.small)
                        .disabled(draft.wrappedValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || store.sending)
                        .keyboardShortcut(.return, modifiers: .command).help("发送（⌘↩）")
                }
            }
        }
    }

    private func setApprovalMode(_ mode: String) {
        var next = store.preferences ?? SessionPreferences(approvalMode: "ask", modelId: "", reasoningEffort: nil)
        next.approvalMode = mode
        store.savePreferences(next)
    }

    private var placeholder: String {
        if let run = store.blockedRun, run.waitReason == "USER" { return run.question ?? "回答问题…" }
        return store.planMode ? "描述要规划的任务…" : "给 Cloud Harness 发送消息…"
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
