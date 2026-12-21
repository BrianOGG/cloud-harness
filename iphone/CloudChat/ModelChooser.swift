import SwiftUI

struct ModelChooser: View {
    let chat: Chat
    let models: [Model]
    let selected: Model?
    let failure: String?
    let refresh: () async -> Void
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
                if let failure {
                    RetryNotice(message: failure) { Task { await refresh() } }
                }
                if let selected, selected.efforts.count > 1 {
                    let title = selected.toggleOnly ? "思考" : "思考强度"
                    Section(title) {
                        CloudChoices(title: title, options: selected.efforts, selection: Binding(
                            get: {
                                let label = selected.effortLabel(chat.effort)
                                return selected.efforts.first { selected.effortLabel($0) == label } ?? .standard
                            },
                            set: { chat.effortOverride = $0 }
                        ), label: selected.effortLabel)
                        .listRowInsets(EdgeInsets())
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
                    if matches.isEmpty && failure == nil {
                        if query.isEmpty {
                            RetryNotice(message: "暂无可选模型，请在设置中检查模型服务。") { Task { await refresh() } }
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
                                    if model.id == selected?.id {
                                        Image(systemName: "checkmark").font(.subheadline.weight(.semibold))
                                    }
                                }
                                .frame(minHeight: 44).contentShape(Rectangle())
                                .multilineTextAlignment(.leading)
                            }
                            .buttonStyle(.plain)
                            .listRowInsets(EdgeInsets(top: 2, leading: 16, bottom: 2, trailing: 16))
                            .accessibilityAddTraits(model.id == selected?.id ? .isSelected : [])
                            .disabled(chat.busy || chat.root != nil || !chat.ready)
                        }
                    }
                }
            }
            .listSectionSpacing(12)
            .sensoryFeedback(.selection, trigger: chat.modelId)
            .scrollDismissesKeyboard(.interactively)
            .sensoryFeedback(.selection, trigger: chat.effort)
            .refreshable { await refresh() }
            .navigationTitle("模型与思考")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } }
            }
        }
    }
}
