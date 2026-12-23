import SwiftUI

struct Schedule: Decodable, Identifiable {
    struct Spec: Encodable {
        let skill, prompt: String
        var minutes: Int?
        var cron, timezone: String?
    }

    struct Occurrence: Decodable, Identifiable {
        let scheduleId, skill, status: String
        let startedAt: Double
        let runId: String?

        var id: String { "\(scheduleId):\(startedAt):\(runId ?? status)" }
        var failed: Bool { ["FAILED", "START_FAILED", "INTERRUPTED", "DENIED"].contains(status) }
        var label: String {
            switch status {
            case "SUCCEEDED": "已完成"
            case "RUNNING", "STARTING": "运行中"
            case "WAITING": "待处理"
            case "START_FAILED": "启动失败"
            case "INTERRUPTED": "已中断"
            case "DENIED": "被策略拒绝"
            case "FAILED": "失败"
            case "CANCELLED": "已停止"
            default: status
            }
        }
    }

    let id, skill, prompt, cron, timezone: String
    let minutes: Int
    var paused: Bool
    let lastAt, nextAt: Double

    static let presets = [15, 60, 360, 1440, 10080]

    static func span(_ minutes: Int) -> String {
        if minutes % 10080 == 0 { return "\(minutes / 10080) 周" }
        if minutes % 1440 == 0 { return "\(minutes / 1440) 天" }
        if minutes % 60 == 0 { return "\(minutes / 60) 小时" }
        return "\(minutes) 分钟"
    }

    var cadence: String { cron.isEmpty ? "每 " + Self.span(minutes) : cron }
}

