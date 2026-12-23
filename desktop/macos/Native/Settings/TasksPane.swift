import Observation
import SwiftUI

struct SkillSchedule: Decodable, Identifiable, Hashable {
    var id: String
    var skill: String
    var prompt: String
    /// 0 when the schedule uses a Cron expression.
    var minutes: Int
    var cron: String
    /// IANA zone the Cron expression is evaluated in; empty for intervals.
    var timezone: String
    var paused: Bool
    var lastAt: Int
    var nextAt: Int

    private enum CodingKeys: String, CodingKey { case id, skill, prompt, minutes, cron, timezone, paused, lastAt, nextAt }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        id = try values.decode(String.self, forKey: .id)
        skill = try values.decodeIfPresent(String.self, forKey: .skill) ?? ""
        prompt = try values.decodeIfPresent(String.self, forKey: .prompt) ?? ""
        minutes = try values.decodeIfPresent(Int.self, forKey: .minutes) ?? 0
        cron = try values.decodeIfPresent(String.self, forKey: .cron) ?? ""
        timezone = try values.decodeIfPresent(String.self, forKey: .timezone) ?? ""
        paused = try values.decodeIfPresent(Bool.self, forKey: .paused) ?? false
        lastAt = try values.decodeIfPresent(Int.self, forKey: .lastAt) ?? 0
        nextAt = try values.decodeIfPresent(Int.self, forKey: .nextAt) ?? 0
    }
}

struct SkillOccurrence: Decodable, Identifiable, Hashable {
    var scheduleId: String
    var skill: String
    var startedAt: Int
    var status: String
    var runId: String?
    var id: String { "\(scheduleId):\(startedAt):\(runId ?? status)" }

    var failed: Bool { ["FAILED", "START_FAILED", "INTERRUPTED", "DENIED"].contains(status) }

    var label: String {
        let names = [
            "START_FAILED": "启动失败", "INTERRUPTED": "已中断", "RESERVED": "启动中", "RUNNING": "运行中", "WAITING": "等待处理", "WAITING_APPROVAL": "待审批", "SUCCEEDED": "成功", "SKIPPED": "已跳过", "UNKNOWN": "结果未知", "COMPLETE": "已完成",
            "COMPLETED": "已完成", "FAILED": "失败", "CANCELLED": "已取消", "DENIED": "已拒绝", "PENDING": "排队中",
        ]
        return names[status.uppercased()] ?? (status.isEmpty ? "未知" : status)
    }

    var tint: Color {
        let value = status.uppercased()
        if failed { return .red }
        if value == "RUNNING" { return .blue }
        if value.hasPrefix("WAITING") || value == "PENDING" || value == "UNKNOWN" { return .orange }
        if value == "COMPLETED" || value == "SUCCEEDED" || value == "COMPLETE" { return .green }
        return .secondary
    }
}

struct SettingsSkillSummary: Decodable, Identifiable, Hashable {
    var name: String
    var description: String?
    var id: String { name }
}

struct ScheduleInput {
    var skill: String
    var prompt: String
    /// Exactly one of minutes or cron.
    var minutes: Int?
    var cron: String?
    var timezone: String?

    var json: [String: Any] {
        var body: [String: Any] = ["skill": skill, "prompt": prompt]
        if let minutes { body["minutes"] = minutes }
        if let cron { body["cron"] = cron; body["timezone"] = timezone ?? "UTC" }
        return body
    }
}

extension APIClient {
    private static func schedule(_ id: String) -> String { "/v1/tasks/schedules/" + segment(id) }

    func settingsSkills() async throws -> [SettingsSkillSummary] { try await fetch("/v1/skills") }
    func schedules() async throws -> [SkillSchedule] { try await fetch("/v1/tasks/schedules") }
    func taskInbox() async throws -> [SkillOccurrence] { try await fetch("/v1/tasks/inbox") }
    func createSchedule(_ value: ScheduleInput) async throws { try await run("POST", "/v1/tasks/schedules", json: value.json) }
    func configureSchedule(_ id: String, _ value: ScheduleInput) async throws { try await run("POST", Self.schedule(id) + "/configure", json: value.json) }
    func setSchedulePaused(_ id: String, _ paused: Bool) async throws { try await run("PUT", Self.schedule(id), json: ["paused": paused]) }
    func runScheduleNow(_ id: String) async throws { try await run("POST", Self.schedule(id) + "/run") }
    func deleteSchedule(_ id: String) async throws { try await run("DELETE", Self.schedule(id)) }
    func taskRun(_ id: String) async throws -> RunView { try await get("/v1/runs/" + Self.segment(id)) }
}

