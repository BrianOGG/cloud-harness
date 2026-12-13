import SwiftUI

struct MessageRow: View {
    let message: Message

    var body: some View {
        switch message.role {
        case "user":
            Text(verbatim: message.content)
                .textSelection(.enabled)
                .padding(.horizontal, 16)
                .padding(.vertical, 11)
                .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 22))
                .padding(.leading, 44)
                .frame(maxWidth: .infinity, alignment: .trailing)
        case "assistant":
            Reply(text: message.content)
                .contextMenu {
                    Button("复制", systemImage: "doc.on.doc") {
                        UIPasteboard.general.string = message.content
                    }
                }
        default:
            if let status {
                Text(status)
                    .font(.subheadline)
                    .foregroundStyle(message.status == "failed" ? Color.red : Color.secondary)
                    .textSelection(.enabled)
            }
        }
    }

    private var status: String? {
        switch message.kind {
        case "approval_decision": return message.content == "approve" ? "已批准" : "已拒绝"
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

struct Reply: View {
    let text: String

    var body: some View {
        let parts = ReplyBlock.parse(text)
        VStack(alignment: .leading, spacing: 12) {
            ForEach(parts.indices, id: \.self) { index in
                switch parts[index] {
                case .text(let content):
                    Text(inline(content)).lineSpacing(5)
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
                            Button("复制代码", systemImage: "doc.on.doc") { UIPasteboard.general.string = code }
                                .labelStyle(.iconOnly)
                                .frame(width: 44, height: 44)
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
                    HStack(spacing: 12) {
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
        case "CHILD": Text("正在等待子任务…").foregroundStyle(.secondary)
        case "BUDGET": Text("已达到预算上限，请在云端调整预算。")
        default: Text("运行已暂停，请在云端查看详情。")
        }
    }

    private func decide(_ decision: String) {
        Task { await chat.respond(run, fields: ["decision": decision]) }
    }
}
