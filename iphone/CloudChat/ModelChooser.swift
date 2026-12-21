import SwiftUI

@MainActor @Observable
final class ModelCatalog {
    private(set) var models: [Model] = []
    private(set) var failure: String?
    private var request = UUID()

    func selected(for chat: Chat) -> Model? {
        models.first { $0.id == chat.modelId || $0.legacyId == chat.modelId }
            ?? (chat.modelId == "default" || chat.modelId.isEmpty ? models.first : nil)
    }

    func load(from api: CloudAPI) async {
        let revision = UUID()
        request = revision
        do {
            let catalog: [Model] = try await api.get("models")
            guard request == revision, !Task.isCancelled else { return }
            models = catalog.filter { $0.category != "other" }
            failure = nil
        } catch {
            guard request == revision, !Task.isCancelled else { return }
            failure = error.localizedDescription
        }
    }
}

struct ModelChooser: View {
    let chat: Chat
    let catalog: ModelCatalog
    private var models: [Model] { catalog.models }
    private var selected: Model? { catalog.selected(for: chat) }
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""

    private var matches: [Model] {
        models.filter { query.isEmpty || [$0.label, $0.source, $0.model, $0.name].joined(separator: " ")
            .localizedCaseInsensitiveContains(query) }
    }

    var body: some View {
        NavigationStack {
            List {
                if chat.root != nil {
                    Label("本轮结束后可切换", systemImage: "lock")
                        .font(.footnote).foregroundStyle(.secondary).listRowBackground(Color.clear)
                }
                if let failure = catalog.failure {
                    RetryNotice(message: failure) { Task { await catalog.load(from: chat.api) } }
                }
                if let selected, selected.efforts.count > 1 {
                    Section {
                        EffortSlider(model: selected, chat: chat)
                            .id(selected.id)
                            .listRowInsets(EdgeInsets(top: 12, leading: 8, bottom: 8, trailing: 8))
                            .listRowBackground(Color.clear)
                    }
                    .disabled(chat.busy || chat.root != nil || !chat.ready)
                }
                Section {
                    if models.count > 6 || !query.isEmpty {
                        TextField("搜索模型或服务", text: $query)
                            .autocorrectionDisabled()
                            .textInputAutocapitalization(.never)
                    }
                    if matches.isEmpty && catalog.failure == nil {
                        if query.isEmpty {
                            RetryNotice(message: "暂无可选模型，请在设置中检查模型服务。") { Task { await catalog.load(from: chat.api) } }
                        } else {
                            ContentUnavailableView.search(text: query)
                        }
                    }
                }
                let groups = Dictionary(grouping: matches, by: \.source)
                ForEach(groups.keys.sorted(), id: \.self) { source in
                    Section(source) {
                        ForEach(groups[source] ?? []) { model in
                            Button { chat.choose(model) } label: {
                                HStack(spacing: 12) {
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(model.label).font(.body)
                                        if groups[source]?.contains(where: { $0.id != model.id && $0.label == model.label }) == true {
                                            Text(model.model).font(.footnote).foregroundStyle(.secondary)
                                        }
                                        if model.supportsImages == false && chat.attachments.contains(where: \.isImage) {
                                            Label("不支持已选图片", systemImage: "exclamationmark.circle").font(.footnote)
                                        }
                                    }
                                    Spacer(minLength: 0)
                                    if model.id == "default" { Text("默认").font(.caption).foregroundStyle(.secondary) }
                                    if model.supportsImages == true {
                                        Image(systemName: "photo").font(.subheadline).foregroundStyle(.secondary)
                                            .accessibilityLabel("支持图片")
                                    }
                                    Image(systemName: "checkmark").font(.subheadline.weight(.semibold))
                                        .opacity(model.id == selected?.id ? 1 : 0)
                                        .accessibilityHidden(true)
                                }
                                .frame(minHeight: 44).contentShape(Rectangle())
                                .multilineTextAlignment(.leading)
                            }
                            .buttonStyle(.plain)
                            .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
                            .accessibilityAddTraits(model.id == selected?.id ? .isSelected : [])
                            .disabled(chat.busy || chat.root != nil || !chat.ready)
                        }
                    }
                }
            }
            .listSectionSpacing(12)
            .sensoryFeedback(.selection, trigger: chat.modelId)
            .scrollDismissesKeyboard(.interactively)
            .refreshable { await catalog.load(from: chat.api) }
            .navigationTitle("模型与思考")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } }
            }
        }
        .presentationDetents(typeSize >= .xxLarge || models.count > 3 ? [.large] : [.medium, .large])
        .presentationBackground(Color(uiColor: .systemGroupedBackground))
        .presentationDragIndicator(.visible)
    }
}

private struct EffortSlider: View {
    let model: Model
    let chat: Chat
    @GestureState private var preview: Int?
    @Environment(\.isEnabled) private var enabled
    @Environment(\.layoutDirection) private var direction

    var body: some View {
        let options = model.efforts
        let last = options.count - 1
        let label = model.effortLabel(chat.effort)
        let selected = options.firstIndex { model.effortLabel($0) == label } ?? 0
        let index = min(preview ?? selected, last)
        let title = model.toggleOnly ? "思考" : "思考强度"
        let value = model.effortLabel(options[index])
        VStack(spacing: 8) {
            HStack {
                Text(title).foregroundStyle(.secondary)
                Spacer()
                Text(value).fontWeight(.semibold)
            }
            .font(.body)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 12)
            .padding(.vertical, 4)
            GeometryReader { bounds in
                let trackHeight: CGFloat = 40
                let inset: CGFloat = 3
                let diameter = trackHeight - 2 * inset
                let step = max(1, bounds.size.width - trackHeight) / CGFloat(last)
                let offset = CGFloat(index) * step
                let position: (CGFloat) -> Int = { x in
                    let leading = direction == .rightToLeft ? bounds.size.width - x : x
                    return min(last, max(0, Int(((leading - trackHeight / 2) / step).rounded())))
                }
                ZStack(alignment: .leading) {
                    Capsule().fill(Color.primary.opacity(0.1))
                    Capsule().fill(Color.cloudBlue).frame(width: offset + trackHeight)
                    ForEach(options.indices, id: \.self) { tick in
                        Circle().fill(tick <= index ? Color.white.opacity(0.65) : Color.secondary.opacity(0.6))
                            .frame(width: 6, height: 6)
                            .offset(x: CGFloat(tick) * step + (trackHeight - 6) / 2)
                    }
                    Circle().fill(.white).frame(width: diameter, height: diameter)
                        .shadow(color: .black.opacity(0.2), radius: 2, y: 1)
                        .offset(x: offset + inset)
                }
                .frame(height: trackHeight)
                .frame(height: 48)
                .contentShape(Rectangle())
                .gesture(DragGesture(minimumDistance: 0)
                    .updating($preview) { drag, state, _ in state = position(drag.location.x) }
                    .onEnded { drag in chat.effortOverride = options[position(drag.location.x)] })
            }
            .frame(height: 48)
        }
        .opacity(enabled ? 1 : 0.5)
        .sensoryFeedback(.selection, trigger: index)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(title)
        .accessibilityValue(value)
        .accessibilityAdjustableAction { adjustment in
            let next = selected + (adjustment == .increment ? 1 : -1)
            if options.indices.contains(next) { chat.effortOverride = options[next] }
        }
    }
}
