import Charts
import SwiftUI

struct UsageView: View {
    let client: APIClient
    @State private var days = 30
    @State private var model = ""
    @State private var data: UsageAnalytics?
    @State private var error: String?

    private struct Query: Equatable {
        var days: Int
        var model: String
    }

    var body: some View {
        Loadable(value: data, error: error, retry: load) { data in
            List {
                Section {
                    Picker("时间范围", selection: $days) {
                        Text("30 天").tag(30)
                        Text("90 天").tag(90)
                        Text("一年").tag(365)
                    }
                    .pickerStyle(.segmented)
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
                    Picker("模型", selection: $model) {
                        Text("全部模型").tag("")
                        ForEach(data.availableModels, id: \.self) { Text($0).tag($0) }
                    }
                }
                if data.summary.modelCalls == 0 {
                    ContentUnavailableView("暂无用量记录", systemImage: "chart.bar",
                                           description: Text("近 \(data.days) 天没有模型调用。"))
                        .listRowBackground(Color.clear)
                } else {
                    summary(data.summary)
                    Section("每日 Token") { chart(data.daily) }
                    Section("按模型") { ForEach(data.byModel) { modelRow($0) } }
                }
            }
            .refreshable { await load() }
        }
        .navigationTitle("模型用量")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: Query(days: days, model: model)) { await load() }
    }

    private func summary(_ value: UsageSummary) -> some View {
        Section {
            LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], alignment: .leading, spacing: 14) {
                Metric(label: "总 Token", value: Format.compact(value.totalTokens), detail: Format.integer(value.totalTokens))
                Metric(label: "预估费用", value: Format.cost(value.estimatedCostUsd), detail: "按模型公开价格估算")
                Metric(label: "模型调用", value: Format.integer(value.modelCalls), detail: "活跃 \(value.activeDays) 天")
                Metric(label: "输出速度", value: Format.speed(value.avgOutputTokPerSec), detail: "平均")
                Metric(label: "输入 / 输出", value: Format.compact(value.inputTokens) + " / " + Format.compact(value.outputTokens),
                       detail: "思考 " + Format.compact(value.reasoningTokens))
                Metric(label: "缓存命中", value: Format.percent(value.cacheHitRate), detail: "命中 " + Format.compact(value.cachedTokens))
                Metric(label: "连续使用", value: "\(value.currentStreak) 天", detail: "最长 \(value.longestStreak) 天")
                Metric(label: "峰值日", value: value.peakDay ?? "—", detail: Format.compact(value.peakDayTokens) + " Token")
            }
            .padding(.vertical, 4)
        }
    }

    private func chart(_ daily: [UsageDay]) -> some View {
        Chart(daily) { point in
            if let day = point.day {
                BarMark(x: .value("日期", day, unit: .day), y: .value("输入", point.inputTokens))
                    .foregroundStyle(by: .value("类型", "输入"))
                BarMark(x: .value("日期", day, unit: .day), y: .value("输出", point.outputTokens))
                    .foregroundStyle(by: .value("类型", "输出"))
            }
        }
        .chartXScale(domain: domain)
        .chartYAxis {
            AxisMarks { value in
                AxisGridLine()
                AxisValueLabel { if let number = value.as(Int.self) { Text(Format.compact(number)) } }
            }
        }
        .frame(height: 180)
        .padding(.vertical, 6)
        .accessibilityIdentifier("usage-chart")
    }

    /// The whole requested window, so a single active day does not fill the chart.
    private var domain: ClosedRange<Date> {
        let end = data.flatMap { Format.day.date(from: $0.endDate) } ?? Date()
        let start = data.flatMap { Format.day.date(from: $0.startDate) } ?? end
        return start...max(start, end).addingTimeInterval(86_400)
    }

    private func modelRow(_ row: UsageModel) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline) {
                Text(row.model).font(.callout.weight(.medium))
                if !row.providerLabel.isEmpty { Text(row.providerLabel).font(.caption).foregroundStyle(.secondary) }
                Spacer()
                Text(String(format: "%.1f%%", row.share * 100)).font(.callout.monospacedDigit())
            }
            ProgressView(value: min(max(row.share, 0), 1))
            Text("\(Format.compact(row.totalTokens)) Token · \(Format.integer(row.modelCalls)) 次调用 · \(Format.cost(row.estimatedCostUsd)) · \(Format.speed(row.avgOutputTokPerSec))")
                .font(.caption).foregroundStyle(.secondary)
        }
        .padding(.vertical, 2)
    }

    private func load() async {
        do {
            data = try await client.usage(days: days, model: model)
            error = nil
        } catch is CancellationError {
        } catch let failure as URLError where failure.code == .cancelled {
        } catch {
            if data == nil { self.error = errorText(error) }
        }
    }
}

struct Metric: View {
    let label: String
    let value: String
    var detail = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label).font(.caption).foregroundStyle(.secondary)
            Text(value).font(.title3.weight(.semibold).monospacedDigit()).lineLimit(1).minimumScaleFactor(0.6)
            if !detail.isEmpty { Text(detail).font(.caption2).foregroundStyle(.secondary).lineLimit(1) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }
}
