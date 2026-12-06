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

    /// The directory a command runs in, when it is not the workspace root.
    private var workingDirectory: String? {
        guard let cwd = arguments?["cwd"], !cwd.trimmingCharacters(in: .whitespaces).isEmpty else { return nil }
        let workspace = runs.detail(run.id)?.workspace ?? store.workspace.path
        let resolved = URL(fileURLWithPath: cwd, relativeTo: URL(fileURLWithPath: workspace)).standardizedFileURL.path
        return resolved == URL(fileURLWithPath: workspace).standardizedFileURL.path ? nil : resolved
    }

    var body: some View {
        RunsCard(tint: warnings.isEmpty ? .orange : .red) {
            HStack(spacing: 8) {
                Label(run.parentId == nil ? "需要你的批准" : "子任务需要你的批准", systemImage: "shield.lefthalf.filled")
                    .font(.callout.weight(.semibold)).foregroundStyle(.orange)
                if let tool = pending?.tool ?? pending?.name {
                    Text(tool).font(.system(.caption, design: .monospaced))
                        .padding(.horizontal, 6).padding(.vertical, 1).background(.quaternary, in: Capsule())
                }
                Spacer()
                Button("运行详情", systemImage: "sidebar.trailing") { runs.inspect(run.id) }
                    .labelStyle(.iconOnly).buttonStyle(.borderless).help("在检查器中查看这次运行")
            }
            ForEach(warnings, id: \.self) { warning in
                Label(warning, systemImage: "exclamationmark.triangle.fill")
                    .font(.callout).foregroundStyle(.red).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Text(operation)
                .font(.system(.callout, design: .monospaced)).textSelection(.enabled).lineLimit(6)
                .frame(maxWidth: .infinity, alignment: .leading).padding(8)
                .background(Color(nsColor: .controlBackgroundColor), in: RoundedRectangle(cornerRadius: 8))
            if let workingDirectory {
                LabeledContent("工作目录") { Text(workingDirectory).font(.system(.caption, design: .monospaced)).textSelection(.enabled) }
                    .font(.caption)
            }
            if let content {
                ScrollView {
                    Text(content).font(.system(.callout, design: .monospaced)).textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading).padding(8)
                }
                // A scroll view gives up all its height in a short window, which would hide what is being approved.
                .frame(minHeight: 64, maxHeight: 180)
                .background(Color(nsColor: .controlBackgroundColor), in: RoundedRectangle(cornerRadius: 8))
                .accessibilityLabel("将写入的内容")
            }
            if let reason = pending?.reason, !reason.isEmpty {
                Text(reason).font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
            }
            if let arguments, arguments.isObject {
                DisclosureGroup("详情", isExpanded: $showArguments) {
                    ScrollView { CodeBlock(language: "json", text: arguments.pretty) }.frame(maxHeight: 220)
                }
                .font(.callout)
            }
            HStack(spacing: 10) {
                Text(warnings.isEmpty ? "此调用需要你确认。Return 批准，Esc 拒绝。" : "此调用有持续影响，请点按按钮确认。")
                    .font(.caption).foregroundStyle(.secondary)
                Spacer()
                Button("拒绝") { decide(false) }.keyboardShortcut(.cancelAction)
                // A call with lasting effects must be approved deliberately, not with Return.
                if warnings.isEmpty {
                    Button(busy ? "提交中…" : "批准并继续") { decide(true) }
                        .buttonStyle(.borderedProminent).keyboardShortcut(.defaultAction)
                } else {
                    Button(busy ? "提交中…" : "批准并继续") { decide(true) }
                }
            }
            .disabled(busy)
        }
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
