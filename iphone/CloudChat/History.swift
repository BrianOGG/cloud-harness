import SwiftUI

struct History: View {
    let api: CloudAPI
    let current: String?
    let select: (Conversation?) -> Void
    let deleted: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var rows: [Conversation] = []
    @State private var query = ""
    @State private var loading = true
    @State private var failure: String?
    @State private var removal: Conversation?
    @State private var pendingArchive: Conversation?
    @State private var action = SettingsAction()
    @State private var archived = false
    @Environment(\.dynamicTypeSize) private var typeSize

    private var filtered: [Conversation] {
        rows.filter { row in
            let matches = query.isEmpty || row.label.localizedCaseInsensitiveContains(query)
                || row.title?.localizedCaseInsensitiveContains(query) == true
                || (row.workspace ?? "").localizedCaseInsensitiveContains(query)
            return matches && (row.archivedAt != nil) == archived
        }
    }

    var body: some View {
        NavigationStack {
            List {
                if let failure {
                    Text(failure).foregroundStyle(.red)
                    Button("重试") { Task { await load() } }
                }
                if loading {
                    ProgressView().frame(maxWidth: .infinity)
                } else if filtered.isEmpty && failure == nil {
                    ContentUnavailableView(query.isEmpty ? (archived ? "暂无已归档对话" : "暂无对话") : "没有匹配的对话",
                                           systemImage: "bubble.left.and.bubble.right")
                }
                ForEach(filtered) { row in
                    Button {
                        select(row)
                        dismiss()
                    } label: {
                        let large = typeSize.isAccessibilitySize
                        let layout = large ? AnyLayout(VStackLayout(alignment: .leading, spacing: 6))
                                           : AnyLayout(HStackLayout(spacing: 12))
                        layout {
                            VStack(alignment: .leading, spacing: 5) {
                                Text(row.label).lineLimit(large ? nil : 2)
                                    .fixedSize(horizontal: false, vertical: true)
                                layout {
                                    if let path = row.workspace {
                                        Text(URL(fileURLWithPath: path).lastPathComponent)
                                            .lineLimit(1).truncationMode(.middle)
                                    }
                                    if let date = row.updatedDate {
                                        Text(date.formatted(.relative(presentation: .named)))
                                    }
                                }
                                .font(.footnote).foregroundStyle(.secondary)
                            }
                            if !large { Spacer(minLength: 0) }
                            HStack(spacing: 8) {
                                if row.latestRunStatus == "WAITING" {
                                    Text("待处理").font(.caption).foregroundStyle(.orange)
                                } else if row.latestRunStatus == "RUNNING" {
                                    ProgressView().controlSize(.small).accessibilityLabel("运行中")
                                } else if row.latestRunStatus == "FAILED" {
                                    Image(systemName: "exclamationmark.circle").foregroundStyle(.red)
                                        .accessibilityLabel("运行失败")
                                }
                                if row.id == current { Image(systemName: "checkmark").accessibilityLabel("当前对话") }
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .multilineTextAlignment(.leading)
                        .padding(.vertical, 5)
                        .contentShape(Rectangle())
                    }
                    .listRowSeparator(.hidden)
                    .swipeActions(edge: .trailing, allowsFullSwipe: false) { actions(row) }
                    .contextMenu { actions(row) }
                    .accessibilityAddTraits(row.id == current ? .isSelected : [])
                }
            }
            .listStyle(.plain)
            .navigationTitle(archived ? "已归档" : "对话")
            .navigationBarTitleDisplayMode(.inline)
            .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always),
                        prompt: typeSize.isAccessibilitySize ? "搜索" : "搜索标题或工作区")
            .refreshable { await load() }
            .task { await load() }
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button("关闭", systemImage: "xmark") { dismiss() }
                }
                ToolbarItem(placement: .topBarTrailing) {
                    Button("新对话", systemImage: "square.and.pencil") {
                        select(nil)
                        dismiss()
                    }
                }
            }
            .safeAreaInset(edge: .bottom) {
                HStack {
                    if !typeSize.isAccessibilitySize {
                        Label(api.connection.endpoint.host ?? "云端连接", systemImage: "cloud")
                            .lineLimit(1).foregroundStyle(.secondary)
                    }
                    Spacer()
                    Button(archived ? "返回对话" : "已归档", systemImage: archived ? "bubble.left" : "archivebox") {
                        archived.toggle()
                    }.frame(minHeight: 44).padding(.vertical, 4)
                }
                .font(.subheadline)
                .padding(.horizontal, 20)
                .frame(minHeight: 54)
                .background(.bar)
            }
            .settingsAction(action)
            .confirmationDialog("停止任务并归档？", isPresented: Binding(
                get: { pendingArchive != nil }, set: { if !$0 { pendingArchive = nil } }
            ), titleVisibility: .visible, presenting: pendingArchive) { row in
                Button("停止并归档", role: .destructive) { archive(row) }
            } message: { row in
                Text("「\(row.label)」中进行的任务会停止。")
            }
            .confirmationDialog("永久删除这条云端对话？", isPresented: Binding(
                get: { removal != nil }, set: { if !$0 { removal = nil } }
            ), titleVisibility: .visible, presenting: removal) { row in
                Button("删除对话", role: .destructive) {
                    action.run {
                        try await api.action("DELETE", "sessions/\(row.id)")
                        deleted(row.id)
                        await load()
                    }
                }
            } message: { row in
                Text("「\(row.label)」的消息和运行记录将永久删除。")
            }
        }
    }

    @ViewBuilder
    private func actions(_ row: Conversation) -> some View {
        let restoring = row.archivedAt != nil
        Button(restoring ? "取消归档" : "归档", systemImage: restoring ? "tray.and.arrow.up" : "archivebox") {
            if !restoring && (row.latestRunStatus == "WAITING" || row.latestRunStatus == "RUNNING") {
                pendingArchive = row
            } else {
                archive(row)
            }
        }
        .tint(.indigo)
        Button("删除", systemImage: "trash", role: .destructive) { removal = row }
            .disabled(row.latestRunStatus == "WAITING" || row.latestRunStatus == "RUNNING")
    }

    private func archive(_ row: Conversation) {
        action.run {
            _ = try await api.write("PATCH", "sessions/\(row.id)", body: ["archived": row.archivedAt == nil])
            await load()
        }
    }

    private func load() async {
        do {
            let sessions: [Conversation] = try await api.get("sessions")
            rows = sessions.sorted { $0.updatedAt > $1.updatedAt }
            failure = nil
        } catch {
            if !Task.isCancelled { failure = error.localizedDescription }
        }
        loading = false
    }
}
