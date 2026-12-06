import SwiftUI

struct ChatView: View {
    let title: String
    @State private var model: ChatModel
    @State private var draft = ""
    @State private var confirmFullAuto = false
    @FocusState private var composing: Bool

    init(client: APIClient, sessionID: String, title: String) {
        self.title = title
        _model = State(initialValue: ChatModel(client: client, sessionID: sessionID))
    }

    var body: some View {
        let items = model.items
        ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    ForEach(items) { item in
                        ChatRow(item: item, model: model).id(item.id)
                    }
                    Color.clear.frame(height: 1).id("bottom")
                }
                .padding(.horizontal, 16)
                .padding(.top, 12)
            }
            .defaultScrollAnchor(.bottom)
            .scrollDismissesKeyboard(.interactively)
            .onChange(of: items.map(\.id)) { scroll(proxy) }
            .onChange(of: model.liveText) { scroll(proxy, animated: false) }
            .onChange(of: composing) { _, focused in
                if focused { scroll(proxy) }
            }
        }
        .overlay {
            if !model.loaded { ProgressView() } else if items.isEmpty { Welcome() }
        }
        .safeAreaInset(edge: .bottom, spacing: 0) { composer }
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .task { await model.run() }
        .confirmationDialog("启用完全自主？", isPresented: $confirmFullAuto, titleVisibility: .visible) {
            Button("启用", role: .destructive) { model.approvalMode = "full-auto" }
        } message: {
            Text("本会询问的调用将自动执行，拒绝规则仍生效。仅在你信任当前任务时使用。")
        }
    }

    private func scroll(_ proxy: ScrollViewProxy, animated: Bool = true) {
        guard animated else { return proxy.scrollTo("bottom", anchor: .bottom) }
        // Wait for the new rows to be laid out, or the target is short of the real bottom.
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(50))
            withAnimation(.easeOut(duration: 0.2)) { proxy.scrollTo("bottom", anchor: .bottom) }
        }
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let error = model.errorMessage {
                Label(error, systemImage: "exclamationmark.triangle")
                    .font(.footnote)
                    .foregroundStyle(.red)
                    .accessibilityIdentifier("chat-error")
            }
            VStack(alignment: .leading, spacing: 6) {
                TextField(model.questionRun != nil ? "输入回答…" : "给 Cloud Harness 发消息", text: $draft, axis: .vertical)
                    .lineLimit(1...6)
                    .focused($composing)
                    .accessibilityIdentifier("composer")
                HStack(spacing: 14) {
                    Menu {
                        Picker("审批模式", selection: approvalBinding) {
                            ForEach(ApprovalMode.all) { mode in
                                Text(mode.label).tag(mode.id)
                            }
                        }
                    } label: {
                        Label(ApprovalMode.label(model.approvalMode), systemImage: "hand.raised")
                    }
                    if !model.models.isEmpty {
                        Menu {
                            Picker("模型", selection: $model.modelID) {
                                ForEach(model.models) { option in
                                    Text(option.name).tag(option.id)
                                }
                            }
                        } label: {
                            Label(model.models.first { $0.id == model.modelID }?.name ?? model.modelID, systemImage: "sparkles")
                                .lineLimit(1)
                        }
                    }
                    Spacer(minLength: 0)
                    if model.canStop, model.questionRun == nil || draft.isEmpty {
                        Button { Task { await model.stop() } } label: {
                            Image(systemName: "stop.circle.fill").font(.system(size: 30))
                        }
                        .disabled(model.busy)
                        .accessibilityLabel("停止")
                        .accessibilityIdentifier("stop")
                    } else {
                        Button(action: send) {
                            Image(systemName: "arrow.up.circle.fill").font(.system(size: 30))
                        }
                        .disabled(!model.canSend || draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                        .accessibilityLabel("发送")
                        .accessibilityIdentifier("send")
                    }
                }
                .font(.footnote)
                .tint(.secondary)
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
            .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 20, style: .continuous))
        }
        .padding(.horizontal, 12)
        .padding(.top, 8)
        .padding(.bottom, 8)
        .background(.bar)
    }

    private var approvalBinding: Binding<String> {
        Binding(get: { model.approvalMode }, set: { value in
            if value == "full-auto", model.approvalMode != "full-auto" { confirmFullAuto = true }
            else { model.approvalMode = value }
        })
    }

    private func send() {
        let text = draft
        draft = ""
        Task {
            if !(await model.send(text)), draft.isEmpty { draft = text }
        }
    }
}

