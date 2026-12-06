import AppKit
import SwiftUI

/// Files a run changed, per snapshot batch, with a unified diff and a guarded restore.
struct ChangesPanel: View {
    let store: WorkspaceStore
    let run: RunDetail
    @State private var list: RunChangeList?
    @State private var failure = ""
    @State private var selected: ReviewedPath?
    @State private var patch: FilePatch?
    @State private var confirming = false
    @State private var saving = false
    @State private var receipt = ""

    var body: some View {
        VStack(spacing: 0) {
            if let selected { diff(selected) } else { files }
        }
        .task(id: run.status) { await load() }
    }

    @ViewBuilder private var files: some View {
        if let list {
            let batches = list.batches.filter { !$0.files.isEmpty }
            List {
                if list.incomplete == true {
                    Label("部分快照不完整或与其他运行重叠。", systemImage: "exclamationmark.triangle").font(.callout).foregroundStyle(.orange)
                }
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
                if batches.isEmpty && failure.isEmpty {
                    ContentUnavailableView("暂无可审查的文件更改", systemImage: "doc.badge.ellipsis")
                }
            }
            .safeAreaInset(edge: .bottom) {
                HStack { Spacer(); Button("刷新", systemImage: "arrow.clockwise") { Task { await load() } }.controlSize(.small) }
                    .padding(8).background(.bar)
            }
        } else if !failure.isEmpty {
            ContentUnavailableView("无法读取文件更改", systemImage: "exclamationmark.triangle", description: Text(failure))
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
                    Text("差异仅展示前 64 KiB").font(.caption).foregroundStyle(.secondary).padding(4)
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
    }

    static func action(_ status: String) -> String {
        status == "A" ? "删除新增文件" : status == "D" ? "重新创建文件" : "还原文件"
    }

    private func load() async {
        do { list = try await store.api.changes(run.id); failure = "" } catch { failure = error.localizedDescription }
    }

    private func open(_ file: ReviewedPath) {
        selected = file
        patch = nil
        failure = ""
        Task {
            do {
                let loaded = try await store.api.diff(run.id, file)
                if selected == file { patch = loaded }
            } catch { if selected == file { failure = error.localizedDescription } }
        }
    }

    private func restore(_ file: ReviewedPath) async {
        saving = true
        failure = ""
        defer { saving = false }
        do {
            let snapshot = try await store.api.restore(run.id, file)
            receipt = "已\(Self.action(file.status)) \(file.path)。安全快照 \(snapshot)"
            selected = nil
            patch = nil
            await load()
        } catch { failure = error.localizedDescription }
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
