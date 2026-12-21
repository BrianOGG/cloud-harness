import SwiftUI

struct WorkspaceChooser: View {
    let recent: [URL]
    let editPath: Bool
    let browse: (URL) -> Void
    let finish: (URL?) -> Void

    @State private var directory: URL
    @State private var showingRecent: Bool
    @State private var selected: URL?
    @State private var folders: [URL] = []
    @State private var path: String
    @State private var creating = false
    @State private var name = ""
    @State private var loading = false
    @State private var error: String?
    private enum Focus { case path, folders, name }
    @FocusState private var focus: Focus?
    @Environment(\.colorScheme) private var scheme

    init(current: URL?, recent: [String], editPath: Bool,
         browse: @escaping (URL) -> Void, finish: @escaping (URL?) -> Void) {
        self.recent = recent.map { URL(fileURLWithPath: $0, isDirectory: true) }
        self.editPath = editPath
        self.browse = browse
        self.finish = finish
        let start = current ?? FileManager.default.homeDirectoryForCurrentUser
        let history = !editPath && !recent.isEmpty
        _directory = State(initialValue: start)
        _showingRecent = State(initialValue: history)
        _selected = State(initialValue: history ? current : nil)
        _path = State(initialValue: history ? current?.path ?? "" : start.path)
    }

    private var entries: [URL] { showingRecent ? recent : folders }
    private var typed: Bool { path != (target?.path ?? "") }
    private var target: URL? { selected ?? (showingRecent ? nil : directory) }

    var body: some View {
        VStack(spacing: 12) {
            HStack(spacing: 4) {
                Text("打开工作区").font(.system(size: 16, weight: .semibold))
                Spacer()
                if !recent.isEmpty {
                    tool("最近使用", "clock", active: showingRecent) { move(to: directory, history: !showingRecent) }
                }
                tool("个人目录", "house") { move(to: FileManager.default.homeDirectoryForCurrentUser) }
                tool("上一级", "arrow.up") { move(to: baseFolder.deletingLastPathComponent()) }
                    .disabled(baseFolder.path == "/" || typed)
                tool("新建文件夹", "folder.badge.plus") {
                    guard !typed, let parent = target, valid(parent) else { return }
                    move(to: parent)
                    creating = true
                    focus = .name
                }
                .keyboardShortcut("n", modifiers: [.command, .shift])
                .disabled(typed || target == nil || loading || creating || error != nil)
            }
            HStack(spacing: 8) {
                Image(systemName: "folder").foregroundStyle(.secondary)
                TextField("输入路径或选择最近的工作区", text: Binding(get: { path }, set: { value in
                    selected = nil
                    error = nil
                    creating = false
                    path = value
                }))
                    .textFieldStyle(.plain).focused($focus, equals: .path)
                    .truncationMode(.middle).help(path)
                    .accessibilityLabel("工作区路径")
                    .onSubmit { go() }
                if typed { tool("前往目录", "arrow.right.circle") { go() } }
            }
            .padding(.horizontal, 10).frame(height: 34)
            .background(NativeDesign.subtleFill(colorScheme: scheme), in: RoundedRectangle(cornerRadius: 9))
            if creating {
                HStack {
                    TextField("新文件夹名称", text: $name).textFieldStyle(.plain)
                        .focused($focus, equals: .name).onSubmit { createFolder() }
                    tool("取消新建", "xmark") { cancelCreate() }
                    Button("创建", action: createFolder).disabled(name.isEmpty)
                }.padding(.leading, 10)
            }
            folderList
            if let error {
                Text(error).font(.callout).foregroundStyle(.red)
                    .frame(maxWidth: .infinity, alignment: .leading).lineLimit(2)
            }
            HStack(spacing: 10) {
                Button { browse(target ?? directory) } label: {
                    Label("用访达浏览…", systemImage: "folder").font(.callout)
                        .padding(.horizontal, 6).frame(height: 30)
                }
                .buttonStyle(NativeQuietButtonStyle())
                .help("在系统面板中选择文件夹或授予访问权限")
                Spacer(minLength: 4)
                Button { finish(nil) } label: { Text("取消").padding(.horizontal, 10).frame(height: 30) }
                    .buttonStyle(NativeQuietButtonStyle())
                Button("打开工作区", action: open)
                    .buttonStyle(OpenWorkspaceStyle())
                    .disabled(creating || (typed ? path.isEmpty : target == nil))
            }
        }
        .padding(20).frame(width: 552, height: 384)
        .onAppear { focus = editPath ? .path : .folders }
        .onExitCommand {
            if creating { cancelCreate() }
            else { finish(nil) }
        }
        .task(id: showingRecent ? nil : directory) { await load() }
    }

