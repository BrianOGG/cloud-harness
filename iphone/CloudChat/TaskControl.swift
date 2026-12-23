import SwiftUI

struct FollowUp: Decodable, Identifiable {
    let id, runId, sessionId, mode, content, status: String
    let revision: Int
    var open: Bool { status == "pending" || status == "starting" }
}

struct Budget: Decodable {
    let maxModelCalls, usedModelCalls, maxTokens, usedInputTokens, usedOutputTokens: Int?
    let maxCostUsd, usedCostUsd: Double?
}

struct Goal: Decodable {
    struct Edit: Encodable {
        var objective, successCriteria: String?
        var maxTurns, maxSeconds, maxTokens, version: Int?
    }

    let objective: String
    let successCriteria: String?
    let status: String
    let maxTurns, maxSeconds, maxTokens, turnsUsed, secondsUsed, tokensUsed, version: Int
    let lastBlocker: String?
    let lastVerdict: String?

    var open: Bool { status != "complete" && status != "cleared" }
    var running: Bool { status == "active" || status == "waiting" }
    var progress: Double {
        [Double(turnsUsed) / Double(max(1, maxTurns)), Double(secondsUsed) / Double(max(1, maxSeconds)),
         Double(tokensUsed) / Double(max(1, maxTokens))].max() ?? 0
    }
    var label: String {
        switch status {
        case "active": "进行中"
        case "waiting": "等待处理"
        case "paused": "已暂停"
        case "blocked": "受阻"
        case "budget_limited": "已达上限"
        case "complete": "已完成"
        default: "已清除"
        }
    }
}

extension View {
    /// Uses the large iPad sheet where the system offers one.
    @ViewBuilder func pageSized() -> some View {
        if #available(iOS 18, *) { presentationSizing(.page) } else { self }
    }
}

struct GoalTurn: Decodable {
    let runId, trigger: String
    let seq: Int
    var label: String {
        switch trigger {
        case "start": "开始持久目标"
        case "wrap_up": "收尾总结"
        default: "目标续跑 #\(seq)"
        }
    }
}

struct RewindPreview: Decodable {
    struct File: Decodable { let path, status: String }
    let truncatedTurns: Int
    let hasCodeChanges: Bool
    let changedFiles: [File]?
    let changedFilesTotal: Int?
}

extension Run {
    /// Raises every limit the run has reached; token and cost limits go half a limit above current use.
    var topUp: (label: String, fields: [String: Double]) {
        if waitKind == "duration" { return ("延长 30 分钟", ["extra_duration_seconds": 1800]) }
        var fields: [String: Double] = [:]
        var labels: [String] = []
        let tokens = (budget?.usedInputTokens ?? 0) + (budget?.usedOutputTokens ?? 0)
        if let limit = budget?.maxTokens, limit > 0, tokens >= limit {
            let extra = tokens - limit + (limit + 1) / 2
            fields["extra_tokens"] = Double(extra)
            labels.append("\(extra.formatted(.number.notation(.compactName))) Token")
        }
        if let limit = budget?.maxCostUsd, limit > 0, let cost = budget?.usedCostUsd, cost >= limit {
            let extra = max(((cost - limit + limit / 2) * 100).rounded(.up) / 100, 0.01)
            fields["extra_cost_usd"] = extra
            labels.append(extra.formatted(.currency(code: "USD")))
        }
        if fields.isEmpty || (budget?.usedModelCalls ?? 0) >= (budget?.maxModelCalls ?? 0) {
            fields["extra_model_calls"] = 10
            labels.insert("10 次调用", at: 0)
        }
        return ("增加 " + labels.joined(separator: "、"), fields)
    }
}

struct BudgetCard: View {
    let run: Run
    let chat: Chat

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Label(run.waitKind == "duration" ? "运行时长已用完" : "运行预算已用完", systemImage: "gauge.with.dots.needle.100percent")
                .font(.headline).foregroundStyle(Color.primary, Color.orange)
            HStack(spacing: 12) {
                Button(role: .destructive) { Task { await chat.stop() } } label: {
                    Text("停止").frame(maxWidth: .infinity)
                }
                .buttonStyle(.bordered)
                Button { Task { await chat.extend(run) } } label: {
                    Text(run.topUp.label).lineLimit(1).minimumScaleFactor(0.8).frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent).tint(.cloudBlue).foregroundStyle(Color.cloudPaper)
            }
            .controlSize(.large)
            .disabled(chat.busy || !chat.ready)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(16)
        .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 20))
    }
}

