import SwiftUI

/// Everything the Runs area shows above the composer, in one stack.
struct RunsAccessories: View {
    @Bindable var store: WorkspaceStore
    @Bindable var runs: RunsStore

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let notice = runs.notice {
                Label(notice, systemImage: "info.circle").font(.callout).foregroundStyle(.secondary)
                    .transition(.opacity)
            }
            if let job = runs.compaction, job.status == "pending" || job.status == "running" || job.status == "failed" {
                CompactionStatusCard(runs: runs, job: job)
            }
            if let goal = runs.goal, goal.status != "cleared" { GoalCard(runs: runs, goal: goal) }
            if let plan = runs.reviewablePlan, store.blockedRun == nil { PlanReviewCard(runs: runs, plan: plan) }
            if let run = store.blockedRun, run.waitReason == "USER", let question = run.question, !question.isEmpty {
                QuestionCard(store: store, question: question, child: run.parentId != nil)
            }
            FollowUpTray(runs: runs, store: store)
        }
        .animation(.easeOut(duration: 0.15), value: runs.notice)
        .task(id: store.selection) { await runs.watch(store.selection) }
        .onChange(of: store.runs) { Task { await runs.refresh() } }
        .sheet(item: $runs.rewind) { RewindSheet(runs: runs, request: $0) }
        .sheet(isPresented: $runs.editingGoal) { GoalEditorSheet(runs: runs, mode: .create) }
    }
}

/// The question a run is waiting on; the composer below is where a custom answer is typed.
private struct QuestionCard: View {
    struct Option: Hashable {
        let value: String
        let recommended: Bool
    }

    let store: WorkspaceStore
    let question: String
    let child: Bool
    @State private var answering = false

    /// Matches the Web quick-answer convention: bullet or numbered lines, with “（推荐）” marking the primary choice.
    private var options: [Option] {
        question.components(separatedBy: .newlines).compactMap { line in
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            var rest: Substring?
            if trimmed.hasPrefix("- ") || trimmed.hasPrefix("* ") {
                rest = trimmed.dropFirst(2)
            } else if let dot = trimmed.firstIndex(where: { $0 == "." || $0 == ")" }),
                      trimmed[..<dot].allSatisfy(\.isNumber), !trimmed[..<dot].isEmpty {
                rest = trimmed[trimmed.index(after: dot)...].drop(while: \.isWhitespace)
            }
            guard var value = rest.map(String.init)?.trimmingCharacters(in: .whitespaces), !value.isEmpty else { return nil }
            var recommended = false
            for suffix in ["（推荐）", "(推荐)"] {
                if value.hasSuffix(suffix) {
                    recommended = true
                    value = String(value.dropLast(suffix.count)).trimmingCharacters(in: .whitespaces)
                }
            }
            return value.isEmpty ? nil : Option(value: value, recommended: recommended)
        }
    }

    var body: some View {
        RunsCard(tint: .orange) {
            Label(child ? "子任务在等待你的回答" : "等待你的回答", systemImage: "questionmark.bubble.fill")
                .font(.callout.weight(.medium)).foregroundStyle(.orange)
            ScrollView { MarkdownText(question) }.frame(maxHeight: 104)
            if options.count >= 2 {
                HStack(spacing: 8) {
                    ForEach(Array(options.enumerated()), id: \.offset) { _, option in
                        if option.recommended {
                            Button(option.value + " · 推荐") { answer(option.value) }
                                .buttonStyle(.borderedProminent).lineLimit(1)
                        } else {
                            Button(option.value) { answer(option.value) }
                                .buttonStyle(.bordered).lineLimit(1)
                        }
                    }
                    Button("跳过") { answer("跳过") }.buttonStyle(.borderless)
                }
                .controlSize(.small)
                .disabled(answering)
            }
            Text(options.count >= 2 ? "点选一个选项，或在下方输入自定义回答。" : "在下方输入回答后按 Return 发送。")
                .font(.caption).foregroundStyle(.secondary)
        }
    }

    private func answer(_ text: String) {
        answering = true
        Task {
            _ = await store.send(text)
            answering = false
        }
    }
}

private struct CompactionStatusCard: View {
    @Bindable var runs: RunsStore
    let job: CompactionJob

