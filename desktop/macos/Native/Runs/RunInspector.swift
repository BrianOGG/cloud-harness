import SwiftUI

/// Trailing inspector: everything about one run.
struct RunInspector: View {
    let store: WorkspaceStore
    @Bindable var runs: RunsStore
    var body: some View {
        if let run = runs.inspectedRun {
            InspectedRunView(store: store, runs: runs, run: run).id(run.id)
        } else {
            ContentUnavailableView("运行详情", systemImage: "list.bullet.rectangle", description: Text("发送消息后，这里显示运行的轨迹、用量与文件更改。"))
        }
    }
}

private struct InspectedRunView: View {
    let store: WorkspaceStore
    @Bindable var runs: RunsStore
    let run: RunDetail
    @State private var review = InspectorChangeReview()
    @AppStorage("nativeInspectorTab") private var tab = "trace"

    var body: some View {
        VStack(spacing: 0) {
            header(run)
            InspectorTabs(tab: $tab)
            Divider().opacity(0.5)
            switch tab {
            case "budget": BudgetPanel(run: run)
            case "changes": ChangesPanel(store: store, run: run, review: review)
            case "children": ChildrenPanel(runs: runs, run: run) { id in
                runs.inspected = id
                tab = "trace"
            }
            case "memory": MemoryPanel(store: store, run: run).id(run.id)
            default: TracePanel(runs: runs, run: run)
            }
        }
        .frame(maxHeight: .infinity, alignment: .top)
        .task(id: run.status) { await review.load(store.api, run: run) }
        .task(id: run.status) { await runs.loadTrace(run.id, force: true) }
    }

    private struct InspectorTabs: View {
        @Binding var tab: String
        private let tabs: [(id: String, title: String)] = [
            ("trace", "轨迹"), ("budget", "用量"), ("changes", "更改"), ("children", "子任务"), ("memory", "记忆")
        ]

        var body: some View {
            HStack(spacing: 13) {
                ForEach(tabs, id: \.id) { item in
                    Button {
                        tab = item.id
                    } label: {
                        Text(item.title)
                            .font(.system(size: 11.5, weight: tab == item.id ? .medium : .regular))
                            .foregroundStyle(tab == item.id ? .primary : .secondary)
                            .padding(.vertical, 5)
                            .overlay(alignment: .bottom) {
                                if tab == item.id {
                                    Rectangle().fill(.primary).frame(height: 1.5)
                                }
                            }
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
                Spacer()
            }
            .padding(.horizontal, 12)
            .padding(.bottom, 5)
        }
    }

    private func header(_ run: RunDetail) -> some View {
        let status = RunsFormat.status(run)
        return VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                NativeChoice(title: "运行轮次", options: runs.roots.enumerated().reversed().map { index, root in
                    (root.id, "第 \(index + 1) 轮 · \(RunsFormat.status(root).label)")
                }, selection: Binding(get: { run.id }, set: { runs.inspected = $0 }),
                showsTitle: false, compact: true, display: title(run)).font(.system(size: 14, weight: .semibold))
                Spacer()
                Label(status.label, systemImage: status.symbol)
                    .font(.system(size: 10.5, weight: .medium))
                    .foregroundStyle(status.tint)
                    .padding(.horizontal, 7).padding(.vertical, 3)
                    .background(status.tint.opacity(0.10), in: Capsule())
            }
            HStack(spacing: 6) {
                if run.planMode == true { tag("只读计划") }
                if run.planSourceRunId?.isEmpty == false { tag("按计划实施") }
                if let mode = run.approvalMode, let label = ApprovalMode.all.first(where: { $0.id == mode })?.label { tag(label) }
                Spacer()
                if let parent = run.parentId {
                    Button("父运行", systemImage: "arrow.up.left") { runs.inspected = parent }.buttonStyle(.link).controlSize(.small)
                }
                Button("拷贝运行 ID", systemImage: "doc.on.doc") { RunsFormat.copy(run.id) }
                    .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle()).help("拷贝运行 ID：" + run.id)
                if run.active {
                    Button("停止", systemImage: "stop.fill") { Task { await runs.cancel(run.id) } }
                        .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle()).help("停止这次运行")
                }
            }
            HStack(spacing: 8) {
                if let trace = runs.traces[run.id] {
                    let failures = trace.run.steps.flatMap(\.calls).filter(\.failed).count
                    Button {
                        tab = "trace"
                    } label: {
                        Label(failures > 0 ? "\(failures) 个工具失败" : "查看轨迹",
                              systemImage: failures > 0 ? "exclamationmark.triangle.fill" : "list.bullet")
                            .foregroundStyle(failures > 0 ? Color.orange : .secondary)
                    }
                    .help("查看工具调用与结果")
                }
                Button {
                    tab = "changes"
                } label: {
                    Label(changeTitle, systemImage: "doc.on.doc")
                }
                .help("查看本轮文件差异")
            }
            .buttonStyle(.borderless).controlSize(.small)
            .font(.caption.weight(.medium)).lineLimit(1)
            .padding(.vertical, 5).padding(.horizontal, 8)
            .background(Color.primary.opacity(0.045), in: RoundedRectangle(cornerRadius: 7))
            if run.id != runs.latestRoot?.id, let message = run.error?.message, !message.isEmpty {
                InlineErrorCard(message)
            }
        }
        .padding(.horizontal, 12)
        .padding(.top, 12)
        .padding(.bottom, 7)
    }

    private var changeTitle: String {
        if review.error != nil { return "更改未能刷新" }
        guard let list = review.list else { return "正在读取更改…" }
        if list.incomplete == true {
            return list.fileCount > 0 ? "至少 \(list.fileCount) 个文件改动" : "更改记录不完整"
        }
        return "\(list.fileCount) 个文件改动"
    }

    private func title(_ run: RunDetail) -> String {
        if let index = runs.roots.firstIndex(where: { $0.id == run.id }) { return "第 \(index + 1) 轮" }
        return "子任务 " + run.shortId
    }

    private func tag(_ text: String) -> some View {
        Text(text).font(.caption2).padding(.horizontal, 6).padding(.vertical, 1).background(.quaternary, in: Capsule())
    }
}