struct FollowUpStrip: View {
    let chat: Chat

    var body: some View {
        if let recovered = chat.recoveredFollowUpDraft {
            HStack(spacing: 12) {
                Button("恢复已撤回的草稿") {
                    guard chat.draft.isEmpty else { return }
                    chat.draft = recovered
                    chat.recoveredFollowUpDraft = nil
                }
                .disabled(!chat.draft.isEmpty || chat.busy)
                CopyControl(label: "复制已撤回的草稿", value: recovered)
            }
            .font(.footnote)
        }
        if chat.followUpSyncFailed {
            Label("补充消息暂未同步", systemImage: "arrow.clockwise")
                .font(.footnote)
                .foregroundStyle(.secondary)
        }
        ForEach(chat.followUps.filter(\.open)) { item in
            HStack(spacing: 10) {
                Image(systemName: item.mode == "next" ? "clock" : "arrow.turn.down.right")
                    .font(.footnote.weight(.semibold)).foregroundStyle(Color.cloudBlue)
                    .accessibilityLabel(item.mode == "next" ? "下一轮发送" : "插话")
                Button {
                    Task { await chat.withdraw(item, edit: true) }
                } label: {
                    Text(verbatim: item.content).font(.subheadline).lineLimit(1)
                        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityHint("撤回并重新编辑")
                .disabled(!chat.draft.isEmpty || chat.recoveredFollowUpDraft != nil)
                Button("撤回", systemImage: "xmark") { Task { await chat.withdraw(item) } }
                    .labelStyle(.iconOnly).font(.footnote.weight(.semibold)).foregroundStyle(.secondary)
                    .frame(width: 44, height: 44).contentShape(Rectangle())
            }
            .padding(.leading, 14)
            .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 16))
            .transition(.move(edge: .bottom).combined(with: .opacity))
            .disabled(chat.busy)
        }
    }
}

private struct Ring: View {
    let value: Double
    let active: Bool

    var body: some View {
        Circle().stroke(Color.primary.opacity(0.1), lineWidth: 3)
            .overlay {
                Circle().trim(from: 0, to: min(1, max(0.03, value)))
                    .stroke(active ? Color.cloudBlue : .secondary, style: StrokeStyle(lineWidth: 3, lineCap: .round))
                    .rotationEffect(.degrees(-90))
            }
            .frame(width: 20, height: 20)
            .accessibilityHidden(true)
    }
}

struct GoalBar: View {
    let chat: Chat
    var placeholder = false
    @State private var editing = false
    @State private var showingResult = false

