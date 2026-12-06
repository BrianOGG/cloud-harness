import SwiftUI

struct SettingsView: View {
    let client: APIClient
    @Environment(AppState.self) private var state
    @Environment(\.dismiss) private var dismiss
    @State private var health: Health?
    @State private var error: String?
    @State private var confirmDisconnect = false

    var body: some View {
        NavigationStack {
            Form {
                Section("主机") {
                    LabeledContent("地址", value: client.config.baseURL.absoluteString)
                    LabeledContent("凭据", value: client.config.token.isEmpty ? "未设置" : "已保存在钥匙串")
                    if let health {
                        LabeledContent("状态", value: health.status == "ok" ? "正常" : health.status)
                        if let provider = health.provider, !provider.isEmpty { LabeledContent("模型服务", value: provider) }
                    } else if let error {
                        LabeledContent("状态") { Text(error).foregroundStyle(.red) }
                    } else {
                        LabeledContent("状态") { ProgressView() }
                    }
                }
                Section {
                    Button("断开并清除凭据", role: .destructive) { confirmDisconnect = true }
                } footer: {
                    Text("模型服务、Skills、MCP 等设置请在 Web 或桌面端管理。")
                }
                Section {
                    LabeledContent("版本", value: Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "")
                }
            }
            .navigationTitle("服务连接")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("完成") { dismiss() } } }
            .confirmationDialog("断开这台主机？", isPresented: $confirmDisconnect, titleVisibility: .visible) {
                Button("断开", role: .destructive) { dismiss(); state.disconnect() }
            }
            .task {
                do { health = try await client.health() }
                catch { self.error = errorText(error) }
            }
        }
    }
}
