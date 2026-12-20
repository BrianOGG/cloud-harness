import AppKit
import SwiftUI

/// The SwiftUI workspace hosted in the AppKit window.
@MainActor
final class NativeWorkspace {
    let store: WorkspaceStore
    let contentView: NSView
    private var live = true
    private let makeWorkbench: () -> WebWorkbench
    private var workbench: WebWorkbench?

    init(origin: HelperOrigin, token: String, workspace: URL) {
        makeWorkbench = { WebWorkbench(origin: origin, token: token) }
        NativeSettings.register()
        RunsFeature.register()
        store = WorkspaceStore(api: APIClient(origin: origin.url, token: token), workspace: workspace)
        WorkspacePanels.register(store)
        let host = NSHostingView(rootView: RootView(store: store))
        host.sizingOptions = []
        host.sceneBridgingOptions = [.toolbars, .title]
        contentView = host
    }

    var commandsAvailable: Bool { live }

    func showWebWorkbench() {
        guard live else { return }
        if workbench == nil { workbench = makeWorkbench() }
        workbench?.present()
    }

    func detach() {
        workbench?.detach()
        workbench = nil
        live = false
        NativeSettings.close(for: store)
        store.shutdown()
    }

    func activated() {
        guard live else { return }
        Task { await store.reloadSessions() }
    }

    func performCommand(_ command: String) {
        guard live else { return }
        NotificationCenter.default.post(name: .nativeCommand, object: command)
    }
}
