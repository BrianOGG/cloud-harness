import SwiftUI

/// Reasoning effort for the next turn, limited to what the selected model supports.
struct ReasoningControl: View {
    let store: WorkspaceStore
    let runs: RunsStore

    private struct Option: Hashable { let id: String; let label: String }

    private static let catalog: [(id: String, label: String, aliases: [String])] = [
        ("off", "关", ["none", "off"]), ("minimal", "极低", ["minimal"]), ("low", "低", ["low"]),
        ("medium", "中", ["medium"]), ("high", "高", ["high"]), ("xhigh", "超高", ["xhigh"]), ("max", "最高", ["max"]),
    ]

    private var model: ModelReasoning? { runs.reasoning[store.preferences?.modelId ?? ""] }
    private var unsupported: Bool { model?.thinking == "unsupported" }

    private var options: [Option] {
        let known = model?.thinking == "supported"
        if known, model?.reasoningType == "toggle" { return [Option(id: "off", label: "关"), Option(id: "default", label: "开")] }
        if known, model?.reasoningType == "effort" {
            let values = model?.reasoningValues ?? []
            return [Option(id: "default", label: "默认")] + Self.catalog
                .filter { entry in entry.aliases.contains { values.contains($0) } }
                .map { Option(id: $0.id, label: $0.label) }
        }
        return [("default", "默认"), ("off", "关"), ("low", "低"), ("medium", "中"), ("high", "高")].map { Option(id: $0.0, label: $0.1) }
    }

    private var current: String {
        var value = store.preferences?.reasoningEffort ?? "default"
        if value.isEmpty { value = "default" }
        let ids = options.map(\.id)
        if value == "low", !ids.contains("low"), ids.contains("minimal") { value = "minimal" }
        return ids.contains(value) ? value : "default"
    }

    var body: some View {
        if store.selection != nil {
            Picker("推理强度", selection: Binding(get: { current }, set: { value in
                var next = store.preferences ?? SessionPreferences(approvalMode: "ask", modelId: "", reasoningEffort: nil)
                next.reasoningEffort = value
                store.savePreferences(next)
            })) {
                ForEach(options, id: \.self) { Text("推理 · " + $0.label).tag($0.id) }
            }
            .labelsHidden().controlSize(.small).fixedSize()
            .disabled(unsupported)
            .help(unsupported ? "当前模型不支持调整推理强度" : "下一轮使用的推理强度")
        }
    }
}