private struct Welcome: View {
    var body: some View {
        VStack(spacing: 8) {
            Image(systemName: "sparkles").font(.largeTitle).foregroundStyle(.secondary)
            Text("想让 Cloud Harness 做什么？").font(.headline)
            Text("任务在主机的工作区里执行，需要确认的操作会在这里等你批准。")
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
        }
        .padding(.horizontal, 32)
    }
}

private struct ChatRow: View {
    let item: ChatItem
    let model: ChatModel

    var body: some View {
        switch item {
        case .user(_, let text):
            HStack {
                Spacer(minLength: 48)
                Text(text)
                    .textSelection(.enabled)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 9)
                    .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 18, style: .continuous))
            }
        case .assistant(_, let text):
            MarkdownView(text: text)
        case .live(let text):
            MarkdownView(text: text)
        case .tools(_, let calls):
            ToolCalls(calls: calls)
        case .notice(_, let text, let isError):
            Label(text, systemImage: isError ? "xmark.octagon" : "info.circle")
                .font(.footnote)
                .foregroundStyle(isError ? Color.red : Color.secondary)
        case .wait(let run):
            WaitCard(run: run, model: model)
        case .working:
            HStack(spacing: 8) {
                ProgressView()
                Text(StatusText.run(model.activeRun?.status, waitReason: model.activeRun?.waitReason) + "…")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
        }
    }
}

private struct ToolCalls: View {
    let calls: [TraceCall]
    @State private var expanded = false
    @State private var detail: TraceCall?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Button { withAnimation(.easeOut(duration: 0.15)) { expanded.toggle() } } label: {
                HStack(spacing: 6) {
                    Image(systemName: "wrench.and.screwdriver")
                    Text("\(calls.count) 个工具调用")
                    Image(systemName: "chevron.right").rotationEffect(.degrees(expanded ? 90 : 0)).font(.caption2)
                }
                .font(.footnote)
                .foregroundStyle(.secondary)
            }
            .buttonStyle(.plain)
            if expanded {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(calls) { call in
                        Button { detail = call } label: {
                            HStack(spacing: 8) {
                                ToolStatusIcon(status: call.status)
                                Text(call.name).font(.system(.footnote, design: .monospaced))
                                Text(ToolCalls.summary(call)).font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                                Spacer(minLength: 0)
                                Image(systemName: "chevron.right").font(.caption2).foregroundStyle(.tertiary)
                            }
                            .padding(.vertical, 8)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        if call.id != calls.last?.id { Divider() }
                    }
                }
                .padding(.horizontal, 12)
                .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            }
        }
        .sheet(item: $detail) { ToolCallDetail(call: $0) }
    }

    /// The argument a reader most wants to see: a path, command or URL.
    static func summary(_ call: TraceCall) -> String {
        for key in ["path", "command", "url", "query", "pattern", "task"] {
            if let value = call.arguments?[key]?.stringValue { return value }
        }
        return ""
    }
}

private struct ToolStatusIcon: View {
    let status: String

    var body: some View {
        switch status {
        case "SUCCEEDED": Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
        case "FAILED", "DENIED", "UNKNOWN": Image(systemName: "xmark.circle.fill").foregroundStyle(.red)
        case "WAITING_APPROVAL": Image(systemName: "hand.raised.fill").foregroundStyle(.orange)
        case "RUNNING": ProgressView().controlSize(.mini)
        default: Image(systemName: "circle").foregroundStyle(.secondary)
        }
    }
}

private struct ToolCallDetail: View {
    let call: TraceCall
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    HStack(spacing: 8) { ToolStatusIcon(status: call.status); Text(call.status).font(.footnote).foregroundStyle(.secondary) }
                    if let arguments = call.arguments {
                        Text("参数").font(.headline)
                        CodeBlock(language: "json", text: arguments.pretty)
                    }
                    if let result = call.result {
                        Text("结果").font(.headline)
                        if let error = result.error {
                            Text([error.code, error.message].compactMap { $0 }.joined(separator: "：")).foregroundStyle(.red)
                        }
                        if let data = result.data, data != .null { CodeBlock(text: data.pretty) }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(16)
            }
            .navigationTitle(call.name)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } } }
        }
        .presentationDetents([.medium, .large])
    }
}

