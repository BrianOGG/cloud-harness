import AppKit
import Observation
import SwiftUI

/// Entry points of the native Settings overlay: pane registration, presentation and navigation.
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

    static func register() {
        let panes = [
            SettingsPane(id: providers, title: "模型服务", systemImage: "cpu") { AnyView(ProvidersPane(store: $0)) },
            SettingsPane(id: usage, title: "模型用量", systemImage: "chart.bar.xaxis") { AnyView(UsagePane(store: $0)) },
            SettingsPane(id: memory, title: "记忆中心", systemImage: "bookmark") { AnyView(MemoryPane(store: $0)) },
            SettingsPane(id: skills, title: "技能", systemImage: "wand.and.stars") { AnyView(SkillsPane(store: $0)) },
            SettingsPane(id: mcp, title: "MCP 服务", systemImage: "powerplug") { AnyView(MCPPane(store: $0)) },
            SettingsPane(id: tasks, title: "任务中心", systemImage: "calendar.badge.clock") { AnyView(TasksPane(store: $0)) },
            SettingsPane(id: observability, title: "观测", systemImage: "waveform.path.ecg") { AnyView(ObservabilityPane(store: $0)) },
            SettingsPane(id: appearance, title: "外观", systemImage: "circle.lefthalf.filled") { _ in AnyView(AppearancePane()) },
        ]
        for pane in panes where !NativeRegistry.settingsPanes.contains(where: { $0.id == pane.id }) {
            NativeRegistry.settingsPanes.append(pane)
        }
    }

    /// Shows Settings inside the workspace window, optionally jumping to one pane.
    static func show(_ store: WorkspaceStore, pane: String? = nil) {
        store.showSettings(pane: pane)
    }

    /// Closes the in-window Settings overlay when its workspace goes away.
    static func close(for store: WorkspaceStore) {
        store.closeSettings()
    }

    /// Selects the session a run belongs to and reveals it behind the overlay.
    static func openRun(_ store: WorkspaceStore, run: String, session: String? = nil) {
        Task {
            var target = session
            if target == nil || target?.isEmpty == true {
                let view: RunView? = try? await store.api.get("/v1/runs/" + APIClient.segment(run))
                target = view?.sessionId
            }
            guard let target, !target.isEmpty else { store.errorMessage = "找不到运行 " + run + " 所在的会话。"; return }
            await store.reloadSessions()
            store.closeSettings()
            store.selection = target
            if let main = NSApp.windows.first(where: { $0.canBecomeMain && ($0.isVisible || $0.isMiniaturized) }) {
                if main.isMiniaturized { main.deminiaturize(nil) }
                main.makeKeyAndOrderFront(nil)
            }
        }
    }
}

/// Centered in-window settings surface, modeled on DeepSeek Harness: a dimmed
/// mask inside the same window, an 800pt panel, a 188pt navigation rail, and
/// a compact close control. It deliberately does not create a child window.
struct SettingsOverlayView: View {
    @Bindable var store: WorkspaceStore
    @Environment(\.colorScheme) private var colorScheme

    private var panes: [SettingsPane] { NativeRegistry.settingsPanes }

    var body: some View {
        GeometryReader { proxy in
            ZStack {
                Color.black.opacity(0.24)
                    .ignoresSafeArea()
                    .onTapGesture { close() }
                HStack(spacing: 0) {
                    navigationRail
                        .frame(width: min(188, proxy.size.width * 0.24))
                        .frame(maxHeight: .infinity)
                    VStack(spacing: 0) {
                        HStack {
                            Text(panes.first(where: { $0.id == store.settingsPane })?.title ?? "")
                                .font(.system(size: 17, weight: .semibold))
                                .accessibilityAddTraits(.isHeader)
                            Spacer()
                            Button("关闭", systemImage: "xmark") { close() }
                                .labelStyle(.iconOnly)
                                .buttonStyle(NativeQuietButtonStyle())
                                .frame(width: 28, height: 28)
                                .keyboardShortcut(.cancelAction)
                                .accessibilityLabel("关闭设置")
                        }
                        .padding(.top, 6)
                        .padding(.trailing, 14)
                        .padding(.leading, 24)
                        .frame(height: 54)
                        content
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                    }
                }
                .frame(width: max(520, min(800, proxy.size.width - 48)), height: min(800, proxy.size.height - min(96, proxy.size.height * 0.1)))
                .background(NativeDesign.elevated, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
                .overlay {
                    RoundedRectangle(cornerRadius: 18, style: .continuous)
                        .strokeBorder(NativeDesign.hairline.opacity(0.65), lineWidth: 0.5)
                }
                .clipShape(RoundedRectangle(cornerRadius: 18, style: .continuous))
                .shadow(color: .black.opacity(colorScheme == .dark ? 0.42 : 0.18), radius: 34, y: 14)
                .position(x: proxy.size.width / 2, y: proxy.size.height / 2)
            }
        }
        .onAppear(perform: preparePane)
        .onDisappear(perform: persistPane)
        .onExitCommand { close() }
    }

    private var navigationRail: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text("设置")
                .font(.system(size: 16, weight: .medium))
                .foregroundStyle(.primary)
                .padding(.leading, 24)
                .padding(.top, 6)
                .frame(height: 54, alignment: .leading)
            ScrollView {
                VStack(spacing: 4) {
                    ForEach(panes) { pane in
                        SettingsNavigationCell(
                            pane: pane,
                            selected: store.settingsPane == pane.id,
                            action: { store.settingsPane = pane.id }
                        )
                    }
                }
                .padding(.horizontal, 12)
                .padding(.top, 2)
            }
        }
        .frame(maxHeight: .infinity, alignment: .top)
        .background(Color.primary.opacity(0.025))
        .overlay(alignment: .trailing) {
            Rectangle().fill(NativeDesign.hairline.opacity(0.55)).frame(width: 0.5)
        }
    }

    @ViewBuilder
    private var content: some View {
        if let pane = panes.first(where: { $0.id == store.settingsPane }) {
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

    private func close() {
        persistPane()
        store.closeSettings()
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
                    .font(.system(size: 14))
                    .foregroundStyle(.secondary)
                    .frame(width: 18, height: 22)
                Text(pane.title)
                    .font(.system(size: 14))
                    .foregroundStyle(.primary)
                    .lineLimit(1)
                Spacer(minLength: 0)
            }
            .padding(.leading, 12)
            .padding(.trailing, 16)
            .frame(height: 36)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(selected ? NativeDesign.hoverFill(colorScheme: colorScheme) : hovered ? NativeDesign.subtleFill(colorScheme: colorScheme) : .clear, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
        .accessibilityAddTraits(selected ? .isSelected : [])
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
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 150), spacing: 14)], spacing: 14) {
                    ThemeCard(id: "system", title: "跟随系统", systemImage: "circle.lefthalf.filled", selection: $theme)
                    ThemeCard(id: "light", title: "浅色", systemImage: "sun.max", selection: $theme)
                    ThemeCard(id: "dark", title: "深色", systemImage: "moon", selection: $theme)
                }
            }
            .padding(.horizontal, 24)
            .padding(.vertical, 14)
            .frame(maxWidth: .infinity, alignment: .leading)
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
