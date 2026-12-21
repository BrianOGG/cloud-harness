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

extension CloudAPI: UsageClient {
    func usage(period: UsagePeriod?, model: String?) async throws -> UsageResponse {
        let query = UsagePeriod.query(period, model: model).compactMap { name, value in
            value.map { URLQueryItem(name: name, value: $0) }
        }
        return try await get("usage", query: query)
    }
}

struct UsagePage: View {
    @State private var model: UsageModel
    @State private var revision = 0
    @State private var heatmapWidth: CGFloat?
    @State private var highlighted: String?
    @Environment(\.dynamicTypeSize) private var typeSize

    init(api: CloudAPI) {
        _model = State(initialValue: UsageModel(api: api))
    }

    private struct Query: Hashable {
        let period: UsagePeriod?
        let model: String
        let revision: Int
    }

    var body: some View {
        @Bindable var model = model
        VStack(spacing: 0) {
            CloudChoices(title: "统计时间范围", options: UsagePeriod.allCases, selection: $model.period) { $0.label }
                .sensoryFeedback(.selection, trigger: model.period)
                .padding(.horizontal)
                .padding(.top, 8)
            List {
                if !model.selectedModel.isEmpty {
                    Button { model.selectedModel = "" } label: {
                        Label(model.selectedModel, systemImage: "xmark.circle.fill")
                            .font(.subheadline.monospaced())
                    }
                    .accessibilityLabel("清除模型筛选 \(model.selectedModel)")
                }
                if let error = model.error {
                    RetryNotice(message: error) { revision += 1 }
                } else if let data = model.data, !model.loading {
                    overview(data)
                    CloudChoices(title: "用量指标", options: UsageMetric.allCases, selection: $model.metric) { $0.label }
                        .buttonStyle(.borderless)
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                    activity
                    if model.hasData {
                        trend(model.bars(data))
                        distribution(data.byModel ?? [])
                    } else {
                        Section("暂无用量记录") {
                            if !model.selectedModel.isEmpty {
                                Button("查看全部模型") { model.selectedModel = "" }
                            } else if model.period != .all {
                                Button("查看累计用量") { model.period = .all }
                            }
                        }
                    }
                } else {
                    CloudLoading(title: "正在读取模型用量统计…")
                }
            }
            .monospacedDigit()
            .refreshable { revision += 1 }
        }
        .background(Color(uiColor: .systemGroupedBackground))
        .navigationTitle("模型用量")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            Button("刷新", systemImage: "arrow.clockwise") { revision += 1 }.disabled(model.loading)
        }
        .task(id: Query(period: model.period, model: model.selectedModel, revision: revision)) {
            highlighted = nil
            await model.load()
        }
        .task(id: Query(period: nil, model: model.selectedModel, revision: revision)) { await model.loadActivity() }
        .onChange(of: model.metric) { model.rebuild() }
    }

    private func overview(_ data: UsageResponse) -> some View {
        let summary = data.summary
        return Section {
            if model.hasData {
                LazyVGrid(columns: Array(repeating: GridItem(.flexible()), count: typeSize.isAccessibilitySize ? 1 : 2),
                          alignment: .leading, spacing: 10) {
                    stat("总 Token", SettingsFormat.compact(summary.totalTokens),
                         "输入 \(SettingsFormat.compact(summary.inputTokens)) · 输出 \(SettingsFormat.compact(summary.outputTokens))")
                    stat("模型调用", SettingsFormat.integer(summary.modelCalls),
                         String(format: "累计耗时 %.1f 秒", Double(summary.totalLatencyMs) / 1000))
                    stat("缓存命中率", SettingsFormat.rate(summary.cacheHitRate), summary.cacheNote)
                    stat("平均输出速度", SettingsFormat.speed(summary.avgOutputTokPerSec),
                         "输出 \(SettingsFormat.integer(summary.outputTokens)) Token")
                }
                .listRowInsets(EdgeInsets())
                .listRowBackground(Color.clear)
            }
        } header: {
            Text(data.startDate == data.endDate ? data.endDate : data.startDate + " – " + data.endDate)
        } footer: {
            if let cost = summary.estimatedCostUsd { Text("预估费用 " + SettingsFormat.usd(cost)) }
        }
    }

    private func stat(_ title: String, _ value: String, _ detail: String) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(title).font(.subheadline).foregroundStyle(.secondary)
            Text(value).font(.title3.bold()).lineLimit(1).minimumScaleFactor(0.65)
            Text(detail).font(.caption).foregroundStyle(.secondary)
        }
        .padding(12)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Color(uiColor: .secondarySystemGroupedBackground), in: RoundedRectangle(cornerRadius: 14))
        .accessibilityElement(children: .combine)
    }

    private var activity: some View {
        Section("活动热力图") {
            if let data = model.activity {
                let summary = data.summary
                VStack(alignment: .leading, spacing: 10) {
                    Text("近一年 · 活跃 \(summary.activeDays) 天 · 连续 \(summary.currentStreak) 天 · 最长 \(summary.longestStreak) 天")
                    UsageHeatmap(model: model)
                        .foregroundStyle(Color.primary, Color.primary.opacity(0.8))
                        .fontWeight(.medium)
                        .frame(width: heatmapWidth)
                        .id(heatmapWidth) // Start at the latest full week after resizing.
                        .frame(maxWidth: .infinity, alignment: .center)
                        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width in
                            // The shared iOS chart has a weekday gutter and 22-point week columns.
                            let gutter = UIFont.preferredFont(forTextStyle: .caption2).pointSize + 6
                            heatmapWidth = gutter + 22 * max(1, floor((width - gutter) / 22))
                        }
                    HStack(spacing: 4) {
                        Text("少")
                        ForEach(0..<5, id: \.self) { level in
                            RoundedRectangle(cornerRadius: 2).fill(UsageGrid.color(level)).frame(width: 11, height: 11)
                        }
                        Text("多")
                        Spacer()
                        Image(systemName: "arrow.left.and.right").accessibilityHidden(true)
                        Text("左右滑动查看")
                    }
                    .foregroundStyle(.primary)
                    if let active = model.activeCell {
                        Text((model.pinned == nil && model.hovered == nil ? "峰值 " : "") + active.summary)
                    } else {
                        Text("轻点日期查看当日明细")
                    }
                }
                .padding(.vertical, 4)
                .font(.caption).foregroundStyle(.primary)
            } else if let error = model.activityError {
                RetryNotice(message: error) { revision += 1 }
            } else {
                ProgressView()
            }
        }
    }

    private func trend(_ bars: [UsageModel.Bar]) -> some View {
        let ticks = UsageModel.trendTicks(bars, limit: typeSize.isAccessibilitySize ? 2 : 5)
        return Section("用量趋势") {
            VStack(spacing: 12) {
                Chart(bars) { bar in
                    BarMark(x: .value("时间", bar.id), y: .value(model.metric.label, bar.value),
                            width: bars.count <= 2 ? .fixed(70) : .ratio(0.64))
                        .foregroundStyle(Color.cloudBlue.opacity(highlighted == nil || highlighted == bar.id ? 0.88 : 0.36))
                        .cornerRadius(3)
                }
                .chartXSelection(value: $highlighted)
                .chartXAxis {
                    AxisMarks(values: ticks) { tick in
                        AxisValueLabel(anchor: UsageModel.trendAnchor(tick.as(String.self), in: bars), collisionResolution: .greedy) {
                            if let bar = bars.first(where: { $0.id == tick.as(String.self) }) { Text(bar.label).fixedSize() }
                        }
                    }
                }
                .chartYAxis {
                    AxisMarks(position: .leading, values: .automatic(desiredCount: 4)) { value in
                        AxisGridLine(stroke: StrokeStyle(dash: [3, 4]))
                        AxisValueLabel { if let n = value.as(Int.self) { Text(SettingsFormat.compact(n)) } }
                    }
                }
                .frame(height: 170)
                if let bar = bars.first(where: { $0.id == highlighted }) {
                    Text("\(bar.id) · \(bar.value.formatted())").font(.caption)
                }
            }
            .padding(.vertical, 6)
        }
    }

    private func distribution(_ rows: [UsageModelRow]) -> some View {
        Section("模型分布") {
            ForEach(rows) { row in
                Button {
                    model.selectedModel = model.selectedModel == row.model ? "" : row.model
                } label: {
                    VStack(alignment: .leading, spacing: 7) {
                        LabeledContent(row.model, value: SettingsFormat.compact(row.totalTokens))
                        LabeledContent(row.providerLabel, value: row.share.formatted(.percent.precision(.fractionLength(1))))
                            .font(.caption).foregroundStyle(.secondary)
                        ProgressView(value: row.share).tint(.cloudBlue)
                        Text("输入 \(SettingsFormat.compact(row.inputTokens)) · 输出 \(SettingsFormat.compact(row.outputTokens)) · 含推理 \(SettingsFormat.compact(row.reasoningTokens))")
                        Text("缓存 \(SettingsFormat.rate(row.cacheHitRate)) · \(SettingsFormat.speed(row.avgOutputTokPerSec)) · \(row.modelCalls) 次调用")
                        if let cost = row.estimatedCostUsd { Text(SettingsFormat.usd(cost)) }
                    }
                    .font(.footnote)
                    .padding(.vertical, 4)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(model.selectedModel == row.model ? .isSelected : [])
            }
            if !model.selectedModel.isEmpty { Button("查看全部模型") { model.selectedModel = "" } }
        }
    }
}
