import AppKit
import SwiftUI

/// Only the bundled helper gets the owner controls, even when a remote
/// address happens to use loopback through a tunnel.
struct DeviceTokens: View {
    private struct Device: Identifiable, Decodable {
        let id, name, scope: String
        let token: String?
        var permission: String {
            switch scope {
            case "client": "客户端"
            case "dispatch": "派发"
            case "approve": "审批"
            default: scope
            }
        }
    }
    let api: APIClient
    @State private var devices: [Device] = []
    @State private var name = ""
    @State private var scope = "client"
    @State private var issued: Device?
    @State private var revoking: Device?
    @State private var error: String?
    @State private var busy = false

    var body: some View {
        SettingsCard {
            SettingsSectionTitle("本机设备令牌", detail: "每台设备单独授权。将派发令牌交给主 Bot，将审批令牌保留在确认任务的客户端。")
            if let error { SettingsBanner(kind: .error, text: error) }
            if let issued, let token = issued.token {
                HStack {
                    Text(issued.name + " · " + issued.permission + "令牌仅可复制一次")
                    Spacer()
                    Button("复制令牌") {
                        if copyConnectionToken(token) { self.issued = nil }
                        else { error = "无法写入剪贴板，请重试。" }
                    }.buttonStyle(.borderedProminent)
                    Button("关闭") { self.issued = nil }
                }
            } else {
                HStack {
                    TextField("设备名称", text: $name)
                    Picker("权限", selection: $scope) {
                        Text("客户端").tag("client")
                        Text("派发").tag("dispatch")
                        Text("审批").tag("approve")
                    }.frame(width: 160)
                    Button("生成令牌") {
                        perform {
                            issued = try await api.post("/v1/devices", ["name": name, "scope": scope])
                            name = ""
                        }
                    }.disabled(name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            ForEach(devices) { device in
                HStack {
                    Text(device.name).lineLimit(1)
                    Text(device.permission).foregroundStyle(.secondary)
                    Spacer()
                    Button("撤销", role: .destructive) { revoking = device }
                }
            }
        }
        .disabled(busy)
        .onAppear { perform {} }
        .onDisappear { issued = nil }
        .deleteConfirmation({ "撤销“" + $0.name + "”的令牌？" },
                            message: "使用此令牌的设备将失去访问权限。", item: $revoking) { device in
            perform {
                try await api.run("DELETE", "/v1/devices/" + APIClient.escape(device.id))
                if issued?.id == device.id { issued = nil }
            }
        }
    }

    private func perform(_ work: @escaping @MainActor () async throws -> Void) {
        guard !busy, api.local else { return }
        busy = true
        error = nil
        Task {
            defer { busy = false }
            do {
                try await work()
                devices = try await api.get("/v1/devices")
            } catch { self.error = WorkspaceStore.hostError(error) }
        }
    }
}

@MainActor
func copyConnectionToken(_ token: String) -> Bool {
    let board = NSPasteboard.general
    board.prepareForNewContents(with: .currentHostOnly)
    let item = NSPasteboardItem()
    item.setData(Data(), forType: .init("org.nspasteboard.ConcealedType"))
    guard item.setString(token, forType: .string), board.writeObjects([item]) else { return false }
    let revision = board.changeCount
    DispatchQueue.main.asyncAfter(deadline: .now() + 60) {
        if board.changeCount == revision { board.clearContents() }
    }
    return true
}
