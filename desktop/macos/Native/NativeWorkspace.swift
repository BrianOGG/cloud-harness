import AppKit
import SwiftUI

/// What the app delegate needs from the content of a workspace window.
@MainActor
protocol WorkspaceSurface: AnyObject {
    var contentView: NSView { get }
    var commandsAvailable: Bool { get }
    var smokeStage: String { get }
    func detach()
    func activated()
    func performCommand(_ command: String)
}

extension WorkspacePage: WorkspaceSurface {
    var contentView: NSView { view }
}

/// The SwiftUI workspace hosted in the AppKit window.
@MainActor
final class NativeWorkspace: WorkspaceSurface {
    let store: WorkspaceStore
    let contentView: NSView
    let smokeStage = "原生界面"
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
