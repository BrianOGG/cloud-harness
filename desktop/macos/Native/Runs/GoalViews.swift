import SwiftUI

private let goalStatusLabels = [
    "active": "进行中", "waiting": "等待你的操作", "paused": "已暂停", "blocked": "受阻",
    "budget_limited": "已到上限", "complete": "已完成", "cleared": "已清除",
]
private let goalVerdictLabels = ["met": "已满足", "not_met": "未满足", "impossible": "不可能完成"]
private let goalWaitLabels = [
    "wait_approval": "等待批准", "wait_user": "等待你的回答", "wait_budget": "等待补充预算",
    "wait_reconciliation": "等待核对工具结果", "wait_unknown": "等待处理",
    "server_restart": "服务重启后已暂停", "user_stop": "已手动停止",
]

/// The session's persistent goal: progress against its limits and the controls to steer it.
struct GoalCard: View {
    @Bindable var runs: RunsStore
    let goal: SessionGoal
    @AppStorage("nativeGoalCardExpanded") private var expanded = true
    @State private var editor: GoalEditorSheet.Mode?
    @State private var confirmingClear = false

    private var busy: Bool { runs.busy.contains("goal") }
    private var tint: Color {
        switch goal.status {
        case "complete": return .green
        case "blocked", "budget_limited": return .orange
        case "paused": return .secondary
        default: return .accentColor
        }
    }

    private var verdict: (verdict: String, reason: String, missing: [String]) {
        if let row = runs.goalRuns.last(where: { !($0.verdict ?? "").isEmpty }), let verdict = row.verdict {
            return (verdict, row.verdictReason ?? "", row.verdictMissing ?? [])
        }
        let text = goal.lastVerdict ?? ""
        for name in ["not_met", "met", "impossible"] where text.hasPrefix(name) {
            let rest = text.dropFirst(name.count).drop { $0 == ":" || $0 == " " }
            return (name, String(rest), [])
        }
        return ("", text, [])
    }

    var body: some View {
        RunsCard(tint: tint) {
            DisclosureGroup(isExpanded: $expanded) { detail.padding(.top, 6) } label: {
                HStack(spacing: 8) {
                    Image(systemName: "target").foregroundStyle(tint)
                    Text(goal.objective).font(.callout.weight(.medium)).lineLimit(expanded ? nil : 1)
                        .fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
                    Spacer()
                    if !expanded {
                        ProgressView(value: Double(min(goal.turnsUsed, goal.maxTurns)), total: Double(max(goal.maxTurns, 1)))
                            .frame(width: 60)
                        Text("\(goal.turnsUsed)/\(goal.maxTurns)").font(.caption).monospacedDigit().foregroundStyle(.secondary)
                    }
                    Text(goalStatusLabels[goal.status] ?? goal.status).font(.caption.weight(.medium))
                        .padding(.horizontal, 7).padding(.vertical, 2)
                        .background(tint.opacity(0.15), in: Capsule()).foregroundStyle(tint)
                }
            }
        }
        .sheet(item: $editor) { GoalEditorSheet(runs: runs, mode: $0) }
        .confirmationDialog("清除目标？", isPresented: $confirmingClear) {
            Button("确认清除", role: .destructive) {
                Task { await runs.perform("goal") { try await runs.clearGoal() } }
            }
            Button("取消", role: .cancel) {}
        } message: {
            Text("清除后目标停止续跑，并保留为“已清除”的结果。正在运行的回合不会被取消。")
        }
    }

