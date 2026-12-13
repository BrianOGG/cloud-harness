import SwiftUI
import PhotosUI

enum ApprovalMode: String, CaseIterable {
    case ask, safe, workspaceWrite = "workspace-write", fullAuto = "full-auto"

    var label: String {
        switch self {
        case .ask: "按策略确认"
        case .safe: "读取自动"
        case .workspaceWrite: "工作区自动"
        case .fullAuto: "完全自主"
        }
    }

    var icon: String {
        switch self {
        case .ask: "checkmark.shield"
        case .safe: "eye"
        case .workspaceWrite: "folder.badge.gearshape"
        case .fullAuto: "bolt"
        }
    }
}

struct AttachmentMenu: View {
    @Bindable var chat: Chat
    let supportsImages: Bool
    @State private var showPhotos = false
    @State private var showFiles = false
    @State private var showSkills = false
    @State private var showModes = false
    @State private var photos: [PhotosPickerItem] = []
    @State private var problem: String?
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var choices = false
    private enum Option { case photos, files, skills, approval }
    @State private var pending: Option?

    private func select(_ option: Option) {
        if choices {
            pending = option
            choices = false
            return
        }
        switch option {
        case .photos: showPhotos = true
        case .files: showFiles = true
        case .skills: showSkills = true
        case .approval: showModes = true
        }
    }

    private var trigger: some View {
        Image(systemName: "paperclip").font(.title3)
            .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
            .frame(width: 44, height: 52).contentShape(Rectangle())
    }

    var body: some View {
        Group {
            if typeSize.isAccessibilitySize {
                Button { choices = true } label: { trigger }
            } else {
                Menu { options } label: { trigger }
            }
        }
        .accessibilityLabel("附件与任务选项")
        .disabled(chat.busy || chat.importing || !chat.ready)
        .sheet(isPresented: $choices, onDismiss: {
            if let pending {
                self.pending = nil
                select(pending)
            }
        }) {
            NavigationStack {
                List { options }
                    .navigationTitle("附件与任务")
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar { Button("完成") { choices = false } }
            }
        }
        .photosPicker(isPresented: $showPhotos, selection: $photos, maxSelectionCount: 10,
                      selectionBehavior: .ordered, matching: .images)
        .onChange(of: photos) { _, selected in loadPhotos(selected) }
        .fileImporter(isPresented: $showFiles, allowedContentTypes: [.data], allowsMultipleSelection: true,
                      onCompletion: loadFiles)
        .sheet(isPresented: $showSkills) { SkillPicker(chat: chat) }
        .sheet(isPresented: $showModes) {
            ApprovalPicker(chat: chat)
                .presentationDetents(typeSize.isAccessibilitySize ? [.large] : [.medium, .large])
        }
        .alert("无法添加附件", isPresented: Binding(get: { problem != nil }, set: { _ in problem = nil })) {
            Button("好", role: .cancel) {}
        } message: { Text(problem ?? "") }
    }

    @ViewBuilder private var options: some View {
        Section {
            Button(supportsImages ? "选择照片" : "当前模型不支持图片", systemImage: "photo.on.rectangle") {
                select(.photos)
            }
            .disabled(!supportsImages)
            Button("从文件添加", systemImage: "doc.badge.plus") { select(.files) }
        }
        Section {
            Button("使用技能", systemImage: "square.stack.3d.up") { select(.skills) }
            Toggle(isOn: $chat.plan) { Label("本轮只做计划", systemImage: "list.bullet.clipboard") }
                .disabled(chat.preferences?.workMode == "plan")
            Button("审批模式 · \(chat.approval.label)", systemImage: chat.approval.icon) {
                select(.approval)
            }
        }
    }

    private func loadPhotos(_ selected: [PhotosPickerItem]) {
        guard !selected.isEmpty else { return }
        photos = []
        load {
            var items: [Attachment] = []
            for photo in selected {
                guard let data = try await photo.loadTransferable(type: Data.self) else {
                    throw CloudError("无法读取照片，请重新选择。")
                }
                items.append(try await Attachment.photo(data))
                try Attachment.validate(chat.attachments + items)
            }
            return items
        }
    }

    private func loadFiles(_ result: Result<[URL], Error>) {
        load {
            var items: [Attachment] = []
            for url in try result.get() {
                items.append(try await Attachment.read(url))
                try Attachment.validate(chat.attachments + items)
            }
            return items
        }
    }

    private func load(_ read: @escaping @MainActor () async throws -> [Attachment]) {
        guard !chat.importing else { return }
        chat.importing = true
        Task { @MainActor in
            defer { chat.importing = false }
            do {
                let items = try await read()
                guard supportsImages || !items.contains(where: \.isImage) else {
                    throw CloudError("请切换到支持图片的模型后再添加。")
                }
                try chat.add(items)
            } catch { problem = error.localizedDescription }
        }
    }
}

