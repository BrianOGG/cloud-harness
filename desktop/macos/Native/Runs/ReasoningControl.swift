import SwiftUI

struct ModelControl: View {
    let store: WorkspaceStore
    @State private var showing = false

    @State private var choosingModel = false
    @State private var preview: Int?

    private struct Option: Hashable { let id: String; let label: String }

    private static let catalog: [(id: String, label: String, aliases: [String])] = [
        ("off", "关", ["none", "off"]), ("minimal", "极低", ["minimal"]), ("low", "低", ["low"]),
        ("medium", "中", ["medium"]), ("high", "高", ["high"]), ("xhigh", "超高", ["xhigh"]), ("max", "最高", ["max"]),
    ]

    private var model: ModelOption? {
        store.models.first { $0.id == store.preferences?.modelId }
    }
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
        Button {
            if model == nil { store.showSettings(pane: NativeSettings.providers) }
            else { choosingModel = unsupported || options.count < 2; showing.toggle() }
        } label: {
            HStack(spacing: 5) {
                Text(model.map { NativeDesign.modelLabel($0.label) } ?? "添加模型服务").lineLimit(1).truncationMode(.middle)
                if !unsupported, (current != "default" || model?.reasoningType == "toggle"), let effort = options.first(where: { $0.id == current }) {
                    Text(effort.label).foregroundStyle(.secondary).fixedSize()
                }
                Image(systemName: "chevron.down").font(.caption2).foregroundStyle(.secondary)
            }
            .font(.system(size: 12.5))
            .padding(.horizontal, 8)
            .frame(minHeight: 28).contentShape(Rectangle())
        }
        .buttonStyle(NativeQuietButtonStyle())
        .help(model.map { $0.label + " · 选择模型和思考强度" } ?? "添加模型服务")
        .popover(isPresented: $showing) {
            VStack(spacing: 6) {
                if choosingModel || unsupported || options.count < 2 {
                    modelList
                } else {
                    let selected = options.firstIndex { $0.id == current } ?? 0
                    let index = min(preview ?? selected, options.count - 1)
                    Text(options[index].label)
                        .font(.system(size: 15, weight: .semibold)).foregroundStyle(Color.accentColor)
                    Button { choosingModel = true } label: {
                        HStack(spacing: 4) {
                            Text(model?.label ?? "选择模型").lineLimit(3).truncationMode(.middle)
                                .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
                            Image(systemName: "chevron.right").font(.caption2)
                        }
                        .foregroundStyle(.secondary)
                    }
                    .buttonStyle(NativeQuietButtonStyle())
                    .help(model?.label ?? "切换模型")
                    effortSlider(index: index)
                        .padding(.top, 5)
                    HStack {
                        Text(options[0].label)
                        Spacer()
                        Text("思考强度")
                        Spacer()
                        Text(options[options.count - 1].label)
                    }
                    .font(.caption).foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                }
            }
            .padding(choosingModel ? 0 : 12).frame(width: choosingModel ? nil : 270)
            .onDisappear { preview = nil }
        }
        .frame(maxWidth: 190, alignment: .trailing).layoutPriority(-1)
    }

    private var modelList: some View {
        let byID = Dictionary(store.models.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let duplicates = Dictionary(grouping: store.models, by: \.label)
        return NativeChoiceList(options: store.models.map { ($0.id, $0.label) }, selection: model?.id ?? "",
                         detail: { id in
            guard let item = byID[id] else { return nil }
            let peers = duplicates[item.label] ?? []
            if let source = item.providerName, !source.isEmpty,
               !peers.contains(where: { $0.id != id && $0.providerName == source }) {
                return source
            }
            if peers.count > 1 { return item.name == item.label ? item.id : item.name }
            return item.provider
        }, keywords: { byID[$0]?.name }) { id in
            guard let item = store.models.first(where: { $0.id == id }) else { return }
            if var next = store.preferences, next.modelId != id {
                next.modelId = id
                next.reasoningEffort = "default"
                store.savePreferences(next)
            }
            choosingModel = false
            if item.thinking == "unsupported" || options.count < 2 { showing = false }
        }
    }

    private func effortSlider(index: Int) -> some View {
        let last = options.count - 1
        return GeometryReader { bounds in
            let diameter: CGFloat = 26
            let step = max(1, bounds.size.width - diameter) / CGFloat(max(1, last))
            let offset = CGFloat(index) * step
            ZStack(alignment: .leading) {
                Capsule().fill(Color.primary.opacity(0.1))
                Capsule().fill(Color.accentColor).frame(width: offset + diameter)
                ForEach(0...last, id: \.self) { tick in
                    Circle().fill(tick <= index ? Color.white.opacity(0.4) : Color.secondary.opacity(0.45))
                        .frame(width: 4, height: 4)
                        .offset(x: CGFloat(tick) * step + diameter / 2 - 2)
                }
                Circle().fill(.white).frame(width: diameter, height: diameter)
                    .shadow(color: .black.opacity(0.18), radius: 2, y: 1)
                    .offset(x: offset)
            }
            .frame(height: 23)
            .frame(height: 32)
            .contentShape(Rectangle())
            .gesture(DragGesture(minimumDistance: 0)
                .onChanged { drag in
                    let position = (drag.location.x - diameter / 2) / step
                    preview = min(last, max(0, Int(position.rounded())))
                }
                .onEnded { _ in
                    if let preview { saveEffort(preview) }
                    preview = nil
                })
        }
        .frame(height: 32)
        .accessibilityElement()
        .accessibilityLabel("思考强度")
        .accessibilityValue(options[index].label)
        .accessibilityAdjustableAction { direction in
            saveEffort(index + (direction == .increment ? 1 : -1))
        }
        .focusable()
        .focusEffectDisabled()
        .onKeyPress(.leftArrow) { saveEffort(index - 1); return .handled }
        .onKeyPress(.rightArrow) { saveEffort(index + 1); return .handled }
    }

    private func saveEffort(_ index: Int) {
        guard options.indices.contains(index), var next = store.preferences, options[index].id != current else { return }
        next.reasoningEffort = options[index].id
        store.savePreferences(next)
    }
}
