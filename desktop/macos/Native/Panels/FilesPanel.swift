import AppKit
import QuickLook
import SwiftUI
import UniformTypeIdentifiers

@MainActor
@Observable
final class FilesModel {
    enum Preview {
        case none, loading
        case text(WorkspaceFileContent)
        case image(NSImage, WorkspaceFileEntry)
        case other(WorkspaceFileEntry)
        case failed(String)
    }

    struct Row: Identifiable {
        let entry: WorkspaceFileEntry
        let depth: Int
        /// The folder this row is listed under; a linked folder repeats its target's paths.
        let parent: String
        var id: String { parent + "\u{0}" + entry.path }
    }

    let api: APIClient
    let session: String?
    var root = ""
    var children: [String: [WorkspaceFileEntry]] = [:]
    var expanded: Set<String> = []
    var selection: String?
    var search = ""
    var showHidden = false
    var preview = Preview.none
    var error: String?
    var progress: String?
    var quickLook: URL?
    @ObservationIgnored private var previewTask: Task<Void, Never>?
    @ObservationIgnored private var matches: [WorkspaceFileEntry] = []

    init(api: APIClient, session: String?) {
        self.api = api
        self.session = session
    }

    var searching: Bool { !search.trimmingCharacters(in: .whitespaces).isEmpty }

    var rows: [Row] {
        if searching { return (children["?"] ?? []).map { Row(entry: $0, depth: 0, parent: "?") } }
        var rows: [Row] = []
        // A symlinked folder lists its target's entries, so a path can come back as its own descendant.
        var open: Set<String> = []
        func walk(_ directory: String, _ depth: Int) {
            guard open.insert(directory).inserted else { return }
            defer { open.remove(directory) }
            for entry in children[directory] ?? [] {
                rows.append(Row(entry: entry, depth: depth, parent: directory))
                if entry.isDir, expanded.contains(entry.path) { walk(entry.path, depth + 1) }
            }
        }
        walk("", 0)
        return rows
    }

    func entry(_ path: String?) -> WorkspaceFileEntry? {
        guard let path else { return nil }
        for list in children.values { if let found = list.first(where: { $0.path == path }) { return found } }
        return nil
    }

    /// Directory that new folders and uploads go into: the selected folder, or the selected file's folder.
    var targetDirectory: String {
        guard let entry = entry(selection) else { return "" }
        return entry.isDir ? entry.path : Self.parent(entry.path)
    }

    static func parent(_ path: String) -> String {
        path.contains("/") ? (path as NSString).deletingLastPathComponent : ""
    }

    static func join(_ directory: String, _ name: String) -> String {
        directory.isEmpty ? name : directory + "/" + name
    }

    func reload() async {
        do {
            if searching {
                children["?"] = try await api.fileTree(session: session, path: "", search: search, showHidden: showHidden).entries
                return
            }
            for directory in [""] + expanded.sorted() {
                do {
                    let tree = try await api.fileTree(session: session, path: directory, showHidden: showHidden)
                    if directory.isEmpty { root = tree.workspace }
                    children[directory] = tree.entries
                } catch where !directory.isEmpty {
                    // The folder went away; forget it rather than failing the whole refresh.
                    expanded.remove(directory)
                    children[directory] = nil
                }
            }
            error = nil
        } catch { self.error = panelMessage(error) }
    }

    func toggle(_ entry: WorkspaceFileEntry) {
        if expanded.remove(entry.path) != nil { return }
        expanded.insert(entry.path)
        Task { await load(entry.path) }
    }

    private func load(_ directory: String) async {
        do { children[directory] = try await api.fileTree(session: session, path: directory, showHidden: showHidden).entries }
        catch { self.error = panelMessage(error) }
    }

