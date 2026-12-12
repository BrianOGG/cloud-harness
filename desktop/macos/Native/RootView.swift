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
    /// Extra actions in the integrated center chrome (workspace and run controls).
    static var toolbarItems: [(WorkspaceStore) -> AnyView] = []
    /// Tabs of the in-window Settings overlay, in display order.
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
    @State private var sidebarDragWidth: Double?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var sidebarAnimation: Animation? {
        reduceMotion ? nil : .smooth(duration: 0.2)
    }
    @AppStorage("desktopSidebarVisible") private var sidebarVisible = true
    @AppStorage("desktopSidebarWidth") private var sidebarWidth = 280.0

    private func clampedSidebarWidth(_ width: Double) -> Double {
        min(420, max(264, width))
    }

    var body: some View {
        GeometryReader { proxy in
            let sidebar = sidebarVisible ? min(clampedSidebarWidth(sidebarWidth), max(264, proxy.size.width - PanelsState.chatMinimumWidth)) : 56.0
            let detailWidth = max(0.0, Double(proxy.size.width) - sidebar)
            let panels = WorkspacePanels.state(for: store)
            let panelWidth: Double? = {
                guard let panels, panels.visible, panels.fits(in: detailWidth) else { return nil }
                return panels.width(viewportWidth: Double(proxy.size.width), detailWidth: detailWidth)
            }()
            ZStack {
                HStack(spacing: 0) {
                    if sidebarVisible {
                        SidebarView(store: store) {
                            withAnimation(sidebarAnimation) { sidebarVisible = false }
                        }
                        .frame(width: max(0, sidebar - PanelsState.dividerWidth), height: proxy.size.height)
                        .background(NativeDesign.sidebar)
                        .zIndex(1)
                        WorkbenchDivider(leadingTint: NativeDesign.sidebarColor, trailingTint: .textBackgroundColor) { translation, ended in
                            if sidebarDragWidth == nil { sidebarDragWidth = sidebar }
                            let start = sidebarDragWidth ?? sidebar
                            sidebarWidth = clampedSidebarWidth(start + Double(translation))
                            store.reportSidebarWidth(CGFloat(sidebarWidth))
                            if ended { sidebarDragWidth = nil }
                        }
                        .frame(width: CGFloat(PanelsState.dividerWidth), height: proxy.size.height)
                        .background {
                            HStack(spacing: 0) {
                                NativeDesign.sidebar
                                NativeDesign.canvas
                            }
                            .ignoresSafeArea(edges: .top)
                        }
                        .accessibilityLabel("调整侧栏宽度")
                    } else {
                        CollapsedSidebarRail(store: store) {
                            withAnimation(sidebarAnimation) { sidebarVisible = true }
                        }
                        .frame(width: sidebar, height: proxy.size.height)
                        .background(NativeDesign.sidebar)
                    }

                    HStack(spacing: 0) {
                        CenterColumnView(store: store, panelVisible: panelWidth != nil) {
                            panels?.visible = true
                            panels?.compactPresented = panels?.fits(in: detailWidth) == false
                        }
                        .frame(maxWidth: .infinity)
                        if let panels, let panelWidth {
                            WorkbenchDivider(leadingTint: .textBackgroundColor, trailingTint: .textBackgroundColor, lineAtTrailingEdge: true) { translation, ended in
                                if panels.dragWidth == nil { panels.dragWidth = panelWidth }
                                let start = panels.dragWidth ?? panelWidth
                                panels.width = panels.clampedWidth(start - Double(translation), viewportWidth: Double(proxy.size.width), detailWidth: detailWidth)
                                if ended { panels.dragWidth = nil }
                            }
                            .frame(width: CGFloat(PanelsState.dividerWidth), height: proxy.size.height)
                            EmbeddedPanelsView(panels: panels)
                                .frame(width: max(0, panelWidth - PanelsState.dividerWidth), height: proxy.size.height)
                        }
                    }
                    .frame(width: detailWidth, height: proxy.size.height)
                    .background(NativeDesign.canvas)
                    .overlay(alignment: .leading) {
                        if !sidebarVisible {
                            Rectangle()
                                .fill(NativeDesign.hairline.opacity(0.8))
                                .frame(width: 0.5, height: proxy.size.height)
                        }
                    }
                }
                .frame(width: proxy.size.width, height: proxy.size.height)
                .disabled(store.settingsVisible || panels?.compactPresented == true)
                .accessibilityHidden(store.settingsVisible || panels?.compactPresented == true)

                if let panels, panels.compactPresented, panelWidth == nil {
                    Color.black.opacity(0.24).ignoresSafeArea().onTapGesture { panels.close() }
                    EmbeddedPanelsView(panels: panels)
                        .frame(width: min(480, proxy.size.width - 56))
                        .frame(maxWidth: .infinity, alignment: .trailing)
                        .disabled(store.settingsVisible)
                        .accessibilityHidden(store.settingsVisible)
                }

                if store.settingsVisible {
                    SettingsOverlayView(store: store)
                        .transition(.opacity)
                        .zIndex(10)
                }
            }
            .animation(reduceMotion ? nil : .easeOut(duration: 0.16), value: store.settingsVisible)
            .onChange(of: panelWidth != nil) {
                if panelWidth != nil { panels?.compactPresented = false }
            }
            .onReceive(NotificationCenter.default.publisher(for: .nativeCommand)) { note in
                guard let panels, let command = note.object as? String,
                      command == "inspector" || command == "toggle-inspector" else { return }
                if command == "toggle-inspector", panels.tab == .inspector, panelWidth != nil || panels.compactPresented {
                    panels.close()
                } else {
                    panels.show(.inspector)
                    panels.compactPresented = !panels.fits(in: detailWidth)
                }
            }
        }
        .navigationTitle(store.selectedSession.map(store.title(for:)) ?? "新对话")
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
            case "sidebar": withAnimation(sidebarAnimation) { sidebarVisible.toggle() }
            case "settings": NativeSettings.show(store)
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
}

