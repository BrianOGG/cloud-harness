import SwiftUI

struct RunChanges: View {
    private struct Report: Decodable {
        struct Batch: Decodable {
            struct Change: Decodable { let path, status: String }
            let number: Int
            let before, after: String
            let files: [Change]
        }
        let incomplete: Bool
        let batches: [Batch]
    }

    private struct Patch: Decodable {
        let diff: String
        let truncated: Bool
    }

    let api: CloudAPI
    let run: Run
    private var endpoint: String { "runs/\(run.id)/changes" }

    var body: some View {
        CloudPage {
            try await api.get(endpoint) as Report
        } content: { report in
            List {
                if report.incomplete {
                    Label("部分快照不完整或与其他任务重叠。", systemImage: "exclamationmark.triangle")
                        .font(.footnote)
                }
                if report.batches.allSatisfy({ $0.files.isEmpty }) {
                    ContentUnavailableView("暂无文件变更", systemImage: "doc.text.magnifyingglass")
                }
                ForEach(report.batches.filter { !$0.files.isEmpty }, id: \.after) { batch in
                    Section("第 \(batch.number) 批") {
                        ForEach(batch.files, id: \.path) { file in
                            NavigationLink {
                                diff(batch, file.path)
                            } label: {
                                HStack {
                                    let labels = ["A": "新增", "M": "修改", "D": "删除", "T": "类型"]
                                    Text(labels[file.status] ?? file.status)
                                        .font(.caption.bold()).foregroundStyle(.secondary)
                                    Text(file.path).font(.subheadline.monospaced())
                                }
                            }
                        }
                    }
                }
            }
        }
        .navigationTitle("文件变更")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func diff(_ batch: Report.Batch, _ path: String) -> some View {
        CloudPage {
            try await api.get(endpoint + "/diff", query: [
                .init(name: "before", value: batch.before), .init(name: "after", value: batch.after),
                .init(name: "path", value: path)
            ]) as Patch
        } content: { patch in
            let lines = patch.diff.components(separatedBy: "\n")
            ScrollView([.horizontal, .vertical]) {
                LazyVStack(alignment: .leading, spacing: 2) {
                    if patch.truncated { Text("仅显示部分变更").foregroundStyle(.secondary) }
                    ForEach(lines.indices, id: \.self) { index in
                        let line = lines[index]
                        Text(verbatim: line)
                            .foregroundStyle(color(line)).textSelection(.enabled)
                    }
                }
                .font(.footnote.monospaced()).padding()
            }
        }
        .navigationTitle(path.split(separator: "/").last.map(String.init) ?? path)
    }

    private func color(_ line: String) -> Color {
        if line.hasPrefix("+") { return .green }
        if line.hasPrefix("-") { return .red }
        if line.hasPrefix("@@") { return .secondary }
        return .primary
    }
}
