import Observation
import SwiftUI
import UniformTypeIdentifiers

enum SkillEditorTarget: Identifiable {
    case new
    case imported(String)
    case edit(SkillDocument)

    var id: String {
        switch self {
        case .new: return "new"
        case .imported: return "import"
        case .edit(let doc): return doc.scope + "/" + doc.name
        }
    }
}

@MainActor
@Observable
final class SkillsModel {
    let api: APIClient
    var rows: [ScopedSkill] = []
    var loading = true
    var listError: String?
    var busy = false
    var notice: String?
    var error: String?

    init(api: APIClient) { self.api = api }

    func load() async {
        loading = true
        do { rows = try await api.skillDefinitions(); listError = nil }
        catch { if !isCancellation(error) { listError = settingsErrorText(error) } }
        loading = false
    }

    func open(_ row: ScopedSkill) async -> SkillDocument? {
        notice = nil
        error = nil
        busy = true
        defer { busy = false }
        do { return try await api.skillDocument(row) } catch { self.error = settingsErrorText(error); return nil }
    }

    func importFile(_ url: URL) -> String? {
        notice = nil
        error = nil
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        do {
            let file = try FileHandle(forReadingFrom: url)
            defer { try? file.close() }
            let data = try file.read(upToCount: 65537) ?? Data()
            guard data.count <= 65536 else { throw APIError(status: 0, message: "SKILL.md 不能超过 64 KiB") }
            guard let content = String(data: data, encoding: .utf8) else { throw APIError(status: 0, message: "SKILL.md 不是有效的 UTF-8 文本") }
            return content
        } catch { self.error = settingsErrorText(error); return nil }
    }

    func done(_ message: String) async {
        notice = message
        NotificationCenter.default.post(name: .skillCatalogChanged, object: nil)
        await load()
    }
}

extension Notification.Name {
    /// Posted after skills are created, changed or removed so pickers can reread the catalog.
    static let skillCatalogChanged = Notification.Name("CloudHarnessSkillsChanged")
}

struct SkillsPane: View {
    @State private var model: SkillsModel
    @State private var query = ""
    @State private var editor: SkillEditorTarget?
    @State private var discovering = false
    @State private var importing = false

    init(store: WorkspaceStore) { _model = State(initialValue: SkillsModel(api: store.api)) }

    private func discover() {
        model.notice = nil
        model.error = nil
        discovering = true
    }

    private var filtered: [ScopedSkill] {
        let text = query.trimmingCharacters(in: .whitespaces).lowercased()
        return text.isEmpty ? model.rows : model.rows.filter { ($0.name + " " + ($0.description ?? "")).lowercased().contains(text) }
    }

    var body: some View {
        SettingsPage(search: model.rows.isEmpty ? nil : $query, prompt: "搜索技能", actions: {
            SettingsHeaderButton("刷新", systemImage: "arrow.clockwise", help: "刷新（⌘R）") { Task { await model.load() } }
                .disabled(model.busy || model.loading)
                .keyboardShortcut("r")
            if !model.rows.isEmpty || model.listError != nil {
                SettingsHeaderButton("发现技能", systemImage: "globe", help: "在 ClawHub 中发现技能", action: discover)
                    .disabled(model.busy)
                Menu {
                    Button("新建技能") { begin(.new) }.keyboardShortcut("n", modifiers: [.command, .shift])
                    Button("导入 SKILL.md…") { importing = true }
                } label: {
                    Image(systemName: "plus")
                        .font(.system(size: 12, weight: .medium))
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 28)
                        .contentShape(Rectangle())
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .disabled(model.busy)
                .accessibilityLabel("新建或导入技能")
                .help("新建或导入技能")
            }
        }) {
            if let error = model.error { SettingsBanner(kind: .error, text: error) }
            if let notice = model.notice { SettingsBanner(kind: .notice, text: notice) }
            if model.loading && model.rows.isEmpty {
                ProgressView("正在读取技能…").frame(maxWidth: .infinity).padding(.vertical, 40)
            } else if let error = model.listError {
                SettingsBanner(kind: .error, text: error) { Task { await model.load() } }
            } else if model.rows.isEmpty {
                SettingsEmptyState(
                    title: "暂无技能",
                    systemImage: "wand.and.stars",
                    detail: "把常用指令保存为技能，在对话中输入 / 即可调用。"
                ) {
                    Button("新建技能") { begin(.new) }
                        .buttonStyle(.borderedProminent)
                        .keyboardShortcut("n", modifiers: [.command, .shift])
                    Button("导入技能") { importing = true }
                    Button("发现技能", action: discover)
                }
                .disabled(model.busy)
            } else {
                ForEach(["project", "global"], id: \.self) { scope in
                    let rows = filtered.filter { $0.scope == scope }
                    if !rows.isEmpty {
                        SettingsSectionTitle(SkillScope.label(scope) + "技能")
                        SettingsCard {
                            ForEach(rows) { row in
                                Button { open(row) } label: { SkillRow(row: row) }
                                    .buttonStyle(.plain).disabled(model.busy)
                                    .accessibilityLabel("打开\(SkillScope.label(row.scope))技能 \(row.name)")
                                    .help("在对话中输入 / 选择技能。项目技能优先于同名全局技能。")
                                if row.id != rows.last?.id { Divider() }
                            }
                        }
                    }
                }
                if filtered.isEmpty { ContentUnavailableView.search(text: query).frame(maxWidth: .infinity) }
            }
        }
        .task { await model.load() }
        .fileImporter(isPresented: $importing, allowedContentTypes: [UTType(filenameExtension: "md") ?? .plainText, .plainText]) { result in
            if case .success(let url) = result, let content = model.importFile(url) { editor = .imported(content) }
        }
        .sheet(item: $editor) { target in
            SkillEditor(target: target, api: model.api, cancel: {
                editor = nil
                Task { await model.load() }
            }, done: { message in
                editor = nil
                Task { await model.done(message) }
            })
        }
        .sheet(isPresented: $discovering) {
            CatalogBrowser(kind: .skills, api: model.api, close: { discovering = false }, done: { message in
                discovering = false
                Task { await model.done(message) }
            })
        }
    }

