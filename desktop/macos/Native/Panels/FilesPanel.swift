import AppKit
import CryptoKit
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
                    let hasText = file.content != nil && file.binary != true
                    result = hasText || file.invalidUtf8 == true ? .text(file) : .other(entry)
                }
                if !Task.isCancelled { preview = result }
            } catch {
                if !Task.isCancelled { preview = .failed(panelMessage(error)) }
            }
        }
    }

    /// Reveal the ancestor chain even when a link opened the file directly.
    func openPreview(path: String) async {
        previewTask?.cancel()
        preview = .loading
        do {
            var directory = ""
            for part in path.split(separator: "/").dropLast() {
                directory = Self.join(directory, String(part))
                expanded.insert(directory)
            }
            let parent = Self.parent(path)
            for folder in [""] + expanded.sorted() where children[folder] == nil || folder == parent {
                let tree = try await api.fileTree(session: session, path: folder, showHidden: showHidden || path.hasPrefix(".") || path.contains("/."))
                try Task.checkCancellation()
                root = tree.workspace
                children[folder] = tree.entries
            }
            guard let file = children[parent]?.first(where: { $0.path == path }), !file.isDir else {
                preview = .failed("工作区内找不到该文件。")
                return
            }
            selection = path
            error = nil
            showPreview()
        } catch {
            if !Task.isCancelled { preview = .failed(panelMessage(error)) }
        }
    }

    func localURL(_ entry: WorkspaceFileEntry) -> URL? {
        !api.local || root.isEmpty ? nil : URL(fileURLWithPath: root).appendingPathComponent(entry.path)
    }

    func reveal(_ entry: WorkspaceFileEntry?) {
        guard api.local, !root.isEmpty else { return }
        NSWorkspace.shared.activateFileViewerSelecting([entry.flatMap(localURL) ?? URL(fileURLWithPath: root, isDirectory: true)])
    }

    /// Remote paths never identify files on this Mac.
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
                let name = (entry.name as NSString).lastPathComponent
                guard !["", ".", "..", "/"].contains(name) else { throw CocoaError(.fileWriteInvalidFileName) }
                let url = folder.appendingPathComponent(name)
                try data.write(to: url)
                quickLook = url
            } catch { self.error = panelMessage(error) }
        }
    }

    private func perform(_ work: () async throws -> Void) async {
        do {
            try await work()
        } catch {
            let failure = panelMessage(error)
            await reload()
            self.error = failure
            return
        }
        await reload()
    }

    func makeFolder(_ name: String) async {
        let directory = targetDirectory
        await perform {
            try await api.makeDirectory(session: session, path: Self.join(directory, name))
            if !directory.isEmpty { expanded.insert(directory) }
        }
    }

    func rename(_ entry: WorkspaceFileEntry, to name: String, didRename: (String, String) -> Void) async {
        let target = Self.join(Self.parent(entry.path), name)
        guard target != entry.path else { return }
        await perform {
            // The server resolves a link and moves its target; rename the link itself instead.
            if let url = localURL(entry), (try? url.resourceValues(forKeys: [.isSymbolicLinkKey]))?.isSymbolicLink == true {
                try FileManager.default.moveItem(at: url, to: url.deletingLastPathComponent().appendingPathComponent(name))
            } else {
                try await api.renameFile(session: session, from: entry.path, to: target)
            }
            didRename(entry.path, target)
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

    @discardableResult
    func upload(_ urls: [URL], into directory: String? = nil) async -> Int {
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
        if api.local && !root.isEmpty { files.removeAll { $0.0.standardizedFileURL.resolvingSymlinksInPath() == destination($0.1) } }
        guard !files.isEmpty else { return 0 }
        let existing = api.local && !root.isEmpty ? files.filter { FileManager.default.fileExists(atPath: destination($0.1).path) } : []
        if !existing.isEmpty || !api.local {
            let alert = NSAlert()
            alert.alertStyle = .warning
            alert.messageText = existing.count == 1 ? "“\(existing[0].1)”已存在，要替换吗？" : "有 \(existing.count) 个文件已存在，要替换吗？"
            if !api.local { alert.messageText = "上传到远程工作区并覆盖同名文件？" }
            alert.informativeText = "替换后原有内容无法恢复。"
            alert.addButton(withTitle: "替换")
            alert.addButton(withTitle: "取消")
            guard alert.runModal() == .alertFirstButtonReturn else { return 0 }
        }
        var uploaded = 0
        await perform {
            defer { progress = nil }
            for (index, file) in files.enumerated() {
                progress = "正在上传 \(index + 1)/\(files.count)：\(file.0.lastPathComponent)"
                try await api.uploadFile(session: session, from: file.0, to: file.1)
                uploaded += 1
            }
            if !directory.isEmpty { expanded.insert(directory) }
        }
        return uploaded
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
    // Read only when mounting the preview. Scrolling should not rebuild the document.
    @ObservationIgnored var markdownPosition: (path: String, fraction: CGFloat)?
    var editingPath: String?
    var sessionID: String?
    var draft = ""
    private(set) var originalHash = ""
    var saving = false

    func begin(path: String, session: String?, content: String) {
        editingPath = path
        sessionID = session
        draft = content
        updateBase(content)
    }

    func updateBase(_ content: String) {
        originalHash = Data(SHA256.hash(data: Data(content.utf8))).base64EncodedString()
    }

    func clear() {
        editingPath = nil
        sessionID = nil
        draft = ""
        originalHash = ""
        saving = false
    }
}

struct FilesPanel: View {
    @State private var model: FilesModel
    let attachments: AttachmentsModel
    let editor: FileEditorState
    let openedFile: String?
    let didRename: (String, String) -> Void
    let openFile: ((String) -> Void)?
    @State private var naming: Naming?
    @State private var name = ""
    @State private var deleting: WorkspaceFileEntry?
    @State private var dropTarget = false
    @State private var searchExpanded = false
    @FocusState private var searchFocused: Bool
    @State private var showList = true
    @State private var showSource = false

    private enum Naming: Identifiable {
        case folder
        case rename(WorkspaceFileEntry)
        var id: String { if case .rename(let entry) = self { entry.path } else { "" } }
    }

    init(api: APIClient, session: String?, attachments: AttachmentsModel, editor: FileEditorState, openedFile: String? = nil, didRename: @escaping (String, String) -> Void, openFile: ((String) -> Void)? = nil) {
        _model = State(initialValue: FilesModel(api: api, session: session))
        self.attachments = attachments
        self.editor = editor
        self.openedFile = openedFile
        self.didRename = didRename
        self.openFile = openFile
    }

    var body: some View {
        @Bindable var model = model
        VStack(spacing: 0) {
            headerBar
            Rectangle().fill(NativeDesign.hairline.opacity(0.8)).frame(height: 0.5)
            if let error = model.error { PanelError(message: error) { Task { await model.reload() } } }
            if openedFile != nil {
                GeometryReader { bounds in
                    let narrow = bounds.size.width < 400
                    let layout = narrow ? AnyLayout(VStackLayout(spacing: 0)) : AnyLayout(HStackLayout(spacing: 0))
                    layout {
                        preview.frame(maxWidth: .infinity, maxHeight: .infinity)
                        if showList {
                            Rectangle().fill(NativeDesign.hairline)
                                .frame(width: narrow ? nil : 1, height: narrow ? 1 : nil)
                            previewList
                                .frame(width: narrow ? nil : min(235, max(128, bounds.size.width * 0.28)),
                                       height: narrow ? min(185, bounds.size.height * 0.35) : nil)
                        }
                    }
                }
            } else if previewingFile {
                preview.frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                tree
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            if let progress = model.progress {
                HStack(spacing: 8) { ProgressView().controlSize(.small); Text(progress).font(.callout).lineLimit(1) ; Spacer() }
                    .padding(.horizontal, 12).padding(.vertical, 6).background(.bar)
            }
        }
        .task {
            if openedFile == nil {
                await model.reload()
                if let editingPath = editor.editingPath, editor.sessionID == model.session, model.entry(editingPath) != nil {
                    model.selection = editingPath
                    model.showPreview()
                }
            }
        }
        .task(id: openedFile) {
            guard let openedFile else { return }
            showSource = false
            await model.openPreview(path: openedFile)
        }
        .task(id: model.search) {
            if openedFile != nil && !model.searching { return }
            try? await Task.sleep(for: .milliseconds(200))
            if !Task.isCancelled { await model.reload() }
        }
        .onChange(of: model.selection) {
            guard openedFile == nil else { return }
            model.showPreview()
            if openedFile == nil, let selection = model.selection,
               let entry = model.entry(selection), !entry.isDir {
                openFile?(selection)
            }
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
                    case .rename(let entry): await model.rename(entry, to: value, didRename: didRename)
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

    private var previewingFile: Bool {
        guard let selection = model.selection, let entry = model.entry(selection), !entry.isDir else { return false }
        if case .none = model.preview { return false }
        return true
    }

    private var headerBar: some View {
        HStack(spacing: 4) {
            if openedFile == nil && previewingFile {
                Button {
                    editor.clear()
                    model.selection = nil
                    model.preview = .none
                } label: {
                    Image(systemName: "chevron.left")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 28)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("返回文件列表")
            }
            if openedFile != nil || (!searchExpanded && model.search.isEmpty) {
                Text(displayPath)
                    .font(.system(size: 12.5))
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
                    .truncationMode(.middle)
                    .fixedSize(horizontal: false, vertical: true)
                    .help(fullPath)
                Spacer(minLength: 4)
            }
            if openedFile == nil {
                if searchExpanded || !model.search.isEmpty {
                    HStack(spacing: 3) {
                        Image(systemName: "magnifyingglass")
                            .font(.system(size: 11))
                            .foregroundStyle(.tertiary)
                        TextField("搜索文件", text: $model.search)
                            .textFieldStyle(.plain)
                            .focused($searchFocused)
                            .onAppear { searchFocused = true }
                            .onExitCommand { model.search = ""; searchExpanded = false }
                            .font(.system(size: 12.5))
                        Button {
                            if model.search.isEmpty { searchExpanded = false } else { model.search = "" }
                        } label: {
                            Image(systemName: model.search.isEmpty ? "chevron.right" : "xmark.circle.fill")
                                .font(.system(size: 10, weight: .medium))
                                .foregroundStyle(.tertiary)
                        }
                        .buttonStyle(.plain)
                    }
                    .padding(.horizontal, 7)
                    .frame(maxWidth: .infinity).frame(height: 28)
                    .background(NativeDesign.elevated.opacity(0.55), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .overlay {
                        RoundedRectangle(cornerRadius: 8, style: .continuous)
                            .strokeBorder(NativeDesign.hairline.opacity(0.7), lineWidth: 0.5)
                    }
                } else {
                    toolButton("magnifyingglass", help: "搜索文件") { searchExpanded = true }
                }
                Menu {
                    Button("刷新", systemImage: "arrow.clockwise") { Task { await model.reload() } }
                    Divider()
                    Button("新建文件夹…") { name = ""; naming = .folder }
                    Button("上传文件或文件夹…") { model.chooseUploads() }
                    Button(model.showHidden ? "隐藏隐藏文件" : "显示隐藏文件") { model.showHidden.toggle() }
                    Divider()
                    if model.api.local { Button("在访达中显示工作区") { model.reveal(nil) } }
                } label: {
                    Image(systemName: "ellipsis")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 28)
                        .contentShape(Rectangle())
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
            } else if let openedFile, let entry = model.entry(openedFile) {
                if case .text(let file) = model.preview {
                    if editor.editingPath == file.path {
                        toolButton("checkmark", help: editor.saving ? "正在保存…" : "保存编辑") { saveEdit(file) }
                            .disabled(editor.saving || file.readOnlyReason != nil)
                        toolButton("xmark", help: "取消编辑") {
                            editor.clear()
                            model.error = nil
                            model.showPreview()
                        }
                            .disabled(editor.saving)
                    } else {
                        toolButton("pencil", help: file.readOnlyReason ?? "编辑此文本文件") {
                            editor.begin(path: file.path, session: model.session, content: file.content ?? "")
                        }
                        .disabled(file.readOnlyReason != nil)
                    }
                }
                toolButton("eye", help: "快速查看") { quickPreview(entry) }
                toolButton("arrow.down.circle", help: "下载此文件") { model.download(entry) }
                if model.api.local { toolButton("arrow.up.forward.app", help: "在访达中显示") { model.reveal(entry) } }
            }
            if openedFile != nil {
                toolButton("folder", help: showList ? "收起文件列表" : "显示文件列表") { showList.toggle() }
                    .foregroundStyle(showList ? Color.accentColor : Color.secondary)
            }
        }
        .padding(.leading, (openedFile == nil && previewingFile) ? 4 : 12)
        .padding(.trailing, 6)
        .frame(height: 38)
        .background(NativeDesign.canvas)
    }

    private var fullPath: String {
        guard let file = openedFile ?? (previewingFile ? model.selection : nil) else { return model.root }
        return (model.root as NSString).appendingPathComponent(file)
    }

    private var displayPath: String {
        let root = model.root.isEmpty ? "工作区文件" : (model.root as NSString).lastPathComponent
        guard let file = openedFile ?? (previewingFile ? model.selection : nil) else { return root }
        return root + " / " + (file as NSString).lastPathComponent
    }

    private func toolButton(_ systemImage: String, help: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(.secondary)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(help)
    }

    private var namingTitle: String { if case .rename = naming { "重新命名" } else { "新建文件夹" } }
    private var namingConfirm: String { if case .rename = naming { "重新命名" } else { "创建" } }

    private var previewList: some View {
        @Bindable var model = model
        return VStack(spacing: 6) {
            HStack(spacing: 4) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                TextField("筛选文件", text: $model.search).textFieldStyle(.plain)
                if model.searching {
                    Button("清除", systemImage: "xmark.circle.fill") { model.search = "" }
                        .labelStyle(.iconOnly).buttonStyle(.plain)
                } else {
                    Button("刷新", systemImage: "arrow.clockwise") { Task { await model.reload() } }
                        .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle())
                }
            }
            .font(.callout).padding(7)
            .background(.quaternary.opacity(0.5), in: Capsule()).padding(.horizontal, 7)
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(spacing: 1) {
                        ForEach(model.rows) { row in
                            let entry = row.entry
                            Button {
                                if entry.isDir {
                                    if model.searching { model.search = "" }
                                    model.toggle(entry)
                                } else {
                                    openFile?(entry.path)
                                }
                            } label: {
                                HStack(spacing: 5) {
                                    if entry.isDir {
                                        Image(systemName: model.expanded.contains(entry.path) ? "chevron.down" : "chevron.right")
                                            .font(.system(size: 9)).foregroundStyle(.secondary)
                                    }
                                    Image(systemName: entry.isDir ? "folder" : "doc")
                                        .foregroundStyle(.secondary)
                                    Text(model.searching ? entry.path : entry.name)
                                        .lineLimit(2).truncationMode(.middle)
                                        .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                                }
                                .font(.system(size: 12))
                                .padding(.vertical, 5)
                                .padding(.trailing, 5)
                                .padding(.leading, CGFloat(min(5, row.depth)) * 10 + 7)
                                .frame(maxWidth: .infinity, minHeight: 25, alignment: .leading)
                                .background(Color.primary.opacity(openedFile == entry.path ? 0.08 : 0), in: RoundedRectangle(cornerRadius: 6))
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(NativeQuietButtonStyle()).help(entry.path)
                            .disabled(editor.saving)
                        }
                    }
                    .padding(.horizontal, 4)
                }
                .onChange(of: model.selection, initial: true) {
                    if let row = model.rows.first(where: { $0.entry.path == openedFile }) {
                        proxy.scrollTo(row.id, anchor: .center)
                    }
                }
            }
        }
        .padding(.top, 8)
    }

    private var tree: some View {
        @Bindable var model = model
        return List(selection: $model.selection) {
            ForEach(model.rows) { row in
                FileRow(row: row, expanded: model.expanded.contains(row.entry.path), searching: model.searching) { model.toggle(row.entry) }
                    .tag(row.entry.path)
                    .listRowInsets(EdgeInsets(top: 1, leading: 8, bottom: 1, trailing: 8))
                    .listRowSeparator(.hidden)
                    .onDrop(of: [.fileURL], isTargeted: nil) { providers in
                        drop(providers, into: row.entry.isDir ? row.entry.path : FilesModel.parent(row.entry.path))
                    }
            }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .environment(\.defaultMinListRowHeight, 28)
        .background(ListSelectionHider())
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
                if model.api.local { Button("在访达中显示工作区") { model.reveal(nil) } }
            }
        } primaryAction: { paths in
            if let entry = model.entry(paths.first), entry.isDir, !model.searching { model.toggle(entry) }
        }
        .onDeleteCommand { deleting = model.entry(model.selection) }
        .onKeyPress(.space) {
            guard let entry = model.entry(model.selection), !entry.isDir else { return .ignored }
            quickPreview(entry)
            return .handled
        }
    }

    @ViewBuilder
    private func menu(_ entry: WorkspaceFileEntry) -> some View {
        if !entry.isDir {
            Button("快速查看") { quickPreview(entry) }
            Button("下载…") { model.download(entry) }
            Button("附加到消息") { attachments.addReference(entry.path) }
            Divider()
        }
        if model.api.local { Button("在访达中显示") { model.reveal(entry) } }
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

    private static func isMarkdown(_ path: String) -> Bool {
        ["md", "markdown", "mdown", "mkd"].contains((path as NSString).pathExtension.lowercased())
    }

    private func quickPreview(_ entry: WorkspaceFileEntry) {
        if Self.isMarkdown(entry.path), let openFile {
            showSource = false
            openFile(entry.path)
        } else {
            model.look(entry)
        }
    }

    private func saveEdit(_ file: WorkspaceFileContent) {
        guard file.readOnlyReason == nil, editor.sessionID == model.session, editor.editingPath == file.path,
              !editor.saving, let entry = model.entry(file.path) else { return }
        let draft = editor.draft
        let originalHash = editor.originalHash
        editor.saving = true
        Task {
            do {
                try await model.api.writeFile(session: model.session, path: entry.path, data: Data(draft.utf8), expectedHash: originalHash)
                if editor.draft.utf8.elementsEqual(draft.utf8) {
                    editor.clear()
                } else {
                    editor.updateBase(draft)
                }
                model.error = nil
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
                if let reason = file.readOnlyReason {
                    Text(reason).font(.caption).foregroundStyle(.secondary).padding(6)
                }
                let html = file.kind == "html" && file.truncated != true
                let markdownFile = Self.isMarkdown(file.path) && file.binary != true
                let markdown = markdownFile && file.truncated != true && (file.content?.utf8.count ?? 0) <= 128 * 1024
                if markdownFile && !markdown {
                    Text("文件较大，仅显示源码。").font(.caption).foregroundStyle(.secondary).padding(6)
                }
                if (html || markdown) && editor.editingPath != file.path {
                    HStack(spacing: 2) {
                        ForEach([false, true], id: \.self) { source in
                            Button { showSource = source } label: {
                                Label(source ? "源码" : "预览", systemImage: source ? "chevron.left.forwardslash.chevron.right" : "eye")
                                    .font(.system(size: 12, weight: .medium))
                                    .padding(.horizontal, 9).frame(height: 25)
                                    .background(Color.primary.opacity(showSource == source ? 0.08 : 0), in: Capsule())
                            }
                            .buttonStyle(NativeQuietButtonStyle())
                            .accessibilityAddTraits(showSource == source ? .isSelected : [])
                        }
                        Spacer()
                        toolButton("arrow.clockwise", help: "重新读取文件") { model.showPreview() }
                    }
                    .padding(.horizontal, 8).padding(.vertical, 4)
                    Divider()
                }
                if editor.editingPath == file.path {
                    TextEditor(text: Binding(get: { editor.draft }, set: { editor.draft = $0 }))
                        .disabled(file.readOnlyReason != nil)
                        .font(.system(.body, design: .monospaced))
                        .padding(8)
                        .background(Color(nsColor: .textBackgroundColor))
                } else if file.binary == true {
                    ContentUnavailableView("无法显示文本", systemImage: "doc", description: Text("可使用“快速查看”打开原文件。"))
                } else if markdown && !showSource {
                    let position = editor.markdownPosition
                    let fraction = position?.path == file.path ? position?.fraction ?? 0 : 0
                    ScrollView {
                        MarkdownText(file.content ?? "").padding(14)
                            .environment(\.messageRoot, model.api.local ? URL(fileURLWithPath: model.root).appendingPathComponent(FilesModel.parent(file.path)) : nil)
                            .onGeometryChange(for: CGFloat.self) { geometry in
                                guard let viewport = geometry.bounds(of: .scrollView) else { return 0 }
                                let distance = geometry.size.height - viewport.height
                                guard distance > 0 else { return 0 }
                                return min(1, max(0, viewport.minY / distance))
                            } action: { progress in
                                editor.markdownPosition = (file.path, progress)
                            }
                    }
                    .defaultScrollAnchor(UnitPoint(x: 0, y: fraction))
                    .id(file.path)
                } else if html && !showSource {
                    HTMLPreview(file: file, api: model.api, session: model.session)
                        .id(file.path)
                } else {
                    ScrollView([.vertical, .horizontal]) {
                        let source = file.content ?? ""
                        let count = source.utf8.reduce(1) { $1 == 10 ? $0 + 1 : $0 }
                        HStack(alignment: .top, spacing: 12) {
                            Text((1...count).map(String.init).joined(separator: "\n"))
                                .multilineTextAlignment(.trailing).foregroundStyle(.secondary)
                            Divider()
                            Text(highlightedCode(source)).textSelection(.enabled)
                        }
                        .font(.system(.body, design: .monospaced))
                        .fixedSize(horizontal: true, vertical: true)
                        .padding(12)
                    }
                    .defaultScrollAnchor(.topLeading)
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
                Button("快速查看") { quickPreview(entry) }
                if model.api.local { Button("在访达中显示") { model.reveal(entry) } }
            }
        }
    }

    private func header(_ title: String, detail: String, entry: WorkspaceFileEntry?) -> some View {
        HStack(spacing: 8) {
            Text(title).font(.headline).lineLimit(1)
            Text(detail).font(.callout).foregroundStyle(.secondary).lineLimit(1)
            Spacer()
            if let entry {
                Button("快速查看", systemImage: "eye") { quickPreview(entry) }.help("快速查看（空格）")
                Button("下载", systemImage: "arrow.down.circle") { model.download(entry) }.help("下载此文件")
                if model.api.local { Button("在访达中显示", systemImage: "arrow.up.forward.app") { model.reveal(entry) }.help("在访达中显示") }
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
            if row.entry.isDir {
                Image(systemName: "folder").foregroundStyle(.secondary).frame(width: 16, height: 16)
            } else {
                Image(nsImage: icon).resizable().frame(width: 16, height: 16)
            }
            Text(searching ? row.entry.path : row.entry.name)
                .font(.system(size: 13))
                .lineLimit(2).fixedSize(horizontal: false, vertical: true)
                .truncationMode(.middle)
        }
        .padding(.vertical, 4)
        .padding(.leading, CGFloat(min(5, row.depth)) * 12)
        .frame(minHeight: 28)
        .frame(maxWidth: .infinity, alignment: .leading)
        .help(row.entry.path)
    }

    private var icon: NSImage {
        let type = UTType(filenameExtension: (row.entry.name as NSString).pathExtension) ?? .data
        return NSWorkspace.shared.icon(for: type)
    }
}