// MARK: Trace

private struct TracePanel: View {
    let runs: RunsStore
    let run: RunDetail

    var body: some View {
        let steps = runs.traces[run.id]?.run.steps ?? []
        Group {
            if runs.traces[run.id] == nil {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if steps.isEmpty {
                ContentUnavailableView("暂无步骤", systemImage: "list.bullet.indent", description: Text("这次运行还没有记录步骤。"))
            } else {
                List {
                    ForEach(Array(steps.enumerated()), id: \.element.id) { index, step in
                        let title = "步骤 \(index + 1)" + (step.title.isEmpty ? "" : " · " + step.title)
                        if step.calls.isEmpty {
                            Text(title + " · 模型回复，无工具调用")
                                .font(.callout).foregroundStyle(.secondary)
                                .listRowSeparator(.hidden)
                        } else {
                            Section(title) {
                                ForEach(step.calls) { ToolCallRow(call: $0, runStatus: run.status).listRowSeparator(.hidden) }
                            }
                        }
                    }
                }
                .listStyle(.inset)
                .scrollContentBackground(.hidden)
            }
        }
    }
}

/// One tool call: name, target and status, expanding to arguments and result.
struct ToolCallRow: View {
    let call: TraceCall
    let runStatus: String?
    var approval: String?
    @State private var expanded = false

    private var summary: String {
        for key in ["command", "path", "file_path", "pattern", "query", "url", "directory", "task", "description"] {
            if let value = call.arguments?[key], !value.isEmpty {
                let target = value == "." ? "工作区根目录" : value
                let verb = ["read_file": "读取", "write_file": "写入", "list_files": "列出", "list_dir": "列出"][call.name]
                return verb.map { "\($0) \(target)" } ?? target
            }
        }
        return ""
    }

