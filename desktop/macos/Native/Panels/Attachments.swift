import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// Files and images attached to the next message of each session.
@MainActor
@Observable
final class AttachmentsModel {
    struct DraftImage: Identifiable {
        let id = UUID()
        let name: String
        let data: Data
        let thumbnail: NSImage
    }

    struct Draft {
        var files: [String] = []
        var images: [DraftImage] = []
        var isEmpty: Bool { files.isEmpty && images.isEmpty }
    }

    static let maxFiles = 10
    static let maxImages = 10
    static let maxImageBytes = 10 << 20
    static let maxTotalBytes = 20 << 20
    static let imageTypes: [UTType] = [.png, .jpeg, .gif, .webP]

    unowned let store: WorkspaceStore
    var drafts: [String: Draft] = [:]
    let sentThumbnails = NSCache<NSString, NSArray>()
    var notice: String?
    @ObservationIgnored private var noImages: Set<String>?

    init(store: WorkspaceStore) { self.store = store }

    private var key: String { store.selection ?? "" }
    var draft: Draft {
        get { drafts[key] ?? Draft() }
        set { drafts[key] = newValue.isEmpty ? nil : newValue }
    }

    func addReference(_ path: String) {
        guard !draft.files.contains(path) else { return }
        guard draft.files.count < Self.maxFiles else { notice = "最多引用 \(Self.maxFiles) 个文件"; return }
        draft.files.append(path)
    }

    func addImages(_ urls: [URL]) {
        for url in urls {
            guard let data = try? Data(contentsOf: url) else { notice = "无法读取 \(url.lastPathComponent)"; continue }
            addImage(data, name: url.lastPathComponent)
        }
    }

    func addImage(_ data: Data, name: String) {
        guard let image = NSImage(data: data), Self.supported(data) else { notice = "仅支持 PNG、JPEG、GIF、WebP 图片"; return }
        guard draft.images.count < Self.maxImages else { notice = "最多添加 \(Self.maxImages) 张图片"; return }
        guard data.count <= Self.maxImageBytes else { notice = "单张图片不能超过 10 MiB"; return }
        guard draft.images.reduce(data.count, { $0 + $1.data.count }) <= Self.maxTotalBytes else { notice = "图片总大小不能超过 20 MiB"; return }
        draft.images.append(DraftImage(name: name, data: data, thumbnail: image))
    }

    private static func supported(_ data: Data) -> Bool {
        let head = [UInt8](data.prefix(12))
        if head.starts(with: [0x89, 0x50, 0x4E, 0x47]) || head.starts(with: [0xFF, 0xD8, 0xFF]) || head.starts(with: [0x47, 0x49, 0x46, 0x38]) { return true }
        return head.count == 12 && head.starts(with: [0x52, 0x49, 0x46, 0x46]) && Array(head[8...]) == [0x57, 0x45, 0x42, 0x50]
    }

