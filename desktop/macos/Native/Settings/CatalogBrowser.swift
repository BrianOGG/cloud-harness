import SwiftUI

enum CatalogKind {
    case skills, mcp
    var path: String { self == .skills ? "skills" : "mcp" }
    var source: String { self == .skills ? "ClawHub" : "MCP Registry" }
    var title: String { self == .skills ? "发现技能" : "发现 MCP 服务" }
    var topics: [String] { self == .skills ? ["Markdown", "Git", "写作"] : ["Context7", "GitHub", "filesystem"] }
}

/// Sheet that searches ClawHub or the MCP Registry and drills into one entry.
struct CatalogBrowser: View {
    let kind: CatalogKind
    let api: APIClient
    var canEdit = true
    let close: () -> Void
    var configure: (String, String) -> Void = { _, _ in }
    let done: (String) -> Void

    private struct Search: Hashable { var query: String; var cursors: [String]; var attempt = 0 }

    @State private var draft = ""
    @State private var search: Search
    @State private var page: CatalogPage?
    @State private var error: String?
    @State private var path: [CatalogEntry] = []

    init(kind: CatalogKind, api: APIClient, canEdit: Bool = true, close: @escaping () -> Void,
         configure: @escaping (String, String) -> Void = { _, _ in }, done: @escaping (String) -> Void) {
        self.kind = kind
        self.api = api
        self.canEdit = canEdit
        self.close = close
        self.configure = configure
        self.done = done
        _search = State(initialValue: Search(query: kind.topics[0], cursors: []))
    }

    var body: some View {
        NavigationStack(path: $path) {
            results
                .navigationDestination(for: CatalogEntry.self) { detail($0) }
                .toolbar { ToolbarItem(placement: .cancellationAction) { Button("关闭", action: close) } }
        }
        .workspaceSheet(width: 640, height: 560)
        .task(id: search) { await load() }
    }

    private func run(_ query: String, cursors: [String] = []) {
        let term = query.trimmingCharacters(in: .whitespaces)
        guard !term.isEmpty else { return }
        draft = term
        page = nil
        error = nil
        search = Search(query: term, cursors: cursors, attempt: search.attempt + 1)
    }

    private func load() async {
        do {
            let result = try await api.catalog(kind.path, query: search.query, cursor: search.cursors.last)
            if !Task.isCancelled { page = result; error = nil }
        } catch {
            if isCancellation(error) || Task.isCancelled { return }
            page = nil
            self.error = settingsErrorText(error)
        }
    }

