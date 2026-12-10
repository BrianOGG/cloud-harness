import AppKit
import Observation
import SwiftUI

/// Entry points of the native Settings window: pane registration, presentation and navigation.
@MainActor
enum NativeSettings {
    nonisolated static let providers = "settings.providers"
    nonisolated static let usage = "settings.usage"
    nonisolated static let memory = "settings.memory"
    nonisolated static let skills = "settings.skills"
    nonisolated static let mcp = "settings.mcp"
    nonisolated static let tasks = "settings.tasks"
    nonisolated static let observability = "settings.observability"
    nonisolated static let appearance = "settings.appearance"

    /// Sidebar grouping; panes other areas register land in the last group.
    static let groups: [(title: String, panes: [String])] = [
        ("模型", [providers, usage, memory]),
        ("扩展", [skills, mcp]),
        ("运行", [tasks, observability]),
        ("通用", [appearance]),
    ]

    private static var controller: SettingsWindowController?

    static func register() {
        let panes = [
            SettingsPane(id: providers, title: "模型服务", systemImage: "cpu") { AnyView(ProvidersPane(store: $0)) },
            SettingsPane(id: usage, title: "模型用量", systemImage: "chart.bar.xaxis") { AnyView(UsagePane(store: $0)) },
            SettingsPane(id: memory, title: "记忆中心", systemImage: "bookmark") { AnyView(MemoryPane(store: $0)) },
            SettingsPane(id: skills, title: "Skills", systemImage: "wand.and.stars") { AnyView(SkillsPane(store: $0)) },
            SettingsPane(id: mcp, title: "MCP 服务", systemImage: "powerplug") { AnyView(MCPPane(store: $0)) },
            SettingsPane(id: tasks, title: "任务中心", systemImage: "calendar.badge.clock") { AnyView(TasksPane(store: $0)) },
            SettingsPane(id: observability, title: "观测", systemImage: "waveform.path.ecg") { AnyView(ObservabilityPane(store: $0)) },
            SettingsPane(id: appearance, title: "外观", systemImage: "circle.lefthalf.filled") { _ in AnyView(AppearancePane()) },
        ]
        for pane in panes where !NativeRegistry.settingsPanes.contains(where: { $0.id == pane.id }) {
            NativeRegistry.settingsPanes.append(pane)
        }
    }

    /// Opens the Settings window for `store`, optionally jumping to one pane.
    static func show(_ store: WorkspaceStore, pane: String? = nil) {
        if controller?.store !== store {
            controller?.close()
            controller = SettingsWindowController(store: store)
        }
        if let pane { controller?.navigation.pane = pane }
        // Settings opens from the workspace window, which is where run links lead back to.
        if let origin = NSApp.keyWindow ?? NSApp.mainWindow, origin !== controller?.window { controller?.workspaceWindow = origin }
        controller?.present()
    }

    /// Closes the window when its workspace goes away.
    static func close(for store: WorkspaceStore) {
        guard controller?.store === store else { return }
        controller?.close()
        controller = nil
    }

    /// Selects the session a run belongs to and brings the workspace window forward.
    static func openRun(_ store: WorkspaceStore, run: String, session: String? = nil) {
        Task {
            var target = session
            if target == nil || target?.isEmpty == true {
                let view: RunView? = try? await store.api.get("/v1/runs/" + APIClient.segment(run))
                target = view?.sessionId
            }
            guard let target, !target.isEmpty else { store.errorMessage = "找不到运行 " + run + " 所在的会话。"; return }
            await store.reloadSessions()
            store.selection = target
            let main = controller?.workspaceWindow
                ?? NSApp.windows.first { $0 !== controller?.window && $0.canBecomeMain && ($0.isVisible || $0.isMiniaturized) }
            if main?.isMiniaturized == true { main?.deminiaturize(nil) }
            main?.makeKeyAndOrderFront(nil)
        }
    }
}

@MainActor
@Observable
final class SettingsNavigation {
    var pane: String?
}

@MainActor
private final class SettingsWindowController: NSObject, NSWindowDelegate {
    let store: WorkspaceStore
    let navigation = SettingsNavigation()
    let window: NSWindow
    weak var workspaceWindow: NSWindow?

    init(store: WorkspaceStore) {
        self.store = store
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 940, height: 640),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                          backing: .buffered, defer: false)
        super.init()
        navigation.pane = UserDefaults.standard.string(forKey: "nativeSettingsPane")
        if !NativeRegistry.settingsPanes.contains(where: { $0.id == navigation.pane }) {
            navigation.pane = NativeRegistry.settingsPanes.first?.id
        }
        let host = NSHostingView(rootView: SettingsRootView(store: store, navigation: navigation))
        host.sceneBridgingOptions = [.toolbars, .title]
        window.contentView = host
        window.title = "设置"
        window.minSize = NSSize(width: 720, height: 480)
        window.isReleasedWhenClosed = false
        window.isRestorable = false
        window.toolbarStyle = .unified
        window.delegate = self
        window.center()
        window.setFrameAutosaveName("CloudHarnessSettings")
    }

    func present() {
        if window.isMiniaturized { window.deminiaturize(nil) }
        window.makeKeyAndOrderFront(nil)
    }

    func close() { window.close() }

    func windowWillClose(_ notification: Notification) {
        if let pane = navigation.pane { UserDefaults.standard.set(pane, forKey: "nativeSettingsPane") }
    }
}

private struct SettingsRootView: View {
    let store: WorkspaceStore
    @Bindable var navigation: SettingsNavigation
    @State private var query = ""

    private struct PaneGroup: Identifiable {
        let id: String
        let panes: [SettingsPane]
    }