    var body: some View {
        Group {
            if let goal = chat.goal, goal.open {
                Button { editing = true } label: {
                    HStack(spacing: 10) {
                        Ring(value: goal.progress, active: goal.running)
                        Text(verbatim: goal.objective).font(.subheadline.weight(.medium)).lineLimit(1)
                        Spacer(minLength: 4)
                        Text(goal.label).font(.caption.weight(.medium)).foregroundStyle(.secondary).fixedSize()
                    }
                    .padding(.horizontal, 14).frame(minHeight: 44)
                    .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 16))
                    .contentShape(Rectangle())
                }
                .buttonStyle(CloudPress())
                .accessibilityHint("查看或调整持久目标")
            } else if let goal = chat.goal, goal.status == "complete", !placeholder {
                Button { showingResult = true } label: {
                    HStack(spacing: 8) {
                        Label("目标已完成", systemImage: "checkmark.circle").fixedSize()
                        Text(verbatim: goal.objective).lineLimit(1).foregroundStyle(.secondary)
                        Spacer(minLength: 0)
                        Image(systemName: "chevron.right").foregroundStyle(.secondary)
                    }
                    .font(.subheadline).padding(.horizontal, 14).frame(minHeight: 44)
                    .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 16))
                }
                .buttonStyle(CloudPress())
                .accessibilityHint("查看目标和验证结果")
                .sheet(isPresented: $showingResult) {
                    NavigationStack {
                        List {
                            Section("持久目标") {
                                Text(verbatim: goal.objective)
                                LabeledContent("轮次", value: "\(goal.turnsUsed) / \(goal.maxTurns)")
                            }
                            if let verdict = goal.lastVerdict, !verdict.isEmpty {
                                Section("验证结果") {
                                    Text(verbatim: verdict.replacingOccurrences(of: #"^met:\s*"#, with: "已满足：", options: .regularExpression))
                                }
                            }
                            if let last = chat.goalTurns.values.max(by: { $0.seq < $1.seq }) {
                                DisclosureGroup("运行详情") {
                                    Text(verbatim: last.runId).font(.footnote.monospaced()).textSelection(.enabled)
                                }
                            }
                        }
                        .navigationTitle("目标已完成")
                        .navigationBarTitleDisplayMode(.inline)
                        .toolbar { Button("关闭") { showingResult = false } }
                    }
                    .presentationDetents([.medium, .large])
                }
            } else if placeholder {
                Button { editing = true } label: {
                    Label("设定持久目标", systemImage: "scope").font(.subheadline.weight(.medium))
                        .frame(maxWidth: .infinity, minHeight: 44)
                        .background(Color.cloudBlue.opacity(0.09), in: RoundedRectangle(cornerRadius: 16))
                }
                .buttonStyle(CloudPress())
            }
        }
        .sheet(isPresented: $editing) { GoalSheet(chat: chat) { editing = false } }
    }
}