enum TaskTime {
    static let zone = TimeZone.current.identifier
    static let zones: [String] = {
        var seen = Set<String>()
        return (["UTC", zone] + TimeZone.knownTimeZoneIdentifiers.sorted()).filter { seen.insert($0).inserted }
    }()
    static let presets: [(label: String, value: String)] = [("每天 09:00", "0 9 * * *"), ("工作日 09:00", "0 9 * * 1-5"), ("每周一 09:00", "0 9 * * 1"), ("每小时整点", "0 * * * *")]

    /// Server times are Unix milliseconds.
    static func format(_ milliseconds: Int) -> String {
        guard milliseconds > 0 else { return "—" }
        return Date(timeIntervalSince1970: TimeInterval(milliseconds) / 1000).formatted(date: .numeric, time: .standard)
    }

    static func short(_ id: String) -> String { id.count > 16 ? String(id.prefix(8)) + "…" + String(id.suffix(4)) : id }
}

@MainActor
@Observable
final class TasksModel {
    let api: APIClient
    var schedules: [SkillSchedule]?
    var inbox: [SkillOccurrence]?
    // nil = loading/unknown; never treat a failed request as an empty catalog.
    var hasSkills: Bool?
    var skillsError: String?
    var schedulesLoading = true
    var inboxLoading = true
    var schedulesError: String?
    var inboxError: String?
    var busyID: String?
    var notice: String?
    var rowErrors: [String: String] = [:]
    var failureReasons: [String: String] = [:]

    init(api: APIClient) { self.api = api }

    var loading: Bool { schedulesLoading || inboxLoading }
    var mutating: Bool { busyID != nil }

    func loadSchedules() async {
        schedulesLoading = true
        do { schedules = try await api.schedules(); schedulesError = nil }
        catch { if !isCancellation(error) { schedulesError = settingsErrorText(error) } }
        schedulesLoading = false
    }

    func loadInbox() async {
        inboxLoading = true
        do { inbox = try await api.taskInbox(); inboxError = nil }
        catch { if !isCancellation(error) { inboxError = settingsErrorText(error) } }
        inboxLoading = false
    }

    func loadAll() async {
        async let first: Void = loadSchedules()
        async let second: Void = loadInbox()
        async let third: Void = loadSkills()
        _ = await (first, second, third)
    }

    private func loadSkills() async {
        do {
            let catalog = try await api.settingsSkills()
            hasSkills = !catalog.isEmpty
            skillsError = nil
        } catch {
            if !isCancellation(error) { hasSkills = nil; skillsError = settingsErrorText(error) }
        }
    }

    private func mutate(_ schedule: SkillSchedule, failure: String, _ work: () async throws -> String) async {
        guard busyID == nil else { return }
        busyID = schedule.id
        rowErrors[schedule.id] = nil
        notice = nil
        do { notice = try await work() } catch { rowErrors[schedule.id] = failure + settingsErrorText(error) }
        busyID = nil
    }

    func toggle(_ schedule: SkillSchedule) async {
        let paused = !schedule.paused
        await mutate(schedule, failure: paused ? "停用失败：" : "启用失败：") {
            try await api.setSchedulePaused(schedule.id, paused)
            await loadSchedules()
            return (paused ? "已停用定时任务 " : "已启用定时任务 ") + schedule.skill
        }
    }

    func runNow(_ schedule: SkillSchedule) async {
        await mutate(schedule, failure: "立即运行失败：") {
            try await api.runScheduleNow(schedule.id)
            await loadAll()
            return "已开始运行 " + schedule.skill
        }
    }

    func remove(_ schedule: SkillSchedule) async {
        await mutate(schedule, failure: "删除失败：") {
            try await api.deleteSchedule(schedule.id)
            await loadAll()
            return "已删除定时任务 " + schedule.skill
        }
    }

    /// Throws so the editor sheet can show the failure and stay open.
    func save(_ value: ScheduleInput, editing: SkillSchedule?) async throws {
        if let editing { try await api.configureSchedule(editing.id, value) } else { try await api.createSchedule(value) }
        notice = editing == nil ? "定时任务已创建" : "定时任务已保存"
        await loadSchedules()
    }

