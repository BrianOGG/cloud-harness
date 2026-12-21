import Charts
import Observation
import SwiftUI

struct UsageSummary: Decodable {
    var totalTokens: Int
    var inputTokens: Int
    var outputTokens: Int
    var cachedTokens: Int
    var cacheReportedInputTokens: Int
    var cacheHitRate: Double?
    var modelCalls: Int
    var activeDays: Int
    var currentStreak: Int
    var longestStreak: Int
    var peakDay: String?
    var peakDayTokens: Int
    var avgOutputTokPerSec: Double?
    var totalLatencyMs: Int
    var estimatedCostUsd: Double?

    var cacheNote: String {
        guard cacheReportedInputTokens > 0 else { return "暂无缓存数据" }
        return "命中 \(SettingsFormat.compact(cachedTokens)) / 已报告 \(SettingsFormat.compact(cacheReportedInputTokens))"
    }
}

struct UsageDailyPoint: Decodable, Identifiable {
    var date: String
    var totalTokens: Int
    var inputTokens: Int
    var outputTokens: Int
    var cachedTokens: Int
    var modelCalls: Int
    var estimatedCostUsd: Double?
    var topModel: String?
    var id: String { date }
}

struct UsageModelRow: Decodable, Identifiable {
    var model: String
    var provider: String?
    var providerName: String?
    var totalTokens: Int
    var inputTokens: Int
    var outputTokens: Int
    var cachedTokens: Int
    var reasoningTokens: Int
    var cacheHitRate: Double?
    var modelCalls: Int
    var avgOutputTokPerSec: Double?
    var estimatedCostUsd: Double?
    var share: Double
    var id: String { model }

    var providerLabel: String {
        let name = providerName?.trimmingCharacters(in: .whitespaces) ?? ""
        return name.isEmpty ? provider ?? "" : name
    }
}

struct UsageResponse: Decodable {
    var hourly: [UsageHour]?
    var startDate: String
    var endDate: String
    var summary: UsageSummary
    var daily: [UsageDailyPoint]?
    var byModel: [UsageModelRow]?
}

enum UsagePeriod: String {
    case day, week, month, all
}

struct UsageHour: Decodable {
    let hour: Int
    let totalTokens: Int
    let outputTokens: Int
    let modelCalls: Int
}

extension APIClient {
    func usage(period: UsagePeriod?, model: String?) async throws -> UsageResponse {
        let zone = TimeZone.current
        return try await fetch("/v1/usage" + Self.query([
            ("period", period?.rawValue), ("days", period == nil ? "365" : nil), ("timezone", zone.identifier),
            ("tz_offset", String(zone.secondsFromGMT() / 60)), ("model", model)
        ]))
    }
}

enum UsageMetric: String, CaseIterable, Identifiable {
    case tokens, output, calls
    var id: String { rawValue }
    var label: String { self == .tokens ? "总 Token" : self == .output ? "输出" : "调用" }
    func value(_ point: UsageDailyPoint?) -> Int {
        guard let point else { return 0 }
        return self == .tokens ? point.totalTokens : self == .output ? point.outputTokens : point.modelCalls
    }
}

/// One day of the Sunday-to-Saturday calendar matrix.
struct UsageCell: Identifiable {
    let date: String
    let week: Int
    let weekday: Int
    let value: Int
    let level: Int
    let point: UsageDailyPoint?
    var id: String { date }

    var summary: String {
        guard let point, point.totalTokens > 0 || point.modelCalls > 0 else { return date + " · 当日无模型调用" }
        var parts = [date, SettingsFormat.compact(point.totalTokens) + " Token",
                     "输入 " + SettingsFormat.compact(point.inputTokens) + " · 输出 " + SettingsFormat.compact(point.outputTokens),
                     SettingsFormat.integer(point.modelCalls) + " 次调用"]
        if let cost = point.estimatedCostUsd { parts.append(SettingsFormat.usd(cost)) }
        if let top = point.topModel, !top.isEmpty { parts.append(top) }
        return parts.joined(separator: " · ")
    }
}

struct UsageGrid {
    var cells: [UsageCell] = []
    var weeks = 0
    var months: [(week: Int, label: String)] = []

    private static let calendar: Calendar = {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC")!
        return calendar
    }()
    private static let formatter: DateFormatter = {
        let formatter = DateFormatter()
        formatter.calendar = calendar
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = calendar.timeZone
        formatter.dateFormat = "yyyy-MM-dd"
        return formatter
    }()

    static func day(_ text: String) -> Date? { formatter.date(from: text) }

    init() {}