    var body: some View {
        RunsCard(tint: job.status == "failed" ? .red : .accentColor) {
            HStack(spacing: 8) {
                if job.status == "failed" {
                    Label("上下文压缩失败", systemImage: "exclamationmark.triangle.fill")
                        .font(.callout.weight(.medium)).foregroundStyle(.red)
                } else {
                    Label("正在压缩上下文", systemImage: "arrow.down.right.and.arrow.up.left")
                        .font(.callout.weight(.medium))
                    ProgressView().controlSize(.small)
                }
                Spacer()
                if job.status == "failed" {
                    Button("重试") { Task { await runs.retryCompaction() } }
                        .buttonStyle(.borderedProminent).controlSize(.small)
                }
            }
            if job.status == "failed", let error = job.lastError, !error.isEmpty {
                Text(error).font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
            }
        }
    }
}

// MARK: Blocked run actions

/// Raises the limits a paused run has reached, as `budgetExtension` does on the web.
struct BudgetResumeAction: View {
    let runs: RunsStore
    let run: RunView
    @State private var askingDuration = false
    @State private var seconds = ""

    private var detail: RunDetail? { runs.detail(run.id) }
    private var busy: Bool { runs.busy.contains("budget:" + run.id) }

    var body: some View {
        if run.waitReason == "BUDGET", let detail {
            if detail.waitKind == "duration" || detail.limitKind == "duration" {
                Button("增加运行时长…") { askingDuration = true }
                    .buttonStyle(.borderedProminent).disabled(busy)
                    .popover(isPresented: $askingDuration, arrowEdge: .top) { durationForm(detail) }
            } else {
                let plan = Self.plan(detail.budget ?? RunBudget())
                Button(busy ? "提交中…" : plan.label) { Task { await runs.extendBudget(detail, plan.value) } }
                    .buttonStyle(.borderedProminent).disabled(busy).help(plan.title)
            }
        }
    }

    private func durationForm(_ detail: RunDetail) -> some View {
        let value = Int(seconds.trimmingCharacters(in: .whitespaces)) ?? 0
        return VStack(alignment: .leading, spacing: 10) {
            Text("运行时长已达上限").font(.headline)
            if let limit = detail.budget?.maxDurationSec, limit > 0 {
                Text("当前上限为 \(RunsFormat.count(limit)) 秒。").font(.callout).foregroundStyle(.secondary)
            }
            TextField("增加运行时长（秒）", text: $seconds).textFieldStyle(.roundedBorder).frame(width: 220)
            if !seconds.isEmpty, value <= 0 {
                Text("请输入大于 0 的整数秒数").font(.caption).foregroundStyle(.red)
            }
            HStack {
                Spacer()
                Button("取消") { askingDuration = false }.keyboardShortcut(.cancelAction)
                Button("增加运行时长并继续") {
                    askingDuration = false
                    Task { await runs.extendBudget(detail, BudgetExtension(extraDurationSeconds: value)) }
                }
                .keyboardShortcut(.defaultAction).disabled(value <= 0)
            }
        }
        .padding(14)
    }

    static func plan(_ budget: RunBudget) -> (title: String, label: String, value: BudgetExtension) {
        var value = BudgetExtension()
        var titles: [String] = []
        var labels: [String] = []
        let used = (budget.usedInputTokens ?? 0) + (budget.usedOutputTokens ?? 0)
        let maxTokens = budget.maxTokens ?? 0
        if maxTokens > 0, used >= maxTokens {
            // The last call may have crossed the limit; go half a limit above what is used.
            let extra = used - maxTokens + (maxTokens + 1) / 2
            value.extraTokens = extra
            titles.append("Token 预算已用完")
            labels.append("\(RunsFormat.count(extra)) 个 token")
        }
        let maxCost = budget.maxCostUsd ?? 0
        let cost = budget.usedCostUsd ?? 0
        if maxCost > 0, cost >= maxCost {
            let extra = max((((cost - maxCost + maxCost / 2) * 100).rounded(.up)) / 100, 0.01)
            value.extraCostUsd = extra
            titles.append("费用预算已用完")
            labels.append("\(RunsFormat.usd(extra)) 费用上限")
        }
        if titles.isEmpty || (budget.usedModelCalls ?? 0) >= (budget.maxModelCalls ?? 0) {
            value.extraModelCalls = 10
            titles.insert("模型调用预算已用完", at: 0)
            labels.insert("10 次模型调用", at: 0)
        }
        return (titles.count == 1 ? titles[0] : "运行预算已用完", "增加 " + labels.joined(separator: "、"), value)
    }
}

