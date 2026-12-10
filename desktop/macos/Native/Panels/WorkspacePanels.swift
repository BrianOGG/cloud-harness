import AppKit
import SwiftUI

enum PanelTab: String, CaseIterable, Identifiable {
    case files, terminal, browser, preview, changes

    var id: String { rawValue }

    var title: String {
        switch self {
        case .files: "文件"
        case .terminal: "终端"
        case .browser: "浏览器"
        case .preview: "端口预览"
        case .changes: "工作树"
        }
    }

    var systemImage: String {
        switch self {
        case .files: "folder"
        case .terminal: "terminal"
        case .browser: "globe"
        case .preview: "network"
        case .changes: "arrow.triangle.branch"
        }
    }

    var shortcut: KeyEquivalent {
        switch self {
        case .files: "1"
        case .terminal: "2"
        case .browser: "3"
        case .preview: "4"
        case .changes: "5"
        }
    }

    var shortcutLabel: String {
        switch self {
        case .files: "1"
        case .terminal: "2"
        case .browser: "3"
        case .preview: "4"
        case .changes: "5"
        }
    }
}

/// Panel state for one open workspace: the panel window and the composer's draft attachments.
@MainActor
@Observable
final class PanelsState {
    let store: WorkspaceStore
    let attachments: AttachmentsModel
    var tab = PanelTab.files
    @ObservationIgnored private var window: NSWindow?
    @ObservationIgnored private var closing: NSObjectProtocol?

    init(store: WorkspaceStore) {
        self.store = store
        attachments = AttachmentsModel(store: store)
    }

    func show(_ tab: PanelTab) {
        self.tab = tab
        if window == nil {
            let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 980, height: 640),
                                  styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
            let host = NSHostingView(rootView: PanelsView(panels: self))
            host.sceneBridgingOptions = [.toolbars, .title]
            window.contentView = host
            window.isReleasedWhenClosed = false
            window.toolbarStyle = .unified
            window.tabbingMode = .disallowed
            window.minSize = NSSize(width: 640, height: 400)
            window.setFrameAutosaveName("WorkspacePanels")
            if window.frame.origin == .zero { window.center() }
            // Dropping the content on close ends the terminal and browser streams.
            closing = NotificationCenter.default.addObserver(forName: NSWindow.willCloseNotification, object: window, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.discardWindow() }
            }
            self.window = window
        }
        window?.makeKeyAndOrderFront(nil)
    }

    func close() { window?.close() }

    private func discardWindow() {
        if let closing { NotificationCenter.default.removeObserver(closing) }
        closing = nil
        window?.contentView = nil
        window = nil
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
        NativeRegistry.toolbarItems.append { store in AnyView(PanelsMenu(store: store)) }
        NativeRegistry.composerLeading.append { store in AnyView(AttachmentControl(store: store)) }
        NativeRegistry.composerAccessories.append { store in AnyView(AttachmentsBar(store: store)) }
    }

    static func state(for store: WorkspaceStore) -> PanelsState? { states[ObjectIdentifier(store)] }
}

/// Toolbar menu that opens the workspace panels window.
private struct PanelsMenu: View {
    let store: WorkspaceStore

    var body: some View {
        Menu("工作区面板", systemImage: "rectangle.split.2x1") {
            ForEach(PanelTab.allCases) { tab in
                Button(tab.title, systemImage: tab.systemImage) { WorkspacePanels.state(for: store)?.show(tab) }
                    .keyboardShortcut(tab.shortcut, modifiers: [.command, .option])
            }
        }
        .help("文件、终端、浏览器、端口预览与工作树")
    }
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
        }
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

/// Content of the panels window: one tab per panel, following the selected session.
private struct PanelsView: View {
    @Bindable var panels: PanelsState

    var body: some View {
        let store = panels.store
        Group {
            switch panels.tab {
            case .files: FilesPanel(api: store.api, session: store.selection, attachments: panels.attachments)
            case .terminal: TerminalPanel(api: store.api, session: store.selection)
            case .browser: BrowserPanel(api: store.api, session: store.selection)
            case .preview: PreviewPanel(api: store.api, session: store.selection)
            case .changes: WorktreePanel(api: store.api, session: store.selection)
            }
        }
        .id(panels.tab.rawValue + (store.selection ?? ""))
        .frame(minWidth: 640, minHeight: 360)
        .navigationTitle(panels.tab.title)
        .navigationSubtitle(store.selectedSession.map { store.title(for: $0) } ?? store.workspace.lastPathComponent)
        .toolbar {
            ToolbarItemGroup(placement: .principal) {
                ForEach(PanelTab.allCases) { tab in
                    PanelTabButton(selection: $panels.tab, tab: tab)
                }
            }
        }
    }
}

private struct PanelTabButton: View {
    @Binding var selection: PanelTab
    let tab: PanelTab

    var body: some View {
        Button {
            selection = tab
        } label: {
            Label(tab.title, systemImage: tab.systemImage)
                .labelStyle(.titleAndIcon)
                .font(.system(size: 11.5, weight: selection == tab ? .medium : .regular))
                .foregroundStyle(selection == tab ? .primary : .secondary)
                .padding(.horizontal, 10).padding(.vertical, 5)
                .background(selection == tab ? NativeDesign.elevated : .clear, in: Capsule())
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .fixedSize()
        .accessibilityRepresentation {
            Button(tab.title) { selection = tab }
        }
        .help(tab.title + "（⌥⌘" + tab.shortcutLabel + "）")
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