    func showPreview() {
        previewTask?.cancel()
        guard let entry = entry(selection), !entry.isDir else { preview = .none; return }
        preview = .loading
        previewTask = Task {
            do {
                let result: Preview
                if entry.kind == "image" {
                    let data = try await api.fileData(session: session, path: entry.path)
                    result = NSImage(data: data).map { .image($0, entry) } ?? .other(entry)
                } else {
                    let file = try await api.fileContent(session: session, path: entry.path)
                    result = file.content != nil && file.binary != true ? .text(file) : .other(entry)
                }
                if !Task.isCancelled { preview = result }
            } catch {
                if !Task.isCancelled { preview = .failed(panelMessage(error)) }
            }
        }
    }

    func localURL(_ entry: WorkspaceFileEntry) -> URL? {
        root.isEmpty ? nil : URL(fileURLWithPath: root).appendingPathComponent(entry.path)
    }

    func reveal(_ entry: WorkspaceFileEntry?) {
        guard !root.isEmpty else { return }
        NSWorkspace.shared.activateFileViewerSelecting([entry.flatMap(localURL) ?? URL(fileURLWithPath: root, isDirectory: true)])
    }

    /// Quick Look reads the file on disk; the helper runs on this Mac, so the workspace path is local.
    func look(_ entry: WorkspaceFileEntry) {
        if let url = localURL(entry), FileManager.default.isReadableFile(atPath: url.path) {
            quickLook = url
            return
        }
        Task {
            do {
                let data = try await api.fileData(session: session, path: entry.path)
                let folder = FileManager.default.temporaryDirectory.appendingPathComponent("CloudHarnessPreview-" + UUID().uuidString, isDirectory: true)
                try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
                let url = folder.appendingPathComponent(entry.name)
                try data.write(to: url)
                quickLook = url
            } catch { self.error = panelMessage(error) }
        }
    }

    private func perform(_ work: () async throws -> Void) async {
        do {
            try await work()
            error = nil
        } catch { self.error = panelMessage(error) }
        await reload()
    }

    func makeFolder(_ name: String) async {
        let directory = targetDirectory
        await perform {
            try await api.makeDirectory(session: session, path: Self.join(directory, name))
            if !directory.isEmpty { expanded.insert(directory) }
        }
    }

    func rename(_ entry: WorkspaceFileEntry, to name: String) async {
        let target = Self.join(Self.parent(entry.path), name)
        guard target != entry.path else { return }
        await perform {
            // The server resolves a link and moves its target; rename the link itself instead.
            if let url = localURL(entry), (try? url.resourceValues(forKeys: [.isSymbolicLinkKey]))?.isSymbolicLink == true {
                try FileManager.default.moveItem(at: url, to: url.deletingLastPathComponent().appendingPathComponent(name))
            } else {
                try await api.renameFile(session: session, from: entry.path, to: target)
            }
            if selection == entry.path { selection = target }
        }
    }

    func delete(_ entry: WorkspaceFileEntry) async {
        await perform {
            // The server resolves a link and deletes its target; remove the link itself instead.
            if let url = localURL(entry), (try? url.resourceValues(forKeys: [.isSymbolicLinkKey]))?.isSymbolicLink == true {
                try FileManager.default.removeItem(at: url)
            } else {
                try await api.deleteFile(session: session, path: entry.path)
            }
            if selection == entry.path { selection = nil; preview = .none }
            expanded = expanded.filter { $0 != entry.path && !$0.hasPrefix(entry.path + "/") }
        }
    }

