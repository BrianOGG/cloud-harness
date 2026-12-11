import AppKit
import SwiftUI

/// The SwiftUI workspace hosted in the AppKit window.
@MainActor
final class NativeWorkspace {
    let store: WorkspaceStore
    let contentView: NSView
    private var live = true

    init(origin: HelperOrigin, token: String, workspace: URL) {
        NativeSettings.register()
        RunsFeature.register()
        store = WorkspaceStore(api: APIClient(origin: origin.url, token: token), workspace: workspace)
        WorkspacePanels.register(store)
        let host = NSHostingView(rootView: RootView(store: store))
        host.sceneBridgingOptions = [.toolbars, .title]
        contentView = host
    }

    var commandsAvailable: Bool { live }
    var hasSessionSelection: Bool { store.selection != nil }

    func detach() {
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