private struct WaitCard: View {
    let run: RunView
    let model: ChatModel

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Label(StatusText.run(run.status, waitReason: run.waitReason) + (run.parentId != nil ? " · 子任务" : ""), systemImage: icon)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(.orange)
            content
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.orange.opacity(0.08), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(Color.orange.opacity(0.3)))
        .accessibilityIdentifier("wait-card")
    }

    private var icon: String {
        switch run.waitReason {
        case "APPROVAL": return "hand.raised.fill"
        case "USER": return "questionmark.bubble.fill"
        case "BUDGET": return "gauge.with.dots.needle.67percent"
        default: return "exclamationmark.triangle.fill"
        }
    }

    @ViewBuilder
    private var content: some View {
        switch run.waitReason {
        case "APPROVAL":
            if let pending = run.pendingInvocation {
                Text(pending.toolName).font(.system(.body, design: .monospaced).weight(.medium))
                if let reason = pending.reason, !reason.isEmpty { Text(reason).font(.footnote).foregroundStyle(.secondary) }
                if let resources = pending.resources, !resources.isEmpty {
                    Text(resources.joined(separator: "\n")).font(.system(.footnote, design: .monospaced)).foregroundStyle(.secondary)
                }
                if let arguments = pending.arguments { CodeBlock(language: "json", text: arguments.pretty) }
                ForEach(pending.warnings ?? [], id: \.self) { warning in
                    Label(warning, systemImage: "exclamationmark.triangle").font(.footnote).foregroundStyle(.red)
                }
            }
            HStack(spacing: 12) {
                Button("拒绝") { Task { await model.decide(run, "deny") } }
                    .buttonStyle(.bordered)
                    .accessibilityIdentifier("deny")
                Button("批准并继续") { Task { await model.decide(run, "approve") } }
                    .buttonStyle(.borderedProminent)
                    .accessibilityIdentifier("approve")
            }
            .disabled(model.busy)
        case "USER":
            if run.parentId != nil, let question = run.question { MarkdownView(text: question) }
            Text(run.id == model.questionRun?.id ? "在下方输入回答。" : "回答完前面的问题后，再回答这一个。")
                .font(.footnote).foregroundStyle(.secondary)
        case "BUDGET":
            let duration = run.waitKind == "duration" || run.limitKind == "duration"
            Text(run.error?.message ?? (duration ? "已达到运行时长上限。" : "本次运行的预算已用尽。")).font(.footnote).foregroundStyle(.secondary)
            if duration {
                // The new deadline counts from the run's start, so a run that stopped long ago needs a longer extension.
                Menu("增加运行时长并继续") {
                    ForEach([(600, "10 分钟"), (3600, "1 小时"), (21600, "6 小时"), (86400, "24 小时")], id: \.0) { seconds, label in
                        Button(label) { Task { await model.extendBudget(run, .init(extraDurationSeconds: seconds)) } }
                    }
                }
                .buttonStyle(.borderedProminent)
                .disabled(model.busy)
                Text("时长从运行开始时累计；如果提示延长不足，请选更长的时长。").font(.caption).foregroundStyle(.secondary)
            } else if let budget = run.budget {
                let ext = budget.raise
                Button(ext.label) { Task { await model.extendBudget(run, ext.body) } }
                    .buttonStyle(.borderedProminent)
                    .disabled(model.busy)
            }
        case "RECONCILIATION":
            Text("以下调用在中断时结果未知，请确认它们是否已经生效。").font(.footnote).foregroundStyle(.secondary)
            ForEach(run.unknownInvocations ?? [], id: \.self) { invocation in
                Text(invocation.toolName).font(.system(.footnote, design: .monospaced).weight(.medium))
                if let summary = invocation.argsSummary, !summary.isEmpty {
                    Text(summary).font(.system(.footnote, design: .monospaced)).lineLimit(3)
                } else if let arguments = invocation.arguments {
                    CodeBlock(language: "json", text: arguments.pretty)
                }
            }
            HStack(spacing: 12) {
                Button("标记失败") { Task { await model.decide(run, "reconcile_fail") } }.buttonStyle(.bordered)
                Button("标记成功") { Task { await model.decide(run, "reconcile_success") } }.buttonStyle(.borderedProminent)
            }
            .disabled(model.busy)
        default:
            EmptyView()
        }
    }
}
