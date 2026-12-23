import AppKit
import SwiftUI

@MainActor
@Observable
final class WorktreeModel {
    let api: APIClient
    let session: String
    var status: SessionWorktreeStatus?
    var diff: WorktreeDiff?
    var error: String?
    private var refreshID = 0
    private var refreshing = false
    private var applying = false
    var busy: Bool { refreshing || applying }

    init(api: APIClient, session: String) {
        self.api = api
        self.session = session
    }

    var isolated: Bool { status?.mode == "isolated" }
    var disabled: Bool { busy || status?.active == true || status?.closed == true }

    func reload(keepingError: Bool = false) async {
        guard !applying else { return }
        refreshID += 1
        let request = refreshID
        refreshing = true
        defer { if refreshID == request { refreshing = false } }
        do {
            let next = try await api.worktree(session)
            guard request == refreshID, !Task.isCancelled else { return }
            status = next
            if !keepingError { error = nil }
            if next.mode == "isolated", !next.closed, next.active != true {
                let update = try await api.worktreeDiff(session)
                guard request == refreshID, !Task.isCancelled else { return }
                diff = update
            } else { diff = nil }
        } catch {
            if request == refreshID, !Task.isCancelled { self.error = panelMessage(error) }
        }
    }

    func apply(_ action: String) async {
        guard !busy else { return }
        applying = true
        var failed = false
        do {
            status = try await api.changeWorktree(session, action: action)
            error = nil
        } catch {
            self.error = panelMessage(error)
            failed = true
        }
        applying = false
        // The refresh must not wipe the reason the merge or discard was refused.
        await reload(keepingError: failed)
    }
}

struct WorktreePanel: View {
    let api: APIClient
    let session: String?
    let run: RunDetail?

    var body: some View {
        if let session {
            WorktreeSessionView(model: WorktreeModel(api: api, session: session), run: run?.sessionId == session ? run : nil)
        } else {
            ContentUnavailableView("在新对话中启用隔离工作树", systemImage: "arrow.triangle.branch", description: Text("在新对话中勾选“新建隔离工作树”，发送后即可审阅更改。"))
        }
    }
}

private struct WorktreeSessionView: View {
    @State var model: WorktreeModel
    let run: RunDetail?
    @State private var confirming: String?
    @State private var showingFiles = false

    private static let states = ["ready": "可继续使用", "retained": "已保留", "merged": "已合并", "discarded": "已丢弃"]

