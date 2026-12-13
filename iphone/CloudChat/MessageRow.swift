import SwiftUI

struct MessageRow: View {
    let message: Message
    let chat: Chat
    @State private var preview: String?

    var body: some View {
        switch message.role {
        case "user":
            let input = UserInput(message.content)
            VStack(alignment: .leading, spacing: 6) {
                if !input.text.isEmpty {
                    Text(verbatim: input.text).font(.body).textSelection(.enabled)
                }
                ForEach(input.files.indices, id: \.self) { index in
                    let path = input.files[index]
                    Button {
                        preview = path
                    } label: {
                        Label(path.split(separator: "/").last.map(String.init) ?? path, systemImage: "doc")
                            .font(.subheadline.weight(.medium))
                            .multilineTextAlignment(.leading).frame(minHeight: 44)
                    }
                    .accessibilityHint("查看工作区文件")
                    .contextMenu {
                        Button("复制相对路径", systemImage: "doc.on.doc") { UIPasteboard.general.string = path }
                    }
                }
                if let images = input.images {
                    Label(images, systemImage: "photo").font(.subheadline).foregroundStyle(.secondary)
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 11)
            .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 22))
            .padding(.leading, 44)
            .frame(maxWidth: .infinity, alignment: .trailing)
            .sheet(isPresented: Binding(get: { preview != nil }, set: { if !$0 { preview = nil } })) {
                if let preview {
                    NavigationStack {
                        FilePreview(chat: chat, path: preview, icon: "doc") { self.preview = nil }
                            .toolbar {
                                ToolbarItem(placement: .cancellationAction) {
                                    Button("关闭") { self.preview = nil }
                                }
                            }
                    }
                }
            }
        case "assistant":
            VStack(alignment: .leading, spacing: 0) {
                Reply(text: message.content)
                if message.kind != "question" {
                    CopyControl(label: "复制回复", value: message.content)
                }
            }
        case "system" where message.kind == "approval_result":
            let tool = message.content.replacingOccurrences(of: "Approval requested for ", with: "", options: .anchored)
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Label(decision(message.status), systemImage: message.status == "approve" ? "checkmark.circle" : "xmark.circle")
                Text(verbatim: tool)
                if let date = try? Date(message.createdAt, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true)) {
                    Text(date, style: .time).font(.footnote)
                }
            }
            .font(.subheadline).foregroundStyle(.secondary)
            .accessibilityElement(children: .combine)
        default:
            if let status {
                Text(status)
                    .font(.subheadline)
                    .foregroundStyle(message.status == "failed" ? Color.red : Color.secondary)
                    .textSelection(.enabled)
            }
        }
    }

    private func decision(_ value: String) -> String {
        ["approve": "已批准", "deny": "已拒绝", "expired": "已过期", "cancelled": "已取消"][value] ?? value
    }

    private var status: String? {
        switch message.kind {
        case "approval_decision": return decision(message.content)
        case "approval_requested":
            let prefix = "Approval requested for "
            if message.content.hasPrefix(prefix) {
                return "请求批准 · " + message.content.dropFirst(prefix.count)
            }
            return message.content
        case "run_status" where message.status == "cancelled": return "已停止"
        case "run_status" where message.status == "failed": return "运行失败 · \(message.content)"
        default: return nil
        }
    }
}

private struct CopyControl: View {
    let label: String
    let value: String
    @State private var copied = false

    var body: some View {
        Button {
            UIPasteboard.general.string = value
            copied = true
        } label: {
            Image(systemName: copied ? "checkmark" : "doc.on.doc")
                .font(.subheadline.weight(.medium))
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                .frame(width: 44, height: 44).contentShape(Rectangle())
        }
        .foregroundStyle(.secondary)
        .accessibilityLabel(copied ? "已复制" : label)
        .sensoryFeedback(.success, trigger: copied) { _, next in next }
        .task(id: copied) {
            guard copied else { return }
            try? await Task.sleep(for: .seconds(1.5))
            copied = false
        }
    }
}

struct Reply: View {
    let text: String

