import Observation
import SwiftUI

@MainActor
@Observable
final class MemoryModel {
    let api: APIClient
    var items: [ProjectMemory] = []
    var archived = false
    var filter = "all"
    var loading = true
    var error: String?
    var notice: String?
    var busyID: String?

    init(api: APIClient) { self.api = api }

    func load() async {
        loading = true
        let wanted = archived
        do {
            let rows = try await api.projectMemories(includeArchived: wanted)
            guard wanted == archived else { return }
            items = rows
            error = nil
        } catch {
            if isCancellation(error) { return }
            self.error = settingsErrorText(error)
        }
        loading = false
    }

    var statusItems: [ProjectMemory] { items.filter { $0.isArchived == archived } }
    var visible: [ProjectMemory] {
        if loading && items.isEmpty { return [] }
        return filter == "all" ? statusItems : statusItems.filter { $0.isGlobal == (filter == "global") }
    }

    private func mutate(_ id: String, _ work: () async throws -> String) async {
        busyID = id
        error = nil
        notice = nil
        do { notice = try await work() } catch { self.error = settingsErrorText(error) }
        busyID = nil
    }

    func remove(_ row: ProjectMemory) async {
        await mutate(row.id) {
            try await api.removeMemory(row.id)
            items.removeAll { $0.id == row.id }
            return "已删除记忆"
        }
    }

    func restore(_ row: ProjectMemory) async {
        await mutate(row.id) {
            let restored = try await api.restoreMemory(row.id)
            if let index = items.firstIndex(where: { $0.id == restored.id }) { items[index] = restored }
            return "已恢复记忆，将重新参与召回"
        }
    }

    func quickUpdate(_ row: ProjectMemory, scope: String? = nil, pinned: Bool? = nil, message: String) async {
        await mutate(row.id) {
            try await api.correctMemory(row.id, MemoryDraft(kind: row.kind, content: row.content, scope: scope, pinned: pinned))
            apply(row.id, MemoryDraft(kind: row.kind, content: row.content, scope: scope, pinned: pinned))
            return message
        }
    }

    private func apply(_ id: String, _ draft: MemoryDraft) {
        guard let index = items.firstIndex(where: { $0.id == id }) else { return }
        items[index].kind = draft.kind
        items[index].content = draft.content
        if let scope = draft.scope { items[index].scope = scope }
        if let pinned = draft.pinned { items[index].pinned = pinned }
        items = MemoryText.sorted(items)
    }

    /// Throws so the editor sheet can show the failure and stay open.
    func save(_ draft: MemoryDraft, editing: ProjectMemory?) async throws {
        if let editing {
            try await api.correctMemory(editing.id, draft)
            apply(editing.id, draft)
            notice = "记忆已更新"
        } else {
            let created = try await api.createMemory(draft)
            items = MemoryText.sorted([created] + items.filter { $0.id != created.id })
            notice = created.isGlobal ? "已添加全局记忆" : "已添加项目记忆"
        }
    }
}

struct MemoryEditorTarget: Identifiable {
    let memory: ProjectMemory?
    let scope: String
    var id: String { memory?.id ?? "new" }
}

struct MemoryPane: View {
    let store: WorkspaceStore
    @State private var model: MemoryModel
    @State private var editor: MemoryEditorTarget?
    @State private var deleting: ProjectMemory?
    @State private var consolidating = false

    init(store: WorkspaceStore) {
        self.store = store
        _model = State(initialValue: MemoryModel(api: store.api))
    }