    func upload(_ urls: [URL], into directory: String? = nil) async {
        let directory = directory ?? targetDirectory
        var files: [(URL, String)] = []
        for url in urls {
            var isDirectory: ObjCBool = false
            guard FileManager.default.fileExists(atPath: url.path, isDirectory: &isDirectory) else { continue }
            if !isDirectory.boolValue { files.append((url, Self.join(directory, url.lastPathComponent))); continue }
            let base = url.deletingLastPathComponent().standardizedFileURL.path
            let walker = FileManager.default.enumerator(at: url, includingPropertiesForKeys: [.isRegularFileKey])
            while let item = walker?.nextObject() as? URL {
                guard (try? item.resourceValues(forKeys: [.isRegularFileKey]))?.isRegularFile == true else { continue }
                let relative = String(item.standardizedFileURL.path.dropFirst(base.count + 1))
                files.append((item, Self.join(directory, relative)))
            }
        }
        // The server trims the path it is given, so the conflict check must look at that same name.
        files = files.map { ($0.0, $0.1.trimmingCharacters(in: .whitespacesAndNewlines)) }
        // The upload truncates its destination, so a file dropped onto itself would be emptied.
        let rootURL = URL(fileURLWithPath: root, isDirectory: true)
        func destination(_ path: String) -> URL { rootURL.appendingPathComponent(path).standardizedFileURL.resolvingSymlinksInPath() }
        if !root.isEmpty { files.removeAll { $0.0.standardizedFileURL.resolvingSymlinksInPath() == destination($0.1) } }
        guard !files.isEmpty else { return }
        let existing = root.isEmpty ? [] : files.filter { FileManager.default.fileExists(atPath: destination($0.1).path) }
        if !existing.isEmpty {
            let alert = NSAlert()
            alert.alertStyle = .warning
            alert.messageText = existing.count == 1 ? "“\(existing[0].1)”已存在，要替换吗？" : "有 \(existing.count) 个文件已存在，要替换吗？"
            alert.informativeText = "替换后原有内容无法恢复。"
            alert.addButton(withTitle: "替换")
            alert.addButton(withTitle: "取消")
            guard alert.runModal() == .alertFirstButtonReturn else { return }
        }
        await perform {
            defer { progress = nil }
            for (index, file) in files.enumerated() {
                progress = "正在上传 \(index + 1)/\(files.count)：\(file.0.lastPathComponent)"
                try await api.uploadFile(session: session, from: file.0, to: file.1)
            }
            if !directory.isEmpty { expanded.insert(directory) }
        }
    }

    func chooseUploads() {
        let panel = NSOpenPanel()
        panel.prompt = "上传"
        panel.message = "选择要上传到工作区的文件或文件夹"
        panel.allowsMultipleSelection = true
        panel.canChooseDirectories = true
        guard panel.runModal() == .OK else { return }
        let urls = panel.urls
        Task { await upload(urls) }
    }

    func saveText(_ text: String, to entry: WorkspaceFileEntry) async throws {
        guard let data = text.data(using: .utf8) else { throw APIError(status: 0, message: "文本编码失败") }
        try await api.writeFile(session: session, path: entry.path, data: data)
    }

    func download(_ entry: WorkspaceFileEntry) {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = entry.name
        panel.prompt = "下载"
        panel.message = "选择保存位置"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        Task {
            do {
                let data = try await api.fileData(session: session, path: entry.path)
                try data.write(to: url, options: .atomic)
                error = nil
            } catch { self.error = panelMessage(error) }
        }
    }
}

/// Unsaved text editing belongs to the workspace workbench, not one SwiftUI
/// panel instance, so automatic layout hiding cannot discard it.
@MainActor
@Observable
final class FileEditorState {
    var editingPath: String?
    var sessionID: String?
    var draft = ""
    var saving = false

    func begin(path: String, session: String?, content: String) {
        editingPath = path
        sessionID = session
        draft = content
    }

    func clear() {
        editingPath = nil
        sessionID = nil
        draft = ""
        saving = false
    }
}

struct FilesPanel: View {
    @State private var model: FilesModel
    let attachments: AttachmentsModel
    let editor: FileEditorState
    @State private var naming: Naming?
    @State private var name = ""
    @State private var deleting: WorkspaceFileEntry?
    @State private var dropTarget = false

    private enum Naming: Identifiable {
        case folder
        case rename(WorkspaceFileEntry)
        var id: String { if case .rename(let entry) = self { entry.path } else { "" } }
    }

    init(api: APIClient, session: String?, attachments: AttachmentsModel, editor: FileEditorState) {
        _model = State(initialValue: FilesModel(api: api, session: session))
        self.attachments = attachments
        self.editor = editor
    }

