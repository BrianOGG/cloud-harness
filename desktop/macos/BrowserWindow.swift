import AppKit
import WebKit

@MainActor
private final class BrowserKeyWindow: NSWindow {
    var shortcut: ((String) -> Bool)?
    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        if event.modifierFlags.intersection(.deviceIndependentFlagsMask) == .command,
           let key = event.charactersIgnoringModifiers, shortcut?(key) == true { return true }
        return super.performKeyEquivalent(with: event)
    }
}

// This window owns untrusted web content. It takes no workspace, token or WebKit configuration.
@MainActor
final class BrowserWindow: NSObject, NSWindowDelegate, WKNavigationDelegate {
    private let window = BrowserKeyWindow(contentRect: NSRect(x: 0, y: 0, width: 940, height: 660),
                                          styleMask: [.titled, .closable, .resizable, .miniaturizable],
                                          backing: .buffered, defer: false)
    let view: WKWebView
    private let address = NSTextField()
    private let origin = NSTextField(labelWithString: "")
    private let status = NSTextField(labelWithString: "")
    private let back = NSButton()
    private let forward = NSButton()
    private let reload = NSButton()
    private let external = NSButton()
    private var committed: URL?
    private var failedAddress: URL?
    private var notice = ""
    private var observations: [NSKeyValueObservation] = []
    private let closed: () -> Void

    init(closed: @escaping () -> Void) {
        self.closed = closed
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.userContentController = WKUserContentController()
        config.preferences.javaScriptCanOpenWindowsAutomatically = false
        view = WKWebView(frame: .zero, configuration: config)
        super.init()
        view.navigationDelegate = self
        view.allowsBackForwardNavigationGestures = true
        view.allowsLinkPreview = false
        window.isReleasedWhenClosed = false
        window.isRestorable = false
        window.minSize = NSSize(width: 380, height: 280)
        window.delegate = self
        window.center()
        window.shortcut = { [weak self] key in
            guard let self else { return false }
            switch key {
            case "l": self.focusAddress()
            case "r": self.refresh()
            case "[": self.goBack()
            case "]": self.goForward()
            default: return false
            }
            return true
        }
        buildControls()
        // Same-document history and script-driven title changes have no didFinish callback.
        func observe<T>(_ path: KeyPath<WKWebView, T>) -> NSKeyValueObservation {
            view.observe(path, options: [.new]) { [weak self] _, _ in
                DispatchQueue.main.async { self?.updateControls() }
            }
        }
        observations = [observe(\.url), observe(\.title), observe(\.isLoading),
                        observe(\.canGoBack), observe(\.canGoForward)]
        updateControls()
    }