    /// Images on the pasteboard: copied image files, or bitmap data such as a screenshot.
    func paste() {
        let board = NSPasteboard.general
        if let urls = board.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true, .urlReadingContentsConformToTypes: Self.imageTypes.map(\.identifier)]) as? [URL], !urls.isEmpty {
            addImages(urls)
        } else if let png = board.data(forType: .png) {
            addImage(png, name: "粘贴的图片.png")
        } else if let tiff = board.data(forType: .tiff), let png = NSBitmapImageRep(data: tiff)?.representation(using: .png, properties: [:]) {
            addImage(png, name: "粘贴的图片.png")
        } else {
            notice = "剪贴板中没有图片"
        }
    }

    func chooseUploads() {
        let panel = NSOpenPanel()
        panel.prompt = "上传"
        panel.message = "文件和文件夹会复制到当前工作区。可通过「引用工作区文件」添加到对话。"
        panel.allowsMultipleSelection = true
        panel.canChooseDirectories = true
        guard panel.runModal() == .OK else { return }
        let files = FilesModel(api: store.api, session: store.selection)
        files.root = store.selectedSession?.workspace ?? store.workspace.path
        let urls = panel.urls
        Task {
            let count = await files.upload(urls, into: "")
            if let error = files.error { notice = error }
            else if count > 0 { notice = "已上传 \(count) 个文件到工作区" }
        }
    }

    func chooseImages() {
        let panel = NSOpenPanel()
        panel.prompt = "添加"
        panel.allowedContentTypes = Self.imageTypes
        panel.allowsMultipleSelection = true
        if panel.runModal() == .OK { addImages(panel.urls) }
    }

    /// Starts the run with the session's attachments, and clears them once the server has accepted it.
    func startRun(session: String, message: String, preferences: SessionPreferences?, plan: Bool,
                  draftSession: String?) async throws -> RunView {
        // A first message is drafted before its session exists, under the empty key.
        let fresh = store.selection == session && store.messages.isEmpty && store.runs.isEmpty
        let source = draftSession == nil || (drafts[session] == nil && fresh) ? "" : session
        let draft = drafts[source] ?? Draft()
        var extra: [String: Any] = [:]
        if !draft.files.isEmpty { extra["files"] = draft.files }
        var uploaded: [String] = []
        if !draft.images.isEmpty {
            if noImages == nil { noImages = await store.api.modelsWithoutImages() }
            if let model = preferences?.modelId, noImages?.contains(model) == true {
                throw APIError(status: 0, message: "当前模型不支持图片输入，请移除图片或更换模型")
            }
            do {
                for image in draft.images { uploaded.append(try await store.api.uploadImage(session: session, data: image.data)) }
            } catch {
                for id in uploaded { await store.api.discardImage(session: session, id: id) }
                throw error
            }
            extra["image_ids"] = uploaded
        }
        do {
            let run = try await store.api.createRun(session, message: message, preferences: preferences, plan: plan, extra: extra)
            if !draft.images.isEmpty {
                sentThumbnails.countLimit = 8
                let images = draft.images.map { image in
                    NSImage(size: NSSize(width: 36, height: 36), flipped: false) { rect in
                        image.thumbnail.draw(in: rect)
                        return true
                    }
                }
                sentThumbnails.setObject(images as NSArray, forKey: run.id as NSString)
            }
            if let current = drafts[source], current.files == draft.files,
               current.images.map(\.id) == draft.images.map(\.id) {
                drafts[source] = nil
            }
            return run
        } catch {
            for id in uploaded { await store.api.discardImage(session: session, id: id) }
            throw error
        }
    }
}

/// Plus-menu inside the composer's control row. The chips themselves appear
/// above the editor only after something is attached.
struct AttachmentControl: View {
    let store: WorkspaceStore
    @Binding var picking: Bool
    let expanded: Bool
    let toggle: () -> Void
    @State private var targeted = false

    var body: some View {
        if let model = WorkspacePanels.state(for: store)?.attachments {
            Button(action: toggle) {
                Image(systemName: expanded ? "xmark" : "plus")
                    .font(.system(size: 16))
                    .frame(width: 30, height: 30)
                    .background(Color.primary.opacity(targeted || expanded ? 0.08 : 0), in: Circle())
                    .contentShape(Rectangle())
            }
            .buttonStyle(NativeQuietButtonStyle())
            .accessibilityLabel(expanded ? "收起菜单" : "附件与命令")
            .help(expanded ? "收起菜单（Esc）" : "附件与命令（/）")
            .popover(isPresented: $picking, arrowEdge: .top) { ProjectFilePicker(store: store, model: model) }
            .onDrop(of: [.fileURL], isTargeted: $targeted) { providers in
                for provider in providers {
                    _ = provider.loadObject(ofClass: URL.self) { url, _ in
                        guard let url else { return }
                        Task { @MainActor in drop(url, model) }
                    }
                }
                return true
            }
        }
    }

    private func drop(_ url: URL, _ model: AttachmentsModel) {
        let type = UTType(filenameExtension: url.pathExtension)
        if let type, AttachmentsModel.imageTypes.contains(where: { type.conforms(to: $0) }) {
            model.addImages([url])
            return
        }
        guard store.api.local else { model.notice = "请先上传到远程工作区，再引用文件"; return }
        let root = store.currentDirectory.standardizedFileURL.resolvingSymlinksInPath().path + "/"
        let path = url.standardizedFileURL.resolvingSymlinksInPath().path
        if path.hasPrefix(root) {
            model.addReference(String(path.dropFirst(root.count)))
        } else {
            model.notice = "只能引用工作区内的文件；可先在“文件”面板上传"
        }
    }
}

/// Context strip above the composer, shown only when the draft has attachments.
struct AttachmentsBar: View {
    let store: WorkspaceStore
    @State private var targeted = false

    var body: some View {
        if let model = WorkspacePanels.state(for: store)?.attachments {
            content(model)
        }
    }

