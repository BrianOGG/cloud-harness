import AppKit
import SwiftUI

/// Conversation navigation modeled after DeepSeek Harness's compact sidebar:
/// brand, one prominent New Session bar, a bounded search/tree region, dense
/// 32pt rows, and a bottom settings/workspace foot instead of a stock List.
struct SidebarView: View {
    @Bindable var store: WorkspaceStore
    @State private var renaming: String?
    @State private var draft = ""
    @State private var deleting: SessionView?
    @State private var newChatHovered = false
    @State private var searchExpanded = false
    @FocusState private var searchFocused: Bool
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(spacing: 0) {
            brandRow
            newChatButton
                .padding(.horizontal, 12)
                .padding(.top, 2)
            navigationRows
                .padding(.horizontal, 8)
                .padding(.top, 8)
            sectionHeader
                .padding(.horizontal, 14)
                .padding(.top, 8)
                .padding(.bottom, 2)
            sessionRegion
            footer
        }
        .padding(.top, 6)
        .background(NativeDesign.sidebar.opacity(0.001))
        .confirmationDialog("删除“\(deleting.map(store.title(for:)) ?? "")”？", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }), presenting: deleting) { session in
            Button("删除", role: .destructive) { Task { await store.delete(session.id) } }
            Button("取消", role: .cancel) {}
        } message: { _ in Text("对话记录将被永久删除，无法恢复。") }
    }

    private var brandRow: some View {
        HStack(spacing: 7) {
            Image(systemName: "cloud.fill")
                .font(.system(size: 16, weight: .semibold))
                .foregroundStyle(.primary)
                .frame(width: 24, height: 24)
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 5) {
                    Text("cloud")
                        .font(.system(size: 17, weight: .semibold))
                        .lineLimit(1)
                        .fixedSize()
                    Text("HARNESS")
                        .font(.system(size: 7.5, weight: .bold))
                        .tracking(0.7)
                        .padding(.horizontal, 4)
                        .padding(.vertical, 2.5)
                        .background(NativeDesign.subtleFill(colorScheme: colorScheme), in: RoundedRectangle(cornerRadius: 4, style: .continuous))
                        .overlay {
                            RoundedRectangle(cornerRadius: 4, style: .continuous)
                                .strokeBorder(NativeDesign.hairline.opacity(0.7), lineWidth: 0.5)
                        }
                        .fixedSize()
                }
                Text("cloud")
                    .font(.system(size: 17, weight: .semibold))
                    .lineLimit(1)
            }
            Spacer(minLength: 0)
        }
        .frame(height: 42)
        .padding(.horizontal, 14)
    }

    private var newChatButton: some View {
        Button { store.newChat() } label: {
            ZStack {
                HStack(spacing: 6) {
                    Image(systemName: "square.and.pencil")
                        .font(.system(size: 12, weight: .medium))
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
            .background(colorScheme == .dark ? Color.white.opacity(newChatHovered ? 0.16 : 0.12) : NativeDesign.elevated.opacity(0.94), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .strokeBorder(NativeDesign.hairline.opacity(0.7), lineWidth: 0.5)
            }
            .contentShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        }
        .buttonStyle(.plain)
        .onHover { newChatHovered = $0 }
        .help("新对话（⌘N）")
    }

    private var navigationRows: some View {
        VStack(spacing: 2) {
            SidebarNavigationRow(title: "任务中心", systemImage: "calendar.badge.clock") {
                NativeSettings.show(store, pane: NativeSettings.tasks)
            }
            SidebarNavigationRow(title: "Skills", systemImage: "wand.and.stars") {
                NativeSettings.show(store, pane: NativeSettings.skills)
            }
            SidebarNavigationRow(title: "MCP 服务", systemImage: "powerplug") {
                NativeSettings.show(store, pane: NativeSettings.mcp)
            }
        }
    }

    private var sectionHeader: some View {
        HStack(spacing: 4) {
            if searchExpanded || !store.search.isEmpty {
                expandedSearch
            } else {
                Text("工作区")
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(.tertiary)
                    .lineLimit(1)
                Spacer(minLength: 0)
                Button {
                    withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) { searchExpanded = true }
                    searchFocused = true
                } label: {
                    Image(systemName: "magnifyingglass")
                        .font(.system(size: 11.5, weight: .medium))
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 28)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .help("搜索对话")
                viewOptions
            }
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
            TextField("搜索对话", text: $store.search)
                .textFieldStyle(.plain)
                .font(.system(size: 13))
                .focused($searchFocused)
            Button {
                if store.search.isEmpty {
                    withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) { searchExpanded = false }
                } else {
                    store.search = ""
                    searchFocused = true
                }
            } label: {
                Image(systemName: store.search.isEmpty ? "chevron.left" : "xmark.circle.fill")
                    .font(.system(size: 10.5, weight: .medium))
                    .foregroundStyle(.tertiary)
                    .frame(width: 24, height: 30)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(store.search.isEmpty ? "收起搜索" : "清除搜索")
        }
        .padding(.horizontal, 3)
        .frame(height: 32)
        .frame(maxWidth: .infinity)
        .overlay {
            RoundedRectangle(cornerRadius: 9, style: .continuous)
                .strokeBorder(NativeDesign.hairline.opacity(0.85), lineWidth: 0.5)
        }
    }

    private var viewOptions: some View {
        Menu {
            Button("最近对话") { store.showArchived = false }
            Button("已归档") { store.showArchived = true }
        } label: {
            Image(systemName: "slider.horizontal.3")
                .font(.system(size: 11.5, weight: .medium))
                .foregroundStyle(.secondary)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle())
        }
        .menuStyle(.borderlessButton)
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
        List(selection: selectionBinding) {
            SidebarWorkspaceRow(workspace: store.workspace)
                .background(ListSelectionHider())
                .listRowSeparator(.hidden)
                .listRowInsets(EdgeInsets(top: 1, leading: 0, bottom: 1, trailing: 0))
                .listRowBackground(Color.clear)
            if store.loadingSessions {
                ProgressView().controlSize(.small)
                    .frame(maxWidth: .infinity)
                    .padding(.top, 48)
                    .listRowSeparator(.hidden)
                    .listRowInsets(EdgeInsets(top: 1, leading: 0, bottom: 1, trailing: 0))
                    .listRowBackground(Color.clear)
            } else if store.visibleSessions.isEmpty {
                VStack(spacing: 7) {
                    Image(systemName: store.search.isEmpty ? "bubble.left" : "magnifyingglass")
                        .font(.system(size: 20))
                        .foregroundStyle(.quaternary)
                    Text(store.search.isEmpty ? (store.showArchived ? "没有已归档的对话" : "还没有对话") : "没有匹配的对话")
                        .font(.system(size: 12.5))
                        .foregroundStyle(.tertiary)
                }
                .frame(maxWidth: .infinity)
                .padding(.top, 48)
                .listRowSeparator(.hidden)
                .listRowInsets(EdgeInsets(top: 1, leading: 0, bottom: 1, trailing: 0))
                .listRowBackground(Color.clear)
            } else {
                ForEach(store.visibleSessions) { session in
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
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .padding(.horizontal, 8)
        .padding(.vertical, 2)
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
        VStack(spacing: 0) {
            Divider().opacity(0.35)
            SidebarNavigationRow(title: "设置", systemImage: "gearshape") {
                NativeSettings.show(store)
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 5)
        }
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
private struct ListSelectionHider: NSViewRepresentable {
    func makeNSView(context: Context) -> SelectionHiderView { SelectionHiderView() }
    func updateNSView(_ nsView: SelectionHiderView, context: Context) { nsView.apply() }
}

private final class SelectionHiderView: NSView {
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
            HStack(spacing: 7) {
                Image(systemName: systemImage)
                    .font(.system(size: 13, weight: .regular))
                    .foregroundStyle(.secondary)
                    .frame(width: 17, height: 20)
                Text(title)
                    .font(.system(size: 13.5))
                    .foregroundStyle(.primary)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 8)
            .frame(height: 32)
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .background(hovered ? NativeDesign.subtleFill(colorScheme: colorScheme) : .clear, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .onHover { hovered = $0 }
    }
}

private struct SidebarWorkspaceRow: View {
    let workspace: URL
    @State private var hovered = false
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        Button {
            NSWorkspace.shared.activateFileViewerSelecting([workspace])
        } label: {
            HStack(spacing: 7) {
                Image(systemName: "folder.fill")
                    .font(.system(size: 12.5))
                    .foregroundStyle(.secondary)
                    .frame(width: 17, height: 20)
                Text(workspace.lastPathComponent)
                    .font(.system(size: 13.5, weight: .medium))
                    .lineLimit(1)
                Spacer(minLength: 4)
                Image(systemName: "arrow.up.forward")
                    .font(.system(size: 9, weight: .semibold))
                    .foregroundStyle(.tertiary)
                    .opacity(hovered ? 1 : 0)
            }
            .padding(.horizontal, 8)
            .frame(height: 32)
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .background(hovered ? NativeDesign.subtleFill(colorScheme: colorScheme) : .clear, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .onHover { hovered = $0 }
        .help(workspace.path)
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
                        .font(.system(size: 13.5))
                        .focused($renameFocused)
                        .onAppear { renameFocused = true }
                        .onSubmit(commitRename)
                        .onExitCommand(perform: cancelRename)
                } else {
                    Text(store.title(for: session))
                        .font(.system(size: 13.5))
                        .foregroundStyle(session.archivedAt == nil ? .primary : .secondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
                Spacer(minLength: 5)
                if !hovered, !renaming {
                    trailingResting
                }
            }
            .padding(.leading, 8)
            .padding(.trailing, hovered || selected ? 2 : 8)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
            .contentShape(Rectangle())
            if hovered || selected, !renaming {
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
        .background(fill, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .contentShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
        .onHover { hovered = $0 }
        .help(store.title(for: session))
        .accessibilityHint(accessibilityHint)
    }

    private var fill: Color {
        if selected { return NativeDesign.hoverFill(colorScheme: colorScheme) }
        return hovered ? NativeDesign.subtleFill(colorScheme: colorScheme) : .clear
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
                .font(.system(size: 10))
                .foregroundStyle(.tertiary)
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