    private var results: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .firstTextBaseline) {
                    Text(kind.title).font(.headline).accessibilityAddTraits(.isHeader)
                    Text(kind.source).font(.callout).foregroundStyle(.secondary)
                }
                HStack {
                    TextField("搜索 " + kind.source, text: $draft, prompt: Text(kind == .skills ? "搜索技能名称或用途" : "搜索服务名称"))
                        .textFieldStyle(.roundedBorder).onSubmit { run(draft) }
                        .onChange(of: draft) { _, value in if value.count > 80 { draft = String(value.prefix(80)) } }
                    Button("搜索") { run(draft) }.disabled(draft.trimmingCharacters(in: .whitespaces).isEmpty).keyboardShortcut(.defaultAction)
                }
                HStack(spacing: 6) {
                    Text("探索").font(.caption).foregroundStyle(.secondary)
                    ForEach(kind.topics, id: \.self) { term in
                        Button(term) { run(term) }.buttonStyle(.bordered).controlSize(.small)
                            .tint(search.query == term ? .accentColor : nil)
                    }
                }
            }
            .padding(14)
            Divider()
            if let error {
                ContentUnavailableView {
                    Label("搜索失败", systemImage: "exclamationmark.triangle")
                } description: { Text(error) } actions: { Button("重新搜索") { run(search.query, cursors: search.cursors) } }
            } else if let page {
                let items = page.items ?? []
                if items.isEmpty {
                    ContentUnavailableView.search(text: search.query)
                } else {
                    List(items) { entry in
                        NavigationLink(value: entry) {
                            HStack {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(entry.heading).fontWeight(.medium)
                                    Text(entry.identity + (entry.version?.isEmpty == false ? " · " + entry.version! : "")).font(.caption).foregroundStyle(.secondary)
                                    if let text = entry.description, !text.isEmpty { Text(text).font(.callout).foregroundStyle(.secondary).lineLimit(2) }
                                }
                                Spacer(minLength: 6)
                                Image(systemName: "chevron.right").font(.caption).foregroundStyle(.secondary)
                                    .accessibilityHidden(true)
                            }
                            .padding(.vertical, 2)
                        }
                    }
                    .listStyle(.inset)
                }
                if !search.cursors.isEmpty || page.nextCursor != nil {
                    Divider()
                    HStack {
                        Button("上一页") { run(search.query, cursors: Array(search.cursors.dropLast())) }.disabled(search.cursors.isEmpty)
                        Button("下一页") { if let next = page.nextCursor { run(search.query, cursors: search.cursors + [next]) } }.disabled(page.nextCursor == nil)
                        Spacer()
                    }
                    .padding(10)
                }
            } else {
                ProgressView("正在搜索 \(kind.source)…").frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
    }

    private func detail(_ item: CatalogEntry) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                HStack(spacing: 10) {
                    Text(item.identity).foregroundStyle(.secondary)
                    if let version = item.version, !version.isEmpty { Text(version).foregroundStyle(.secondary) }
                    if let source = item.source { Link("查看来源", destination: source) }
                }
                .font(.callout)
                if let text = item.description, !text.isEmpty { Text(text).textSelection(.enabled) }
                Divider()
                if kind == .skills, let origin = item.origin {
                    if origin.version.isEmpty { Text("目录未提供可导入的版本，请查看来源。").foregroundStyle(.secondary) }
                    else { ClawHubReview(api: api, origin: origin, done: done) }
                }
                if kind == .mcp {
                    let remotes = item.remotes ?? [], packages = item.packages ?? [], notes = item.notes ?? []
                    ForEach(remotes, id: \.self) { url in
                        HStack {
                            Text(url).font(.callout.monospaced()).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                            Spacer()
                            Button("配置连接") { configure(item.name, url) }.buttonStyle(.borderedProminent).disabled(!canEdit)
                        }
                    }
                    if !packages.isEmpty { Text("本地安装包 · " + packages.joined(separator: "、") + "。请按来源说明在本地配置。") }
                    ForEach(notes, id: \.self) { Text($0) }
                    if remotes.isEmpty && packages.isEmpty && notes.isEmpty { Text("请查看来源了解配置方式。").foregroundStyle(.secondary) }
                    if !canEdit && !remotes.isEmpty { Text("请从本机回环地址打开，或启用 HTTP 令牌后配置服务。").foregroundStyle(.secondary) }
                }
            }
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .navigationTitle(item.heading)
    }
}

/// Reviews the files of one published ClawHub version before importing or updating it.
struct ClawHubReview: View {
    let api: APIClient
    let origin: SkillOrigin
    var lockedScope: String?
    var installedName: String?
    let done: (String) -> Void

    private struct Target: Hashable { var version: String; var scope: String; var attempt = 0 }

    @State private var scope: String
    @State private var version: String
    @State private var draft: String
    @State private var attempt = 0
    @State private var checking = false
    @State private var notice: String?
    @State private var preview: SkillPreview?
    @State private var error: String?
    @State private var busy = false

