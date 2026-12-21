import SwiftUI

struct SkillSummary: Decodable, Identifiable {
    let name, description, scope: String
    let effective: Bool

    var id: String { "\(scope)/\(name)" }
    var scopeLabel: String { scope == "project" ? "项目" : "全局" }
    var path: String { "skill-definitions/\(id)" }
}

struct SkillDocument: Decodable {
    let content: String
    let revision: String?
    let truncated: Bool

    var editable: Bool { !truncated && revision?.isEmpty == false }
}

struct SkillsPage: View {
    let api: CloudAPI
    @State private var query = ""
    @State private var creating = false
    @State private var editing: SkillSummary?
    @State private var reloadID = UUID()

    var body: some View {
        CloudPage {
            let skills: [SkillSummary]? = try await api.get("skill-definitions")
            return skills ?? []
        } content: { skills in
            let filtered = skills.filter {
                query.isEmpty || $0.name.localizedCaseInsensitiveContains(query)
                    || $0.description.localizedCaseInsensitiveContains(query)
            }
            List {
                if skills.isEmpty && query.isEmpty {
                    EmptySettings(symbol: "wand.and.stars", title: "暂无技能",
                                  button: "新建技能") { creating = true }
                } else if filtered.isEmpty {
                    ContentUnavailableView.search(text: query)
                        .listRowBackground(Color.clear)
                }
                ForEach(["project", "global"], id: \.self) { scope in
                    let rows = filtered.filter { $0.scope == scope }
                    if !rows.isEmpty {
                        Section(scope == "project" ? "项目" : "全局") {
                            ForEach(rows) { skill in
                                Button { editing = skill } label: {
                                    HStack {
                                        VStack(alignment: .leading, spacing: 6) {
                                            Text(skill.name).font(.headline)
                                            Text(skill.description).font(.subheadline).foregroundStyle(.secondary)
                                                .lineLimit(3)
                                            if !skill.effective {
                                                Text("已被项目同名技能覆盖").font(.caption).foregroundStyle(.secondary)
                                            }
                                        }
                                        Spacer()
                                        Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(.tertiary)
                                    }
                                    .padding(.vertical, 5)
                                    .multilineTextAlignment(.leading)
                                    .contentShape(Rectangle())
                                }
                            }
                        }
                    }
                }
            }
            .refreshable { reloadID = UUID() }
            .toolbar {
                if !skills.isEmpty {
                    Button("新建技能", systemImage: "plus") { creating = true }
                }
            }
        }
        .id(reloadID)
        .searchable(text: $query, prompt: "搜索名称或描述")
        .navigationTitle("技能")
        .navigationBarTitleDisplayMode(.inline)
        .sheet(isPresented: $creating) {
            NavigationStack {
                SkillEditor(api: api, skill: nil, document: nil, content: "", saved: reload)
            }
        }
        .sheet(item: $editing) { skill in
            NavigationStack {
                CloudPage {
                    let document: SkillDocument = try await api.get(skill.path)
                    return document
                } content: { document in
                    SkillEditor(api: api, skill: skill, document: document, content: document.content, saved: reload)
                }
            }
        }
    }

    private func reload() {
        creating = false
        editing = nil
        reloadID = UUID()
    }
}

struct SkillEditor: View {
    let api: CloudAPI
    let skill: SkillSummary?
    let document: SkillDocument?
    @State var content: String
    let saved: () -> Void
    @State private var scope = "project"
    @State private var name = ""
    @State private var summary = ""
    @State private var confirm = false
    @State private var action = SettingsAction()
    @State private var preview = false
    @ScaledMetric(relativeTo: .body) private var editorHeight = 260.0

    private var dirty: Bool {
        content != (document?.content ?? "") || !name.isEmpty || !summary.isEmpty
    }

