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
                    let layout = typeSize.isAccessibilitySize ? AnyLayout(VStackLayout(alignment: .leading, spacing: 12))
                                                             : AnyLayout(HStackLayout(spacing: 14))
                    layout {
                        HarnessMark(size: 42)
                        VStack(alignment: .leading, spacing: 4) {
                            Text("Cloud Harness").font(.headline)
                            Text(verbatim: api.connection.endpoint.absoluteString)
                                .font(.footnote).foregroundStyle(.secondary)
                                .lineLimit(2).truncationMode(.middle).minimumScaleFactor(0.7)
                                .dynamicTypeSize(...DynamicTypeSize.accessibility1)
                                .textSelection(.enabled)
                        }
                    }
                    .padding(.vertical, 7)
                }
                Section("模型") {
                    NavigationLink { ProvidersPage(api: api) } label: {
                        SettingsLabel("模型服务", "cpu", .blue)
                    }
                    NavigationLink { RolesPage(api: api) } label: {
                        SettingsLabel("模型角色", "arrow.triangle.branch", .indigo)
                    }
                }
                Section("工作区") {
                    NavigationLink { MemoriesPage(api: api) } label: {
                        SettingsLabel("记忆", "brain", .purple)
                    }
                    NavigationLink { MCPPage(api: api) } label: {
                        SettingsLabel("MCP 服务", "cable.connector", .teal)
                    }
                    NavigationLink { SkillsPage(api: api) } label: {
                        SettingsLabel("技能", "square.stack.3d.up", .orange)
                    }
                }
                Section {
                    NavigationLink { UsagePage(api: api) } label: {
                        SettingsLabel("用量", "chart.bar.fill", .green)
                    }
                }
                Section {
                    Button("断开云端连接", systemImage: "power", role: .destructive) { confirm = true }
                    if let error { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle("设置")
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
    let color: Color

    init(_ title: String, _ symbol: String, _ color: Color) {
        self.title = title
        self.symbol = symbol
        self.color = color
    }

    var body: some View {
        Label {
            Text(title)
        } icon: {
            Image(systemName: symbol)
                .font(.system(size: 16, weight: .medium))
                .foregroundStyle(color)
                .frame(width: 30, height: 30)
                .background(color.opacity(0.13), in: RoundedRectangle(cornerRadius: 8))
        }
        .frame(minHeight: 36)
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
                    Button("重新加载") { requestID = UUID() }.buttonStyle(.bordered)
                }
            } else {
                ProgressView("正在加载…")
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
            .overlay { if action.busy { ProgressView().padding().background(.regularMaterial, in: Circle()) } }
            .alert("操作失败", isPresented: Binding(
                get: { action.failure != nil }, set: { if !$0 { action.failure = nil } }
            )) { Button("好", role: .cancel) {} } message: { Text(action.failure ?? "") }
    }
}
