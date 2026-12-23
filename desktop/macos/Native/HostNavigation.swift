import SwiftUI

struct HostNavigation: View {
    let store: WorkspaceStore
    let workspaceLabels: [String: String]
    let selectedGroup: String
    private var app: DesktopApp? { NSApp.delegate as? DesktopApp }

    var body: some View {
        VStack(spacing: 2) {
            Menu {
                ForEach(store.hosts.known) { host in
                    Button {
                        if store.isBot { app?.showAssistant(from: store, host: host) }
                        else { app?.present(host) }
                    } label: {
                        if store.host.id == host.id { Label(host.sidebarLabel(in: workspaceLabels), systemImage: "checkmark") }
                        else { Text(host.sidebarLabel(in: workspaceLabels)) }
                    }
                }
                Divider()
                Button("主机与 Bot 设置…") { store.showSettings(pane: NativeSettings.hosts) }
                if !store.isBot { Button("打开本地项目…") { app?.chooseWorkspace() } }
            } label: {
                navigationLabel("主机：" + store.host.sidebarLabel(in: workspaceLabels, group: selectedGroup),
                                symbol: store.api.local ? "desktopcomputer" : "server.rack", menu: true)
            }
            .menuStyle(.button)
            .menuIndicator(.hidden)
            .buttonStyle(NativeQuietButtonStyle())
            .help(store.isBot ? "查看其他主机上的 Bot 话题" : "切换开发主机")
            Button {
                if store.isBot { app?.returnToDevelopment() }
                else { app?.showAssistant(from: store) }
            } label: {
                navigationLabel(store.isBot ? "返回开发工作台" : "日常助手",
                                symbol: store.isBot ? "chevron.left" : "bubble.left.and.text.bubble.right")
            }
            .buttonStyle(NativeQuietButtonStyle())
        }
    }

    private func navigationLabel(_ title: String, symbol: String, menu: Bool = false) -> some View {
        HStack(spacing: 8) {
            Image(systemName: symbol).font(.system(size: 13)).frame(width: 20)
            Text(title).font(.system(size: 14, weight: .medium))
                .foregroundStyle(Color.primary).lineLimit(1).truncationMode(.middle)
            Spacer(minLength: 0)
            if menu { Image(systemName: "chevron.down").font(.caption.weight(.medium)) }
        }
        .padding(.horizontal, 10)
        .frame(height: 32)
        .contentShape(Rectangle())
    }
}