    init(_ data: UsageResponse, metric: UsageMetric) {
        let calendar = Self.calendar
        guard let start = Self.day(data.startDate), let end = Self.day(data.endDate), start <= end else { return }
        let points = Dictionary((data.daily ?? []).map { ($0.date, $0) }, uniquingKeysWith: { first, _ in first })
        let maxValue = points.values.map(metric.value).max() ?? 0
        var cursor = calendar.date(byAdding: .day, value: 1 - calendar.component(.weekday, from: start), to: start)!
        var previousMonth = -1, lastLabel = -4
        while cursor <= end {
            var monthForWeek = -1
            for weekday in 0..<7 {
                let day = calendar.date(byAdding: .day, value: weekday, to: cursor)!
                guard day >= start, day <= end else { continue }
                let month = calendar.component(.month, from: day)
                if monthForWeek < 0 || calendar.component(.day, from: day) == 1 { monthForWeek = month }
                let date = Self.formatter.string(from: day)
                let value = metric.value(points[date])
                cells.append(UsageCell(date: date, week: weeks, weekday: weekday, value: value,
                                       level: Self.level(value, maxValue), point: points[date]))
            }
            if monthForWeek >= 0, monthForWeek != previousMonth {
                if weeks - lastLabel >= 3 { months.append((weeks, "\(monthForWeek)月")); lastLabel = weeks }
                previousMonth = monthForWeek
            }
            weeks += 1
            cursor = calendar.date(byAdding: .day, value: 7, to: cursor)!
        }
    }

    /// Square-root binning keeps quiet days visible next to a single heavy day.
    private static func level(_ value: Int, _ maxValue: Int) -> Int {
        guard value > 0, maxValue > 0 else { return 0 }
        let score = (Double(value) / Double(maxValue)).squareRoot()
        return score <= 0.28 ? 1 : score <= 0.55 ? 2 : score <= 0.8 ? 3 : 4
    }

    static func color(_ level: Int) -> Color {
        level == 0 ? Color.primary.opacity(0.07) : Color.accentColor.opacity([0.3, 0.5, 0.75, 1][level - 1])
    }
}

@MainActor
@Observable
final class UsageModel {
    let api: APIClient
    var period = UsagePeriod.month
    var metric = UsageMetric.tokens
    var selectedModel = ""
    var data: UsageResponse?
    var grid = UsageGrid()
    var activity: UsageResponse?
    var activityGrid = UsageGrid()
    var activityError: String?
    var error: String?
    var loading = true
    var pinned: String?
    var hovered: String?

    init(api: APIClient) { self.api = api }

    func load() async {
        loading = true
        error = nil
        do {
            let response = try await api.usage(period: period, model: selectedModel.isEmpty ? nil : selectedModel)
            try Task.checkCancellation()
            data = response
            error = nil
            grid = UsageGrid(response, metric: metric)
        } catch {
            if Task.isCancelled { return }
            self.error = settingsErrorText(error)
        }
        loading = false
    }

    func loadActivity() async {
        activityError = nil
        activity = nil
        hovered = nil
        pinned = nil
        do {
            let result = try await api.usage(period: nil, model: selectedModel.isEmpty ? nil : selectedModel)
            try Task.checkCancellation()
            activity = result
            activityGrid = UsageGrid(result, metric: metric)
        } catch {
            if !Task.isCancelled { activityError = settingsErrorText(error) }
        }
    }

    func rebuild() {
        if let data { grid = UsageGrid(data, metric: metric) }
        if let activity { activityGrid = UsageGrid(activity, metric: metric) }
    }

    var activeCell: UsageCell? {
        for date in [hovered, pinned, activity?.summary.peakDay] {
            if let date, let cell = activityGrid.cells.first(where: { $0.date == date }) { return cell }
        }
        return nil
    }

    var hasData: Bool { (data?.summary.modelCalls ?? 0) > 0 || !(data?.byModel ?? []).isEmpty }
}

struct UsagePane: View {
    @Environment(\.workspaceWindowSize) private var window
    @State private var model: UsageModel

    init(store: WorkspaceStore) { _model = State(initialValue: UsageModel(api: store.api)) }

    private struct ActivityReload: Hashable { let model: String; let revision: Int }
    private struct Reload: Hashable { let period: UsagePeriod; let model: String; let revision: Int }
    @State private var revision = 0