    @ViewBuilder private var detail: some View {
        VStack(alignment: .leading, spacing: 8) {
            if goal.status == "budget_limited", goal.pauseReason == "goal_tokens" {
                Text("剩余 Token 不足，请提高上限后继续。").font(.callout).foregroundStyle(.secondary)
            }
            if let reason = goal.pauseReason, !reason.isEmpty, goal.status == "paused" || goal.status == "waiting" {
                Text(goalWaitLabels[reason] ?? reason).font(.caption).foregroundStyle(.secondary)
            }
            if let criteria = goal.successCriteria, !criteria.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    Text("完成标准").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                    Text(criteria).font(.callout).textSelection(.enabled)
                }
            }
            Grid(alignment: .leading, horizontalSpacing: 10, verticalSpacing: 4) {
                meter("轮次", goal.turnsUsed, goal.maxTurns) { String($0) }
                meter("时间", goal.secondsUsed, goal.maxSeconds, RunsFormat.seconds)
                meter("Token", goal.tokensUsed, goal.maxTokens, RunsFormat.tokens)
            }
            let info = verdict
            if !info.verdict.isEmpty || goal.status == "blocked" {
                VStack(alignment: .leading, spacing: 2) {
                    if !info.verdict.isEmpty {
                        Text("验证结果：" + (goalVerdictLabels[info.verdict] ?? info.verdict)).font(.callout.weight(.medium))
                        if !info.reason.isEmpty { Text(info.reason).font(.callout).foregroundStyle(.secondary) }
                    }
                    ForEach(info.missing, id: \.self) { Text("• " + $0).font(.callout).foregroundStyle(.secondary) }
                    if goal.status == "blocked", let blocker = goal.lastBlocker, !blocker.isEmpty {
                        Text("阻塞原因：" + blocker).font(.callout).foregroundStyle(.orange)
                    }
                }
                .textSelection(.enabled)
            }
            HStack(spacing: 8) {
                if goal.running {
                    Button(busy ? "正在暂停…" : "暂停") { Task { await runs.setGoalPaused(true) } }
                        .help("暂停不会停止正在运行的目标回合；普通停止按钮仍可结束当前运行。")
                }
                if goal.status == "paused" || goal.status == "blocked" {
                    Button(busy ? "正在继续…" : "继续") { Task { await runs.setGoalPaused(false) } }.buttonStyle(.borderedProminent)
                }
                if goal.status == "budget_limited" {
                    Button("提高上限并继续") { editor = .limits }.buttonStyle(.borderedProminent)
                }
                if goal.open { Button("编辑") { editor = .edit } }
                if goal.open || goal.status == "complete" { Button("清除目标") { confirmingClear = true } }
                if goal.status == "complete" { Button("新目标") { runs.editingGoal = true }.buttonStyle(.borderedProminent) }
                Spacer()
                if let run = goal.lastRunId, !run.isEmpty {
                    Button("查看最近运行") { runs.inspect(run) }.buttonStyle(.link)
                }
            }
            .controlSize(.small).disabled(busy)
        }
    }

    private func meter(_ label: String, _ used: Int, _ limit: Int, _ format: @escaping (Int) -> String) -> some View {
        let ratio = limit > 0 ? Double(used) / Double(limit) : 0
        return GridRow {
            Text(label).font(.caption).foregroundStyle(.secondary)
            ProgressView(value: min(1, ratio)).tint(ratio >= 0.8 ? .orange : .accentColor)
            Text(format(used) + " / " + format(limit)).font(.caption).monospacedDigit()
                .foregroundStyle(ratio >= 0.8 ? .orange : .secondary).gridColumnAlignment(.trailing)
        }
    }
}

/// Creates a goal, edits it, or raises its limits.
struct GoalEditorSheet: View {
    enum Mode: String, Identifiable {
        case create, edit, limits
        var id: String { rawValue }
    }

    let runs: RunsStore
    let mode: Mode
    @Environment(\.dismiss) private var dismiss
    @State private var objective = ""
    @State private var criteria = ""
    @State private var turns = ""
    @State private var minutes = ""
    @State private var tokens = ""
    /// Limit fields as loaded, to tell an untouched field from an edited one.
    @State private var loaded: [String: String] = [:]
    @State private var attempted = false
    @State private var busy = false
    @State private var failure = ""

    private var goal: SessionGoal? { mode == .create ? nil : runs.goal }

