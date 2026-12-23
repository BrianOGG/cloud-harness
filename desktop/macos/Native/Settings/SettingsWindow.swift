import AppKit
import Observation
import SwiftUI

/// Entry points of the native Settings page: pane registration, presentation and navigation.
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
    nonisolated static let hosts = "settings.hosts"
    nonisolated static let remote = "settings.remote"

    nonisolated static let updates = "settings.updates"

    /// Sidebar grouping; panes other areas register land in the last group.
    static let groups: [(title: String, panes: [String])] = [
        ("模型", [providers, usage, memory]),
        ("扩展", [skills, mcp]),
        ("运行", [tasks, observability]),
        ("通用", [hosts, appearance, remote, updates]),
    ]

    static func register() {
        let panes = [
            SettingsPane(id: providers, title: "模型服务", systemImage: "cpu") { AnyView(ProvidersPane(store: $0)) },
            SettingsPane(id: usage, title: "模型用量", systemImage: "chart.bar.xaxis") { AnyView(UsagePane(store: $0)) },
            SettingsPane(id: memory, title: "记忆中心", systemImage: "bookmark") { AnyView(MemoryPane(store: $0)) },
            SettingsPane(id: skills, title: "技能", systemImage: "wand.and.stars") { AnyView(SkillsPane(store: $0)) },
            SettingsPane(id: mcp, title: "MCP 服务", systemImage: "powerplug") { AnyView(MCPPane(store: $0)) },
            SettingsPane(id: tasks, title: "任务中心", systemImage: "calendar.badge.clock") { AnyView(TasksPane(store: $0)) },
            SettingsPane(id: observability, title: "观测", systemImage: "waveform.path.ecg") { AnyView(ObservabilityPane(store: $0)) },
            SettingsPane(id: hosts, title: "主机与 Bot", systemImage: "server.rack") { AnyView(HostsPane(store: $0)) },
            SettingsPane(id: appearance, title: "外观", systemImage: "circle.lefthalf.filled") { _ in AnyView(AppearancePane()) },
            SettingsPane(id: remote, title: "远程连接", systemImage: "network") { AnyView(RemoteAccessPane(store: $0)) },
            SettingsPane(id: updates, title: "版本更新", systemImage: "arrow.triangle.2.circlepath") { _ in AnyView(UpdatesPane()) },
        ]
        for pane in panes where !NativeRegistry.settingsPanes.contains(where: { $0.id == pane.id }) {
            NativeRegistry.settingsPanes.append(pane)
        }
    }

    /// Shows Settings inside the workspace window, optionally jumping to one pane.
    static func show(_ store: WorkspaceStore, pane: String? = nil) {
        store.showSettings(pane: pane)
    }

    /// Closes the in-window Settings page when its workspace goes away.
    static func close(for store: WorkspaceStore) {
        store.closeSettings()
    }

    /// Selects the session a run belongs to and returns to the workspace.
    static func openRun(_ store: WorkspaceStore, run: String, session: String? = nil) {
        Task {
            var target = session
            if target == nil || target?.isEmpty == true {
                let view: RunView? = try? await store.api.get("/v1/runs/" + APIClient.segment(run))
                target = view?.sessionId
            }
            guard let target, !target.isEmpty else { store.errorMessage = "找不到运行 " + run + " 所在的会话。"; return }
            await store.reloadSessions()
            guard store.sessions.contains(where: { $0.id == target }) else {
                store.errorMessage = store.isBot ? "请切回开发工作台查看此运行。" : "请在日常助手中查看此话题。"
                return
            }
            store.closeSettings()
            store.selection = target
            if let main = NSApp.windows.first(where: { $0.canBecomeMain && ($0.isVisible || $0.isMiniaturized) }) {
                if main.isMiniaturized { main.deminiaturize(nil) }
                main.makeKeyAndOrderFront(nil)
            }
        }
    }
}

struct SettingsView: View {
    @Bindable var store: WorkspaceStore
    @State private var query = ""
    @State private var showNavigation = false
    private var panes: [SettingsPane] {
        NativeRegistry.settingsPanes.filter { store.api.local || $0.id != NativeSettings.remote }
    }