    var body: some View {
        @Bindable var model = model
        SettingsPage(actions: {
            SettingsSegments(title: "统计时间范围", selection: $model.period, options: [
                (.day, "日"), (.week, "周"), (.month, "月"), (.all, "累计")
            ])
            SettingsHeaderButton("刷新", systemImage: "arrow.clockwise", help: "刷新（⌘R）") { revision += 1 }
                .disabled(model.loading)
                .keyboardShortcut("r")
        }) {
            if let error = model.error {
                SettingsBanner(kind: .error, text: "模型用量加载失败：" + error) { revision += 1 }
            } else if let data = model.data, !model.loading {
                HStack(spacing: 12) {
                    Text(data.startDate == data.endDate ? data.endDate : data.startDate + "  –  " + data.endDate)
                        .monospacedDigit().foregroundStyle(.secondary)
                    filterChip
                    Spacer()
                    if let cost = data.summary.estimatedCostUsd {
                        Text("预估费用 " + SettingsFormat.usd(cost)).foregroundStyle(.secondary)
                    }
                }
                if model.hasData { content(data) }
                if let activity = model.activity {
                    heatmap(activity)
                } else if let error = model.activityError {
                    SettingsBanner(kind: .error, text: "热力图加载失败：" + error) { revision += 1 }
                }
                if model.hasData {
                    trend(data)
                    distribution(data)
                } else {
                    empty
                }
            } else {
                ProgressView("正在读取模型用量统计…").frame(maxWidth: .infinity).padding(.vertical, 40)
            }
        }
        .task(id: Reload(period: model.period, model: model.selectedModel, revision: revision)) { await model.load() }
        .task(id: ActivityReload(model: model.selectedModel, revision: revision)) { await model.loadActivity() }
        .onChange(of: model.metric) { _, _ in model.rebuild() }
    }

    private var empty: some View {
        SettingsEmptyState(title: "暂无用量记录", systemImage: "chart.bar.xaxis",
                           detail: "完成模型调用后，这里会显示用量趋势和模型分布。") {
            if !model.selectedModel.isEmpty {
                Button("查看全部模型") { model.selectedModel = "" }
            } else if model.period != .all {
                Button("查看累计用量") { model.period = .all }
            }
        }
    }

