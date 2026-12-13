import Charts
import SwiftUI

struct MemoryEntry: Decodable, Identifiable {
    let id: String
    let content: String
    let kind: String
    let scope: String
    let pinned: Bool
    let hitCount: Int
    let status: String
    let updatedAt: String

    var type: String {
        ["preference": "偏好", "decision": "决策", "constraint": "约束",
         "lesson": "经验", "fact": "事实"][kind] ?? kind
    }
}

struct MemoriesPage: View {
    let api: CloudAPI
    @State private var query = ""
    @State private var scope = "all"
    @State private var archived = false

    var body: some View {
        CloudPage {
            let rows: [MemoryEntry]? = try await api.get("project-memories", query: [
                URLQueryItem(name: "include_archived", value: "true")
            ])
            return rows ?? []
        } content: { rows in
            let filtered = rows.filter {
                ($0.status == "archived") == archived && (scope == "all" || $0.scope == scope)
                    && (query.isEmpty || $0.content.localizedCaseInsensitiveContains(query) || $0.type.contains(query))
            }
            List {
                Picker("范围", selection: $scope) {
                    Text("全部").tag("all")
                    Text("项目").tag("project")
                    Text("全局").tag("global")
                }
                .pickerStyle(.segmented)
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
                if filtered.isEmpty {
                    ContentUnavailableView(query.isEmpty ? (archived ? "暂无归档记忆" : "暂无记忆") : "没有匹配的记忆", systemImage: "brain")
                        .listRowBackground(Color.clear)
                }
                ForEach(filtered) { entry in
                    VStack(alignment: .leading, spacing: 9) {
                        HStack {
                            if entry.pinned { Image(systemName: "pin.fill").accessibilityLabel("置顶") }
                            Text(entry.scope == "global" ? "全局" : "项目")
                            Text("·")
                            Text(entry.type)
                            Spacer()
                            Text(String(entry.updatedAt.prefix(10)))
                        }
                        .font(.caption.weight(.medium)).foregroundStyle(.secondary)
                        Text(entry.content).lineSpacing(3).textSelection(.enabled)
                        Text("引用 \(entry.hitCount) 次").font(.caption).foregroundStyle(.secondary)
                    }
                    .padding(.vertical, 6)
                }
            }
            .searchable(text: $query, prompt: "搜索内容或类型")
        }
        .navigationTitle(archived ? "已归档记忆" : "记忆")
        .toolbar {
            Button(archived ? "当前记忆" : "已归档", systemImage: archived ? "tray" : "archivebox") {
                archived.toggle()
            }
        }
    }
}

struct UsageReport: Decodable {
    struct Summary: Decodable {
        let totalTokens, inputTokens, outputTokens, cachedTokens, reasoningTokens: Int
        let modelCalls, activeDays: Int
        let cacheHitRate, estimatedCostUsd: Double?
    }
    struct Daily: Decodable {
        let date: String
        let totalTokens: Int
    }
    struct Breakdown: Decodable {
        let model: String
        let providerName: String?
        let totalTokens: Int
        let share: Double
    }
    let startDate, endDate: String
    let summary: Summary
    let daily: [Daily]
    let byModel: [Breakdown]?

    // The server omits inactive days. Preserve their positions on the time axis.
    var calendarDays: [Daily] {
        let style = Date.ISO8601FormatStyle().year().month().day()
        guard let first = try? style.parse(startDate), let last = try? style.parse(endDate) else { return daily }
        let count = Int(last.timeIntervalSince(first) / 86400) + 1
        guard (1...366).contains(count) else { return daily }
        var tokens: [String: Int] = [:]
        for point in daily { tokens[point.date] = point.totalTokens }
        return (0..<count).map { offset in
            let date = style.format(first.addingTimeInterval(Double(offset) * 86400))
            return Daily(date: date, totalTokens: tokens[date] ?? 0)
        }
    }
}

struct UsagePage: View {
    let api: CloudAPI
    @State private var days = 30