    func loadFailure(_ occurrence: SkillOccurrence) async {
        guard occurrence.status == "FAILED", let run = occurrence.runId, failureReasons[occurrence.id] == nil else { return }
        do {
            let message = try await api.taskRun(run).error?.message?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            failureReasons[occurrence.id] = "失败原因：" + (message.isEmpty ? "运行失败，服务端未返回详细原因。" : message)
        } catch { if !isCancellation(error) { failureReasons[occurrence.id] = "失败原因读取失败：" + settingsErrorText(error) } }
    }
}

struct ScheduleEditorTarget: Identifiable {
    let schedule: SkillSchedule?
    var id: String { schedule?.id ?? "new" }
}

struct TasksPane: View {
    let store: WorkspaceStore
    @State private var model: TasksModel
    @State private var tab = "schedules"
    @State private var editor: ScheduleEditorTarget?
    @State private var deleting: SkillSchedule?

    init(store: WorkspaceStore) {
        self.store = store
        _model = State(initialValue: TasksModel(api: store.api))
    }

    var body: some View {
        SettingsPage(actions: {
            SettingsHeaderButton(model.loading ? "刷新中…" : "刷新", systemImage: "arrow.clockwise", help: "刷新（⌘R）") { Task { await model.loadAll() } }
                .disabled(model.loading || model.mutating)
                .keyboardShortcut("r")
            if model.schedules?.isEmpty != true {
                SettingsHeaderButton(createTitle, systemImage: model.hasSkills == false ? "wand.and.stars" : "plus", action: beginCreation)
                    .disabled(model.mutating || model.hasSkills == nil)
                    .keyboardShortcut("n", modifiers: [.command, .shift])
            }
        }) {
            LabeledContent("任务主机") {
                Menu(store.host.label) {
                    ForEach(store.hosts.known) { host in
                        Button(host.label) {
                            (NSApp.delegate as? DesktopApp)?.present(host, settingsPane: NativeSettings.tasks)
                        }
                        .disabled(host.id == store.host.id && !store.isBot)
                    }
                }
                .frame(maxWidth: 280)
                .disabled(model.mutating)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text("按计划运行技能，在「运行记录」中查看结果。").font(.body).foregroundStyle(.secondary)
                Text("时间显示为本机时区（\(TaskTime.zone)）。Cron 按任务时区触发。").font(.callout).foregroundStyle(.secondary)
            }
            SettingsSegments(title: "任务中心视图", selection: $tab, options: [
                ("schedules", "定时任务 (\(model.schedules.map { String($0.count) } ?? "…"))"),
                ("inbox", "运行记录 (\(model.inbox.map { String($0.count) } ?? "…"))")
            ])
            if let error = model.skillsError {
                SettingsBanner(kind: .error, text: "技能列表加载失败：" + error) { Task { await model.loadAll() } }
            }
            if let notice = model.notice { SettingsBanner(kind: .notice, text: notice) }
            if tab == "schedules" { schedules } else { inbox }
        }
        .task { await model.loadAll() }
        .sheet(item: $editor) { target in
            ScheduleEditor(schedule: target.schedule, workspace: store.workspace.path, model: model, close: { editor = nil }, openSkills: {
                editor = nil
                NativeSettings.show(store, pane: NativeSettings.skills)
            })
        }
        .deleteConfirmation({ (_: SkillSchedule) in "删除定时任务？" },
                            message: "将永久删除「\(deleting?.skill ?? "")」的定时配置，该任务不会再触发；收件箱中与该任务关联的记录也会移除。已经启动的运行不会被取消，此操作无法撤销。",
                            item: $deleting) { item in Task { await model.remove(item) } }
    }

    private var createTitle: String { model.hasSkills == false ? "先安装技能" : "新建定时任务" }

    private func beginCreation() {
        if model.hasSkills == false { NativeSettings.show(store, pane: NativeSettings.skills) }
        else if model.hasSkills == true { editor = ScheduleEditorTarget(schedule: nil) }
    }