    @ViewBuilder private func content(_ data: UsageResponse) -> some View {
        let summary = data.summary
        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 12), count: window.width >= 1080 ? 4 : 2), spacing: 12) {
            stat("总 Token", SettingsFormat.compact(summary.totalTokens),
                 "输入 \(SettingsFormat.compact(summary.inputTokens)) · 输出 \(SettingsFormat.compact(summary.outputTokens))",
                 "总计 \(SettingsFormat.integer(summary.totalTokens)) tokens")
            stat("模型调用", SettingsFormat.integer(summary.modelCalls),
                 String(format: "累计耗时 %.1f 秒", Double(summary.totalLatencyMs) / 1000))
            stat("缓存命中率", SettingsFormat.rate(summary.cacheHitRate), summary.cacheNote,
                 "仅统计返回缓存数据的调用，未报告的输入不计入分母。")
            stat("平均输出速度", SettingsFormat.speed(summary.avgOutputTokPerSec),
                 "输出 \(SettingsFormat.integer(summary.outputTokens)) tokens")
        }
    }

    private func stat(_ title: String, _ value: String, _ detail: String, _ help: String = "") -> some View {
        VStack(alignment: .leading, spacing: 7) {
            Text(title).font(.callout).foregroundStyle(.secondary)
            Text(value).font(.system(size: 23, weight: .semibold)).minimumScaleFactor(0.65)
            Text(detail).font(.caption).foregroundStyle(.secondary).minimumScaleFactor(0.8)
        }
        .monospacedDigit().lineLimit(1)
        .padding(15)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: 14))
        .help(help.isEmpty ? detail : help)
        .accessibilityElement(children: .combine)
    }

    private func heatmap(_ data: UsageResponse) -> some View {
        let grid = model.activityGrid
        return SettingsCard {
            HStack {
                Text("活动热力图").font(.headline)
                Text("近一年 · 活跃 \(data.summary.activeDays) 天").font(.callout).foregroundStyle(.secondary)
                Spacer()
                Text("连续 \(data.summary.currentStreak) 天 · 最长 \(data.summary.longestStreak) 天")
                    .font(.caption).foregroundStyle(.secondary)
            }
            ScrollView(.horizontal) {
                Chart(grid.cells) { cell in
                    RectangleMark(xStart: .value("周", Double(cell.week) + 0.08), xEnd: .value("周", Double(cell.week) + 0.92),
                                  yStart: .value("星期", Double(6 - cell.weekday) + 0.08), yEnd: .value("星期", Double(6 - cell.weekday) + 0.92))
                        .foregroundStyle(UsageGrid.color(cell.level))
                        .cornerRadius(2)
                        .opacity(model.pinned == nil || model.pinned == cell.date || model.hovered == cell.date ? 1 : 0.55)
                        .accessibilityLabel(cell.summary)
                }
                .chartXScale(domain: 0...Double(max(grid.weeks, 1)))
                .chartYScale(domain: 0...7.0)
                .chartXAxis {
                    AxisMarks(position: .top, values: grid.months.map { Double($0.week) }) { value in
                        AxisValueLabel(anchor: .bottomLeading) {
                            if let week = value.as(Double.self), let month = grid.months.first(where: { Double($0.week) == week }) { Text(month.label) }
                        }
                    }
                }
                .chartYAxis {
                    AxisMarks(position: .leading, values: [5.5, 3.5, 1.5]) { value in
                        AxisValueLabel { if let y = value.as(Double.self) { Text(y == 5.5 ? "一" : y == 3.5 ? "三" : "五") } }
                    }
                }
                .chartOverlay { proxy in
                    GeometryReader { geometry in
                        Rectangle().fill(.clear).contentShape(Rectangle())
                            .onContinuousHover { phase in
                                switch phase {
                                case .active(let point): model.hovered = cell(at: point, proxy, geometry)?.date
                                case .ended: model.hovered = nil
                                }
                            }
                            .onTapGesture { point in
                                guard let date = cell(at: point, proxy, geometry)?.date else { return }
                                model.pinned = model.pinned == date ? nil : date
                            }
                    }
                }
                .frame(height: 130)
                .frame(width: CGFloat(grid.weeks) * 14 + 30)
            }
            .defaultScrollAnchor(.trailing)
            .scrollIndicators(.hidden)
            HStack {
                Text(model.activeCell.map { (model.hovered != nil || model.pinned != nil ? "" : "峰值 ") + $0.summary } ?? "悬停或点击任意日期格查看当日明细")
                    .font(.caption).monospacedDigit().foregroundStyle(.secondary).lineLimit(1)
                Spacer()
                HStack(spacing: 3) {
                    Text("少")
                    ForEach(0..<5, id: \.self) { RoundedRectangle(cornerRadius: 2).fill(UsageGrid.color($0)).frame(width: 10, height: 10) }
                    Text("多")
                }
                .font(.caption).foregroundStyle(.secondary).accessibilityHidden(true)
            }
        }
    }

    private func cell(at point: CGPoint, _ proxy: ChartProxy, _ geometry: GeometryProxy) -> UsageCell? {
        guard let frame = proxy.plotFrame else { return nil }
        let origin = geometry[frame].origin
        guard let (x, y) = proxy.value(at: CGPoint(x: point.x - origin.x, y: point.y - origin.y), as: (Double, Double).self),
              x >= 0, y >= 0, y < 7 else { return nil }
        let week = Int(x), weekday = 6 - Int(y)
        return model.activityGrid.cells.first { $0.week == week && $0.weekday == weekday }
    }

    private struct Bar: Identifiable {
        let id: String
        let label: String
        let value: Int
    }

    private func bars(_ data: UsageResponse) -> [Bar] {
        let metric = model.metric
        if model.period == .day {
            return (data.hourly ?? []).map { hour in
                let label = String(format: "%02d:00", hour.hour)
                let value: Int
                switch metric {
                case .tokens: value = hour.totalTokens
                case .output: value = hour.outputTokens
                case .calls: value = hour.modelCalls
                }
                return Bar(id: label, label: label, value: value)
            }
        }
        if model.period == .all && model.grid.cells.count > 60 {
            let months = Dictionary(grouping: model.grid.cells) { String($0.date.prefix(7)) }
            return months.keys.sorted().map { month in
                Bar(id: month, label: month, value: (months[month] ?? []).reduce(0) { $0 + $1.value })
            }
        }
        return model.grid.cells.map { cell in
            Bar(id: cell.date, label: String(cell.date.suffix(5)), value: cell.value)
        }
    }

    @State private var highlighted: String?

    private func trend(_ data: UsageResponse) -> some View {
        @Bindable var model = model
        let points = bars(data)
        let step = max(1, (points.count + 6) / 7)
        let ticks = points.indices.filter { $0.isMultiple(of: step) }.map { points[$0].id }
        return VStack(alignment: .leading, spacing: 16) {
            HStack {
                Text("用量趋势").font(.headline)
                if let bar = points.first(where: { $0.id == highlighted }) {
                    Text(bar.id + "  ·  " + SettingsFormat.integer(bar.value))
                        .font(.callout).monospacedDigit().foregroundStyle(.secondary)
                }
                Spacer()
                SettingsSegments(title: "用量指标", selection: $model.metric,
                                 options: UsageMetric.allCases.map { ($0, $0.label) })
            }
            Chart(points) { bar in
                BarMark(x: .value("时间", bar.id), y: .value(model.metric.label, bar.value),
                        width: .ratio(0.64))
                    .foregroundStyle(Color.accentColor.opacity(highlighted == nil || highlighted == bar.id ? 0.88 : 0.36))
                    .cornerRadius(4)
            }
            .chartXAxis {
                AxisMarks(values: ticks) { tick in
                    AxisValueLabel {
                        if let bar = points.first(where: { $0.id == tick.as(String.self) }) {
                            Text(bar.label)
                        }
                    }
                }
            }
            .chartYAxis {
                AxisMarks(position: .leading, values: .automatic(desiredCount: 4)) { value in
                    AxisGridLine(stroke: StrokeStyle(dash: [3, 4]))
                    AxisValueLabel { if let number = value.as(Int.self) { Text(SettingsFormat.compact(number)) } }
                }
            }
            .chartOverlay { proxy in
                GeometryReader { geometry in
                    Rectangle().fill(.clear).contentShape(Rectangle())
                        .onContinuousHover { phase in
                            if case .active(let point) = phase, let frame = proxy.plotFrame {
                                highlighted = proxy.value(atX: point.x - geometry[frame].minX, as: String.self)
                            } else {
                                highlighted = nil
                            }
                        }
                }
            }
            .frame(height: 168)
        }
        .padding(.vertical, 12)
        .onDisappear { highlighted = nil }
    }

    @ViewBuilder private var filterChip: some View {
        if !model.selectedModel.isEmpty {
            Button { model.selectedModel = "" } label: {
                Label(model.selectedModel, systemImage: "xmark.circle.fill").font(.caption.monospaced())
            }
            .buttonStyle(.bordered).controlSize(.small).help("清除模型筛选")
        }
    }

    private func distribution(_ data: UsageResponse) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                SettingsSectionTitle("模型分布")
                Spacer()
                if !model.selectedModel.isEmpty { Button("查看全部模型") { model.selectedModel = "" } }
            }
            ForEach(data.byModel ?? []) { row in
                Button { model.selectedModel = model.selectedModel == row.model ? "" : row.model } label: { UsageModelRowView(row: row, selected: model.selectedModel == row.model) }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(model.selectedModel == row.model ? .isSelected : [])
            }
        }
    }
}