/// Conversation chrome in the same row as the sidebar and workbench strips,
/// replacing the separate native toolbar row used by a stock macOS window.
private struct CenterColumnView: View {
    @Bindable var store: WorkspaceStore
    let panelVisible: Bool
    let openPanel: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                Text(store.selectedSession.map(store.title(for:)) ?? "新对话")
                    .font(.system(size: 13, weight: .medium))
                    .lineLimit(1)
                    .truncationMode(.middle)
                Spacer(minLength: 8)
                ForEach(Array(NativeRegistry.toolbarItems.enumerated()), id: \.offset) { _, item in
                    item(store)
                }
                if !panelVisible {
                    Button("工作台", systemImage: "sidebar.right", action: openPanel)
                        .buttonStyle(NativeQuietButtonStyle())
                        .fixedSize()
                        .keyboardShortcut("0", modifiers: [.command, .option])
                        .help("打开工作台（⌥⌘0）")
                }
            }
            .padding(.leading, 14)
            .padding(.trailing, 16)
            .frame(height: 52)
            .background(WindowDragRegion())
            .overlay(alignment: .bottom) {
                Rectangle().fill(NativeDesign.hairline.opacity(0.55)).frame(height: 0.5)
            }
            ChatView(store: store)
        }
    }
}

/// DeepSeek Harness's collapsed sidebar is a 56pt rail, not a disappeared column.
private struct CollapsedSidebarRail: View {
    @Bindable var store: WorkspaceStore
    let expand: () -> Void

    var body: some View {
        VStack(spacing: 4) {
            Color.clear.frame(height: 52)
                .background(WindowDragRegion())
            Button(action: expand) {
                Image(systemName: "sidebar.left")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(.secondary)
                    .frame(width: 32, height: 32)
                    .contentShape(Rectangle())
            }
            .buttonStyle(NativeQuietButtonStyle())
            .accessibilityLabel("展开侧栏")
            .help("展开侧栏")
            Button { store.newChat() } label: {
                Image(systemName: "square.and.pencil")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(.secondary)
                    .frame(width: 32, height: 32)
                    .contentShape(Rectangle())
            }
            .buttonStyle(NativeQuietButtonStyle())
            .accessibilityLabel("新对话")
            .help("新对话（⌘N）")
            Spacer(minLength: 0)
            Button { NativeSettings.show(store) } label: {
                Image(systemName: "gearshape")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(.secondary)
                    .frame(width: 32, height: 32)
                    .contentShape(Rectangle())
            }
            .buttonStyle(NativeQuietButtonStyle())
            .accessibilityLabel("设置")
            .help("设置（⌘,）")
            .padding(.bottom, 10)
        }
    }
}

private struct WorkbenchDivider: NSViewRepresentable {
    let leadingTint: NSColor
    let trailingTint: NSColor
    var lineAtTrailingEdge = false
    let resize: (CGFloat, Bool) -> Void

    func makeNSView(context: Context) -> WorkbenchDividerNSView {
        let view = WorkbenchDividerNSView()
        view.resize = resize
        view.leadingTint = leadingTint
        view.trailingTint = trailingTint
        view.lineAtTrailingEdge = lineAtTrailingEdge
        return view
    }

    func updateNSView(_ view: WorkbenchDividerNSView, context: Context) {
        view.resize = resize
        view.leadingTint = leadingTint
        view.trailingTint = trailingTint
        view.lineAtTrailingEdge = lineAtTrailingEdge
        view.needsDisplay = true
    }
}

/// Native hit target for the workbench divider. SwiftUI gestures on a mostly
/// transparent one-pixel Divider only receive exact-line mouse hits reliably.
private final class WorkbenchDividerNSView: NSButton {
    var resize: ((CGFloat, Bool) -> Void)?
    var leadingTint: NSColor = .textBackgroundColor
    var trailingTint: NSColor = .textBackgroundColor
    var lineAtTrailingEdge = false
    private var startX: CGFloat? {
        didSet { needsDisplay = true }
    }

    override var isOpaque: Bool { false }
    override var mouseDownCanMoveWindow: Bool { false }
    override var intrinsicContentSize: NSSize { NSSize(width: CGFloat(PanelsState.dividerWidth), height: 1) }

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        isBordered = false
        title = ""
        imagePosition = .noImage
        focusRingType = .none
        setButtonType(.momentaryChange)
        setAccessibilityRole(.splitter)
        setAccessibilityLabel("调整工作台宽度")
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override func draw(_ dirtyRect: NSRect) {
        let midpoint = bounds.width / 2
        leadingTint.setFill()
        NSRect(x: 0, y: 0, width: midpoint, height: bounds.height).fill()
        trailingTint.setFill()
        NSRect(x: midpoint, y: 0, width: bounds.width - midpoint, height: bounds.height).fill()
        let dragging = startX != nil
        let thickness: CGFloat = dragging ? 2 : 0.5
        let lineX = lineAtTrailingEdge ? bounds.width - thickness : (bounds.width - thickness) / 2
        (dragging ? NSColor.controlAccentColor : NSColor.separatorColor).setFill()
        NSRect(x: lineX, y: 0, width: thickness, height: bounds.height).fill()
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
