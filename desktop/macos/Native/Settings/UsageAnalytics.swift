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

enum UsagePeriod: String, CaseIterable {
    case day, week, month, all

    var label: String {
        switch self {
        case .day: "日"
        case .week: "周"
        case .month: "月"
        case .all: "累计"
        }
    }
}

struct UsageHour: Decodable {
    let hour: Int
    let totalTokens: Int
    let outputTokens: Int
    let modelCalls: Int
}

protocol UsageClient: Sendable {
    func usage(period: UsagePeriod?, model: String?) async throws -> UsageResponse
}

extension UsagePeriod {
    static func query(_ period: UsagePeriod?, model: String?) -> [(String, String?)] {
        let zone = TimeZone.current
        return [
            ("period", period?.rawValue), ("days", period == nil ? "365" : nil), ("timezone", zone.identifier),
            ("tz_offset", String(zone.secondsFromGMT() / 60)), ("model", model)
        ]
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

    var summary: String { summary(modelLabel: { $0 }) }

    func summary(modelLabel: (String) -> String) -> String {
        guard let point, point.totalTokens > 0 || point.modelCalls > 0 else { return date + " · 当日无模型调用" }
        var parts = [date, SettingsFormat.compact(point.totalTokens) + " Token",
                     "输入 " + SettingsFormat.compact(point.inputTokens) + " · 输出 " + SettingsFormat.compact(point.outputTokens),
                     SettingsFormat.integer(point.modelCalls) + " 次调用"]
        if let cost = point.estimatedCostUsd { parts.append(SettingsFormat.usd(cost)) }
        if let top = point.topModel, !top.isEmpty { parts.append(modelLabel(top)) }
        return parts.joined(separator: " · ")
    }
}

struct UsageGrid {
    var cells: [UsageCell] = []
    var peak: UsageCell?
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
        var previousMonth = -1
        while cursor <= end {
            var monthForWeek = -1
            for weekday in 0..<7 {
                let day = calendar.date(byAdding: .day, value: weekday, to: cursor)!
                guard day >= start, day <= end else { continue }
                let month = calendar.component(.month, from: day)
                if monthForWeek < 0 || calendar.component(.day, from: day) == 1 { monthForWeek = month }
                let date = Self.formatter.string(from: day)
                let value = metric.value(points[date])
                let cell = UsageCell(date: date, week: weeks, weekday: weekday, value: value,
                                     level: Self.level(value, maxValue), point: points[date])
                cells.append(cell)
                // Match the server's latest-day tie break, using the selected metric.
                if value > 0 && value == maxValue { peak = cell }
            }
            if monthForWeek >= 0, monthForWeek != previousMonth {
                // A short leading month can leave just one column for two labels.
                let labelWeek = weeks == 1 ? 2 : weeks
                if labelWeek == weeks || calendar.date(byAdding: .day, value: 7, to: cursor)! <= end {
                    months.append((labelWeek, "\(monthForWeek)月"))
                }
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
        #if os(iOS)
        let accent = Color.cloudBlue
        #else
        let accent = Color.accentColor
        #endif
        return level == 0 ? Color.primary.opacity(0.07) : accent.opacity([0.3, 0.5, 0.75, 1][level - 1])
    }
}

@MainActor
@Observable
final class UsageModel {
    let api: any UsageClient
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

    init(api: any UsageClient) { self.api = api }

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
            self.error = error.localizedDescription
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
            if !Task.isCancelled { activityError = error.localizedDescription }
        }
    }

    func rebuild() {
        if let data { grid = UsageGrid(data, metric: metric) }
        if let activity { activityGrid = UsageGrid(activity, metric: metric) }
    }

    var activeCell: UsageCell? {
        for date in [hovered, pinned] {
            if let date, let cell = activityGrid.cells.first(where: { $0.date == date }) { return cell }
        }
        return activityGrid.peak
    }

    struct Bar: Identifiable {
        let id: String
        let label: String
        let value: Int
    }

    static func trendTicks(_ bars: [Bar], limit: Int) -> [String] {
        guard bars.count > limit else { return bars.map(\.id) }
        return (0..<limit).map { bars[$0 * (bars.count - 1) / (limit - 1)].id }
    }

    static func trendAnchor(_ tick: String?, in bars: [Bar]) -> UnitPoint {
        guard bars.count > 2 else { return .top }
        if tick == bars.first?.id { return .topLeading }
        if tick == bars.last?.id { return .topTrailing }
        return .top
    }

