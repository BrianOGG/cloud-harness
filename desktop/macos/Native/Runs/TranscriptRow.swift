import SwiftUI

/// One transcript message, plus the turn's tool calls before its reply and its actions after it.
struct TranscriptRow: View {
    let store: WorkspaceStore
    let runs: RunsStore
    let message: SessionMessage
    @State private var hovering = false

    private var run: RunDetail? { runs.detail(message.runId) }
    private var sameRun: [SessionMessage] { store.messages.filter { $0.runId != nil && $0.runId == message.runId } }
    /// The reply that ends a finished turn carries the turn's tool calls and actions.
    private var closesTurn: Bool {
        guard let run, run.parentId == nil, !run.active, message.role != "user" else { return false }
        return sameRun.last?.id == message.id
    }
    private var opensWork: Bool {
        guard let run, run.parentId == nil else { return false }
        return sameRun.first { $0.role != "user" }?.id == message.id
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if opensWork, let run { TurnWork(runs: runs, run: run) }
            content
            if closesTurn, let run { actions(run) }
        }
        .onHover { hovering = $0 }
    }

    @ViewBuilder private var content: some View {
        switch (message.role, message.kind) {
        case ("user", _):
            HStack {
                Spacer(minLength: 60)
                VStack(alignment: .trailing, spacing: 2) {
                    if message.kind == "steer" { Text("插话").font(.caption2).foregroundStyle(.secondary) }
                    Text(message.content).textSelection(.enabled)
                        .padding(.horizontal, 12).padding(.vertical, 8)
                        .background(.quinary, in: RoundedRectangle(cornerRadius: 12))
                }
            }
            .contextMenu {
                Button("拷贝") { RunsFormat.copy(message.content) }
                if let run, run.parentId == nil, runs.activeRoot == nil {
                    Button("回滚到此轮…") { runs.rewind = RewindRequest(run: run, retry: false) }
                }
            }
        case (_, "response"), (_, "question"):
            MarkdownText(message.content)
                .contextMenu { Button("拷贝") { RunsFormat.copy(message.content) } }
        case (_, "approval_requested"):
            Label(Self.approvalRequest(message.content), systemImage: "shield.lefthalf.filled")
                .font(.callout).foregroundStyle(.orange)
        case (_, "approval_decision"):
            Label(message.content == "deny" ? "已拒绝" : "已批准", systemImage: message.content == "deny" ? "xmark.shield" : "checkmark.shield")
                .font(.callout).foregroundStyle(message.content == "deny" ? .red : .green)
        case (_, "run_status"):
            Label(message.status == "failed" ? "运行失败" : message.status == "cancelled" ? "运行已取消" : "运行已完成",
                  systemImage: message.status == "failed" ? "xmark.octagon" : "checkmark.circle")
                .font(.callout).foregroundStyle(message.status == "failed" ? .red : .secondary)
        default:
            if !message.content.isEmpty {
                Text(message.content).font(.callout).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .center)
            }
        }
    }

    private func actions(_ run: RunDetail) -> some View {
        let reply = sameRun.filter { $0.role != "user" && ($0.kind == "response" || $0.kind == "question") }.map(\.content).joined(separator: "\n\n")
        return HStack(spacing: 10) {
            Button("拷贝回复", systemImage: "doc.on.doc") { RunsFormat.copy(reply.isEmpty ? (run.finalAnswer ?? "") : reply) }
                .help("拷贝回复")
            Button("重试本轮", systemImage: "arrow.clockwise") { runs.rewind = RewindRequest(run: run, retry: true) }
                .disabled(runs.activeRoot != nil).help("回滚并重试本轮")
            Button("运行详情", systemImage: "sidebar.trailing") { runs.inspect(run.id) }
                .help("在检查器中查看这次运行")
            if run.planMode == true, run.status == "COMPLETED", runs.reviewablePlan?.id != run.id {
                PlanHistoryButton(runs: runs, plan: run)
            }
            if let metrics = Self.metrics(run.budget) {
                Text(metrics).font(.caption).monospacedDigit().foregroundStyle(.secondary)
            }
            Spacer()
        }
        .labelStyle(.iconOnly).buttonStyle(.borderless).controlSize(.small)
        .foregroundStyle(.secondary)
        .opacity(hovering || run.id == runs.latestRoot?.id ? 1 : 0.55)
    }

    static func approvalRequest(_ content: String) -> String {
        if content.isEmpty { return "需要你的批准" }
        if let tool = content.split(separator: " ", maxSplits: 3).last, content.hasPrefix("Approval requested for ") {
            return "需要批准 " + tool
        }
        return "需要批准：" + content
    }

    /// Output tokens, generation speed and cache hit rate of the turn.
    static func metrics(_ budget: RunBudget?) -> String? {
        guard let budget else { return nil }
        let input = budget.usedInputTokens ?? 0, output = budget.usedOutputTokens ?? 0
        let cached = budget.usedCachedInputTokens ?? 0, latency = budget.usedModelLatencyMs ?? 0
        let hasCache = (budget.cacheReported == true || cached > 0) && input > 0
        var items: [String] = []
        if output > 0 { items.append("输出 \(RunsFormat.count(output))") }
        if output > 0, latency > 0 { items.append(String(format: "%.1f tok/s", Double(output) / (Double(latency) / 1000))) }
        if hasCache { items.append("缓存 " + RunsFormat.percent(Double(cached) / Double(input))) }
        return items.isEmpty ? nil : items.joined(separator: " · ")
    }
}

/// Reopens an older plan for review; a revision of it quotes its text.
private struct PlanHistoryButton: View {
    let runs: RunsStore
    let plan: RunDetail
    @State private var reviewing = false

    var body: some View {
        Button("评审这份计划", systemImage: "list.bullet.clipboard") { reviewing = true }
            .help("评审这份计划")
            .sheet(isPresented: $reviewing) { PlanReviewSheet(runs: runs, plan: plan) }
    }
}

/// The turn's tool calls, collapsed to one line until opened.
private struct TurnWork: View {
    let runs: RunsStore
    let run: RunDetail
    @State private var expanded = false

    var body: some View {
        let calls = runs.traces[run.id]?.calls ?? []
        Group {
            if !calls.isEmpty {
                DisclosureGroup(isExpanded: $expanded) {
                    VStack(alignment: .leading, spacing: 2) { ForEach(calls) { ToolCallRow(call: $0) } }
                        .padding(.leading, 4).padding(.top, 2)
                } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "wrench.and.screwdriver").imageScale(.small)
                        Text(label(calls)).lineLimit(1).truncationMode(.middle)
                        if run.status == "RUNNING" { ProgressView().controlSize(.mini) }
                    }
                    .font(.callout).foregroundStyle(.secondary)
                }
            }
        }
        .task(id: run.id) { await runs.loadTrace(run.id) }
    }

    private func label(_ calls: [TraceCall]) -> String {
        let failed = calls.filter { $0.result?.ok == false }.count
        let names = Array(NSOrderedSet(array: calls.map(\.name))).compactMap { $0 as? String }.prefix(3).joined(separator: "、")
        return "\(calls.count) 次工具调用" + (failed > 0 ? "（\(failed) 次失败）" : "") + " · " + names
    }
}