    var body: some View {
        @Bindable var model = model
        let status = model.statusItems
        let globals = status.filter(\.isGlobal).count
        let showEmptyState = model.visible.isEmpty && model.error == nil && !(model.loading && model.items.isEmpty)
        SettingsPage(actions: {
            SettingsHeaderButton("AI 整理记忆", systemImage: "sparkles", help: "预览并应用 AI 整理建议") { consolidating = true }
            SettingsHeaderButton("刷新", systemImage: "arrow.clockwise", help: "刷新（⌘R）") { Task { await model.load() } }
                .disabled(model.loading)
                .keyboardShortcut("r")
            if model.archived || !showEmptyState {
                SettingsHeaderButton("添加记忆", systemImage: "plus", help: "添加记忆") { add() }
                    .keyboardShortcut("n", modifiers: [.command, .shift])
            }
        }) {
            SettingsFlowLayout(spacing: 10) {
                Picker("记忆状态筛选", selection: $model.archived) {
                    Text("有效记忆").tag(false)
                    Text("已归档").tag(true)
                }
                .pickerStyle(.segmented).labelsHidden().fixedSize()
                Picker("记忆范围筛选", selection: $model.filter) {
                    Text("全部 (\(status.count))").tag("all")
                    Text("全局偏好 (\(globals))").tag("global")
                    Text("当前项目 (\(status.count - globals))").tag("project")
                }
                .pickerStyle(.segmented).labelsHidden().fixedSize()
            }
            Text("全局记忆会在所有项目和日常对话中自动生效；项目记忆仅对当前工作区隔离生效。归档记忆不参与召回，可随时恢复。").font(.caption).foregroundStyle(.secondary)
            if let notice = model.notice { SettingsBanner(kind: .notice, text: notice) }
            if let error = model.error { SettingsBanner(kind: .error, text: error) { Task { await model.load() } } }
            if model.loading && model.items.isEmpty {
                ProgressView("正在加载记忆…").frame(maxWidth: .infinity).padding(.vertical, 40)
            } else if showEmptyState {
                SettingsEmptyState(
                    title: emptyTitle,
                    systemImage: "archivebox",
                    detail: model.archived ? "AI 整理后的归档条目会保留在这里，便于审计与恢复。"
                         : model.filter == "global" ? "点击「添加记忆」，或在对话中告诉 Agent 你的习惯，它会在所有项目中持续遵守。"
                         : "Agent 在对话中自动学习沉淀的习惯、决策与项目上下文会集中展示在这里，供你随时查看、提升为全局或清理。"
                ) {
                    if model.archived { Button("查看有效记忆") { model.archived = false } }
                    else {
                        Button("添加记忆") { add() }
                            .buttonStyle(.borderedProminent)
                            .keyboardShortcut("n", modifiers: [.command, .shift])
                    }
                }
            }
            ForEach(model.visible) { row in
                MemoryCard(row: row, model: model, store: store, edit: { editor = MemoryEditorTarget(memory: row, scope: row.isGlobal ? "global" : "project") }, delete: { deleting = row })
            }
        }
        .task(id: model.archived) { await model.load() }
        .sheet(item: $editor) { target in MemoryEditor(target: target, model: model) { editor = nil } }
        .sheet(isPresented: $consolidating) {
            MemoryConsolidation(api: model.api, close: { consolidating = false }) { Task { await model.load() } }
        }
        .deleteConfirmation({ (_: ProjectMemory) in "删除记忆？" },
                            message: "将永久删除「\(deleting.map { String($0.content.prefix(80)) } ?? "此记忆")」。此操作无法撤销；如果只是暂时不想使用，建议先在 AI 整理中软归档。",
                            item: $deleting) { item in Task { await model.remove(item) } }
    }

    private var emptyTitle: String {
        if model.archived { return "还没有已归档记忆" }
        switch model.filter {
        case "global": return "还没有全局偏好或约束"
        case "project": return "还没有项目记忆"
        default: return "还没有记忆"
        }
    }

    private func add() {
        model.notice = nil
        editor = MemoryEditorTarget(memory: nil, scope: model.filter == "project" ? "project" : "global")
    }
}

private struct MemoryCard: View {
    let row: ProjectMemory
    let model: MemoryModel
    let store: WorkspaceStore
    let edit: () -> Void
    let delete: () -> Void