/// Confirms the real outcome of a tool call whose result was lost; the tool is never retried.
struct ReconcileAction: View {
    let runs: RunsStore
    let run: RunView
    @State private var showing = false

    private var calls: [PendingCall] {
        if let known = runs.detail(run.id)?.unknownInvocations, !known.isEmpty { return known }
        return []
    }
    private var busy: Bool { runs.busy.contains { $0.hasPrefix("approval:" + run.id) } }

    var body: some View {
        if run.waitReason == "RECONCILIATION" {
            Button("核对调用…") { showing = true }
                .buttonStyle(.borderedProminent).disabled(busy)
                .popover(isPresented: $showing, arrowEdge: .top) { form }
        }
    }

    private var form: some View {
        VStack(alignment: .leading, spacing: 10) {
            Label("工具调用的结果未知", systemImage: "exclamationmark.triangle.fill").font(.headline).foregroundStyle(.orange)
            if calls.isEmpty {
                Text("未找到等待核对的工具调用；可在运行详情的轨迹中查看。").font(.callout).foregroundStyle(.secondary)
            }
            ForEach(Array(calls.enumerated()), id: \.offset) { _, call in
                VStack(alignment: .leading, spacing: 4) {
                    Text("工具 \(call.toolName) · 调用 \(call.invocationId ?? call.id ?? "未记录")")
                        .font(.system(.callout, design: .monospaced)).textSelection(.enabled)
                    if let arguments = call.arguments {
                        DisclosureGroup("参数") { CodeBlock(language: "json", text: arguments.pretty) }.font(.callout)
                    }
                }
            }
            Text("请核对实际结果。\(calls.count > 1 ? "决定将应用于以上所有调用。" : "")确认后继续运行，工具不会自动重试。")
                .font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            HStack {
                Spacer()
                Button("标记失败") { decide("reconcile_fail") }
                Button("标记成功") { decide("reconcile_success") }.buttonStyle(.borderedProminent)
            }
        }
        .padding(14)
        .frame(width: 420)
    }

    private func decide(_ decision: String) {
        showing = false
        Task { await runs.reconcile(run.id, session: run.sessionId, decision: decision) }
    }
}

// MARK: Follow-ups

private let followUpLabels = [
    "pending": "待处理", "starting": "正在派发", "applied": "已加入本轮", "dispatched": "已开始下一轮",
    "cancelled": "已撤回", "missed": "本轮已结束，未送达", "failed": "未能启动",
]

/// Messages queued for a run that is still working: steer the current turn or line up the next one.
struct FollowUpTray: View {
    @Bindable var runs: RunsStore
    let store: WorkspaceStore
    private var text: String { store.drafts[store.selection ?? ""] ?? "" }
    private var hasAttachments: Bool {
        WorkspacePanels.state(for: store)?.attachments.draft.isEmpty == false
    }
    @State private var target = ""
    @State private var showHistory = false

    private var waiting: [FollowUpItem] { runs.followUps.filter(\.pending) }
    private var finished: [FollowUpItem] { runs.followUps.filter { !$0.pending && $0.status != "cancelled" } }
    private var targets: [RunDetail] { store.blockedRun == nil ? runs.followUpTargets : [] }
    private var selected: RunDetail? { targets.first { $0.id == target } ?? (targets.count == 1 ? targets.first : nil) }

    var body: some View {
        if !waiting.isEmpty || !finished.isEmpty || !targets.isEmpty {
            RunsCard {
                ForEach(waiting) { FollowUpRow(runs: runs, item: $0) }
                if !finished.isEmpty {
                    DisclosureGroup(isExpanded: $showHistory) {
                        ForEach(finished) { FollowUpRow(runs: runs, item: $0) }
                    } label: {
                        Label("已处理消息 · \(finished.count)", systemImage: "tray.full").font(.caption).foregroundStyle(.secondary)
                    }
                }
                if !targets.isEmpty {
                    if hasAttachments {
                        Text("插话和排队仅支持文字。请移除附件，或等本轮结束后一起发送。")
                            .font(.callout).foregroundStyle(.secondary)
                    }
                    input
                }
            }
        }
    }

