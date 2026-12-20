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

    var detail: String {
        switch self {
        case .ask: "遵循现有审批规则"
        case .safe: "自动读取文件和查看 Git"
        case .workspaceWrite: "工作区内自动读写，命令仍需确认"
        case .fullAuto: "自动批准，拒绝规则仍生效"
        }
    }
}

struct AttachmentMenu: View {
    @Bindable var chat: Chat
    let supportsImages: Bool
    @State private var showPhotos = false
    @State private var showFiles = false
    @State private var photos: [PhotosPickerItem] = []
    @State private var problem: String?
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var choices = false
    @State private var goal = false
    private enum Option { case photos, files, skills, approval }
    @State private var pending: Option?
    @State private var destination: Option?
    private static let compactPanel = PresentationDetent.height(326)
    @State private var panelSize = compactPanel
    private var photoSlots: Int { 10 - chat.attachments.filter(\.isImage).count }
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private func select(_ option: Option) {
        switch option {
        case .photos, .files:
            pending = option
            choices = false
        case .skills, .approval:
            panelSize = .large
            destination = option
        }
    }

    private var trigger: some View {
        Image(systemName: "plus").font(.title3.weight(.medium))
            .rotationEffect(.degrees(choices && !reduceMotion ? 45 : 0))
            .animation(reduceMotion ? nil : .snappy(duration: 0.24), value: choices)
            .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
            .frame(width: 36, height: 36)
            .background(Color.primary.opacity(0.06), in: Circle())
            .frame(width: 44, height: 44).contentShape(Rectangle())
    }

    var body: some View {
        Button {
            panelSize = typeSize >= .xxLarge ? .large : Self.compactPanel
            choices = true
        } label: { trigger }
        .buttonStyle(CloudPress())
        .accessibilityLabel("附件与任务选项")
        .disabled(chat.busy || chat.importing || !chat.ready)
        .sheet(isPresented: $choices, onDismiss: {
            destination = nil
            showPhotos = pending == .photos
            showFiles = pending == .files
            pending = nil
        }) {
            NavigationStack {
                options
                    .toolbar(.hidden, for: .navigationBar)
                    .navigationDestination(item: $destination) { option in
                        if option == .skills {
                            SkillPicker(chat: chat) { choices = false }
                        } else {
                            ApprovalPicker(chat: chat) { choices = false }
                        }
                    }
            }
            .onChange(of: destination) { _, option in
                if option == nil && typeSize < .xxLarge { panelSize = Self.compactPanel }
            }
            .presentationDetents(typeSize >= .xxLarge || destination != nil ? [.large] : [Self.compactPanel, .large],
                                 selection: $panelSize)
            .presentationDragIndicator(.visible)
        }
        .photosPicker(isPresented: $showPhotos, selection: $photos, maxSelectionCount: max(1, photoSlots),
                      selectionBehavior: .ordered, matching: .images)
        .onChange(of: photos) { _, selected in loadPhotos(selected) }
        .fileImporter(isPresented: $showFiles, allowedContentTypes: [.data], allowsMultipleSelection: true,
                      onCompletion: loadFiles)
        .alert("无法添加附件", isPresented: Binding(get: { problem != nil }, set: { _ in problem = nil })) {
            Button("好", role: .cancel) {}
        } message: { Text(problem ?? "") }
    }