    var body: some View {
        let cancelled = ["CANCELLED", "CANCELED"].contains(runStatus ?? "")
            && ["pending", "waiting", "awaiting_approval", "running", "started", "executing"].contains(call.status.lowercased())
            && call.result?.ok != true
        let status = RunsFormat.callStatus(cancelled ? "cancelled" : call.failed ? "failed" : call.status)
        DisclosureGroup(isExpanded: $expanded) {
            VStack(alignment: .leading, spacing: 6) {
                Text(call.name).font(.callout.monospaced()).textSelection(.enabled)
                if let arguments = call.arguments {
                    DisclosureGroup("原始参数") { CodeBlock(language: "json", text: arguments.pretty) }
                }
                if let message = call.result?.error?.message, !message.isEmpty {
                    Label(message, systemImage: "xmark.octagon").font(.callout).foregroundStyle(.red).textSelection(.enabled)
                }
                if let data = call.result?.data, data != .null {
                    Text("结果").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                    let output = data["stdout"] ?? data["content"] ?? data["output"] ?? data.pretty
                    CodeBlock(language: "", text: String(output.suffix(20_000)))
                }
            }
            .padding(.vertical, 4)
        } label: {
            HStack(spacing: 6) {
                Image(systemName: status.symbol).foregroundStyle(status.tint).imageScale(.small)
                if cancelled { Text("已取消").font(.caption).foregroundStyle(.secondary) }
                VStack(alignment: .leading, spacing: 3) {
                    Text(summary.isEmpty ? call.name : summary)
                        .font(.system(.callout, design: .monospaced))
                        .lineLimit(2).truncationMode(.middle)
                    if !summary.isEmpty && call.name != "run_command" {
                        Text(call.name).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
                .padding(.vertical, 3)
                if let approval {
                    Text(approval).font(.caption).foregroundStyle(.secondary).fixedSize()
                }
            }
            .accessibilityElement(children: .combine)
            .help(summary.isEmpty ? call.name : summary)
        }
    }
}

// MARK: Budget

private struct BudgetPanel: View {
    let run: RunDetail

    var body: some View {
        let budget = run.budget ?? RunBudget()
        let tokens = (budget.usedInputTokens ?? 0) + (budget.usedOutputTokens ?? 0)
        let cost = budget.usedCostUsd ?? 0
        let priced = budget.pricedModelCalls ?? 0
        let estimated = priced > 0 || cost > 0
        Form {
            Section("调用") {
                meter("模型调用", "sparkles", budget.usedModelCalls, budget.maxModelCalls)
                meter("工具调用", "wrench.and.screwdriver", budget.usedToolCalls, budget.maxToolCalls)
                meter("脚本调用", "terminal", budget.usedScriptCalls, budget.maxScriptCalls)
                meter("子任务", "arrow.triangle.branch", budget.usedChildRuns, budget.maxChildRuns)
            }
            Section {
                gauge("Token", "number", Double(tokens), Double(budget.maxTokens ?? 0),
                      RunsFormat.count(tokens), (budget.maxTokens ?? 0) > 0 ? RunsFormat.count(budget.maxTokens ?? 0) : "不限")
                    .help("总量为输入 + 输出；输入已包含缓存读写，推理是输出的一部分。")
                ForEach(breakdown(budget), id: \.self) { Text($0).font(.caption).foregroundStyle(.secondary) }
            }
            Section {
                gauge("预估费用", "dollarsign.circle", cost, budget.maxCostUsd ?? 0,
                      estimated ? RunsFormat.usd(cost) : (budget.usedModelCalls ?? 0) > 0 ? "费用未知" : "暂无用量",
                      (budget.maxCostUsd ?? 0) > 0 ? RunsFormat.usd(budget.maxCostUsd ?? 0) : "不限")
                if estimated, priced < (budget.usedModelCalls ?? 0) {
                    Text("仅含已计价用量").font(.caption).foregroundStyle(.secondary)
                }
            }
        }
        .formStyle(.grouped)
    }

    private func meter(_ label: String, _ symbol: String, _ used: Int?, _ limit: Int?) -> some View {
        gauge(label, symbol, Double(used ?? 0), Double(limit ?? 0), String(used ?? 0), String(limit ?? 0))
    }

    private func gauge(_ label: String, _ symbol: String, _ used: Double, _ limit: Double, _ usedText: String, _ limitText: String) -> some View {
        let ratio = limit > 0 ? min(1, used / limit) : 0
        return VStack(alignment: .leading, spacing: 3) {
            HStack {
                Label(label, systemImage: symbol)
                Spacer()
                Text(usedText + " / " + limitText).monospacedDigit().foregroundStyle(ratio >= 1 ? .red : .secondary)
            }
            .font(.callout)
            if limit > 0 {
                ProgressView(value: ratio)
                    .tint(ratio <= 0 ? Color.clear : ratio >= 1 ? .red : ratio >= 0.8 ? .orange : .accentColor)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func breakdown(_ budget: RunBudget) -> [String] {
        let input = budget.usedInputTokens ?? 0, output = budget.usedOutputTokens ?? 0
        let cached = budget.usedCachedInputTokens ?? 0, creation = budget.usedCacheCreationInputTokens ?? 0
        let reasoning = budget.usedReasoningTokens ?? 0, latency = budget.usedModelLatencyMs ?? 0
        var lines = ["输入 \(RunsFormat.count(input)) · 输出 \(RunsFormat.count(output))"]
        if budget.cacheReported == true || cached > 0 {
            lines.append("缓存命中 \(RunsFormat.count(cached))" + (input > 0 ? "（占总输入 \(RunsFormat.percent(Double(cached) / Double(input)))）" : ""))
        }
        if creation > 0 { lines.append("缓存写入 \(RunsFormat.count(creation))") }
        if budget.reasoningReported == true || reasoning > 0 { lines.append("其中推理 \(RunsFormat.count(reasoning))") }
        if output > 0, latency > 0 {
            let speed = Double(output) / (Double(latency) / 1000)
            lines.append(String(format: "生成速度 %.1f tok/s（模型耗时 %.1fs）", speed, Double(latency) / 1000))
        }
        return lines
    }
}

// MARK: Sub-agents

private struct ChildrenPanel: View {
    let runs: RunsStore
    let run: RunDetail
    let showTrace: (String) -> Void

    var body: some View {
        let children = runs.children(of: run.id)
        if children.isEmpty {
            ContentUnavailableView("没有子任务", systemImage: "arrow.triangle.branch", description: Text("这次运行没有委派子任务。"))
        } else {
            List(children) { child in
                let status = RunsFormat.status(child)
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Label("子任务 " + child.shortId, systemImage: status.symbol).font(.callout.weight(.medium))
                            .foregroundStyle(status.tint)
                        Spacer()
                        Text(status.label).font(.caption).foregroundStyle(.secondary)
                    }
                    if let text = child.finalAnswer ?? child.question ?? child.error?.message, !text.isEmpty {
                        Text(text).font(.callout).foregroundStyle(.secondary).lineLimit(4).textSelection(.enabled)
                    }
                    HStack {
                        Button("查看轨迹") { showTrace(child.id) }
                        if child.active {
                            Button("停止") { Task { await runs.cancel(child.id) } }.disabled(runs.busy.contains("cancel:" + child.id))
                        }
                    }
                    .buttonStyle(.link).controlSize(.small)
                }
                .padding(.vertical, 2)
            }
            .listStyle(.inset)
        }
    }
}

// MARK: Memory recall

private struct MemoryPanel: View {
    let store: WorkspaceStore
    let run: RunDetail
    @State private var items: [MemoryRecallItem]?
    @State private var failure = ""

    var body: some View {
        Group {
            if let items, !items.isEmpty {
                List(items) { item in
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 6) {
                            if item.pinned == true { Image(systemName: "pin.fill").foregroundStyle(.orange).imageScale(.small) }
                            Text(item.scope == "global" ? "全局记忆" : item.scope == "project" ? "项目记忆" : item.scope).font(.caption.weight(.medium))
                            Spacer()
                            if let score = item.score { Text(String(format: "相关度 %.2f", score)).font(.caption).monospacedDigit().foregroundStyle(.secondary) }
                        }
                        if let reason = item.reason, !reason.isEmpty { Text(reason).font(.callout).textSelection(.enabled) }
                        Text(item.id).font(.system(.caption2, design: .monospaced)).foregroundStyle(.tertiary).textSelection(.enabled)
                    }
                }
                .listStyle(.inset)
            } else if items != nil {
                ContentUnavailableView("没有召回记忆", systemImage: "brain", description: Text("这次运行没有用到已保存的记忆。"))
            } else if !failure.isEmpty {
                ContentUnavailableView("无法读取记忆召回", systemImage: "exclamationmark.triangle", description: Text(failure))
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .task(id: run.status) {
            do { items = try await store.api.memoryRecall(run.id) } catch { failure = error.localizedDescription }
        }
    }
}
