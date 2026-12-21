import SwiftUI

struct MessageRow: View {
    let message: Message
    let chat: Chat
    @State private var preview: String?
    @State private var rewinding: String?
    @Environment(\.dynamicTypeSize) private var typeSize

    private var childTask: Bool {
        chat.runs.contains { run in
            guard run.parentId != nil else { return false }
            if let id = message.runId { return run.id == id }
            return message.turnId != nil && message.turnId == run.turnId
        }
    }

    private var goalTurn: GoalTurn? {
        guard message.role == "user", message.kind == "input" else { return nil }
        if let id = message.runId { return chat.goalTurns[id] }
        return chat.runs.first { $0.parentId == nil && $0.turnId != nil && $0.turnId == message.turnId }
            .flatMap { chat.goalTurns[$0.id] }
    }

    var body: some View {
        if let goalTurn {
            Label(goalTurn.label, systemImage: "scope")
                .font(.footnote.weight(.medium)).foregroundStyle(.secondary)
                .padding(.horizontal, 12).frame(minHeight: 30)
                .background(Color.cloudSurface, in: Capsule())
                .frame(maxWidth: .infinity)
        } else {
            content
        }
    }

    @ViewBuilder private var content: some View {
        switch message.role {
        case "user":
            let input = UserInput(message.content)
            let delegated = childTask
            VStack(alignment: .leading, spacing: 6) {
                if delegated {
                    Label("子任务", systemImage: "arrow.triangle.branch")
                        .font(.footnote.weight(.medium)).foregroundStyle(.secondary)
                }
                if !input.text.isEmpty {
                    Text(verbatim: input.text).font(.body).lineSpacing(4).textSelection(.enabled)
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
            .background(delegated ? Color.cloudSurface : Color.cloudBlue.opacity(0.09), in: UnevenRoundedRectangle(
                topLeadingRadius: 22, bottomLeadingRadius: 22, bottomTrailingRadius: delegated ? 22 : 7, topTrailingRadius: 22
            ))
            .contentShape(.contextMenuPreview, RoundedRectangle(cornerRadius: 22))
            .contextMenu {
                if !input.text.isEmpty {
                    Button("复制", systemImage: "doc.on.doc") { UIPasteboard.general.string = input.text }
                }
                if !chat.bot, !delegated, message.kind == "input", chat.root == nil, let run = chat.runs.first(where: { run in
                    run.parentId == nil && (run.id == message.runId || (run.turnId != nil && run.turnId == message.turnId))
                }) {
                    Button("回滚到这里", systemImage: "arrow.uturn.backward") { rewinding = run.id }
                }
            }
            .sheet(isPresented: Binding(get: { rewinding != nil }, set: { if !$0 { rewinding = nil } })) {
                if let rewinding {
                    RewindSheet(chat: chat, run: rewinding) { self.rewinding = nil }
                }
            }
            .padding(delegated ? .trailing : .leading, typeSize.isAccessibilitySize ? 8 : 44)
            .frame(maxWidth: .infinity, alignment: delegated ? .leading : .trailing)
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
                if message.kind == "question" {
                    Label(childTask ? "子任务提问" : "需要你确认", systemImage: "bubble.left.and.text.bubble.right")
                        .font(.subheadline.weight(.semibold)).foregroundStyle(Color.cloudBlue)
                        .padding(.bottom, 10)
                } else if childTask {
                    Label("子任务回复", systemImage: "arrow.turn.down.right")
                        .font(.footnote.weight(.medium)).foregroundStyle(.secondary)
                        .padding(.bottom, 6)
                }
                let hideInlineChoices = message.kind == "question"
                    && chat.pending?.id == message.runId
                    && chat.pending?.waitReason == "USER"
                    && (chat.pending?.answerChoices.count ?? 0) > 1
                let rendered = hideInlineChoices ? Run.parseQuestion(message.content).prompt : message.content
                if !rendered.isEmpty {
                    Reply(text: rendered)
                }
                if !chat.bot, message.kind != "question" {
                    HStack(spacing: 0) {
                        CopyControl(label: "复制回复", value: message.content)
                        ShareLink(item: message.content) {
                            Image(systemName: "square.and.arrow.up")
                                .font(.subheadline.weight(.medium))
                                .frame(width: 44, height: 44).contentShape(Rectangle())
                        }
                        .accessibilityLabel("分享回复")
                        .foregroundStyle(.secondary)
                    }
                    .padding(.leading, -10)
                    .padding(.top, 4)
                }
            }
        case "system" where message.kind == "approval_result":
            let tool = message.content.replacingOccurrences(of: "Approval requested for ", with: "", options: .anchored)
            let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4))
                                                       : AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 6))
            layout {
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
                Label(status, systemImage: message.status == "failed" ? "exclamationmark.circle" : "info.circle")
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
        case "error": return message.content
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

struct CopyControl: View {
    let label: String
    let value: String
    @State private var copied = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        Button {
            UIPasteboard.general.string = value
            copied = true
        } label: {
            Image(systemName: copied ? "checkmark" : "doc.on.doc")
                .contentTransition(reduceMotion ? .identity : .symbolEffect(.replace))
                .font(.subheadline.weight(.medium))
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                .frame(width: 44, height: 44).contentShape(Rectangle())
        }
        .buttonStyle(CloudPress())
        .foregroundStyle(copied ? Color.cloudBlue : .secondary)
        .animation(reduceMotion ? nil : .snappy(duration: 0.2), value: copied)
        .accessibilityLabel(copied ? "已复制" : label)
        .sensoryFeedback(.success, trigger: copied) { _, next in next }
        .task(id: copied) {
            guard copied else { return }
            try? await Task.sleep(for: .seconds(1.5))
            copied = false
        }
    }
}

