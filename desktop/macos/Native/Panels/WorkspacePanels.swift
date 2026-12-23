import AppKit
import SwiftUI

enum PanelTab: String, CaseIterable, Identifiable {
    case start, files, terminal, browser, changes, file, inspector

    var id: String { rawValue }

    var title: String {
        switch self {
        case .start: "开始"
        case .inspector: "运行详情"
        case .files: "文件"
        case .terminal: "终端"
        case .browser: "浏览器"
        case .changes: "工作树"
        case .file: "文件内容"
        }
    }

    var systemImage: String {
        switch self {
        case .start: "safari"
        case .inspector: "list.bullet.rectangle"
        case .files: "folder"
        case .terminal: "terminal"
        case .browser: "globe"
        case .changes: "arrow.triangle.branch"
        case .file: "doc.text"
        }
    }

    var shortcut: KeyEquivalent { KeyEquivalent(Character(shortcutLabel)) }

    var shortcutLabel: String {
        switch self {
        case .start: "6"
        case .inspector: "5"
        case .files: "1"
        case .terminal: "2"
        case .browser: "3"
        case .changes: "4"
        case .file: "7"
        }
    }
}

/// Panel state for one open workspace: the embedded workbench and the composer's draft attachments.
@MainActor
@Observable
final class PanelsState {
    // DeepSeek Harness column geometry: the center protects 400pt, the right
    // workbench clamps at 300pt, starts at 45% of the whole frame, and never exceeds 70%.
    static let minimumWidth = 300.0
    static let maximumRatio = 0.7
    static let defaultRatio = 0.45
    static let chatMinimumWidth = 456.0
    static let dividerWidth = 14.0

    let store: WorkspaceStore
    let attachments: AttachmentsModel
    @ObservationIgnored private var editors: [String?: FileEditorState] = [:]
    var hasOpenEditor: Bool { editors.values.contains { $0.editingPath != nil } }

    var fileEditor: FileEditorState {
        let session = store.selection
        if let existing = editors[session] { return existing }
        let editor = FileEditorState()
        editors[session] = editor
        return editor
    }
    var tab = PanelTab.start
    var openedFile: String?
    var pendingFile: (path: String, editor: FileEditorState)?
    var browserDestination: URL?
    var visible = false
    var compactPresented = false
    var width: Double?
    var dragWidth: Double?

    // Keep navigation only. The new workspace reloads the file through its own API.
    struct Snapshot {
        let tab: PanelTab
        let openedFile: String?
        let markdownPosition: (path: String, fraction: CGFloat)?
        let visible: Bool
        let width: Double?
    }

    var snapshot: Snapshot {
        Snapshot(tab: tab, openedFile: openedFile, markdownPosition: fileEditor.markdownPosition,
                 visible: visible, width: width)
    }

    func restore(_ snapshot: Snapshot) {
        guard !visible else { return }
        openedFile = snapshot.openedFile
        fileEditor.markdownPosition = snapshot.markdownPosition
        tab = snapshot.tab
        width = snapshot.width
        visible = snapshot.visible
    }

    init(store: WorkspaceStore) {
        self.store = store
        attachments = AttachmentsModel(store: store)
    }

    func show(_ tab: PanelTab) {
        self.tab = tab
        visible = true
    }

    func close() {
        compactPresented = false
        visible = false
    }

    func fileRenamed(from old: String, to new: String) {
        func updated(_ path: String?) -> String? {
            guard let path, path == old || path.hasPrefix(old + "/") else { return path }
            return new + path.dropFirst(old.count)
        }
        openedFile = updated(openedFile)
        fileEditor.editingPath = updated(fileEditor.editingPath)
        if let pendingFile, let path = updated(pendingFile.path) {
            self.pendingFile = (path, pendingFile.editor)
        }
    }

    func openFile(_ path: String) {
        if fileEditor.saving { return }
        if let editing = fileEditor.editingPath, editing != path || fileEditor.sessionID != store.selection {
            pendingFile = (path, fileEditor)
            return
        }
        openedFile = path
        tab = .file
        visible = true
    }

    func openLink(_ url: URL, relativeTo folder: String = "") -> OpenURLAction.Result {
        if let scheme = url.scheme?.lowercased(), ["http", "https"].contains(scheme),
           url.host != nil, url.user == nil, url.password == nil {
            guard store.selection != nil else { return .systemAction }
            browserDestination = url
            show(.browser)
            return .handled
        }
        let root = store.selectedSession?.workspace ?? store.workspace.path
        guard let path = MessageLinks.filePath(url, root: root, relativeTo: folder) else {
            store.errorMessage = "只能打开当前工作区的文件或 HTTP、HTTPS 网址。"
            return .discarded
        }
        show(.file)
        openFile(path)
        return .handled
    }

    func closeFile() {
        openedFile = nil
        fileEditor.markdownPosition = nil
        if tab == .file { tab = .files }
    }

    func fits(in detailWidth: CGFloat) -> Bool {
        Double(detailWidth) - Self.chatMinimumWidth >= Self.minimumWidth
    }

    func defaultWidth(viewportWidth: CGFloat) -> Double {
        max(Self.minimumWidth, Double(viewportWidth) * Self.defaultRatio)
    }

