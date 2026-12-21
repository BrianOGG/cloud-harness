import Observation
import SwiftUI

struct StatsView: Decodable {
    struct Usage: Decodable {
        var inputTokens: Int
        var outputTokens: Int
        var cachedTokens: Int
        var cacheReported: Bool?
        var cacheReportedInputTokens: Int?
        var cost: Double?
    }
    struct Budget: Decodable { var modelUsed: Int; var modelMax: Int; var toolUsed: Int; var toolMax: Int }
    struct Policy: Decodable { var allow: Int; var ask: Int; var deny: Int }
    struct Hooks: Decodable { var total: Int; var warnings: Int; var blocked: Int }
    struct Failure: Decodable {
        var runId: String?
        var sessionId: String?
        var type: String?
        var message: String?
        var at: String?
    }

    var sessions: Int
    var runs: Int
    var events: Int
    var activeRuns: Int
    var failedRuns: Int
    var modelCalls: Int
    var usage: Usage
    var budget: Budget
    var policy: Policy
    var hooks: Hooks
    var recentErrors: [Failure]?
}

struct DoctorCheck: Decodable, Identifiable {
    var name: String
    var status: String
    var detail: String
    var runId: String?
    var id: String { name }

    static let labels = [
        "config": "配置", "mcp": "MCP 服务", "database": "数据库", "workspace": "工作区", "project_rules": "项目规则",
        "policy": "策略", "git": "Git", "shadow_repository": "快照仓库", "worktrees": "隔离工作区", "provider": "模型服务",
        "workspace_trust": "工作区信任", "failed_runs": "失败运行", "oracle": "模型咨询", "overall": "总览",
    ]

    var title: String {
        if let label = Self.labels[name] { return label }
        let text = name.replacingOccurrences(of: "_", with: " ").trimmingCharacters(in: .whitespaces)
        return text.isEmpty ? "检查项" : text
    }

    var order: Int { status == "fail" ? 0 : status == "warn" ? 1 : status == "ok" ? 2 : 3 }
    var stateLabel: String { status == "fail" ? "失败" : status == "warn" ? "警告" : status == "ok" ? "通过" : "未知" }
    var symbol: String { status == "fail" ? "xmark.octagon.fill" : status == "warn" ? "exclamationmark.triangle.fill" : status == "ok" ? "checkmark.circle.fill" : "questionmark.circle" }
    var tint: Color { status == "fail" ? .red : status == "warn" ? .orange : status == "ok" ? .green : .secondary }
}

/// Doctor checks arrive as English CLI diagnostics; the pane shows a Chinese sentence and where to fix it.
struct DoctorText {
    var text: String
    var fixLabel: String?
    var fixPane: String?

    private typealias Rule = (pattern: String, render: ([String]) -> DoctorText)
    private static func provider(_ text: String, _ label: String = "去添加模型服务") -> DoctorText {
        DoctorText(text: text, fixLabel: label, fixPane: NativeSettings.providers)
    }

