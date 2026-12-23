import SwiftUI

/// Confirms a rewind (or a retry, which rewinds and resends) after showing what it removes.
struct RewindSheet: View {
    let runs: RunsStore
    let request: RewindRequest
    @Environment(\.dismiss) private var dismiss
    @State private var preview: RewindPreview?
    @State private var mode = "all"
    @State private var busy = false
    @State private var failure = ""

    private var retry: Bool { request.retry }
    private var hasCode: Bool { preview?.hasCodeChanges == true }
    private var restoresCode: Bool { hasCode && mode == "all" }
    private var files: [ChangedFile] { preview?.changedFiles ?? [] }

    private var summary: String {
        let turns = preview?.truncatedTurns ?? 1
        let scope = turns > 1 ? "将移除本轮及之后的 \(turns) 轮对话记录。" : "将移除本轮回复记录。"
        return scope + (retry ? "随后按当前模型与配置重新生成。" : "原消息会放回输入框，方便修改后重新发送。")
    }

    private var confirmLabel: String {
        if busy { return retry ? "正在重置并重试…" : "回滚中…" }
        if preview?.codeUnavailable == true { return retry ? "仅回滚对话并重试" : "仅回滚对话" }
        if retry { return restoresCode ? "还原代码并重试" : "确认重试" }
        return restoresCode ? "还原代码并回滚" : "确认回滚"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Label(retry ? "回滚并重试本轮？" : "回滚到此轮？", systemImage: retry ? "arrow.clockwise" : "arrow.uturn.backward")
                .font(.title3.weight(.semibold))
            Text(summary).font(.callout).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            if let preview {
                if let prompt = preview.prompt, !prompt.isEmpty {
                    GroupBox("目标消息") {
                        Text(prompt).font(.callout).lineLimit(4).textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
                if preview.codeUnavailable == true {
                    Label("暂时无法核对工作区快照。继续只会回滚对话，不会更改工作区文件。", systemImage: "exclamationmark.triangle")
                        .font(.callout).foregroundStyle(.secondary)
                }
                if hasCode {
                    Picker("回滚范围", selection: $mode) {
                        VStack(alignment: .leading) {
                            Text("回滚对话与代码变更")
                            Text("把工作区文件还原到本轮开始前的状态").font(.caption).foregroundStyle(.secondary)
                        }.tag("all")
                        VStack(alignment: .leading) {
                            Text("仅回滚对话记录")
                            Text("保留工作区里的当前文件状态，只重置对话上下文").font(.caption).foregroundStyle(.secondary)
                        }.tag("chat")
                    }
                    .pickerStyle(.radioGroup).labelsHidden()
                }
                if restoresCode, !files.isEmpty {
                    let total = preview.changedFilesTotal ?? files.count
                    GroupBox("变更文件（\(total)）") {
                        ScrollView {
                            VStack(alignment: .leading, spacing: 3) {
                                ForEach(files, id: \.self) { ChangedFileLabel(file: $0) }
                                if total > files.count {
                                    Text("其余 \(total - files.count) 个文件…").font(.caption).foregroundStyle(.secondary)
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        .frame(maxHeight: 150)
                    }
                }
            } else if failure.isEmpty {
                HStack(spacing: 8) { ProgressView().controlSize(.small); Text("正在读取回滚范围…").foregroundStyle(.secondary) }
            }
            if !failure.isEmpty {
                Label(failure, systemImage: "exclamationmark.triangle.fill").font(.callout).foregroundStyle(.red)
            }
            HStack {
                Spacer()
                Button("取消") { dismiss() }.keyboardShortcut(.cancelAction).disabled(busy)
                Button(confirmLabel, role: restoresCode ? .destructive : nil) { confirm() }
                    .keyboardShortcut(.defaultAction).disabled(busy || preview == nil)
            }
        }
        .padding(18)
        .frame(width: 480)
        .task {
            do {
                let loaded = try await runs.rewindPreview(request.run)
                preview = loaded
                mode = loaded.hasCodeChanges == true ? "all" : "chat"
            } catch { failure = error.localizedDescription }
        }
    }

    private func confirm() {
        busy = true
        failure = ""
        Task {
            defer { busy = false }
            do {
                try await runs.rewind(request, mode: hasCode ? mode : "chat")
                dismiss()
            } catch { failure = error.localizedDescription }
        }
    }
}

struct ChangedFileLabel: View {
    let file: ChangedFile

    var body: some View {
        let status = RunsFormat.fileStatus(file.status)
        HStack(spacing: 6) {
            Text(status.label).font(.caption2.weight(.semibold)).foregroundStyle(status.tint)
                .padding(.horizontal, 5).padding(.vertical, 1).background(status.tint.opacity(0.14), in: Capsule())
            Text(file.path).font(.system(.caption, design: .monospaced)).lineLimit(1).truncationMode(.middle).help(file.path)
        }
    }
}
