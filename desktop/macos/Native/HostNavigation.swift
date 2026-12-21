import SwiftUI

struct HostNavigation: View {
    let store: WorkspaceStore
    private var app: DesktopApp? { NSApp.delegate as? DesktopApp }

    var body: some View {
        VStack(spacing: 2) {
            Menu {
                ForEach(store.hosts.known) { host in
                    Button {
                        if store.isBot { app?.showAssistant(from: store, host: host) }
                        else { app?.present(host) }
                    } label: {
                        if store.host.id == host.id { Label(host.label, systemImage: "checkmark") }
                        else { Text(host.label) }
                    }
                }
                Divider()
                Button("主机与 Bot 设置…") { store.showSettings(pane: NativeSettings.hosts) }
                if !store.isBot { Button("打开本地项目…") { app?.chooseWorkspace() } }
            } label: {
                Label(store.host.label, systemImage: store.api.local ? "desktopcomputer" : "server.rack")
                    .lineLimit(1).truncationMode(.middle)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .menuStyle(.borderlessButton)
            .help(store.isBot ? "查看其他主机上的 Bot 话题" : "切换开发主机")
            Button {
                if store.isBot { app?.returnToDevelopment() }
                else { app?.showAssistant(from: store) }
            } label: {
                Label(store.isBot ? "返回开发工作台" : "日常助手", systemImage: store.isBot ? "chevron.left" : "bubble.left.and.text.bubble.right")
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .frame(height: 30)
                    .contentShape(Rectangle())
            }
            .buttonStyle(NativeQuietButtonStyle())
        }
        .font(.system(size: 14, weight: .medium))
        .padding(.horizontal, 6)
    }
}