    var body: some View {
        let busy = model.busyID == row.id
        SettingsCard {
            SettingsFlowLayout(spacing: 6) {
                Label(row.isGlobal ? "全局" : "当前项目", systemImage: row.isGlobal ? "globe" : "folder")
                    .font(.caption).foregroundStyle(row.isGlobal ? Color.accentColor : Color.secondary)
                SettingsChip(MemoryText.kind(row.kind))
                if row.isArchived { SettingsChip("已归档", tint: .orange) }
                if row.origin == "auto" { SettingsChip("自动学习", tint: .purple) }
                if row.isPinned { SettingsChip("已置顶", tint: .accentColor) }
                if let hits = row.hitCount, hits > 0 { Text("已命中 \(hits) 次").font(.caption).foregroundStyle(.secondary) }
                if let last = row.lastHitAt, !last.isEmpty { Text("最近命中 " + SettingsFormat.timestamp(last)).font(.caption).foregroundStyle(.secondary) }
            }
            Text(row.content).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            if row.isArchived, let reason = row.archiveReason, !reason.isEmpty {
                Text("归档原因：" + reason).font(.callout).foregroundStyle(.secondary)
            }
            HStack(spacing: 12) {
                source
                Spacer()
                if busy { ProgressView().controlSize(.small) }
                if row.isArchived {
                    Button("恢复") { Task { await model.restore(row) } }
                } else {
                    Button(row.isPinned ? "取消置顶" : "置顶") { Task { await togglePin() } }
                    Button(row.isGlobal ? "转为项目" : "提升为全局") { Task { await toggleScope() } }
                    Button("修改", action: edit)
                }
                Button("删除", role: .destructive, action: delete)
            }
            .buttonStyle(.link).font(.callout).disabled(busy)
        }
        .contextMenu {
            if row.isArchived {
                Button("恢复") { Task { await model.restore(row) } }
            } else {
                Button(row.isPinned ? "取消置顶" : "置顶") { Task { await togglePin() } }
                Button(row.isGlobal ? "转为项目" : "提升为全局") { Task { await toggleScope() } }
                Button("修改", action: edit)
            }
            Divider()
            Button("删除", role: .destructive, action: delete)
        }
    }

    @ViewBuilder private var source: some View {
        if let run = row.sourceRunId, !run.isEmpty {
            if row.sourceAvailable == true {
                Button("来源对话 · " + TaskTime.short(run)) { NativeSettings.openRun(store, run: run, session: row.sourceSessionId) }
                    .help((row.sourceSessionId ?? "") + " / " + run)
            } else {
                Text("来源运行已清理 · " + TaskTime.short(run)).foregroundStyle(.secondary)
            }
        } else {
            Text("手动添加").foregroundStyle(.secondary)
        }
    }

    private func togglePin() async {
        await model.quickUpdate(row, pinned: !row.isPinned, message: row.isPinned ? "已取消置顶" : "已置顶，将优先注入")
    }

    private func toggleScope() async {
        await model.quickUpdate(row, scope: row.isGlobal ? "project" : "global", message: row.isGlobal ? "已转为当前项目记忆" : "已提升为全局记忆，跨项目生效")
    }
}

private struct MemoryEditor: View {
    let target: MemoryEditorTarget
    let model: MemoryModel
    let close: () -> Void

    @State private var scope: String
    @State private var kind: String
    @State private var pinned: Bool
    @State private var content: String
    @State private var saving = false
    @State private var error: String?

    init(target: MemoryEditorTarget, model: MemoryModel, close: @escaping () -> Void) {
        self.target = target
        self.model = model
        self.close = close
        _scope = State(initialValue: target.scope)
        _kind = State(initialValue: target.memory?.kind ?? (target.scope == "global" ? "preference" : "fact"))
        _pinned = State(initialValue: target.memory?.isPinned ?? (target.scope == "global"))
        _content = State(initialValue: target.memory?.content ?? "")
    }

