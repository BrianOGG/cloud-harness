import Charts
import SwiftUI

extension APIClient: UsageClient {
    func usage(period: UsagePeriod?, model: String?) async throws -> UsageResponse {
        try await fetch("/v1/usage" + Self.query(UsagePeriod.query(period, model: model)))
    }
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
            SettingsSegments(title: "统计时间范围", selection: $model.period,
                             options: UsagePeriod.allCases.map { ($0, $0.label) })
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
                SettingsSegments(title: "用量指标", selection: $model.metric,
                                 options: UsageMetric.allCases.map { ($0, $0.label) })
                    .frame(maxWidth: .infinity, alignment: .trailing)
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
        SettingsCard {
            HStack {
                Text("活动热力图").font(.headline)
                Text("近一年 · 活跃 \(data.summary.activeDays) 天").font(.callout).foregroundStyle(.secondary)
                Spacer()
                Text("连续 \(data.summary.currentStreak) 天 · 最长 \(data.summary.longestStreak) 天")
                    .font(.caption).foregroundStyle(.secondary)
            }
            UsageHeatmap(model: model)
            HStack {
                Text(model.activeCell.map { (model.hovered != nil || model.pinned != nil ? "" : "峰值 ") + $0.summary(modelLabel: NativeDesign.modelLabel) } ?? "悬停或点击任意日期格查看当日明细")
                    .font(.caption).monospacedDigit().foregroundStyle(.secondary).lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
                    .help(model.activeCell?.summary ?? "")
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

    @State private var highlighted: String?

    private func trend(_ data: UsageResponse) -> some View {
        let points = model.bars(data)
        let ticks = UsageModel.trendTicks(points, limit: 7)
        return VStack(alignment: .leading, spacing: 16) {
            HStack {
                Text("用量趋势").font(.headline)
                if let bar = points.first(where: { $0.id == highlighted }) {
                    Text(bar.id + "  ·  " + SettingsFormat.integer(bar.value))
                        .font(.callout).monospacedDigit().foregroundStyle(.secondary)
                }
                Spacer()
            }
            Chart(points) { bar in
                BarMark(x: .value("时间", bar.id), y: .value(model.metric.label, bar.value),
                        width: points.count <= 2 ? .fixed(70) : .ratio(0.64))
                    .foregroundStyle(Color.accentColor.opacity(highlighted == nil || highlighted == bar.id ? 0.88 : 0.36))
                    .cornerRadius(4)
            }
            .chartXScale(range: .plotDimension(startPadding: 20, endPadding: 20))
            .chartXAxis {
                AxisMarks(values: ticks) { tick in
                    AxisValueLabel(anchor: .top, collisionResolution: .greedy) {
                        if let bar = points.first(where: { $0.id == tick.as(String.self) }) {
                            Text(bar.label).fixedSize()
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
            .overlay {
                if !points.isEmpty && points.allSatisfy({ $0.value == 0 }) {
                    Text("此期间\(model.metric.label)为 0")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                        .allowsHitTesting(false)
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
                Label(NativeDesign.modelLabel(model.selectedModel), systemImage: "xmark.circle.fill").font(.caption.monospaced())
            }
            .buttonStyle(.bordered).controlSize(.small).help(model.selectedModel + " · 清除模型筛选")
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
                Text(NativeDesign.modelLabel(row.model)).font(.callout.monospaced()).lineLimit(1).truncationMode(.middle).help(row.model)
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