    private var search: String { query.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func matches(_ pane: SettingsPane, group: String) -> Bool {
        search.isEmpty || pane.title.localizedCaseInsensitiveContains(search) || group.localizedCaseInsensitiveContains(search)
    }

    private var matchingPanes: [SettingsPane] {
        panes.filter { pane in
            matches(pane, group: NativeSettings.groups.first { $0.panes.contains(pane.id) }?.title ?? "其他")
        }
    }

    var body: some View {
        GeometryReader { proxy in
            let compact = proxy.size.width < 800
            HStack(spacing: 0) {
                if !compact {
                    VStack(alignment: .leading, spacing: 0) {
                        WindowDragRegion().frame(height: 38)
                        backButton.padding(.horizontal, 16)
                        navigationRail
                    }
                    .frame(width: min(224, proxy.size.width * 0.235))
                    .background(NativeDesign.sidebar)
                }
                VStack(spacing: 0) {
                    if compact {
                        HStack {
                            backButton
                            Spacer()
                            Button("设置分类", systemImage: "sidebar.left") { showNavigation.toggle() }
                                .buttonStyle(NativeQuietButtonStyle())
                                .popover(isPresented: $showNavigation) {
                                    navigationRail.frame(width: 224, height: min(550, proxy.size.height - 60))
                                }
                        }
                        .padding(.leading, 88).padding(.trailing, 24)
                        .frame(height: 42).background { WindowDragRegion() }
                    }
                    content.environment(store)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            .frame(width: proxy.size.width, height: proxy.size.height)
            .background(NativeDesign.canvas)
        }
        .onAppear(perform: preparePane)
        .onDisappear(perform: persistPane)
        .onExitCommand { store.closeSettings() }
    }

    private var backButton: some View {
        Button("返回应用", systemImage: "arrow.left") { store.closeSettings() }
            .buttonStyle(NativeQuietButtonStyle())
            .keyboardShortcut(.cancelAction)
            .help("返回应用（Esc）")
    }

    private var navigationRail: some View {
        let groups = NativeSettings.groups
        let other = panes.filter { !groups.flatMap(\.panes).contains($0.id) }
        return VStack(spacing: 12) {
            HStack(spacing: 7) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                TextField("搜索设置", text: $query).textFieldStyle(.plain)
                if !query.isEmpty {
                    Button("清除", systemImage: "xmark.circle.fill") { query = "" }
                        .buttonStyle(.plain).labelStyle(.iconOnly)
                }
            }
            .padding(.horizontal, 10).frame(height: 30)
            .background(Color.primary.opacity(0.05), in: Capsule())
            .padding(.horizontal, 12)
            ScrollView {
                VStack(alignment: .leading, spacing: 2) {
                    if !search.isEmpty && matchingPanes.isEmpty {
                        Text("没有匹配的类别").font(.callout).foregroundStyle(.secondary)
                            .padding(.horizontal, 10).padding(.vertical, 6)
                    }
                    ForEach(groups + [(title: "其他", panes: other.map(\.id))], id: \.title) { group in
                        let items = panes.filter { group.panes.contains($0.id) &&
                            matches($0, group: group.title) }
                        if !items.isEmpty {
                            Text(group.title).font(.caption).foregroundStyle(.secondary)
                                .padding(.leading, 12).padding(.top, 10).padding(.bottom, 3)
                            ForEach(items) { pane in
                                SettingsNavigationCell(pane: pane, selected: store.settingsPane == pane.id) {
                                    store.settingsPane = pane.id
                                    showNavigation = false
                                    query = ""
                                }
                            }
                        }
                    }
                }
                .padding(.horizontal, 10).padding(.bottom, 14)
            }
            .scrollIndicators(.hidden)
        }
        .padding(.top, 14)
    }

    @ViewBuilder
    private var content: some View {
        if !search.isEmpty && matchingPanes.isEmpty {
            ContentUnavailableView {
                Label("没有匹配的设置", systemImage: "magnifyingglass")
            } description: {
                Text("没有找到“\(search)”。试试类别名称，或清除搜索返回原页面。")
            } actions: {
                Button("清除搜索") { query = "" }
            }
        } else if !search.isEmpty, !matchingPanes.contains(where: { $0.id == store.settingsPane }) {
            ContentUnavailableView("请选择匹配的设置", systemImage: "list.bullet", description: Text("从设置分类中选择一项以查看详情。"))
        } else if let pane = panes.first(where: { $0.id == store.settingsPane }) {
            pane.content(store)
                .id(pane.id)
        } else {
            ContentUnavailableView("设置", systemImage: "gearshape", description: Text("从左侧选择一个类别。"))
        }
    }

    private func preparePane() {
        if !panes.contains(where: { $0.id == store.settingsPane }) {
            let remembered = UserDefaults.standard.string(forKey: "nativeSettingsPane")
            store.settingsPane = panes.first(where: { $0.id == remembered })?.id ?? panes.first?.id
        }
    }

    private func persistPane() {
        if let pane = store.settingsPane { UserDefaults.standard.set(pane, forKey: "nativeSettingsPane") }
    }
}

private struct SettingsNavigationCell: View {
    let pane: SettingsPane
    let selected: Bool
    let action: () -> Void
    @State private var hovered = false
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        Button(action: action) {
            HStack(spacing: 8) {
                Image(systemName: pane.systemImage)
                    .font(.system(size: 13))
                    .foregroundStyle(.primary)
                    .frame(width: 18, height: 22)
                Text(pane.title)
                    .font(.system(size: 13, weight: selected ? .medium : .regular))
                    .foregroundStyle(.primary)
                    .lineLimit(1)
                Spacer(minLength: 0)
            }
            .padding(.leading, 12)
            .padding(.trailing, 16)
            .frame(height: 32)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(selected ? NativeDesign.hoverFill(colorScheme: colorScheme) : hovered ? NativeDesign.subtleFill(colorScheme: colorScheme) : .clear, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

private struct UpdatesPane: View {
    private var version: String {
        Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "未知"
    }

    var body: some View {
        SettingsPage {
            HStack(spacing: 14) {
                Image(nsImage: NSApp.applicationIconImage).resizable().frame(width: 52, height: 52)
                VStack(alignment: .leading, spacing: 4) {
                    Text("Cloud Harness").font(.headline)
                    Text("当前版本 \(version)").foregroundStyle(.secondary).monospacedDigit()
                }
                Spacer()
                if let app = NSApp.delegate as? DesktopApp {
                    if app.updateActivity.busy {
                        ProgressView().controlSize(.small)
                        Text(app.updateActivity.label).foregroundStyle(.secondary)
                    } else {
                        Button("检查更新") { app.checkForUpdates() }
                            .buttonStyle(.borderedProminent)
                    }
                }
            }
            .padding(.vertical, 12)
            Divider()
        }
    }
}

// MARK: Appearance

private struct AppearancePane: View {
    @AppStorage("desktopTheme") private var theme = "system"

    var body: some View {
        SettingsPage {
            SettingsSectionTitle("主题", detail: "选择「跟随系统」后，外观会随 macOS 自动切换。")
            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 12), count: 3)) {
                ThemeCard(id: "system", title: "跟随系统", systemImage: "circle.lefthalf.filled", selection: $theme)
                ThemeCard(id: "light", title: "浅色", systemImage: "sun.max", selection: $theme)
                ThemeCard(id: "dark", title: "深色", systemImage: "moon", selection: $theme)
            }
        }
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
    @State private var hovered = false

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
            .frame(maxWidth: .infinity)
            .background(NativeDesign.elevated, in: RoundedRectangle(cornerRadius: NativeDesign.radiusMedium, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: NativeDesign.radiusMedium, style: .continuous)
                    .strokeBorder(selection == id ? Color.accentColor : Color.primary.opacity(hovered ? 0.32 : 0.16),
                                  lineWidth: selection == id ? 2 : 1)
            }
            .contentShape(RoundedRectangle(cornerRadius: NativeDesign.radiusMedium, style: .continuous))
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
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
        .frame(height: 78)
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