private struct UsageModelRowView: View {
    let row: UsageModelRow
    let selected: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(row.model).font(.callout.monospaced()).lineLimit(1).truncationMode(.middle).help(row.model)
                if !row.providerLabel.isEmpty { SettingsChip(row.providerLabel) }
                Spacer()
                Text(SettingsFormat.compact(row.totalTokens)).fontWeight(.semibold).monospacedDigit()
                Text(String(format: "%.1f%%", row.share * 100)).foregroundStyle(.secondary).monospacedDigit()
            }
            GeometryReader { geometry in
                let width = geometry.size.width * max(row.share, row.totalTokens > 0 ? 0.02 : 0)
                let cached = row.totalTokens > 0 ? min(1, Double(row.cachedTokens) / Double(row.totalTokens)) : 0
                ZStack(alignment: .leading) {
                    Capsule().fill(.quaternary)
                    Capsule().fill(Color.accentColor.opacity(0.55)).frame(width: width)
                    Capsule().fill(Color.accentColor).frame(width: width * cached)
                }
            }
            .frame(height: 6)
            .accessibilityHidden(true)
            SettingsFlowLayout(spacing: 10) {
                Text("输入 " + SettingsFormat.compact(row.inputTokens))
                Text("输出 " + SettingsFormat.compact(row.outputTokens))
                if row.reasoningTokens > 0 { Text("含推理 " + SettingsFormat.compact(row.reasoningTokens)) }
                Text("缓存 " + SettingsFormat.rate(row.cacheHitRate))
                Text("速度 " + SettingsFormat.speed(row.avgOutputTokPerSec))
                Text(SettingsFormat.integer(row.modelCalls) + " 次调用")
                if let cost = row.estimatedCostUsd { Text(SettingsFormat.usd(cost)) }
            }
            .font(.caption).monospacedDigit().foregroundStyle(.secondary)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(selected ? Color.primary.opacity(0.07) : .clear, in: RoundedRectangle(cornerRadius: 8))
        .accessibilityAddTraits(selected ? .isSelected : [])
        .contentShape(Rectangle())
    }
}