    private func begin(_ target: SkillEditorTarget) {
        model.notice = nil
        model.error = nil
        editor = target
    }

    private func open(_ row: ScopedSkill) {
        Task { if let doc = await model.open(row) { editor = .edit(doc) } }
    }
}

private struct SkillRow: View {
    let row: ScopedSkill

    var body: some View {
        HStack(alignment: .firstTextBaseline) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(row.name).fontWeight(.medium)
                    if !row.effective { SettingsChip("被项目覆盖", tint: .orange) }
                }
                if let text = row.description, !text.isEmpty { Text(text).font(.callout).foregroundStyle(.secondary).lineLimit(2) }
            }
            Spacer()
            Image(systemName: "chevron.right").font(.caption).foregroundStyle(.tertiary)
        }
        .contentShape(Rectangle())
    }
}

/// Sheet for creating, importing, editing or deleting one SKILL.md.
private struct SkillEditor: View {
    let target: SkillEditorTarget
    let api: APIClient
    let cancel: () -> Void
    let done: (String) -> Void

    @State private var scope: String
    @State private var name: String
    @State private var description: String
    @State private var bodyText: String
    @State private var header = ""
    @State private var review = false
    @State private var confirming = false
    @State private var busy = false
    @State private var error: String?

    init(target: SkillEditorTarget, api: APIClient, cancel: @escaping () -> Void, done: @escaping (String) -> Void) {
        self.target = target
        self.api = api
        self.cancel = cancel
        self.done = done
        var doc: SkillDocument?
        if case .edit(let value) = target { doc = value }
        let parts = doc.flatMap { $0.truncated ? nil : try? SkillText.split($0.content) }
        _scope = State(initialValue: doc?.scope ?? "project")
        _name = State(initialValue: doc?.name ?? "")
        _description = State(initialValue: doc?.description ?? "")
        _bodyText = State(initialValue: parts?.body ?? "")
        _header = State(initialValue: parts?.header ?? "")
    }

    private var doc: SkillDocument? { if case .edit(let value) = target { return value } else { return nil } }
    private var imported: String? { if case .imported(let content) = target { return content } else { return nil } }
    private var title: String { doc?.name ?? (imported != nil ? "导入 SKILL.md" : "新建技能") }

    private var valid: Bool {
        if doc?.truncated == true { return false }
        if imported != nil { return true }
        guard !description.trimmingCharacters(in: .whitespaces).isEmpty else { return false }
        if doc != nil { return true }
        return name.range(of: "^[A-Za-z0-9_-]+$", options: .regularExpression) != nil && !bodyText.isEmpty
    }