    private var length: Int { content.trimmingCharacters(in: .whitespacesAndNewlines).count }

    var body: some View {
        VStack(spacing: 0) {
            Form {
                Section(target.memory == nil ? "添加记忆" : "编辑记忆") {
                    Picker("作用域", selection: $scope) { ForEach(MemoryText.scopes, id: \.id) { Text($0.label).tag($0.id) } }
                    Picker("类型", selection: $kind) { ForEach(MemoryText.kinds, id: \.id) { Text($0.label).tag($0.id) } }
                    Toggle("置顶优先注入", isOn: $pinned)
                }
                Section {
                    TextEditor(text: $content).frame(minHeight: 110)
                        .overlay(RoundedRectangle(cornerRadius: 5).strokeBorder(.separator))
                        .accessibilityLabel("记忆内容")
                } header: {
                    Text("记忆内容")
                } footer: {
                    HStack {
                        Text(scope == "global" ? "例如：回复保持中文简洁风格；未经明确要求不要自动 git commit。请勿填写密钥。" : "例如：当前项目的预览端口使用 19447，不要改动 8443 端口。请勿填写密钥。")
                        Spacer()
                        Text("\(length) / 500").monospacedDigit().foregroundStyle(length > 500 ? Color.red : Color.secondary)
                    }
                    .font(.caption).foregroundStyle(.secondary)
                }
            }
            .formStyle(.grouped)
            .disabled(saving)
            Divider()
            HStack {
                if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red).font(.callout).lineLimit(3) }
                Spacer()
                Button("取消", role: .cancel, action: close).keyboardShortcut(.cancelAction).disabled(saving)
                Button(saving ? "保存中…" : "确认保存") { Task { await save() } }
                    .keyboardShortcut(.defaultAction).disabled(saving || length == 0 || length > 500)
            }
            .padding(12)
        }
        .frame(width: 520, height: 440)
    }

    private func save() async {
        var draft = MemoryDraft(kind: kind, content: content.trimmingCharacters(in: .whitespacesAndNewlines))
        if let memory = target.memory {
            if scope != target.scope { draft.scope = scope }
            if pinned != memory.isPinned { draft.pinned = pinned }
        } else {
            draft.scope = scope
            if pinned { draft.pinned = true }
        }
        saving = true
        error = nil
        defer { saving = false }
        do {
            try await model.save(draft, editing: target.memory)
            close()
        } catch { self.error = settingsErrorText(error) }
    }
}

// MARK: AI consolidation

@MainActor
@Observable
final class MemoryConsolidationModel {
    let api: APIClient
    let changed: () -> Void
    var scope = "all"
    var jobs: [MemoryJob] = []
    var job: MemoryJob?
    var selected = Set<String>()
    var loading = true
    var busy = false
    var listError: String?
    var error: String?
    var pollError: String?
    var conflict: String?
    var notice: String?

    init(api: APIClient, changed: @escaping () -> Void) {
        self.api = api
        self.changed = changed
    }

    private func reset() {
        error = nil
        listError = nil
        pollError = nil
        conflict = nil
    }

    func loadJobs() async {
        reset()
        jobs = []
        job = nil
        selected = []
        loading = true
        let wanted = scope
        do {
            let rows = try await api.memoryJobs(scope: wanted)
            guard wanted == scope else { return }
            jobs = rows
            job = rows.first
        } catch {
            if isCancellation(error) { return }
            listError = settingsErrorText(error)
        }
        loading = false
    }

    private func accept(_ next: MemoryJob) {
        let finished = job?.id == next.id && job?.running == true && next.status == "done"
        job = next
        jobs = [next] + jobs.filter { $0.id != next.id }
        if next.status == "done" || next.status == "applied" { selected = [] }
        if finished { notice = "记忆整理预览已生成" }
    }

