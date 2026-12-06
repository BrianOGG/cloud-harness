import SwiftUI

struct SidebarView: View {
    @Bindable var store: WorkspaceStore
    @State private var renaming: String?
    @State private var draft = ""
    @State private var deleting: SessionView?
    @FocusState private var renameFocused: Bool

    var body: some View {
        List(selection: $store.selection) {
            Section(store.showArchived ? "已归档" : "对话") {
                ForEach(store.visibleSessions) { session in
                    row(session).tag(session.id).contextMenu { menu(session) }
                }
            }
        }
        .listStyle(.sidebar)
        .searchable(text: $store.search, placement: .sidebar, prompt: "筛选对话")
        .overlay {
            if store.loadingSessions { ProgressView().controlSize(.small) }
            else if store.visibleSessions.isEmpty {
                ContentUnavailableView(store.search.isEmpty ? (store.showArchived ? "没有已归档的对话" : "还没有对话") : "没有匹配的对话",
                                       systemImage: store.search.isEmpty ? "bubble.left.and.bubble.right" : "magnifyingglass")
            }
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            HStack {
                Picker("范围", selection: $store.showArchived) {
                    Text("对话").tag(false)
                    Text("已归档").tag(true)
                }
                .pickerStyle(.segmented).labelsHidden().controlSize(.small)
            }
            .padding(10)
            .background(.bar)
        }
        .onDeleteCommand { deleting = store.selectedSession }
        .confirmationDialog("删除“\(deleting.map(store.title(for:)) ?? "")”？", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }), presenting: deleting) { session in
            Button("删除", role: .destructive) { Task { await store.delete(session.id) } }
            Button("取消", role: .cancel) {}
        } message: { _ in Text("对话记录将被永久删除，无法恢复。") }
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
                Text(store.title(for: session)).lineLimit(1).truncationMode(.tail)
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
