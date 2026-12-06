import AppKit
import WebKit
import Darwin

struct CheckFailed: Error, CustomStringConvertible {
    let description: String
    init(_ message: String) { description = message }
}

@MainActor
func expect(_ message: String, _ condition: () -> Bool) throws {
    if !condition() { throw CheckFailed(message) }
}

@MainActor
func waitFor(_ message: String, _ condition: () -> Bool) async throws {
    let deadline = Date().addingTimeInterval(12)
    while !condition() {
        if Date() > deadline { throw CheckFailed("Timed out: " + message) }
        try await Task.sleep(nanoseconds: 25_000_000)
    }
}

@MainActor
func descendants(_ view: NSView) -> [NSView] { [view] + view.subviews.flatMap(descendants) }

@MainActor
func smoke() async throws {
    guard CommandLine.arguments.count == 3, let origin = HelperOrigin(CommandLine.arguments[1], requestedPort: 0),
          let second = HelperOrigin(CommandLine.arguments[2], requestedPort: 0)
    else { throw CheckFailed("Expected a numeric loopback fixture URL") }
    let base = origin.url.absoluteString
    let other = second.url.absoluteString
    let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 640, height: 460),
                          styleMask: [.titled], backing: .buffered, defer: false)
    window.makeKeyAndOrderFront(nil)
    let browser = BrowserWindow(closed: {})
    browser.present()
    guard let browserWindow = browser.view.window, let content = browserWindow.contentView
    else { throw CheckFailed("Missing separate browser window") }
    let config = browser.view.configuration
    try expect("WebKit state must be isolated") {
        window !== browserWindow && !config.websiteDataStore.isPersistent
        && config.userContentController.userScripts.isEmpty
    }
    let controls = descendants(content)
    guard let address = controls.compactMap({ $0 as? NSTextField }).first(where: { $0.isEditable }),
          let submit = address.action else { throw CheckFailed("Missing address bar") }
    func enter(_ text: String) {
        address.stringValue = text
        NSApp.sendAction(submit, to: address.target, from: address)
    }
    func press(_ title: String) throws {
        guard let button = controls.compactMap({ $0 as? NSButton }).first(where: { $0.toolTip == title }),
              button.isEnabled else { throw CheckFailed("Unavailable button: " + title) }
        button.performClick(nil)
    }
    func at(_ path: String, title: String, source: String) -> Bool {
        !browser.view.isLoading && browser.view.url?.path == path && browserWindow.title == title
            && controls.compactMap({ $0 as? NSTextField }).contains { $0.stringValue == "来源 " + source }
    }

    enter(base + "/ui/")
    try await waitFor("same-origin preview without workspace credentials, bridge, scripts, cookies or storage") {
        at("/ui", title: "Isolated preview", source: base) || at("/ui/", title: "Isolated preview", source: base)
    }
    enter(base + "/redirect")
    try await waitFor("follow redirect and update address") {
        at("/second", title: "Second page 1", source: other) && address.stringValue == other + "/second"
    }
    try expect("Capture native browser window") { DesktopSmoke.capture("14-local-browser", window: browserWindow) }
    try press("后退")
    try await waitFor("go back") { browserWindow.title == "Isolated preview" && !browser.view.isLoading }
    try press("前进")
    try await waitFor("go forward") {
        browser.view.url?.path == "/second" && browserWindow.title.hasPrefix("Second page ") && !browser.view.isLoading
    }
    let previous = browserWindow.title
    try press("重新加载")
    try await waitFor("reload the committed page") {
        !browser.view.isLoading && browserWindow.title.hasPrefix("Second page ") && browserWindow.title != previous
    }
    enter("file:///")
    try expect("Invalid scheme stays on the current page and displays an error") {
        browser.view.url?.path == "/second" && controls.compactMap({ $0 as? NSTextField }).contains {
            $0.stringValue.contains("请输入 HTTP")
        }
    }
    enter(base + "/missing")
    try await waitFor("HTTP error is displayed and the address can open externally") {
        !browser.view.isLoading && controls.compactMap({ $0 as? NSTextField }).contains { $0.stringValue == "网页返回 HTTP 404" }
        && controls.compactMap({ $0 as? NSButton }).contains { $0.isEnabled && $0.toolTip == "在系统浏览器打开 " + base + "/missing" }
    }
    print("PASS: isolated WKWebView without scripts or persistent storage; local navigation, redirect, title, origin, back/forward, reload and invalid address")
}

MainActor.assumeIsolated {
    let app = NSApplication.shared
    app.setActivationPolicy(.regular)
    if let theme = DesktopSmoke.requestedTheme {
        app.appearance = NSAppearance(named: theme == "dark" ? .darkAqua : .aqua)
    }
    Task { @MainActor in
        do { try await smoke(); exit(0) }
        catch { FileHandle.standardError.write(Data(("FAIL: \(error)\n").utf8)); exit(1) }
    }
    app.run()
}
