import AppKit
@preconcurrency import UserNotifications

/// System notifications for runs that finish or block while the app is in the background.
@MainActor
enum Attention {
    static func post(_ title: String, _ body: String) {
        guard !NSApp.isActive, Bundle.main.bundleIdentifier != nil else { return }
        UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound]) { granted, _ in
            guard granted else { return }
            let content = UNMutableNotificationContent()
            content.title = title
            content.body = body
            content.sound = .default
            UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: UUID().uuidString, content: content, trigger: nil))
        }
        NSApp.requestUserAttention(.informationalRequest)
    }
}