    func select(_ id: String) {
        guard let next = jobs.first(where: { $0.id == id }) else { return }
        job = next
        selected = []
        error = nil
        pollError = nil
        conflict = nil
    }

    /// Follows a background job until it leaves the queue.
    func poll() async {
        while let current = job, current.running, !Task.isCancelled {
            try? await Task.sleep(for: .milliseconds(800))
            if Task.isCancelled { return }
            do {
                accept(try await api.memoryJob(current.id))
                pollError = nil
            } catch {
                if isCancellation(error) { return }
                pollError = settingsErrorText(error)
                return
            }
        }
    }

    func startPreview() async {
        guard !busy else { return }
        busy = true
        error = nil
        pollError = nil
        conflict = nil
        notice = nil
        do { accept(try await api.previewConsolidation(scope: scope)) } catch { self.error = settingsErrorText(error) }
        busy = false
    }

    func retry() async {
        guard let job, !busy else { return }
        busy = true
        error = nil
        pollError = nil
        conflict = nil
        do { accept(try await api.retryMemoryJob(job.id)) } catch { self.error = settingsErrorText(error) }
        busy = false
    }

    func apply() async {
        guard let job, job.status == "done", !busy, !selected.isEmpty else { return }
        busy = true
        error = nil
        conflict = nil
        let ids = job.operations.map(\.id).filter(selected.contains)
        do {
            let next = try await api.applyConsolidation(job.id, operations: ids)
            accept(next)
            notice = "已应用 \(next.result?.appliedOperationIds?.count ?? ids.count) 项记忆整理操作"
            changed()
        } catch let failure as APIError where failure.status == 409 {
            selected = []
            conflict = "记忆在预览后已发生变化，旧预览不会应用。正在刷新整理预览…"
            changed()
            do {
                accept(try await api.previewConsolidation(scope: scope))
                conflict = "记忆在预览后已发生变化。已刷新整理预览，请重新检查并勾选操作。"
            } catch { self.error = "预览刷新失败：" + settingsErrorText(error) }
        } catch { self.error = "应用失败：" + settingsErrorText(error) }
        busy = false
    }
}

private struct MemoryConsolidation: View {
    @State private var model: MemoryConsolidationModel
    @State private var confirming = false
    let close: () -> Void

    init(api: APIClient, close: @escaping () -> Void, changed: @escaping () -> Void) {
        _model = State(initialValue: MemoryConsolidationModel(api: api, changed: changed))
        self.close = close
    }

