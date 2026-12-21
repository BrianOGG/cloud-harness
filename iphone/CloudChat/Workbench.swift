import SwiftUI

/// The assistant sheet and iPad side panel share the same workbench.
struct Workbench: View {
    enum Tab: String, CaseIterable {
        case files = "文件", changes = "变更", run = "运行", terminal = "终端", browser = "浏览器"

        static func available(on device: UIUserInterfaceIdiom) -> [Tab] {
            device == .pad ? allCases : [.files, .changes, .run]
        }

        var symbol: String {
            switch self {
            case .files: "folder"
            case .changes: "plusminus"
            case .run: "waveform.path.ecg"
            case .terminal: "terminal"
            case .browser: "safari"
            }
        }
    }

    let chat: Chat
    @Binding var tab: Tab
    var startInWorkspace: ((String, Bool) -> Void)? = nil
    let close: () -> Void
    @Environment(\.dynamicTypeSize) private var typeSize
    private var latest: Run? { chat.runs.last { $0.parentId == nil } }

    var body: some View {
        let tabs = Tab.available(on: UIDevice.current.userInterfaceIdiom)
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                if typeSize.isAccessibilitySize {
                    HStack(spacing: 0) {
                        ForEach(tabs, id: \.self) { item in
                            Button { tab = item } label: {
                                Label(item.rawValue, systemImage: item.symbol)
                                    .labelStyle(.iconOnly).font(.system(size: 20, weight: .medium))
                                    .frame(minWidth: 44, maxWidth: .infinity, minHeight: 44)
                                    .background(tab == item ? Color.primary.opacity(0.1) : .clear, in: Circle())
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityAddTraits(tab == item ? .isSelected : [])
                            .accessibilityShowsLargeContentViewer { Label(item.rawValue, systemImage: item.symbol) }
                        }
                    }
                } else {
                    CloudChoices(title: "工作台", options: tabs, selection: $tab) { $0.rawValue }
                }
                Button("收起工作台", systemImage: "sidebar.trailing", action: close)
                    .labelStyle(.iconOnly).font(.body.weight(.medium)).foregroundStyle(.secondary)
                    .frame(width: 44, height: 44).contentShape(Rectangle())
                    .hoverEffect(.highlight)
            }
            .padding(.leading, 14).padding(.trailing, 6).padding(.vertical, 6)
            switch tabs.contains(tab) ? tab : .files {
            case .files:
                if chat.id == nil || startInWorkspace != nil {
                    WorkspaceSheet(chat: chat, embedded: true, startInWorkspace: startInWorkspace, close: close)
                } else {
                    NavigationStack { FileBrowser(chat: chat, path: "", close: {}) }
                }
            case .changes:
                if let latest {
                    NavigationStack { RunChanges(api: chat.api, run: latest) }
                        .id("\(latest.id)-\(latest.status)")
                } else {
                    EmptySettings(symbol: "doc.badge.clock", title: "发送任务后查看变更").frame(maxHeight: .infinity)
                }
            case .run:
                GoalBar(chat: chat, placeholder: true).padding(.horizontal, 16).padding(.top, 6)
                if let latest {
                    RunInspector(chat: chat, run: latest).id(latest.id)
                } else {
                    EmptySettings(symbol: "waveform.path.ecg", title: "发送任务后查看运行").frame(maxHeight: .infinity)
                }
            case .terminal:
                TerminalPane(api: chat.api, session: chat.id).id(chat.id)
            case .browser:
                if let id = chat.id {
                    BrowserPane(api: chat.api, session: id).id(id)
                } else {
                    EmptySettings(symbol: "safari", title: "发送任务后使用浏览器").frame(maxHeight: .infinity)
                }
            }
        }
        .background(Color.cloudPaper)
    }
}

/// Drag to resize the panel beside it; double-tap to restore the default width.
struct SplitHandle: View {
    @Binding var width: CGFloat
    let range: ClosedRange<CGFloat>
    let standard: CGFloat
    @State private var origin: CGFloat?
    @State private var hovering = false

