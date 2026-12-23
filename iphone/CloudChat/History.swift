import SwiftUI

struct History: View {
    @Environment(ChatWindow.self) private var window
    let api: CloudAPI
    let chat: Chat
    let sidebar: Bool
    @Binding var searching: Bool
    private var current: String? { chat.id }
    @Environment(\.scenePhase) private var phase
    let drafts: [String: String]
    let select: (Conversation?) -> Void
    let inbox: () -> Void
    let tasks: () -> Void
    @Environment(\.openWindow) private var openWindow
    @Environment(\.supportsMultipleWindows) private var multipleWindows
    let deleted: (String) -> Void
    @State private var rows: [Conversation] = []
    @State private var query = ""
    @State private var loading = true
    @State private var generation = 0
    @State private var failure: String?
    @State private var removal: Conversation?
    @State private var pendingArchive: Conversation?
    @State private var action = SettingsAction()
    private enum Scope { case all, waiting, archived }
    @State private var scope = Scope.all
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var emptyTitle: String {
        if !query.isEmpty { return "没有匹配的对话" }
        switch scope {
        case .waiting: return "暂无待处理对话"
        case .archived: return "暂无已归档对话"
        case .all: return "暂无对话"
        }
    }

    private var filtered: [Conversation] {
        rows.filter { row in
            let matches = query.isEmpty || row.label.localizedCaseInsensitiveContains(query)
                || row.title?.localizedCaseInsensitiveContains(query) == true
                || (row.projectWorkspace ?? row.workspace ?? "").localizedCaseInsensitiveContains(query)
            return matches && (row.archivedAt != nil) == (scope == .archived)
                && (scope != .waiting || row.latestRunStatus == "WAITING")
        }
    }