struct TaskCenter: View {
    private enum Tab { case schedules, history }
    let api: CloudAPI
    let open: @MainActor (String) async throws -> Void
    @State private var tab = Tab.schedules
    @State private var schedules: [Schedule]?
    @State private var history: [Schedule.Occurrence] = []
    @State private var failure: String?
    @State private var editing: Schedule?
    @State private var creating = false
    @State private var removal: Schedule?
    @State private var action = SettingsAction()
    @Environment(\.dismiss) private var dismiss
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        NavigationStack {
            ScrollView {
                CloudChoices(title: "任务", options: [Tab.schedules, .history], selection: $tab) {
                    $0 == .schedules ? "定时" : "记录"
                }
                .frame(maxWidth: 320).padding(.top, 8)
                if let failure, schedules == nil {
                    RetryNotice(message: failure) { Task { await load() } }.padding(24)
                } else if schedules == nil {
                    CloudLoading(title: "正在加载…").frame(maxWidth: .infinity, minHeight: 240)
                } else if tab == .schedules {
                    if schedules?.isEmpty == true {
                        EmptySettings(symbol: "calendar.badge.clock", title: "", button: "新建定时任务") { creating = true }
                            .frame(minHeight: 300)
                    }
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 300), spacing: 14, alignment: .top)], spacing: 14) {
                        ForEach(schedules ?? []) { card($0) }
                    }
                    .padding(16)
                } else if history.isEmpty {
                    EmptySettings(symbol: "clock.arrow.circlepath", title: "还没有运行记录").frame(minHeight: 300)
                } else {
                    LazyVStack(spacing: 8) { ForEach(history) { row($0) } }
                        .padding(16).frame(maxWidth: 720)
                }
            }
            .background(Color.cloudPaper)
            .animation(reduceMotion ? nil : .snappy(duration: 0.26), value: tab)
            .animation(reduceMotion ? nil : .snappy(duration: 0.26), value: schedules?.map(\.id))
            .navigationTitle("任务中心")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("关闭") { dismiss() } }
                ToolbarItem(placement: .primaryAction) {
                    Button("新建定时任务", systemImage: "plus") { creating = true }.keyboardShortcut("n")
                }
            }
            .settingsAction(action)
            .refreshable { await load() }
            .task {
                repeat {
                    await load()
                    try? await Task.sleep(for: .seconds(10))
                } while !Task.isCancelled
            }
            .sheet(isPresented: $creating) { ScheduleEditor(api: api, schedule: nil) { await load() } }
            .sheet(item: $editing) { item in ScheduleEditor(api: api, schedule: item) { await load() } }
            .confirmationDialog("删除这个定时任务？", isPresented: Binding(
                get: { removal != nil }, set: { if !$0 { removal = nil } }
            ), titleVisibility: .visible, presenting: removal) { item in
                Button("删除", role: .destructive) {
                    action.run {
                        try await api.action("DELETE", "tasks/schedules/\(item.id)")
                        await load()
                    }
                }
            }
        }
    }

    private func card(_ item: Schedule) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                Text(verbatim: item.skill).font(.headline).lineLimit(1)
                Spacer(minLength: 0)
                Toggle("启用", isOn: Binding(get: { !item.paused }, set: { on in
                    action.run {
                        _ = try await api.write("PUT", "tasks/schedules/\(item.id)", body: ["paused": !on])
                        await load()
                    }
                }))
                .labelsHidden().tint(.cloudBlue)
            }
            if !item.prompt.isEmpty {
                Text(verbatim: item.prompt).font(.subheadline).foregroundStyle(.secondary).lineLimit(2)
            }
            HStack(spacing: 8) {
                Label(item.cadence, systemImage: item.cron.isEmpty ? "repeat" : "calendar")
                    .font(item.cron.isEmpty ? .footnote.weight(.medium) : .footnote.monospaced())
                    .padding(.horizontal, 10).frame(minHeight: 28)
                    .background(Color.primary.opacity(0.06), in: Capsule())
                if !item.paused, item.nextAt > 0 {
                    Text(Date(timeIntervalSince1970: item.nextAt / 1000), format: .relative(presentation: .named))
                        .font(.footnote).foregroundStyle(Color.cloudBlue)
                }
                Spacer(minLength: 0)
                Button("立即运行", systemImage: "play.fill") {
                    action.run {
                        try await api.action("POST", "tasks/schedules/\(item.id)/run")
                        await load()
                        tab = .history
                    }
                }
                .labelStyle(.iconOnly).font(.footnote).foregroundStyle(Color.cloudPaper)
                .frame(width: 36, height: 36).background(Color.primary, in: Circle())
                .frame(width: 44, height: 44).contentShape(Rectangle())
                .buttonStyle(CloudPress())
            }
        }
        .padding(16)
        .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 22))
        .opacity(item.paused ? 0.62 : 1)
        .contentShape(.contextMenuPreview, RoundedRectangle(cornerRadius: 22))
        .hoverEffect(.lift)
        .onTapGesture { editing = item }
        .contextMenu {
            Button("编辑", systemImage: "pencil") { editing = item }
            Button("删除", systemImage: "trash", role: .destructive) { removal = item }
        }
        .accessibilityElement(children: .contain)
    }

    private func row(_ item: Schedule.Occurrence) -> some View {
        Button {
            guard let run = item.runId else { return }
            action.run {
                struct Owner: Decodable { let sessionId: String }
                let detail: Owner = try await api.get("runs/\(run)")
                try await open(detail.sessionId)
                dismiss()
            }
        } label: {
            HStack(spacing: 12) {
                Image(systemName: item.failed ? "xmark" : item.status == "SUCCEEDED" ? "checkmark" : "ellipsis")
                    .font(.footnote.bold())
                    .foregroundStyle(item.failed ? Color.red : Color.cloudBlue)
                    .frame(width: 30, height: 30)
                    .background((item.failed ? Color.red : Color.cloudBlue).opacity(0.1), in: Circle())
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 3) {
                    Text(verbatim: item.skill).font(.body.weight(.medium)).lineLimit(1)
                    Text(Date(timeIntervalSince1970: item.startedAt / 1000), format: .dateTime.month().day().hour().minute())
                        .font(.footnote).foregroundStyle(.secondary)
                }
                Spacer(minLength: 0)
                Text(item.label).font(.footnote.weight(.medium)).foregroundStyle(item.failed ? Color.red : .secondary)
                if item.runId != nil {
                    Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(.tertiary)
                }
            }
            .padding(.horizontal, 14).frame(minHeight: 60)
            .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 18))
        }
        .buttonStyle(CloudPress())
        .disabled(item.runId == nil)
        .hoverEffect(.highlight)
    }

    private func load() async {
        do {
            async let rows: [Schedule] = api.get("tasks/schedules")
            async let runs: [Schedule.Occurrence] = api.get("tasks/inbox")
            let (next, past) = try await (rows, runs)
            guard !Task.isCancelled else { return }
            schedules = next
            history = past
            failure = nil
        } catch {
            if !Task.isCancelled { failure = error.localizedDescription }
        }
    }
}

private struct ScheduleEditor: View {
    let api: CloudAPI
    let schedule: Schedule?
    let saved: () async -> Void
    @State private var skills: [SkillSummary]?
    @State private var skill: String
    @State private var prompt: String
    @State private var timed: Bool
    @State private var minutes: Int
    @State private var cron: String
    @State private var action = SettingsAction()
    @Environment(\.dismiss) private var dismiss

