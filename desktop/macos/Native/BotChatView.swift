import AppKit
import SwiftUI

struct BotChatView: View {
    let store: WorkspaceStore
    @State private var readingEarlier = false
    private var feed: BotFeed { store.feed }

    var body: some View {
        VStack(spacing: 0) {
            if !store.botReady {
                unavailable
            } else {
                if feed.session == store.selection, let issue = feed.issue {
                    SettingsBanner(kind: .error, text: issue).padding(.horizontal)
                }
                if store.selection == nil {
                    Spacer()
                    Text("今天想聊什么？").font(.title2.weight(.medium))
                    Spacer()
                } else {
                    transcript
                }
                ComposerView(store: store)
            }
        }
        .coordinateSpace(name: "chat")
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    @ViewBuilder private var unavailable: some View {
        if store.loadingSessions {
            ProgressView()
        } else {
            ContentUnavailableView {
                Label(store.botIssue == nil ? "此主机尚未启用 Bot" : "暂时无法打开助手", systemImage: "bubble.left")
            } description: {
                if let issue = store.botIssue { Text(issue) }
            } actions: {
                Button("主机与 Bot 设置") { store.showSettings(pane: NativeSettings.hosts) }
                Button("重试") { Task { await store.start() } }
            }
        }
    }

    private var transcript: some View {
        let rows = BotRow.timeline(messages: store.messages, runs: store.runs, feed: feed.session == store.selection ? feed.messages : [])
        let goals = Dictionary(rows.compactMap { row in row.feed?.task.map { ($0.id, row.text) } }, uniquingKeysWith: { first, _ in first })
        return ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    ForEach(rows) { row in
                        if let prompt = row.prompt {
                            TranscriptRow(runs: RunsStore.of(store), message: prompt, sameRun: [prompt], showRewind: false)
                        } else {
                            VStack(alignment: .leading, spacing: 7) {
                                if let reply = row.feed?.replyTo, let goal = goals[reply] {
                                    Label(goal, systemImage: "arrowshape.turn.up.left").lineLimit(1)
                                        .font(.callout).foregroundStyle(.secondary)
                                }
                                if row.failure {
                                    Label(row.text, systemImage: "exclamationmark.circle").foregroundStyle(.red).textSelection(.enabled)
                                } else if !row.text.isEmpty {
                                    MarkdownText(row.text)
                                }
                                if let item = row.feed {
                                    if let file = item.file { BotFileButton(store: store, item: item, file: file) }
                                    if let job = item.task { BotJobView(store: store, job: job).id(job.hostId + "/" + job.id) }
                                }
                            }
                        }
                    }
                    if store.activeRun?.status == "RUNNING" {
                        HStack(spacing: 8) {
                            ProgressView().controlSize(.small)
                            Text("正在思考…").font(.callout).foregroundStyle(.secondary)
                        }
                    }
                    Color.clear.frame(height: 4).id("bot-end")
                }
                .frame(maxWidth: NativeDesign.contentWidth, alignment: .leading)
                .padding(24)
                .frame(maxWidth: .infinity)
                .background(TranscriptScrollObserver(readingEarlier: $readingEarlier))
            }
            .overlay { if store.loadingMessages && rows.isEmpty { ProgressView() } }
            .safeAreaInset(edge: .bottom) {
                if readingEarlier {
                    Button("回到最新", systemImage: "arrow.down") {
                        readingEarlier = false
                        proxy.scrollTo("bot-end", anchor: .bottom)
                    }.controlSize(.small)
                }
            }
            .onChange(of: store.selection) { readingEarlier = false }
            .onChange(of: rows.last?.id, initial: true) {
                if !readingEarlier { proxy.scrollTo("bot-end", anchor: .bottom) }
            }
        }
    }
}

private struct BotFileButton: View {
    let store: WorkspaceStore
    let item: BotMessage
    let file: BotMessage.File
    @State private var busy = false

    var body: some View {
        HStack {
            Image(systemName: "doc.text").font(.title2).foregroundStyle(.secondary)
            VStack(alignment: .leading) {
                Text(file.name).lineLimit(1).truncationMode(.middle)
                Text(ByteCountFormatter.string(fromByteCount: file.size, countStyle: .file))
                    .font(.caption).foregroundStyle(.secondary)
            }
            if busy || file.state == "transferring" {
                ProgressView().controlSize(.small).accessibilityLabel("正在接收文件")
            } else if file.state == "ready" {
                Button("另存为…") { save() }
            } else {
                Button(file.state == "failed" ? "重新接收" : "接收") {
                    perform {
                        try await store.api.run("POST", "/v1/bot/files/" + APIClient.escape(item.id))
                    }
                }
            }
        }
        .padding(10)
        .background(.quaternary, in: RoundedRectangle(cornerRadius: 12))
    }

    private func save() {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = (file.name as NSString).lastPathComponent
        guard panel.runModal() == .OK, let target = panel.url else { return }
        perform { try await store.api.saveBotFile(item.id, to: target) }
    }

    private func perform(_ action: @escaping @MainActor () async throws -> Void) {
        guard let topic = store.selection else { return }
        busy = true
        Task {
            defer { busy = false }
            do { try await action() } catch { store.report(error) }
            await store.feed.refresh(store.api, id: topic)
        }
    }
}

private struct BotJobView: View {
    let store: WorkspaceStore
    let job: BotMessage.Job
    @State private var token = ""
    @State private var text = ""
    @State private var replying = false
    @State private var busy = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Label(job.host, systemImage: "desktopcomputer")
                if !job.project.isEmpty { Text(job.project).lineLimit(1).truncationMode(.middle).help(job.project) }
                Text(job.label)
                if !job.finished {
                    if job.approval == nil && job.question?.isEmpty != false {
                        Button("补充") { replying.toggle() }
                    }
                    Button("停止", role: .destructive) { send(.cancel) }
                }
            }
            .font(.callout).foregroundStyle(.secondary).controlSize(.small)
            if !job.finished {
                if let approval = job.approval {
                    approvalControls(approval)
                } else if let question = job.question, !question.isEmpty {
                    Text(question).textSelection(.enabled)
                    replyControls(.answer)
                } else if replying {
                    replyControls(.append)
                }
            }
        }
        .disabled(busy)
        .onChange(of: job.approval?.id) { token = "" }
    }

    private func approvalControls(_ approval: BotMessage.Job.Approval) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Label(approval.operation, systemImage: "shield").textSelection(.enabled)
            if let details = approval.details {
                Text(details.pretty).font(.callout.monospaced()).textSelection(.enabled)
            }
            let needsToken = store.feed.needsToken(job)
            if needsToken {
                SecureField("输入“" + job.host + "”的审批令牌", text: $token)
            }
            HStack {
                Button("拒绝") { send(.deny) }
                Button("批准") { send(.approve) }.buttonStyle(.borderedProminent)
            }.disabled(needsToken && token.isEmpty)
        }
        .padding(12).background(.quaternary, in: RoundedRectangle(cornerRadius: 12))
    }

    private func replyControls(_ action: BotAction) -> some View {
        HStack {
            TextField(action == .answer ? "回答此任务" : "给此任务补充说明", text: $text, axis: .vertical)
                .lineLimit(1...5).onSubmit { send(action) }
            Button("发送") { send(action) }.disabled(text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        }
    }

    private func send(_ action: BotAction) {
        guard !busy else { return }
        if action == .answer || action == .append, text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return }
        busy = true
        Task {
            defer { busy = false; token = "" }
            do {
                try await store.feed.act(on: job, action: action, api: store.api, text: text, token: token)
                text = ""
                replying = false
            } catch { store.report(error) }
        }
    }
}
