import SwiftUI

struct SettingsView: View {
    let client: APIClient
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            List {
                Section("模型") {
                    link("模型服务", "server.rack", "接入服务、启用模型、设置默认模型") { ProvidersView(client: client) }
                    link("角色路由", "arrow.triangle.branch", "为执行、快速和规划任务指定模型") { ModelRolesView(client: client) }
                    link("模型用量", "chart.bar", "Token、调用次数和预估费用") { UsageView(client: client) }
                }
                Section("主机") {
                    link("观测", "waveform.path.ecg", "运行统计和环境诊断") { ObservabilityView(client: client) }
                    link("服务连接", "network", client.config.baseURL.absoluteString) { ConnectionView(client: client) }
                }
                Section {
                    LabeledContent("版本", value: Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "")
                } footer: {
                    Text("记忆中心、Skills、MCP 服务和任务中心请在 Web 或桌面端管理。")
                }
            }
            .navigationTitle("设置")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } } }
        }
    }

    private func link<Destination: View>(
        _ title: String, _ icon: String, _ detail: String, @ViewBuilder destination: @escaping () -> Destination
    ) -> some View {
        NavigationLink(destination: destination) {
            Label {
                VStack(alignment: .leading, spacing: 2) {
                    Text(title)
                    Text(detail).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                }
            } icon: {
                Image(systemName: icon)
            }
        }
        .accessibilityIdentifier("settings-" + title)
    }
}

/// Loading, failure and retry for a settings page that reads one value.
struct Loadable<Value, Content: View>: View {
    let value: Value?
    let error: String?
    let retry: () async -> Void
    @ViewBuilder let content: (Value) -> Content

    var body: some View {
        if let value {
            content(value)
        } else if let error {
            ContentUnavailableView {
                Label("加载失败", systemImage: "exclamationmark.triangle")
            } description: {
                Text(error)
            } actions: {
                Button("重试") { Task { await retry() } }
            }
        } else {
            ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}