    @ViewBuilder private func content(_ model: AttachmentsModel) -> some View {
        let draft = model.draft
        if !draft.isEmpty || model.notice != nil {
            HStack(spacing: 6) {
                Image(systemName: "paperclip").font(.caption).foregroundStyle(.tertiary)
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(draft.files, id: \.self) { path in
                            chip(title: (path as NSString).lastPathComponent, help: path) {
                                Image(systemName: "doc.text").foregroundStyle(.secondary)
                            } remove: { model.draft.files.removeAll { $0 == path } }
                        }
                        ForEach(draft.images) { image in
                            chip(title: image.name, help: image.name) {
                                Image(nsImage: image.thumbnail).resizable().scaledToFill().frame(width: 18, height: 18).clipShape(RoundedRectangle(cornerRadius: 3))
                            } remove: { model.draft.images.removeAll { $0.id == image.id } }
                        }
                    }
                }
                if let notice = model.notice {
                    Text(notice).font(.caption).foregroundStyle(.orange).lineLimit(1)
                        .task(id: notice) {
                            try? await Task.sleep(for: .seconds(4))
                            if !Task.isCancelled { model.notice = nil }
                        }
                }
            }
            .frame(height: 32)
            .controlSize(.small)
            .padding(.vertical, 2)
            .background { if targeted { RoundedRectangle(cornerRadius: 6).fill(.tint.opacity(0.15)) } }
            .onDrop(of: [.fileURL], isTargeted: $targeted) { providers in
                for provider in providers {
                    _ = provider.loadObject(ofClass: URL.self) { url, _ in
                        guard let url else { return }
                        Task { @MainActor in drop(url, model) }
                    }
                }
                return true
            }
        }
    }

    /// Dropped images become image attachments; other files inside the workspace become references.
    private func drop(_ url: URL, _ model: AttachmentsModel) {
        let type = UTType(filenameExtension: url.pathExtension)
        if let type, AttachmentsModel.imageTypes.contains(where: { type.conforms(to: $0) }) {
            model.addImages([url])
            return
        }
        guard store.api.local else { model.notice = "请先上传到远程工作区，再引用文件"; return }
        let root = store.currentDirectory.standardizedFileURL.resolvingSymlinksInPath().path + "/"
        let path = url.standardizedFileURL.resolvingSymlinksInPath().path
        if path.hasPrefix(root) {
            model.addReference(String(path.dropFirst(root.count)))
        } else {
            model.notice = "只能引用工作区内的文件；可先在“文件”面板上传"
        }
    }

    private func chip(title: String, help: String, @ViewBuilder icon: () -> some View, remove: @escaping () -> Void) -> some View {
        HStack(spacing: 4) {
            icon()
            Text(title).font(.callout).lineLimit(1).truncationMode(.middle).frame(maxWidth: 180)
            Button(action: remove) { Image(systemName: "xmark.circle.fill").foregroundStyle(.secondary) }
                .buttonStyle(.plain).help("移除").accessibilityLabel("移除 \(title)")
        }
        .padding(.horizontal, 6).padding(.vertical, 3)
        .background(.quaternary, in: Capsule())
        .help(help)
    }
}

/// Search popover over `/v1/project-files`.
private struct ProjectFilePicker: View {
    let store: WorkspaceStore
    let model: AttachmentsModel
    @State private var query = ""
    @State private var files: [String] = []
    @State private var truncated = false
    @State private var failure: String?
    @State private var highlighted: String?
    @FocusState private var focused: Bool
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        VStack(spacing: 0) {
            TextField("搜索工作区文件", text: $query)
                .textFieldStyle(.roundedBorder).focused($focused).padding(10)
                .onSubmit { if let path = highlighted ?? files.first { pick(path) } }
            Divider()
            List(files, id: \.self, selection: $highlighted) { path in
                HStack {
                    Image(systemName: model.draft.files.contains(path) ? "checkmark.circle.fill" : "doc.text").foregroundStyle(.secondary)
                    Text(path).lineLimit(1).truncationMode(.head)
                }
                .contentShape(Rectangle())
                .onTapGesture { pick(path) }
            }
            .overlay {
                if let failure { ContentUnavailableView("搜索失败", systemImage: "exclamationmark.triangle", description: Text(failure)) }
                else if files.isEmpty { ContentUnavailableView("没有匹配的文件", systemImage: "magnifyingglass") }
            }
            if truncated { Text("结果过多，请输入更多字符以缩小范围。").font(.caption).foregroundStyle(.secondary).padding(6) }
        }
        .frame(width: 380, height: 320)
        .onAppear { focused = true }
        .task(id: query) {
            try? await Task.sleep(for: .milliseconds(150))
            guard !Task.isCancelled else { return }
            do {
                let result = try await store.api.projectFiles(session: store.selection, matching: query)
                files = result.files
                truncated = result.truncated
                failure = nil
            } catch is CancellationError {
            } catch { failure = panelMessage(error) }
        }
    }

    private func pick(_ path: String) {
        model.addReference(path)
        dismiss()
    }
}