struct GoalSheet: View {
    let chat: Chat
    let close: () -> Void
    @State private var objective = ""
    @State private var criteria = ""
    @State private var turns = 20
    @State private var hours = 2
    @State private var tokens = 2
    @State private var action = SettingsAction()
    @State private var clearing = false
    @Environment(\.dynamicTypeSize) private var typeSize
    @ScaledMetric(relativeTo: .subheadline) private var fieldLabelWidth = 64
    private var goal: Goal? { chat.goal.flatMap { $0.open ? $0 : nil } }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 8) {
                    if let goal { status(goal) }
                    goalField("目标", hint: "要完成什么", text: $objective, lines: 6)
                    goalField("完成条件", hint: "怎样算完成（可选）", text: $criteria, lines: 4)
                    VStack(spacing: 0) {
                        dial("轮次", symbol: "repeat", value: $turns, range: 1...200, step: 5, unit: "轮")
                        Divider().padding(.leading, 14)
                        dial("时长", symbol: "clock", value: $hours, range: 1...24, step: 1, unit: "小时")
                        Divider().padding(.leading, 14)
                        dial("Token", symbol: "number", value: $tokens, range: 1...50, step: 1, unit: "百万")
                    }
                    .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 18))
                }
                .padding(.horizontal, 20)
                .padding(.vertical, 8)
            }
            .scrollDismissesKeyboard(.interactively)
            .background(Color.cloudPaper)
            .navigationTitle("持久目标")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("关闭", action: close) }
                ToolbarItem(placement: .confirmationAction) {
                    Button(goal == nil ? "开始" : "保存") { save() }
                        .disabled(objective.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .settingsAction(action)
            .alert("操作未完成", isPresented: Binding(get: { action.failure != nil }, set: { _ in action.failure = nil })) {
                Button("好", role: .cancel) {}
            } message: { Text(action.failure ?? "") }
            .confirmationDialog("清除这个目标？", isPresented: $clearing, titleVisibility: .visible) {
                Button("清除目标", role: .destructive) { act("clear") }
            }
            .onChange(of: goal != nil, initial: true) {
                guard let goal else { return }
                objective = goal.objective
                criteria = goal.successCriteria ?? ""
                turns = goal.maxTurns
                hours = max(1, goal.maxSeconds / 3600)
                tokens = max(1, goal.maxTokens / 1_000_000)
            }
        }
        .presentationDetents([.large])
    }

    private func goalField(_ title: String, hint: String, text: Binding<String>, lines: Int) -> some View {
        let row = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading))
                                               : AnyLayout(HStackLayout(spacing: 12))
        return row {
            Text(title).font(.subheadline.weight(.medium)).fixedSize(horizontal: true, vertical: false)
                .frame(minWidth: fieldLabelWidth, alignment: .leading)
                .accessibilityHidden(true)
            TextField(title, text: text, prompt: Text(hint).foregroundColor(.cloudHint), axis: .vertical)
                .lineLimit(1...lines)
                .accessibilityHint(hint)
        }
        .padding(.horizontal, 14).padding(.vertical, 8)
        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
        .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 18))
    }

    private func status(_ goal: Goal) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                CloudWave(active: goal.running).frame(width: 36, height: 28)
                Text(goal.label).font(.headline)
                Spacer()
                if goal.running {
                    Button("暂停", systemImage: "pause.fill") { act("pause") }
                } else {
                    Button("继续", systemImage: "play.fill") { act("resume") }
                }
                Button("清除", systemImage: "trash", role: .destructive) { clearing = true }
                    .labelStyle(.iconOnly)
            }
            .buttonStyle(.bordered).buttonBorderShape(.capsule)
            if goal.status == "blocked", let reason = goal.lastBlocker, !reason.isEmpty {
                Text(verbatim: reason).font(.footnote).foregroundStyle(.secondary)
            }
            HStack(spacing: 10) {
                meter("轮次", used: goal.turnsUsed, limit: goal.maxTurns)
                meter("分钟", used: goal.secondsUsed / 60, limit: goal.maxSeconds / 60)
                meter("Token", used: goal.tokensUsed, limit: goal.maxTokens)
            }
        }
    }

    private func meter(_ title: String, used: Int, limit: Int) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.caption).foregroundStyle(.secondary)
            Text("\(used.formatted(.number.notation(.compactName))) / \(limit.formatted(.number.notation(.compactName)))")
                .font(.footnote.weight(.semibold).monospacedDigit()).lineLimit(1).minimumScaleFactor(0.7)
            ProgressView(value: min(1, Double(used) / Double(max(1, limit)))).tint(.cloudBlue)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 16))
        .accessibilityElement(children: .combine)
    }

    private func dial(_ title: String, symbol: String, value: Binding<Int>, range: ClosedRange<Int>,
                      step: Int, unit: String) -> some View {
        Stepper(value: value, in: range, step: step) {
            let row = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading))
                                                   : AnyLayout(HStackLayout())
            row {
                Label(title, systemImage: symbol).symbolRenderingMode(.monochrome).foregroundStyle(.primary)
                if !typeSize.isAccessibilitySize { Spacer() }
                Text("\(value.wrappedValue) \(unit)").monospacedDigit().foregroundStyle(.secondary)
                    .contentTransition(.numericText())
            }
        }
        .padding(.horizontal, 14).frame(minHeight: 44)
    }

    private func save() {
        let current = goal
        var edit = Goal.Edit(objective: objective.trimmingCharacters(in: .whitespacesAndNewlines),
                             successCriteria: criteria.trimmingCharacters(in: .whitespacesAndNewlines))
        if turns != current?.maxTurns { edit.maxTurns = turns }
        if hours != current.map({ max(1, $0.maxSeconds / 3600) }) { edit.maxSeconds = hours * 3600 }
        if tokens != current.map({ max(1, $0.maxTokens / 1_000_000) }) { edit.maxTokens = tokens * 1_000_000 }
        action.run {
            try await chat.saveGoal(edit)
            close()
        }
    }

    private func act(_ verb: String) {
        action.run {
            try await chat.goalAction(verb)
            if verb == "clear" { close() }
        }
    }
}