    private struct Checked {
        var errors: [String: String] = [:]
        var values: [String: Any] = [:]
    }

    private var checked: Checked {
        var result = Checked()
        let above = mode == .limits
        if mode != .limits {
            if objective.count > 4000 { result.errors["objective"] = "目标最多 4000 字" }
            if objective.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { result.errors["objective"] = "请填写目标" }
            if criteria.count > 4000 { result.errors["criteria"] = "完成标准最多 4000 字" }
        }
        func whole(_ text: String) -> Int? {
            let trimmed = text.trimmingCharacters(in: .whitespaces)
            return trimmed.allSatisfy(\.isNumber) ? Int(trimmed) : nil
        }
        // An untouched field stands for the stored limit, which the form may show rounded: it is
        // checked as stored and not sent back.
        let goal = goal
        func kept(_ key: String, _ text: String) -> Bool { goal != nil && loaded[key] == text }
        if kept("max_turns", turns), let goal {
            if above, goal.maxTurns <= goal.turnsUsed { result.errors["turns"] = "轮次上限必须高于已用 \(goal.turnsUsed)" }
        } else if !turns.trimmingCharacters(in: .whitespaces).isEmpty {
            if let value = whole(turns), (1...200).contains(value) {
                if above, let goal, value <= goal.turnsUsed { result.errors["turns"] = "轮次上限必须高于已用 \(goal.turnsUsed)" }
                else { result.values["max_turns"] = value }
            } else { result.errors["turns"] = "轮次上限为 1–200" }
        }
        if kept("max_seconds", minutes), let goal {
            if above, goal.maxSeconds <= goal.secondsUsed { result.errors["minutes"] = "时间上限必须高于已用 \(RunsFormat.seconds(goal.secondsUsed))" }
        } else if !minutes.trimmingCharacters(in: .whitespaces).isEmpty {
            if let value = whole(minutes), (1...1440).contains(value) {
                if above, let goal, value * 60 <= goal.secondsUsed { result.errors["minutes"] = "时间上限必须高于已用 \(RunsFormat.seconds(goal.secondsUsed))" }
                else { result.values["max_seconds"] = value * 60 }
            } else { result.errors["minutes"] = "时间上限为 1–1440 分钟" }
        }
        if kept("max_tokens", tokens), let goal {
            if above, goal.maxTokens <= goal.tokensUsed { result.errors["tokens"] = "Token 上限必须高于已用 \(RunsFormat.tokens(goal.tokensUsed))" }
        } else if !tokens.trimmingCharacters(in: .whitespaces).isEmpty {
            if let value = RunsFormat.parseTokens(tokens), (10_000...50_000_000).contains(value) {
                if above, let goal, value <= goal.tokensUsed { result.errors["tokens"] = "Token 上限必须高于已用 \(RunsFormat.tokens(goal.tokensUsed))" }
                else { result.values["max_tokens"] = value }
            } else { result.errors["tokens"] = "Token 上限为 1 万–5000 万" }
        }
        return result
    }

    private var title: String {
        switch mode {
        case .create: return "设定持久目标"
        case .edit: return "编辑目标"
        case .limits: return "提高上限并继续"
        }
    }