    @ViewBuilder private var schedules: some View {
        if let error = model.schedulesError {
            SettingsBanner(kind: .error, text: (model.schedules == nil ? "定时任务加载失败：" : "定时任务刷新失败：") + error) { Task { await model.loadSchedules() } }
        }
        if let rows = model.schedules {
            if rows.isEmpty {
                SettingsEmptyState(
                    title: "还没有定时任务",
                    systemImage: "calendar.badge.clock",
                    detail: model.hasSkills == false ? "定时任务需要已安装的技能。先去技能页添加一个，再回来设置时间。" : "选择已安装的技能，设置运行间隔或 Cron 表达式。"
                ) {
                    Button(createTitle, action: beginCreation)
                        .buttonStyle(.borderedProminent)
                        .disabled(model.mutating || model.hasSkills == nil)
                        .keyboardShortcut("n", modifiers: [.command, .shift])
                }
            }
            ForEach(rows) { schedule in
                ScheduleCard(schedule: schedule, model: model, edit: { editor = ScheduleEditorTarget(schedule: schedule) }, delete: { deleting = schedule })
            }
        } else if model.schedulesLoading {
            ProgressView("正在加载定时任务").frame(maxWidth: .infinity).padding(.vertical, 40)
        }
    }

    @ViewBuilder private var inbox: some View {
        if let error = model.inboxError {
            SettingsBanner(kind: .error, text: (model.inbox == nil ? "运行记录加载失败：" : "运行记录刷新失败：") + error) { Task { await model.loadInbox() } }
        }
        if let rows = model.inbox {
            if rows.isEmpty {
                SettingsEmptyState(
                    title: "暂无运行记录",
                    systemImage: "tray",
                    detail: "任务触发后，你可以在这里查看运行状态和失败原因。"
                ) { EmptyView() }
            } else {
                SettingsCard {
                    ForEach(rows) { occurrence in
                        OccurrenceRow(occurrence: occurrence, model: model, store: store)
                        if occurrence.id != rows.last?.id { Divider() }
                    }
                }
            }
        } else if model.inboxLoading {
            ProgressView("正在加载运行记录").frame(maxWidth: .infinity).padding(.vertical, 40)
        }
    }
}

private struct ScheduleCard: View {
    let schedule: SkillSchedule
    let model: TasksModel
    let edit: () -> Void
    let delete: () -> Void

    var body: some View {
        let busy = model.busyID == schedule.id
        SettingsCard {
            HStack {
                Text(schedule.skill).font(.headline.monospaced())
                SettingsChip(schedule.paused ? "已停用" : "已启用", tint: schedule.paused ? .secondary : .green)
                Spacer()
                if busy { ProgressView().controlSize(.small) }
                Text(TaskTime.short(schedule.id)).font(.caption.monospaced()).foregroundStyle(.tertiary).help(schedule.id)
            }
            Text(schedule.prompt.isEmpty ? "未填写任务要求" : schedule.prompt).font(.callout).foregroundStyle(.secondary).lineLimit(2).help(schedule.prompt)
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 24, verticalSpacing: 6) {
                GridRow {
                    field("调度规则", schedule.cron.isEmpty ? "每 \(schedule.minutes) 分钟" : "Cron " + schedule.cron)
                    field("时区", schedule.cron.isEmpty ? "不适用（固定间隔）" : schedule.timezone)
                }
                GridRow {
                    field("下次运行", schedule.paused ? "已停用 · 恢复后重新计算" : TaskTime.format(schedule.nextAt))
                    field("上次触发", schedule.lastAt > 0 ? TaskTime.format(schedule.lastAt) : "从未运行")
                }
            }
            Divider()
            HStack {
                Button("编辑任务", systemImage: "pencil", action: edit)
                Button("立即运行", systemImage: "bolt") { Task { await model.runNow(schedule) } }
                Button(schedule.paused ? "启用任务" : "停用任务", systemImage: schedule.paused ? "play" : "pause") { Task { await model.toggle(schedule) } }
                Spacer()
                Button("删除任务", systemImage: "trash", role: .destructive, action: delete)
            }
            .controlSize(.small)
            .disabled(model.mutating)
            if let error = model.rowErrors[schedule.id] { Text(error).font(.callout).foregroundStyle(.red).textSelection(.enabled) }
        }
        .contextMenu {
            Button("编辑任务", action: edit)
            Button("立即运行") { Task { await model.runNow(schedule) } }
            Button(schedule.paused ? "启用任务" : "停用任务") { Task { await model.toggle(schedule) } }
            Divider()
            Button("删除任务", role: .destructive, action: delete)
        }
    }

    private func field(_ label: String, _ value: String) -> some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(label).font(.caption2).foregroundStyle(.secondary)
            Text(value).font(.caption).monospacedDigit()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