    init(api: APIClient, origin: SkillOrigin, lockedScope: String? = nil, installedName: String? = nil, done: @escaping (String) -> Void) {
        self.api = api
        self.origin = origin
        self.lockedScope = lockedScope
        self.installedName = installedName
        self.done = done
        _scope = State(initialValue: lockedScope ?? "project")
        _version = State(initialValue: origin.version)
        _draft = State(initialValue: origin.version)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 10, verticalSpacing: 8) {
                GridRow {
                    Text("作用域")
                    Picker("作用域", selection: $scope) {
                        ForEach(SkillScope.options, id: \.id) { Text($0.label).tag($0.id) }
                    }
                    .labelsHidden().fixedSize().disabled(lockedScope != nil)
                }
                GridRow {
                    Text("确切版本")
                    HStack {
                        TextField("确切版本", text: $draft).labelsHidden().frame(width: 180).disabled(checking).onSubmit(applyDraft)
                        if draft != version { Button("预览版本", action: applyDraft).disabled(draft.trimmingCharacters(in: .whitespaces).isEmpty) }
                        if installedName != nil { Button(checking ? "正在检查…" : "检查最新版本") { Task { await checkLatest() } }.disabled(checking) }
                    }
                }
            }
            if let notice { Text(notice).font(.callout).foregroundStyle(.secondary) }
            if !checking && draft == version { review }
        }
        .task(id: Target(version: version, scope: scope, attempt: attempt)) { await load() }
    }

    private func applyDraft() {
        let text = draft.trimmingCharacters(in: .whitespaces)
        guard !text.isEmpty else { return }
        draft = String(text.prefix(128))
        version = draft
        notice = nil
    }

    private func checkLatest() async {
        checking = true
        notice = nil
        do {
            let latest = try await api.latestSkillVersion(origin)
            draft = latest
            version = latest
            if latest == origin.version { notice = "已安装目录中的最新版本。" }
        } catch { notice = settingsErrorText(error) }
        checking = false
    }

    private func load() async {
        preview = nil
        error = nil
        do {
            let result = try await api.skillPreview(origin, version: version, scope: scope)
            if !Task.isCancelled { preview = result }
        } catch { if !isCancellation(error) && !Task.isCancelled { self.error = settingsErrorText(error) } }
    }

    private func apply(manual: Bool) async {
        guard let plan = preview?.plan, !busy else { return }
        busy = true
        defer { busy = false }
        do {
            if manual {
                guard let content = preview?.content, plan.manualImport == true else { return }
                _ = try await api.createSkill(scope: scope, content: content)
            } else {
                try await api.installSkill(origin, version: version, scope: scope, plan: plan)
            }
            done("已保存\(SkillScope.label(scope))技能 \(plan.name)")
        } catch { self.error = settingsErrorText(error) }
    }

    @ViewBuilder private var review: some View {
        if let error {
            SettingsBanner(kind: .error, text: error)
            Button("重新预览") { attempt += 1 }
        } else if let preview {
            let plan = preview.plan
            let files = preview.files ?? []
            let renamed = installedName != nil && (plan?.name != installedName || plan?.installed == nil)
            let reason = [preview.reason, plan?.reason].compactMap { $0 }.first { !$0.isEmpty } ?? (renamed ? "此版本不再对应当前安装的技能，请返回目录查看。" : "")
            if let installed = plan?.installed { Text("已安装 \(installed.owner)/\(installed.slug) · \(installed.version)").font(.callout) }
            if !reason.isEmpty { Text(reason).font(.callout).foregroundStyle(.orange) }
            DisclosureGroup("版本文件（\(files.count)）") { SettingsCodeBlock(text: files.joined(separator: "\n")) }
            if let content = preview.content, !content.isEmpty { DisclosureGroup("查看 SKILL.md") { SettingsCodeBlock(text: content) } }
            ForEach(plan?.changes ?? []) { change in
                DisclosureGroup(change.action + " · " + change.path) {
                    VStack(alignment: .leading, spacing: 4) {
                        if let digest = change.oldSha256, !digest.isEmpty {
                            Text("当前 · " + digest).font(.caption).foregroundStyle(.secondary)
                            SettingsCodeBlock(text: change.before ?? "")
                        }
                        if let digest = change.sha256, !digest.isEmpty {
                            Text("发布 · " + digest).font(.caption).foregroundStyle(.secondary)
                            SettingsCodeBlock(text: change.after ?? "")
                        }
                    }
                }
            }
            if let plan {
                if plan.manualImport == true, installedName == nil, plan.installed == nil, preview.content?.isEmpty == false, files == ["SKILL.md"] {
                    HStack {
                        Button("作为手动技能导入") { Task { await apply(manual: true) } }.disabled(busy)
                        Text("仅保存 SKILL.md，不跟踪版本。").font(.caption).foregroundStyle(.secondary)
                    }
                }
                if reason.isEmpty {
                    if plan.digest == plan.revision { Text("已安装此版本。").foregroundStyle(.secondary) }
                    else {
                        Button(busy ? "正在保存…" : plan.installed != nil ? "确认更新" : "导入技能") { Task { await apply(manual: false) } }
                            .buttonStyle(.borderedProminent).disabled(busy)
                    }
                }
            }
        } else {
            ProgressView("正在核对版本文件…").controlSize(.small)
        }
    }
}

struct SettingsCodeBlock: View {
    let text: String
    var maxHeight: CGFloat = 220

    var body: some View {
        ScrollView {
            Text(text).font(.callout.monospaced()).textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading).padding(8)
        }
        .frame(maxHeight: maxHeight)
        .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 6))
    }
}