    private func buildControls() {
        func configure(_ button: NSButton, _ symbol: String, _ label: String, _ action: Selector) {
            button.image = NSImage(systemSymbolName: symbol, accessibilityDescription: label)
            button.imagePosition = .imageOnly
            button.bezelStyle = .texturedRounded
            button.setAccessibilityLabel(label)
            button.toolTip = label
            button.target = self
            button.action = action
        }
        configure(back, "chevron.left", "后退", #selector(goBack))
        configure(forward, "chevron.right", "前进", #selector(goForward))
        configure(reload, "arrow.clockwise", "重新加载", #selector(refresh))
        configure(external, "arrow.up.right.square", "在系统浏览器打开", #selector(openExternally))
        address.placeholderString = "输入网址，如 http://localhost:3000"
        address.setAccessibilityLabel("网址")
        address.target = self
        address.action = #selector(submitAddress)
        address.lineBreakMode = .byTruncatingMiddle
        address.setContentHuggingPriority(.defaultLow, for: .horizontal)
        let toolbar = NSStackView(views: [back, forward, reload, address, external])
        toolbar.spacing = 5
        origin.font = .systemFont(ofSize: NSFont.smallSystemFontSize, weight: .medium)
        origin.lineBreakMode = .byTruncatingMiddle
        origin.isSelectable = true
        status.font = .systemFont(ofSize: NSFont.smallSystemFontSize)
        status.textColor = .secondaryLabelColor
        status.lineBreakMode = .byTruncatingTail
        status.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        let info = NSStackView(views: [origin, status])
        info.spacing = 8
        let content = NSView()
        for child in [toolbar, info, view] as [NSView] {
            child.translatesAutoresizingMaskIntoConstraints = false
            content.addSubview(child)
        }
        NSLayoutConstraint.activate([
            toolbar.leadingAnchor.constraint(equalTo: content.leadingAnchor, constant: 8),
            toolbar.trailingAnchor.constraint(equalTo: content.trailingAnchor, constant: -8),
            toolbar.topAnchor.constraint(equalTo: content.topAnchor, constant: 7),
            info.leadingAnchor.constraint(equalTo: toolbar.leadingAnchor),
            info.trailingAnchor.constraint(lessThanOrEqualTo: toolbar.trailingAnchor),
            info.topAnchor.constraint(equalTo: toolbar.bottomAnchor, constant: 4),
            view.topAnchor.constraint(equalTo: info.bottomAnchor, constant: 5),
            view.leadingAnchor.constraint(equalTo: content.leadingAnchor),
            view.trailingAnchor.constraint(equalTo: content.trailingAnchor),
            view.bottomAnchor.constraint(equalTo: content.bottomAnchor)
        ])
        window.contentView = content
    }

    func present() {
        window.makeKeyAndOrderFront(nil)
        focusAddress()
    }

    private func focusAddress() { window.makeFirstResponder(address); address.selectText(nil) }

    private static func permitted(_ url: URL?) -> Bool {
        guard let url, let scheme = url.scheme?.lowercased(), ["http", "https"].contains(scheme),
              let host = url.host, !host.isEmpty else { return false }
        return url.user == nil && url.password == nil
    }

    @objc private func submitAddress() { navigate(address.stringValue) }

    private func navigate(_ input: String) {
        var value = input.trimmingCharacters(in: .whitespacesAndNewlines)
        if value.range(of: #"^(localhost|127\.0\.0\.1|\[::1\])(:[0-9]+)?([/?#]|$)"#,
                       options: [.regularExpression, .caseInsensitive]) != nil { value = "http://" + value }
        guard value.rangeOfCharacter(from: .whitespacesAndNewlines) == nil, !value.contains("\\"),
              let url = URL(string: value), Self.permitted(url) else {
            report("请输入 HTTP 或 HTTPS 网址，地址中不能包含用户名或密码。")
            focusAddress()
            return
        }
        notice = ""
        address.stringValue = url.absoluteString
        window.makeFirstResponder(view)
        view.load(URLRequest(url: url))
    }

    @objc private func goBack() {
        if view.canGoBack { window.makeFirstResponder(view); view.goBack() }
    }
    @objc private func goForward() {
        if view.canGoForward { window.makeFirstResponder(view); view.goForward() }
    }
    @objc private func refresh() {
        if let url = failedAddress { navigate(url.absoluteString) }
        else if committed != nil { window.makeFirstResponder(view); view.reload() }
    }
    @objc private func openExternally() {
        if let url = failedAddress ?? committed, Self.permitted(url) { NSWorkspace.shared.open(url) }
    }

    private func report(_ text: String) {
        notice = text
        updateControls()
    }

    private func updateControls() {
        if let url = committed, var parts = URLComponents(url: url, resolvingAgainstBaseURL: false) {
            parts.path = ""; parts.query = nil; parts.fragment = nil
            origin.stringValue = "来源 " + (parts.string ?? "")
            // pushState and fragment changes may only update the URL within the committed origin.
            if !view.isLoading, let current = view.url, Self.permitted(current),
               current.scheme == url.scheme, current.host == url.host, current.port == url.port {
                if current != url && address.currentEditor() == nil { address.stringValue = current.absoluteString }
                committed = current
            }
        } else { origin.stringValue = "尚未打开网页" }
        origin.toolTip = origin.stringValue
        status.stringValue = notice.isEmpty && view.isLoading ? "正在加载…" : notice
        status.toolTip = status.stringValue
        window.title = (view.title?.isEmpty == false ? view.title : nil) ?? "内置浏览器"
        back.isEnabled = view.canGoBack
        forward.isEnabled = view.canGoForward
        let target = failedAddress ?? committed
        reload.isEnabled = target != nil
        external.isEnabled = target != nil
        external.toolTip = target.map { "在系统浏览器打开 " + $0.absoluteString } ?? "在系统浏览器打开"
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        let url = action.request.url
        if action.targetFrame?.isMainFrame == false && ["about:blank", "about:srcdoc"].contains(url?.absoluteString ?? "") {
            decisionHandler(.allow)
            return
        }
        guard Self.permitted(url), !action.shouldPerformDownload else {
            decisionHandler(.cancel)
            if action.targetFrame?.isMainFrame != false { report("无法预览此链接。") }
            return
        }
        if action.targetFrame == nil {
            decisionHandler(.cancel)
            if action.navigationType == .linkActivated { webView.load(action.request) }
            return
        }
        decisionHandler(.allow)
    }

    func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse,
                 decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
        if response.isForMainFrame {
            guard Self.permitted(response.response.url), response.canShowMIMEType else {
                decisionHandler(.cancel)
                failedAddress = Self.permitted(response.response.url) ? response.response.url : nil
                report("无法显示这个页面。")
                return
            }
            if let http = response.response as? HTTPURLResponse, http.statusCode >= 400 {
                report("网页返回 HTTP \(http.statusCode)")
            }
        }
        decisionHandler(.allow)
    }

    func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
        failedAddress = nil
        report("")
    }
    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
        committed = webView.url
        if address.currentEditor() == nil { address.stringValue = committed?.absoluteString ?? "" }
        updateControls()
    }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        navigationFailed(error)
    }
    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        navigationFailed(error)
    }
    private func navigationFailed(_ error: Error) {
        let ns = error as NSError
        if ns.domain == NSURLErrorDomain && ns.code == NSURLErrorCancelled { return }
        if ns.domain == "WebKitErrorDomain" && ns.code == 102 { return } // Cancelled by navigation policy.
        if let url = ns.userInfo[NSURLErrorFailingURLErrorKey] as? URL, Self.permitted(url) {
            failedAddress = url
        }
        if ns.domain == NSURLErrorDomain && ns.code == NSURLErrorAppTransportSecurityRequiresSecureConnection {
            report("macOS 阻止了此 HTTP 连接，请改用 HTTPS 或在系统浏览器打开。")
        } else {
            report("加载失败：" + error.localizedDescription)
        }
    }
    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { report("页面进程已退出，请重新加载。") }

    func windowWillClose(_ notification: Notification) {
        observations.removeAll()
        view.navigationDelegate = nil
        view.stopLoading()
        closed()
    }
}