    var body: some View {
        let errors = attempted ? checked.errors : [:]
        VStack(alignment: .leading, spacing: 0) {
            Label(title, systemImage: "target").font(.system(size: 17, weight: .semibold)).padding(.horizontal, 20).padding(.top, 18)
            Form {
                if mode != .limits {
                    Section {
                        VStack(alignment: .leading, spacing: 5) {
                            TextField("目标", text: $objective, prompt: Text("描述要完成的结果"), axis: .vertical).lineLimit(4...8)
                                .formField("目标")
                            note("\(objective.count)/4000", errors["objective"])
                        }
                        VStack(alignment: .leading, spacing: 5) {
                            TextField("完成标准", text: $criteria, prompt: Text("可选。每行一条；系统会分别检查"), axis: .vertical).lineLimit(3...6)
                                .formField("完成标准")
                            note("每行会作为一条独立标准检查", errors["criteria"])
                        }
                    }
                }
                Section("上限") {
                    VStack(alignment: .leading, spacing: 5) {
                        TextField("轮次上限", text: $turns, prompt: Text("20"))
                            .formField("轮次上限")
                        note("1–200 轮" + (mode == .limits && goal != nil ? "；需高于已用 \(goal!.turnsUsed)" : ""), errors["turns"])
                    }
                    VStack(alignment: .leading, spacing: 5) {
                        TextField("时间上限（分钟）", text: $minutes, prompt: Text("120"))
                            .formField("时间上限（分钟）")
                        note("1–1440 分钟" + (mode == .limits && goal != nil ? "；已用 \(RunsFormat.seconds(goal!.secondsUsed))" : ""), errors["minutes"])
                    }
                    VStack(alignment: .leading, spacing: 5) {
                        TextField("Token 上限", text: $tokens, prompt: Text("200 万"))
                            .formField("Token 上限")
                        note("1 万–5000 万，可写“200 万”" + (mode == .limits && goal != nil ? "；已用 \(RunsFormat.tokens(goal!.tokensUsed))" : ""), errors["tokens"])
                    }
                }
                Text("按预估输入限制生成量，单次请求的实际用量可能超出上限。").font(.caption).foregroundStyle(.secondary)
                if !failure.isEmpty {
                    Label(failure, systemImage: "exclamationmark.triangle.fill").foregroundStyle(.red).font(.callout)
                }
            }
            .formStyle(.grouped)
            Divider()
            HStack {
                if mode == .create {
                    Text("开始后会持续检查进度；不会代替你批准任何操作。").font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                Button("取消") { dismiss() }.keyboardShortcut(.cancelAction).disabled(busy)
                Button(busy ? (mode == .create ? "正在开始…" : "正在保存…") : mode == .create ? "开始目标" : mode == .limits ? "保存并继续" : "保存目标") { save() }
                    .buttonStyle(.borderedProminent).keyboardShortcut(.defaultAction)
                    .disabled(busy || (mode != .limits && objective.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty))
            }
            .padding(12)
        }
        .workspaceSheet(width: 540, height: mode == .limits ? 356 : 596)
        .onAppear(perform: load)
    }

    private func note(_ hint: String, _ error: String?) -> some View {
        Text(error ?? hint).font(.caption).foregroundStyle(error == nil ? AnyShapeStyle(.secondary) : AnyShapeStyle(.red))
    }

    private func load() {
        guard let goal else { return }
        objective = goal.objective
        criteria = goal.successCriteria ?? ""
        turns = String(goal.maxTurns)
        minutes = String(Int((Double(goal.maxSeconds) / 60).rounded()))
        tokens = RunsFormat.tokens(goal.maxTokens)
        loaded = ["max_turns": turns, "max_seconds": minutes, "max_tokens": tokens]
    }

    private func save() {
        attempted = true
        failure = ""
        let result = checked
        guard result.errors.isEmpty else { return }
        var body = result.values
        if mode != .limits {
            body["objective"] = objective.trimmingCharacters(in: .whitespacesAndNewlines)
            let standard = criteria.trimmingCharacters(in: .whitespacesAndNewlines)
            if mode == .edit || !standard.isEmpty { body["success_criteria"] = standard }
        }
        if let goal { body["version"] = goal.version }
        busy = true
        Task {
            defer { busy = false }
            do {
                if mode == .create { try await runs.createGoal(body) } else { try await runs.patchGoal(body, resume: mode == .limits) }
                dismiss()
            } catch let error as APIError where error.status == 409 {
                failure = error.message.contains("已达上限") ? error.message : "目标已被更新，请刷新后重试"
                await runs.reloadGoal()
            } catch {
                failure = error.localizedDescription
            }
        }
    }
}