    private var editable: Bool { document?.editable ?? true }
    private var source: String {
        guard skill == nil else { return content }
        let description = summary.split(whereSeparator: \.isNewline).joined(separator: " ")
        return "---\nname: \(name)\ndescription: \(description)\n---\n\(content)\n"
    }
    private var previewBody: String {
        let text = content.replacingOccurrences(of: "\r\n", with: "\n")
        guard skill != nil, text.hasPrefix("---\n"),
              let end = text.range(of: "\n---\n") else { return content }
        return String(text[end.upperBound...])
    }
    private var validationError: String? {
        if skill == nil, !name.isEmpty, name.range(of: #"^[A-Za-z0-9_-]+$"#, options: .regularExpression) == nil {
            return "名称只能使用英文字母、数字、下划线和短横线。"
        }
        if source.utf8.count > 64 * 1024 { return "技能内容超过 64 KiB，请精简后再保存。" }
        return nil
    }
    private var valid: Bool {
        guard validationError == nil else { return false }
        if skill != nil { return content != document?.content && !content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        return [name, summary, content].allSatisfy { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    }

    var body: some View {
        Form {
            if let skill {
                Section {
                    LabeledContent("适用范围", value: skill.scopeLabel)
                    if !skill.effective {
                        Label("已被项目同名技能覆盖", systemImage: "info.circle")
                            .font(.footnote).foregroundStyle(.secondary)
                    }
                }
            } else {
                Section {
                    CloudChoices(title: "适用范围", options: ["project", "global"], selection: $scope) {
                        $0 == "project" ? "当前项目" : "全局"
                    }
                    LabeledContent("名称") {
                        TextField("名称", text: $name, prompt: Text("例如 review").foregroundColor(.cloudHint))
                            .multilineTextAlignment(.trailing)
                    }
                    LabeledContent("描述") {
                        TextField("技能描述", text: $summary, prompt: Text("一句话描述用途").foregroundColor(.cloudHint))
                            .multilineTextAlignment(.trailing)
                    }
                }
            }
            if editable, let validationError {
                Label(validationError, systemImage: "exclamationmark.circle")
                    .font(.footnote).foregroundStyle(.red).listRowBackground(Color.clear)
            }
            Section {
                if !editable {
                    Text(document?.truncated == true ? "内容过长，仅显示预览" : "只读")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                if preview {
                    Reply(text: previewBody).padding(.vertical, 6)
                } else if editable {
                    MarkdownEditor(text: $content)
                        .frame(height: min(360, editorHeight))
                        .overlay(alignment: .topLeading) {
                            if content.isEmpty {
                                Text("写下技能的执行步骤…").font(.subheadline).foregroundStyle(Color.cloudHint)
                                    .padding(.top, 8).padding(.leading, 5).allowsHitTesting(false)
                            }
                        }
                } else {
                    Text(verbatim: content).font(.system(.subheadline, design: .monospaced)).textSelection(.enabled)
                }
            } header: {
                HStack {
                    Text(skill == nil ? "技能指令 · Markdown" : "SKILL.md")
                    Spacer()
                    Button(preview ? (editable ? "编辑" : "原文") : "预览") { preview.toggle() }
                        .frame(minWidth: 44, minHeight: 44)
                        .disabled(content.isEmpty && !preview)
                        .tint(.cloudBlue)
                }
            } footer: {
                if editable { Text("\(source.utf8.count.formatted()) / 65,536 字节").monospacedDigit() }
            }
            if let skill, let revision = document?.revision, editable {
                Button("删除技能", role: .destructive) { confirm = true }
                    .confirmationDialog("删除\(skill.scopeLabel)技能「\(skill.name)」？", isPresented: $confirm,
                                        titleVisibility: .visible) {
                        Button("删除技能", role: .destructive) {
                            action.run {
                                _ = try await api.write("DELETE", skill.path, body: ["revision": revision])
                                saved()
                            }
                        }
                    }
            }
        }
        .autocorrectionDisabled()
        .textInputAutocapitalization(.never)
        .navigationTitle(skill?.name ?? "新建技能")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { CancelEdit(dirty: dirty) }
            if editable {
                ToolbarItem(placement: .confirmationAction) {
                    Button("保存") { save() }.disabled(!valid)
                }
            }
        }
        .settingsAction(action)
        .interactiveDismissDisabled(dirty || action.busy)
        .scrollDismissesKeyboard(.interactively)
    }

    private func save() {
        action.run {
            if let skill, let revision = document?.revision {
                _ = try await api.write("PUT", skill.path, body: ["content": content, "revision": revision])
            } else {
                _ = try await api.write("POST", "skill-definitions/\(scope)", body: ["content": source])
            }
            saved()
        }
    }
}

// SwiftUI's autocorrection modifier leaves smart dashes and quotes enabled.
private struct MarkdownEditor: UIViewRepresentable {
    @Binding var text: String

    func makeCoordinator() -> Coordinator { Coordinator(text: $text) }

    func makeUIView(context: Context) -> UITextView {
        let view = UITextView()
        view.delegate = context.coordinator
        view.accessibilityLabel = "技能内容"
        view.backgroundColor = .clear
        view.autocapitalizationType = .none
        view.autocorrectionType = .no
        view.spellCheckingType = .no
        view.smartDashesType = .no
        view.smartQuotesType = .no
        view.smartInsertDeleteType = .no
        view.keyboardDismissMode = .interactive
        let toolbar = UIToolbar()
        toolbar.items = [
            UIBarButtonItem(systemItem: .flexibleSpace),
            UIBarButtonItem(title: "完成", style: .done, target: view, action: #selector(UIResponder.resignFirstResponder))
        ]
        toolbar.sizeToFit()
        view.inputAccessoryView = toolbar
        view.adjustsFontForContentSizeCategory = true
        view.font = UIFontMetrics(forTextStyle: .subheadline)
            .scaledFont(for: .monospacedSystemFont(ofSize: 15, weight: .regular))
        return view
    }

    func updateUIView(_ view: UITextView, context: Context) {
        if view.text != text && view.markedTextRange == nil { view.text = text }
    }

    final class Coordinator: NSObject, UITextViewDelegate {
        let text: Binding<String>
        init(text: Binding<String>) { self.text = text }

        func textViewDidChange(_ textView: UITextView) {
            text.wrappedValue = textView.text
        }
    }
}
