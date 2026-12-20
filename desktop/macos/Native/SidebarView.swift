import AppKit
import SwiftUI

/// Sidebar geometry and interaction copied from DeepSeek Harness's bundled source:
/// 8pt outer padding, 12pt row leading padding inside a 3pt paint inset,
/// 32pt rows, 14pt labels, 12pt radii, and a persistent settings shortcut.
struct SidebarView: View {
    @Bindable var store: WorkspaceStore
    var shortWindow = false
    var onNewChat: (() -> Void)?
    let collapse: () -> Void
    @State private var renaming: String?
    @State private var draft = ""
    @State private var deleting: SessionView?
    @State private var newChatHovered = false
    @State private var searchExpanded = false
    @State private var collapsedWorkspaces: Set<String> = []
    @FocusState private var searchFocused: Bool
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(spacing: 0) {
            topStrip
            if !shortWindow {
                brandRow
                    .padding(.top, -12)
            }
            newChatButton
                .padding(.horizontal, 10)
                .padding(.top, 2)
            sectionHeader
                .padding(.leading, 12)
                .padding(.trailing, 8)
                .padding(.top, 8)
            sessionRegion
            footer
        }
        .background {
            GeometryReader { proxy in
                Color.clear
                    .onAppear { store.reportSidebarWidth(proxy.size.width) }
                    .onChange(of: proxy.size.width) { _, width in store.reportSidebarWidth(width) }
            }
        }
        .onChange(of: store.renameRequestID, initial: true) { _, id in
            guard let id, let session = store.sessions.first(where: { $0.id == id }) else { return }
            if !store.visibleSessions.contains(where: { $0.id == id }) {
                closeSearch()
                store.showArchived = session.archivedAt != nil
            }
            collapsedWorkspaces.remove(canonicalWorkspace(session.workspace ?? store.workspace.path))
            draft = store.title(for: session)
            renaming = id
            store.renameRequestID = nil
        }
        .onChange(of: store.deleteRequestID, initial: true) { _, id in
            guard let id, let session = store.sessions.first(where: { $0.id == id }) else { return }
            deleting = session
            store.deleteRequestID = nil
        }
        .confirmationDialog("删除“\(deleting.map(store.title(for:)) ?? "")”？", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }), presenting: deleting) { session in
            Button("删除", role: .destructive) { Task { await store.delete(session.id) } }
            Button("取消", role: .cancel) {}
        } message: { _ in Text("对话记录将被永久删除，无法恢复。") }
    }

    private var topStrip: some View {
        HStack {
            Spacer(minLength: 0)
            Button(action: collapse) {
                Image(systemName: "sidebar.left")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(.secondary)
                    .frame(width: 28, height: 28)
                    .contentShape(Rectangle())
            }
            .buttonStyle(NativeQuietButtonStyle())
            .accessibilityLabel("收起侧栏")
            .help("收起侧栏")
            .padding(.trailing, 8)
        }
        .frame(height: 52)
        .background(WindowDragRegion())
    }

    private var brandRow: some View {
        HStack(spacing: 7) {
            Image(nsImage: NSApp.applicationIconImage)
                .resizable().frame(width: 30, height: 30)
                .accessibilityHidden(true)
            Text("Cloud Harness")
                .font(.system(size: 15, weight: .semibold))
                .lineLimit(1)
                .minimumScaleFactor(0.85)
            Spacer(minLength: 0)
        }
        .frame(height: 60)
        .padding(.leading, 8)
        .padding(.trailing, 8)
    }

    private var newChatButton: some View {
        Button {
            store.newChat()
            onNewChat?()
        } label: {
            ZStack {
                HStack(spacing: 6) {
                    Image(systemName: "square.and.pencil")
                        .font(.system(size: 13, weight: .medium))
                    Text("新对话")
                        .font(.system(size: 14, weight: .medium))
                }
                HStack {
                    Spacer()
                    Text("⌘N")
                        .font(.system(size: 11))
                        .foregroundStyle(.tertiary)
                        .opacity(newChatHovered ? 1 : 0)
                        .padding(.trailing, 10)
                }
            }
            .frame(maxWidth: .infinity)
            .frame(height: 38)
            .foregroundStyle(.primary)
            .background(colorScheme == .dark ? Color.white.opacity(newChatHovered ? 0.14 : 0.10) : NativeDesign.elevated.opacity(newChatHovered ? 0.65 : 0.94), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .strokeBorder(Color.primary.opacity(0.08), lineWidth: 1)
            }
            .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        }
        .buttonStyle(.plain)
        .onHover { newChatHovered = $0 }
        .help("新对话（⌘N）")
    }

    private var sectionHeader: some View {
        HStack(spacing: 4) {
            if searchExpanded || !store.search.isEmpty {
                expandedSearch
            } else {
                Text(store.showArchived ? "已归档" : "工作区")
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                Spacer(minLength: 0)
                Button {
                    withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) { searchExpanded = true }
                } label: {
                    Image(systemName: "magnifyingglass")
                        .font(.system(size: 11.5, weight: .medium))
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 28)
                        .contentShape(Rectangle())
                }
                .buttonStyle(NativeQuietButtonStyle())
                .help("搜索对话")
                Button {
                    (NSApp.delegate as? DesktopApp)?.chooseWorkspace()
                } label: {
                    Image(systemName: "folder.badge.plus")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 28)
                        .contentShape(Rectangle())
                }
                .buttonStyle(NativeQuietButtonStyle())
                .accessibilityLabel("打开工作区")
                .help("打开工作区")
            }
            viewOptions
        }
        .frame(height: 36)
        .animation(reduceMotion ? nil : .easeOut(duration: 0.18), value: searchExpanded || !store.search.isEmpty)
    }

    private var expandedSearch: some View {
        HStack(spacing: 4) {
            Image(systemName: "magnifyingglass")
                .font(.system(size: 11.5))
                .foregroundStyle(.tertiary)
                .frame(width: 24, height: 30)
            TextField(store.showArchived ? "搜索已归档对话" : "搜索对话", text: $store.search)
                .textFieldStyle(.plain)
                .font(.system(size: 14))
                .focused($searchFocused)
                .onAppear { searchFocused = true }
                .onExitCommand { closeSearch() }
            Button(action: closeSearch) {
                Image(systemName: "xmark.circle.fill")
                    .font(.system(size: 10.5, weight: .medium))
                    .foregroundStyle(.tertiary)
                    .frame(width: 24, height: 30)
                    .contentShape(Rectangle())
            }
            .buttonStyle(NativeQuietButtonStyle())
            .help("结束搜索（Esc）")
        }
        .padding(.horizontal, 3)
        .frame(height: 32)
        .frame(maxWidth: .infinity)
        .background(NativeDesign.elevated, in: RoundedRectangle(cornerRadius: 12))
        .overlay {
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .strokeBorder(searchFocused ? Color.accentColor.opacity(0.75) : NativeDesign.hairline, lineWidth: 1)
                .allowsHitTesting(false)
        }
    }

    private func closeSearch() {
        withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) {
            store.search = ""
            searchExpanded = false
        }
    }

    private var viewOptions: some View {
        Menu {
            Picker("筛选对话", selection: $store.showArchived) {
                Text("最近对话").tag(false)
                Text("已归档").tag(true)
            }
            .pickerStyle(.inline)
        } label: {
            Image(systemName: "slider.horizontal.3")
                .font(.system(size: 11.5, weight: .medium))
                .foregroundStyle(store.showArchived ? Color.accentColor : Color.secondary)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle())
        }
        .menuStyle(.button)
        .buttonStyle(NativeQuietButtonStyle())
        .menuIndicator(.hidden)
        .fixedSize()
        .help(store.showArchived ? "正在查看已归档" : "筛选对话")
    }

    private var selectionBinding: Binding<String?> {
        Binding(
            get: { store.selection },
            set: { store.selectSession($0, focusComposer: false) }
        )
    }

    private var sessionRegion: some View {
        let grouped = Dictionary(grouping: store.visibleSessions) { canonicalWorkspace($0.workspace ?? store.workspace.path) }
        let paths = [canonicalWorkspace(store.workspace.path)] + grouped.keys.filter { $0 != canonicalWorkspace(store.workspace.path) }.sorted()
        return List(selection: selectionBinding) {
            ForEach(paths, id: \.self) { path in
                let expanded = Binding(
                    get: { !collapsedWorkspaces.contains(path) },
                    set: { value in
                        if value { collapsedWorkspaces.remove(path) }
                        else { collapsedWorkspaces.insert(path) }
                    }
                )
                SidebarWorkspaceRow(store: store, workspace: URL(fileURLWithPath: path), expanded: expanded)
                    .background(ListSelectionHider())
                    .listRowSeparator(.hidden)
                    .listRowInsets(EdgeInsets(top: 1, leading: 0, bottom: 1, trailing: 0))
                    .listRowBackground(Color.clear)
                if expanded.wrappedValue {
                    ForEach(grouped[path] ?? []) { session in
                        SidebarSessionRow(
                            store: store,
                            session: session,
                            selected: store.selection == session.id,
                            renaming: renaming == session.id,
                            draft: $draft,
                            time: Self.relativeTime(session.updatedAt),
                            startRename: {
                                draft = store.title(for: session)
                                renaming = session.id
                            },
                            commitRename: { commitRename(session.id) },
                            cancelRename: { renaming = nil },
                            requestDelete: { deleting = session }
                        )
                        .tag(session.id)
                        .listRowSeparator(.hidden)
                        .listRowInsets(EdgeInsets(top: 1, leading: 0, bottom: 1, trailing: 0))
                        .listRowBackground(Color.clear)
                    }
                }
            }
            if store.loadingSessions {
                VStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                }
                .frame(maxWidth: .infinity)
                .padding(.top, 80)
                .listRowSeparator(.hidden)
                .listRowInsets(EdgeInsets(top: 1, leading: 0, bottom: 1, trailing: 0))
                .listRowBackground(Color.clear)
            } else if store.visibleSessions.isEmpty {
                VStack(spacing: 8) {
                    Image(systemName: store.search.isEmpty ? "bubble.left" : "magnifyingglass")
                        .font(.system(size: 18))
                        .foregroundStyle(.quaternary)
                    Text(store.search.isEmpty ? "暂无对话" : "没有找到匹配的对话")
                        .font(.system(size: 13))
                        .foregroundStyle(.tertiary)
                }
                .frame(maxWidth: .infinity)
                .padding(.top, 80)
                .listRowSeparator(.hidden)
                .listRowInsets(EdgeInsets(top: 1, leading: 0, bottom: 1, trailing: 0))
                .listRowBackground(Color.clear)
            }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .padding(.leading, 0)
        .padding(.trailing, 8)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .onDeleteCommand { deleting = store.selectedSession }
        .contextMenu(forSelectionType: String.self) { ids in
            if let id = ids.first, let session = store.visibleSessions.first(where: { $0.id == id }) {
                Button("重命名…") {
                    draft = store.title(for: session)
                    renaming = session.id
                }
                Button(session.archivedAt == nil ? "归档" : "取消归档") {
                    Task { await store.setArchived(session.id, session.archivedAt == nil) }
                }
                Button("拷贝会话 ID") {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(session.id, forType: .string)
                }
                Divider()
                Button("删除…", role: .destructive) { deleting = session }
            }
        }
    }

    private var footer: some View {
        SidebarNavigationRow(title: "设置", systemImage: "gearshape") {
            NativeSettings.show(store)
        }
        .help("设置（⌘,）")
        .padding(.horizontal, 8)
        .padding(.vertical, 10)
    }

    private func commitRename(_ id: String) {
        store.rename(id, to: draft)
        renaming = nil
    }

    private static func parseDate(_ value: String) -> Date? {
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let date = fractional.date(from: value) { return date }
        let plain = ISO8601DateFormatter()
        plain.formatOptions = [.withInternetDateTime]
        return plain.date(from: value)
    }

    private static func relativeTime(_ value: String) -> String {
        guard let date = parseDate(value) else { return "" }
        let interval = max(0, Date().timeIntervalSince(date))
        if interval < 60 { return "刚刚" }
        if interval < 3600 { return "\(Int(interval / 60))分钟" }
        if interval < 86_400 { return "\(Int(interval / 3600))小时" }
        if interval < 604_800 { return "\(Int(interval / 86_400))天" }
        return date.formatted(.dateTime.month(.abbreviated).day())
    }
}