    func bars(_ data: UsageResponse) -> [Bar] {
        if period == .day {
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
        if period == .all && grid.cells.count > 60 {
            let months = Dictionary(grouping: grid.cells) { String($0.date.prefix(7)) }
            return months.keys.sorted().map { month in
                Bar(id: month, label: month, value: (months[month] ?? []).reduce(0) { $0 + $1.value })
            }
        }
        return grid.cells.map { cell in
            Bar(id: cell.date, label: String(cell.date.suffix(5)), value: cell.value)
        }
    }

    var hasData: Bool { (data?.summary.modelCalls ?? 0) > 0 || !(data?.byModel ?? []).isEmpty }
}

struct UsageHeatmap: View {
    let model: UsageModel
    #if os(iOS)
    private let cellSize: CGFloat = 22
    #else
    private let cellSize: CGFloat = 14
    @State private var weekWidth: CGFloat = 14
    #endif

    var body: some View {
        HStack(alignment: .bottom, spacing: 6) {
            VStack(spacing: 0) {
                ForEach(0..<7, id: \.self) { day in
                    Text(["", "一", "", "三", "", "五", ""][day])
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .frame(height: cellSize)
                }
            }
            .accessibilityHidden(true)
            #if os(iOS)
            ScrollView(.horizontal) {
                calendar.frame(width: CGFloat(model.activityGrid.weeks) * cellSize)
            }
            .defaultScrollAnchor(.trailing)
            .scrollIndicators(.hidden)
            #else
            // Fit the entire year even when the settings pane is resized in place.
            calendar.frame(maxWidth: .infinity)
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width in
                    weekWidth = width / CGFloat(max(model.activityGrid.weeks, 1))
                }
            #endif
        }
    }

    private var axisMonths: [(week: Int, label: String)] {
        #if os(macOS)
        // In a compressed chart, center the second label over its month
        // when the partial first month only has two columns.
        return model.activityGrid.months.map { month in
            let week = month.week == 2 && weekWidth < 13 ? 3 : month.week
            let label = weekWidth < 9 ? String(month.label.dropLast()) : month.label
            return (week, label)
        }
        #else
        return model.activityGrid.months
        #endif
    }

    private var calendar: some View {
        let grid = model.activityGrid
        let labels = axisMonths
        return Chart(grid.cells) { cell in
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
            AxisMarks(position: .top, values: labels.map { Double($0.week) }) { value in
                AxisValueLabel(anchor: .bottomLeading) {
                    if let week = value.as(Double.self), let month = labels.first(where: { Double($0.week) == week }) { Text(month.label) }
                }
            }
        }
        .chartYAxis(.hidden)
        .chartPlotStyle { plot in plot.frame(height: cellSize * 7) }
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
    }

    private func cell(at point: CGPoint, _ proxy: ChartProxy, _ geometry: GeometryProxy) -> UsageCell? {
        guard let frame = proxy.plotFrame else { return nil }
        let origin = geometry[frame].origin
        guard let (x, y) = proxy.value(at: CGPoint(x: point.x - origin.x, y: point.y - origin.y), as: (Double, Double).self),
              x >= 0, y >= 0, y < 7 else { return nil }
        let week = Int(x), weekday = 6 - Int(y)
        return model.activityGrid.cells.first { $0.week == week && $0.weekday == weekday }
    }
}

enum SettingsFormat {
    static func integer(_ value: Int) -> String { value.formatted(.number.grouping(.automatic)) }

    static func compact(_ value: Int) -> String {
        let number = Double(value)
        if value <= 0 { return "0" }
        if number >= 1_000_000_000 { return String(format: "%.2fB", number / 1_000_000_000) }
        if number >= 1_000_000 { return String(format: number >= 10_000_000 ? "%.1fM" : "%.2fM", number / 1_000_000) }
        if number >= 10_000 { return String(format: "%.1fK", number / 1_000) }
        if number >= 1_000 { return String(format: "%.2fK", number / 1_000) }
        return integer(value)
    }

    static func rate(_ value: Double?) -> String {
        guard let value, value.isFinite else { return "未上报" }
        let percent = min(100, max(0, value * 100))
        return percent == 0 || percent == 100 ? "\(Int(percent))%" : String(format: "%.1f%%", percent)
    }

    static func speed(_ value: Double?) -> String {
        guard let value, value.isFinite, value > 0 else { return "—" }
        return (value >= 100 ? integer(Int(value.rounded())) : String(format: "%.1f", value)) + " tok/s"
    }

    static func usd(_ value: Double) -> String {
        value.formatted(.currency(code: "USD").precision(.fractionLength(0...4)))
    }
}