    var body: some View {
        @Bindable var model = model
        VStack(spacing: 0) {
            HStack(spacing: 7) {
                TextField("搜索文件", text: $model.search)
                    .textFieldStyle(.roundedBorder)
                    .frame(minWidth: 90)
                Button("新建文件夹", systemImage: "folder.badge.plus") { name = ""; naming = .folder }
                    .labelStyle(.iconOnly).buttonStyle(.borderless).controlSize(.small)
                    .keyboardShortcut("n", modifiers: [.command, .shift]).help("新建文件夹（⇧⌘N）")
                Button("上传", systemImage: "square.and.arrow.up") { model.chooseUploads() }
                    .labelStyle(.iconOnly).buttonStyle(.borderless).controlSize(.small).help("上传文件或文件夹")
                Button("刷新", systemImage: "arrow.clockwise") { Task { await model.reload() } }
                    .labelStyle(.iconOnly).buttonStyle(.borderless).controlSize(.small)
                    .keyboardShortcut("r", modifiers: .command).help("刷新（⌘R）")
                Button("显示隐藏文件", systemImage: model.showHidden ? "eye" : "eye.slash") { model.showHidden.toggle() }
                    .labelStyle(.iconOnly).buttonStyle(.borderless).controlSize(.small)
                    .foregroundStyle(model.showHidden ? .primary : .secondary).help("显示隐藏文件")
            }
            .padding(.horizontal, 10).padding(.vertical, 7)
            .background(.bar)
            Divider()
            if let error = model.error { PanelError(message: error) { Task { await model.reload() } } }
            HSplitView {
                tree.frame(minWidth: 130, idealWidth: 180, maxWidth: 320)
                preview.frame(minWidth: 190, maxWidth: .infinity, maxHeight: .infinity)
            }
            if let progress = model.progress {
                HStack(spacing: 8) { ProgressView().controlSize(.small); Text(progress).font(.callout).lineLimit(1) ; Spacer() }
                    .padding(.horizontal, 12).padding(.vertical, 6).background(.bar)
            }
        }
        .task {
            await model.reload()
            if let editingPath = editor.editingPath, editor.sessionID == model.session, model.entry(editingPath) != nil {
                model.selection = editingPath
                model.showPreview()
            }
        }
        .task(id: model.search) {
            try? await Task.sleep(for: .milliseconds(200))
            if !Task.isCancelled { await model.reload() }
        }
        .onChange(of: model.selection) {
            if model.selection != editor.editingPath || editor.sessionID != model.session {
                editor.clear()
            }
            model.showPreview()
        }
        .onChange(of: model.showHidden) { Task { await model.reload() } }
        .quickLookPreview($model.quickLook)
        .alert(namingTitle, isPresented: Binding(get: { naming != nil }, set: { if !$0 { naming = nil } }), presenting: naming) { action in
            TextField("名称", text: $name)
            Button("取消", role: .cancel) {}
            Button(namingConfirm) {
                let value = name.trimmingCharacters(in: .whitespaces)
                guard !value.isEmpty, !value.contains("/") else { return }
                Task {
                    switch action {
                    case .folder: await model.makeFolder(value)
                    case .rename(let entry): await model.rename(entry, to: value)
                    }
                }
            }
        }
        .confirmationDialog("删除“\(deleting?.name ?? "")”？", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }), presenting: deleting) { entry in
            Button("删除", role: .destructive) { Task { await model.delete(entry) } }
        } message: { entry in
            Text(entry.isDir ? "文件夹及其全部内容将被删除，此操作无法撤销。" : "此操作无法撤销。")
        }
    }

    private var namingTitle: String { if case .rename = naming { "重新命名" } else { "新建文件夹" } }
    private var namingConfirm: String { if case .rename = naming { "重新命名" } else { "创建" } }

    private var tree: some View {
        @Bindable var model = model
        return List(selection: $model.selection) {
            ForEach(model.rows) { row in
                FileRow(row: row, expanded: model.expanded.contains(row.entry.path), searching: model.searching) { model.toggle(row.entry) }
                    .tag(row.entry.path)
                    .onDrop(of: [.fileURL], isTargeted: nil) { providers in
                        drop(providers, into: row.entry.isDir ? row.entry.path : FilesModel.parent(row.entry.path))
                    }
            }
        }
        .listStyle(.sidebar)
        .overlay {
            if model.rows.isEmpty, model.error == nil {
                ContentUnavailableView(model.searching ? "没有匹配的文件" : "工作区为空", systemImage: "folder",
                                       description: Text(model.searching ? "换个关键词试试。" : "把文件拖到这里即可上传。"))
            }
        }
        .overlay { if dropTarget { RoundedRectangle(cornerRadius: 6).strokeBorder(.tint, lineWidth: 2).padding(2) } }
        .onDrop(of: [.fileURL], isTargeted: $dropTarget) { drop($0, into: "") }
        // Menus and double-click live on the list: a gesture or menu on the row itself takes the click that selects it.
        .contextMenu(forSelectionType: String.self) { paths in
            if let entry = model.entry(paths.first) {
                menu(entry)
            } else {
                Button("新建文件夹…") { model.selection = nil; name = ""; naming = .folder }
                Button("上传…") { model.selection = nil; model.chooseUploads() }
                Button("在访达中显示工作区") { model.reveal(nil) }
            }
        } primaryAction: { paths in
            if let entry = model.entry(paths.first), entry.isDir, !model.searching { model.toggle(entry) }
        }
        .onDeleteCommand { deleting = model.entry(model.selection) }
        .onKeyPress(.space) {
            guard let entry = model.entry(model.selection), !entry.isDir else { return .ignored }
            model.look(entry)
            return .handled
        }
    }

    @ViewBuilder
    private func menu(_ entry: WorkspaceFileEntry) -> some View {
        if !entry.isDir {
            Button("快速查看") { model.look(entry) }
            Button("下载…") { model.download(entry) }
            Button("附加到消息") { attachments.addReference(entry.path) }
            Divider()
        }
        Button("在访达中显示") { model.reveal(entry) }
        Button("拷贝路径") {
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(entry.path, forType: .string)
        }
        Divider()
        Button("新建文件夹…") { model.selection = entry.path; name = ""; naming = .folder }
        Button("上传到此处…") { model.selection = entry.path; model.chooseUploads() }
        Button("重新命名…") { name = entry.name; naming = .rename(entry) }
        Divider()
        Button("删除…", role: .destructive) { deleting = entry }
    }

    private func drop(_ providers: [NSItemProvider], into directory: String) -> Bool {
        let group = DispatchGroup()
        let collected = DroppedURLs()
        for provider in providers where provider.canLoadObject(ofClass: URL.self) {
            group.enter()
            _ = provider.loadObject(ofClass: URL.self) { url, _ in
                if let url { collected.append(url) }
                group.leave()
            }
        }
        group.notify(queue: .main) {
            let urls = collected.values
            Task { @MainActor in await model.upload(urls, into: directory) }
        }
        return !providers.isEmpty
    }

    private func saveEdit(_ file: WorkspaceFileContent) {
        guard let entry = model.entry(file.path) else { return }
        editor.saving = true
        Task {
            do {
                try await model.saveText(editor.draft, to: entry)
                editor.clear()
                model.showPreview()
            } catch { model.error = panelMessage(error) }
            editor.saving = false
        }
    }

    @ViewBuilder
    private var preview: some View {
        switch model.preview {
        case .none:
            ContentUnavailableView("选择文件以预览", systemImage: "doc.text.magnifyingglass", description: Text("按空格键可用“快速查看”打开所选文件。"))
        case .loading:
            ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
        case .failed(let message):
            ContentUnavailableView("无法预览", systemImage: "exclamationmark.triangle", description: Text(message))
        case .text(let file):
            VStack(spacing: 0) {
                header(file.name, detail: Self.size(file.size) + (file.truncated == true ? " · 仅显示开头部分" : ""), entry: model.entry(file.path))
                HStack(spacing: 8) {
                    if editor.editingPath == file.path {
                        Button(editor.saving ? "正在保存…" : "保存") { saveEdit(file) }
                            .buttonStyle(.borderedProminent).disabled(editor.saving || file.truncated == true)
                        Button("取消编辑") { editor.clear() }.disabled(editor.saving)
                    } else {
                        Button("编辑") {
                            editor.begin(path: file.path, session: model.session, content: file.content ?? "")
                        }
                        .disabled(file.truncated == true || model.entry(file.path) == nil)
                        .help(file.truncated == true ? "文件过大，不能在线编辑截断内容" : "编辑此文本文件")
                    }
                    if let entry = model.entry(file.path) {
                        Button("下载…") { model.download(entry) }
                    }
                    Spacer()
                }
                .controlSize(.small).padding(.horizontal, 12).padding(.vertical, 6).background(.bar)
                if editor.editingPath == file.path {
                    TextEditor(text: Binding(get: { editor.draft }, set: { editor.draft = $0 }))
                        .font(.system(.body, design: .monospaced))
                        .padding(8)
                        .background(Color(nsColor: .textBackgroundColor))
                } else {
                    ScrollView([.vertical, .horizontal]) {
                        Text(file.content ?? "")
                            .font(.system(.body, design: .monospaced)).textSelection(.enabled)
                            .fixedSize(horizontal: true, vertical: true)
                            .frame(maxWidth: .infinity, alignment: .leading).padding(12)
                    }
                    .background(Color(nsColor: .textBackgroundColor))
                }
            }
        case .image(let image, let entry):
            VStack(spacing: 0) {
                header(entry.name, detail: "\(Int(image.size.width)) × \(Int(image.size.height)) · " + Self.size(entry.size), entry: entry)
                Image(nsImage: image).resizable().scaledToFit().padding(12)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(Color(nsColor: .underPageBackgroundColor))
            }
        case .other(let entry):
            ContentUnavailableView {
                Label(entry.name, systemImage: "doc")
            } description: {
                Text(Self.size(entry.size) + " · 此类型不支持内联预览")
            } actions: {
                Button("快速查看") { model.look(entry) }
                Button("在访达中显示") { model.reveal(entry) }
            }
        }
    }

    private func header(_ title: String, detail: String, entry: WorkspaceFileEntry?) -> some View {
        HStack(spacing: 8) {
            Text(title).font(.headline).lineLimit(1)
            Text(detail).font(.callout).foregroundStyle(.secondary).lineLimit(1)
            Spacer()
            if let entry {
                Button("快速查看", systemImage: "eye") { model.look(entry) }.help("快速查看（空格）")
                Button("下载", systemImage: "arrow.down.circle") { model.download(entry) }.help("下载此文件")
                Button("在访达中显示", systemImage: "arrow.up.forward.app") { model.reveal(entry) }.help("在访达中显示")
            }
        }
        .labelStyle(.iconOnly).buttonStyle(.borderless)
        .padding(.horizontal, 12).padding(.vertical, 8).background(.bar)
    }

    static func size(_ bytes: Int64) -> String { ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file) }
}

