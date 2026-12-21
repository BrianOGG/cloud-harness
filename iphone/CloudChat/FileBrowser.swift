import SwiftUI
import QuickLook

struct WorkspaceEntry: Decodable, Identifiable {
    let name: String
    let path: String
    let kind: String
    let size: Int64
    let isDir: Bool
    var id: String { path }
    /// Marks a dragged string as a workspace path, so other dropped text is not mistaken for one.
    static let reference = "cloud-harness-file:"
    var icon: String {
        switch kind {
        case "dir": "folder"
        case "pdf": "doc.richtext"
        case "image", "svg": "photo"
        case "markdown": "doc.plaintext"
        case "html": "chevron.left.forwardslash.chevron.right"
        default: "doc"
        }
    }
}

private struct DirectoryListing: Decodable {
    let entries: [WorkspaceEntry]?
    let truncated: Bool?
}

struct FileBrowser: View {
    let chat: Chat
    let path: String
    let close: () -> Void
    @State private var query = ""
    @State private var hidden = false
    @State private var listing: DirectoryListing?
    @State private var error: String?
    @State private var retry = 0
    @State private var revision = UUID()
    @State private var loadedQuery = ""
    @State private var loadedHidden = false
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        List {
            if let listing {
                ForEach(listing.entries ?? []) { item in
                    NavigationLink {
                        if item.isDir {
                            FileBrowser(chat: chat, path: item.path, close: close)
                        } else {
                            FilePreview(chat: chat, path: item.path, icon: item.icon, close: close)
                        }
                    } label: {
                        HStack(alignment: .center, spacing: 14) {
                            Image(systemName: item.icon).font(.title3).dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                                .foregroundStyle(.secondary)
                                .frame(width: 38, height: 38)
                            VStack(alignment: .leading, spacing: 4) {
                                Text(item.name).lineLimit(typeSize.isAccessibilitySize ? nil : 2)
                                    .truncationMode(.middle).fixedSize(horizontal: false, vertical: true)
                                if !item.isDir && typeSize.isAccessibilitySize {
                                    Text(item.size.formatted(.byteCount(style: .file)))
                                        .font(.caption).foregroundStyle(.secondary)
                                }
                                if !query.isEmpty {
                                    Text(item.path).lineLimit(2).truncationMode(.middle)
                                        .font(.caption).foregroundStyle(.secondary)
                                }
                            }
                            Spacer(minLength: 0)
                            if !item.isDir && !typeSize.isAccessibilitySize {
                                Text(item.size.formatted(.byteCount(style: .file)))
                                    .font(.caption).foregroundStyle(.secondary)
                            }
                        }
                        .frame(minHeight: 46)
                    }
                    .draggable(WorkspaceEntry.reference + item.path)
                    .contextMenu {
                        Button("复制相对路径", systemImage: "doc.on.doc") {
                            UIPasteboard.general.string = item.path
                        }
                    }
                }
                if listing.truncated == true {
                    Text("仅显示部分结果，请缩小搜索范围。").foregroundStyle(.secondary)
                }
            }
        }
        .listStyle(.plain)
        .overlay {
            if let error {
                ContentUnavailableView {
                    Label("无法读取目录", systemImage: "folder.badge.questionmark")
                } description: { Text(error) } actions: { Button("重试") { retry += 1 } }
            } else if listing == nil {
                CloudLoading(title: query.isEmpty ? "正在读取文件…" : "正在搜索…")
            } else if listing?.entries?.isEmpty != false {
                ContentUnavailableView {
                    Label(query.isEmpty ? "空文件夹" : "没有匹配的文件",
                          systemImage: query.isEmpty ? "folder" : "magnifyingglass")
                } actions: {
                    if !query.isEmpty {
                        Button("清除搜索") { query = "" }
                    } else if !hidden {
                        Button("显示隐藏文件") { hidden = true }
                    }
                }
                .tint(.cloudBlue)
            }
        }
        .navigationTitle(path.split(separator: "/").last.map(String.init) ?? "工作区文件")
        .navigationBarTitleDisplayMode(.inline)
        .searchable(text: $query, prompt: typeSize.isAccessibilitySize ? "搜索" : "搜索当前目录及子目录")
        .autocorrectionDisabled()
        .textInputAutocapitalization(.never)
        .toolbar {
            Menu("文件选项", systemImage: "ellipsis.circle") {
                Toggle("显示隐藏文件", isOn: $hidden)
                Button("刷新", systemImage: "arrow.clockwise") { retry += 1 }
                Button("返回对话", systemImage: "bubble.left") { close() }
            }
        }
        .task(id: "\(hidden)-\(retry)-\(query)") { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        let request = UUID()
        revision = request
        error = nil
        if loadedQuery != query || loadedHidden != hidden { listing = nil }
        do {
            if !query.isEmpty { try await Task.sleep(for: .milliseconds(250)) }
            guard let id = chat.id else { throw CloudError("请先选择云端工作区。") }
            let result: DirectoryListing = try await chat.api.get("workspace-files/tree", query: [
                .init(name: "session_id", value: id), .init(name: "path", value: path),
                .init(name: "q", value: query), .init(name: "show_hidden", value: hidden ? "1" : "0")
            ])
            guard !Task.isCancelled, revision == request else { return }
            loadedQuery = query
            loadedHidden = hidden
            listing = result
        } catch {
            if !Task.isCancelled, revision == request {
                listing = nil
                self.error = error.localizedDescription
            }
        }
    }
}