struct RewindSheet: View {
    let chat: Chat
    let run: String
    let close: () -> Void
    @State private var preview: RewindPreview?
    @State private var failure: String?
    @State private var action = SettingsAction()

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if let preview {
                        HStack(spacing: 14) {
                            Image(systemName: "arrow.uturn.backward.circle.fill").font(.largeTitle)
                                .foregroundStyle(Color.cloudBlue.gradient)
                            Text("撤回 \(preview.truncatedTurns) 轮对话").font(.title3.weight(.semibold))
                        }
                        if let files = preview.changedFiles, !files.isEmpty {
                            VStack(alignment: .leading, spacing: 0) {
                                ForEach(files.indices, id: \.self) { index in
                                    Label(files[index].path, systemImage: "doc.badge.clock")
                                        .font(.footnote.monospaced()).lineLimit(1).truncationMode(.middle)
                                        .frame(maxWidth: .infinity, minHeight: 38, alignment: .leading)
                                }
                                if let total = preview.changedFilesTotal, total > files.count {
                                    Text("另有 \(total - files.count) 个文件").font(.footnote).foregroundStyle(.secondary)
                                        .frame(minHeight: 32)
                                }
                            }
                            .padding(.horizontal, 14).padding(.vertical, 6)
                            .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 18))
                        }
                        VStack(spacing: 10) {
                            if preview.hasCodeChanges {
                                Button { rewind("all") } label: {
                                    Text("回滚对话和文件").frame(maxWidth: .infinity)
                                }
                                .buttonStyle(.borderedProminent).tint(.cloudBlue).foregroundStyle(Color.cloudPaper)
                            }
                            Button { rewind("chat") } label: {
                                Text(preview.hasCodeChanges ? "只回滚对话" : "回滚对话").frame(maxWidth: .infinity)
                            }
                            .buttonStyle(.bordered)
                        }
                        .controlSize(.large)
                    } else if let failure {
                        RetryNotice(message: failure) { Task { await load() } }
                    } else {
                        CloudLoading(title: "正在检查…").frame(maxWidth: .infinity, minHeight: 160)
                    }
                }
                .padding(20)
            }
            .navigationTitle("回滚到这条消息")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("取消", action: close) } }
            .settingsAction(action)
            .alert("回滚失败", isPresented: Binding(get: { action.failure != nil }, set: { _ in action.failure = nil })) {
                Button("好", role: .cancel) {}
            } message: { Text(action.failure ?? "") }
            .task { await load() }
        }
        .presentationDetents([.medium, .large])
    }

    private func load() async {
        guard let id = chat.id else { return }
        failure = nil
        do {
            preview = try await chat.api.get("sessions/\(id)/rewind", query: [URLQueryItem(name: "run_id", value: run)])
        } catch {
            failure = error.localizedDescription
        }
    }

    private func rewind(_ mode: String) {
        action.run {
            try await chat.rewind(to: run, mode: mode)
            close()
        }
    }
}

/// Every approval and question waiting across conversations, answerable without opening each one.
struct Inbox: View {
    struct Entry: Decodable, Identifiable {
        let runId, sessionId, waitReason, summary: String
        let waitingSeconds: Int
        var id: String { runId }
    }