private struct OccurrenceRow: View {
    let occurrence: SkillOccurrence
    let model: TasksModel
    let store: WorkspaceStore

    private var reason: String? {
        switch occurrence.status {
        case "START_FAILED": return "失败原因：任务已到触发时间，但启动运行失败，未创建运行。请检查技能是否仍可用；后续调度会按计划继续尝试。"
        case "INTERRUPTED": return "失败原因：服务在启动或确认运行记录前中断，该时段不会自动补跑。"
        case "DENIED": return "失败原因：运行被策略拒绝。"
        default:
            if occurrence.runId == nil { return "失败原因：运行失败，且没有可读取的运行详情。" }
            return model.failureReasons[occurrence.id]
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(occurrence.skill).font(.callout.monospaced().weight(.semibold))
                SettingsChip(occurrence.label, tint: occurrence.tint)
                Spacer()
                if let run = occurrence.runId, !run.isEmpty {
                    Button("查看运行") { NativeSettings.openRun(store, run: run) }.buttonStyle(.link)
                }
            }
            Text("开始于 \(TaskTime.format(occurrence.startedAt)) · 任务 \(TaskTime.short(occurrence.scheduleId))")
                .font(.caption).foregroundStyle(.secondary).help(occurrence.scheduleId)
            if occurrence.failed {
                if let reason { Text(reason).font(.callout).foregroundStyle(.red).textSelection(.enabled) }
                else { Text("正在读取失败原因…").font(.callout).foregroundStyle(.secondary) }
            }
        }
        .task(id: occurrence.id) { await model.loadFailure(occurrence) }
    }
}

/// Sheet for creating or reconfiguring one scheduled skill.
private struct ScheduleEditor: View {
    let workspace: String
    let schedule: SkillSchedule?
    let model: TasksModel
    let close: () -> Void
    let openSkills: () -> Void

    @State private var skills: [SettingsSkillSummary]?
    @State private var skillsError: String?
    @State private var skill: String
    @State private var prompt: String
    @State private var trigger: String
    @State private var minutes: String
    @State private var cron: String
    @State private var timezone: String
    @State private var saving = false
    @State private var error: String?

    init(schedule: SkillSchedule?, workspace: String, model: TasksModel, close: @escaping () -> Void, openSkills: @escaping () -> Void) {
        self.schedule = schedule
        self.workspace = workspace
        self.model = model
        self.close = close
        self.openSkills = openSkills
        _skill = State(initialValue: schedule?.skill ?? "")
        _prompt = State(initialValue: schedule?.prompt ?? "")
        _trigger = State(initialValue: schedule?.cron.isEmpty == false ? "cron" : "interval")
        _minutes = State(initialValue: String(schedule.map { $0.minutes > 0 ? $0.minutes : 60 } ?? 60))
        _cron = State(initialValue: schedule?.cron.isEmpty == false ? schedule!.cron : "0 9 * * *")
        _timezone = State(initialValue: schedule?.timezone.isEmpty == false ? schedule!.timezone : TaskTime.zone)
    }

    private var options: [(value: String, label: String)] {
        var result = (skills ?? []).map { (value: $0.name, label: $0.description?.isEmpty == false ? "\($0.name) · \($0.description!)" : $0.name) }
        if let schedule, !result.contains(where: { $0.value == schedule.skill }) {
            result.insert((schedule.skill, "\(schedule.skill) · 当前任务（已不在技能列表中）"), at: 0)
        }
        return result
    }

    private var zones: [String] { TaskTime.zones.contains(timezone) ? TaskTime.zones : [timezone] + TaskTime.zones }