    var body: some View {
        @Bindable var model = model
        let running = model.job?.running == true
        VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 4) {
                Text("AI 整理记忆").font(.title3.weight(.semibold))
                Text("先预览可审计建议，再由你勾选并确认应用。整理过程不会自动改写记忆。").font(.callout).foregroundStyle(.secondary)
                HStack {
                    Picker("整理范围", selection: $model.scope) { ForEach(MemoryText.consolidationScopes, id: \.id) { Text($0.label).tag($0.id) } }.fixedSize()
                    if !model.jobs.isEmpty {
                        Picker("整理记录", selection: Binding(get: { model.job?.id ?? "" }, set: { model.select($0) })) {
                            ForEach(model.jobs) { Text("\(MemoryText.jobStatus[$0.status] ?? $0.status) · \(TaskTime.short($0.id))").tag($0.id) }
                        }
                        .fixedSize()
                    }
                    Spacer()
                }
                .disabled(model.busy || running)
                .padding(.top, 6)
            }
            .padding(16).frame(maxWidth: .infinity, alignment: .leading)
            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 12) { content }
                    .padding(16).frame(maxWidth: .infinity, alignment: .leading)
            }
            Divider()
            HStack {
                if let job = model.job, job.status == "done", !job.operations.isEmpty {
                    Text("仅应用勾选操作；合并/提升会校验所有来源记忆，归档不会删除内容。").font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                Button("关闭", role: .cancel, action: close).keyboardShortcut(.cancelAction)
                if let job = model.job, job.status == "done", !job.operations.isEmpty {
                    Button(model.busy ? "正在应用…" : "应用所选 \(model.selected.count) 项") { confirming = true }
                        .buttonStyle(.borderedProminent).disabled(model.busy || model.selected.isEmpty)
                }
            }
            .padding(12)
        }
        .frame(width: 680, height: 620)
        .task(id: model.scope) { await model.loadJobs() }
        .task(id: (model.job?.id ?? "") + (running ? ":running" : "")) { await model.poll() }
        .confirmationDialog("应用 \(model.selected.count) 项记忆整理？", isPresented: $confirming, titleVisibility: .visible) {
            Button("确认应用", role: .destructive) { Task { await model.apply() } }
            Button("取消", role: .cancel) {}
        } message: {
            Text("将修改、合并、提升或归档所选记忆，并保留审计结果。软归档内容仍可在「已归档」中恢复；若记忆在预览后发生变化，本次应用会安全拒绝。")
        }
    }

    @ViewBuilder private var content: some View {
        if let notice = model.notice { SettingsBanner(kind: .notice, text: notice) }
        if let error = model.error { SettingsBanner(kind: .error, text: error) }
        if let error = model.pollError { SettingsBanner(kind: .error, text: "整理状态读取失败：" + error) { model.pollError = nil; Task { await model.poll() } } }
        if let conflict = model.conflict { SettingsBanner(kind: .error, text: conflict) }
        if model.loading {
            ProgressView("正在加载整理记录…").frame(maxWidth: .infinity).padding(.vertical, 40)
        } else if let job = model.job {
            jobView(job)
        } else if let error = model.listError {
            ContentUnavailableView {
                Label("整理记录加载失败", systemImage: "exclamationmark.triangle")
            } description: { Text(error + "。请检查服务连接后重试。") } actions: { Button("重新加载整理记录") { Task { await model.loadJobs() } } }
            .frame(maxWidth: .infinity)
        } else {
            ContentUnavailableView {
                Label("还没有整理预览", systemImage: "sparkles")
            } description: {
                Text("AI 会扫描重复、过长、可提升或长期未命中的记忆，只生成可审计建议，不会自动修改。")
            } actions: {
                Button(model.busy ? "正在创建…" : "生成整理预览") { Task { await model.startPreview() } }.buttonStyle(.borderedProminent).disabled(model.busy)
            }
            .frame(maxWidth: .infinity)
        }
    }

    @ViewBuilder private func jobView(_ job: MemoryJob) -> some View {
        HStack {
            SettingsChip(MemoryText.jobStatus[job.status] ?? job.status, tint: job.status == "failed" ? .red : job.status == "applied" ? .green : .accentColor)
            Text(TaskTime.short(job.id)).font(.caption.monospaced()).foregroundStyle(.secondary).help(job.id)
            Text("尝试 \(job.attempts) 次").font(.caption).foregroundStyle(.secondary)
            Spacer()
            if job.status == "done" { Button("重新生成预览") { Task { await model.startPreview() } }.disabled(model.busy) }
            if job.status == "applied" { Button("生成新预览") { Task { await model.startPreview() } }.disabled(model.busy) }
        }
        if job.running {
            HStack(spacing: 10) {
                ProgressView().controlSize(.small)
                VStack(alignment: .leading) {
                    Text(job.status == "pending" ? "整理任务排队中" : "AI 正在分析记忆").fontWeight(.medium)
                    Text("任务在后台运行，关闭此窗口不会中断；稍后可从整理记录继续查看。").font(.callout).foregroundStyle(.secondary)
                }
            }
        }
        if job.status == "failed" {
            SettingsBanner(kind: .error, text: "整理失败：" + (job.lastError?.isEmpty == false ? job.lastError! : "未知错误"))
            Text("已尝试 \(job.attempts) 次" + (job.attempts >= 3 ? "，达到自动尝试上限。" : "，可重试当前任务。")).font(.callout).foregroundStyle(.secondary)
            HStack {
                if job.attempts < 3 { Button("重试任务") { Task { await model.retry() } }.buttonStyle(.borderedProminent) }
                Button("重新生成预览") { Task { await model.startPreview() } }
            }
            .disabled(model.busy)
        }
        if job.status == "done" {
            let operations = job.operations
            if operations.isEmpty {
                Label("没有发现需要整理的记忆。当前记忆已较为精简，或没有满足重复、压缩、提升与归档条件的条目。", systemImage: "checkmark.circle").foregroundStyle(.secondary)
            } else {
                let all = model.selected.count == operations.count
                HStack {
                    Text("共 \(operations.count) 项建议 · 已选 \(model.selected.count) 项").font(.callout).foregroundStyle(.secondary)
                    Spacer()
                    Button(all ? "取消全选" : "全选") { model.selected = all ? [] : Set(operations.map(\.id)) }.disabled(model.busy)
                }
                ForEach(operations) { operation in
                    HStack(alignment: .top, spacing: 8) {
                        Toggle("选择操作 " + operation.id, isOn: Binding(get: { model.selected.contains(operation.id) }, set: { on in
                            if on { model.selected.insert(operation.id) } else { model.selected.remove(operation.id) }
                        }))
                        .toggleStyle(.checkbox).labelsHidden().disabled(model.busy)
                        MemoryOperationView(operation: operation)
                    }
                }
            }
        }
        if job.status == "applied" {
            if let result = job.result {
                Label("已应用 \(result.appliedOperationIds?.count ?? 0) 项操作 · \(SettingsFormat.timestamp(result.appliedAt))", systemImage: "checkmark.circle").foregroundStyle(.green)
                ForEach(result.operations ?? []) { MemoryOperationView(operation: $0) }
            } else {
                SettingsBanner(kind: .error, text: "整理结果缺失，请重新加载整理记录。")
            }
        }
    }
}

