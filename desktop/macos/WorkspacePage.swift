import AppKit
import WebKit

@MainActor
final class WorkspacePage: NSObject, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler, WKScriptMessageHandlerWithReply {
    let view: WKWebView
    private let origin: HelperOrigin
    private let failed: (String) -> Void
    private let running: () -> Bool
    private let onTheme: (String) -> Void
    private let openBrowser: () -> Void
    private let smokeSuccess: (() -> Void)?
    private(set) var smokeStage = "加载页面"
    private var live = true
    private var initialThemeScript: WKUserScript?

    init(origin: HelperOrigin, token: String, theme: String?, onTheme: @escaping (String) -> Void,
         openBrowser: @escaping () -> Void, running: @escaping () -> Bool,
         smokeSuccess: (() -> Void)?, failed: @escaping (String) -> Void) {
        self.origin = origin
        self.running = running
        self.onTheme = onTheme
        self.openBrowser = openBrowser
        self.failed = failed
        self.smokeSuccess = smokeSuccess
        let config = WKWebViewConfiguration()
        if smokeSuccess != nil { config.websiteDataStore = .nonPersistent() }
        let scripts = config.userContentController
        // The origin is a validated numeric loopback address; the token is hex.
        let guardUI = """
            if (window.top === window && location.origin === '\(origin.url.absoluteString)' &&
                (location.pathname === '/ui' || location.pathname === '/ui/'))
            """
        scripts.addUserScript(WKUserScript(source: """
            \(guardUI) Object.defineProperty(window, '__cloudHarnessDesktopToken', {
                value: '\(token)', enumerable: false, writable: false, configurable: false
            });
            """, injectionTime: .atDocumentStart, forMainFrameOnly: true))
        if let theme, ["system", "dark", "light"].contains(theme) {
            let script = WKUserScript(source: guardUI + " window.__cloudHarnessTheme = '\(theme)';",
                                      injectionTime: .atDocumentStart, forMainFrameOnly: true)
            initialThemeScript = script
            scripts.addUserScript(script)
        }
        if smokeSuccess != nil {
            scripts.addUserScript(WKUserScript(source: guardUI + DesktopSmoke.bootstrap,
                                               injectionTime: .atDocumentStart, forMainFrameOnly: true))
        }
        view = WKWebView(frame: .zero, configuration: config)
        super.init()
        scripts.add(self, name: "workspaceTheme")
        scripts.add(self, name: "workspaceBrowser")
        scripts.addScriptMessageHandler(self, contentWorld: .page, name: "workspaceExecutable")
        view.navigationDelegate = self
        view.uiDelegate = self
        view.allowsLinkPreview = false
        view.load(URLRequest(url: URL(string: "/ui/", relativeTo: origin.url)!.absoluteURL,
                             cachePolicy: .reloadIgnoringLocalCacheData))
    }

    func detach() {
        live = false
        view.configuration.userContentController.removeScriptMessageHandler(forName: "workspaceTheme")
        view.configuration.userContentController.removeScriptMessageHandler(forName: "workspaceBrowser")
        view.configuration.userContentController.removeScriptMessageHandler(forName: "workspaceExecutable", contentWorld: .page)
        view.configuration.userContentController.removeAllUserScripts()
        view.stopLoading()
        view.navigationDelegate = nil
        view.uiDelegate = nil
        view.removeFromSuperview()
    }

    func activated() {
        guard live, running(), origin.owns(view.url) else { return }
        view.evaluateJavaScript("window.dispatchEvent(new Event('focus'))", completionHandler: nil)
    }

    private func isWorkspaceUI(_ url: URL?) -> Bool {
        origin.owns(url) && (url?.path == "/ui" || url?.path == "/ui/")
    }

    var commandsAvailable: Bool {
        live && running() && !view.isLoading && isWorkspaceUI(view.url)
    }

