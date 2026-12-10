import SwiftUI

struct SidebarView: View {
    @Bindable var store: WorkspaceStore
    @State private var renaming: String?
    @State private var draft = ""
    @State private var deleting: SessionView?
    @FocusState private var renameFocused: Bool
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        List(selection: $store.selection) {
            Section(store.showArchived ? "已归档" : "最近") {
                ForEach(store.visibleSessions) { session in
                    row(session).tag(session.id).contextMenu { menu(session) }
                }
            }
        }
        .listStyle(.sidebar)
        .searchable(text: $store.search, placement: .sidebar, prompt: "筛选对话")
        .safeAreaInset(edge: .top, spacing: 0) {
            HStack(spacing: 9) {
                Image(systemName: "terminal")
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(.secondary)
                    .frame(width: 26, height: 26)
                    .background(.quinary, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                VStack(alignment: .leading, spacing: 1) {
                    Text(store.workspace.lastPathComponent)
                        .font(.system(size: 13, weight: .semibold))
                        .lineLimit(1)
                    Text("工作区")
                        .font(.system(size: 10.5))
                        .foregroundStyle(.secondary)
                }
                Spacer(minLength: 4)
                Button { store.newChat() } label: {
                    Image(systemName: "square.and.pencil")
                        .font(.system(size: 12, weight: .medium))
                        .frame(width: 24, height: 24)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .foregroundStyle(.secondary)
                .help("新对话（⌘N）")
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
        }
        .overlay {
            if store.loadingSessions { ProgressView().controlSize(.small) }
            else if store.visibleSessions.isEmpty {
                Text(store.search.isEmpty ? (store.showArchived ? "没有已归档的对话" : "还没有对话") : "没有匹配的对话")
                    .font(.callout)
                    .foregroundStyle(.tertiary)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            HStack(spacing: 2) {
                filterButton("对话", selected: !store.showArchived) { store.showArchived = false }
                filterButton("已归档", selected: store.showArchived) { store.showArchived = true }
            }
            .padding(3)
            .background(NativeDesign.subtleFill(colorScheme: colorScheme), in: Capsule())
            .padding(.vertical, 9)
        }
        .onDeleteCommand { deleting = store.selectedSession }
        .confirmationDialog("删除“\(deleting.map(store.title(for:)) ?? "")”？", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }), presenting: deleting) { session in
            Button("删除", role: .destructive) { Task { await store.delete(session.id) } }
            Button("取消", role: .cancel) {}
        } message: { _ in Text("对话记录将被永久删除，无法恢复。") }
    }

    private func filterButton(_ title: String, selected: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title)
                .font(.system(size: 11.5, weight: selected ? .medium : .regular))
                .foregroundStyle(selected ? .primary : .secondary)
                .padding(.horizontal, 11).padding(.vertical, 4)
                .background(selected ? NativeDesign.elevated : .clear, in: Capsule())
                .contentShape(Capsule())
        }
        .buttonStyle(.plain)
    }

    @ViewBuilder private func row(_ session: SessionView) -> some View {
        if renaming == session.id {
            TextField("对话名称", text: $draft)
                .textFieldStyle(.plain)
                .focused($renameFocused)
                .onSubmit { commitRename(session.id) }
                .onExitCommand { renaming = nil }
                .onChange(of: renameFocused) { _, focused in if !focused, renaming == session.id { commitRename(session.id) } }
        } else {
            HStack(spacing: 6) {
                Text(store.title(for: session))
                    .font(.system(size: 13))
                    .lineLimit(1).truncationMode(.tail)
                Spacer(minLength: 4)
                status(session)
            }
            .help(store.title(for: session))
        }
    }

    @ViewBuilder private func status(_ session: SessionView) -> some View {
        switch session.latestRunStatus {
        case "RUNNING": ProgressView().controlSize(.mini)
        case "WAITING": Image(systemName: "exclamationmark.circle.fill").foregroundStyle(.orange).help("等待你的处理")
        case "FAILED": Image(systemName: "xmark.circle").foregroundStyle(.red).help("上次运行失败")
        default: EmptyView()
        }
    }

    @ViewBuilder private func menu(_ session: SessionView) -> some View {
        Button("重命名…") {
            draft = store.title(for: session)
            renaming = session.id
            renameFocused = true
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

    private func commitRename(_ id: String) {
        store.rename(id, to: draft)
        renaming = nil
    }
}
