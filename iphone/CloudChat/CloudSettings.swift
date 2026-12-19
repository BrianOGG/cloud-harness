import SwiftUI

struct CloudSettings: View {
    let api: CloudAPI
    let disconnect: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var confirm = false
    @State private var error: String?
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        NavigationStack {
            List {
                Section {
                    HStack(spacing: 14) {
                        if !typeSize.isAccessibilitySize {
                            HarnessMark(size: 48)
                                .foregroundStyle(Color.cloudPaper)
                                .background(Color.primary, in: RoundedRectangle(cornerRadius: 14))
                                .accessibilityHidden(true)
                        }
                        VStack(alignment: .leading, spacing: 4) {
                            if !typeSize.isAccessibilitySize {
                                Text("Cloud Harness").font(.title3.bold()).accessibilityAddTraits(.isHeader)
                            }
                            Text(verbatim: api.connection.endpoint.absoluteString)
                                .font(.footnote).foregroundStyle(.secondary)
                                .lineLimit(typeSize.isAccessibilitySize ? nil : 2).truncationMode(.middle)
                                .textSelection(.enabled)
                        }
                        Spacer(minLength: 0)
                        CopyControl(label: "复制服务地址", value: api.connection.endpoint.absoluteString)
                    }
                    .padding(.vertical, 7)
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets(top: 0, leading: 4, bottom: 0, trailing: 4))
                }
                Section {
                    NavigationLink { ProvidersPage(api: api) } label: {
                        SettingsLabel("模型服务", "cpu")
                    }
                    NavigationLink { RolesPage(api: api) } label: {
                        SettingsLabel("模型角色", "arrow.triangle.branch")
                    }
                    NavigationLink { UsagePage(api: api) } label: {
                        SettingsLabel("用量", "chart.bar")
                    }
                }
                Section {
                    NavigationLink { MemoriesPage(api: api) } label: {
                        SettingsLabel("记忆", "brain")
                    }
                    NavigationLink { MCPPage(api: api) } label: {
                        SettingsLabel("MCP 服务", "cable.connector")
                    }
                    NavigationLink { SkillsPage(api: api) } label: {
                        SettingsLabel("技能", "square.stack.3d.up")
                    }
                }
                Section {
                    Button(role: .destructive) { confirm = true } label: {
                        Text("断开云端连接").frame(maxWidth: .infinity, minHeight: 34)
                    }
                    if let error { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle("设置")
            .navigationBarTitleDisplayMode(.inline)
            .listSectionSpacing(16)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } }
            }
            .confirmationDialog("移除本机保存的令牌？云端任务会继续运行。", isPresented: $confirm, titleVisibility: .visible) {
                Button("断开连接", role: .destructive) {
                    do {
                        try Connection.forget()
                        dismiss()
                        disconnect()
                    } catch { self.error = error.localizedDescription }
                }
            }
        }
    }
}

struct CancelEdit: View {
    let dirty: Bool
    @Environment(\.dismiss) private var dismiss
    @State private var confirm = false

    var body: some View {
        Button("取消") {
            if dirty { confirm = true }
            else { dismiss() }
        }
        .confirmationDialog("放弃未保存的修改？", isPresented: $confirm, titleVisibility: .visible) {
            Button("放弃修改", role: .destructive) { dismiss() }
            Button("继续编辑", role: .cancel) {}
        }
    }
}

private struct SettingsLabel: View {
    let title: String
    let symbol: String
    @Environment(\.dynamicTypeSize) private var typeSize
    init(_ title: String, _ symbol: String) {
        self.title = title
        self.symbol = symbol
    }

    var body: some View {
        HStack(spacing: 12) {
            if !typeSize.isAccessibilitySize {
                Image(systemName: symbol)
                    .font(.body.weight(.medium))
                    .foregroundStyle(Color.cloudBlue)
                    .frame(width: 32, height: 32)
                    .background(Color.cloudBlue.opacity(0.08), in: RoundedRectangle(cornerRadius: 10))
                    .accessibilityHidden(true)
            }
            Text(title)
        }
        .frame(minHeight: 36)
    }
}