private struct FileDetails: Decodable {
    let content: String?
    let truncated: Bool?
    let kind: String
    let size: Int64
    let invalidUtf8: Bool?
}

struct FilePreview: View {
    let chat: Chat
    let path: String
    let icon: String
    let close: () -> Void
    private var name: String { path.split(separator: "/").last.map(String.init) ?? path }
    @State private var source = false
    @State private var wraps = true
    @State private var preview: URL?
    @State private var local: URL?
    @State private var action = SettingsAction()
    @State private var draft: String?
    @State private var revision = 0
    @State private var discarding = false
    @FocusState private var editing: Bool

    private var query: [URLQueryItem] {
        [.init(name: "session_id", value: chat.id), .init(name: "path", value: path)]
    }

    var body: some View {
        CloudPage {
            try await chat.api.get("workspace-files/content", query: query) as FileDetails
        } content: { details in
            VStack(spacing: 0) {
                if let content = details.content {
                    let rendered = details.kind == "markdown" && !source
                    HStack(spacing: 0) {
                        VStack(alignment: .leading, spacing: 3) {
                            if let separator = path.lastIndex(of: "/") {
                                Text(verbatim: String(path[..<separator]))
                                    .textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                            }
                            Text(details.size.formatted(.byteCount(style: .file)))
                            if details.truncated == true {
                                Label("仅显示部分内容", systemImage: "info.circle")
                            }
                        }
                        .font(.footnote).foregroundStyle(.secondary)
                        Spacer()
                        if !rendered { WrapControl(wraps: $wraps) }
                        CopyControl(label: "复制显示的内容", value: content)
                            .disabled(content.isEmpty)
                    }
                    .padding(.horizontal, 16)
                    Divider()
                    if draft != nil {
                        TextEditor(text: Binding(get: { draft ?? "" }, set: { draft = $0 }))
                            .font(.footnote.monospaced()).lineSpacing(4)
                            .autocorrectionDisabled().textInputAutocapitalization(.never)
                            .scrollContentBackground(.hidden)
                            .focused($editing)
                            .padding(.horizontal, 11)
                            .onAppear { editing = true }
                    } else if content.isEmpty {
                        ContentUnavailableView("空文件", systemImage: "doc")
                    } else if rendered {
                        ScrollView {
                            Reply(text: content).frame(maxWidth: .infinity, alignment: .leading).padding()
                        }
                    } else {
                        ScrollView(wraps ? .vertical : [.vertical, .horizontal]) {
                            Text(verbatim: content).font(.footnote.monospaced()).lineSpacing(4)
                                .fixedSize(horizontal: !wraps, vertical: true)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .textSelection(.enabled).padding()
                        }
                    }
                } else {
                    ContentUnavailableView {
                        Label(name, systemImage: icon)
                    } description: {
                        Text(details.size.formatted(.byteCount(style: .file)))
                    } actions: {
                        if details.size <= 20 * 1024 * 1024 {
                            Button("快速查看", systemImage: "eye") { download() }
                                .buttonStyle(.bordered).tint(.cloudBlue).controlSize(.large)
                        } else {
                            Text("超过 20 MiB，请在 Web 端查看。")
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .toolbar {
                if let text = draft, let original = details.content {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("取消") {
                            if text == original { draft = nil } else { discarding = true }
                        }
                        .keyboardShortcut(.cancelAction)
                    }
                    ToolbarItem(placement: .confirmationAction) {
                        Button("保存") {
                            action.run {
                                try await chat.api.save(session: chat.id, path: path, text: text, replacing: original)
                                draft = nil
                                revision += 1
                            }
                        }
                        .keyboardShortcut("s")
                        .disabled(text == original)
                    }
                } else { ToolbarItemGroup(placement: .topBarTrailing) {
                if let content = details.content, details.truncated != true, details.invalidUtf8 != true {
                    Button("编辑", systemImage: "square.and.pencil") { draft = content }
                        .keyboardShortcut("e")
                }
                Menu("文件操作", systemImage: "ellipsis.circle") {
                    if details.kind == "markdown" {
                        Button(source ? "查看排版" : "查看原文", systemImage: "doc.text") { source.toggle() }
                    }
                    Button("复制相对路径", systemImage: "doc.on.doc") { UIPasteboard.general.string = path }
                    if details.size <= 20 * 1024 * 1024 {
                        Button("快速查看与分享", systemImage: "square.and.arrow.up") { download() }
                    }
                }
                } }
            }
            .safeAreaInset(edge: .bottom) {
                if chat.root == nil && draft == nil {
                    let included = chat.attachments.contains { $0.path == path }
                    Button {
                        do {
                            if included { chat.attachments.removeAll { $0.path == path } }
                            else { try chat.add([Attachment(reference: path)]) }
                            close()
                        } catch { action.failure = error.localizedDescription }
                    } label: {
                        Label(included ? "移除引用" : "引用到对话", systemImage: included ? "minus.circle" : "paperclip")
                            .frame(maxWidth: .infinity, minHeight: 32)
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
                    .tint(included ? Color.cloudSurface : .primary)
                    .foregroundStyle(included ? Color.primary : .cloudPaper)
                    .disabled(chat.busy || !chat.ready)
                    .padding().background(.bar)
                }
            }
        }
        .id(revision)
        .navigationTitle(name)
        .toolbar {
            ToolbarItem(placement: .principal) {
                Text(name).font(.headline).lineLimit(1).truncationMode(.middle)
                    .accessibilityAddTraits(.isHeader)
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .navigationBarBackButtonHidden(draft != nil)
        .confirmationDialog("放弃未保存的修改？", isPresented: $discarding, titleVisibility: .visible) {
            Button("放弃修改", role: .destructive) { draft = nil }
            Button("继续编辑", role: .cancel) {}
        }
        .quickLookPreview($preview)
        .settingsAction(action)
        .onDisappear {
            if preview == nil, let local {
                try? FileManager.default.removeItem(at: local.deletingLastPathComponent())
                self.local = nil
            }
        }
    }

    private func download() {
        if let local { preview = local; return }
        action.run {
            guard !name.isEmpty, !name.contains("/"), name != ".", name != ".." else {
                throw CloudError("文件名无效。")
            }
            let data = try await chat.api.rawFile(query: query)
            let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
            let url = directory.appendingPathComponent(name)
            do {
                try data.write(to: url, options: [.atomic, .completeFileProtection])
            } catch {
                try? FileManager.default.removeItem(at: directory)
                throw error
            }
            local = url
            preview = url
        }
    }
}