    private var input: some View {
        HStack(spacing: 8) {
            if targets.count > 1 {
                Picker("目标运行", selection: $target) {
                    Text("选择运行").tag("")
                    ForEach(targets) { Text($0.shortId).tag($0.id) }
                }
                .labelsHidden().controlSize(.small).fixedSize()
            }
            Spacer()
            Button("插话本轮") { send("steer") }
                .disabled(empty || selected?.status != "RUNNING").help("让当前这一轮立即看到这条消息")
            Button("排到下一轮") { send("next") }
                .disabled(empty || selected == nil).help("本轮结束后作为下一轮发送")
        }
        .controlSize(.small)
        .disabled(hasAttachments || runs.busy.contains("follow-up"))
    }

    private var empty: Bool { text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    private func send(_ mode: String) {
        guard let selected, !empty, !hasAttachments else { return }
        let content = text
        let key = store.selection ?? ""
        Task {
            if await runs.sendFollowUp(content, mode: mode, target: selected), store.drafts[key] == content {
                store.drafts[key] = nil
            }
        }
    }
}

private struct FollowUpRow: View {
    let runs: RunsStore
    let item: FollowUpItem
    @State private var editing = false
    @State private var text = ""

    private var saving: Bool { runs.busy.contains("follow-up:" + item.key) }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Text(item.mode == "steer" ? "插话本轮" : "下一轮").font(.caption.weight(.medium))
                    .padding(.horizontal, 6).padding(.vertical, 1).background(.quaternary, in: Capsule())
                Text(followUpLabels[item.status] ?? item.status).font(.caption).foregroundStyle(.secondary)
                Spacer()
                if item.pending, !editing {
                    Button("编辑") { text = item.content; editing = true }
                    Button("撤回") { Task { await runs.changeFollowUp(item, content: nil) } }
                }
            }
            .buttonStyle(.link).controlSize(.small).disabled(saving)
            if editing, item.pending {
                TextField("编辑待发消息", text: $text, axis: .vertical).textFieldStyle(.roundedBorder).lineLimit(2...6)
                HStack {
                    Spacer()
                    Button("取消编辑") { editing = false }
                    Button("保存") {
                        let next = text.trimmingCharacters(in: .whitespacesAndNewlines)
                        Task { if await runs.changeFollowUp(item, content: next) { editing = false } }
                    }
                    .buttonStyle(.borderedProminent)
                    .disabled(saving || text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
                .controlSize(.small)
            } else {
                Text(item.content).font(.callout).lineLimit(4).textSelection(.enabled)
            }
            if let detail = item.detail, !detail.isEmpty { Text(detail).font(.caption).foregroundStyle(.secondary) }
        }
    }
}

// MARK: Toolbar

/// Session-level actions that have no place in the transcript: compact, rewind, goal.
struct RunsToolbarMenu: View {
    let store: WorkspaceStore
    @Bindable var runs: RunsStore

    var body: some View {
        Menu {
            Button("压缩上下文", systemImage: "arrow.down.right.and.arrow.up.left") { Task { await runs.compact() } }
                .disabled(store.selection == nil || runs.compacting || runs.activeRoot != nil)
            Button("回滚上一轮对话…", systemImage: "arrow.uturn.backward") {
                if let run = runs.latestRoot { runs.rewind = RewindRequest(run: run, retry: false) }
            }
            .keyboardShortcut("z", modifiers: [.command, .shift, .option])
            .disabled(runs.latestRoot == nil || runs.activeRoot != nil)
            Divider()
            Button("设定持久目标…", systemImage: "target") { runs.editingGoal = true }
                .disabled(runs.goal?.open == true)
        } label: {
            Image(systemName: "ellipsis")
                .font(.system(size: 12, weight: .semibold))
                .foregroundStyle(.secondary)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle())
        }
        .accessibilityLabel("对话操作")
        .menuStyle(.button)
        .buttonStyle(NativeQuietButtonStyle())
        .menuIndicator(.hidden)
        .fixedSize()
        .help(runs.compacting ? "正在压缩上下文…" : "压缩上下文、回滚、持久目标")
    }
}
