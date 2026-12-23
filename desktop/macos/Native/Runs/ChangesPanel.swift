import AppKit
import SwiftUI

// Shared by the inspector summary and its Changes tab. Only dispatch-scoped
// review pairs are counted; the whole-session worktree diff is not equivalent.
@MainActor
@Observable
final class InspectorChangeReview {
    var list: RunChangeList?
    var error: String?
    private var generation = 0

    func load(_ api: APIClient, run: RunDetail) async {
        generation += 1
        let request = generation
        for attempt in 0..<3 {
            do {
                let result = try await api.changes(run.id)
                guard !Task.isCancelled, request == generation else { return }
                list = result
                error = nil
                guard attempt < 2, run.active || (result.fileCount == 0 && result.incomplete == true) else { return }
                try await Task.sleep(for: .milliseconds(700))
            } catch {
                guard !Task.isCancelled, request == generation else { return }
                self.error = error.localizedDescription
                return
            }
        }
    }
}

/// Files a run changed, per snapshot batch, with a unified diff and a guarded restore.
struct ChangesPanel: View {
    let store: WorkspaceStore
    let run: RunDetail
    let review: InspectorChangeReview
    @State private var failure = ""
    @State private var selected: ReviewedPath?
    @State private var patch: FilePatch?
    @State private var confirming = false
    @State private var confirmingHunks = false
    @State private var selectedHunks = Set<Int>()
    @State private var saving = false
    @State private var receipt = ""

    var body: some View {
        VStack(spacing: 0) {
            if let selected { diff(selected) } else { files }
        }
    }

