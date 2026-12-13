import SwiftUI

struct History: View {
    let api: CloudAPI
    let current: String?
    let select: (Conversation?) -> Void
    let disconnect: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var rows: [Conversation] = []
    @State private var query = ""
    @State private var loading = true
    @State private var failure: String?
    @State private var confirm = false
    @State private var archived = false

    private var filtered: [Conversation] {
        rows.filter { row in
            let matches = query.isEmpty || row.label.localizedCaseInsensitiveContains(query)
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
                    ContentUnavailableView(query.isEmpty ? "暂无对话" : "没有匹配的对话",
                                           systemImage: "bubble.left.and.bubble.right")
                }
                ForEach(filtered) { row in
                    Button {
                        select(row)
                        dismiss()
                    } label: {
                        HStack(spacing: 12) {
                            VStack(alignment: .leading, spacing: 5) {
                                Text(row.label).lineLimit(2)
                                if let path = row.workspace {
                                    Text(URL(fileURLWithPath: path).lastPathComponent)
                                        .font(.footnote).foregroundStyle(.secondary)
                                }
                            }
                            Spacer()
                            if row.latestRunStatus == "WAITING" {
                                Text("待处理").font(.caption).foregroundStyle(.orange)
                            } else if row.latestRunStatus == "RUNNING" {
                                ProgressView().controlSize(.small).accessibilityLabel("运行中")
                            }
                            if row.id == current { Image(systemName: "checkmark").accessibilityLabel("当前对话") }
                        }
                        .padding(.vertical, 5)
                        .contentShape(Rectangle())
                    }
                    .listRowSeparator(.hidden)
                }
            }
            .listStyle(.plain)
            .navigationTitle(archived ? "已归档" : "对话")
            .navigationBarTitleDisplayMode(.inline)
            .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always),
                        prompt: "搜索标题或工作区")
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
                    Button { confirm = true } label: {
                        Label(api.connection.endpoint.host ?? "云端连接", systemImage: "cloud")
                            .lineLimit(1)
                    }
                    Spacer()
                    Button(archived ? "全部对话" : "已归档") { archived.toggle() }
                }
                .font(.subheadline)
                .padding(.horizontal, 20)
                .frame(minHeight: 54)
                .background(.bar)
            }
            .confirmationDialog("移除这台设备上保存的云端连接？", isPresented: $confirm, titleVisibility: .visible) {
                Button("断开并移除令牌", role: .destructive) {
                    do {
                        try Connection.forget()
                        dismiss()
                        disconnect()
                    } catch { failure = error.localizedDescription }
                }
            } message: {
                Text(api.connection.endpoint.absoluteString)
            }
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
