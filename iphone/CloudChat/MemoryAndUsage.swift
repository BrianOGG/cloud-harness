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
    @State private var reloadID = UUID()
    @Environment(\.dynamicTypeSize) private var typeSize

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
                CloudChoices(title: "记忆范围", options: ["all", "project", "global"], selection: $scope) {
                    ["all": "全部", "project": "项目", "global": "全局"][$0] ?? $0
                }
                .sensoryFeedback(.selection, trigger: scope)
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
                if filtered.isEmpty {
                    if query.isEmpty {
                        EmptySettings(symbol: archived ? "archivebox" : "brain",
                                      title: archived ? "暂无已归档记忆" : "暂无记忆")
                    } else {
                        ContentUnavailableView.search(text: query).listRowBackground(Color.clear)
                    }
                }
                ForEach(filtered) { entry in
                    VStack(alignment: .leading, spacing: 9) {
                        HStack {
                            if entry.pinned {
                                Image(systemName: "pin.fill").foregroundStyle(Color.cloudBlue).accessibilityLabel("置顶")
                            }
                            Text("\(entry.scope == "global" ? "全局" : "项目") · \(entry.type)")
                            if !typeSize.isAccessibilitySize {
                                Spacer()
                                Text(String(entry.updatedAt.prefix(10)))
                            }
                        }
                        .font(.caption.weight(.medium)).foregroundStyle(.secondary)
                        Text(entry.content).lineSpacing(3).textSelection(.enabled)
                        if typeSize.isAccessibilitySize {
                            Text(String(entry.updatedAt.prefix(10))).font(.caption).foregroundStyle(.secondary)
                        }
                        Label("引用 \(entry.hitCount) 次", systemImage: "quote.bubble")
                            .font(.caption).foregroundStyle(.secondary)
                    }
                    .padding(.vertical, 6)
                    .contextMenu {
                        Button("复制记忆", systemImage: "doc.on.doc") { UIPasteboard.general.string = entry.content }
                    }
                }
            }
            .refreshable { reloadID = UUID() }
        }
        .id(reloadID)
        .searchable(text: $query, prompt: "搜索内容或类型")
        .navigationTitle(archived ? "已归档记忆" : "记忆中心")
        .navigationBarTitleDisplayMode(.inline)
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
        let cacheReportedInputTokens: Int?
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
    @State private var reloadID = UUID()

    var body: some View {
        VStack(spacing: 0) {
            CloudChoices(title: "时间范围", options: [30, 90, 365], selection: $days) {
                $0 == 365 ? "一年" : "\($0) 天"
            }
            .sensoryFeedback(.selection, trigger: days)
            .padding(.horizontal)
            .padding(.top, 8)
            CloudPage {
                let report: UsageReport = try await api.get("usage", query: [
                    URLQueryItem(name: "days", value: String(days)),
                    URLQueryItem(name: "tz_offset", value: String(TimeZone.current.secondsFromGMT() / 60))
                ])
                return report
            } content: { report in
                UsageDetails(report: report, points: report.calendarDays)
                    .refreshable { reloadID = UUID() }
            }
            .id(days)
            .id(reloadID)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(Color(uiColor: .systemGroupedBackground))
        .navigationTitle("模型用量")
        .navigationBarTitleDisplayMode(.inline)
    }
}

private struct UsageDetails: View {
    let report: UsageReport
    let points: [UsageReport.Daily]
    @State private var index: Int?
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let summary = report.summary
        List {
            Section {
                VStack(alignment: .leading, spacing: 10) {
                    let selected = index.flatMap { points.indices.contains($0) ? points[$0] : nil }
                    let total = selected?.totalTokens ?? summary.totalTokens
                    HStack {
                        Text(selected == nil ? "Token 总量" : "当日 Token").font(.subheadline).foregroundStyle(.secondary)
                        Spacer()
                        if selected != nil {
                            Button("查看区间总量", systemImage: "arrow.uturn.backward") { index = nil }
                                .labelStyle(.iconOnly).buttonStyle(.borderless).tint(.cloudBlue)
                                .frame(width: 44, height: 44)
                        }
                    }
                    .frame(minHeight: 44)
                    Text(total.formatted())
                        .font(typeSize.isAccessibilitySize ? .title3.bold() : .largeTitle.bold())
                        .monospacedDigit().lineLimit(1).minimumScaleFactor(0.5)
                        .contentTransition(reduceMotion ? .identity : .numericText(value: Double(total)))
                        .animation(reduceMotion ? nil : .easeOut(duration: 0.16), value: total)
                    Text(selected?.date ?? "\(report.startDate) 至 \(report.endDate)")
                        .font(.footnote).foregroundStyle(.secondary)
                    if summary.totalTokens == 0 {
                        Label("这段时间暂无用量", systemImage: "chart.bar")
                            .foregroundStyle(.secondary).frame(maxWidth: .infinity, minHeight: 100)
                    } else {
                        Chart(points.indices, id: \.self) { day in
                            BarMark(x: .value("天", day), y: .value("Token", points[day].totalTokens))
                                .cornerRadius(points.count <= 30 ? 2 : 0)
                                .foregroundStyle(Color.cloudBlue.opacity(index == nil || index == day ? 1 : 0.3))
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
                                    AxisValueLabel(anchor: .top) {
                                        Text(String(points[day].date.suffix(5)))
                                    }
                                }
                            }
                        }
                        .chartXSelection(value: $index)
                        .sensoryFeedback(.selection, trigger: index)
                        .frame(height: typeSize.isAccessibilitySize ? 180 : 144)
                        .accessibilityHint("轻点或拖动查看当日用量")
                    }
                }
                .padding(.vertical, 8)
            }
            Section("区间统计") {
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
                    if let reported = summary.cacheReportedInputTokens, reported > 0 {
                        Text("仅统计上报缓存数据的调用，输入共 \(reported.formatted()) Token。")
                            .font(.footnote).foregroundStyle(.secondary)
                    }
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
                                ProgressView(value: row.share).tint(.cloudBlue)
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