    private var options: some View {
        ScrollView {
            VStack(spacing: 12) {
                let layout = typeSize >= .xxLarge ? AnyLayout(VStackLayout(spacing: 10)) : AnyLayout(HStackLayout(spacing: 10))
                layout {
                    shortcut("照片", symbol: "photo.on.rectangle.angled", color: .cloudBlue, option: .photos)
                        .disabled(!supportsImages || photoSlots == 0)
                        .opacity(supportsImages && photoSlots > 0 ? 1 : 0.4)
                    shortcut("文件", symbol: "doc.fill", color: .teal, option: .files)
                    shortcut("技能", symbol: "square.stack.3d.up.fill", color: .indigo, option: .skills)
                }
                if !supportsImages || photoSlots == 0 {
                    Text(!supportsImages ? "当前模型不支持图片" : "已添加 10 张图片")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                let planning = chat.preferences?.workMode == "plan"
                Toggle(isOn: planning ? .constant(true) : $chat.plan) {
                    Label("只做计划", systemImage: "list.bullet.clipboard")
                }
                .tint(.cloudBlue)
                .frame(minHeight: 46)
                .disabled(planning)
                Divider()
                Button { select(.approval) } label: {
                    HStack {
                        let row = typeSize.isAccessibilitySize
                            ? AnyLayout(VStackLayout(alignment: .leading, spacing: 6))
                            : AnyLayout(HStackLayout())
                        row {
                            Label("审批", systemImage: chat.approval.icon)
                            if !typeSize.isAccessibilitySize { Spacer() }
                            Text(chat.approval.label).foregroundStyle(.secondary)
                        }
                        .multilineTextAlignment(.leading)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        Image(systemName: "chevron.right").font(.footnote.bold())
                            .dynamicTypeSize(...DynamicTypeSize.xxxLarge).foregroundStyle(.tertiary)
                    }
                    .frame(minHeight: 46)
                    .contentShape(Rectangle())
                }
                .buttonStyle(CloudPress())
                Divider()
                Button { goal = true } label: {
                    HStack {
                        Label("持久目标", systemImage: "scope")
                        Spacer()
                        if let current = chat.goal, current.open {
                            Text(current.label).foregroundStyle(.secondary)
                        }
                        Image(systemName: "chevron.right").font(.footnote.bold())
                            .dynamicTypeSize(...DynamicTypeSize.xxxLarge).foregroundStyle(.tertiary)
                    }
                    .frame(minHeight: 46)
                    .contentShape(Rectangle())
                }
                .buttonStyle(CloudPress())
                .sheet(isPresented: $goal) {
                    GoalSheet(chat: chat) {
                        goal = false
                        choices = false
                    }
                }
            }
            .padding(.horizontal, 22).padding(.top, 28)
        }
        .scrollBounceBehavior(.basedOnSize)
        .accessibilityAction(.escape) { choices = false }
    }

    private func shortcut(_ title: String, symbol: String, color: Color, option: Option) -> some View {
        let stacked = typeSize >= .xxLarge
        let layout = stacked ? AnyLayout(HStackLayout(spacing: 16)) : AnyLayout(VStackLayout(spacing: 10))
        return Button { select(option) } label: {
            layout {
                Image(systemName: symbol).font(.title2)
                    .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                    .foregroundStyle(color.gradient)
                Text(title).font(.subheadline.weight(.medium))
                if stacked { Spacer() }
            }
            .padding(.horizontal, stacked ? 16 : 4)
            .padding(.vertical, 12)
            .frame(maxWidth: .infinity, minHeight: stacked ? 60 : 88)
            .background(color.opacity(0.09), in: RoundedRectangle(cornerRadius: 20))
        }
        .buttonStyle(CloudPress())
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
            let detail = item.data.map { Int64($0.count).formatted(.byteCount(style: .file)) } ?? "云端引用"
            chip(item.name, icon: item.data == nil ? "cloud" : "doc", thumbnail: item.thumbnail, detail: detail) {
                chat.attachments.removeAll { $0.id == item.id }
            }
        }
    }

