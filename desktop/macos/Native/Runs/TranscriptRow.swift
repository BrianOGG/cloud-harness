import SwiftUI

/// One transcript message, plus the turn's tool calls before its reply and its actions after it.
struct TranscriptRow: View {
    let runs: RunsStore
    let message: SessionMessage
    let sameRun: [SessionMessage]
    var showRewind = true
    @State private var copiedAt: Date?
    @State private var hovering = false
    @FocusState private var actionFocused: Bool
    @Environment(\.accessibilityVoiceOverEnabled) private var voiceOver
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.messageRoot) private var messageRoot

    private var run: RunDetail? { runs.detail(message.runId) }

    var body: some View {
        // Anchor work and actions to the visible replies, including turns
        // with only tool activity and no final assistant message.
        let first = sameRun.first(where: \.isReply) ?? sameRun.first { $0.role != "user" }
        let last = sameRun.last(where: \.isReply) ?? first
        if message.role == "user" || message.id == first?.id || !message.isWorkEvent {
            VStack(alignment: .leading, spacing: 10) {
                if message.id == first?.id {
                    TurnWork(runs: runs, run: run, approvals: run?.waitReason == "APPROVAL" ? [] : ApprovalRecord.history(sameRun))
                }
                if message.kind == "response", run?.status == "COMPLETED",
                   let last, last.kind == "response", message.id != last.id {
                    if last.id != "msg_answer_" + (message.runId ?? "") || last.content != message.content {
                        DisclosureGroup("查看过程回复") { content }
                            .font(.callout)
                    }
                } else {
                    content
                }
                if message.id == last?.id, let run, run.parentId == nil, !run.active {
                    actions(run)
                        .focused($actionFocused)
                        .opacity(hovering || actionFocused || voiceOver || copiedAt != nil ? 1 : 0)
                }
            }
            .contentShape(Rectangle())
            .onHover { hovering = $0 }
        }
    }

    @ViewBuilder private var content: some View {
        switch (message.role, message.kind) {
        case ("user", _):
            HStack {
                Spacer(minLength: 60)
                VStack(alignment: .trailing, spacing: 2) {
                    if message.kind == "steer" { Text("插话").font(.caption2).foregroundStyle(.secondary) }
                    let parts = message.content.components(separatedBy: "\n\n")
                    let labels = (parts.last ?? "").components(separatedBy: "\n")
                    let attached = parts.count > 1 && labels.allSatisfy { $0.hasPrefix("图片 · ") || $0.hasPrefix("文件 · ") }
                    if attached {
                        ForEach(Array(labels.enumerated()), id: \.offset) { _, label in
                            Label(label, systemImage: label.hasPrefix("图片") ? "photo" : "doc")
                                .font(.callout).padding(6).background(.quaternary, in: Capsule())
                        }
                        HStack {
                            ForEach(Array(runs.thumbnails(for: message.runId ?? "").enumerated()), id: \.offset) { _, image in
                                Image(nsImage: image).resizable().scaledToFit().frame(width: 36, height: 36)
                            }
                        }
                    }
                    let prompt = attached ? parts.dropLast().joined(separator: "\n\n") : message.content
                    Text(MessageLinks.detect(in: AttributedString(prompt), root: messageRoot)).textSelection(.enabled)
                        .font(.system(size: 13.5))
                        .padding(.horizontal, 13).padding(.vertical, 8)
                        .background(NativeDesign.subtleFill(colorScheme: colorScheme), in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                    HStack(spacing: 7) {
                        if let date = SettingsFormat.date(message.createdAt) {
                            Text(date.formatted(date: .abbreviated, time: .shortened))
                        }
                        if showRewind, let run, run.parentId == nil, sameRun.first(where: { $0.role == "user" })?.id == message.id {
                            Button("回滚", systemImage: "arrow.uturn.backward") {
                                runs.rewind = RewindRequest(run: run, retry: false)
                            }
                            .labelStyle(.iconOnly)
                            .accessibilityLabel("回滚到此轮")
                            .buttonStyle(NativeQuietButtonStyle())
                            .disabled(runs.activeRoot != nil)
                            .focused($actionFocused)
                            .help("回滚到此轮…")
                        }
                    }
                    .font(.system(size: 11)).foregroundStyle(.secondary)
                    .padding(.trailing, 5)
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
        case (_, "approval_requested"), (_, "approval_decision"):
            EmptyView()
        case (_, "run_status"):
            if !message.isWorkEvent && run?.id != runs.latestRoot?.id {
                let failed = message.outcome == "failed"
                Label(failed ? "运行失败" : "运行已停止", systemImage: failed ? "xmark.octagon" : "stop.circle")
                    .font(.callout).foregroundStyle(failed ? .red : .secondary)
            }
        default:
            if !message.content.isEmpty {
                Text(message.content).font(.callout).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .center)
            }
        }
    }

    private func actions(_ run: RunDetail) -> some View {
        let reply = sameRun.filter { $0.role != "user" && ($0.kind == "response" || $0.kind == "question") }.map(\.content).joined(separator: "\n\n")
        return HStack(spacing: 4) {
            Button("拷贝回复", systemImage: copiedAt == nil ? "doc.on.doc" : "checkmark") {
                if RunsFormat.copy(reply.isEmpty ? (run.finalAnswer ?? "") : reply) {
                    copiedAt = Date()
                }
            }
            .help(copiedAt == nil ? "拷贝回复" : "已拷贝")
            .task(id: copiedAt) {
                guard copiedAt != nil else { return }
                try? await Task.sleep(for: .milliseconds(1500))
                if !Task.isCancelled { copiedAt = nil }
            }
            Button("重试本轮", systemImage: "arrow.clockwise") { runs.rewind = RewindRequest(run: run, retry: true) }
                .disabled(runs.activeRoot != nil).help("回滚并重试本轮")
            Button("运行详情", systemImage: "list.bullet.rectangle") { runs.inspect(run.id) }
                .help("在工作台查看运行详情")
            if run.planMode == true, run.status == "COMPLETED", runs.reviewablePlan?.id != run.id {
                PlanHistoryButton(runs: runs, plan: run)
            }
            if let metrics = Self.metrics(run.budget) {
                Text(metrics).font(.system(size: 10)).monospacedDigit().foregroundStyle(.secondary).padding(.leading, 4)
            }
            Spacer()
        }
        .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle()).controlSize(.small)
        .font(.system(size: 11))
        .foregroundStyle(.secondary)
    }

    /// Output tokens, generation speed and cache hit rate of the turn.
    static func metrics(_ budget: RunBudget?) -> String? {
        guard let budget else { return nil }
        let reply = budget.replyUsage
        let input = reply?.input ?? budget.usedInputTokens ?? 0
        let output = reply?.output ?? budget.usedOutputTokens ?? 0
        let cached = reply?.cached ?? budget.usedCachedInputTokens ?? 0
        let latency = reply?.latency ?? budget.usedModelLatencyMs ?? 0
        let hasCache = ((reply?.cacheReported ?? budget.cacheReported) == true || cached > 0) && input > 0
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

private extension SessionMessage {
    var isReply: Bool { role != "user" && !isWorkEvent }
    var outcome: String { (status == "recorded" ? content : status).lowercased() }
    var isWorkEvent: Bool {
        kind == "approval_requested" || kind == "approval_decision" || (kind == "run_status" && outcome == "completed")
    }
}

private struct ApprovalRecord: Identifiable {
    let id: String
    var operation = ""
    var decision: String?

    var label: String {
        switch decision {
        case "deny", "denied": "已拒绝"
        case "approve", "approved": "已批准"
        case "expired": "已过期"
        case "cancelled", "canceled": "已取消"
        default: "审批记录"
        }
    }

    static func history(_ messages: [SessionMessage]) -> [Self] {
        // Both projections share msg_approval_<id>. Avoid pairing by position
        // when requests overlap or only part of the history is loaded.
        var order: [String] = []
        var records: [String: Self] = [:]
        for event in messages where event.kind == "approval_requested" || event.kind == "approval_decision" {
            let request = event.kind == "approval_requested"
            let suffix = request ? "_requested" : "_decision"
            let key = event.id.hasSuffix(suffix) ? String(event.id.dropLast(suffix.count)) : event.id
            if records[key] == nil { order.append(key) }
            var record = records[key] ?? Self(id: key)
            if request {
                record.operation = event.content.replacingOccurrences(of: "Approval requested for ", with: "", options: .anchored)
            } else {
                record.decision = event.content
            }
            records[key] = record
        }
        return order.compactMap { records[$0] }
    }
}

/// Live approval controls stay in the composer when this history is collapsed.
private struct TurnWork: View {
    let runs: RunsStore
    let run: RunDetail?
    let approvals: [ApprovalRecord]
    @State private var expanded = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let calls = run.flatMap { runs.traces[$0.id]?.calls } ?? []
        VStack(alignment: .leading, spacing: 8) {
            if !calls.isEmpty || !approvals.isEmpty {
                Button {
                    withAnimation(reduceMotion ? nil : .easeOut(duration: 0.14)) { expanded.toggle() }
                } label: {
                    HStack(spacing: 7) {
                        Image(systemName: "chevron.right")
                            .font(.system(size: 10, weight: .medium))
                            .rotationEffect(.degrees(expanded ? 90 : 0))
                        Text(label(calls))
                        if run?.status == "RUNNING" { ProgressView().controlSize(.mini) }
                    }
                    .font(.system(size: 11))
                    .foregroundStyle(.secondary)
                    .padding(.vertical, 4)
                    .padding(.horizontal, 6)
                }
                .buttonStyle(NativeQuietButtonStyle())
                .padding(.leading, -6)
                .help(expanded ? "收起运行过程" : "展开运行过程")
                .accessibilityValue(expanded ? "已展开" : "已折叠")
                if expanded {
                    history(calls)
                        .padding(.leading, 16)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        }
        .task(id: run?.id) {
            if let run { await runs.loadTrace(run.id) }
        }
    }

    private func history(_ calls: [TraceCall]) -> some View {
        // The API has no shared call ID. Only attach a decision to an exact,
        // unambiguous command match; preserve repeated and legacy records separately.
        let commands = calls.compactMap { $0.name == "run_command" ? $0.arguments?["command"] : nil }
        let counts = Dictionary(grouping: commands, by: { $0 })
        let records = Dictionary(grouping: approvals, by: \.operation)
        let matched = records.filter { !$0.key.isEmpty && $0.value.count == 1 && counts[$0.key]?.count == 1 }
        let remaining = approvals.filter { matched[$0.operation] == nil }
        return VStack(alignment: .leading, spacing: 8) {
            ForEach(calls) { call in
                let command = call.name == "run_command" ? call.arguments?["command"] : nil
                ToolCallRow(call: call, runStatus: run?.status, approval: command.flatMap { matched[$0]?.first?.label })
                if let data = call.result?.data, let output = data["stdout"] ?? data["content"] ?? data["output"], !output.isEmpty {
                    CodeBlock(language: "", text: String(output.suffix(800)))
                }
            }
            if !remaining.isEmpty && !calls.isEmpty { Divider() }
            ForEach(remaining) { record in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(record.label).font(.callout).foregroundStyle(.secondary).fixedSize()
                    Text(record.operation).font(.system(.callout, design: .monospaced)).textSelection(.enabled)
                }
            }
        }
    }

    private func label(_ calls: [TraceCall]) -> String {
        let failed = calls.filter { $0.result?.ok == false || $0.status.lowercased() == "failed" }.count
        var parts: [String] = []
        if !calls.isEmpty { parts.append("\(calls.count) 次工具调用") }
        if failed > 0 { parts.append("\(failed) 次失败") }
        if !approvals.isEmpty { parts.append("\(approvals.count) 条审批记录") }
        return parts.joined(separator: " · ")
    }
}
