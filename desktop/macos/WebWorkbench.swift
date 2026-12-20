import AppKit
import WebKit

/// The bundled web app has its own ephemeral store, separate from the general browser.
@MainActor
final class WebWorkbench: NSObject, WKNavigationDelegate, WKDownloadDelegate, WKUIDelegate {
    private let origin: HelperOrigin
    private let window: NSWindow
    private let view: WKWebView

    init(origin: HelperOrigin, token: String) {
        self.origin = origin
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        // HelperOrigin is a validated loopback origin and the helper issues a hex token.
        let script = WKUserScript(source: """
            if (location.origin === '\(origin.url.absoluteString)' && location.pathname === '/ui/') {
                Object.defineProperty(window, '__cloudHarnessDesktopToken', {value: '\(token)'});
            }
            """, injectionTime: .atDocumentStart, forMainFrameOnly: true)
        configuration.userContentController.addUserScript(script)
        view = WKWebView(frame: .zero, configuration: configuration)
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1180, height: 780),
                          styleMask: [.titled, .closable, .resizable, .miniaturizable],
                          backing: .buffered, defer: false)
        super.init()
        window.title = "Cloud Harness · Web 工作台"
        window.isReleasedWhenClosed = false
        window.contentView = view
        window.contentMinSize = NSSize(width: 640, height: 460)
        window.center()
        view.navigationDelegate = self
        view.uiDelegate = self
    }

    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        guard frame.isMainFrame, isWorkbench(webView.url) else { completionHandler(nil); return }
        let panel = NSOpenPanel()
        panel.canChooseFiles = true
        panel.canChooseDirectories = parameters.allowsDirectories
        panel.allowsMultipleSelection = parameters.allowsMultipleSelection
        panel.beginSheetModal(for: window) { response in
            completionHandler(response == .OK ? panel.urls : nil)
        }
    }

    func present() {
        if view.url == nil {
            view.load(URLRequest(url: origin.url.appendingPathComponent("ui", isDirectory: true)))
        }
        window.makeKeyAndOrderFront(nil)
    }

    func detach() {
        view.stopLoading()
        view.configuration.userContentController.removeAllUserScripts()
        window.close()
    }

    private func isWorkbench(_ url: URL?) -> Bool {
        origin.owns(url) && url?.path(percentEncoded: true) == "/ui/"
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        let url = action.request.url
        if action.targetFrame?.isMainFrame == false {
            let allowed = ["about", "blob", "http", "https"].contains(url?.scheme ?? "")
            decisionHandler(allowed ? .allow : .cancel)
            return
        }
        if action.shouldPerformDownload, action.sourceFrame.isMainFrame,
           isWorkbench(webView.url), url?.scheme == "blob" {
            decisionHandler(.download)
            return
        }
        if action.targetFrame != nil, isWorkbench(url) {
            decisionHandler(.allow)
            return
        }
        decisionHandler(.cancel)
        guard action.sourceFrame.isMainFrame, let url else { return }
        let login = origin.owns(url) && url.path == "/v1/mcp/oauth/launch"
        let link = action.navigationType == .linkActivated && ["https", "http"].contains(url.scheme)
        if login || link { NSWorkspace.shared.open(url) }
    }

    func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse,
                 decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
        decisionHandler(!response.isForMainFrame || isWorkbench(response.response.url) ? .allow : .cancel)
    }

    func webView(_ webView: WKWebView, navigationAction: WKNavigationAction, didBecome download: WKDownload) {
        download.delegate = self
    }

    func download(_ download: WKDownload, decideDestinationUsing response: URLResponse,
                  suggestedFilename: String, completionHandler: @escaping (URL?) -> Void) {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = (suggestedFilename as NSString).lastPathComponent
        panel.beginSheetModal(for: window) { result in
            completionHandler(result == .OK ? panel.url : nil)
        }
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        webView.reload()
    }
}