struct WrapControl: View {
    @Binding var wraps: Bool

    var body: some View {
        Button { wraps.toggle() } label: {
            Image(systemName: "text.justify.left")
                .font(.subheadline.weight(.medium))
                .foregroundStyle(wraps ? Color.cloudBlue : .secondary)
                .frame(width: 44, height: 44).contentShape(Rectangle())
        }
        .buttonStyle(CloudPress())
        .accessibilityLabel("自动换行")
        .accessibilityValue(wraps ? "已开启" : "已关闭")
        .accessibilityAddTraits(wraps ? .isSelected : [])
    }
}

private struct CodeBlock: View {
    let language: String
    let code: String
    @State private var wraps = true

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 0) {
                Text(language.isEmpty ? "代码" : language)
                    .font(.footnote.monospaced().weight(.medium))
                    .foregroundStyle(.secondary).lineLimit(2)
                Spacer()
                WrapControl(wraps: $wraps)
                CopyControl(label: "复制代码", value: code)
            }
            .padding(.leading, 16).padding(.trailing, 4)
            Divider()
            let source = Text(verbatim: code).font(.subheadline.monospaced()).lineSpacing(4)
            if wraps {
                source.fixedSize(horizontal: false, vertical: true).padding(16)
            } else {
                ScrollView(.horizontal) {
                    source.fixedSize().padding(16)
                }
            }
        }
        .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 16))
        .clipShape(RoundedRectangle(cornerRadius: 16))
    }
}

private struct TableScrollHint: ViewModifier {
    let contentWidth: CGFloat
    @State private var overflows = false

    func body(content: Content) -> some View {
        VStack(alignment: .trailing, spacing: 4) {
            content.onGeometryChange(for: Bool.self) { $0.size.width < contentWidth } action: { overflows = $0 }
            if overflows {
                Label("左右滑动查看", systemImage: "arrow.left.and.right")
                    .font(.caption2).foregroundStyle(.secondary)
            }
        }
    }
}

