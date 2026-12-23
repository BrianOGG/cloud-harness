import AppKit
import SwiftUI

/// Extension points later panes register into, so feature work adds files instead of editing the shell.
@MainActor
enum NativeRegistry {
    /// Trailing inspector for the selected session (run trace, changes, sub-agents).
    static var inspector: ((WorkspaceStore) -> AnyView)?
    /// Extra content shown above the composer for the active run (plan review, goal card, follow-ups).
    static var composerAccessories: [(WorkspaceStore) -> AnyView] = []
    /// Ways to resume a run paused on budget or an unconfirmed tool result, shown beside Stop.
    static var blockedRunActions: [(WorkspaceStore, RunView) -> AnyView] = []
    /// Tabs of the Settings page, in display order.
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
    @State private var compactSidebarPresented = false
    @State private var sidebarDragWidth: Double?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var sidebarAnimation: Animation? {
        reduceMotion ? nil : .smooth(duration: 0.2)
    }
    @AppStorage("desktopSidebarVisible") private var sidebarVisible = true
    @AppStorage("desktopSidebarWidth") private var sidebarWidth = 280.0

    private func toggleSidebar(compact: Bool) {
        withAnimation(sidebarAnimation) {
            if compact {
                if WorkspacePanels.state(for: store)?.compactPresented == true {
                    WorkspacePanels.state(for: store)?.close()
                }
                compactSidebarPresented.toggle()
            } else {
                sidebarVisible.toggle()
            }
        }
    }

    private func clampedSidebarWidth(_ width: Double) -> Double {
        min(420, max(264, width))
    }