    var body: some View {
        VStack(spacing: 0) {
            if review, let doc, let origin = doc.origin {
                ScrollView {
                    VStack(alignment: .leading, spacing: 10) {
                        Text(doc.name).font(.title3.weight(.semibold))
                        Text("\(origin.owner)/\(origin.slug) · \(origin.version)").foregroundStyle(.secondary)
                        ClawHubReview(api: api, origin: origin, lockedScope: doc.scope, installedName: doc.name, done: done)
                    }
                    .padding(16).frame(maxWidth: .infinity, alignment: .leading)
                }
                Divider()
                HStack { Button("返回编辑") { review = false }; Spacer() }.padding(12)
            } else {
                form
                Divider()
                footer
            }
        }
        .workspaceSheet(width: 620, height: 600)
        .confirmationDialog("删除\(SkillScope.label(doc?.scope ?? "project"))技能 \(doc?.name ?? "") 的 SKILL.md？", isPresented: $confirming, titleVisibility: .visible) {
            Button("确认删除", role: .destructive) { Task { await remove() } }
            Button("取消删除", role: .cancel) {}
        } message: { Text("目录中的其他文件会保留。") }
    }

    @Environment(\.workspaceWindowSize) private var window

    private var form: some View {
        Form {
            Section(title) {
                if let origin = doc?.origin {
                    LabeledContent("ClawHub") {
                        HStack {
                            Text("\(origin.owner)/\(origin.slug) · \(origin.version) · \(doc?.modified == true ? "本地已修改" : "与发布版本一致")").foregroundStyle(.secondary)
                            Button("查看版本与更新") { review = true }
                        }
                    }
                }
                if imported == nil && doc?.truncated != true {
                    TextField("名称", text: $name, prompt: Text("review-code")).disabled(doc != nil).autocorrectionDisabled().formField("名称")
                }
                NativeChoice(title: "作用域", options: SkillScope.options, selection: $scope)
                .disabled(doc != nil)
            }
            if let doc, doc.truncated {
                Section("文件超过 64 KiB，以下为只读预览。请在磁盘上编辑或删除。") { SettingsCodeBlock(text: doc.content, maxHeight: 320) }
            } else if let imported {
                Section("文件内容") { SettingsCodeBlock(text: imported, maxHeight: 320) }
            } else {
                Section {
                    TextField("简介", text: $description, prompt: Text("简述技能用途")).formField("简介")
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Markdown 指令")
                        TextEditor(text: $bodyText)
                            .font(.body.monospaced())
                            .accessibilityLabel("Markdown 指令")
                            .multilineTextAlignment(.leading)
                            .frame(minHeight: max(130, min(600, window.height - 64) - 290))
                            .overlay(RoundedRectangle(cornerRadius: 5).strokeBorder(.separator))
                    }
                    if doc != nil, !header.isEmpty { DisclosureGroup("原始元数据") { SettingsCodeBlock(text: header) } }
                }
            }
        }
        .formStyle(.grouped)
        .disabled(busy)
    }

    private var footer: some View {
        HStack {
            if let doc, !doc.truncated { Button("删除", role: .destructive) { confirming = true }.disabled(busy) }
            if let error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red).font(.callout).lineLimit(3) }
            Spacer()
            Button(doc?.truncated == true ? "关闭" : "取消", role: .cancel, action: cancel).keyboardShortcut(.cancelAction)
            if doc?.truncated != true {
                Button(busy ? "正在保存…" : "保存技能") { Task { await save() } }.keyboardShortcut(.defaultAction).disabled(busy || !valid)
            }
        }
        .padding(12)
    }

    private func save() async {
        guard !busy, valid else { return }
        busy = true
        error = nil
        defer { busy = false }
        do {
            let saved: SkillDocument
            if let doc {
                let content = try SkillText.edit(doc.content, oldDescription: doc.description ?? "", description: description, body: bodyText)
                saved = try await api.updateSkill(doc, content: content)
            } else {
                saved = try await api.createSkill(scope: scope, content: imported ?? SkillText.new(name: name, description: description, body: bodyText))
            }
            done("已保存\(SkillScope.label(saved.scope))技能 \(saved.name)")
        } catch { self.error = settingsErrorText(error) }
    }

    private func remove() async {
        guard let doc, !busy else { return }
        busy = true
        error = nil
        defer { busy = false }
        do {
            try await api.removeSkill(doc)
            done("已删除\(SkillScope.label(doc.scope))技能 \(doc.name)")
        } catch { self.error = settingsErrorText(error) }
    }
}