    var body: some View {
        let results = filtered
        List {
            if !searching {
                HostPicker()
                    .listRowSeparator(.hidden)
            }
            let waiting = rows.filter { $0.archivedAt == nil && $0.latestRunStatus == "WAITING" }.count
            CloudChoices(title: "对话范围", options: [.all, .waiting, .archived], selection: $scope) { item in
                switch item {
                case .all: "全部"
                case .waiting: waiting > 0 ? "待处理 \(waiting)" : "待处理"
                case .archived: "已归档"
                }
            }
            .listRowSeparator(.hidden)
            .padding(.vertical, 6)
            if let failure {
                RetryNotice(message: failure) { Task { await load() } }
            }
            if loading {
                CloudLoading(title: "正在加载对话…").listRowSeparator(.hidden)
            } else if results.isEmpty && failure == nil {
                ContentUnavailableView {
                    Label(emptyTitle, systemImage: query.isEmpty ? "bubble.left.and.bubble.right" : "magnifyingglass")
                } actions: {
                    if !query.isEmpty {
                        Button("清除搜索") { query = "" }
                    } else if scope != .all {
                        Button("查看全部对话") { scope = .all }
                    } else {
                        Button("新对话") { choose(nil) }
                    }
                }
                .tint(.cloudBlue)
                .listRowSeparator(.hidden)
            }
            ForEach(results) { row in
                Button {
                    choose(row)
                } label: {
                    let large = typeSize.isAccessibilitySize
                    let layout = large ? AnyLayout(VStackLayout(alignment: .leading, spacing: 6))
                                       : AnyLayout(HStackLayout(spacing: 12))
                    layout {
                        VStack(alignment: .leading, spacing: 5) {
                            Text(row.label).font(.body.weight(.medium)).lineLimit(large ? nil : 2)
                                .fixedSize(horizontal: false, vertical: true)
                            if let draft = drafts[row.id] {
                                Label("草稿 · \(draft)", systemImage: "pencil")
                                    .font(.footnote).foregroundStyle(Color.cloudBlue).lineLimit(1)
                            }
                            layout {
                                if let path = row.projectWorkspace ?? row.workspace {
                                    Label(URL(fileURLWithPath: path).lastPathComponent, systemImage: row.projectWorkspace == nil ? "folder" : "arrow.triangle.branch")
                                        .lineLimit(large ? nil : 1).truncationMode(.middle)
                                        .fixedSize(horizontal: false, vertical: true)
                                }
                                if let date = row.updatedDate {
                                    Text(date, format: .relative(presentation: .named))
                                }
                            }
                            .font(.footnote).foregroundStyle(.secondary)
                        }
                        if !large { Spacer(minLength: 0) }
                        HStack(spacing: 8) {
                            if row.latestRunStatus == "WAITING" {
                                Text("待处理").font(.caption.weight(.medium)).foregroundStyle(Color.cloudBlue)
                                    .padding(.horizontal, 9).padding(.vertical, 5)
                                    .background(Color.cloudBlue.opacity(0.09), in: Capsule())
                                    .fixedSize()
                            } else if row.latestRunStatus == "RUNNING" {
                                ProgressView().controlSize(.small).accessibilityLabel("运行中")
                            } else if row.latestRunStatus == "FAILED" {
                                Image(systemName: "exclamationmark.circle").foregroundStyle(.red)
                                    .accessibilityLabel("运行失败")
                            }
                            if row.id == current && !sidebar {
                                Image(systemName: "checkmark.circle.fill").foregroundStyle(Color.cloudBlue)
                                    .accessibilityLabel("当前对话")
                            }
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .multilineTextAlignment(.leading)
                    .padding(.vertical, 9)
                    .contentShape(Rectangle())
                }
                .listRowSeparator(.hidden)
                .listRowInsets(EdgeInsets(top: 2, leading: 16, bottom: 2, trailing: 16))
                .listRowBackground(
                    RoundedRectangle(cornerRadius: 16)
                        .fill(row.id == current ? Color.cloudBlue.opacity(0.10) : Color.clear)
                        .padding(.horizontal, 6)
                )
                .hoverEffect(.highlight)
                .swipeActions(edge: .trailing, allowsFullSwipe: false) { actions(row) }
                .contextMenu { actions(row) }
                .accessibilityAddTraits(row.id == current ? .isSelected : [])
            }
        }
        .listStyle(.plain)
        .scrollDismissesKeyboard(.interactively)
        .sensoryFeedback(.selection, trigger: scope)
        .animation(reduceMotion ? nil : .snappy(duration: 0.23), value: scope)
        .navigationTitle("对话")
        .navigationBarTitleDisplayMode(.inline)
        .searchable(text: $query, isPresented: $searching, placement: .navigationBarDrawer(displayMode: .always),
                    prompt: typeSize.isAccessibilitySize ? "搜索" : "搜索标题或工作区")
        .refreshable { await load() }
        .task(id: refreshKey) {
            guard phase != .background else { return }
            repeat {
                await load()
                guard sidebar else { return }
                try? await Task.sleep(for: .seconds(15))
            } while !Task.isCancelled
        }
        .toolbar {
            ToolbarItemGroup(placement: sidebar ? .topBarTrailing : .topBarLeading) {
                Button("待处理看板", systemImage: "tray.full", action: inbox)
                    .keyboardShortcut("i", modifiers: [.command, .shift])
                Button("任务中心", systemImage: "calendar.badge.clock", action: tasks)
            }
            if !sidebar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("新对话", systemImage: "square.and.pencil") { choose(nil) }
                        .keyboardShortcut("n")
                }
            }
        }
        .settingsAction(action)
        .confirmationDialog("停止任务并归档？", isPresented: Binding(
            get: { pendingArchive != nil }, set: { if !$0 { pendingArchive = nil } }
        ), titleVisibility: .visible, presenting: pendingArchive) { row in
            Button("停止并归档", role: .destructive) { archive(row, stop: true) }
        } message: { row in
            Text("「\(row.label)」中进行的任务会停止，排队中的补充消息会撤回。")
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

    private var refreshKey: String {
        "\(phase)-\(current ?? "")-\(chat.root?.status ?? "")-\(chat.busy)"
    }

    private func choose(_ row: Conversation?) {
        searching = false
        select(row)
    }

    @ViewBuilder
    private func actions(_ row: Conversation) -> some View {
        let restoring = row.archivedAt != nil
        if multipleWindows {
            Button("在新窗口打开", systemImage: "macwindow.badge.plus") { openWindow(id: "chat", value: WindowTarget(host: window.host, conversation: row)) }
                .tint(.gray)
        }
        Button(restoring ? "取消归档" : "归档", systemImage: restoring ? "tray.and.arrow.up" : "archivebox") {
            if !restoring && (row.latestRunStatus == "WAITING" || row.latestRunStatus == "RUNNING") {
                pendingArchive = row
            } else {
                archive(row)
            }
        }
        .tint(.indigo)
        Button("删除", systemImage: "trash", role: .destructive) { removal = row }
            .tint(.red)
            .disabled(row.latestRunStatus == "WAITING" || row.latestRunStatus == "RUNNING")
    }

    private func archive(_ row: Conversation, stop: Bool = false) {
        action.run {
            let archiving = row.archivedAt == nil
            struct ArchiveRequest: Encodable {
                let archived: Bool
                let runPolicy: String?
            }
            let body = ArchiveRequest(archived: archiving,
                                      runPolicy: archiving ? (stop ? "stop_active" : "require_idle") : nil)
            do {
                _ = try await api.write("PATCH", "sessions/\(row.id)", body: body)
                await load()
            } catch let error as CloudError where archiving && !stop && error.status == 409 {
                pendingArchive = row
            } catch let error as CloudError where archiving && error.status == 400 && error.message.contains("run_policy") {
                throw CloudError("此服务版本不支持安全归档，请先更新服务。")
            } catch where stop {
                throw CloudError("未能确认停止并归档：\(error.localizedDescription)")
            }
        }
    }

    private func load() async {
        generation += 1
        let request = generation
        do {
            let sessions: [Conversation] = try await api.get("sessions")
            guard request == generation, !Task.isCancelled else { return }
            rows = sessions.filter { $0.bot != true }.sorted { $0.updatedAt > $1.updatedAt }
            failure = nil
        } catch {
            guard request == generation, !Task.isCancelled else { return }
            failure = error.localizedDescription
        }
        loading = false
    }
}