    var body: some View {
        Capsule()
            .fill(origin != nil ? Color.cloudBlue : Color.secondary.opacity(hovering ? 0.6 : 0.28))
            .frame(width: origin != nil ? 5 : 4, height: 44)
            .frame(width: 16)
            .frame(maxHeight: .infinity)
            .contentShape(Rectangle())
            .onHover { hovering = $0 }
            .gesture(
                DragGesture(minimumDistance: 2, coordinateSpace: .global)
                    .onChanged { value in
                        let start = origin ?? width
                        origin = start
                        width = min(range.upperBound, max(range.lowerBound, start - value.translation.width))
                    }
                    .onEnded { _ in origin = nil }
            )
            .onTapGesture(count: 2) { withAnimation(.snappy(duration: 0.25)) { width = standard } }
            .animation(.snappy(duration: 0.15), value: origin != nil)
            .sensoryFeedback(.selection, trigger: origin != nil)
            .accessibilityElement()
            .accessibilityLabel("工作台宽度")
            .accessibilityValue("\(Int(width)) 点")
            .accessibilityAdjustableAction { direction in
                let step: CGFloat = direction == .increment ? 40 : -40
                width = min(range.upperBound, max(range.lowerBound, width + step))
            }
    }
}

struct RunInspector: View {
    struct Call: Identifiable {
        let id: String
        let name: String
        let status: String
        let summary: String
        let arguments: String
        let result: String
        let failed: Bool
    }

    struct Step: Identifiable {
        let id: String
        let title: String
        let calls: [Call]
    }

    struct Meter: Identifiable {
        let id: String
        let symbol: String
        let used: Double
        let limit: Double?
        let text: String
    }