private final class DroppedURLs: @unchecked Sendable {
    private let lock = NSLock()
    private var urls: [URL] = []
    func append(_ url: URL) { lock.withLock { urls.append(url) } }
    var values: [URL] { lock.withLock { urls } }
}

private struct FileRow: View {
    let row: FilesModel.Row
    let expanded: Bool
    let searching: Bool
    let toggle: () -> Void

    var body: some View {
        HStack(spacing: 4) {
            if row.entry.isDir, !searching {
                Button(action: toggle) {
                    Image(systemName: "chevron.right").font(.caption2.weight(.semibold)).foregroundStyle(.secondary)
                        .rotationEffect(.degrees(expanded ? 90 : 0)).frame(width: 14, height: 14).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            } else {
                Spacer().frame(width: 14)
            }
            Image(nsImage: icon).resizable().frame(width: 16, height: 16)
            Text(searching ? row.entry.path : row.entry.name).lineLimit(1).truncationMode(.middle)
        }
        .padding(.leading, CGFloat(row.depth) * 14)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var icon: NSImage {
        if row.entry.isDir { return NSWorkspace.shared.icon(for: .folder) }
        let type = UTType(filenameExtension: (row.entry.name as NSString).pathExtension) ?? .data
        return NSWorkspace.shared.icon(for: type)
    }
}
