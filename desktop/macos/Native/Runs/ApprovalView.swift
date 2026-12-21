import SwiftUI

/// Takes over the composer while a run waits for approval: what will run, where, and why to be careful.
struct ApprovalRequestView: View {
    let store: WorkspaceStore
    let runs: RunsStore
    let run: RunView
    @State private var showArguments = false

    /// Only the call on the run being answered is shown; a cached copy could be the previous call.
    private var pending: PendingInvocation? { run.pendingInvocation }
    private var warnings: [String] { pending?.warnings ?? [] }
    private var operation: String { pending?.operation ?? "工具调用" }
    private var content: String? { pending?.proposedContent }
    private var arguments: JSONValue? { pending?.arguments }
    @State private var busy = false
    @Environment(\.colorScheme) private var colorScheme

    /// The directory a command runs in, when it is not the workspace root.
    private var workingDirectory: String? {
        guard let cwd = arguments?["cwd"], !cwd.trimmingCharacters(in: .whitespaces).isEmpty else { return nil }
        let workspace = runs.detail(run.id)?.workspace ?? store.workspace.path
        let resolved = URL(fileURLWithPath: cwd, relativeTo: URL(fileURLWithPath: workspace)).standardizedFileURL.path
        return resolved == URL(fileURLWithPath: workspace).standardizedFileURL.path ? nil : resolved
    }

    /// The helper explains its built-in approval rules in English; a policy's own reason is shown as written.
    static func localized(_ reason: String) -> String {
        let subjects = [
            ("dangerous command matches destructive/shell guard", "命令包含可能破坏文件或执行脚本的操作，需要你明确批准"),
            ("file modification requires approval", "修改文件需要你批准"),
            ("command execution requires approval", "执行命令需要你批准"),
            ("browser access requires origin approval", "访问该网站需要你批准"),
        ]
        if let match = subjects.first(where: { reason.hasPrefix($0.0) }) { return match.1 }
        let words = reason.split(separator: " ")
        if words.count >= 4, words[0] == "external", words[1] == "MCP", words[2] == "tool", reason.hasSuffix("requires approval") {
            return "外部 MCP 工具 \(words[3]) 需要你批准"
        }
        if words.count >= 4, words[0] == "tool", words[2] == "requires", words[3] == "approval" {
            return "工具 \(words[1]) 需要你批准"
        }
        return reason
    }

    var body: some View {
        RunsCard(tint: warnings.isEmpty ? .orange : .red) {
            HStack(spacing: 8) {
                Label(run.parentId == nil ? "需要你的批准" : "子任务需要你的批准", systemImage: "shield.lefthalf.filled")
                    .font(.callout.weight(.semibold)).foregroundStyle(NativeDesign.pendingLabel)
                if let tool = pending?.tool ?? pending?.name {
                    Text(tool).font(.system(.caption, design: .monospaced))
                        .padding(.horizontal, 6).padding(.vertical, 1).background(.quaternary, in: Capsule())
                }
                Spacer()
                Button("运行详情", systemImage: "list.bullet.rectangle") { runs.inspect(run.id) }
                    .labelStyle(.iconOnly).buttonStyle(.borderless).help("在工作台查看运行详情")
            }
            ForEach(warnings, id: \.self) { warning in
                Label(warning, systemImage: "exclamationmark.triangle.fill")
                    .font(.callout).foregroundStyle(.red).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(operation)
                .font(.system(.callout, design: .monospaced)).textSelection(.enabled).lineLimit(6)
                .truncationMode(.middle)
                .fixedSize(horizontal: false, vertical: true)
                .help(operation)
                .frame(maxWidth: .infinity, alignment: .leading).padding(8)
                .background(NativeDesign.subtleFill(colorScheme: colorScheme), in: RoundedRectangle(cornerRadius: 8))
            if let workingDirectory {
                LabeledContent("工作目录") { Text(workingDirectory).font(.system(.caption, design: .monospaced)).textSelection(.enabled) }
                    .font(.caption)
            }
            if let content {
                ScrollView {
                    Text(content).font(.system(.callout, design: .monospaced)).textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading).padding(8)
                }
                // Keep single-line writes compact while still giving larger diffs a stable review area.
                .frame(height: previewHeight(content))
                .background(NativeDesign.subtleFill(colorScheme: colorScheme), in: RoundedRectangle(cornerRadius: 8))
                .accessibilityLabel("将写入的内容")
            }
            if let reason = pending?.reason, !reason.isEmpty {
                Text(Self.localized(reason)).font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
            }
            if let arguments, arguments.isObject {
                DisclosureGroup("详情", isExpanded: $showArguments) {
                    ScrollView { CodeBlock(language: "json", text: arguments.pretty) }.frame(maxHeight: 220)
                }
                .font(.callout)
            }
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 10) {
                    confirmationHint.fixedSize()
                    Spacer()
                    decisionButtons
                }
                VStack(alignment: .leading, spacing: 8) {
                    confirmationHint
                    decisionButtons.frame(maxWidth: .infinity, alignment: .trailing)
                }
            }
            .disabled(busy)
        }
    }

    private var confirmationHint: some View {
        Text(warnings.isEmpty ? "此调用需要你确认。Return 批准，Esc 拒绝。" : "此调用有持续影响，请点按按钮确认。")
            .font(.caption).foregroundStyle(.secondary)
    }

    private var decisionButtons: some View {
        HStack(spacing: 10) {
            Button("拒绝") { decide(false) }.keyboardShortcut(.cancelAction)
            // A call with lasting effects must be approved deliberately, not with Return.
            if warnings.isEmpty {
                Button(busy ? "提交中…" : "批准并继续") { decide(true) }
                    .buttonStyle(.borderedProminent).keyboardShortcut(.defaultAction)
            } else {
                Button(busy ? "提交中…" : "批准并继续") { decide(true) }
            }
        }
    }

    private func previewHeight(_ content: String) -> CGFloat {
        let columns = 88.0
        let lines = content.components(separatedBy: "\n").reduce(0) { total, line in
            total + max(1, Int(ceil(Double(line.count) / columns)))
        }
        return min(180, max(36, CGFloat(lines) * 18 + 16))
    }

    private func decide(_ approve: Bool) {
        busy = true
        Task {
            await store.decide(run, approve: approve)
            busy = false
            await runs.refresh()
        }
    }
}
