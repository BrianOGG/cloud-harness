import SwiftUI

@main
struct CloudHarnessApp: App {
    @State private var state = AppState()

    var body: some Scene {
        WindowGroup {
            Group {
                if let client = state.client {
                    SessionListView(client: client)
                        .id(client.config.baseURL)
                } else {
                    ConnectView()
                }
            }
            .environment(state)
        }
    }
}
