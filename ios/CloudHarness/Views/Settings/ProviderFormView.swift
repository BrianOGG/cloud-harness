import SwiftUI

struct ProviderFormView: View {
    let client: APIClient
    let onSaved: (CustomProvider) async -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var draft: ProviderDraft
    @State private var query = ""
    @State private var detecting = false
    @State private var detectNote: String?
    @State private var saving = false
    @State private var error: String?
    @State private var showOther = false

    init(client: APIClient, draft: ProviderDraft, onSaved: @escaping (CustomProvider) async -> Void) {
        self.client = client
        self.onSaved = onSaved
        _draft = State(initialValue: draft)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("名称", text: $draft.name).accessibilityIdentifier("provider-name")
                    TextField("Base URL", text: $draft.baseURL, prompt: Text(verbatim: "https://api.example.com/v1"))
                        .keyboardType(.URL).textInputAutocapitalization(.never).autocorrectionDisabled()
                        .accessibilityIdentifier("provider-url")
                    SecureField(draft.keyRequired ? "API Key" : "API Key（留空则沿用已保存的密钥）", text: $draft.key)
                        .accessibilityIdentifier("provider-key")
                } header: {
                    Text("服务")
                } footer: {
                    Text("仅支持 HTTPS，或主机本机回环地址的 HTTP。密钥保存在主机上，不会回传。")
                }
                Section {
                    Picker("协议", selection: Binding(get: { draft.proto }, set: { value in
                        draft.proto = value
                        draft.manualProtocol = true
                        draft.catalog = []
                        draft.fetchedAt = nil
                        detectNote = nil
                    })) {
                        ForEach(ProviderProtocol.allCases) { Text($0.label).tag($0) }
                    }
                    Button(detecting ? "识别中…" : "识别协议并读取模型") { Task { await detect() } }
                        .disabled(detecting || saving || !draft.canDetect)
                        .accessibilityIdentifier("provider-detect")
                    if let detectNote { Text(detectNote).font(.callout).foregroundStyle(.secondary) }
                }
                Section {
                    HStack {
                        TextField("搜索或输入模型 ID", text: $query)
                            .textInputAutocapitalization(.never).autocorrectionDisabled()
                            .accessibilityIdentifier("provider-model-query")
                        Button("添加") {
                            error = draft.add(query)
                            if error == nil { query = "" }
                        }
                        .disabled(query.trimmingCharacters(in: .whitespaces).isEmpty)
                        .accessibilityIdentifier("provider-model-add")
                    }
                    ForEach(matches.filter(\.isChat)) { row($0) }
                    let other = matches.filter { !$0.isChat }
                    if !other.isEmpty {
                        DisclosureGroup("其他（\(other.count)）", isExpanded: $showOther) {
                            ForEach(other) { row($0) }
                        }
                    }
                } header: {
                    Text("模型")
                } footer: {
                    Text("勾选要启用的模型，并把其中一个设为默认。默认模型始终启用。")
                }
                if let error { Section { Text(error).foregroundStyle(.red).font(.callout) } }
            }
            .navigationTitle(draft.saved == nil ? "添加模型服务" : "编辑模型服务")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("取消") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(saving ? "保存中…" : "保存") { Task { await save() } }
                        .disabled(saving || draft.name.isEmpty || draft.baseURL.isEmpty || (draft.key.isEmpty && draft.keyRequired))
                        .accessibilityIdentifier("provider-save")
                }
            }
            .interactiveDismissDisabled(saving)
        }
    }

    private var matches: [CatalogModel] {
        let text = query.trimmingCharacters(in: .whitespaces).lowercased()
        if text.isEmpty { return draft.choices }
        return draft.choices.filter { ($0.id + " " + ($0.displayName ?? "")).lowercased().contains(text) }
    }

    private func row(_ item: CatalogModel) -> some View {
        let enabled = draft.isEnabled(item.id)
        let isDefault = item.id == draft.model
        return HStack(spacing: 10) {
            Button {
                draft.setEnabled(item.id, !enabled)
            } label: {
                Image(systemName: enabled ? "checkmark.circle.fill" : "circle")
                    .foregroundStyle(enabled ? Color.accentColor : .secondary)
                    .font(.title3)
            }
            .buttonStyle(.plain)
            .disabled(!item.isChat || isDefault)
            .accessibilityLabel((enabled ? "停用 " : "启用 ") + item.id)
            VStack(alignment: .leading, spacing: 2) {
                Text(item.title).font(.callout)
                if item.title != item.id { Text(item.id).font(.caption.monospaced()).foregroundStyle(.secondary) }
                if !item.isChat {
                    Text("非对话模型，不可启用").font(.caption).foregroundStyle(.secondary)
                } else if !item.specs.isEmpty {
                    Text(item.specs.joined(separator: " · ")).font(.caption).foregroundStyle(.secondary)
                }
            }
            Spacer(minLength: 0)
            if isDefault {
                Tag(text: "默认")
            } else if enabled, item.isChat {
                Button("设为默认") { draft.model = item.id }
                    .buttonStyle(.borderless).font(.caption)
                    .accessibilityLabel("默认模型 " + item.id)
            }
        }
    }

    private func detect() async {
        detecting = true
        defer { detecting = false }
        do {
            let input = draft.detectInput
            let result = try await client.detectProvider(input)
            guard draft.detectInput == input else { return }
            draft.apply(result)
            let others = (result.alternatives ?? []).map { ProviderProtocol.label($0) }
            detectNote = "已识别：\(draft.proto.label)，\(result.models.count) 个模型"
                + (others.isEmpty ? "" : "；也兼容 " + others.joined(separator: "、"))
        } catch {
            guard !Task.isCancelled else { return }
            detectNote = "获取模型列表失败，可手填模型 ID 并保存。" + errorText(error)
        }
    }

    private func save() async {
        saving = true
        defer { saving = false }
        do {
            let saved = try await client.saveProvider(try draft.input())
            await onSaved(saved)
            dismiss()
        } catch ProviderDraft.Invalid.message(let text) {
            error = text
        } catch {
            self.error = errorText(error)
        }
    }
}