    private var groups: [PaneGroup] {
        let all = NativeRegistry.settingsPanes.filter { pane in
            query.isEmpty || pane.title.localizedCaseInsensitiveContains(query) || pane.id.localizedCaseInsensitiveContains(query)
        }
        let known = Set(NativeSettings.groups.flatMap(\.panes))
        var result = NativeSettings.groups.map { group in
            PaneGroup(id: group.title, panes: group.panes.compactMap { id in all.first { $0.id == id } })
        }
        let extra = all.filter { !known.contains($0.id) }
        if !extra.isEmpty { result[result.count - 1] = PaneGroup(id: result[result.count - 1].id, panes: result[result.count - 1].panes + extra) }
        return result.filter { !$0.panes.isEmpty }
    }

    var body: some View {
        NavigationSplitView {
            List(selection: $navigation.pane) {
                ForEach(groups) { group in
                    Section(group.id) {
                        ForEach(group.panes) { pane in
                            Label(pane.title, systemImage: pane.systemImage)
                                .font(.system(size: 13))
                                .tag(Optional(pane.id))
                        }
                    }
                }
            }
            .navigationSplitViewColumnWidth(min: 176, ideal: 208, max: 260)
            .searchable(text: $query, placement: .sidebar, prompt: "搜索设置")
            .overlay {
                if groups.isEmpty {
                    ContentUnavailableView("没有找到设置", systemImage: "magnifyingglass", description: Text("试试搜索模型、MCP、外观或任务。"))
                }
            }
            .toolbar(removing: .sidebarToggle)
        } detail: {
            if let pane = NativeRegistry.settingsPanes.first(where: { $0.id == navigation.pane }) {
                pane.content(store)
                    .navigationTitle(pane.title)
                    .navigationSubtitle(store.workspace.lastPathComponent)
                    .id(pane.id)
            } else {
                ContentUnavailableView("设置", systemImage: "gearshape", description: Text("从左侧选择一个类别。"))
            }
        }
        .frame(minWidth: 720, minHeight: 480)
    }
}

// MARK: Appearance

private struct AppearancePane: View {
    @AppStorage("desktopTheme") private var theme = "system"

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                VStack(alignment: .leading, spacing: 5) {
                    Text("主题").font(.system(size: 16, weight: .semibold))
                    Text("“跟随系统”会随 macOS 的外观设置自动切换。")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
                HStack(spacing: 14) {
                    ThemeCard(id: "system", title: "跟随系统", systemImage: "circle.lefthalf.filled", selection: $theme)
                    ThemeCard(id: "light", title: "浅色", systemImage: "sun.max", selection: $theme)
                    ThemeCard(id: "dark", title: "深色", systemImage: "moon", selection: $theme)
                }
            }
            .padding(28)
            .frame(maxWidth: 680, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .background(NativeDesign.canvas)
        .onAppear { apply(theme) }
        .onChange(of: theme) { _, value in apply(value) }
    }

    private func apply(_ value: String) {
        switch value {
        case "dark": NSApp.appearance = NSAppearance(named: .darkAqua)
        case "light": NSApp.appearance = NSAppearance(named: .aqua)
        default: NSApp.appearance = nil
        }
    }
}

private struct ThemeCard: View {
    let id: String
    let title: String
    let systemImage: String
    @Binding var selection: String

    var body: some View {
        Button {
            selection = id
        } label: {
            VStack(alignment: .leading, spacing: 9) {
                ThemePreview(theme: id)
                HStack(spacing: 5) {
                    Image(systemName: systemImage).foregroundStyle(.secondary)
                    Text(title).font(.system(size: 12.5, weight: .medium))
                    Spacer()
                    if selection == id {
                        Image(systemName: "checkmark.circle.fill").foregroundStyle(Color.accentColor)
                    }
                }
            }
            .padding(9)
            .frame(width: 150)
            .background(NativeDesign.elevated, in: RoundedRectangle(cornerRadius: NativeDesign.radiusMedium, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: NativeDesign.radiusMedium, style: .continuous)
                    .strokeBorder(selection == id ? Color.accentColor : NativeDesign.hairline.opacity(0.6), lineWidth: selection == id ? 1.5 : 0.5)
            }
            .contentShape(RoundedRectangle(cornerRadius: NativeDesign.radiusMedium, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(title)
        .accessibilityAddTraits(selection == id ? .isSelected : [])
    }
}

private struct ThemePreview: View {
    let theme: String

    var body: some View {
        HStack(spacing: 0) {
            if theme == "system" {
                half(dark: false)
                half(dark: true)
            } else {
                half(dark: theme == "dark")
            }
        }
        .frame(width: 132, height: 78)
        .clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 9, style: .continuous)
                .strokeBorder(.black.opacity(theme == "dark" ? 0.35 : 0.12), lineWidth: 0.6)
        }
    }

    private func half(dark: Bool) -> some View {
        let base: Color = dark ? Color(red: 24 / 255, green: 24 / 255, blue: 24 / 255) : .white
        let sidebar: Color = dark ? Color(red: 31 / 255, green: 31 / 255, blue: 31 / 255) : Color(red: 246 / 255, green: 246 / 255, blue: 246 / 255)
        let fill: Color = dark ? .white.opacity(0.12) : .black.opacity(0.065)
        return HStack(spacing: 0) {
            Rectangle().fill(sidebar).frame(width: theme == "system" ? 17 : 34)
            VStack(alignment: .leading, spacing: 6) {
                Capsule().fill(fill).frame(width: theme == "system" ? 25 : 48, height: 7)
                Capsule().fill(fill.opacity(0.65)).frame(width: theme == "system" ? 18 : 34, height: 5)
                Spacer(minLength: 0)
                Capsule().fill(fill).frame(height: 15)
            }
            .padding(theme == "system" ? 5 : 8)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(base)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