private struct MemoryOperationView: View {
    let operation: MemoryOperation

    var body: some View {
        SettingsCard {
            SettingsFlowLayout(spacing: 6) {
                SettingsChip(MemoryText.operations[operation.type] ?? operation.type, tint: operation.type == "archive" ? .orange : .accentColor)
                Text(TaskTime.short(operation.memoryId)).font(.caption.monospaced()).foregroundStyle(.secondary).help(operation.memoryId)
                if let kind = operation.kind, !kind.isEmpty { SettingsChip(MemoryText.kind(kind)) }
                if let scope = operation.scope, !scope.isEmpty { SettingsChip(scope == "global" ? "全局" : "当前项目") }
                if let pinned = operation.pinned { SettingsChip(pinned ? "置顶" : "取消置顶") }
            }
            if let reason = operation.reason, !reason.isEmpty { Text(reason).font(.callout).foregroundStyle(.secondary) }
            HStack(alignment: .top, spacing: 10) {
                side("修改前", operation.before ?? "")
                side("修改后", operation.type == "archive" && (operation.after ?? "").isEmpty ? "软归档：内容保留，但从默认列表与召回中隐藏。" : operation.after ?? "")
            }
            let sources = operation.sourceMemoryIds ?? []
            if !sources.isEmpty {
                Text("关联来源（应用时一并校验）").font(.caption.weight(.semibold))
                ForEach(sources, id: \.self) { id in
                    VStack(alignment: .leading, spacing: 1) {
                        Text(id).font(.caption.monospaced()).foregroundStyle(.secondary)
                        if let before = operation.sourceBefores?[id], !before.isEmpty { Text(before).font(.callout) }
                    }
                }
            }
        }
    }

    private func side(_ title: String, _ text: String) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(title).font(.caption.weight(.semibold)).foregroundStyle(.secondary)
            Text(text).font(.callout).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading).padding(8)
                .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 6))
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