    func clampedWidth(_ width: Double, viewportWidth: CGFloat, detailWidth: CGFloat) -> Double {
        let proportionalMaximum = Double(viewportWidth) * Self.maximumRatio
        let available = Double(detailWidth) - Self.chatMinimumWidth
        let clamped = min(proportionalMaximum, max(Self.minimumWidth, width))
        return min(clamped, available)
    }

    func width(viewportWidth: CGFloat, detailWidth: CGFloat) -> Double {
        clampedWidth(width ?? defaultWidth(viewportWidth: viewportWidth), viewportWidth: viewportWidth, detailWidth: detailWidth)
    }
}

@MainActor
enum WorkspacePanels {
    private static var states: [ObjectIdentifier: PanelsState] = [:]
    private static var registered = false

    /// Adds the attachment row; called once per opened workspace.
    static func register(_ store: WorkspaceStore) {
        let state = PanelsState(store: store)
        // Only the current workspace has panels; the previous one's window goes with it.
        states.values.forEach { $0.close() }
        states = [ObjectIdentifier(store): state]
        store.runStarter = { [weak state] session, message, preferences, plan, origin in
            guard let state else { throw CancellationError() }
            return try await state.attachments.startRun(session: session, message: message, preferences: preferences,
                                                        plan: plan, draftSession: origin)
        }
        guard !registered else { return }
        registered = true
        NativeRegistry.composerAccessories.append { store in AnyView(AttachmentsBar(store: store)) }
    }

    static func state(for store: WorkspaceStore) -> PanelsState? { states[ObjectIdentifier(store)] }
}

/// Embedded right-hand workbench: one tab per panel, following the selected session.
struct EmbeddedPanelsView: View {
    @Bindable var panels: PanelsState
    var overlay = false

