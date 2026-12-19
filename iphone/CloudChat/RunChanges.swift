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
    @State private var wraps = true
    @Environment(\.dynamicTypeSize) private var typeSize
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
                    EmptySettings(symbol: "doc.text.magnifyingglass", title: "暂无文件变更")
                }
                ForEach(report.batches.filter { !$0.files.isEmpty }, id: \.after) { batch in
                    Section("第 \(batch.number) 批 · \(batch.files.count) 个文件") {
                        ForEach(batch.files, id: \.path) { file in
                            NavigationLink {
                                diff(batch, file.path)
                            } label: {
                                let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading))
                                                                         : AnyLayout(HStackLayout())
                                layout {
                                    let labels = ["A": "新增", "M": "修改", "D": "删除", "T": "类型"]
                                    let tint: Color = file.status == "D" ? .red : file.status == "A" ? .green : .cloudBlue
                                    Text(labels[file.status] ?? file.status)
                                        .font(.caption.bold()).foregroundStyle(tint)
                                        .padding(.horizontal, 9).padding(.vertical, 5)
                                        .background(tint.opacity(0.09), in: Capsule()).fixedSize()
                                    Text(verbatim: file.path).font(.subheadline.monospaced())
                                }
                                .frame(minHeight: 44)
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
            ScrollView(wraps ? .vertical : [.horizontal, .vertical]) {
                LazyVStack(alignment: .leading, spacing: 4) {
                    ForEach(lines.indices, id: \.self) { index in
                        let line = lines[index]
                        Text(verbatim: line.isEmpty ? " " : line)
                            .fixedSize(horizontal: !wraps, vertical: true)
                            .foregroundStyle(color(line))
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(color(line).opacity(line.hasPrefix("+") || line.hasPrefix("-") ? 0.08 : 0))
                    }
                }
                .font(.footnote.monospaced()).textSelection(.enabled).padding()
            }
            .safeAreaInset(edge: .top) {
                HStack(spacing: 0) {
                    Text(patch.truncated ? "仅显示部分变更" : path)
                        .font(.footnote).foregroundStyle(.secondary).lineLimit(2).truncationMode(.middle)
                    Spacer()
                    WrapControl(wraps: $wraps)
                    CopyControl(label: "复制显示的变更", value: patch.diff)
                }
                .padding(.horizontal, 16).background(.bar)
            }
        }
        .navigationTitle(path.split(separator: "/").last.map(String.init) ?? path)
    }

    private func color(_ line: String) -> Color {
        if line.hasPrefix("+++") || line.hasPrefix("---") { return .secondary }
        if line.hasPrefix("+") { return Color(uiColor: .systemTeal) }
        if line.hasPrefix("-") { return .red }
        if line.hasPrefix("@@") { return .cloudBlue }
        return .primary
    }
}
