import AppKit
import SwiftUI

/// Extension points later panes register into, so feature work adds files instead of editing the shell.
@MainActor
enum NativeRegistry {
    /// Trailing inspector for the selected session (run trace, changes, sub-agents).
    static var inspector: ((WorkspaceStore) -> AnyView)?
    /// Extra content shown above the composer for the active run (plan review, goal card, follow-ups).
    static var composerAccessories: [(WorkspaceStore) -> AnyView] = []
    /// Leading controls inside the composer, closest to the add/attachment action.
    static var composerLeading: [(WorkspaceStore) -> AnyView] = []
    /// Ways to resume a run paused on budget or an unconfirmed tool result, shown beside Stop.
    static var blockedRunActions: [(WorkspaceStore, RunView) -> AnyView] = []
    /// Extra toolbar items for the workspace panels (files, terminal, browser, preview).
    static var toolbarItems: [(WorkspaceStore) -> AnyView] = []
    /// Tabs of the Settings window, in display order.
    static var settingsPanes: [SettingsPane] = []
}

struct SettingsPane: Identifiable {
    let id: String
    let title: String
    let systemImage: String
    let content: (WorkspaceStore) -> AnyView
}

struct RootView: View {
    @Bindable var store: WorkspaceStore
    @State private var columns: NavigationSplitViewVisibility = .all
    @State private var showInspector = false

    var body: some View {
        NavigationSplitView(columnVisibility: $columns) {
            SidebarView(store: store)
                .navigationSplitViewColumnWidth(min: 264, ideal: 280, max: 420)
        } detail: {
            GeometryReader { proxy in
                let sidebarWidth = columns == .detailOnly ? 0.0 : (store.sidebarWidth ?? 280)
                let viewportWidth = proxy.size.width + sidebarWidth
                Group {
                    if let panels = WorkspacePanels.state(for: store), panels.visible, panels.fits(in: proxy.size.width) {
                        HStack(spacing: 0) {
                            ChatView(store: store)
                                .frame(minWidth: CGFloat(PanelsState.chatMinimumWidth), maxWidth: .infinity, maxHeight: .infinity)
                            EmbeddedPanelsView(panels: panels)
                                .frame(width: panels.width(viewportWidth: viewportWidth, detailWidth: proxy.size.width), height: proxy.size.height)
                                .overlay(alignment: .leading) {
                                    WorkbenchDivider { translation, ended in
                                        if panels.dragWidth == nil { panels.dragWidth = panels.width(viewportWidth: viewportWidth, detailWidth: proxy.size.width) }
                                        let start = panels.dragWidth ?? panels.width(viewportWidth: viewportWidth, detailWidth: proxy.size.width)
                                        panels.width = panels.clampedWidth(start - Double(translation), viewportWidth: viewportWidth, detailWidth: proxy.size.width)
                                        if ended { panels.dragWidth = nil }
                                    }
                                    .frame(width: CGFloat(PanelsState.dividerWidth), height: proxy.size.height)
                                }
                        }
                    } else {
                        ChatView(store: store)
                    }
                }
                .navigationTitle(store.selectedSession.map(store.title(for:)) ?? "新对话")
                .toolbar { toolbar }
                .inspector(isPresented: $showInspector) {
                    if let inspector = NativeRegistry.inspector {
                        inspector(store).inspectorColumnWidth(min: 280, ideal: 340, max: 520)
                    } else {
                        ContentUnavailableView("运行详情", systemImage: "sidebar.trailing", description: Text("选择一次运行以查看轨迹与变更。"))
                    }
                }
            }
            .navigationSplitViewColumnWidth(min: 420, ideal: 720, max: .infinity)
        }
        .task { await store.start() }
        .task(id: store.selection) { await store.open(store.selection) }
        .alert("操作失败", isPresented: Binding(get: { store.errorMessage != nil }, set: { if !$0 { store.errorMessage = nil } })) {
            Button("好") { store.errorMessage = nil }
        } message: { Text(store.errorMessage ?? "") }
        .onChange(of: store.blockedRun?.id) { _, run in
            if run != nil { Attention.post("需要你的处理", store.selectedSession.map(store.title(for:)) ?? "运行正在等待审批或回答。") }
        }
        .onChange(of: store.activeRun?.id) { old, run in
            if old != nil, run == nil { Attention.post("运行已结束", store.selectedSession.map(store.title(for:)) ?? "") }
        }
        .onReceive(NotificationCenter.default.publisher(for: .nativeCommand)) { note in
            switch note.object as? String {
            case "new-chat": store.newChat()
            case "sidebar": withAnimation { columns = columns == .detailOnly ? .all : .detailOnly }
            case "settings": NativeSettings.show(store)
            case "inspector": showInspector = true
            case "toggle-inspector": showInspector.toggle()
            case "stop": Task { await store.cancelActiveRun() }
            case "rename-session": store.requestRenameSelected()
            case "archive-session":
                if let session = store.selectedSession {
                    Task { await store.setArchived(session.id, session.archivedAt == nil) }
                }
            case "delete-session": store.requestDeleteSelected()
            default: break
            }
        }
    }

    @ToolbarContentBuilder private var toolbar: some ToolbarContent {
        ToolbarItem(placement: .navigation) {
            Button("新对话", systemImage: "square.and.pencil") { store.newChat() }.help("新对话（⌘N）")
        }
        ToolbarItemGroup(placement: .primaryAction) {
            ForEach(Array(NativeRegistry.toolbarItems.enumerated()), id: \.offset) { _, item in item(store) }
            Button("运行详情", systemImage: "sidebar.trailing") { showInspector.toggle() }.help("显示或隐藏运行详情")
        }
    }
}

private struct WorkbenchDivider: NSViewRepresentable {
    let resize: (CGFloat, Bool) -> Void

    func makeNSView(context: Context) -> WorkbenchDividerNSView {
        let view = WorkbenchDividerNSView()
        view.resize = resize
        return view
    }

    func updateNSView(_ view: WorkbenchDividerNSView, context: Context) {
        view.resize = resize
    }
}

/// Native hit target for the workbench divider. SwiftUI gestures on a mostly
/// transparent one-pixel Divider only receive exact-line mouse hits reliably.
private final class WorkbenchDividerNSView: NSView {
    var resize: ((CGFloat, Bool) -> Void)?
    private var startX: CGFloat?

    override var isOpaque: Bool { false }
    override var intrinsicContentSize: NSSize { NSSize(width: CGFloat(PanelsState.dividerWidth), height: 1) }

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        setAccessibilityLabel("调整工作区面板宽度")
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func draw(_ dirtyRect: NSRect) {
        NSColor.separatorColor.setFill()
        NSRect(x: 0, y: 0, width: 1, height: bounds.height).fill()
    }

    override func resetCursorRects() {
        super.resetCursorRects()
        addCursorRect(bounds, cursor: .resizeLeftRight)
    }

    override func mouseDown(with event: NSEvent) {
        startX = event.locationInWindow.x
    }

    override func mouseDragged(with event: NSEvent) {
        guard let startX else { return }
        resize?(event.locationInWindow.x - startX, false)
    }

    override func mouseUp(with event: NSEvent) {
        guard let startX else { return }
        resize?(event.locationInWindow.x - startX, true)
        self.startX = nil
    }
}

extension Notification.Name {
    static let nativeCommand = Notification.Name("CloudHarnessNativeCommand")
}