struct Reply: View {
    let text: String
    @ScaledMetric(relativeTo: .subheadline) private var tableUnit: CGFloat = 8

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
                        Text(marker).foregroundStyle(Color.cloudBlue).fontWeight(.medium)
                        Text(inline(text)).lineSpacing(4)
                    }
                    .padding(.leading, CGFloat(min(depth, 4)) * 16)
                    .accessibilityElement(children: .combine)
                case .quote(let content):
                    Text(inline(content)).lineSpacing(4)
                        .foregroundStyle(.secondary)
                        .padding(.leading, 14)
                        .overlay(alignment: .leading) {
                            Capsule().fill(Color.cloudBlue.opacity(0.55)).frame(width: 3)
                        }
                case .table(let rows):
                    let widths = tableWidths(rows)
                    let minimum = widths.reduce(0, +) + CGFloat(max(0, widths.count - 1)) * 16 + 28
                    ScrollView(.horizontal) {
                        VStack(alignment: .leading, spacing: 10) {
                            ForEach(rows.indices, id: \.self) { row in
                                if row > 0 { Divider() }
                                HStack(alignment: .top, spacing: 16) {
                                    ForEach(rows[row].indices, id: \.self) { column in
                                        Text(inline(rows[row][column]))
                                            .fontWeight(row == 0 ? .semibold : .regular)
                                            .multilineTextAlignment(.leading)
                                            .lineLimit(nil)
                                            .fixedSize(horizontal: false, vertical: true)
                                            .frame(minWidth: widths[column], maxWidth: column == widths.count - 1 ? .infinity : widths[column], alignment: .leading)
                                    }
                                }
                                .fixedSize(horizontal: false, vertical: true)
                            }
                        }
                        .font(.subheadline)
                        .padding(.horizontal, 14)
                        .padding(.vertical, 12)
                        .containerRelativeFrame(.horizontal) { width, _ in max(width, minimum) }
                    }
                    .scrollIndicatorsFlash(onAppear: true)
                    .background(Color.cloudSurface, in: RoundedRectangle(cornerRadius: 16))
                    .modifier(TableScrollHint(contentWidth: minimum))
                case .code(let language, let code):
                    CodeBlock(language: language, code: code)
                }
            }
        }
        .textSelection(.enabled)
        .tint(.cloudBlue)
    }

    // Give each row identical width proposals before measuring its tallest cell.
    private func tableWidths(_ rows: [[String]]) -> [CGFloat] {
        var widths = Array(repeating: tableUnit * 7, count: rows.map(\.count).max() ?? 0)
        for row in rows {
            for (index, cell) in row.enumerated() {
                let units = cell.prefix(24).reduce(0) { $0 + ($1.isASCII ? 1 : 2) }
                widths[index] = max(widths[index], tableUnit * CGFloat(min(24, units + 1)))
            }
        }
        return widths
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
                    Label("请求批准", systemImage: "hand.raised.fill").font(.headline)
                        .foregroundStyle(Color.cloudBlue)
                    ApprovalSummary(action: action, workspace: run.workspace)
                    let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(spacing: 12))
                                                            : AnyLayout(HStackLayout(spacing: 12))
                    layout {
                        Button(role: .destructive) { decide("deny") } label: {
                            Text("拒绝").frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.bordered)
                        Button { decide("approve") } label: {
                            Text("批准并继续").frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.primary)
                        .foregroundStyle(Color.cloudPaper)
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
            let answers = run.answerChoices
            if let question = run.question, !chat.transcript.messages.contains(where: {
                $0.runId == run.id && $0.kind == "question" && $0.content == question
            }) {
                let prompt = answers.count > 1 ? run.questionPrompt : question
                if !prompt.isEmpty {
                    Reply(text: prompt)
                }
            }
            if answers.count > 1 {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(answers.indices, id: \.self) { index in
                        let option = answers[index]
                        Button {
                            chat.answer = chat.answer == option.value ? "" : option.value
                        } label: {
                            HStack {
                                Text(option.label).multilineTextAlignment(.leading)
                                Spacer()
                                Image(systemName: chat.answer == option.value ? "checkmark.circle.fill" : "circle")
                                    .foregroundStyle(chat.answer == option.value ? Color.cloudBlue : .secondary)
                            }
                            .padding(.horizontal, 14)
                            .padding(.vertical, 8)
                            .frame(minHeight: 48)
                            .background(chat.answer == option.value ? Color.cloudBlue.opacity(0.1) : .cloudSurface,
                                        in: RoundedRectangle(cornerRadius: 15))
                            .contentShape(Rectangle())
                        }
                        .accessibilityAddTraits(chat.answer == option.value ? .isSelected : [])
                    }
                }
                .buttonStyle(CloudPress())
                .disabled(chat.busy || !chat.ready)
            }
        case "CHILD": Text("正在等待子任务…").foregroundStyle(.secondary)
        case "BUDGET": BudgetCard(run: run, chat: chat)
        default: Text("运行已暂停，请在云端查看详情。")
        }
    }

    private func decide(_ decision: String) {
        Task { await chat.respond(run, fields: ["decision": decision]) }
    }
}