    var body: some View {
        VStack(spacing: 0) {
            Form {
                Section {
                    LabeledContent("执行工作区") { Text(workspace).textSelection(.enabled) }
                    Text("定时任务随该工作区的服务运行。切换工作区会停止当前服务。")
                        .font(.caption).foregroundStyle(.secondary)
                    if skills == nil && skillsError == nil {
                        LabeledContent("技能") { ProgressView().controlSize(.small) }
                    } else {
                        NativeChoice(title: "技能", options: [("", "选择已安装的技能")] + options.map { ($0.value, $0.label) }, selection: $skill)
                        .disabled(options.isEmpty)
                    }
                    if let skillsError {
                        SettingsBanner(kind: .error, text: "技能加载失败：" + skillsError) { Task { await loadSkills() } }
                    } else if skills?.isEmpty == true {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("尚未安装技能").fontWeight(.medium)
                            Text("先安装一个技能，再为它创建定时任务。").foregroundStyle(.secondary)
                            HStack {
                                Button("管理技能", action: openSkills)
                                Button("重新加载技能") { Task { await loadSkills() } }
                            }
                        }
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        Text("任务要求")
                        TextEditor(text: $prompt)
                            .accessibilityLabel("任务要求")
                            .multilineTextAlignment(.leading)
                            .frame(minHeight: 96)
                            .overlay(RoundedRectangle(cornerRadius: 5).strokeBorder(.separator))
                            .onChange(of: prompt) { _, value in if value.count > 4000 { prompt = String(value.prefix(4000)) } }
                    }
                } header: {
                    Text(schedule == nil ? "新建定时任务" : "编辑定时任务")
                } footer: {
                    Text("最多 4000 字；每次触发会将这段要求交给技能。修改触发规则会重新计算下次运行时间。").foregroundStyle(.secondary)
                }
                Section("触发方式") {
                    SettingsSegments(title: "触发方式", selection: $trigger, options: [
                        ("interval", "固定间隔"), ("cron", "Cron 表达式")
                    ])
                    .onChange(of: trigger) { _, _ in error = nil }
                    if trigger == "interval" {
                        VStack(alignment: .leading, spacing: 6) {
                            TextField("运行间隔（分钟）", text: $minutes)
                                .monospacedDigit().formField("运行间隔（分钟）")
                            Text("允许 1–525600 分钟，从保存时刻起计。").font(.caption).foregroundStyle(.secondary)
                        }
                    } else {
                        VStack(alignment: .leading, spacing: 8) {
                            TextField("Cron 表达式", text: $cron, prompt: Text("0 9 * * 1-5"))
                                .font(.body.monospaced()).autocorrectionDisabled().formField("Cron 表达式")
                            Text("5 段：分 时 日 月 周。服务停机期间错过的时段只补跑一次。").font(.caption).foregroundStyle(.secondary)
                            SettingsFlowLayout {
                                ForEach(TaskTime.presets, id: \.value) { preset in
                                    Button(preset.label) { cron = preset.value }.controlSize(.small)
                                        .tint(cron.trimmingCharacters(in: .whitespaces) == preset.value ? .accentColor : nil)
                                }
                            }
                        }
                        VStack(alignment: .leading, spacing: 6) {
                            NativeChoice(title: "时区", options: zones.map { ($0, $0) }, selection: $timezone)
                            Text("表达式按该时区的本地时间触发，夏令时自动换算。").font(.caption).foregroundStyle(.secondary)
                        }
                    }
                }
            }
            .formStyle(.grouped)
            .scrollIndicators(.visible)
            .disabled(saving)
            Divider()
            HStack {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red).font(.callout).lineLimit(3) }
                Spacer()
                Button("取消", role: .cancel, action: close).keyboardShortcut(.cancelAction).disabled(saving)
                Button(saving ? "保存中…" : schedule == nil ? "创建定时任务" : "保存定时任务") { Task { await submit() } }
                    .keyboardShortcut(.defaultAction).disabled(saving || options.isEmpty)
            }
            .padding(12)
        }
        .workspaceSheet(width: 560, height: trigger == "cron" ? 720 : 600)
        .task { await loadSkills() }
    }

    private func loadSkills() async {
        skillsError = nil
        do { skills = try await model.api.settingsSkills() } catch { if !isCancellation(error) { skillsError = settingsErrorText(error) } }
    }

    private func submit() async {
        guard !saving else { return }
        let expression = cron.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        let text = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !skill.isEmpty else { error = "请选择技能。"; return }
        guard !text.isEmpty else { error = "请填写任务要求。"; return }
        var value = ScheduleInput(skill: skill, prompt: text)
        if trigger == "cron" {
            guard expression.split(separator: " ").count == 5 else { error = "Cron 表达式应为 5 段：分 时 日 月 周。"; return }
            value.cron = expression
            value.timezone = timezone
        } else {
            guard let interval = Int(minutes.trimmingCharacters(in: .whitespaces)), (1...525_600).contains(interval) else { error = "间隔应为 1 至 525600 分钟的整数。"; return }
            value.minutes = interval
        }
        saving = true
        error = nil
        defer { saving = false }
        do {
            try await model.save(value, editing: schedule)
            close()
        } catch { self.error = "保存失败：" + settingsErrorText(error) }
    }
}