    private func chip(_ name: String, icon: String, thumbnail: UIImage? = nil, detail: String? = nil,
                      remove: @escaping () -> Void) -> some View {
        HStack(spacing: 8) {
            if let thumbnail {
                Image(uiImage: thumbnail).resizable().scaledToFill().frame(width: 36, height: 36)
                    .clipShape(RoundedRectangle(cornerRadius: 8))
            } else {
                Image(systemName: icon).foregroundStyle(Color.cloudBlue).dynamicTypeSize(...DynamicTypeSize.xxxLarge)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: name).font(.subheadline)
                    .lineLimit(typeSize.isAccessibilitySize ? 2 : 1).truncationMode(.middle)
                    .fixedSize(horizontal: false, vertical: true)
                if let detail, !typeSize.isAccessibilitySize {
                    Text(detail).font(.caption).foregroundStyle(.secondary)
                }
            }
            .frame(maxWidth: typeSize.isAccessibilitySize ? .infinity : 155, alignment: .leading)
            .padding(.vertical, 6)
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
    let close: () -> Void
    @State private var query = ""
    @State private var creating = false
    @State private var reloadID = UUID()

    var body: some View {
        CloudPage {
            try await chat.api.get("skills") as [Choice]? ?? []
        } content: { skills in
            let matches = skills.filter {
                query.isEmpty || "\($0.name) \($0.description)".localizedCaseInsensitiveContains(query)
            }
            if skills.isEmpty {
                ScrollView {
                    EmptySettings(symbol: "square.stack.3d.up", title: "暂无技能", button: "新建技能") {
                        creating = true
                    }
                }
            } else {
                List(matches, id: \.name) { choice in
                    Button {
                        chat.skill = choice.name
                        close()
                    } label: {
                        HStack {
                            VStack(alignment: .leading, spacing: 5) {
                                Text(choice.name).fontWeight(.medium)
                                Text(choice.description).font(.footnote).foregroundStyle(.secondary)
                            }
                            Spacer()
                            if chat.skill == choice.name {
                                Image(systemName: "checkmark.circle.fill").foregroundStyle(Color.cloudBlue)
                            }
                        }
                        .multilineTextAlignment(.leading)
                        .frame(minHeight: 44)
                        .padding(.vertical, 5)
                    }
                    .accessibilityAddTraits(chat.skill == choice.name ? .isSelected : [])
                }
                .overlay {
                    if matches.isEmpty {
                        ContentUnavailableView.search(text: query)
                    }
                }
                .searchable(text: $query, prompt: "搜索技能")
            }
        }
        .id(reloadID)
        .sheet(isPresented: $creating) {
            NavigationStack {
                SkillEditor(api: chat.api, skill: nil, document: nil, content: "") {
                    creating = false
                    query = ""
                    reloadID = UUID()
                }
            }
        }
        .navigationTitle("使用技能")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(.visible, for: .navigationBar)
        .toolbar { Button("关闭", systemImage: "xmark", action: close) }
    }
}

struct ApprovalPicker: View {
    let chat: Chat
    let close: () -> Void
    @State private var confirm = false
    @State private var acknowledged = false

    var body: some View {
        List {
            Section {
                ForEach(ApprovalMode.allCases, id: \.self) { mode in
                    Button {
                        if mode == .fullAuto { confirm = true }
                        else { choose(mode) }
                    } label: {
                        HStack {
                            Image(systemName: mode.icon).frame(width: 28)
                                .foregroundStyle(Color.cloudBlue).dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                            VStack(alignment: .leading, spacing: 5) {
                                Text(mode.label).fontWeight(.medium)
                                Text(mode.detail).font(.footnote).foregroundStyle(.secondary)
                            }
                            Spacer()
                            if chat.approval == mode {
                                Image(systemName: "checkmark.circle.fill").foregroundStyle(Color.cloudBlue)
                            }
                        }
                        .multilineTextAlignment(.leading)
                        .padding(.vertical, 6)
                    }
                    .accessibilityAddTraits(chat.approval == mode ? .isSelected : [])
                }
            }
        }
        .navigationTitle("审批模式")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar(.visible, for: .navigationBar)
        .toolbar { Button("关闭", systemImage: "xmark", action: close) }
        .navigationDestination(isPresented: $confirm) {
            Form {
                Text("命令和工作区写入将自动执行，可能修改工作区外文件或向外部发送数据。已有拒绝规则仍生效。仅在信任任务和环境时启用。")
                Toggle("我已了解风险", isOn: $acknowledged)
                Button("启用完全自主", role: .destructive) { choose(.fullAuto) }.disabled(!acknowledged)
            }
            .navigationTitle("完全自主")
            .navigationBarTitleDisplayMode(.inline)
            .onDisappear { acknowledged = false }
        }
    }

    private func choose(_ mode: ApprovalMode) {
        chat.approvalOverride = mode
        close()
    }
}