    private var baseFolder: URL { selected ?? directory }

    private func tool(_ label: String, _ symbol: String, active: Bool = false, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol).font(.system(size: 14)).frame(width: 28, height: 28)
                .background(active ? NativeDesign.hoverFill(colorScheme: scheme) : .clear,
                            in: RoundedRectangle(cornerRadius: 8))
        }.buttonStyle(NativeQuietButtonStyle()).help(label).accessibilityLabel(label)
    }

    private var folderList: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(spacing: 2) {
                    ForEach(entries, id: \.self) { url in
                        FolderRow(url: url, history: showingRecent, selected: selected == url) {
                            selected = url
                            path = url.path
                            cancelCreate()
                        } enter: { move(to: url) }
                    }
                }
            }
            .overlay {
                if loading { ProgressView().controlSize(.small) }
                else if entries.isEmpty && error == nil {
                    Label("没有子文件夹", systemImage: "folder").foregroundStyle(.secondary)
                }
            }
            .focusable().focusEffectDisabled().focused($focus, equals: .folders)
            .onChange(of: selected) { if let selected { proxy.scrollTo(selected) } }
            .onKeyPress(keys: [.upArrow, .downArrow, .rightArrow, .leftArrow, .return]) { key in
                switch key.key {
                case .return: open()
                case .rightArrow: if let selected { move(to: selected) }
                case .leftArrow: move(to: baseFolder.deletingLastPathComponent())
                default:
                    guard !entries.isEmpty else { return .ignored }
                    let down = key.key == .downArrow
                    let index = selected.flatMap { entries.firstIndex(of: $0) } ?? (down ? -1 : entries.count)
                    selected = entries[min(entries.count - 1, max(0, index + (down ? 1 : -1)))]
                    path = selected?.path ?? ""
                    cancelCreate()
                }
                return .handled
            }
        }
    }

    private func move(to folder: URL, history: Bool = false) {
        if directory != folder { folders = [] }
        directory = folder
        showingRecent = history
        path = history ? "" : folder.path
        selected = nil
        cancelCreate()
    }

    private func load() async {
        loading = !showingRecent
        guard !showingRecent else { return }
        let folder = directory
        let work = Task.detached(priority: .userInitiated) {
            let urls = try FileManager.default.contentsOfDirectory(at: folder,
                includingPropertiesForKeys: [.isDirectoryKey, .isPackageKey], options: [.skipsHiddenFiles])
            return try urls.filter { url in
                try Task.checkCancellation()
                let info = try? url.resourceValues(forKeys: [.isDirectoryKey, .isPackageKey])
                return info?.isDirectory == true && info?.isPackage != true
            }.sorted { $0.lastPathComponent.localizedStandardCompare($1.lastPathComponent) == .orderedAscending }
        }
        let result = await withTaskCancellationHandler { await work.result } onCancel: { work.cancel() }
        guard !Task.isCancelled else { return }
        loading = false
        switch result {
        case .success(let urls): folders = urls
        case .failure: error = "无法读取此目录，请检查权限或用访达浏览。"
        }
    }

    private func destination() -> URL? {
        let input = path.trimmingCharacters(in: .newlines)
        let full = (input as NSString).expandingTildeInPath
        guard full.hasPrefix("/") else { error = "请输入绝对路径或以 ~/ 开头的路径。"; return nil }
        return URL(fileURLWithPath: full, isDirectory: true).standardizedFileURL
    }

    private func go() {
        guard let folder = destination(), valid(folder) else { return }
        move(to: folder)
    }

    private func valid(_ folder: URL) -> Bool {
        var dir: ObjCBool = false
        let fm = FileManager.default
        guard fm.fileExists(atPath: folder.path, isDirectory: &dir), dir.boolValue,
              fm.isReadableFile(atPath: folder.path), fm.isExecutableFile(atPath: folder.path) else {
            error = "文件夹不存在或不可访问，请检查路径或用访达浏览。"
            return false
        }
        return true
    }

    private func open() {
        guard !creating, let folder = typed ? destination() : target, valid(folder) else { return }
        finish(folder)
    }

    private func cancelCreate() {
        creating = false
        name = ""
        error = nil
        focus = .folders
    }

    private func createFolder() {
        let leaf = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !leaf.isEmpty, leaf != ".", leaf != "..", !leaf.contains("/"), !leaf.contains("\0") else {
            error = "请输入有效的文件夹名称。"
            return
        }
        let child = directory.appendingPathComponent(leaf, isDirectory: true)
        do {
            try FileManager.default.createDirectory(at: child, withIntermediateDirectories: false)
            move(to: child)
        } catch {
            self.error = FileManager.default.fileExists(atPath: child.path) ? "此名称已被使用。" : "无法新建文件夹，请检查目录权限。"
        }
    }
}