    func performCommand(_ command: String) {
        guard commandsAvailable, ["settings", "new-chat", "sidebar"].contains(command) else { return }
        view.evaluateJavaScript("window.dispatchEvent(new CustomEvent('workspace-command', {detail:'\(command)'}))",
                                completionHandler: nil)
    }

    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        guard live, running(), trusted(message.frameInfo), isWorkspaceUI(message.frameInfo.request.url),
              let value = message.body as? String else { return }
        if message.name == "workspaceBrowser" {
            if value == "open" { openBrowser() }
            return
        }
        guard message.name == "workspaceTheme", ["system", "light", "dark"].contains(value) else { return }
        // The page has persisted the initial app-wide choice in this origin.
        // A reload now reads the user's latest change, not the launch value.
        if let initialThemeScript {
            let kept = userContentController.userScripts.filter { $0.source != initialThemeScript.source }
            userContentController.removeAllUserScripts()
            for script in kept { userContentController.addUserScript(script) }
            self.initialThemeScript = nil
        }
        onTheme(value)
    }

    // The MCP form asks for a local server executable. Only the path the
    // user picked goes back to the page; nothing is read or run here.
    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage,
                               replyHandler: @escaping (Any?, String?) -> Void) {
        guard live, running(), message.name == "workspaceExecutable", trusted(message.frameInfo),
              isWorkspaceUI(message.frameInfo.request.url), let window = view.window,
              window.attachedSheet == nil else { replyHandler(nil, nil); return }
        let panel = NSOpenPanel()
        panel.title = "选择 MCP 服务的可执行文件"
        panel.message = "选择本地 MCP 服务的可执行文件，例如 npx、uvx 或服务自带的程序。"
        panel.prompt = "选择"
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = false
        panel.resolvesAliases = true
        panel.showsHiddenFiles = true
        panel.treatsFilePackagesAsDirectories = true
        // Finder hides /opt and /usr; start where the current choice or Homebrew lives.
        let current = (message.body as? String).flatMap { $0.hasPrefix("/") ? URL(fileURLWithPath: $0) : nil }
        let start = [current?.deletingLastPathComponent().path, "/opt/homebrew/bin", "/usr/local/bin"]
            .compactMap { $0 }.first { FileManager.default.fileExists(atPath: $0) }
        if let start { panel.directoryURL = URL(fileURLWithPath: start, isDirectory: true) }
        panel.beginSheetModal(for: window) { [weak self] response in
            guard let self, self.live, response == .OK, let url = panel.url else { replyHandler(nil, nil); return }
            guard FileManager.default.isExecutableFile(atPath: url.path) else {
                let alert = NSAlert()
                alert.messageText = "所选文件不可执行"
                alert.informativeText = "「\(url.lastPathComponent)」没有执行权限，不能作为 MCP 服务启动。"
                alert.beginSheetModal(for: window) { _ in replyHandler(nil, nil) }
                return
            }
            replyHandler(url.path, nil)
        }
    }

    private func trusted(_ frame: WKFrameInfo) -> Bool {
        let securityOrigin = frame.securityOrigin
        return frame.isMainFrame && securityOrigin.protocol == "http"
            && securityOrigin.host == "127.0.0.1" && securityOrigin.port == origin.port
    }

    private func isOAuthLaunch(_ url: URL) -> Bool {
        guard origin.owns(url), let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              parts.percentEncodedPath == "/v1/mcp/oauth/launch", parts.fragment == nil,
              let items = parts.queryItems, items.count == 1, items[0].name == "ticket",
              let ticket = items[0].value, !ticket.isEmpty else { return false }
        return true
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard live, running(), let url = action.request.url else { decisionHandler(.cancel); return }
        if origin.owns(url) {
            if url.path == "/v1/mcp/oauth/launch" {
                decisionHandler(.cancel)
                if trusted(action.sourceFrame), action.targetFrame?.isMainFrame != false,
                   action.request.httpMethod == "GET", isOAuthLaunch(url) {
                    NSWorkspace.shared.open(url)
                }
                return
            }
            // A same-origin target=_blank stays in the single workspace window.
            if action.targetFrame == nil {
                decisionHandler(.cancel)
                if trusted(action.sourceFrame) { webView.load(action.request) }
            } else {
                decisionHandler(.allow)
            }
            return
        }
        decisionHandler(.cancel)
        guard trusted(action.sourceFrame), action.targetFrame?.isMainFrame != false,
              action.navigationType == .linkActivated || action.targetFrame == nil,
              let scheme = url.scheme?.lowercased(), ["https", "http", "mailto"].contains(scheme),
              url.user == nil, url.password == nil else { return }
        NSWorkspace.shared.open(url)
    }

    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration,
                 for navigationAction: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        if navigationAction.targetFrame == nil {
            self.webView(webView, decidePolicyFor: navigationAction, decisionHandler: { _ in })
        }
        return nil
    }

    func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse,
                 decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
        decisionHandler(live && running() && origin.owns(response.response.url) ? .allow : .cancel)
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        navigationFailure(error)
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        navigationFailure(error)
    }

    private func navigationFailure(_ error: Error) {
        let ns = error as NSError
        // Cancelling an external click or replacing an in-flight page is normal.
        guard live, !(ns.domain == NSURLErrorDomain && ns.code == NSURLErrorCancelled),
              !(ns.domain == "WebKitErrorDomain" && ns.code == 102) else { return }
        failed("无法打开工作区页面。")
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        if live { failed("工作区页面进程已退出。") }
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        if smokeSuccess != nil { checkSmoke() }
    }

    private func checkSmoke() {
        guard live, running(), origin.owns(view.url) else { return }
        view.evaluateJavaScript("window.__cloudHarnessSmokeStep?.()") { [weak self] result, error in
            guard let self, self.live else { return }
            if let error {
                self.failed("桌面验收脚本失败（" + self.smokeStage + "）：" + error.localizedDescription)
                return
            }
            let stage = result as? String
            if stage == "done" { self.smokeSuccess?(); return }
            if let stage, stage.hasPrefix("mismatch:") {
                self.failed("外观校验（预期 / 实际 / 侧栏 RGBA / 主区 RGBA）：" + stage.dropFirst("mismatch:".count))
                return
            }
            if let stage, stage.hasPrefix("capture:") {
                let name = String(stage.dropFirst("capture:".count))
                DesktopSmoke.capture(name, view: self.view) { [weak self] success in
                    guard let self, self.live else { return }
                    guard success else { self.failed("无法截取桌面窗口：" + name); return }
                    self.view.evaluateJavaScript("window.__cloudHarnessSmokeCaptured = '\(name)'") { [weak self] _, _ in
                        self?.checkSmoke()
                    }
                }
                return
            }
            self.smokeStage = stage ?? "加载页面"
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.25) { [weak self] in self?.checkSmoke() }
        }
    }

    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        guard live, running(), trusted(frame), let window = view.window else { completionHandler(nil); return }
        let panel = NSOpenPanel()
        panel.canChooseFiles = true
        panel.canChooseDirectories = parameters.allowsDirectories
        panel.allowsMultipleSelection = parameters.allowsMultipleSelection
        panel.beginSheetModal(for: window) { response in
            completionHandler(response == .OK ? panel.urls : nil)
        }
    }

    private func dialog(_ message: String, frame: WKFrameInfo) -> NSAlert? {
        guard live, running(), trusted(frame), view.window != nil else { return nil }
        let alert = NSAlert()
        alert.messageText = "Cloud Harness"
        alert.informativeText = message
        alert.addButton(withTitle: "确定")
        return alert
    }

    func webView(_ webView: WKWebView, runJavaScriptAlertPanelWithMessage message: String,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping () -> Void) {
        guard let alert = dialog(message, frame: frame), let window = view.window else { completionHandler(); return }
        alert.beginSheetModal(for: window) { _ in completionHandler() }
    }

    func webView(_ webView: WKWebView, runJavaScriptConfirmPanelWithMessage message: String,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (Bool) -> Void) {
        guard let alert = dialog(message, frame: frame), let window = view.window else { completionHandler(false); return }
        alert.addButton(withTitle: "取消")
        alert.beginSheetModal(for: window) { response in completionHandler(response == .alertFirstButtonReturn) }
    }

    func webView(_ webView: WKWebView, runJavaScriptTextInputPanelWithPrompt prompt: String, defaultText: String?,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (String?) -> Void) {
        guard let alert = dialog(prompt, frame: frame), let window = view.window else { completionHandler(nil); return }
        let field = NSTextField(string: defaultText ?? "")
        field.frame.size = NSSize(width: 300, height: 24)
        alert.accessoryView = field
        alert.window.initialFirstResponder = field
        alert.addButton(withTitle: "取消")
        alert.beginSheetModal(for: window) { response in
            completionHandler(response == .alertFirstButtonReturn ? field.stringValue : nil)
        }
    }
}