struct EmptySettings: View {
    let symbol: String
    let title: String
    var button: String?
    var action: (() -> Void)?

    var body: some View {
        VStack(spacing: 12) {
            ZStack {
                ForEach([-1, 1], id: \.self) { side in
                    RoundedRectangle(cornerRadius: 17)
                        .fill(Color.cloudBlue.opacity(0.09))
                        .rotationEffect(.degrees(Double(side) * 16))
                        .offset(x: CGFloat(side) * 17, y: 6)
                }
                RoundedRectangle(cornerRadius: 17)
                    .fill(Color.cloudPaper)
                    .shadow(color: Color.cloudBlue.opacity(0.12), radius: 8, y: 4)
                Image(systemName: symbol)
                    .font(.system(size: 28, weight: .medium))
                    .foregroundStyle(Color.cloudBlue.gradient)
            }
            .frame(width: 64, height: 64)
            .padding(.bottom, 14)
            .accessibilityHidden(true)
            if let button, let action {
                Button(action: action) {
                    Label(button, systemImage: "plus").font(.callout.weight(.medium))
                        .padding(.horizontal, 20).padding(.vertical, 10).frame(minHeight: 44)
                        .foregroundStyle(Color.cloudPaper)
                        .background(Color.primary, in: Capsule())
                }
                .buttonStyle(CloudPress())
            } else {
                Text(title).font(.headline).foregroundStyle(.secondary)
            }
        }
        .multilineTextAlignment(.center)
        .frame(maxWidth: .infinity)
        .padding(.vertical, 36)
        .listRowBackground(Color.clear)
    }
}

struct CloudPage<Value, Content: View>: View {
    let load: () async throws -> Value
    @ViewBuilder let content: (Value) -> Content
    @State private var value: Value?
    @State private var error: String?
    @State private var requestID = UUID()

    var body: some View {
        Group {
            if let value {
                content(value)
            } else if let error {
                ContentUnavailableView {
                    Label("暂时无法加载", systemImage: "icloud.slash")
                } description: {
                    Text(error)
                } actions: {
                    Button("重新加载", systemImage: "arrow.clockwise") { requestID = UUID() }
                        .buttonStyle(.bordered).controlSize(.large).tint(.cloudBlue)
                }
            } else {
                CloudLoading(title: "正在加载…")
            }
        }
        .task(id: requestID) {
            guard value == nil else { return }
            error = nil
            do {
                let result = try await load()
                try Task.checkCancellation()
                value = result
            } catch {
                if !Task.isCancelled { self.error = error.localizedDescription }
            }
        }
    }
}

// Keep the editor open on a failed write so the user can correct it or copy their draft.
@MainActor @Observable
final class SettingsAction {
    private(set) var busy = false
    var failure: String?

    func run(_ operation: @escaping @MainActor () async throws -> Void) {
        guard !busy else { return }
        busy = true
        failure = nil
        Task {
            defer { busy = false }
            do { try await operation() }
            catch { failure = error.localizedDescription }
        }
    }
}

extension View {
    func settingsAction(_ action: SettingsAction) -> some View {
        disabled(action.busy)
            .interactiveDismissDisabled(action.busy)
            .overlay {
                if action.busy {
                    CloudWave(active: true).frame(width: 44, height: 36).padding()
                        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 22))
                        .accessibilityHidden(false)
                        .accessibilityElement(children: .ignore)
                        .accessibilityLabel("正在处理")
                }
            }
            .alert("操作失败", isPresented: Binding(
                get: { action.failure != nil }, set: { if !$0 { action.failure = nil } }
            )) { Button("好", role: .cancel) {} } message: { Text(action.failure ?? "") }
    }
}