    var body: some View {
        VStack(spacing: 0) {
            Picker("时间范围", selection: $days) {
                Text("30 天").tag(30)
                Text("90 天").tag(90)
                Text("一年").tag(365)
            }
            .pickerStyle(.segmented)
            .padding(.horizontal)
            CloudPage {
                let report: UsageReport = try await api.get("usage", query: [
                    URLQueryItem(name: "days", value: String(days)),
                    URLQueryItem(name: "tz_offset", value: String(TimeZone.current.secondsFromGMT() / 60))
                ])
                return report
            } content: { report in
                UsageDetails(report: report, points: report.calendarDays)
            }
            .id(days)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(Color(uiColor: .systemGroupedBackground))
        .navigationTitle("用量")
    }
}

private struct UsageDetails: View {
    let report: UsageReport
    let points: [UsageReport.Daily]
    @State private var index: Int?

    var body: some View {
        let summary = report.summary
        List {
            Section {
                VStack(alignment: .leading, spacing: 10) {
                    Text("Token 总量").font(.subheadline).foregroundStyle(.secondary)
                    Text(summary.totalTokens.formatted())
                        .font(.largeTitle.bold()).monospacedDigit().lineLimit(1).minimumScaleFactor(0.65)
                    Text("\(report.startDate) 至 \(report.endDate)").font(.footnote).foregroundStyle(.secondary)
                    if summary.totalTokens == 0 {
                        Label("这段时间暂无用量", systemImage: "chart.bar")
                            .foregroundStyle(.secondary).frame(maxWidth: .infinity, minHeight: 100)
                    } else {
                        Chart(points.indices, id: \.self) { day in
                            BarMark(x: .value("天", day), y: .value("Token", points[day].totalTokens))
                                .cornerRadius(points.count <= 30 ? 2 : 0)
                                .foregroundStyle(Color.teal.opacity(index == nil || index == day ? 1 : 0.3))
                                .accessibilityLabel(points[day].date)
                                .accessibilityValue("\(points[day].totalTokens.formatted()) Token")
                            if index == day {
                                RuleMark(x: .value("选中日期", day)).foregroundStyle(.secondary)
                            }
                        }
                        .chartXScale(range: .plotDimension(startPadding: 22, endPadding: 22))
                        .chartXAxis {
                            AxisMarks(values: [0, points.count / 2, points.count - 1]) { value in
                                if let day = value.as(Int.self), points.indices.contains(day) {
                                    AxisValueLabel(anchor: .top, collisionResolution: .disabled) {
                                        Text(String(points[day].date.suffix(5)))
                                    }
                                }
                            }
                        }
                        .chartXSelection(value: $index)
                        .frame(height: 125)
                        if let index, points.indices.contains(index) {
                            let day = points[index]
                            Text("\(day.date) 当日用量 · \(day.totalTokens.formatted()) Token")
                                .font(.footnote).monospacedDigit()
                        } else {
                            Text("轻点或拖动查看当日用量").font(.footnote).foregroundStyle(.secondary)
                        }
                    }
                }
                .padding(.vertical, 8)
                LabeledContent("模型调用", value: summary.modelCalls.formatted())
                LabeledContent("活跃天数", value: "\(summary.activeDays) 天")
                let cost = summary.estimatedCostUsd?.formatted(.currency(code: "USD").precision(.fractionLength(2...5)))
                LabeledContent("预估费用", value: cost ?? "暂无估价")
            }
            Section("Token 明细") {
                LabeledContent("输入", value: summary.inputTokens.formatted())
                LabeledContent("输出", value: summary.outputTokens.formatted())
                LabeledContent("推理", value: summary.reasoningTokens.formatted())
                LabeledContent("缓存", value: summary.cachedTokens.formatted())
                if let rate = summary.cacheHitRate {
                    LabeledContent("缓存命中率", value: rate.formatted(.percent.precision(.fractionLength(1))))
                }
            }
            if let rows = report.byModel, !rows.isEmpty {
                Section("按模型") {
                    ForEach(rows.indices, id: \.self) { i in
                        let row = rows[i]
                        VStack(alignment: .leading, spacing: 7) {
                            LabeledContent(row.model, value: row.totalTokens.formatted())
                            if let provider = row.providerName {
                                Text(provider).font(.caption).foregroundStyle(.secondary)
                            }
                            HStack {
                                ProgressView(value: row.share).tint(.teal)
                                Text(row.share.formatted(.percent.precision(.fractionLength(1))))
                                    .font(.caption).foregroundStyle(.secondary)
                            }
                        }
                        .padding(.vertical, 4)
                    }
                }
            }
        }
        .monospacedDigit()
    }
}
