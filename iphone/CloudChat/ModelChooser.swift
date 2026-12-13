import SwiftUI

struct ModelChooser: View {
    let chat: Chat
    let models: [Model]
    let selected: Model?
    let failure: String?
    let refresh: () async -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""
    @Environment(\.dynamicTypeSize) private var typeSize

    private var matches: [Model] {
        models.filter { query.isEmpty || [$0.label, $0.source, $0.model, $0.name].joined(separator: " ")
            .localizedCaseInsensitiveContains(query) }
    }

    var body: some View {
        NavigationStack {
            List {
                if chat.root != nil {
                    Text("本轮任务结束后可以调整模型和思考强度。")
                        .font(.footnote).foregroundStyle(.secondary).listRowBackground(Color.clear)
                }
                if let failure {
                    Text(failure).foregroundStyle(.red)
                    Button("重试") { Task { await refresh() } }
                }
                if let selected, !selected.efforts.isEmpty {
                    Section {
                        Menu {
                            ForEach(selected.efforts, id: \.self) { effort in
                                Button {
                                    chat.effortOverride = effort
                                } label: {
                                    let title = selected.effortLabel(effort)
                                    if title == selected.effortLabel(chat.effort) {
                                        Label(title, systemImage: "checkmark")
                                    } else {
                                        Text(title)
                                    }
                                }
                            }
                        } label: {
                            let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading))
                                                                     : AnyLayout(HStackLayout())
                            layout {
                                Label(selected.toggleOnly ? "思考" : "思考强度", systemImage: "brain")
                                if !typeSize.isAccessibilitySize { Spacer() }
                                HStack {
                                    Text(selected.effortLabel(chat.effort)).foregroundStyle(.secondary)
                                    Image(systemName: "chevron.up.chevron.down").font(.caption.bold())
                                }
                            }
                            .frame(minHeight: 34)
                        }
                    }
                    .disabled(chat.busy || chat.root != nil || !chat.ready)
                }
                Section("此对话 · 下次发送时保存") {
                    if models.count > 6 {
                        TextField("搜索模型或服务", text: $query)
                            .autocorrectionDisabled()
                            .textInputAutocapitalization(.never)
                    }
                    if matches.isEmpty && failure == nil {
                        Text(query.isEmpty ? "暂无可选模型" : "没有匹配的模型").foregroundStyle(.secondary)
                    }
                    ForEach(matches) { model in
                        Button { chat.choose(model) } label: {
                            HStack(spacing: 12) {
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(model.label).font(.body.weight(.medium))
                                    let subtitle = model.id == "default" ? "\(model.source) · 云端默认" : model.source
                                    ViewThatFits(in: .horizontal) {
                                        HStack(spacing: 8) {
                                            Text(subtitle)
                                            if model.supportsImages == true {
                                                Label("支持图片", systemImage: "photo")
                                            }
                                        }
                                        VStack(alignment: .leading) {
                                            Text(subtitle)
                                            if model.supportsImages == true { Label("支持图片", systemImage: "photo") }
                                        }
                                    }
                                    .font(.footnote).foregroundStyle(.secondary)
                                }
                                Spacer()
                                if model.id == selected?.id {
                                    Image(systemName: "checkmark").fontWeight(.semibold)
                                }
                            }
                            .contentShape(Rectangle())
                            .padding(.vertical, 4)
                        }
                        .accessibilityAddTraits(model.id == selected?.id ? .isSelected : [])
                        .disabled(chat.busy || chat.root != nil || !chat.ready)
                    }
                }
            }
            .refreshable { await refresh() }
            .navigationTitle("模型与思考")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } }
            }
        }
    }
}
