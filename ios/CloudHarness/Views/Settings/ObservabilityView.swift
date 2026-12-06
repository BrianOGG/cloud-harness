import SwiftUI

struct ObservabilityView: View {
    let client: APIClient
    @State private var loaded: Loaded?
    @State private var error: String?

    struct Loaded {
        var stats: StatsView
        var doctor: [DoctorCheck]
    }

    private static let names = [
        "overall": "总览", "config": "配置", "provider": "模型服务", "mcp": "MCP 服务", "database": "数据库",
        "oracle": "Oracle 咨询", "workspace": "工作区", "project_rules": "项目规则", "git": "Git",
        "snapshot": "工作区快照", "failed_runs": "失败运行", "hooks": "Hooks", "skills": "Skills",
    ]

    var body: some View {
        Loadable(value: loaded, error: error, retry: load) { loaded in
            let stats = loaded.stats
            List {
                Section("运行") {
                    LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], alignment: .leading, spacing: 14) {
                        Metric(label: "会话", value: Format.integer(stats.sessions))
                        Metric(label: "运行", value: Format.integer(stats.runs), detail: "事件 " + Format.integer(stats.events))
                        Metric(label: "进行中", value: Format.integer(stats.activeRuns))
                        Metric(label: "失败", value: Format.integer(stats.failedRuns))
                    }
                    .padding(.vertical, 4)
                }
                Section {
                    LabeledContent("模型调用", value: Format.integer(stats.modelCalls))
                    LabeledContent("输入 / 输出 Token",
                                   value: Format.compact(stats.usage.inputTokens) + " / " + Format.compact(stats.usage.outputTokens))
                    LabeledContent("缓存命中", value: cache(stats.usage))
                    LabeledContent("预估费用", value: Format.cost(stats.usage.cost))
                } header: {
                    Text("近 30 天用量")
                }
                Section("预算与策略") {
                    LabeledContent("模型调用预算", value: "\(stats.budget.modelUsed) / \(stats.budget.modelMax)")
                    LabeledContent("工具调用预算", value: "\(stats.budget.toolUsed) / \(stats.budget.toolMax)")
                    LabeledContent("策略决定", value: "允许 \(stats.policy.allow) · 询问 \(stats.policy.ask) · 拒绝 \(stats.policy.deny)")
                    LabeledContent("Hooks", value: "共 \(stats.hooks.total) · 警告 \(stats.hooks.warnings) · 拦截 \(stats.hooks.blocked)")
                }
                Section("环境诊断") {
                    ForEach(loaded.doctor.sorted { Self.order($0) < Self.order($1) }) { check($0) }
                }
                if let errors = stats.recentErrors, !errors.isEmpty {
                    Section("最近错误") {
                        ForEach(Array(errors.enumerated()), id: \.offset) { _, item in
                            VStack(alignment: .leading, spacing: 3) {
                                Text(item.message).font(.callout)
                                Text("\(item.type) · \(Timestamps.relative(item.at))").font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    }
                }
            }
            .refreshable { await load() }
        }
        .navigationTitle("观测")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
    }

    private func cache(_ usage: StatsView.Usage) -> String {
        if usage.cacheReported == true || usage.cachedTokens > 0 {
            return Format.percent(usage.cacheHitRate) + "（" + Format.compact(usage.cachedTokens) + "）"
        }
        return "未上报"
    }

    private static func order(_ check: DoctorCheck) -> Int {
        if check.name == "overall" { return -1 }
        switch check.status {
        case "fail": return 0
        case "warn": return 1
        default: return 2
        }
    }

    private func check(_ item: DoctorCheck) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: item.status == "ok" ? "checkmark.circle.fill"
                  : item.status == "warn" ? "exclamationmark.triangle.fill" : "xmark.octagon.fill")
                .foregroundStyle(item.status == "ok" ? .green : item.status == "warn" ? .orange : .red)
                .accessibilityLabel(item.status == "ok" ? "正常" : item.status == "warn" ? "警告" : "失败")
            VStack(alignment: .leading, spacing: 2) {
                Text(Self.names[item.name] ?? item.name).font(.callout.weight(.medium))
                Text(item.detail.isEmpty ? "无详细信息" : item.detail).font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    private func load() async {
        do {
            async let stats = client.stats()
            async let doctor = client.doctor()
            loaded = Loaded(stats: try await stats, doctor: try await doctor)
            error = nil
        } catch {
            if loaded == nil { self.error = errorText(error) }
        }
    }
}