    private static let crons = [("每天 9 点", "0 9 * * *"), ("工作日 9 点", "0 9 * * 1-5"), ("每周一", "0 9 * * 1")]

    init(api: CloudAPI, schedule: Schedule?, saved: @escaping () async -> Void) {
        self.api = api
        self.schedule = schedule
        self.saved = saved
        _skill = State(initialValue: schedule?.skill ?? "")
        _prompt = State(initialValue: schedule?.prompt ?? "")
        _timed = State(initialValue: schedule?.cron.isEmpty == false)
        _minutes = State(initialValue: schedule.map { max(1, $0.minutes) } ?? 60)
        _cron = State(initialValue: schedule?.cron.isEmpty == false ? schedule!.cron : "0 9 * * *")
    }

    private var valid: Bool {
        !skill.isEmpty && (timed ? cron.split(separator: " ").count == 5 : (1...525600).contains(minutes))
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    if let skills, skills.isEmpty {
                        Label("先在设置里创建一个技能", systemImage: "square.stack.3d.up").foregroundStyle(.secondary)
                    } else {
                        let names = skills?.map(\.name) ?? []
                        let options = names.contains(skill) || skill.isEmpty ? names : names + [skill]
                        CloudMenu(title: "技能", options: options.map { ($0, $0) }, selection: $skill)
                    }
                    TextField("补充要求", text: $prompt, prompt: Text("补充要求").foregroundColor(.cloudHint),
                              axis: .vertical).lineLimit(2...6)
                }
                Section {
                    CloudChoices(title: "触发方式", options: [false, true], selection: $timed) { $0 ? "定点" : "间隔" }
                    if timed {
                        chips(Self.crons.map { ($0.0, $0.1 == cron) }) { cron = Self.crons[$0].1 }
                        TextField("Cron 表达式", text: $cron)
                            .font(.body.monospaced()).textInputAutocapitalization(.never).autocorrectionDisabled()
                        LabeledContent("时区", value: schedule?.timezone.isEmpty == false ? schedule!.timezone : TimeZone.current.identifier)
                    } else {
                        chips(Schedule.presets.map { (Schedule.span($0), $0 == minutes) }) { minutes = Schedule.presets[$0] }
                        Stepper(value: $minutes, in: 1...525600, step: minutes >= 120 ? 60 : 5) {
                            LabeledContent("每", value: Schedule.span(minutes))
                        }
                    }
                }
            }
            .navigationTitle(schedule == nil ? "新建定时任务" : "编辑定时任务")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存") { save() }.disabled(!valid).keyboardShortcut(.return)
                }
            }
            .settingsAction(action)
            .task {
                let all: [SkillSummary]? = try? await api.get("skill-definitions")
                skills = (all ?? []).filter(\.effective)
            }
        }
        .presentationDetents([.large])
    }

    private func chips(_ items: [(String, Bool)], pick: @escaping (Int) -> Void) -> some View {
        func options(padding: CGFloat) -> some View {
            ForEach(Array(items.enumerated()), id: \.offset) { index, item in
                Button { pick(index) } label: {
                    Text(item.0).font(.subheadline.weight(.medium))
                        .foregroundStyle(item.1 ? Color.cloudPaper : .primary)
                        .padding(.horizontal, padding).frame(minWidth: 44, minHeight: 36)
                        .background(item.1 ? Color.primary : Color.primary.opacity(0.06), in: Capsule())
                }
                .buttonStyle(CloudPress())
                .accessibilityAddTraits(item.1 ? .isSelected : [])
            }
        }
        return ViewThatFits(in: .horizontal) {
            HStack(spacing: 8) { options(padding: 14) }
            HStack(spacing: 6) { options(padding: 8) }
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 88))]) { options(padding: 8) }
        }
        .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
    }

    private func save() {
        var spec = Schedule.Spec(skill: skill, prompt: prompt.trimmingCharacters(in: .whitespacesAndNewlines))
        if timed {
            spec.cron = cron
            spec.timezone = schedule?.timezone.isEmpty == false ? schedule!.timezone : TimeZone.current.identifier
        } else {
            spec.minutes = minutes
        }
        action.run {
            _ = try await api.write("POST", "tasks/schedules" + (schedule.map { "/\($0.id)/configure" } ?? ""), body: spec)
            await saved()
            dismiss()
        }
    }
}
