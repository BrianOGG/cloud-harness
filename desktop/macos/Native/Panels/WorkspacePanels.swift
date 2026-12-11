import AppKit
import SwiftUI

enum PanelTab: String, CaseIterable, Identifiable {
    case files, terminal, browser, preview, changes, file

    var id: String { rawValue }

    var title: String {
        switch self {
        case .files: "文件"
        case .terminal: "终端"
        case .browser: "浏览器"
        case .preview: "端口预览"
        case .changes: "工作树"
        case .file: "文件内容"
        }
    }

    var compactTitle: String {
        switch self {
        case .preview: "预览"
        default: title
        }
    }

    var systemImage: String {
        switch self {
        case .files: "folder"
        case .terminal: "terminal"
        case .browser: "globe"
        case .preview: "network"
        case .changes: "arrow.triangle.branch"
        case .file: "doc.text"
        }
    }

    var shortcut: KeyEquivalent {
        switch self {
        case .files: "1"
        case .terminal: "2"
        case .browser: "3"
        case .preview: "4"
        case .changes: "5"
        case .file: "6"
        }
    }

    var shortcutLabel: String {
        switch self {
        case .files: "1"
        case .terminal: "2"
        case .browser: "3"
        case .preview: "4"
        case .changes: "5"
        case .file: "6"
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
    static let chatMinimumWidth = 400.0
    static let dividerWidth = 14.0

    let store: WorkspaceStore
    let attachments: AttachmentsModel
    let fileEditor = FileEditorState()
    @ObservationIgnored private var previewModels: [String: PreviewModel] = [:]
    var tab = PanelTab.files
    var openedFile: String?
    var visible = true
    var width: Double?
    var dragWidth: Double?

    init(store: WorkspaceStore) {
        self.store = store
        attachments = AttachmentsModel(store: store)
    }

    func show(_ tab: PanelTab) {
        self.tab = tab
        visible = true
    }

    func close() { visible = false }

    func openFile(_ path: String) {
        openedFile = path
        tab = .file
        visible = true
    }

    func closeFile() {
        openedFile = nil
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

    func previewModel(session: String?) -> PreviewModel {
        let key = session ?? ""
        if let model = previewModels[key] { return model }
        let model = PreviewModel(api: store.api, session: session)
        previewModels[key] = model
        return model
    }
}

@MainActor
enum WorkspacePanels {
    private static var states: [ObjectIdentifier: PanelsState] = [:]
    private static var registered = false

    /// Adds the panel toolbar items and the attachment row; called once per opened workspace.
    static func register(_ store: WorkspaceStore) {
        let state = PanelsState(store: store)
        // Only the current workspace has panels; the previous one's window goes with it.
        states.values.forEach { $0.close() }
        states = [ObjectIdentifier(store): state]
        store.runStarter = { [weak state] session, message, preferences in
            guard let state else { throw CancellationError() }
            return try await state.attachments.startRun(session: session, message: message, preferences: preferences)
        }
        guard !registered else { return }
        registered = true
        NativeRegistry.toolbarItems.append { store in AnyView(WorkspaceSwitcher(store: store)) }
        NativeRegistry.composerLeading.append { store in AnyView(AttachmentControl(store: store)) }
        NativeRegistry.composerAccessories.append { store in AnyView(AttachmentsBar(store: store)) }
    }

    static func state(for store: WorkspaceStore) -> PanelsState? { states[ObjectIdentifier(store)] }
}

/// Toolbar menu for switching to a recent workspace or choosing another folder.
private struct WorkspaceSwitcher: View {
    let store: WorkspaceStore
    @State private var recent: [String] = []

    var body: some View {
        Menu {
            Section("最近工作区") {
                ForEach(recent, id: \.self) { path in
                    Button { open(path) } label: {
                        Label((path as NSString).abbreviatingWithTildeInPath, systemImage: path == store.workspace.path ? "checkmark" : "folder")
                    }
                    .disabled(path == store.workspace.path)
                }
            }
            Divider()
            Button("打开工作区…", systemImage: "folder.badge.plus") { perform("chooseWorkspace", nil) }
            Button("在访达中显示", systemImage: "arrow.up.forward.app") { NSWorkspace.shared.activateFileViewerSelecting([store.workspace]) }
        } label: {
            Image(systemName: "folder")
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(.secondary)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle())
        }
        .menuStyle(.borderlessButton)
        .menuIndicator(.hidden)
        .fixedSize()
        .help(store.workspace.path)
        .onAppear(perform: reload)
        .onReceive(NotificationCenter.default.publisher(for: UserDefaults.didChangeNotification)) { _ in reload() }
    }

    private func reload() {
        let paths = UserDefaults.standard.stringArray(forKey: "recentWorkspaces") ?? []
        if paths != recent { recent = paths }
    }

    private func open(_ path: String) {
        let item = NSMenuItem()
        item.representedObject = path
        perform("openRecent:", item)
    }

    /// The app delegate owns workspace switching (unsaved-work checks, helper restart); reuse its menu actions.
    private func perform(_ action: String, _ sender: Any?) {
        NSApp.sendAction(Selector(action), to: NSApp.delegate, from: sender)
    }
}

/// Embedded right-hand workbench: one tab per panel, following the selected session.
struct EmbeddedPanelsView: View {
    @Bindable var panels: PanelsState

    var body: some View {
        let store = panels.store
        VStack(spacing: 0) {
            HStack(spacing: 0) {
                ForEach(visibleTabs) { tab in
                    PanelTabButton(
                        selection: $panels.tab,
                        tab: tab,
                        title: tab == .file ? panels.openedFile.map { ($0 as NSString).lastPathComponent } : nil,
                        close: tab == .file ? { panels.closeFile() } : nil
                    )
                }
                Spacer(minLength: NativeDesign.space2)
                Button("关闭面板", systemImage: "rectangle.righthalf") { panels.close() }
                    .labelStyle(.iconOnly)
                    .buttonStyle(NativeQuietButtonStyle())
                    .font(.system(size: 12))
                    .frame(width: 28, height: 28)
                    .accessibilityLabel("关闭工作区面板")
                    .keyboardShortcut("0", modifiers: [.command, .option])
                    .help("隐藏工作区面板（⌥⌘0）")
                    .padding(.trailing, 5)
            }
            .padding(.leading, 6)
            .padding(.top, 12)
            .frame(height: 52, alignment: .bottom)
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
                case .files: FilesPanel(api: store.api, session: store.selection, attachments: panels.attachments, editor: panels.fileEditor) { path in
                    panels.openFile(path)
                }
                case .terminal: TerminalPanel(api: store.api, session: store.selection)
                case .browser: BrowserPanel(api: store.api, session: store.selection)
                case .preview: PreviewPanel(model: panels.previewModel(session: store.selection))
                case .changes: WorktreePanel(api: store.api, session: store.selection)
                case .file:
                    if let openedFile = panels.openedFile {
                        FilesPanel(api: store.api, session: store.selection, attachments: panels.attachments, editor: panels.fileEditor, openedFile: openedFile)
                    } else {
                        ContentUnavailableView("没有打开的文件", systemImage: "doc.text")
                    }
                }
            }
            .id(panels.tab.rawValue + (panels.openedFile ?? "") + (store.selection ?? ""))
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(NativeDesign.canvas)
    }

    private var visibleTabs: [PanelTab] {
        var tabs = PanelTab.allCases.filter { $0 != .file }
        if panels.openedFile != nil { tabs.append(.file) }
        return tabs
    }
}

private struct PanelTabButton: View {
    @Binding var selection: PanelTab
    let tab: PanelTab
    var title: String?
    var close: (() -> Void)?

    var body: some View {
        HStack(spacing: 0) {
            Button {
                selection = tab
            } label: {
                Label(title ?? tab.compactTitle, systemImage: tab.systemImage)
                    .labelStyle(.titleAndIcon)
                    .font(.system(size: 12.5, weight: selection == tab ? .medium : .regular))
                    .foregroundStyle(selection == tab ? .primary : .secondary)
                    .padding(.leading, 9)
                    .padding(.trailing, close == nil ? 9 : 2)
                    .frame(height: 38)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .keyboardShortcut(tab.shortcut, modifiers: [.command, .option])
            if let close {
                Button(action: close) {
                    Image(systemName: "xmark")
                        .font(.system(size: 8.5, weight: .semibold))
                        .foregroundStyle(.tertiary)
                        .frame(width: 18, height: 38)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("关闭" + (title ?? tab.title))
                .padding(.trailing, 4)
            }
        }
        .background(selection == tab ? Color.primary.opacity(0.1) : .clear)
        .fixedSize()
        .accessibilityRepresentation {
            Button(title ?? tab.title) { selection = tab }
        }
        .help((title ?? tab.title) + "（⌥⌘" + tab.shortcutLabel + "）")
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