    var body: some View {
        let parts = ReplyBlock.parse(text)
        VStack(alignment: .leading, spacing: 12) {
            ForEach(parts.indices, id: \.self) { index in
                switch parts[index] {
                case .text(let content):
                    Text(inline(content)).lineSpacing(5)
                case .heading(let level, let title):
                    Text(inline(title))
                        .font(level == 1 ? .title2 : level == 2 ? .title3 : .headline)
                        .fontWeight(.semibold).accessibilityAddTraits(.isHeader)
                case .listItem(let depth, let marker, let text):
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(marker).foregroundStyle(.secondary)
                        Text(inline(text)).lineSpacing(4)
                    }
                    .padding(.leading, CGFloat(min(depth, 4)) * 16)
                    .accessibilityElement(children: .combine)
                case .quote(let content):
                    Text(inline(content)).lineSpacing(4)
                        .foregroundStyle(.secondary)
                        .padding(.leading, 14)
                        .overlay(alignment: .leading) {
                            Capsule().fill(.quaternary).frame(width: 3)
                        }
                case .table(let rows):
                    ScrollView(.horizontal) {
                        Grid(alignment: .topLeading, horizontalSpacing: 20, verticalSpacing: 10) {
                            ForEach(rows.indices, id: \.self) { row in
                                GridRow {
                                    ForEach(rows[row].indices, id: \.self) { column in
                                        Text(inline(rows[row][column]))
                                            .fontWeight(row == 0 ? .semibold : .regular)
                                            .frame(maxWidth: 220, alignment: .leading)
                                    }
                                }
                                Divider().gridCellUnsizedAxes(.horizontal)
                            }
                        }
                        .font(.subheadline)
                    }
                case .code(let language, let code):
                    VStack(alignment: .leading, spacing: 8) {
                        HStack {
                            Text(language).font(.caption)
                            Spacer()
                            CopyControl(label: "复制代码", value: code)
                        }
                        .foregroundStyle(.secondary)
                        ScrollView(.horizontal) {
                            Text(verbatim: code).font(.system(.subheadline, design: .monospaced))
                        }
                    }
                    .padding([.horizontal, .bottom], 14)
                    .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 14))
                }
            }
        }
        .textSelection(.enabled)
    }

    private func inline(_ value: String) -> AttributedString {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        return (try? AttributedString(markdown: value, options: options)) ?? AttributedString(value)
    }
}

struct WaitingView: View {
    let run: Run
    let chat: Chat
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        switch run.waitReason {
        case "APPROVAL":
            if let action = run.pendingInvocation {
                VStack(alignment: .leading, spacing: 12) {
                    Label("请求批准 · \(action.tool)", systemImage: "hand.raised").font(.headline)
                    if let workspace = run.workspace {
                        Text(workspace).font(.footnote).foregroundStyle(.secondary)
                    }
                    Text(verbatim: action.details ?? action.argsSummary)
                        .font(.system(.footnote, design: .monospaced))
                        .textSelection(.enabled)
                    ForEach(action.warnings ?? [], id: \.self) { warning in
                        Label(warning, systemImage: "exclamationmark.triangle")
                            .font(.callout.weight(.medium))
                    }
                    let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(spacing: 12))
                                                            : AnyLayout(HStackLayout(spacing: 12))
                    layout {
                        Button("拒绝", role: .destructive) { decide("deny") }.buttonStyle(.bordered)
                        Button("批准并继续") { decide("approve") }.buttonStyle(.borderedProminent)
                    }
                    .controlSize(.large)
                    .disabled(chat.busy || !chat.ready)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(16)
                .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 20))
            } else {
                Text("请在云端查看完整的审批请求。")
            }
        case "USER":
            if let question = run.question, !chat.transcript.messages.contains(where: {
                $0.runId == run.id && $0.kind == "question" && $0.content == question
            }) {
                Reply(text: question)
            }
            let answers = run.answerChoices
            if answers.count > 1 {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(answers.indices, id: \.self) { index in
                        let option = answers[index]
                        Button {
                            chat.answer = option.value
                        } label: {
                            HStack {
                                Text(option.label).multilineTextAlignment(.leading)
                                Spacer()
                                if chat.answer == option.value { Image(systemName: "checkmark") }
                            }
                            .frame(minHeight: 30)
                        }
                    }
                }
                .buttonStyle(.bordered)
                .disabled(chat.busy || !chat.ready)
            }
        case "CHILD": Text("正在等待子任务…").foregroundStyle(.secondary)
        case "BUDGET": Text("已达到预算上限，请在云端调整预算。")
        default: Text("运行已暂停，请在云端查看详情。")
        }
    }

    private func decide(_ decision: String) {
        Task { await chat.respond(run, fields: ["decision": decision]) }
    }
}