    let chat: Chat
    let run: Run
    @State private var steps: [Step]?
    @State private var meters: [Meter] = []
    @State private var meterColumns = 1
    @State private var speed: String?
    @State private var failure: String?
    @State private var open: Set<String> = []
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    private var children: [Run] { chat.runs.filter { $0.parentId == run.id } }
    private var current: Run { chat.runs.first { $0.id == run.id } ?? run }

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 18) {
                status
                if !meters.isEmpty {
                    let columns = typeSize.isAccessibilitySize ? 1 : meterColumns
                    VStack(spacing: 10) {
                        ForEach(Array(stride(from: 0, to: meters.count, by: columns)), id: \.self) { start in
                            HStack(spacing: 10) {
                                ForEach(meters[start...].prefix(columns)) { meter in gauge(meter) }
                            }
                        }
                    }
                    .onGeometryChange(for: Int.self) { geometry in
                        max(1, Int((geometry.size.width + 10) / 142))
                    } action: { meterColumns = $0 }
                }
                if !children.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(children) { child in
                            HStack(spacing: 10) {
                                StatusDot(status: child.status)
                                Text("子任务 · " + String(child.id.suffix(6))).font(.subheadline)
                                Spacer()
                                Text(Self.label(child.status)).font(.caption).foregroundStyle(.secondary)
                            }
                            .padding(.horizontal, 14).frame(minHeight: 44)
                            .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 14))
                        }
                    }
                }
                if let steps {
                    if steps.isEmpty {
                        EmptySettings(symbol: "waveform.path.ecg", title: "还没有执行步骤").frame(maxWidth: .infinity)
                    }
                    ForEach(Array(steps.enumerated()), id: \.element.id) { index, step in
                        timeline(step, number: index + 1, last: index == steps.count - 1)
                    }
                } else if let failure {
                    RetryNotice(message: failure) { Task { await load() } }
                } else {
                    CloudLoading(title: "正在读取运行…").frame(maxWidth: .infinity)
                }
            }
            .padding(16)
        }
        .task(id: "\(current.status)-\(current.version)") { await load() }
    }

    private var status: some View {
        HStack(spacing: 12) {
            CloudWave(active: current.active && !current.waiting).frame(width: 40, height: 30)
            VStack(alignment: .leading, spacing: 2) {
                Text(Self.label(current.status)).font(.headline)
                if let speed { Text(speed).font(.caption).foregroundStyle(.secondary).monospacedDigit() }
            }
            Spacer()
            if current.active {
                Button("停止", systemImage: "stop.fill") { Task { await chat.stop() } }
                    .labelStyle(.iconOnly).foregroundStyle(.red)
                    .frame(width: 44, height: 44).background(Color.red.opacity(0.09), in: Circle())
            }
        }
    }

    private func gauge(_ meter: Meter) -> some View {
        let share = meter.limit.map { $0 > 0 ? min(1, meter.used / $0) : 0 }
        let tint: Color = (share ?? 0) >= 0.9 ? .red : .cloudBlue
        return VStack(alignment: .leading, spacing: 8) {
            HStack {
                Image(systemName: meter.symbol).foregroundStyle(tint)
                Spacer()
                Text(meter.id).font(.caption).foregroundStyle(.secondary)
            }
            Text(meter.text).font(.subheadline.weight(.semibold)).monospacedDigit()
                .lineLimit(typeSize.isAccessibilitySize ? nil : 1).minimumScaleFactor(0.7)
                .fixedSize(horizontal: false, vertical: true)
            GeometryReader { geometry in
                ZStack(alignment: .leading) {
                    Capsule().fill(tint.opacity(0.12))
                    if let share, share > 0 {
                        Capsule().fill(tint).frame(width: max(4, geometry.size.width * share))
                    }
                }
            }
            .frame(height: 4)
        }
        .padding(12)
        .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 16))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(meter.id)
        .accessibilityValue(meter.text)
    }

    private func timeline(_ step: Step, number: Int, last: Bool) -> some View {
        HStack(alignment: .top, spacing: 12) {
            VStack(spacing: 4) {
                Text("\(number)").font(.caption2.bold()).monospacedDigit().foregroundStyle(Color.cloudBlue)
                    .frame(width: 24, height: 24).background(Color.cloudBlue.opacity(0.1), in: Circle())
                if !last { Rectangle().fill(Color.cloudBlue.opacity(0.16)).frame(width: 2) }
            }
            VStack(alignment: .leading, spacing: 8) {
                Text(step.title).font(.subheadline.weight(.semibold)).frame(minHeight: 24)
                ForEach(step.calls) { call in row(call) }
            }
            .padding(.bottom, last ? 0 : 10)
        }
    }

    private func row(_ call: Call) -> some View {
        let expanded = open.contains(call.id)
        return VStack(alignment: .leading, spacing: 0) {
            Button {
                withAnimation(reduceMotion ? nil : .snappy(duration: 0.22)) {
                    if expanded { open.remove(call.id) } else { open.insert(call.id) }
                }
            } label: {
                HStack(spacing: 10) {
                    StatusDot(status: call.failed ? "FAILED" : call.status)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(verbatim: call.name).font(.footnote.monospaced().weight(.medium))
                        if !call.summary.isEmpty {
                            Text(verbatim: call.summary).font(.caption.monospaced()).foregroundStyle(.secondary)
                                .lineLimit(expanded ? 4 : 1).truncationMode(.middle)
                        }
                    }
                    Spacer(minLength: 0)
                    Image(systemName: "chevron.right").font(.caption2.bold()).foregroundStyle(.tertiary)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                }
                .padding(.horizontal, 12).frame(minHeight: 44).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityHint(expanded ? "收起详情" : "展开参数和结果")
            if expanded {
                ForEach([("参数", call.arguments), ("结果", call.result)], id: \.0) { title, body in
                    if !body.isEmpty {
                        Divider().padding(.leading, 12)
                        HStack(alignment: .top) {
                            Text(verbatim: body).font(.caption.monospaced()).textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                            CopyControl(label: "复制" + title, value: body)
                        }
                        .padding(.leading, 12).padding(.vertical, 6)
                    }
                }
            }
        }
        .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 14))
        .contextMenu {
            Button("复制参数", systemImage: "doc.on.doc") { UIPasteboard.general.string = call.arguments }
            if !call.result.isEmpty {
                Button("复制结果", systemImage: "doc.on.doc") { UIPasteboard.general.string = call.result }
            }
        }
    }

    static func label(_ status: String) -> String {
        ["RUNNING": "运行中", "WAITING": "等待处理", "COMPLETED": "已完成", "FAILED": "失败",
         "CANCELLED": "已停止"][status] ?? status
    }

    private func load() async {
        do {
            async let trace = chat.api.json("runs/\(run.id)/trace")
            async let detail = chat.api.json("runs/\(run.id)")
            let (tree, view) = try await (trace, detail)
            guard !Task.isCancelled else { return }
            steps = Self.steps(tree)
            let budget = (view as? [String: Any])?["budget"] as? [String: Any] ?? [:]
            meters = Self.meters(budget)
            speed = Self.speed(budget)
            failure = nil
        } catch {
            if !Task.isCancelled, steps == nil { failure = error.localizedDescription }
        }
    }

    static func steps(_ tree: Any) -> [Step] {
        let run = (tree as? [String: Any])?["run"] as? [String: Any]
        let titles = ["ANSWER": "回复", "RETRIEVE": "检索", "EXECUTE": "执行工具", "PLAN": "制定计划",
                      "ASK_USER": "询问用户", "PROTOCOL_ERROR": "协议错误", "COMPACT": "压缩上下文"]
        return (run?["steps"] as? [[String: Any]] ?? []).enumerated().map { index, step in
            let batches = step["batches"] as? [[String: Any]] ?? []
            let action = ([step["action"] as? String] + batches.map { $0["action"] as? String })
                .compactMap { $0 }.first { !$0.isEmpty } ?? ""
            let calls = batches.flatMap { $0["calls"] as? [[String: Any]] ?? [] }.enumerated().map { order, call in
                let arguments = call["arguments"]
                let result = call["result"] as? [String: Any]
                let fields = arguments as? [String: Any] ?? [:]
                let summary = ["command", "path", "file_path", "directory", "url", "query", "task"]
                    .compactMap { fields[$0] as? String }.first { !$0.isEmpty } ?? ""
                return Call(id: call["id"] as? String ?? "\(index)-\(order)",
                            name: call["name"] as? String ?? "工具调用",
                            status: call["status"] as? String ?? "",
                            summary: summary, arguments: pretty(arguments),
                            result: pretty(result?["error"] ?? result?["data"]),
                            failed: result?["ok"] as? Bool == false)
            }
            return Step(id: step["id"] as? String ?? "\(index)", title: titles[action.uppercased()] ?? (action.isEmpty ? "模型回复" : action),
                        calls: calls)
        }
    }

    static func meters(_ budget: [String: Any]) -> [Meter] {
        func number(_ key: String) -> Double? { (budget[key] as? NSNumber)?.doubleValue }
        func count(_ value: Double) -> String { Int(value).formatted(.number.notation(.compactName)) }
        var rows: [Meter] = []
        for (title, symbol, used, limit) in [
            ("模型调用", "sparkles", "used_model_calls", "max_model_calls"),
            ("工具调用", "wrench.and.screwdriver", "used_tool_calls", "max_tool_calls"),
            ("子任务", "arrow.triangle.branch", "used_child_runs", "max_child_runs"),
        ] {
            guard let value = number(used), value > 0 || title != "子任务" else { continue }
            let cap = number(limit).flatMap { $0 > 0 ? $0 : nil }
            rows.append(Meter(id: title, symbol: symbol, used: value, limit: cap,
                              text: cap.map { "\(count(value)) / \(count($0))" } ?? count(value)))
        }
        let tokens = (number("used_input_tokens") ?? 0) + (number("used_output_tokens") ?? 0)
        if tokens > 0 {
            let cap = number("max_tokens").flatMap { $0 > 0 ? $0 : nil }
            rows.append(Meter(id: "Token", symbol: "number", used: tokens, limit: cap,
                              text: cap.map { "\(count(tokens)) / \(count($0))" } ?? count(tokens)))
        }
        if let cost = number("used_cost_usd"), cost > 0 {
            let cap = number("max_cost_usd").flatMap { $0 > 0 ? $0 : nil }
            let text = cost.formatted(.currency(code: "USD").precision(.fractionLength(2...4)))
            rows.append(Meter(id: "费用", symbol: "dollarsign", used: cost, limit: cap, text: text))
        }
        return rows
    }

    static func speed(_ budget: [String: Any]) -> String? {
        let usage = budget["reply_usage"] as? [String: Any] ?? budget
        func number(_ key: String) -> Double { (usage[key] as? NSNumber)?.doubleValue ?? 0 }
        let output = number("used_output_tokens"), latency = number("used_model_latency_ms")
        let input = number("used_input_tokens"), cached = number("used_cached_input_tokens")
        var items: [String] = []
        if output > 0, latency > 0 { items.append(String(format: "%.1f tok/s", output / (latency / 1000))) }
        if cached > 0, input > 0 { items.append("缓存 " + (cached / input).formatted(.percent.precision(.fractionLength(0)))) }
        return items.isEmpty ? nil : items.joined(separator: " · ")
    }

    static func pretty(_ value: Any?) -> String {
        guard let value, !(value is NSNull) else { return "" }
        if let text = value as? String { return String(text.prefix(6000)) }
        guard let data = try? JSONSerialization.data(withJSONObject: value, options: [
            .prettyPrinted, .sortedKeys, .withoutEscapingSlashes, .fragmentsAllowed
        ]) else { return "" }
        return String(String(decoding: data, as: UTF8.self).prefix(6000))
    }
}

struct StatusDot: View {
    let status: String

    var body: some View {
        let upper = status.uppercased()
        let failed = upper.contains("FAIL") || upper.contains("DENIED") || upper.contains("ERROR")
        let done = upper.contains("COMPLETED") || upper.contains("SUCCEEDED") || upper == "DONE"
        Image(systemName: failed ? "xmark" : done ? "checkmark" : upper == "CANCELLED" ? "minus" : "ellipsis")
            .font(.caption2.bold())
            .foregroundStyle(failed ? Color.red : done ? Color(uiColor: .systemTeal) : Color.cloudBlue)
            .frame(width: 22, height: 22)
            .background((failed ? Color.red : done ? Color(uiColor: .systemTeal) : Color.cloudBlue).opacity(0.12),
                        in: Circle())
            .accessibilityLabel(failed ? "失败" : done ? "完成" : "进行中")
    }
}