/// SwiftUI Lists draw the platform's blue focused selection. The sidebar keeps
/// keyboard selection but draws its own restrained row fill, like the reference UI.
struct ListSelectionHider: NSViewRepresentable {
    func makeNSView(context: Context) -> SelectionHiderView { SelectionHiderView() }
    func updateNSView(_ nsView: SelectionHiderView, context: Context) { nsView.apply() }
}

final class SelectionHiderView: NSView {
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        apply()
        DispatchQueue.main.async { [weak self] in self?.apply() }
    }

    override func layout() {
        super.layout()
        apply()
    }

    func apply() {
        var view = superview
        while let current = view {
            if let table = current as? NSTableView {
                if table.selectionHighlightStyle != .none { table.selectionHighlightStyle = .none }
                return
            }
            view = current.superview
        }
    }
}

private struct SidebarNavigationRow: View {
    let title: String
    let systemImage: String
    let action: () -> Void
    @State private var hovered = false
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        Button(action: action) {
            HStack(spacing: 6) {
                Image(systemName: systemImage)
                    .font(.system(size: 13, weight: .regular))
                    .foregroundStyle(.secondary)
                    .frame(width: 16, height: 20)
                Text(title)
                    .font(.system(size: 14))
                    .foregroundStyle(.primary)
                Spacer(minLength: 0)
            }
            .padding(.leading, 9)
            .padding(.trailing, 8)
            .frame(height: 32)
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .background(hovered ? NativeDesign.hoverFill(colorScheme: colorScheme) : .clear, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .padding(.horizontal, 3)
        .onHover { hovered = $0 }
    }
}

/// Sessions report the server's resolved path; the app may hold an alias such as /tmp.
@MainActor private var canonicalWorkspaces: [String: String] = [:]
@MainActor func canonicalWorkspace(_ path: String) -> String {
    if let known = canonicalWorkspaces[path] { return known }
    let resolved = realpath(path, nil).map { pointer -> String in
        defer { free(pointer) }
        return String(cString: pointer)
    } ?? path
    canonicalWorkspaces[path] = resolved
    return resolved
}

struct WorkspaceMenuItems: View {
    let workspace: URL