    private static let rules: [Rule] = [
        (#"^(\d+) (?:failures?|fail\(s\)), (\d+) (?:warnings?|warning\(s\))$"#, { m in DoctorText(text: m[1] == "0" && m[2] == "0" ? "全部检查通过" : "\(m[1]) 项失败，\(m[2]) 项警告") }),
        (#"^field provider: must be "#, { _ in provider("未配置模型服务") }),
        (#"^field provider: unsupported provider$"#, { _ in provider("模型服务类型不受支持") }),
        (#"^no provider configured"#, { _ in provider("未配置模型服务") }),
        (#"^custom provider (.+) is configured with model (.+)$"#, { m in DoctorText(text: "已配置模型服务 \(m[1])，默认模型 \(m[2])") }),
        (#"^(\w+_API_KEY) is not set"#, { m in provider("未设置 \(m[1])，已跳过连通性检查") }),
        (#"^GET /(?:v1/)?models succeeded$"#, { _ in DoctorText(text: "模型服务连通正常") }),
        (#"^GET /(?:v1/)?models failed: (.*)$"#, { m in provider("模型服务连接失败：\(m[1])", "检查模型服务") }),
        (#"^configuration loaded and validated$"#, { _ in DoctorText(text: "配置已加载并通过校验") }),
        (#"^skipped because configuration could not be validated$"#, { _ in DoctorText(text: "配置未通过校验，已跳过此项") }),
        (#"^skipped because workspace is unavailable$"#, { _ in DoctorText(text: "工作区不可用，已跳过此项") }),
        (#"^directory is enterable; mode=(\d+)$"#, { m in DoctorText(text: "目录可访问（权限 \(m[1])）") }),
        (#"^git executable not found"#, { _ in DoctorText(text: "未找到 git，工作区快照不可用") }),
        (#"^git executable available at (.+)$"#, { _ in DoctorText(text: "Git 可用") }),
        (#"^cannot reconcile Git worktrees:"#, { _ in DoctorText(text: "无法核对 Git 工作树状态") }),
        (#"^no retained worktrees$"#, { _ in DoctorText(text: "无保留的工作树") }),
        (#"^no failed runs recorded$"#, { _ in DoctorText(text: "暂无失败运行") }),
        (#"^not initialized$"#, { _ in DoctorText(text: "尚未初始化") }),
        (#"^HEAD is readable$"#, { _ in DoctorText(text: "快照仓库可读") }),
        (#"^AGENTS\.md: none$"#, { _ in DoctorText(text: "未发现 AGENTS.md") }),
        (#"^schema version (\d+) \(current \d+\); WAL (\w+); foreign_key_check clean$"#, { m in DoctorText(text: "数据库结构为最新版本 \(m[1])，WAL \(m[2] == "enabled" ? "已启用" : m[2])，外键检查通过") }),
        (#"^schema version (\d+), expected (\d+)"#, { m in DoctorText(text: "数据库结构版本为 \(m[1])，需要 \(m[2])；请重启服务完成迁移") }),
        (#"^consultations=(\d+) estimated_cost_usd=(\S+) budget_failures=(\d+)$"#, { m in DoctorText(text: "咨询 \(m[1]) 次，预估费用 $\(m[2])，预算失败 \(m[3]) 次") }),
    ]

    init(text: String, fixLabel: String? = nil, fixPane: String? = nil) {
        self.text = text
        self.fixLabel = fixLabel
        self.fixPane = fixPane
    }

    init(name: String, detail: String) {
        let raw = detail.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !raw.isEmpty else { self.init(text: "无详细信息"); return }
        let range = NSRange(raw.startIndex..., in: raw)
        for rule in Self.rules {
            guard let regex = try? NSRegularExpression(pattern: rule.pattern, options: [.dotMatchesLineSeparators]),
                  let match = regex.firstMatch(in: raw, range: range) else { continue }
            let groups = (0..<match.numberOfRanges).map { index in Range(match.range(at: index), in: raw).map { String(raw[$0]) } ?? "" }
            self = rule.render(groups)
            return
        }
        // Unknown diagnostics stay verbatim: a wrong translation is worse than English.
        if name == "mcp", raw.range(of: "fail|error|unavailable", options: [.regularExpression, .caseInsensitive]) != nil {
            self.init(text: raw, fixLabel: "检查 MCP 服务", fixPane: NativeSettings.mcp)
        } else {
            self.init(text: raw)
        }
    }
}

extension APIClient {
    func stats() async throws -> StatsView { try await fetch("/v1/stats") }
    func doctor() async throws -> [DoctorCheck] { try await fetch("/v1/doctor") }
}

@MainActor
@Observable
final class ObservabilityModel {
    let api: APIClient
    var stats: Result<StatsView, Error>?
    var monthly: UsageSummary?
    var doctor: Result<[DoctorCheck], Error>?
    var loading = true

    init(api: APIClient) { self.api = api }

    func load() async {
        loading = true
        async let nextStats = Self.capture { try await self.api.stats() }
        async let nextDoctor = Self.capture { try await self.api.doctor() }
        async let nextUsage = try? api.usage(period: .month, model: nil)
        let (loadedStats, loadedDoctor, usage) = await (nextStats, nextDoctor, nextUsage)
        if !Task.isCancelled {
            monthly = usage?.summary
            stats = loadedStats
            doctor = loadedDoctor
        }
        loading = false
    }

    private static func capture<T>(_ work: () async throws -> T) async -> Result<T, Error> {
        do { return .success(try await work()) } catch { return .failure(error) }
    }
}

struct ObservabilityPane: View {
    let store: WorkspaceStore
    @State private var model: ObservabilityModel

    init(store: WorkspaceStore) {
        self.store = store
        _model = State(initialValue: ObservabilityModel(api: store.api))
    }

    var body: some View {
        SettingsPage(actions: {
            SettingsHeaderButton(model.loading ? "正在刷新…" : "刷新数据", systemImage: "arrow.clockwise", help: "刷新数据（⌘R）") { Task { await model.load() } }
                .disabled(model.loading)
                .keyboardShortcut("r")
        }) {
            switch model.stats {
            case nil: ProgressView("正在读取统计数据…").frame(maxWidth: .infinity).padding(.vertical, 24)
            case .failure(let error): SettingsBanner(kind: .error, text: "统计数据加载失败：" + settingsErrorText(error)) { Task { await model.load() } }
            case .success(let stats): summary(stats)
            }
            doctorSection
            failuresSection
        }
        .task { await model.load() }
    }

    @ViewBuilder private func summary(_ stats: StatsView) -> some View {
        SettingsStatGrid {
            SettingsStatTile(label: "会话", value: SettingsFormat.integer(stats.sessions),
                             note: "\(SettingsFormat.integer(stats.runs)) 次运行 · \(SettingsFormat.integer(stats.events)) 个持久事件")
            SettingsStatTile(label: "活跃运行", value: SettingsFormat.integer(stats.activeRuns), note: "\(SettingsFormat.integer(stats.failedRuns)) 次失败运行")
            if let usage = model.monthly {
                let cost = usage.estimatedCostUsd.map { SettingsFormat.usd($0) } ?? (usage.modelCalls == 0 ? "暂无用量" : "定价不完整")
                SettingsStatTile(label: "模型调用 · 本月", value: SettingsFormat.integer(usage.modelCalls),
                                 note: "输入 \(SettingsFormat.compact(usage.inputTokens)) · 输出 \(SettingsFormat.compact(usage.outputTokens)) Token")
                SettingsStatTile(label: "预估费用 · 本月", value: cost,
                                 note: "缓存命中率 \(SettingsFormat.rate(usage.cacheHitRate)) · " + usage.cacheNote)
            } else {
                SettingsBanner(kind: .error, text: "本月模型用量加载失败") { Task { await model.load() } }
            }
        }
        let policy = stats.policy
        let decisions: [(label: String, count: Int, tint: Color)] = [("允许", policy.allow, .green), ("询问", policy.ask, .orange), ("拒绝", policy.deny, .red)]
        let total = policy.allow + policy.ask + policy.deny
        SettingsCard {
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 16, verticalSpacing: 10) {
                GridRow {
                    VStack(alignment: .leading) { Text("预算用量").fontWeight(.medium); Text("根运行合计").font(.caption).foregroundStyle(.secondary) }
                    Text("模型 \(SettingsFormat.integer(stats.budget.modelUsed)) / \(SettingsFormat.integer(stats.budget.modelMax))　工具 \(SettingsFormat.integer(stats.budget.toolUsed)) / \(SettingsFormat.integer(stats.budget.toolMax))").monospacedDigit()
                }
                Divider()
                GridRow {
                    VStack(alignment: .leading) { Text("策略决策").fontWeight(.medium); Text("\(SettingsFormat.integer(total)) 次").font(.caption).foregroundStyle(.secondary) }
                    VStack(alignment: .leading, spacing: 6) {
                        if total > 0 {
                            GeometryReader { geometry in
                                HStack(spacing: 1) {
                                    ForEach(decisions.filter { $0.count > 0 }, id: \.label) { item in
                                        Rectangle().fill(item.tint).frame(width: max(2, geometry.size.width * CGFloat(item.count) / CGFloat(total)))
                                    }
                                }
                            }
                            .frame(height: 6).clipShape(Capsule()).accessibilityHidden(true)
                        }
                        HStack(spacing: 14) {
                            ForEach(decisions, id: \.label) { item in
                                Label("\(item.label) \(SettingsFormat.integer(item.count))", systemImage: "circle.fill")
                                    .labelStyle(TintedDot(tint: item.tint)).monospacedDigit()
                            }
                        }
                    }
                }
                Divider()
                GridRow {
                    VStack(alignment: .leading) { Text("Hook 执行").fontWeight(.medium); Text("\(SettingsFormat.integer(stats.hooks.total)) 次").font(.caption).foregroundStyle(.secondary) }
                    Text("警告 \(SettingsFormat.integer(stats.hooks.warnings))　拦截 \(SettingsFormat.integer(stats.hooks.blocked))").monospacedDigit()
                }
            }
            .font(.callout)
        }
    }

    @ViewBuilder private var doctorSection: some View {
        SettingsSectionTitle("系统检查")
        switch model.doctor {
        case nil: ProgressView("正在运行诊断…").controlSize(.small)
        case .failure(let error): SettingsBanner(kind: .error, text: "检查结果加载失败：" + settingsErrorText(error)) { Task { await model.load() } }
        case .success(let all):
            if all.isEmpty {
                Text("暂无诊断检查项。").foregroundStyle(.secondary)
            } else {
                let checks = all.filter { $0.name != "overall" }.sorted { $0.order < $1.order }
                SettingsCard {
                    if let overall = all.first(where: { $0.name == "overall" }) {
                        DoctorRow(check: overall, store: store).fontWeight(.medium)
                        Divider()
                    }
                    ForEach(checks) { check in
                        DoctorRow(check: check, store: store)
                        if check.id != checks.last?.id { Divider() }
                    }
                }
            }
        }
    }

    @ViewBuilder private var failuresSection: some View {
        SettingsSectionTitle("最近错误", detail: "失败运行与执行异常")
        switch model.stats {
        case nil: Text("正在读取运行记录…").foregroundStyle(.secondary)
        case .failure: Text("统计数据不可用。").foregroundStyle(.secondary)
        case .success(let stats):
            let failures = stats.recentErrors ?? []
            if failures.isEmpty {
                Label("暂无运行错误", systemImage: "checkmark.circle").foregroundStyle(.secondary)
            } else {
                SettingsCard {
                    ForEach(Array(failures.enumerated()), id: \.offset) { index, failure in
                        FailureRow(failure: failure, store: store)
                        if index < failures.count - 1 { Divider() }
                    }
                }
            }
        }
    }
}

private struct TintedDot: LabelStyle {
    let tint: Color
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 4) {
            configuration.icon.font(.system(size: 6)).foregroundStyle(tint)
            configuration.title
        }
    }
}

private struct DoctorRow: View {
    let check: DoctorCheck
    let store: WorkspaceStore

    var body: some View {
        let text = DoctorText(name: check.name, detail: check.detail)
        let run = check.runId?.trimmingCharacters(in: .whitespaces) ?? ""
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: check.symbol).foregroundStyle(check.tint).accessibilityLabel(check.stateLabel)
            Text(check.title).frame(width: 96, alignment: .leading)
            if text.text == check.detail && check.status == "ok" {
                Text(check.stateLabel).foregroundStyle(.secondary).help(check.detail)
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else if text.text == check.detail || check.detail.contains("/") {
                DisclosureGroup(text.text == check.detail ? check.stateLabel : text.text) {
                    Text(check.detail).textSelection(.enabled).font(.caption.monospaced())
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .foregroundStyle(.secondary)
            } else {
                Text(text.text).foregroundStyle(.secondary).textSelection(.enabled).help(check.detail)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            if let label = text.fixLabel, let pane = text.fixPane, check.status != "ok" {
                Button(label) { NativeSettings.show(store, pane: pane) }.buttonStyle(.link)
            }
            if !run.isEmpty { Button("查看运行") { NativeSettings.openRun(store, run: run) }.buttonStyle(.link) }
        }
        .font(.callout)
    }
}

private struct FailureRow: View {
    let failure: StatsView.Failure
    let store: WorkspaceStore
    private static let labels = ["run.failed": "运行失败", "hook.warning": "Hook 警告", "invocation.FAILED": "工具失败"]

    var body: some View {
        let type = failure.type ?? ""
        let message = failure.message?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let run = failure.runId?.trimmingCharacters(in: .whitespaces) ?? ""
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Image(systemName: "circle.fill").font(.system(size: 7)).foregroundStyle(type == "hook.warning" ? Color.orange : Color.red)
                Text(Self.labels[type] ?? (type.isEmpty ? "执行异常" : type)).fontWeight(.medium)
                Spacer()
                Text(SettingsFormat.timestamp(failure.at)).font(.caption).foregroundStyle(.secondary)
            }
            Text(message.isEmpty ? "暂无错误详情" : message).foregroundStyle(.secondary).textSelection(.enabled).lineLimit(6)
            if !run.isEmpty {
                HStack {
                    Text(run).font(.caption.monospaced()).foregroundStyle(.tertiary).textSelection(.enabled)
                    Button("打开运行") { NativeSettings.openRun(store, run: run, session: failure.sessionId) }.buttonStyle(.link)
                }
            }
        }
        .font(.callout)
    }
}