    var body: some View {
        let store = panels.store
        VStack(spacing: 0) {
            HStack(spacing: 3) {
                if panels.tab == .start {
                    Label("开始", systemImage: "safari")
                        .font(.system(size: 13, weight: .medium))
                        .padding(.leading, 10)
                } else if overlay {
                    toolPicker
                } else {
                    ViewThatFits(in: .horizontal) {
                        tabs
                        toolPicker
                    }
                }
                Spacer(minLength: 0)
                Button("关闭工作台", systemImage: overlay ? "xmark" : "sidebar.right") { panels.close() }
                    .labelStyle(.iconOnly)
                    .buttonStyle(NativeQuietButtonStyle())
                    .font(.system(size: 12))
                    .frame(width: 28, height: 28)
                    .accessibilityLabel("关闭工作台")
                    .keyboardShortcut("0", modifiers: [.command, .option])
                    .help("隐藏工作台（⌥⌘0）")
                    .padding(.trailing, 5)
            }
            .padding(.leading, overlay ? 84 : 6)
            .frame(height: 52)
            .background {
                ZStack {
                    NativeDesign.canvas
                    WindowDragRegion()
                }
            }
            .overlay(alignment: .bottom) {
                Rectangle().fill(NativeDesign.hairline.opacity(0.8)).frame(height: 0.5)
            }
            Group {
                switch panels.tab {
                case .start: WorkbenchStart(panels: panels)
                case .inspector: NativeRegistry.inspector?(store)
                case .files: FilesPanel(api: store.api, session: store.selection, attachments: panels.attachments, editor: panels.fileEditor, didRename: panels.fileRenamed) { path in
                    panels.openFile(path)
                }
                case .terminal: TerminalPanel(api: store.api, session: store.selection)
                case .browser: BrowserPanel(api: store.api, session: store.selection, destination: $panels.browserDestination)
                case .changes: WorktreePanel(api: store.api, session: store.selection, run: RunsStore.of(store).latestRoot)
                case .file:
                    if let openedFile = panels.openedFile {
                        FilesPanel(api: store.api, session: store.selection, attachments: panels.attachments,
                                   editor: panels.fileEditor, openedFile: openedFile, didRename: panels.fileRenamed, openFile: panels.openFile)
                            .environment(\.openURL, OpenURLAction { panels.openLink($0, relativeTo: FilesModel.parent(openedFile)) })
                    } else {
                        ContentUnavailableView("没有打开的文件", systemImage: "doc.text")
                    }
                }
            }
            .id(panels.tab.rawValue + (store.selection ?? ""))
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(NativeDesign.canvas)
        .confirmationDialog("放弃未保存的编辑并切换文件？", isPresented: Binding(
            get: { panels.pendingFile?.editor === panels.fileEditor },
            set: { if !$0 { panels.pendingFile = nil } }
        ), presenting: panels.pendingFile) { pending in
            Button("放弃并切换", role: .destructive) {
                guard pending.editor === panels.fileEditor, !pending.editor.saving else { return }
                pending.editor.clear()
                panels.openFile(pending.path)
            }
            Button("取消", role: .cancel) {}
        }
        .onChange(of: store.selection) { panels.pendingFile = nil }
    }

    private var toolPicker: some View {
        let available = PanelTab.allCases.filter { $0 != .file || panels.openedFile != nil }
        return HStack(spacing: 2) {
            Image(systemName: panels.tab.systemImage).foregroundStyle(.secondary).accessibilityHidden(true)
            NativeChoice(title: "工作台 · " + panels.tab.title, options: available.map { ($0, $0.title) },
                         selection: Binding(get: { panels.tab }, set: { panels.show($0) }),
                         showsTitle: false, compact: true, display: panels.tab.title)
            .background {
                ForEach(available) { tab in
                    Button(tab.title) { panels.show(tab) }
                        .keyboardShortcut(tab.shortcut, modifiers: [.command, .option])
                        .hidden()
                }
            }
            .fixedSize()
            if panels.tab == .file {
                Button("关闭文件", systemImage: "xmark.circle") { panels.closeFile() }
                    .labelStyle(.iconOnly)
                    .buttonStyle(NativeQuietButtonStyle())
                    .help("关闭文件")
            }
        }
    }

    private var tabs: some View {
        HStack(spacing: 2) {
            ForEach(PanelTab.allCases) { tab in
                if tab != .start && (tab != .file || panels.openedFile != nil) {
                    let title = tab == .file ? ((panels.openedFile ?? "") as NSString).lastPathComponent : tab.title
                    Button {
                        panels.show(tab)
                    } label: {
                        HStack(spacing: 5) {
                            Image(systemName: tab.systemImage)
                            Text(title).lineLimit(1).truncationMode(.middle)
                        }
                        .font(.system(size: 12.5, weight: panels.tab == tab ? .medium : .regular))
                        .frame(minWidth: 18, minHeight: 30)
                        .padding(.horizontal, 8)
                        .foregroundStyle(panels.tab == tab ? .primary : .secondary)
                        .background(panels.tab == tab ? Color.primary.opacity(0.08) : .clear,
                                    in: RoundedRectangle(cornerRadius: NativeDesign.radiusSmall))
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(NativeQuietButtonStyle())
                    .keyboardShortcut(tab.shortcut, modifiers: [.command, .option])
                    .accessibilityLabel(title)
                    .accessibilityAddTraits(panels.tab == tab ? .isSelected : [])
                    .help(title + "（⌥⌘" + tab.shortcutLabel + "）")
                    if tab == .file {
                        Button("关闭文件", systemImage: "xmark") { panels.closeFile() }
                            .labelStyle(.iconOnly)
                            .buttonStyle(NativeQuietButtonStyle())
                            .frame(width: 24, height: 28)
                            .help("关闭文件")
                    }
                }
            }
        }
        .fixedSize()
        .background {
            Button("开始") { panels.show(.start) }
                .keyboardShortcut(PanelTab.start.shortcut, modifiers: [.command, .option])
                .hidden()
        }
    }
}

private struct WorkbenchStart: View {
    let panels: PanelsState
    @State private var hovered: PanelTab?
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        GeometryReader { bounds in
            ScrollView {
                VStack(spacing: 12) {
                    entry(.files, "工作区文件", "浏览和编辑文件")
                    entry(.terminal, "终端", "在工作区运行命令")
                    entry(.browser, "浏览器", "浏览网页")
                    entry(.changes, "工作树", "查看工作区更改")
                    entry(.inspector, "运行详情", "查看轨迹、用量和更改")
                    if let file = panels.openedFile {
                        entry(.file, (file as NSString).lastPathComponent, "继续编辑")
                    }
                }
                .frame(maxWidth: 380)
                .padding(20)
                .frame(maxWidth: .infinity, minHeight: bounds.size.height)
            }
        }
    }

    private func entry(_ tab: PanelTab, _ title: String, _ detail: String) -> some View {
        Button {
            panels.show(tab)
        } label: {
            HStack(spacing: 12) {
                Image(systemName: tab.systemImage)
                    .font(.system(size: 18))
                    .foregroundStyle(.secondary)
                    .frame(width: 24)
                VStack(alignment: .leading, spacing: 4) {
                    Text(title).font(.system(size: 14, weight: .medium)).lineLimit(1).truncationMode(.middle)
                    Text(detail).font(.callout).foregroundStyle(.secondary)
                }
                Spacer(minLength: 2)
                Text("⌥⌘" + tab.shortcutLabel).font(.callout).foregroundStyle(.secondary)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
            .background(hovered == tab ? NativeDesign.hoverFill(colorScheme: colorScheme) : NativeDesign.subtleFill(colorScheme: colorScheme),
                        in: RoundedRectangle(cornerRadius: NativeDesign.radiusMedium))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 ? tab : nil }
        .keyboardShortcut(tab.shortcut, modifiers: [.command, .option])
    }
}

/// Inline banner for a failed panel request.
struct PanelError: View {
    let message: String
    var retry: (() -> Void)?

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.yellow)
            Text(message).font(.callout).lineLimit(3).textSelection(.enabled)
            Spacer()
            if let retry { Button("重试", action: retry).controlSize(.small) }
        }
        .padding(.horizontal, 12).padding(.vertical, 8)
        .background(.bar)
    }
}

func panelMessage(_ error: Error) -> String {
    (error as? APIError)?.message ?? error.localizedDescription
}