    let api: CloudAPI
    @State private var titles: [String: String] = [:]
    let open: @MainActor (String) async throws -> Void
    @State private var entries: [Entry]?
    @State private var runs: [String: Run] = [:]
    @State private var answers: [String: String] = [:]
    @State private var failure: String?
    @State private var action = SettingsAction()
    @Environment(\.dismiss) private var dismiss
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        NavigationStack {
            ScrollView {
                if let entries, !entries.isEmpty {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 300), spacing: 14, alignment: .top)], spacing: 14) {
                        ForEach(entries) { card($0) }
                    }
                    .padding(16)
                } else if let failure {
                    RetryNotice(message: failure) { Task { await load() } }.padding(24)
                } else if entries == nil {
                    CloudLoading(title: "正在加载…").frame(maxWidth: .infinity, minHeight: 240)
                } else {
                    EmptySettings(symbol: "checkmark.seal", title: "全部处理完了")
                        .containerRelativeFrame(.vertical)
                }
            }
            .background(Color.cloudPaper)
            .animation(reduceMotion ? nil : .snappy(duration: 0.28), value: entries?.map(\.id))
            .navigationTitle("待处理")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("关闭") { dismiss() } } }
            .settingsAction(action)
            .alert("操作未完成", isPresented: Binding(get: { action.failure != nil }, set: { _ in action.failure = nil })) {
                Button("好", role: .cancel) {}
            } message: { Text(action.failure ?? "") }
            .task {
                repeat {
                    await load()
                    try? await Task.sleep(for: .seconds(10))
                } while !Task.isCancelled
            }
        }
        .pageSized()
    }

    private func card(_ entry: Entry) -> some View {
        let run = runs[entry.runId]
        let question = entry.waitReason == "ask_user"
        return VStack(alignment: .leading, spacing: 12) {
            Button {
                action.run {
                    try await open(entry.sessionId)
                    dismiss()
                }
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: question ? "bubble.left.fill" : "hand.raised.fill").foregroundStyle(Color.cloudBlue)
                    Text(titles[entry.sessionId] ?? "对话").font(.subheadline.weight(.semibold)).lineLimit(1)
                    Spacer(minLength: 4)
                    Text(Duration.seconds(entry.waitingSeconds).formatted(.units(allowed: [.days, .hours, .minutes], width: .narrow, maximumUnitCount: 1)))
                        .font(.caption.monospacedDigit()).foregroundStyle(.secondary)
                    Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(.tertiary)
                }
                .frame(minHeight: 32).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityHint("打开对话")
            if question {
                Reply(text: entry.summary).font(.callout)
                let choices = run?.answerChoices ?? []
                ForEach(choices.indices, id: \.self) { index in
                    Button { respond(entry, ["answer": choices[index].value]) } label: {
                        Text(choices[index].label).multilineTextAlignment(.leading)
                            .padding(.horizontal, 14).frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                            .background(Color.cloudPaper, in: RoundedRectangle(cornerRadius: 14))
                    }
                    .buttonStyle(CloudPress())
                }
                let canSend = !action.busy && !(answers[entry.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                HStack(spacing: 6) {
                    TextField("输入回答", text: Binding(get: { answers[entry.id] ?? "" }, set: { answers[entry.id] = $0 }))
                        .padding(.horizontal, 14).frame(minHeight: 44)
                        .background(Color.cloudPaper, in: Capsule())
                        .onSubmit { send(entry) }
                    Button("发送回答", systemImage: "arrow.up.circle.fill") { send(entry) }
                        .labelStyle(.iconOnly).font(.title)
                        .foregroundStyle(canSend ? Color.cloudBlue : .secondary)
                        .frame(width: 44, height: 44)
                        .disabled(!canSend)
                }
            } else {
                if let invocation = run?.pendingInvocation {
                    ApprovalSummary(action: invocation, workspace: run?.workspace)
                } else {
                    Text(verbatim: entry.summary).font(.footnote.monospaced()).textSelection(.enabled)
                }
                HStack(spacing: 10) {
                    Button(role: .destructive) { respond(entry, ["decision": "deny"]) } label: {
                        Text("拒绝").frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.bordered)
                    Button { respond(entry, ["decision": "approve"]) } label: {
                        Text("批准").frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.borderedProminent).tint(.cloudBlue).foregroundStyle(Color.cloudPaper)
                }
                .controlSize(.large)
            }
        }
        .padding(16)
        .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 22))
        .transition(.scale(scale: 0.92).combined(with: .opacity))
    }

    private func send(_ entry: Entry) {
        let text = (answers[entry.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !text.isEmpty { respond(entry, ["answer": text]) }
    }

    private func respond(_ entry: Entry, _ fields: [String: String]) {
        let shown = runs[entry.runId]
        action.run {
            let current: Run = try await api.get("runs/\(entry.runId)")
            guard current.waiting, shown == nil || current.version == shown?.version else {
                await load()
                throw CloudError("这项请求已更新，请重新核对。")
            }
            _ = try await api.mutate("runs/\(entry.runId)/responses", fields: fields)
            answers[entry.id] = nil
            entries?.removeAll { $0.id == entry.id }
        }
    }

    private func load() async {
        do {
            let rows: [Conversation] = try await api.get("sessions")
            let sessions = rows.filter { $0.bot != true }
            titles = Dictionary(sessions.map { ($0.id, $0.label) }, uniquingKeysWith: { first, _ in first })
            let items: [Entry] = try await api.get("approvals")
            let queue = items.filter { titles[$0.sessionId] != nil }
            var details: [String: Run] = [:]
            try await withThrowingTaskGroup(of: Run.self) { group in
                for entry in queue { group.addTask { try await api.get("runs/\(entry.runId)") } }
                for try await run in group { details[run.id] = run }
            }
            guard !Task.isCancelled else { return }
            runs = details
            entries = queue
            failure = nil
        } catch {
            if !Task.isCancelled, entries == nil { failure = error.localizedDescription }
        }
    }
}
