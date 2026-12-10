import SwiftUI

/// Reasoning effort for the next turn, limited to what the selected model supports.
struct ReasoningControl: View {
    let store: WorkspaceStore
    let runs: RunsStore
    @State private var dragPosition: Double?
    @State private var showing = false
    @Environment(\.colorScheme) private var colorScheme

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
        Group {
            let selectedIndex = max(0, options.firstIndex { $0.id == current } ?? 0)
            let shownIndex = dragPosition.map { min(max(0, Int($0.rounded())), options.count - 1) } ?? selectedIndex
            Button {
                showing.toggle()
            } label: {
                HStack(spacing: 4) {
                    Image(systemName: "brain").font(.system(size: 11))
                    Text(options[shownIndex].label).font(.system(size: 11.5, weight: .medium))
                }
                .foregroundStyle(unsupported ? .tertiary : .secondary)
                .padding(.horizontal, 9).padding(.vertical, 5)
                .background(NativeDesign.subtleFill(colorScheme: colorScheme), in: Capsule())
                .contentShape(Capsule())
            }
            .buttonStyle(.plain)
            .disabled(unsupported)
            .popover(isPresented: $showing, arrowEdge: .top) {
                VStack(alignment: .leading, spacing: 10) {
                    HStack {
                        Text("推理强度").font(.system(size: 13, weight: .semibold))
                        Spacer()
                        Text(options[shownIndex].label).font(.callout).foregroundStyle(.secondary).monospacedDigit()
                    }
                    Slider(value: Binding(get: { dragPosition ?? Double(selectedIndex) }, set: { dragPosition = $0 }),
                           in: 0...Double(max(0, options.count - 1)), step: 1) {
                        Text("推理强度")
                    } onEditingChanged: { editing in
                        if !editing, let position = dragPosition {
                            let index = min(max(0, Int(position.rounded())), options.count - 1)
                            save(options[index].id)
                            dragPosition = nil
                        }
                    }
                    HStack {
                        Text(options.first?.label ?? "").font(.caption2).foregroundStyle(.tertiary)
                        Spacer()
                        Text(options.last?.label ?? "").font(.caption2).foregroundStyle(.tertiary)
                    }
                }
                .padding(13)
                .frame(width: 240)
            }
            .accessibilityLabel("推理强度")
            .accessibilityValue(options[shownIndex].label)
            .accessibilityAdjustableAction { direction in
                let delta = direction == .increment ? 1 : -1
                let index = min(max(0, selectedIndex + delta), options.count - 1)
                save(options[index].id)
            }
            .help(unsupported ? "当前模型不支持调整推理强度" : "下一轮使用的推理强度")
        }
    }

    private func save(_ value: String) {
        guard value != current else { return }
        var next = store.preferences ?? SessionPreferences(approvalMode: "ask", modelId: "", reasoningEffort: nil)
        next.reasoningEffort = value
        store.savePreferences(next)
    }
}
