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
                if filtered.isEmpty {
                    ContentUnavailableView(query.isEmpty ? "暂无技能" : "没有匹配的技能",
                                           systemImage: "square.stack.3d.up")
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
                                    .contentShape(Rectangle())
                                }
                            }
                        }
                    }
                }
            }
            .refreshable { reloadID = UUID() }
        }
        .id(reloadID)
        .searchable(text: $query, prompt: "搜索名称或描述")
        .navigationTitle("技能")
        .toolbar { Button("新建技能", systemImage: "plus") { creating = true } }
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

private struct SkillEditor: View {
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
    @ScaledMetric(relativeTo: .body) private var editorHeight = 300.0

    private var dirty: Bool {
        content != (document?.content ?? "") || !name.isEmpty || !summary.isEmpty
    }

    private var editable: Bool { document?.editable ?? true }
    private var valid: Bool {
        if skill != nil { return content != document?.content && !content.isEmpty }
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
                    Picker("适用范围", selection: $scope) {
                        Text("项目").tag("project")
                        Text("全局").tag("global")
                    }
                    LabeledContent("名称") { TextField("例如 review", text: $name).multilineTextAlignment(.trailing) }
                    TextField("一句话描述用途", text: $summary, axis: .vertical).lineLimit(1...4)
                }
            }
            Section(skill == nil ? "技能指令 · Markdown" : "SKILL.md") {
                if editable {
                    MarkdownEditor(text: $content)
                        .frame(height: max(220, editorHeight))
                        .overlay(alignment: .topLeading) {
                            if content.isEmpty {
                                Text("写下技能的执行步骤…").font(.subheadline).foregroundStyle(.tertiary)
                                    .padding(.top, 8).padding(.leading, 5).allowsHitTesting(false)
                            }
                        }
                } else {
                    Text(document?.truncated == true ? "内容过长，仅显示预览" : "只读")
                        .font(.footnote).foregroundStyle(.secondary)
                    Text(verbatim: content).font(.system(.subheadline, design: .monospaced)).textSelection(.enabled)
                }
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
                let source = "---\nname: \(name)\ndescription: \(summary)\n---\n\(content)\n"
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