    var body: some View {
        VStack(spacing: 0) {
            if model.isolated {
                HStack(spacing: 8) {
                    Text("隔离工作树").font(.callout.weight(.medium)).lineLimit(1)
                    if model.busy { ProgressView().controlSize(.small) }
                    Spacer()
                    Button("刷新", systemImage: "arrow.clockwise") { Task { await model.reload() } }
                        .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle())
                        .keyboardShortcut("r", modifiers: .command).disabled(model.busy).help("刷新状态与差异（⌘R）")
                    Button("保留") { Task { await model.apply("retain") } }
                        .controlSize(.small).disabled(model.disabled || model.status?.state == "retained").help("保留工作树，稍后再决定")
                    Button("合并") { confirming = "merge" }
                        .controlSize(.small).disabled(model.disabled).help("合并到当前分支")
                    Button("丢弃", role: .destructive) { confirming = "discard" }
                        .controlSize(.small).disabled(model.busy || model.status?.active == true || (model.status?.closed == true && model.status?.cleanupPending != true))
                        .help(model.status?.cleanupPending == true ? "清理剩余工作树" : "丢弃工作树")
                }
                .buttonStyle(.bordered).labelStyle(.titleOnly)
                .padding(.horizontal, 10).padding(.vertical, 7)
                .background(.bar)
                Divider()
            }
            if let error = model.error { PanelError(message: error) { Task { await model.reload() } } }
            if let status = model.status, model.isolated {
                ScrollView {
                    VStack(alignment: .leading, spacing: 0) {
                        summary(status)
                        Divider()
                        changes
                    }
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                }
                .defaultScrollAnchor(.topLeading)
            } else if model.status != nil {
                ContentUnavailableView("直接使用工作区", systemImage: "folder", description: Text("此对话直接写入当前工作区。如需隔离，请新建对话并勾选“新建隔离工作树”。"))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .contextMenu {
                        Button("刷新") { Task { await model.reload() } }.disabled(model.busy)
                    }
                    .background {
                        Button("刷新") { Task { await model.reload() } }
                            .keyboardShortcut("r").disabled(model.busy).hidden()
                    }
            } else if model.error == nil {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                Spacer()
            }
        }
        .task(id: (run?.id ?? "") + ":" + (run?.status ?? "")) {
            await model.reload()
            // The run event can precede checkout unlock. Keep polling only
            // the lock while held; never repeatedly compute the working diff.
            while !Task.isCancelled, model.status?.active == true {
                try? await Task.sleep(for: .seconds(2))
                guard !Task.isCancelled else { return }
                await model.reload()
            }
        }
        .confirmationDialog(confirming == "merge" ? "合并此工作树？" : "丢弃此工作树？",
                            isPresented: Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }), presenting: confirming) { action in
            Button(action == "merge" ? "确认合并" : "确认丢弃", role: action == "merge" ? nil : .destructive) { Task { await model.apply(action) } }
        } message: { action in
            Text(action == "merge" ? "合并需要可用的测试命令。将提交工作树更改并运行项目测试，通过后合并并移除工作树。" : "将删除此工作树及其分支，未合并的更改会丢失。")
        }
    }

    private func summary(_ status: SessionWorktreeStatus) -> some View {
        Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 12, verticalSpacing: 6) {
            GridRow {
                Text("状态").foregroundStyle(.secondary)
                Text(status.active == true
                     ? (run?.active == true ? "当前对话正在使用" : "工作树正在使用")
                     : Self.states[status.state ?? ""] ?? "未知")
            }
            GridRow {
                Text("分支").foregroundStyle(.secondary)
                Text(status.branch ?? "—").font(.body.monospaced()).lineLimit(1).truncationMode(.middle)
                    .textSelection(.enabled).help(status.branch ?? "")
            }
            GridRow {
                Text("基线提交").foregroundStyle(.secondary)
                Text(String((status.baseSha ?? "—").prefix(12))).font(.body.monospaced()).textSelection(.enabled).help(status.baseSha ?? "")
            }
            GridRow {
                Text("位置").foregroundStyle(.secondary)
                HStack(spacing: 6) {
                    Text(status.worktreePath ?? "—").lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                    if model.api.local, let path = status.worktreePath, !status.closed {
                        Button("在访达中显示", systemImage: "arrow.up.forward.app") {
                            NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path, isDirectory: true)])
                        }
                        .labelStyle(.iconOnly).buttonStyle(.borderless).help("在访达中显示")
                    }
                }
            }
            GridRow {
                Text("测试").foregroundStyle(.secondary)
                Text(status.testResult.flatMap { $0.isEmpty ? nil : $0 } ?? "暂无结果").lineLimit(4).textSelection(.enabled)
            }
            if status.closed {
                GridRow { Text(""); Text("此工作树已结束。请新建对话继续。").foregroundStyle(.secondary) }
            }
        }
        .font(.callout)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
    }

    @ViewBuilder
    private var changes: some View {
        if let diff = model.diff {
            let files = diff.files ?? []
            if !files.isEmpty {
                DisclosureGroup("更改的文件（\(files.count)）", isExpanded: $showingFiles) {
                    ForEach(files, id: \.self) { path in
                        Label(path, systemImage: "doc.text").lineLimit(1).truncationMode(.head).help(path)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                .font(.callout).padding(12)
                Divider()
            }
            if let error = diff.error, !error.isEmpty {
                Text(error).foregroundStyle(.red).textSelection(.enabled).padding(12)
            } else {
                ScrollView(.horizontal) {
                    DiffText(diff: diff.diff ?? "").padding(12)
                }
                .scrollIndicators(.visible).defaultScrollAnchor(.topLeading)
                .background(Color(nsColor: .textBackgroundColor))
            }
            if diff.truncated == true {
                Text("仅显示前 64 KiB。").font(.caption).foregroundStyle(.secondary).padding(12)
            }
        } else if model.status?.active == true {
            Label("操作结束后自动显示最新差异", systemImage: "clock")
                .font(.callout).foregroundStyle(.secondary).padding(12)
        } else if model.status?.closed == true {
            ContentUnavailableView("工作树已结束", systemImage: "checkmark.circle", description: Text("没有可审阅的差异。"))
        } else {
            ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}

/// A unified diff with added and removed lines tinted.
private struct DiffText: View {
    let diff: String

    var body: some View {
        if diff.isEmpty {
            Text("与基线一致").foregroundStyle(.secondary)
        } else {
            Text(Self.attributed(diff)).font(.system(.callout, design: .monospaced)).textSelection(.enabled)
                .fixedSize(horizontal: true, vertical: true)
        }
    }

    private static func attributed(_ diff: String) -> AttributedString {
        var result = AttributedString()
        for line in diff.split(separator: "\n", omittingEmptySubsequences: false) {
            var part = AttributedString(line + "\n")
            if line.hasPrefix("+++") || line.hasPrefix("---") || line.hasPrefix("diff ") || line.hasPrefix("index ") {
                part.foregroundColor = .secondary
            } else if line.hasPrefix("@@") {
                part.foregroundColor = Color(nsColor: .systemPurple)
            } else if line.hasPrefix("+") {
                part.foregroundColor = Color(nsColor: .systemGreen)
                part.backgroundColor = Color(nsColor: .systemGreen).opacity(0.12)
            } else if line.hasPrefix("-") {
                part.foregroundColor = Color(nsColor: .systemRed)
                part.backgroundColor = Color(nsColor: .systemRed).opacity(0.12)
            }
            result += part
        }
        return result
    }
}
