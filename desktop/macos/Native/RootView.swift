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
    @State private var showSettings = false

    var body: some View {
        NavigationSplitView(columnVisibility: $columns) {
            SidebarView(store: store)
                .navigationSplitViewColumnWidth(min: 200, ideal: 250, max: 340)
        } detail: {
            ChatView(store: store)
                .navigationTitle(store.selectedSession.map(store.title(for:)) ?? "新对话")
                .navigationSubtitle(store.workspace.lastPathComponent)
                .toolbar { toolbar }
                .inspector(isPresented: $showInspector) {
                    if let inspector = NativeRegistry.inspector {
                        inspector(store).inspectorColumnWidth(min: 280, ideal: 340, max: 520)
                    } else {
                        ContentUnavailableView("运行详情", systemImage: "sidebar.trailing", description: Text("选择一次运行以查看轨迹与变更。"))
                    }
                }
        }
        .task { await store.start() }
        .task(id: store.selection) { await store.open(store.selection) }
        .alert("操作失败", isPresented: Binding(get: { store.errorMessage != nil }, set: { if !$0 { store.errorMessage = nil } })) {
            Button("好") { store.errorMessage = nil }
        } message: { Text(store.errorMessage ?? "") }
        .sheet(isPresented: $showSettings) { SettingsSheet(store: store) }
        .onReceive(NotificationCenter.default.publisher(for: .nativeCommand)) { note in
            switch note.object as? String {
            case "new-chat": store.newChat()
            case "sidebar": withAnimation { columns = columns == .detailOnly ? .all : .detailOnly }
            case "settings": showSettings = true
            case "inspector": showInspector = true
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

/// Settings live in a sheet until the dedicated Settings window lands with its panes.
private struct SettingsSheet: View {
    let store: WorkspaceStore
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        Group {
            if NativeRegistry.settingsPanes.isEmpty {
                ContentUnavailableView("设置", systemImage: "gearshape", description: Text("原生设置面板尚未加入此版本。"))
            } else {
                TabView {
                    ForEach(NativeRegistry.settingsPanes) { pane in
                        pane.content(store).tabItem { Label(pane.title, systemImage: pane.systemImage) }
                    }
                }
            }
        }
        .frame(minWidth: 720, minHeight: 520)
        .toolbar { ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } } }
    }
}

extension Notification.Name {
    static let nativeCommand = Notification.Name("CloudHarnessNativeCommand")
}
