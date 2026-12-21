import AppKit
import SwiftUI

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
    @State private var listHeight: CGFloat = 0
    @FocusState private var searchFocused: Bool
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let root = store.groupPath(store.workspace.path)
        let selectedGroup = store.groupPath(store.selectedSession?.groupPath ?? root)
        let labels = store.workspaceLabels
        VStack(spacing: 0) {
            topStrip
            if !shortWindow {
                brandRow
                    .padding(.top, -12)
            }
            HostNavigation(store: store, workspaceLabels: labels, selectedGroup: selectedGroup)
                .padding(.horizontal, 10)
                .padding(.bottom, 6)
            newChatButton
                .padding(.horizontal, 10)
                .padding(.top, 2)
            sectionHeader
                .padding(.leading, 12)
                .padding(.trailing, 8)
                .padding(.top, 8)
            sessionRegion(root: root, selectedGroup: selectedGroup, labels: labels)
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
            collapsedWorkspaces.remove(store.groupPath(session.groupPath ?? store.workspace.path))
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
                    Text(store.isBot ? "新话题" : "新对话")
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
                Text(store.showArchived ? "已归档" : store.isBot ? "话题" : "工作区")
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
                if !store.isBot && store.api.local {
                    Button {
                        (NSApp.delegate as? DesktopApp)?.chooseWorkspace()
                    } label: {
                        Image(systemName: "folder")
                            .font(.system(size: 13, weight: .medium))
                            .foregroundStyle(.secondary)
                            .frame(width: 28, height: 28)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(NativeQuietButtonStyle())
                    .accessibilityLabel("打开本地工作区")
                    .help("打开本地工作区")
                }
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
        NativeChoice(title: "筛选对话", options: [(false, "最近对话"), (true, "已归档")],
                     selection: $store.showArchived, showsTitle: false, compact: true,
                     symbol: store.showArchived ? "archivebox" : "slider.horizontal.3")
            .font(.system(size: 12, weight: .medium))
    }

    private var selectionBinding: Binding<String?> {
        Binding(
            get: { store.selection },
            set: { store.selectSession($0, focusComposer: false) }
        )
    }

    private func sessionRegion(root: String, selectedGroup: String, labels: [String: String]) -> some View {
        let grouped = Dictionary(grouping: store.visibleSessions) { store.groupPath($0.groupPath ?? root) }
        let paths = [root] + grouped.keys.filter { $0 != root }.sorted()
        let rowCount = paths.reduce(0) { count, path in
            count + (collapsedWorkspaces.contains(path) ? 0 : grouped[path]?.count ?? 0)
        } + (store.isBot ? 0 : paths.count)
        // Use the system tooltip if there is no unused space below the rows.
        let previewSpace = listHeight - CGFloat(rowCount) * 42 - 32
        return List(selection: selectionBinding) {
            ForEach(paths, id: \.self) { path in
                let expanded = Binding(
                    get: { !collapsedWorkspaces.contains(path) },
                    set: { value in
                        if value { collapsedWorkspaces.remove(path) }
                        else { collapsedWorkspaces.insert(path) }
                    }
                )
                if !store.isBot {
                    SidebarWorkspaceRow(store: store, workspace: URL(fileURLWithPath: path),
                                        title: labels[path] ?? path, selected: path == selectedGroup, expanded: expanded)
                        .padding(.top, path == paths.first ? 0 : 6)
                        .listRowSeparator(.hidden)
                        .listRowInsets(EdgeInsets(top: 1, leading: 0, bottom: 1, trailing: 0))
                        .listRowBackground(Color.clear)
                }
                if expanded.wrappedValue {
                    let sessions = grouped[path] ?? []
                    let labels = Self.sessionLabels(for: sessions, title: store.title(for:))
                    ForEach(sessions) { session in
                        SidebarSessionRow(
                            store: store,
                            session: session,
                            label: labels[session.id],
                            useTooltip: previewSpace < 60,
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
                        .background(ListSelectionHider())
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
                        .foregroundStyle(.secondary)
                    Text(store.search.isEmpty ? "暂无对话" : "没有找到匹配的对话")
                        .font(.system(size: 13))
                        .foregroundStyle(.secondary)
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
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { listHeight = $0 }
        .overlayPreferenceValue(SessionPreview.self) { title in
            if let title, previewSpace >= 60, !store.settingsVisible, !store.loadingSessions {
                Text(title)
                    .font(.callout)
                    .lineLimit(min(7, Int((previewSpace - 20) / 20)))
                    .padding(10)
                    .frame(maxHeight: previewSpace, alignment: .bottomLeading)
                    .fixedSize(horizontal: false, vertical: true)
                    .nativeFloatingCard(radius: 10)
                    .padding(.horizontal, 10)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomLeading)
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)
            }
        }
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

    // Only shorten the shared part when a full title won't fit. In sorted order
    // the longest shared prefix must be with one of the two neighbours.
    static func sessionLabels(for sessions: [SessionView], title: (SessionView) -> String) -> [String: (full: String, compact: String)] {
        let groups = Dictionary(grouping: sessions, by: title)
        let names = groups.keys.sorted()
        var result: [String: (full: String, compact: String)] = [:]
        for (index, name) in names.enumerated() {
            let shared = [index - 1, index + 1].filter { names.indices.contains($0) }
                .map { name.commonPrefix(with: names[$0]).count }.max() ?? 0
            let matches = groups[name] ?? []
            guard shared > 4 || matches.count > 1 else { continue }
            let compact = shared > 4 && shared < name.count
                ? String(name.prefix(2)) + "…" + name.dropFirst(shared)
                : name
            for (offset, session) in matches.sorted(by: { $0.id < $1.id }).enumerated() {
                let prefix = matches.count > 1 ? "（\(offset + 1)）" : ""
                result[session.id] = (prefix + name, prefix + compact)
            }
        }
        return result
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
            // SwiftUI can restore a recycled row's highlight independently of the table.
            if let row = current as? NSTableRowView, row.selectionHighlightStyle != .none {
                row.selectionHighlightStyle = .none
            }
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
        .padding(.horizontal, 2)
        .onHover { hovered = $0 }
    }
}

/// Sessions report the server's resolved path; the app may hold an alias such as /tmp.
@MainActor private var canonicalWorkspaces: [String: String] = [:]
extension WorkspaceStore {
    func groupPath(_ path: String) -> String {
        let group = isBot ? workspace.path : path
        return api.local ? canonicalWorkspace(group) : group
    }

    // Only show parent components when sibling groups share a name.
    var workspaceLabels: [String: String] {
        let root = groupPath(workspace.path)
        // Keep names stable when a search or archive filter hides a sibling.
        var paths = Set(sessions.map { groupPath($0.groupPath ?? root) })
        paths.insert(root)
        if api.local {
            // A bot page can have just one session group even with several local projects.
            for path in UserDefaults.standard.stringArray(forKey: "recentWorkspaces") ?? [] where path.hasPrefix("/") {
                paths.insert(canonicalWorkspace(path))
            }
            for host in hosts.known where host.remote == nil {
                paths.insert(canonicalWorkspace(host.workspace.path))
            }
        }
        let groups = Dictionary(grouping: paths) { ($0 as NSString).lastPathComponent }
        var labels: [String: String] = [:]
        for (name, paths) in groups {
            if paths.count == 1 {
                labels[paths[0]] = name
                continue
            }
            let parts = paths.map { ($0 as NSString).pathComponents }
            for (path, components) in zip(paths, parts) {
                for length in 2...max(2, components.count) {
                    let suffix = components.suffix(length)
                    if !parts.contains(where: { $0 != components && $0.suffix(length) == suffix }) {
                        labels[path] = NSString.path(withComponents: Array(suffix))
                        break
                    }
                }
            }
        }
        return labels
    }
}

extension ServiceHost {
    @MainActor func sidebarLabel(in labels: [String: String], group: String? = nil) -> String {
        guard remote == nil, let title = labels[group ?? canonicalWorkspace(workspace.path)] else { return label }
        return "本机 · " + title
    }
}

@MainActor private func canonicalWorkspace(_ path: String) -> String {
    if let known = canonicalWorkspaces[path] { return known }
    let resolved = realpath(path, nil).map { pointer -> String in
        defer { free(pointer) }
        return String(cString: pointer)
    } ?? path
    canonicalWorkspaces[path] = resolved
    return resolved
}

private struct SidebarWorkspaceRow: View {
    let store: WorkspaceStore
    let workspace: URL
    let title: String
    let selected: Bool
    private var mounted: Bool { workspace.path == store.groupPath(store.workspace.path) }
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
                    Text(title)
                        .font(.system(size: 13, weight: .semibold))
                        .lineLimit(1).truncationMode(.middle)
                    Spacer(minLength: 4)
                }
                .padding(.leading, 9)
                .padding(.trailing, store.api.local && expanded ? 52 : 8)
                .frame(height: 32)
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if store.api.local && hovered && expanded {
                workspaceActions
                    .padding(.trailing, 8)
            }
        }
        .background(hovered ? NativeDesign.hoverFill(colorScheme: colorScheme) : .clear, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .padding(.horizontal, 2)
        .onHover { hovered = $0 }
        .help(workspace.path)
        .contextMenu {
            if store.api.local {
                Button("在 Finder 中显示") {
                    NSWorkspace.shared.activateFileViewerSelecting([workspace])
                }
            }
            Button("拷贝路径") {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(workspace.path, forType: .string)
            }
        }
    }

    private var leadingSlot: some View {
        HStack(spacing: 5) {
            Image(systemName: "chevron.right")
                .font(.system(size: 9, weight: .semibold))
                .rotationEffect(.degrees(expanded ? 90 : 0))
                .foregroundStyle(.secondary)
                .frame(width: 10)
            Image(systemName: selected ? "folder.fill" : "folder")
                .font(.system(size: 12))
                .foregroundStyle(selected ? Color.accentColor : .secondary)
                .frame(width: 16)
        }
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
                if mounted {
                    store.newChat()
                } else {
                    (NSApp.delegate as? DesktopApp)?.open(workspace)
                }
            } label: {
                Image(systemName: mounted ? "plus" : "arrow.up.forward")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(.secondary)
                    .frame(width: 20, height: 20)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(mounted ? "新建对话" : "打开此工作区")
        }
    }
}

// Keep previews inside the sidebar's view lifetime, including during settings transitions.
private struct SessionPreview: PreferenceKey {
    static let defaultValue: String? = nil
    static func reduce(value: inout String?, nextValue: () -> String?) {
        value = nextValue() ?? value
    }
}

private struct SidebarSessionRow: View {
    let store: WorkspaceStore
    let session: SessionView
    let label: (full: String, compact: String)?
    let useTooltip: Bool
    let selected: Bool
    let renaming: Bool
    @Binding var draft: String
    let time: String
    let startRename: () -> Void
    let commitRename: () -> Void
    let cancelRename: () -> Void
    let requestDelete: () -> Void

    @State private var hovered = false
    @State private var preview = false
    @FocusState private var renameFocused: Bool
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.workspaceWindowSize) private var window

    var body: some View {
        HStack(spacing: 0) {
            HStack(spacing: 6) {
                statusSlot.frame(width: 8)
                if renaming {
                    TextField("对话名称", text: $draft)
                        .textFieldStyle(.plain)
                        .font(.system(size: 14))
                        .focused($renameFocused)
                        .onAppear { renameFocused = true }
                        .onSubmit(commitRename)
                        .onExitCommand(perform: cancelRename)
                } else {
                    if session.projectWorkspace != nil {
                        Image(systemName: "arrow.triangle.branch").foregroundStyle(.secondary)
                            .accessibilityLabel("隔离工作树").help("隔离工作树")
                    }
                    let title = store.title(for: session)
                    ViewThatFits(in: .horizontal) {
                        Text(label?.full ?? title).fixedSize()
                        Text(label?.compact ?? title)
                            .accessibilityLabel(label?.full ?? title)
                            .help(useTooltip ? title : "")
                            .preference(key: SessionPreview.self, value: hovered && preview ? title : nil)
                    }
                    .font(.system(size: 14))
                    .foregroundStyle(session.archivedAt == nil ? .primary : .secondary)
                    .lineLimit(1)
                }
                Spacer(minLength: 5)
                if !renaming {
                    trailingResting.fixedSize()
                }
            }
            .padding(.leading, store.isBot ? 10 : 42)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
            .contentShape(Rectangle())
            if !renaming {
                Menu {
                    Text(store.title(for: session))
                    Divider()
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
                .opacity(hovered ? 1 : 0)
                .accessibilityLabel("对话操作")
            }
        }
        .frame(height: 32)
        .background(fill, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(alignment: .leading) {
            if selected {
                Capsule().fill(Color.accentColor).frame(width: 3, height: 16).padding(.leading, 5)
            }
        }
        .padding(.horizontal, 2)
        .contentShape(Rectangle())
        .onHover { hovered = $0 }
        .onChange(of: window.width) { hovered = false }
        .onChange(of: window.height) { hovered = false }
        .onChange(of: store.settingsVisible) { hovered = false }
        .task(id: hovered) {
            preview = false
            guard hovered else { return }
            do { try await Task.sleep(for: .milliseconds(650)) } catch { return }
            preview = true
        }
        .accessibilityHint(accessibilityHint)
    }

    private var fill: Color {
        if selected { return Color.accentColor.opacity(colorScheme == .dark ? 0.24 : 0.12) }
        if hovered { return NativeDesign.subtleFill(colorScheme: colorScheme) }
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
                .font(.system(size: 11, weight: .semibold))
                .foregroundStyle(NativeDesign.pendingLabel)
        } else if !time.isEmpty && window.width >= 1200 {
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
