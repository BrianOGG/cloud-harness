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
    var days: Int
    var startDate: String
    var endDate: String
    var summary: UsageSummary
    var daily: [UsageDailyPoint]?
    var byModel: [UsageModelRow]?
}

extension APIClient {
    func usage(days: Int, model: String?) async throws -> UsageResponse {
        let offset = TimeZone.current.secondsFromGMT() / 60
        return try await fetch("/v1/usage" + Self.query([("days", String(days)), ("tz_offset", String(offset)), ("model", model)]))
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
    let day: Date
    let week: Int
    let weekday: Int
    let value: Int
    let level: Int
    let point: UsageDailyPoint?
    var id: String { date }

    var summary: String {
        guard let point, point.totalTokens > 0 || point.modelCalls > 0 else { return date + " · 当日无模型调用" }
        var parts = [date, SettingsFormat.compact(point.totalTokens) + " tokens",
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
                cells.append(UsageCell(date: date, day: day, week: weeks, weekday: weekday, value: value,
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
    var days = 365
    var metric = UsageMetric.tokens
    var selectedModel = ""
    var data: UsageResponse?
    var grid = UsageGrid()
    var error: String?
    var loading = true
    var pinned: String?
    var hovered: String?

    init(api: APIClient) { self.api = api }

    func load() async {
        loading = true
        do {
            let response = try await api.usage(days: days, model: selectedModel.isEmpty ? nil : selectedModel)
            data = response
            error = nil
            hovered = nil
            if let pinned, !(response.daily ?? []).contains(where: { $0.date == pinned }) { self.pinned = nil }
            rebuild()
        } catch {
            if isCancellation(error) { return }
            self.error = settingsErrorText(error)
        }
        loading = false
    }

    func rebuild() { grid = data.map { UsageGrid($0, metric: metric) } ?? UsageGrid() }

    var activeCell: UsageCell? {
        for date in [hovered, pinned, data?.summary.peakDay] {
            if let date, let cell = grid.cells.first(where: { $0.date == date }) { return cell }
        }
        return nil
    }

    var hasData: Bool { (data?.summary.modelCalls ?? 0) > 0 || !(data?.byModel ?? []).isEmpty }
}

struct UsagePane: View {
    @State private var model: UsageModel

    init(store: WorkspaceStore) { _model = State(initialValue: UsageModel(api: store.api)) }

    private struct Reload: Hashable { let days: Int; let model: String; let revision: Int }
    @State private var revision = 0

    var body: some View {
        @Bindable var model = model
        SettingsPage {
            Text("按本地日历统计模型 Token 消耗、缓存命中率与输出速度").font(.subheadline).foregroundStyle(.secondary)
            if let error = model.error {
                SettingsBanner(kind: .error, text: "模型用量加载失败：" + error) { revision += 1 }
            } else if let data = model.data {
                if model.hasData { content(data) } else { empty(data) }
            } else {
                ProgressView("正在读取模型用量统计…").frame(maxWidth: .infinity).padding(.vertical, 40)
            }
        }
        .toolbar {
            ToolbarItem {
                Picker("统计时间范围", selection: $model.days) {
                    Text("30 天").tag(30)
                    Text("90 天").tag(90)
                    Text("近 1 年").tag(365)
                }
                .pickerStyle(.segmented)
            }
            ToolbarItem {
                Button("刷新", systemImage: "arrow.clockwise") { revision += 1 }
                    .disabled(model.loading).keyboardShortcut("r").help("刷新（⌘R）")
            }
        }
        .task(id: Reload(days: model.days, model: model.selectedModel, revision: revision)) { await model.load() }
        .onChange(of: model.days) { _, _ in model.pinned = nil }
        .onChange(of: model.metric) { _, _ in model.rebuild() }
    }

    @ViewBuilder private func empty(_ data: UsageResponse) -> some View {
        let filtered = !model.selectedModel.isEmpty
        ContentUnavailableView {
            Label(filtered ? "模型 \(model.selectedModel) 在近 \(data.days) 天内暂无用量记录" : "近 \(data.days) 天暂无模型用量记录", systemImage: "chart.bar.xaxis")
        } description: {
            Text(filtered ? "当前模型筛选没有匹配记录。清除筛选可查看全部模型的用量。" : "发起对话并完成模型调用后，这里会自动生成活动热力图与各模型消耗分布。")
        } actions: {
            if filtered { Button("查看全部模型") { model.selectedModel = "" }.buttonStyle(.borderedProminent) }
            else if model.days != 365 { Button("查看近 1 年") { model.days = 365 }.buttonStyle(.borderedProminent) }
            Button("刷新数据") { revision += 1 }
        }
    }

    @ViewBuilder private func content(_ data: UsageResponse) -> some View {
        let summary = data.summary
        let reported = summary.cacheReportedInputTokens > 0
        SettingsStatGrid {
            SettingsStatTile(label: "总 Token" + (model.selectedModel.isEmpty ? "" : " · " + model.selectedModel),
                             value: SettingsFormat.compact(summary.totalTokens),
                             note: "输入 \(SettingsFormat.compact(summary.inputTokens)) · 输出 \(SettingsFormat.compact(summary.outputTokens))",
                             help: "总计 \(SettingsFormat.integer(summary.totalTokens)) tokens（输入 \(SettingsFormat.integer(summary.inputTokens)) · 输出 \(SettingsFormat.integer(summary.outputTokens))）")
            SettingsStatTile(label: "缓存命中率", value: SettingsFormat.rate(summary.cacheHitRate),
                             note: reported ? "命中 \(SettingsFormat.compact(summary.cachedTokens)) tokens" : "当前范围未上报缓存",
                             help: reported ? "缓存命中 \(SettingsFormat.integer(summary.cachedTokens)) / 已上报输入 \(SettingsFormat.integer(summary.cacheReportedInputTokens))" : "模型未上报缓存指标")
            SettingsStatTile(label: "平均输出速度", value: SettingsFormat.speed(summary.avgOutputTokPerSec),
                             note: "\(SettingsFormat.integer(summary.modelCalls)) 次调用" + (summary.estimatedCostUsd.map { " · " + SettingsFormat.usd($0) } ?? ""),
                             help: summary.totalLatencyMs > 0 ? String(format: "累计模型耗时 %.1fs", Double(summary.totalLatencyMs) / 1000) : "暂无耗时记录")
            SettingsStatTile(label: "活跃天数", value: "\(summary.activeDays) 天",
                             note: "连续 \(summary.currentStreak) 天 · 最长 \(summary.longestStreak) 天",
                             help: summary.peakDay.map { "单日峰值：\($0)（\(SettingsFormat.integer(summary.peakDayTokens)) tokens）" })
        }
        heatmap(data)
        trend(data)
        distribution(data)
    }

    private func heatmap(_ data: UsageResponse) -> some View {
        @Bindable var model = model
        let grid = model.grid
        return SettingsCard {
            HStack {
                Label("活动热力图", systemImage: "flame").font(.headline)
                Text("\(data.startDate) ~ \(data.endDate)").font(.caption).monospacedDigit().foregroundStyle(.secondary)
                filterChip
                Spacer()
                Picker("热力图指标", selection: $model.metric) {
                    ForEach(UsageMetric.allCases) { Text($0.label).tag($0) }
                }
                .pickerStyle(.segmented).labelsHidden().fixedSize()
            }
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
            .frame(maxWidth: grid.weeks < 20 ? CGFloat(grid.weeks) * 18 + 30 : .infinity, alignment: .leading)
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
        return model.grid.cells.first { $0.week == week && $0.weekday == weekday }
    }

    private func trend(_ data: UsageResponse) -> some View {
        SettingsCard {
            Label("每日" + model.metric.label, systemImage: "chart.bar").font(.headline)
            Chart(model.grid.cells) { cell in
                BarMark(x: .value("日期", cell.day, unit: .day), y: .value(model.metric.label, cell.value))
                    .foregroundStyle(cell.date == model.pinned ? Color.accentColor : Color.accentColor.opacity(0.65))
            }
            .chartYAxis {
                AxisMarks { value in
                    AxisGridLine()
                    AxisValueLabel { if let number = value.as(Int.self) { Text(SettingsFormat.compact(number)) } }
                }
            }
            .frame(height: 140)
        }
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
                SettingsSectionTitle("模型分布", detail: "点击任意模型可筛选热力图")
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
        .background(selected ? AnyShapeStyle(Color.accentColor.opacity(0.12)) : AnyShapeStyle(.background.secondary), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(selected ? AnyShapeStyle(Color.accentColor) : AnyShapeStyle(.separator)))
        .contentShape(Rectangle())
    }
}