    @ViewBuilder private var files: some View {
        if let list = review.list {
            let batches = list.batches.filter { !$0.files.isEmpty }
            List {
                if list.incomplete == true {
                    Label("部分快照不完整或与其他运行重叠。", systemImage: "exclamationmark.triangle").font(.callout).foregroundStyle(.orange)
                }
                if let error = review.error { Label(error, systemImage: "exclamationmark.triangle").foregroundStyle(.orange) }
                if !receipt.isEmpty { Label(receipt, systemImage: "checkmark.shield").font(.callout).foregroundStyle(.secondary).textSelection(.enabled) }
                if !failure.isEmpty { Label(failure, systemImage: "xmark.octagon").font(.callout).foregroundStyle(.red) }
                ForEach(batches) { batch in
                    Section("第 \(batch.number) 批 · \(batch.files.count) 个文件") {
                        ForEach(batch.files, id: \.self) { file in
                            Button {
                                open(ReviewedPath(before: batch.before, after: batch.after, path: file.path, status: file.status))
                            } label: {
                                HStack { ChangedFileLabel(file: file); Spacer(); Image(systemName: "chevron.right").foregroundStyle(.tertiary).imageScale(.small) }
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
            }
            .listStyle(.inset)
            .overlay {
                if batches.isEmpty && failure.isEmpty && review.error == nil && list.incomplete != true {
                    ContentUnavailableView("此轮未记录文件改动", systemImage: "doc.badge.ellipsis",
                                           description: Text("这里只显示本轮工具产生的更改；工作树会包含其他轮次和已有改动。"))
                }
            }
            .safeAreaInset(edge: .bottom) {
                HStack { Spacer(); Button("刷新", systemImage: "arrow.clockwise") { Task { await review.load(store.api, run: run) } }.controlSize(.small) }
                    .padding(8).background(.bar)
            }
        } else if let error = review.error {
            ContentUnavailableView {
                Label("无法读取文件更改", systemImage: "exclamationmark.triangle")
            } description: { Text(error) } actions: {
                Button("重试") { Task { await review.load(store.api, run: run) } }
            }
        } else {
            VStack(spacing: 8) { ProgressView(); Text("正在读取快照…").font(.callout).foregroundStyle(.secondary) }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private func diff(_ file: ReviewedPath) -> some View {
        VStack(spacing: 0) {
            HStack(spacing: 6) {
                Button("返回", systemImage: "chevron.left") { selected = nil; patch = nil }
                    .labelStyle(.iconOnly).buttonStyle(.borderless).keyboardShortcut(.cancelAction).help("返回文件列表（Esc）")
                ChangedFileLabel(file: ChangedFile(path: file.path, status: file.status))
                Spacer()
                Button("拷贝差异", systemImage: "doc.on.doc") { RunsFormat.copy(patch?.diff ?? "") }
                    .labelStyle(.iconOnly).buttonStyle(.borderless).disabled(patch == nil).help("拷贝差异")
                if file.status == "M", patch != nil, !selectedHunks.isEmpty {
                    Button(saving ? "正在还原…" : "还原 \(selectedHunks.count) 段") { confirmingHunks = true }
                        .controlSize(.small).disabled(saving)
                }
                Button(saving ? "正在还原…" : file.status == "M" ? "还原此文件" : Self.action(file.status)) { confirming = true }
                    .controlSize(.small).disabled(saving || patch == nil)
            }
            .padding(8)
            Divider()
            if let patch {
                if !failure.isEmpty {
                    Label(failure, systemImage: "xmark.octagon").font(.callout).foregroundStyle(.red).textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading).padding(8)
                }
                if patch.truncated == true {
                    Text("差异仅展示前 64 KiB；截断时不能分段还原").font(.caption).foregroundStyle(.secondary).padding(4)
                }
                let hunks = DiffHunk.parse(patch.diff)
                if !hunks.isEmpty {
                    HStack {
                        Text("+\(hunks.reduce(0) { $0 + $1.additions })").foregroundStyle(.green)
                        Text("−\(hunks.reduce(0) { $0 + $1.deletions })").foregroundStyle(.red)
                    }.font(.callout.monospacedDigit()).padding(4)
                }
                if file.status == "M", patch.truncated != true, !hunks.isEmpty {
                    HunkSelector(hunks: hunks, selected: $selectedHunks)
                }
                UnifiedDiffView(diff: patch.diff)
            } else if !failure.isEmpty {
                ContentUnavailableView("无法读取差异", systemImage: "exclamationmark.triangle", description: Text(failure))
            } else {
                VStack(spacing: 8) { ProgressView(); Text("正在读取差异…").font(.callout).foregroundStyle(.secondary) }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .confirmationDialog(Self.action(file.status) + "？", isPresented: $confirming) {
            Button(file.status == "A" ? "确认删除" : file.status == "D" ? "确认重新创建" : "确认还原", role: .destructive) {
                Task { await restore(file) }
            }
            Button("取消", role: .cancel) {}
        } message: {
            Text("保存安全快照，并\(Self.action(file.status)) \(file.path)" + (file.status == "A" ? "？" : " 至本次工具执行前的状态？"))
        }
        .confirmationDialog("还原选中更改段？", isPresented: $confirmingHunks) {
            Button("还原 \(selectedHunks.count) 段", role: .destructive) {
                Task { await restore(file, hunks: selectedHunks.sorted()) }
            }
            Button("取消", role: .cancel) {}
        } message: {
            Text("保存安全快照，只撤销选中的 \(selectedHunks.count) 个更改段；未选中的更改会保留。")
        }
    }

    static func action(_ status: String) -> String {
        status == "A" ? "删除新增文件" : status == "D" ? "重新创建文件" : "还原文件"
    }

    private func open(_ file: ReviewedPath) {
        selected = file
        patch = nil
        failure = ""
        selectedHunks = []
        Task {
            do {
                let loaded = try await store.api.diff(run.id, file)
                if selected == file { patch = loaded }
            } catch { if selected == file { failure = error.localizedDescription } }
        }
    }

    private func restore(_ file: ReviewedPath, hunks: [Int]? = nil) async {
        saving = true
        failure = ""
        defer { saving = false }
        do {
            let snapshot = try await store.api.restore(run.id, file, hunks: hunks)
            receipt = hunks == nil
                ? "已\(Self.action(file.status)) \(file.path)。安全快照 \(snapshot)"
                : "已还原 \(file.path) 的 \(hunks?.count ?? 0) 个更改段。安全快照 \(snapshot)"
            selected = nil
            patch = nil
            selectedHunks = []
            await review.load(store.api, run: run)
        } catch { failure = error.localizedDescription }
    }
}

struct DiffHunk: Hashable {
    let index: Int
    let header: String
    var additions = 0
    var deletions = 0

    static func parse(_ diff: String) -> [DiffHunk] {
        var result: [DiffHunk] = []
        var current: DiffHunk?
        func finish() {
            if let current { result.append(current) }
        }
        for line in diff.components(separatedBy: "\n") {
            if line.hasPrefix("@@ -") {
                finish()
                current = DiffHunk(index: result.count, header: line)
            } else if current != nil {
                if line.hasPrefix("+"), !line.hasPrefix("+++") { current?.additions += 1 }
                if line.hasPrefix("-"), !line.hasPrefix("---") { current?.deletions += 1 }
            }
        }
        finish()
        return result
    }

    var title: String {
        let context = header.components(separatedBy: "@@").dropFirst(2).joined(separator: "@@").trimmingCharacters(in: .whitespaces)
        return context.isEmpty ? "第 \(index + 1) 段" : "第 \(index + 1) 段 · " + context
    }
}

private struct HunkSelector: View {
    let hunks: [DiffHunk]
    @Binding var selected: Set<Int>

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 8) {
                Label("选择性还原更改段", systemImage: "checklist")
                    .font(.caption.weight(.medium))
                Spacer()
                Button("全选") { selected = Set(hunks.map(\.index)) }
                Button("清除") { selected = [] }
            }
            .buttonStyle(.borderless).controlSize(.small)
            ForEach(hunks, id: \.index) { hunk in
                Toggle(isOn: Binding(get: { selected.contains(hunk.index) }, set: { checked in
                    if checked { selected.insert(hunk.index) } else { selected.remove(hunk.index) }
                })) {
                    HStack(spacing: 6) {
                        Text(hunk.title).font(.caption).lineLimit(1)
                        Spacer()
                        Text("+\(hunk.additions)").font(.caption.monospacedDigit()).foregroundStyle(.green)
                        Text("-\(hunk.deletions)").font(.caption.monospacedDigit()).foregroundStyle(.red)
                    }
                }
                .toggleStyle(.checkbox).controlSize(.small)
            }
        }
        .padding(8)
        .background(Color.accentColor.opacity(0.06))
    }
}

/// A unified diff in a native text view: selectable, searchable (⌘F), coloured per line.
struct UnifiedDiffView: NSViewRepresentable {
    let diff: String

    func makeNSView(context: Context) -> NSScrollView {
        let scroll = NSTextView.scrollableTextView()
        scroll.hasHorizontalScroller = true
        scroll.drawsBackground = false
        guard let text = scroll.documentView as? NSTextView else { return scroll }
        text.isEditable = false
        text.isSelectable = true
        text.usesFindBar = true
        text.isIncrementalSearchingEnabled = true
        text.drawsBackground = false
        text.textContainerInset = NSSize(width: 6, height: 6)
        // Long lines scroll sideways instead of wrapping, as in a code editor.
        text.isHorizontallyResizable = true
        text.maxSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: CGFloat.greatestFiniteMagnitude)
        text.textContainer?.widthTracksTextView = false
        text.textContainer?.containerSize = NSSize(width: CGFloat.greatestFiniteMagnitude, height: CGFloat.greatestFiniteMagnitude)
        text.setAccessibilityLabel("文件差异")
        return scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        guard let text = scroll.documentView as? NSTextView, context.coordinator.shown != diff else { return }
        context.coordinator.shown = diff
        text.textStorage?.setAttributedString(Self.render(diff))
    }

    func makeCoordinator() -> Coordinator { Coordinator() }
    final class Coordinator { var shown: String? }

    static func render(_ diff: String) -> NSAttributedString {
        let font = NSFont.monospacedSystemFont(ofSize: NSFont.smallSystemFontSize, weight: .regular)
        let result = NSMutableAttributedString()
        var old = 0, new = 0
        // Inside a hunk "---" and "+++" are changed lines (a Markdown rule, say), not file headers.
        var inHunk = false
        for line in diff.components(separatedBy: "\n") {
            var color = NSColor.labelColor
            var background: NSColor?
            var gutter = "          "
            if line.hasPrefix("diff --git ") { inHunk = false }
            if !inHunk && ["diff --git ", "index ", "--- ", "+++ ", "new file mode ", "deleted file mode "].contains(where: line.hasPrefix) {
                continue
            }
            if line.hasPrefix("@@") {
                color = .systemPurple
                inHunk = true
                // "@@ -12,5 +14,6 @@" starts the next hunk's numbering.
                let parts = line.split(separator: " ")
                if parts.count > 2 {
                    old = Int(parts[1].dropFirst().split(separator: ",").first ?? "") ?? 0
                    new = Int(parts[2].dropFirst().split(separator: ",").first ?? "") ?? 0
                }
            } else if line.hasPrefix("diff ") || !inHunk {
                color = .secondaryLabelColor
                inHunk = false
            } else if line.hasPrefix("+") {
                color = .systemGreen
                background = NSColor.systemGreen.withAlphaComponent(0.12)
                gutter = String(format: "     %4d ", new)
                new += 1
            } else if line.hasPrefix("-") {
                color = .systemRed
                background = NSColor.systemRed.withAlphaComponent(0.12)
                gutter = String(format: "%4d      ", old)
                old += 1
            } else if line.hasPrefix(" ") {
                gutter = String(format: "%4d %4d ", old, new)
                old += 1
                new += 1
            }
            result.append(NSAttributedString(string: gutter, attributes: [.font: font, .foregroundColor: NSColor.tertiaryLabelColor]))
            var attributes: [NSAttributedString.Key: Any] = [.font: font, .foregroundColor: color]
            if let background { attributes[.backgroundColor] = background }
            result.append(NSAttributedString(string: line + "\n", attributes: attributes))
        }
        return result
    }
}
