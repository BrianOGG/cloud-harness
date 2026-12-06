import SwiftUI

struct SessionListView: View {
    @Environment(AppState.self) private var state
    let client: APIClient

    @State private var sessions: [SessionView] = []
    @State private var approvals: [ApprovalView] = []
    @State private var loaded = false
    @State private var error: String?
    @State private var search = ""
    @State private var path: [String] = []
    @State private var showSettings = false
    @State private var showWorkspacePicker = false
    @State private var showArchived = false
    @State private var creating = false
    @State private var pendingDelete: SessionView?

    private var visible: [SessionView] {
        let query = search.trimmingCharacters(in: .whitespaces).lowercased()
        return sessions.filter { session in
            (session.archivedAt != nil) == showArchived
                && (query.isEmpty || session.displayTitle.lowercased().contains(query)
                    || (session.workspace ?? "").lowercased().contains(query))
        }
    }

    var body: some View {
        NavigationStack(path: $path) {
            List {
                if let error {
                    Section { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.red) }
                }
                if !approvals.isEmpty, !showArchived {
                    Section("待处理") {
                        ForEach(approvals) { approval in
                            NavigationLink(value: approval.sessionId) {
                                Label {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(title(for: approval)).lineLimit(1)
                                        Text(approval.summary).font(.footnote).foregroundStyle(.secondary).lineLimit(2)
                                    }
                                } icon: {
                                    Image(systemName: approval.waitReason == "approval" ? "hand.raised.fill" : "questionmark.bubble.fill")
                                        .foregroundStyle(.orange)
                                }
                            }
                        }
                    }
                }
                Section(showArchived ? "已归档" : "对话") {
                    ForEach(visible) { session in
                        NavigationLink(value: session.id) { SessionRow(session: session) }
                            .swipeActions(edge: .trailing) {
                                Button("删除", systemImage: "trash", role: .destructive) { pendingDelete = session }
                                Button(showArchived ? "恢复" : "归档", systemImage: showArchived ? "tray.and.arrow.up" : "archivebox") {
                                    Task { await archive(session, !showArchived) }
                                }
                                .tint(.gray)
                            }
                    }
                    if loaded, visible.isEmpty {
                        Text(search.isEmpty ? (showArchived ? "没有已归档的对话" : "还没有对话，点右上角新建。") : "没有匹配的对话")
                            .foregroundStyle(.secondary)
                    }
                }
            }
            .overlay { if !loaded, error == nil { ProgressView() } }
            .searchable(text: $search, prompt: "搜索对话")
            .refreshable { await load() }
            .navigationTitle("Cloud Harness")
            .navigationDestination(for: String.self) { id in
                ChatView(client: client, sessionID: id, title: sessions.first { $0.id == id }?.displayTitle ?? "新对话")
            }
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Menu {
                        Toggle("显示已归档", systemImage: "archivebox", isOn: $showArchived)
                        Button("服务连接", systemImage: "server.rack") { showSettings = true }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                    }
                    .accessibilityLabel("更多")
                }
                ToolbarItem(placement: .topBarTrailing) {
                    Menu {
                        Button("在默认工作区新建", systemImage: "square.and.pencil") { create(workspace: nil) }
                        Button("选择工作区…", systemImage: "folder") { showWorkspacePicker = true }
                    } label: {
                        if creating { ProgressView() } else { Image(systemName: "square.and.pencil") }
                    } primaryAction: {
                        create(workspace: nil)
                    }
                    .disabled(creating)
                    .accessibilityLabel("新建对话")
                    .accessibilityIdentifier("new-session")
                }
            }
            .sheet(isPresented: $showSettings) { SettingsView(client: client) }
            .sheet(isPresented: $showWorkspacePicker) {
                WorkspacePicker(client: client) { create(workspace: $0) }
            }
            .confirmationDialog("删除这个对话？", isPresented: Binding(get: { pendingDelete != nil }, set: { if !$0 { pendingDelete = nil } }),
                                titleVisibility: .visible, presenting: pendingDelete) { session in
                Button("删除", role: .destructive) { Task { await delete(session) } }
            } message: { _ in
                Text("对话及其运行记录会从主机上永久删除。")
            }
            .task {
                while !Task.isCancelled {
                    if path.isEmpty || !loaded { await load() }
                    try? await Task.sleep(for: .seconds(5))
                }
            }
            .onChange(of: path) { _, new in
                if new.isEmpty { Task { await load() } }
            }
        }
    }

    private func title(for approval: ApprovalView) -> String {
        sessions.first { $0.id == approval.sessionId }?.displayTitle ?? approval.sessionId
    }

    private func load() async {
        do {
            async let sessionList = client.listSessions()
            async let approvalList = client.listApprovals()
            let (newSessions, newApprovals) = try await (sessionList, approvalList)
            sessions = newSessions
            approvals = newApprovals
            error = nil
        } catch {
            if (error as? APIError)?.status == 401 {
                state.tokenRejected()
            } else if !Task.isCancelled, !(error is CancellationError), (error as? URLError)?.code != .cancelled {
                self.error = errorText(error)
            }
        }
        loaded = true
    }

    private func create(workspace: String?) {
        guard !creating else { return }
        creating = true
        Task {
            do {
                let created = try await client.createSession(workspace: workspace)
                await load()
                path = [created.id]
            } catch {
                self.error = errorText(error)
            }
            creating = false
        }
    }

    private func archive(_ session: SessionView, _ archived: Bool) async {
        do { try await client.setArchived(session.id, archived: archived) }
        catch { self.error = errorText(error) }
        await load()
    }

    private func delete(_ session: SessionView) async {
        do { try await client.deleteSession(session.id) }
        catch { self.error = errorText(error) }
        await load()
    }
}

private struct SessionRow: View {
    let session: SessionView

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline) {
                Text(session.displayTitle).font(.body).lineLimit(1)
                Spacer(minLength: 8)
                Text(Timestamps.relative(session.latestRunAt ?? session.updatedAt))
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
            HStack(spacing: 6) {
                if let status = session.latestRunStatus { StatusBadge(status: status) }
                if let name = session.workspaceName {
                    Label(name, systemImage: "folder").font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                }
                if session.workspaceExists == false {
                    Text("目录缺失").font(.footnote).foregroundStyle(.red)
                }
            }
        }
        .padding(.vertical, 2)
    }
}

struct StatusBadge: View {
    let status: String

    private var color: Color {
        switch status {
        case "RUNNING": return .blue
        case "WAITING": return .orange
        case "FAILED": return .red
        case "COMPLETED": return .green
        default: return .gray
        }
    }

    var body: some View {
        Text(StatusText.run(status))
            .font(.caption2.weight(.medium))
            .padding(.horizontal, 6)
            .padding(.vertical, 2)
            .background(color.opacity(0.14), in: Capsule())
            .foregroundStyle(color)
    }
}