    var body: some View {
        if let app = NSApp.delegate as? DesktopApp {
            ForEach(app.recent.filter { $0 != workspace.path }.prefix(5), id: \.self) { path in
                Button(URL(fileURLWithPath: path).lastPathComponent, systemImage: "folder") {
                    app.opensNewChat = true
                    app.open(URL(fileURLWithPath: path, isDirectory: true))
                }
                .help(path)
            }
            Divider()
            Button("打开文件夹…", systemImage: "folder.badge.plus", action: app.chooseWorkspace)
        }
    }
}

private struct SidebarWorkspaceRow: View {
    let store: WorkspaceStore
    let workspace: URL
    @Binding var expanded: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var hovered = false
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        ZStack(alignment: .trailing) {
            Button {
                withAnimation(reduceMotion ? nil : .easeOut(duration: 0.14)) { expanded.toggle() }
            } label: {
                HStack(spacing: 6) {
                    leadingSlot
                    Text(workspace.lastPathComponent)
                        .font(.system(size: 14))
                        .lineLimit(1)
                    Spacer(minLength: 4)
                }
                .padding(.leading, 9)
                .padding(.trailing, hovered && expanded ? 52 : 8)
                .frame(height: 32)
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if hovered && expanded {
                workspaceActions
                    .padding(.trailing, 8)
            }
        }
        .background(hovered ? NativeDesign.hoverFill(colorScheme: colorScheme) : .clear, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .padding(.horizontal, 3)
        .onHover { hovered = $0 }
        .help(workspace.path)
        .contextMenu {
            Button("在 Finder 中显示") {
                NSWorkspace.shared.activateFileViewerSelecting([workspace])
            }
            Button("拷贝路径") {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(workspace.path, forType: .string)
            }
        }
    }

    private var leadingSlot: some View {
        ZStack {
            if hovered {
                Image(systemName: "chevron.right")
                    .font(.system(size: 9, weight: .bold))
                    .rotationEffect(.degrees(expanded ? 90 : 0))
                    .foregroundStyle(.tertiary)
            } else {
                Image(systemName: expanded ? "folder.fill" : "folder")
                    .font(.system(size: 12.5))
                    .foregroundStyle(store.selection == nil ? Color.secondary : Color.accentColor)
            }
        }
        .frame(width: 16, height: 20)
    }

    private var workspaceActions: some View {
        HStack(spacing: 4) {
            Menu {
                Button("在 Finder 中显示") {
                    NSWorkspace.shared.activateFileViewerSelecting([workspace])
                }
                Button("拷贝路径") {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(workspace.path, forType: .string)
                }
            } label: {
                Image(systemName: "ellipsis")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(.secondary)
                    .frame(width: 20, height: 20)
                    .contentShape(Rectangle())
            }
            .menuStyle(.borderlessButton)
            .menuIndicator(.hidden)
            .fixedSize()
            Button {
                if workspace.path == canonicalWorkspace(store.workspace.path) {
                    store.newChat()
                } else {
                    (NSApp.delegate as? DesktopApp)?.open(workspace)
                }
            } label: {
                Image(systemName: workspace.path == canonicalWorkspace(store.workspace.path) ? "plus" : "arrow.up.forward")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(.secondary)
                    .frame(width: 20, height: 20)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(workspace.path == canonicalWorkspace(store.workspace.path) ? "新建对话" : "打开此工作区")
        }
    }
}

private struct SidebarSessionRow: View {
    let store: WorkspaceStore
    let session: SessionView
    let selected: Bool
    let renaming: Bool
    @Binding var draft: String
    let time: String
    let startRename: () -> Void
    let commitRename: () -> Void
    let cancelRename: () -> Void
    let requestDelete: () -> Void

    @State private var hovered = false
    @FocusState private var renameFocused: Bool
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        HStack(spacing: 0) {
            HStack(spacing: 6) {
                statusSlot
                if renaming {
                    TextField("对话名称", text: $draft)
                        .textFieldStyle(.plain)
                        .font(.system(size: 14))
                        .focused($renameFocused)
                        .onAppear { renameFocused = true }
                        .onSubmit(commitRename)
                        .onExitCommand(perform: cancelRename)
                } else {
                    Text(store.title(for: session))
                        .font(.system(size: 14))
                        .foregroundStyle(session.archivedAt == nil ? .primary : .secondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
                Spacer(minLength: 5)
                if !hovered, !renaming {
                    trailingResting
                }
            }
            .padding(.leading, 9)
            .padding(.trailing, hovered ? 2 : 8)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
            .contentShape(Rectangle())
            if hovered, !renaming {
                Menu {
                    Button("重命名…", action: startRename)
                    Button(session.archivedAt == nil ? "归档" : "取消归档") {
                        Task { await store.setArchived(session.id, session.archivedAt == nil) }
                    }
                    Button("拷贝会话 ID") {
                        NSPasteboard.general.clearContents()
                        NSPasteboard.general.setString(session.id, forType: .string)
                    }
                    Divider()
                    Button("删除…", role: .destructive, action: requestDelete)
                } label: {
                    Image(systemName: "ellipsis")
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(.secondary)
                        .frame(width: 24, height: 24)
                        .contentShape(Rectangle())
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .padding(.trailing, 4)
                .accessibilityLabel("对话操作")
            }
        }
        .frame(height: 32)
        .background(fill, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .padding(.horizontal, 3)
        .contentShape(Rectangle())
        .onHover { hovered = $0 }
        .help(store.title(for: session))
        .accessibilityHint(accessibilityHint)
    }

    private var fill: Color {
        if selected || hovered { return NativeDesign.hoverFill(colorScheme: colorScheme) }
        return .clear
    }

    @ViewBuilder private var statusSlot: some View {
        switch session.latestRunStatus {
        case "RUNNING":
            Circle().fill(.blue).frame(width: 6, height: 6)
                .frame(width: 16, height: 20)
                .help("正在运行")
        case "WAITING":
            Circle().fill(.orange).frame(width: 6, height: 6)
                .frame(width: 16, height: 20)
                .help("等待你的处理")
        case "FAILED":
            Circle().fill(.red).frame(width: 6, height: 6)
                .frame(width: 16, height: 20)
                .help("上次运行失败")
        default:
            Color.clear.frame(width: 16, height: 20)
        }
    }

    @ViewBuilder private var trailingResting: some View {
        if session.latestRunStatus == "WAITING" {
            Text("待处理")
                .font(.system(size: 10, weight: .medium))
                .foregroundStyle(.orange)
        } else if !time.isEmpty {
            Text(time)
                .font(.caption)
                .foregroundStyle(.secondary)
        }
    }

    private var accessibilityHint: String {
        switch session.latestRunStatus {
        case "RUNNING": return "正在运行"
        case "WAITING": return "等待你的处理"
        case "FAILED": return "上次运行失败"
        default: return "打开对话"
        }
    }
}