    var body: some View {
        GeometryReader { proxy in
            let panels = WorkspacePanels.state(for: store)
            let compact = proxy.size.width < 640 || (panels?.visible == true && proxy.size.width < 1280)
            let inlineSidebar = !compact && sidebarVisible
            let sidebar = inlineSidebar ? min(clampedSidebarWidth(sidebarWidth), max(264, proxy.size.width - PanelsState.chatMinimumWidth)) : 0.0
            let detailWidth = max(0.0, Double(proxy.size.width) - sidebar)
            let panelWidth: Double? = {
                guard let panels, panels.visible, panels.fits(in: detailWidth) else { return nil }
                return panels.width(viewportWidth: Double(proxy.size.width), detailWidth: detailWidth)
            }()
            ZStack {
                HStack(spacing: 0) {
                    if inlineSidebar {
                        SidebarView(store: store, shortWindow: proxy.size.height < 460) {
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
                    }

                    HStack(spacing: 0) {
                        CenterColumnView(store: store, panelVisible: panelWidth != nil, expand: inlineSidebar ? nil : {
                            toggleSidebar(compact: compact)
                        }) {
                            panels?.visible = true
                            panels?.compactPresented = panels?.fits(in: detailWidth) == false
                        }
                        .frame(maxWidth: .infinity)
                        .environment(\.openURL, OpenURLAction { url in
                            guard let panels else { return .discarded }
                            let result = panels.openLink(url)
                            if panels.visible { panels.compactPresented = !panels.fits(in: detailWidth) }
                            return result
                        })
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
                }
                .frame(width: proxy.size.width, height: proxy.size.height)
                .allowsHitTesting(!store.settingsVisible)
                .disabled(store.settingsVisible || compactSidebarPresented || panels?.compactPresented == true)
                .accessibilityHidden(store.settingsVisible || compactSidebarPresented || panels?.compactPresented == true)

                if compactSidebarPresented {
                    Color.black.opacity(0.24).onTapGesture { compactSidebarPresented = false }
                    SidebarView(store: store, shortWindow: proxy.size.height < 460, onNewChat: { compactSidebarPresented = false }) {
                        withAnimation(sidebarAnimation) { compactSidebarPresented = false }
                    }
                    .frame(width: 264)
                    .background(NativeDesign.sidebar)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .transition(.move(edge: .leading))
                    .onChange(of: store.selection) { compactSidebarPresented = false }
                    .onExitCommand { compactSidebarPresented = false }
                }

                if let panels, panels.compactPresented, panelWidth == nil {
                    EmbeddedPanelsView(panels: panels, overlay: true)
                        .onExitCommand { panels.close() }
                        .disabled(store.settingsVisible)
                        .accessibilityHidden(store.settingsVisible)
                }

                if store.settingsVisible {
                    SettingsView(store: store)
                        .transition(.opacity)
                        .zIndex(10)
                }
            }
            .environment(\.workspaceWindowSize, proxy.size)
            .animation(reduceMotion ? nil : .easeOut(duration: 0.16), value: store.settingsVisible)
            .onChange(of: compact) { compactSidebarPresented = false }
            .onChange(of: store.settingsVisible) { compactSidebarPresented = false }
            .onChange(of: panels?.compactPresented) { compactSidebarPresented = false }
            .onChange(of: store.renameRequestID ?? store.deleteRequestID) { _, id in
                if id != nil && !inlineSidebar && !compactSidebarPresented {
                    toggleSidebar(compact: compact)
                }
            }
            .onChange(of: panelWidth != nil) {
                if panelWidth != nil { panels?.compactPresented = false }
            }
            .onReceive(NotificationCenter.default.publisher(for: .nativeCommand)) { note in
                guard !store.settingsVisible else { return }
                if note.object as? String == "sidebar" {
                    toggleSidebar(compact: compact)
                    return
                }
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
        .ignoresSafeArea(.container, edges: .top)
        .navigationTitle(store.selectedSession.map(store.title(for:)) ?? "新对话")
        .task {
            await store.start()
            while !Task.isCancelled {
                do { try await Task.sleep(for: .seconds(10)) } catch { return }
                if NSApp.isActive { await store.reloadSessions(silent: true) }
            }
        }
        .onReceive(NotificationCenter.default.publisher(for: NSWindow.didBecomeKeyNotification)) { notification in
            guard let window = notification.object as? NSWindow, window.isMainWindow, !store.loadingSessions else { return }
            Task { await store.reloadSessions(silent: true) }
        }
        .task(id: store.selection) { await store.open(store.selection) }
        .task(id: store.selection) {
            if store.isBot { await store.feed.watch(store, id: store.selection) }
        }
        .confirmationDialog("停止任务并归档？", isPresented: Binding(
            get: { store.pendingArchive != nil },
            set: { if !$0 { store.pendingArchive = nil } }
        ), presenting: store.pendingArchive) { session in
            Button("停止并归档", role: .destructive) {
                Task { await store.setArchived(session.id, true, stop: true) }
            }
            Button("取消", role: .cancel) {}
        } message: { session in
            Text("「\(store.title(for: session))」中运行或等待处理的任务会停止，排队中的补充消息会撤回。历史记录会保留。")
        }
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
            case "new-chat":
                store.closeSettings()
                compactSidebarPresented = false
                store.newChat()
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
    let expand: (() -> Void)?
    let openPanel: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                if let expand {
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
                }
                let title = store.selectedSession.map(store.title(for:)) ?? (store.isBot ? "日常助手" : "新对话")
                Text(title)
                    .font(.system(size: 13, weight: .medium))
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .help(title)
                if store.isBot {
                    Text(store.host.sidebarLabel(in: store.workspaceLabels))
                        .foregroundStyle(.secondary).font(.callout).lineLimit(1).truncationMode(.middle)
                } else if let project = store.selectedSession?.projectWorkspace {
                    Text("隔离工作树 · " + URL(fileURLWithPath: project).lastPathComponent)
                        .font(.caption).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                        .help(store.currentDirectory.path)
                } else if store.currentDirectory.path != store.workspace.path {
                    Text(store.currentDirectory.path)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .help(store.currentDirectory.path)
                        .accessibilityLabel("会话工作区 " + store.currentDirectory.path)
                }
                Spacer(minLength: 8)
                if store.isBot && store.botReady && store.selection != nil {
                    Button(store.botDetails ? "返回助手" : "查看工作台详情", systemImage: store.botDetails ? "bubble.left" : "list.bullet.rectangle") {
                        store.botDetails.toggle()
                        if !store.botDetails {
                            WorkspacePanels.state(for: store)?.close()
                            store.planMode = false
                        }
                    }
                    .help(store.botDetails ? "返回助手" : "查看工作台详情")
                }
                if !panelVisible && !store.botChat {
                    Button(action: openPanel) {
                        ViewThatFits(in: .horizontal) {
                            Label("工作台", systemImage: "rectangle.split.2x1")
                                .labelStyle(.titleAndIcon).font(.callout).fixedSize()
                            Image(systemName: "rectangle.split.2x1")
                        }
                        .padding(.horizontal, 6).frame(height: 28)
                    }
                        .accessibilityLabel("打开工作台")
                        .buttonStyle(NativeQuietButtonStyle())
                        .keyboardShortcut("0", modifiers: [.command, .option])
                        .help("打开工作台（⌥⌘0）")
                }
            }
            .labelStyle(.iconOnly)
            .buttonStyle(NativeQuietButtonStyle())
            .padding(.leading, expand == nil ? 14 : 84)
            .padding(.trailing, 16)
            .frame(height: 52)
            .background(WindowDragRegion())
            .overlay(alignment: .bottom) {
                Rectangle().fill(NativeDesign.hairline.opacity(0.55)).frame(height: 0.5)
            }
            Group {
                if store.botChat || (store.isBot && !store.botReady) { BotChatView(store: store) }
                else { ChatView(store: store) }
            }
            .environment(\.messageRoot, store.api.local ? store.currentDirectory : nil)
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
        let thickness: CGFloat = dragging ? 2 : 1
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