struct ApprovalSummary: View {
    let action: Invocation
    let workspace: String?

    var body: some View {
        Text(verbatim: action.tool).font(.body.monospaced().weight(.medium))
        if let workspace {
            Label(workspace, systemImage: "folder").font(.footnote).foregroundStyle(.secondary)
                .textSelection(.enabled)
        }
        if let resources = action.resources, !resources.isEmpty {
            Text("涉及的资源").font(.footnote.weight(.medium)).foregroundStyle(.secondary)
            ForEach(resources.indices, id: \.self) { index in
                Text(verbatim: resources[index]).font(.footnote.monospaced()).textSelection(.enabled)
            }
        }
        ApprovalDetailsView(action: action)
        if let warnings = action.warnings {
            ForEach(warnings.indices, id: \.self) { index in
                Label(warnings[index], systemImage: "exclamationmark.triangle.fill")
                    .foregroundStyle(Color.primary, Color.orange)
                    .font(.callout.weight(.medium))
            }
        }
    }
}

private struct ApprovalDetailsView: View {
    let action: Invocation

    private var parsedObject: [String: Any]? {
        let raw = action.details ?? action.argsSummary
        guard let data = raw.data(using: .utf8),
              let json = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            return nil
        }
        return json
    }

    var body: some View {
        if let json = parsedObject {
            if let oldStr = json["old_string"] as? String, let newStr = json["new_string"] as? String {
                diffBox(removed: oldStr, added: newStr)
            } else if let content = json["content"] as? String, !content.isEmpty {
                codeBox(content)
            } else if let cmd = json["command"] as? String {
                let alreadyShown = action.resources?.contains(where: { $0.trimmingCharacters(in: .whitespacesAndNewlines) == cmd.trimmingCharacters(in: .whitespacesAndNewlines) }) == true
                if !alreadyShown {
                    codeBox(cmd)
                }
            } else {
                codeBox(action.details ?? action.argsSummary)
            }
        } else {
            let raw = action.details ?? action.argsSummary
            if !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                codeBox(raw)
            }
        }
    }

    private func diffBox(removed: String, added: String) -> some View {
        let oldLines = removed.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline).map(String.init)
        let newLines = added.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline).map(String.init)
        return ScrollView([.vertical, .horizontal]) {
            VStack(alignment: .leading, spacing: 2) {
                ForEach(oldLines.indices, id: \.self) { i in
                    Text(verbatim: "- " + oldLines[i])
                        .font(.system(.footnote, design: .monospaced))
                        .foregroundStyle(Color.red)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 1)
                        .background(Color.red.opacity(0.10))
                }
                ForEach(newLines.indices, id: \.self) { i in
                    Text(verbatim: "+ " + newLines[i])
                        .font(.system(.footnote, design: .monospaced))
                        .foregroundStyle(Color.green)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 1)
                        .background(Color.green.opacity(0.10))
                }
            }
            .padding(.vertical, 8)
            .textSelection(.enabled)
        }
        .frame(maxWidth: .infinity, maxHeight: 240, alignment: .leading)
        .background(Color.cloudPaper, in: RoundedRectangle(cornerRadius: 12))
    }

    private func codeBox(_ text: String) -> some View {
        ScrollView {
            Text(verbatim: text)
                .font(.system(.footnote, design: .monospaced))
                .lineSpacing(3)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(12)
                .textSelection(.enabled)
        }
        .frame(maxWidth: .infinity, maxHeight: 220, alignment: .leading)
        .background(Color.cloudPaper, in: RoundedRectangle(cornerRadius: 12))
    }
}