private struct OpenWorkspaceStyle: ButtonStyle {
    @Environment(\.isEnabled) private var enabled
    @Environment(\.colorScheme) private var scheme
    @State private var hovered = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: 13, weight: .medium))
            .foregroundStyle(scheme == .dark ? Color.black : .white)
            .padding(.horizontal, 14).frame(height: 30)
            .background(Color.primary, in: RoundedRectangle(cornerRadius: NativeDesign.radiusSmall))
            .opacity(!enabled ? 0.4 : configuration.isPressed ? 0.7 : hovered ? 0.86 : 1)
            .onHover { hovered = $0 }
    }
}

private struct FolderRow: View {
    let url: URL
    let history: Bool
    let selected: Bool
    let select: () -> Void
    let enter: () -> Void
    @State private var hovered = false
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        HStack(spacing: 4) {
            Button(action: select) {
                HStack(spacing: 10) {
                    Image(systemName: "folder").foregroundStyle(.secondary)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(url.lastPathComponent).lineLimit(2).truncationMode(.middle)
                            .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                            .fontWeight(selected ? .medium : .regular)
                        if history {
                            Text((url.deletingLastPathComponent().path as NSString).abbreviatingWithTildeInPath)
                                .font(.callout).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                        }
                    }
                    Spacer(minLength: 0)
                    Image(systemName: "checkmark").font(.system(size: 12, weight: .semibold))
                        .opacity(selected ? 1 : 0).accessibilityHidden(true)
                }
                .padding(.leading, 10).padding(.vertical, 6)
                .frame(minHeight: history ? 48 : 34).contentShape(Rectangle())
            }
            .buttonStyle(.plain).help(url.path).accessibilityAddTraits(selected ? .isSelected : [])
            .simultaneousGesture(TapGesture(count: 2).onEnded(enter))
            Button(action: enter) {
                Image(systemName: "chevron.right").font(.system(size: 10, weight: .medium)).frame(width: 26, height: 26)
            }
            .buttonStyle(NativeQuietButtonStyle()).padding(.trailing, 4)
            .accessibilityLabel("进入" + url.lastPathComponent).help("进入文件夹")
        }
        .background(selected ? NativeDesign.hoverFill(colorScheme: scheme) : hovered ? NativeDesign.subtleFill(colorScheme: scheme) : .clear,
                    in: RoundedRectangle(cornerRadius: 8))
        .onHover { hovered = $0 }
    }
}
