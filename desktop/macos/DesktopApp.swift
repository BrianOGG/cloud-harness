import AppKit
import Darwin

@MainActor
final class DesktopApp: NSObject, NSApplicationDelegate {
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1180, height: 780),
                                  styleMask: [.titled, .closable, .resizable, .miniaturizable],
                                  backing: .buffered, defer: false)
    private let recentMenu = NSMenu(title: "最近工作区")
    private let defaults = UserDefaults.standard
    private let smokeWorkspace: URL?
    private var workspace: URL?
    private var helper: Helper?
    private var page: WorkspacePage?
    private var generation = 0
    private var quitting = false

    init(smokeWorkspace: URL?) {
        self.smokeWorkspace = smokeWorkspace
        super.init()
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        installMenu()
        window.title = "Cloud Harness"
        window.minSize = NSSize(width: 640, height: 460)
        window.isReleasedWhenClosed = false
        window.isRestorable = false
        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        if let smokeWorkspace {
            if let theme = DesktopSmoke.requestedTheme {
                NSApp.appearance = NSAppearance(named: theme == "dark" ? .darkAqua : .aqua)
            }
            DispatchQueue.main.asyncAfter(deadline: .now() + 90) { [weak self] in
                guard let self else { return }
                self.finishSmoke(false, "等待超时：" + (self.page?.smokeStage ?? "启动工作区服务"))
            }
            open(smokeWorkspace)
        } else if let last = recent.first {
            open(URL(fileURLWithPath: last, isDirectory: true))
        } else {
            status("选择项目文件夹", retry: false)
            chooseWorkspace()
        }
    }

    func applicationDidBecomeActive(_ notification: Notification) { page?.activated() }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool {
        if !hasVisibleWindows { window.makeKeyAndOrderFront(nil) }
        return true
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        quitting = true
        generation += 1
        page?.detach()
        page = nil
        guard let helper else { return .terminateNow }
        helper.stop {
            DispatchQueue.main.async { sender.reply(toApplicationShouldTerminate: true) }
        }
        return .terminateLater
    }

    private var recent: [String] { defaults.stringArray(forKey: "recentWorkspaces") ?? [] }
    private var ports: [String: Int] { defaults.dictionary(forKey: "workspacePorts") as? [String: Int] ?? [:] }
    private var owners: [String: String] { defaults.dictionary(forKey: "portOwners") as? [String: String] ?? [:] }

    private func remember(_ folder: URL, port: Int) {
        guard smokeWorkspace == nil else { return }
        let paths = [folder.path] + recent.filter { $0 != folder.path }
        defaults.set(Array(paths.prefix(12)), forKey: "recentWorkspaces")
        var bindings = ports
        bindings[folder.path] = port
        defaults.set(bindings, forKey: "workspacePorts")
        var reserved = owners
        reserved[String(port)] = folder.path
        defaults.set(reserved, forKey: "portOwners")
        refreshRecent()
    }

    private func refreshRecent() {
        recentMenu.removeAllItems()
        for path in recent {
            let item = recentMenu.addItem(withTitle: path, action: #selector(openRecent(_:)), keyEquivalent: "")
            item.target = self
            item.representedObject = path
        }
    }

    @objc private func openRecent(_ item: NSMenuItem) {
        if let path = item.representedObject as? String { open(URL(fileURLWithPath: path, isDirectory: true)) }
    }

    @objc private func chooseWorkspace() {
        guard !quitting, smokeWorkspace == nil, window.attachedSheet == nil else { return }
        window.makeKeyAndOrderFront(nil)
        let panel = NSOpenPanel()
        panel.prompt = "打开工作区"
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.directoryURL = workspace
        panel.beginSheetModal(for: window) { [weak self] result in
            if result == .OK, let folder = panel.url { self?.open(folder) }
        }
    }

    @objc private func retry() {
        if let workspace { open(workspace) } else { chooseWorkspace() }
    }

    private func open(_ path: URL) {
        guard !quitting else { return }
        let folder = path.standardizedFileURL.resolvingSymlinksInPath()
        generation += 1
        let revision = generation
        workspace = folder
        page?.detach()
        page = nil
        window.title = folder.lastPathComponent + " — Cloud Harness"
        window.makeKeyAndOrderFront(nil)
        status("正在打开工作区…", retry: false)
        afterStopping { [weak self] in
            guard let self, self.generation == revision, !self.quitting else { return }
            var dir: ObjCBool = false
            guard FileManager.default.fileExists(atPath: folder.path, isDirectory: &dir), dir.boolValue else {
                self.showFailure("工作区文件夹不存在或不可访问。")
                return
            }
            let savedPort = self.smokeWorkspace == nil ? self.ports[folder.path] ?? 0 : 0
            self.start(folder, port: (1...65535).contains(savedPort) ? savedPort : 0,
                       revision: revision, retries: 1)
        }
    }

    private func afterStopping(_ completion: @escaping () -> Void) {
        guard let old = helper else { completion(); return }
        old.stop { [weak self, weak old] in
            if self?.helper === old { self?.helper = nil }
            completion()
        }
    }

    private func start(_ folder: URL, port: Int, revision: Int, retries: Int) {
        let child = Helper()
        helper = child
        let current = { [weak self, weak child] in
            guard let self, let child else { return false }
            return !self.quitting && self.generation == revision && self.helper === child
        }
        let retryWithNewPort = { [weak self] in
            self?.afterStopping { [weak self] in
                guard let self, !self.quitting, self.generation == revision else { return }
                self.start(folder, port: 0, revision: revision, retries: retries - 1)
            }
        }
        child.start(workspace: folder, port: port) { [weak self, weak child] origin, token in
            guard let self, current() else { return }
            if self.smokeWorkspace == nil, let owner = self.owners[String(origin.port)], owner != folder.path {
                // Web storage belongs to an origin. Never load another project's saved origin.
                if retries > 0 { retryWithNewPort() } else { self.showFailure("工作区端口与其他项目冲突。") }
                return
            }
            self.remember(folder, port: origin.port)
            let success: (() -> Void)? = self.smokeWorkspace == nil ? nil : { [weak self] in
                self?.finishSmoke(true, "Web 界面及认证请求已验证。")
            }
            let page = WorkspacePage(origin: origin, token: token, running: { current() && child?.process.isRunning == true },
                                     smokeSuccess: success) { [weak self] error in
                if current() { self?.showFailure(error) }
            }
            self.page = page
            self.window.contentView = page.view
            self.window.makeFirstResponder(page.view)
        } onFailure: { [weak self] reason, retryPort in
            guard let self, current() else { return }
            if retryPort && port != 0 && retries > 0 { retryWithNewPort() } else { self.showFailure(reason) }
        }
    }

    private func showFailure(_ reason: String) {
        if smokeWorkspace != nil { finishSmoke(false, reason); return }
        generation += 1
        page?.detach()
        page = nil
        status(reason, retry: true)
        afterStopping {}
    }

    private func finishSmoke(_ success: Bool, _ message: String) {
        guard smokeWorkspace != nil, !quitting else { return }
        quitting = true
        page?.detach()
        page = nil
        FileHandle.standardError.write(Data(("CloudHarness smoke: " + message + "\n").utf8))
        afterStopping { exit(success ? 0 : 1) }
    }

    private func status(_ message: String, retry: Bool) {
        let content = NSView()
        let stack = NSStackView()
        stack.orientation = .vertical
        stack.spacing = 14
        stack.translatesAutoresizingMaskIntoConstraints = false
        stack.addArrangedSubview(NSTextField(labelWithString: message))
        if retry { stack.addArrangedSubview(NSButton(title: "重试", target: self, action: #selector(self.retry))) }
        stack.addArrangedSubview(NSButton(title: "选择工作区…", target: self, action: #selector(chooseWorkspace)))
        content.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.centerXAnchor.constraint(equalTo: content.centerXAnchor),
            stack.centerYAnchor.constraint(equalTo: content.centerYAnchor)
        ])
        window.contentView = content
    }

    private func installMenu() {
        let menu = NSMenu()
        func submenu(_ title: String) -> NSMenu {
            let item = menu.addItem(withTitle: title, action: nil, keyEquivalent: "")
            let submenu = NSMenu(title: title)
            item.submenu = submenu
            return submenu
        }
        let app = submenu("Cloud Harness")
        app.addItem(withTitle: "关于 Cloud Harness", action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)), keyEquivalent: "")
        app.addItem(.separator())
        app.addItem(withTitle: "隐藏 Cloud Harness", action: #selector(NSApplication.hide(_:)), keyEquivalent: "h")
        app.addItem(withTitle: "退出 Cloud Harness", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")

        let file = submenu("文件")
        file.addItem(withTitle: "打开工作区…", action: #selector(chooseWorkspace), keyEquivalent: "o").target = self
        file.addItem(withTitle: "最近工作区", action: nil, keyEquivalent: "").submenu = recentMenu
        refreshRecent()
        file.addItem(withTitle: "关闭窗口", action: #selector(NSWindow.performClose(_:)), keyEquivalent: "w")

        let edit = submenu("编辑")
        for (title, selector, key) in [("撤销", "undo:", "z"), ("重做", "redo:", "Z"),
                                       ("剪切", "cut:", "x"), ("复制", "copy:", "c"),
                                       ("粘贴", "paste:", "v"), ("全选", "selectAll:", "a")] {
            edit.addItem(withTitle: title, action: NSSelectorFromString(selector), keyEquivalent: key)
        }
        let windows = submenu("窗口")
        windows.addItem(withTitle: "最小化", action: #selector(NSWindow.performMiniaturize(_:)), keyEquivalent: "m")
        NSApp.windowsMenu = windows
        NSApp.mainMenu = menu
    }
}
