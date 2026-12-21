import QuickLook
import SwiftUI

struct BotPostRow: View {
    let post: BotPost
    let chat: Chat
    private struct Prompt: Identifiable {
        let job: BotPost.Job
        let action: JobAction
        var id: String { job.id + action.rawValue }
    }
    @State private var selected: Prompt?

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let parent = post.replyTo, !parent.isEmpty,
               let original = chat.feed.first(where: { $0.task?.id == parent || $0.id == parent }) {
                Label(original.text.isEmpty ? (original.task?.project ?? "任务") : original.text,
                      systemImage: "arrowshape.turn.up.left")
                    .font(.footnote).foregroundStyle(.secondary).lineLimit(2)
            }
            if !post.text.isEmpty { Reply(text: post.text) }
            if let file = post.file {
                BotFileButton(chat: chat, post: post, file: file)
            }
            if let task = post.task {
                job(task)
                    .sheet(item: $selected) { prompt in
                        JobSheet(chat: chat, job: prompt.job, action: prompt.action)
                    }
            }
        }
    }

    private func job(_ task: BotPost.Job) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Label([task.host, task.project, task.label].filter { !$0.isEmpty }.joined(separator: " · "),
                  systemImage: task.finished ? "circle.fill" : "clock")
                .font(.footnote).foregroundStyle(.secondary)
            if !task.finished {
                if let approval = task.approval {
                    Text(approval.operation).font(.subheadline.weight(.medium))
                    Text(approval.details).font(.footnote.monospaced()).lineLimit(5).textSelection(.enabled)
                    HStack {
                        jobButton(.approve)
                        jobButton(.deny)
                    }
                }
                if let question = task.question, !question.isEmpty {
                    Text(question).textSelection(.enabled)
                    jobButton(.answer)
                }
                HStack {
                    jobButton(.append)
                    jobButton(.cancel)
                }
            }
        }
    }

    private func jobButton(_ action: JobAction) -> some View {
        Button(action.title) {
            if let job = post.task { selected = Prompt(job: job, action: action) }
        }
            .font(.subheadline.weight(.medium))
            .frame(minHeight: 44)
            .buttonStyle(.bordered)
    }
}

private struct BotFileButton: View {
    let chat: Chat
    let post: BotPost
    let file: BotPost.File
    @State private var preview: URL?
    @State private var action = SettingsAction()

    private var label: String {
        switch file.state {
        case "ready": "查看"
        case "transferring": "传输中"
        case "failed": "重试"
        default: "获取"
        }
    }

    var body: some View {
        Button {
            action.run {
                if file.state == "ready" {
                    preview = try await chat.api.download(post)
                } else {
                    _ = try await chat.api.write("POST", "bot/files/\(CloudAPI.component(post.id))", body: [String: String]())
                    chat.refreshFeed()
                }
            }
        } label: {
            HStack(spacing: 12) {
                Image(systemName: "doc").font(.title2)
                VStack(alignment: .leading, spacing: 3) {
                    Text(file.name).lineLimit(2).truncationMode(.middle)
                    Text(ByteCountFormatter.string(fromByteCount: file.size, countStyle: .file))
                        .font(.caption).foregroundStyle(.secondary)
                }
                Spacer(minLength: 6)
                Text(label).font(.subheadline.weight(.medium)).foregroundStyle(Color.cloudBlue)
            }
            .multilineTextAlignment(.leading)
            .padding(14)
            .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 18))
        }
        .disabled(file.state == "transferring")
        .settingsAction(action)
        .quickLookPreview($preview)
        .onChange(of: preview) { before, after in
            if let before, after == nil { try? FileManager.default.removeItem(at: before.deletingLastPathComponent()) }
        }
    }
}

private struct JobSheet: View {
    let chat: Chat
    let job: BotPost.Job
    let action: JobAction
    @Environment(HostLibrary.self) private var library
    @Environment(\.dismiss) private var dismiss
    @State private var operation = SettingsAction()
    @State private var text = ""
    @State private var token = ""

    private var remoteApproval: Bool { action.needsApproval && job.hostId != "local" }
    private var needsText: Bool { action == .answer || action == .append }
    private var source: Host? { library.list.hosts.first { $0.connection == chat.api.connection } }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    LabeledContent("执行主机", value: job.host)
                    LabeledContent("项目", value: job.project)
                    if action.needsApproval, let approval = job.approval {
                        Text(approval.operation).fontWeight(.medium)
                        Text(approval.details).font(.footnote.monospaced()).textSelection(.enabled)
                    }
                    if action == .answer, let question = job.question { Text(question) }
                }
                if needsText {
                    TextField(action.title, text: $text, axis: .vertical).lineLimit(3...10)
                }
                if remoteApproval {
                    Section {
                        SecureField("审批令牌", text: $token).textContentType(.oneTimeCode)
                    } footer: {
                        Text("使用执行主机的 approve 令牌。通过 \(chat.api.connection.endpoint.absoluteString) 提交，验证成功后保存在本机钥匙串。")
                    }
                }
            }
            .navigationTitle(action.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("返回") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(action.title, role: action == .cancel || action == .deny ? .destructive : nil) { send() }
                        .disabled((remoteApproval && token.isEmpty) ||
                                  (needsText && text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty))
                }
            }
            .settingsAction(operation)
            .onAppear {
                if remoteApproval, let source { token = source.approvalTokens?[job.hostId] ?? "" }
            }
        }
    }

    private func send() {
        operation.run {
            guard let source, !job.hostId.isEmpty else {
                throw CloudError("任务已更新，请刷新后重试。")
            }
            if remoteApproval {
                guard !library.list.hosts.contains(where: { $0.connection.token == token }),
                      let config = await library.refresh(source.id), config.id == source.serviceID, config.enabled else {
                    throw CloudError("请检查审批令牌和助手连接。")
                }
            }
            guard chat.feed.contains(where: { $0.task == job }) else {
                throw CloudError("任务已更新，请刷新后重试。")
            }
            let request = try chat.api.taskRequest(job, action: action, text: text, approvalToken: token)
            defer { chat.refreshFeed() }
            if remoteApproval {
                try await chat.api.sendPrivate(request)
                // The decision has already been submitted. A locked keychain
                // should prompt for the credential again on the next request.
                try? library.rememberApproval(token, source: source.id, target: job.hostId)
                token = ""
            } else {
                try await chat.api.send(request)
            }
            dismiss()
        }
    }
}