struct DraftStrip: View {
    let chat: Chat
    @Environment(\.dynamicTypeSize) private var typeSize

    private var count: Int {
        chat.attachments.count + (chat.skill == nil ? 0 : 1) + (chat.plan ? 1 : 0)
    }

    var body: some View {
        Group {
            if typeSize.isAccessibilitySize {
                if count == 1 {
                    items
                } else {
                    ScrollView {
                        VStack(spacing: 8) { items }
                    }
                    .frame(maxHeight: 180)
                }
            } else {
                ScrollView(.horizontal) {
                    HStack(spacing: 8) { items }
                }
                .scrollIndicators(.hidden)
                .fixedSize(horizontal: false, vertical: true)
            }
        }
        .disabled(chat.busy || chat.importing)
    }

    @ViewBuilder private var items: some View {
        if let skill = chat.skill {
            chip(skill, icon: "square.stack.3d.up") { chat.skill = nil }
        }
        if chat.plan {
            chip("只做计划", icon: "list.bullet.clipboard") { chat.plan = false }
        }
        ForEach(chat.attachments) { item in
            chip(item.name, icon: item.data == nil ? "cloud" : "doc", thumbnail: item.thumbnail) {
                chat.attachments.removeAll { $0.id == item.id }
            }
        }
    }

    private func chip(_ name: String, icon: String, thumbnail: UIImage? = nil,
                      remove: @escaping () -> Void) -> some View {
        HStack(spacing: 8) {
            if let thumbnail {
                Image(uiImage: thumbnail).resizable().scaledToFill().frame(width: 36, height: 36)
                    .clipShape(RoundedRectangle(cornerRadius: 8))
            } else {
                Image(systemName: icon).foregroundStyle(.secondary).dynamicTypeSize(...DynamicTypeSize.xxxLarge)
            }
            if typeSize.isAccessibilitySize {
                Text(verbatim: name).font(.subheadline)
                    .lineLimit(3).truncationMode(.middle)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.vertical, 8)
            } else {
                Text(verbatim: name).font(.subheadline)
                    .lineLimit(1).truncationMode(.middle).frame(maxWidth: 155)
            }
            Button(action: remove) {
                Image(systemName: "xmark.circle.fill").foregroundStyle(.secondary)
                    .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                    .frame(width: 44, height: 44).contentShape(Rectangle())
            }
            .accessibilityLabel("移除\(name)")
        }
        .padding(.leading, thumbnail == nil ? 12 : 4)
        .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 12))
    }
}

private struct SkillPicker: View {
    private struct Choice: Decodable { let name, description: String }
    let chat: Chat
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""

    var body: some View {
        NavigationStack {
            CloudPage {
                try await chat.api.get("skills") as [Choice]
            } content: { skills in
                let matches = skills.filter {
                    query.isEmpty || "\($0.name) \($0.description)".localizedCaseInsensitiveContains(query)
                }
                List(matches, id: \.name) { choice in
                    Button {
                        chat.skill = choice.name
                        dismiss()
                    } label: {
                        VStack(alignment: .leading, spacing: 5) {
                            Text(choice.name).fontWeight(.medium)
                            Text(choice.description).font(.footnote).foregroundStyle(.secondary).lineLimit(3)
                        }
                        .padding(.vertical, 5)
                    }
                }
                .overlay {
                    if matches.isEmpty { ContentUnavailableView("没有可用技能", systemImage: "square.stack.3d.up") }
                }
                .searchable(text: $query, prompt: "搜索技能")
            }
            .navigationTitle("使用技能")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("取消") { dismiss() } }
        }
    }
}

private struct ApprovalPicker: View {
    let chat: Chat
    @Environment(\.dismiss) private var dismiss
    @State private var confirm = false
    @State private var acknowledged = false

    var body: some View {
        NavigationStack {
            List {
                Section {
                    ForEach(ApprovalMode.allCases, id: \.self) { mode in
                        Button {
                            if mode == .fullAuto { confirm = true }
                            else { choose(mode) }
                        } label: {
                            HStack {
                                Label(mode.label, systemImage: mode.icon)
                                Spacer()
                                if chat.approval == mode { Image(systemName: "checkmark") }
                            }
                            .frame(minHeight: 36)
                        }
                    }
                } footer: { Text("随下一条消息保存到当前对话。") }
            }
            .navigationTitle("审批模式")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("取消") { dismiss() } }
            .navigationDestination(isPresented: $confirm) {
                Form {
                    Text("命令和工作区写入将自动执行，可能修改工作区外文件或向外部发送数据。已有拒绝规则仍生效。仅在信任任务和环境时启用。")
                    Toggle("我已了解风险", isOn: $acknowledged)
                    Button("启用完全自主", role: .destructive) { choose(.fullAuto) }.disabled(!acknowledged)
                }
                .navigationTitle("完全自主")
            }
        }
    }

    private func choose(_ mode: ApprovalMode) {
        chat.approvalOverride = mode
        dismiss()
    }
}
