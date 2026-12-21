import AppKit
import Darwin
import Observation
import SwiftUI

@MainActor
@Observable
final class UpdateActivity {
    var label = ""
    var busy: Bool { !label.isEmpty }
}

@MainActor
final class DesktopApp: NSObject, NSApplicationDelegate, NSMenuItemValidation {
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1180, height: 780),
                                  styleMask: [.titled, .closable, .resizable, .miniaturizable, .fullSizeContentView],
                                  backing: .buffered, defer: false)
    private let recentMenu = NSMenu(title: "最近工作区")
    private let defaults = UserDefaults.standard
    private let smokeWorkspace: URL?
    private var workspace: URL?
    // A project owns its helper until the application quits, independently
    // of which window content is currently mounted.
    private var helpers: [String: Helper] = [:]
    let hosts = Hosts()
    private var page: NativeWorkspace?
    // Keep unsent content in memory, scoped by host and conversation mode.
    private struct WorkspaceDrafts {
        let text: [String: String]
        let attachments: [String: AttachmentsModel.Draft]
        let selection: String?
        let panels: PanelsState.Snapshot?
        let isolated: Bool
        let planMode: Bool
    }
    private var drafts: [String: WorkspaceDrafts] = [:]
    private var opensNewChat = false
    private var openingBotID: String?
    private var browser: BrowserWindow?
    private var generation = 0
    private var quitting = false
    private var openingWorkspace = false
    let updateActivity = UpdateActivity()

    init(smokeWorkspace: URL?) {
        self.smokeWorkspace = smokeWorkspace
        super.init()
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        installMenu()
        applyTheme(defaults.string(forKey: "desktopTheme") ?? "system")
        if smokeWorkspace == nil {
            NotificationCenter.default.addObserver(forName: UserDefaults.didChangeNotification, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.applyTheme(self?.defaults.string(forKey: "desktopTheme") ?? "system") }
            }
        }
        window.title = "Cloud Harness"
        window.titleVisibility = .hidden
        window.titlebarAppearsTransparent = true
        window.isMovableByWindowBackground = false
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
                self.finishSmoke(false, "等待超时：" + DesktopSmoke.stage)
            }
            open(smokeWorkspace)
        } else if let host = hosts.host(defaults.string(forKey: "lastDeveloperHost")) {
            status("选择主机", retry: false)
            present(host)
        } else if let last = recent.first {
            open(URL(fileURLWithPath: last, isDirectory: true))
        } else {
            status("选择本地项目或连接主机", retry: false)
        }
    }

    func applicationDidBecomeActive(_ notification: Notification) { page?.activated() }

    // The system browser returns here after MCP authorization. The link
    // carries no data: it only brings the window forward so the page rereads state.
    func application(_ application: NSApplication, open urls: [URL]) {
        guard urls.contains(where: { $0.scheme == "cloudharness" && $0.host == "mcp" }) else { return }
        NSApp.activate(ignoringOtherApps: true)
        // A minimised window is not visible, so match on the main-capable window only.
        if let window = NSApp.windows.first(where: { $0.canBecomeMain && ($0.isVisible || $0.isMiniaturized) }) {
            if window.isMiniaturized {
                window.deminiaturize(nil)
            }
            window.makeKeyAndOrderFront(nil)
        }
        page?.activated()
    }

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
        guard !helpers.isEmpty else { return .terminateNow }
        stopAll { DispatchQueue.main.async { sender.reply(toApplicationShouldTerminate: true) } }
        return .terminateLater
    }

    var recent: [String] {
        var seen = Set<String>()
        return (defaults.stringArray(forKey: "recentWorkspaces") ?? []).compactMap { path in
            guard path.hasPrefix("/") else { return nil }
            let canonical = URL(fileURLWithPath: path, isDirectory: true).standardizedFileURL.resolvingSymlinksInPath().path
            return seen.insert(canonical).inserted ? canonical : nil
        }
    }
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

    private var canChooseWorkspace: Bool {
        !quitting && !openingWorkspace && !updateActivity.busy && smokeWorkspace == nil && window.attachedSheet == nil
    }

    @objc func chooseWorkspace() {
        presentWorkspaceChooser()
    }

    @objc func enterWorkspacePath() {
        presentWorkspaceChooser(editPath: true)
    }

    func presentWorkspaceChooser(editPath: Bool = false, newChat: Bool = false) {
        guard canChooseWorkspace else { return }
        window.makeKeyAndOrderFront(nil)
        let sheet = NSWindow(contentRect: .zero, styleMask: [.titled, .fullSizeContentView], backing: .buffered, defer: false)
        sheet.titleVisibility = .hidden
        sheet.titlebarAppearsTransparent = true
        sheet.isReleasedWhenClosed = false
        var choice: URL?
        let finish: (URL?) -> Void = { [weak sheet] url in
            guard let sheet, let parent = sheet.sheetParent else { return }
            choice = url
            parent.endSheet(sheet)
        }
        let chooser = WorkspaceChooser(current: workspace, recent: recent, editPath: editPath, browse: { [weak sheet] folder in
            guard let sheet else { return }
            let panel = NSOpenPanel()
            panel.prompt = "打开工作区"
            panel.canChooseDirectories = true
            panel.canCreateDirectories = true
            panel.canChooseFiles = false
            panel.directoryURL = folder
            panel.beginSheetModal(for: sheet) { result in
                if result == .OK { finish(panel.url) }
            }
        }, finish: finish)
        let host = NSHostingView(rootView: chooser)
        sheet.contentView = host
        sheet.setContentSize(host.fittingSize)
        window.beginSheet(sheet) { [weak self] _ in
            if let choice { self?.open(choice, newChat: newChat) }
        }
    }

    @objc private func pairHost() {
        let sheet = NSWindow(contentRect: .zero, styleMask: [.titled, .fullSizeContentView], backing: .buffered, defer: false)
        sheet.titleVisibility = .hidden
        sheet.isReleasedWhenClosed = false
        var paired: ServiceHost?
        let editor = ConnectionEditor(kind: .client, hosts: hosts, api: nil) { [weak self, weak sheet] host in
            guard let self, let sheet else { return }
            paired = host
            self.window.endSheet(sheet, returnCode: .OK)
        } cancel: { [weak self, weak sheet] in
            if let sheet { self?.window.endSheet(sheet, returnCode: .cancel) }
        }
        let view = NSHostingView(rootView: editor)
        sheet.contentView = view
        sheet.setContentSize(view.fittingSize)
        window.beginSheet(sheet) { [weak self] response in
            guard let self, response == .OK, let paired else { return }
            self.present(paired)
        }
    }

    @objc private func openKnown(_ sender: NSButton) {
        if let host = hosts.host(sender.identifier?.rawValue) { present(host) }
    }

    @objc private func retry() {
        if let workspace { open(workspace) } else { chooseWorkspace() }
    }

    func open(_ path: URL, newChat: Bool = false, botID: String? = nil) {
        guard !quitting, !openingWorkspace, !updateActivity.busy else { return }
        let folder = path.standardizedFileURL.resolvingSymlinksInPath()
        let fm = FileManager.default
        func accessible() -> Bool {
            var dir: ObjCBool = false
            return fm.fileExists(atPath: folder.path, isDirectory: &dir) && dir.boolValue
                && fm.isReadableFile(atPath: folder.path) && fm.isExecutableFile(atPath: folder.path)
        }
        guard accessible() else {
            let reason = "工作区文件夹不存在或不可访问：" + folder.path
            if page != nil { notify(reason) }
            else { workspace = folder; showFailure(reason) }
            return
        }
        if page?.store.host.id == folder.path, page?.store.isBot == false {
            if newChat { page?.store.newChat() }
            return
        }
        if let host = hosts.host(folder.path) {
            present(host, newChat: newChat)
            return
        }
        guard canLeavePage() else { return }
        openingBotID = botID
        switchTo(folder, newChat: newChat)
    }

    private func canLeavePage() -> Bool {
        guard !quitting, !openingWorkspace, !updateActivity.busy else { return false }
        guard let page else { return true }
        if page.store.sending {
            notify("正在发送消息，请稍后再切换。")
            return false
        }
        if WorkspacePanels.state(for: page.store)?.hasOpenEditor == true {
            let alert = NSAlert()
            alert.messageText = "切换会丢弃未保存的文件编辑"
            alert.informativeText = "可以先留在当前工作区保存文件。"
            alert.addButton(withTitle: "留在当前工作区")
            alert.addButton(withTitle: "丢弃编辑并继续").hasDestructiveAction = true
            return alert.runModal() == .alertSecondButtonReturn
        }
        return true
    }

    func showAssistant(from store: WorkspaceStore, host: ServiceHost? = nil) {
        guard page?.store === store else { return }
        if host == nil && store.botSettings == nil && store.botIssue == nil {
            Task {
                await store.refreshBot(sync: true)
                guard self.page?.store === store else { return }
                self.openAssistant(store: store, host: nil)
            }
            return
        }
        openAssistant(store: store, host: host)
    }

    private func openAssistant(store: WorkspaceStore, host: ServiceHost?) {
        guard let destination = host ?? hosts.main else {
            if let folder = hosts.savedMainProject {
                open(folder, botID: hosts.mainID)
                return
            }
            store.showSettings(pane: NativeSettings.hosts)
            store.errorMessage = "尚未连接主 Bot。请配对对应主机、打开本地项目或重新选择主 Bot。"
            return
        }
        present(destination, bot: true)
    }

    func returnToDevelopment() {
        if let host = hosts.host(hosts.developerID) { present(host) }
        else if let host = hosts.known.first { present(host) }
        else { chooseWorkspace() }
    }

    func forget(_ host: ServiceHost) throws {
        guard host.remote != nil else { return }
        let current = page?.store.host.id == host.id
        guard !current || canLeavePage() else { return }
        try hosts.forget(host)
        if current {
            detachPage()
            status("选择本地项目或连接主机", retry: false)
        }
        drafts[host.id] = nil
        drafts["bot." + host.id] = nil
        for prefix in ["nativeTitles.", "nativeTitles.bot."] {
            defaults.removeObject(forKey: prefix + host.id)
        }
    }

    func present(_ host: ServiceHost, bot: Bool = false, newChat: Bool = false, settingsPane: String? = nil) {
        guard canLeavePage(), let host = hosts.host(host.id) else { return }
        do {
            let connection = try hosts.connection(host)
            detachPage()
            if !bot {
                hosts.developerID = host.id
                if smokeWorkspace == nil { defaults.set(host.id, forKey: "lastDeveloperHost") }
            }
            if let origin = connection.origin {
                workspace = host.workspace
                if !bot { remember(host.workspace, port: origin.port) }
            }
            let page = NativeWorkspace(host: host, hosts: hosts, bot: bot,
                                       origin: connection.origin, token: connection.token)
            if let saved = drafts.removeValue(forKey: page.store.scope) {
                page.store.drafts = saved.text
                if !bot && !newChat {
                    page.store.restoredSelection = saved.selection
                    page.store.restoredPanels = saved.panels
                }
                page.store.isolateNewSession = saved.isolated
                page.store.planMode = !bot && saved.planMode
                WorkspacePanels.state(for: page.store)?.attachments.drafts = saved.attachments
            }
            if newChat { page.store.opensNewChat = true }
            if let settingsPane { page.store.showSettings(pane: settingsPane) }
            if smokeWorkspace != nil {
                Task { [weak self] in
                    let failure = await DesktopSmoke.run(page.store, window: self?.window ?? NSWindow())
                    self?.finishSmoke(failure == nil, failure ?? "原生界面及认证请求已验证。")
                }
            }
            self.page = page
            window.title = (bot ? "日常助手 · " : "") + host.label + " — Cloud Harness"
            window.toolbar = nil
            window.contentView = page.contentView
            window.contentMinSize = NSSize(width: 640, height: 460)
            window.makeFirstResponder(page.contentView)
            window.makeKeyAndOrderFront(nil)
        } catch { notify(error.localizedDescription) }
    }

    private func notify(_ message: String) {
        let alert = NSAlert()
        alert.messageText = message
        alert.addButton(withTitle: "确定")
        alert.beginSheetModal(for: window, completionHandler: nil)
    }

    private func detachPage() {
        guard let store = page?.store else { return }
        let panels = WorkspacePanels.state(for: store)
        drafts[store.scope] = WorkspaceDrafts(
            text: store.drafts.filter { !$0.value.isEmpty }, attachments: panels?.attachments.drafts ?? [:],
            selection: store.selection ?? store.restoredSelection,
            panels: store.isBot ? nil : store.restoredPanels ?? panels?.snapshot,
            isolated: store.isolateNewSession, planMode: store.planMode)
        page?.detach()
        page = nil
    }

    private func switchTo(_ folder: URL, newChat: Bool) {
        opensNewChat = newChat
        openingWorkspace = true
        generation += 1
        workspace = folder
        detachPage()
        window.title = folder.lastPathComponent + " — Cloud Harness"
        window.makeKeyAndOrderFront(nil)
        status("正在打开工作区…", retry: false)
        let savedPort = smokeWorkspace == nil ? ports[folder.path] ?? 0 : 0
        start(folder, port: (1...65535).contains(savedPort) ? savedPort : 0, revision: generation, retries: 1)
    }

    private func stopAll(_ completion: @escaping () -> Void) {
        let group = DispatchGroup()
        for helper in helpers.values {
            group.enter()
            helper.stop { group.leave() }
        }
        group.notify(queue: .main, execute: completion)
    }

    private func start(_ folder: URL, port: Int, revision: Int, retries: Int) {
        let child = Helper()
        helpers[folder.path] = child
        child.start(workspace: folder, port: port) { [weak self, weak child] origin, token in
            guard let self, let child, !self.quitting, self.helpers[folder.path] === child else { return }
            if self.smokeWorkspace == nil, let owner = self.owners[String(origin.port)], owner != folder.path {
                // Web storage belongs to an origin. Never reuse another project's origin.
                self.startFailed(folder, reason: "工作区端口与其他项目冲突。", revision: revision, retries: retries)
                return
            }
            let expected = self.openingBotID
            self.openingBotID = nil
            let host = self.hosts.registerLocal(folder, origin: origin, token: token, expected: expected)
            self.openingWorkspace = false
            self.present(host, bot: expected != nil, newChat: self.opensNewChat)
        } onFailure: { [weak self, weak child] reason, retryPort in
            guard let self, let child, !self.quitting, self.helpers[folder.path] === child else { return }
            if let host = self.hosts.host(folder.path) {
                try? self.hosts.forget(host)
                self.helpers[folder.path] = nil
                if self.page?.store.host.id == folder.path { self.showFailure(reason) }
            } else {
                self.startFailed(folder, reason: reason, revision: revision, retries: retryPort && port != 0 ? retries : 0)
            }
        }
    }

    private func startFailed(_ folder: URL, reason: String, revision: Int, retries: Int) {
        helpers[folder.path]?.stop { [weak self] in
            guard let self, !self.quitting, self.generation == revision else { return }
            self.helpers[folder.path] = nil
            if retries > 0 { self.start(folder, port: 0, revision: revision, retries: retries - 1) }
            else { self.showFailure(reason) }
        }
    }

    private func showFailure(_ reason: String) {
        openingWorkspace = false
        if smokeWorkspace != nil { finishSmoke(false, reason); return }
        generation += 1
        detachPage()
        status(reason, retry: true)
    }

    private func finishSmoke(_ success: Bool, _ message: String) {
        guard smokeWorkspace != nil, !quitting else { return }
        quitting = true
        page?.detach()
        page = nil
        FileHandle.standardError.write(Data(("CloudHarness smoke: " + message + "\n").utf8))
        stopAll { exit(success ? 0 : 1) }
    }

    private func status(_ message: String, retry: Bool) {
        let content = NSView()
        let stack = NSStackView()
        stack.orientation = .vertical
        stack.spacing = 14
        stack.translatesAutoresizingMaskIntoConstraints = false
        let icon = NSImageView(image: NSApp.applicationIconImage)
        icon.widthAnchor.constraint(equalToConstant: 58).isActive = true
        icon.heightAnchor.constraint(equalToConstant: 58).isActive = true
        stack.addArrangedSubview(icon)
        let title = NSTextField(labelWithString: message)
        title.font = .systemFont(ofSize: 17, weight: .medium)
        stack.addArrangedSubview(title)
        if !openingWorkspace, !hosts.known.isEmpty {
            for host in hosts.known {
                let button = NSButton(title: host.label, target: self, action: #selector(openKnown(_:)))
                button.identifier = NSUserInterfaceItemIdentifier(host.id)
                stack.addArrangedSubview(button)
            }
        }
        if retry { stack.addArrangedSubview(NSButton(title: "重试", target: self, action: #selector(self.retry))) }
        if !openingWorkspace {
            stack.addArrangedSubview(NSButton(title: "选择工作区…", target: self, action: #selector(chooseWorkspace)))
            stack.addArrangedSubview(NSButton(title: "连接主机…", target: self, action: #selector(pairHost)))
        }
        content.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.centerXAnchor.constraint(equalTo: content.centerXAnchor),
            stack.centerYAnchor.constraint(equalTo: content.centerYAnchor)
        ])
        window.contentView = content
    }

    private func applyTheme(_ theme: String) {
        switch theme {
        case "dark": NSApp.appearance = NSAppearance(named: .darkAqua)
        case "light": NSApp.appearance = NSAppearance(named: .aqua)
        default: NSApp.appearance = nil
        }
    }

    @objc private func workspaceCommand(_ item: NSMenuItem) {
        guard let command = item.representedObject as? String else { return }
        window.makeKeyAndOrderFront(nil)
        if command == "web-workbench" { page?.showWebWorkbench() }
        else { page?.performCommand(command) }
    }


    private struct HelperUpdateStatus: Decodable {
        let latestVersion: String
        let updateAvailable: Bool
        let updated: Bool
        let restartRequired: Bool

        enum CodingKeys: String, CodingKey {
            case latestVersion = "latest_version"
            case updateAvailable = "update_available"
            case updated
            case restartRequired = "restart_required"
        }
    }

    @objc func checkForUpdates() {
        guard !updateActivity.busy, !quitting, window.attachedSheet == nil else { return }
        updateActivity.label = "正在检查更新…"
        runHelperUpdate(arguments: ["update", "--check", "--json"]) { [weak self] code, stdout, stderr in
            guard let self else { return }
            self.updateActivity.label = ""
            guard !self.quitting else { return }
            guard code == 0, let status = self.decodeUpdateStatus(stdout) else {
                self.notify("无法检查更新：" + self.updateErrorText(stdout: stdout, stderr: stderr))
                return
            }
            guard status.updateAvailable else {
                self.notify("Cloud Harness 已是最新版本。")
                return
            }
            let alert = NSAlert()
            alert.messageText = "发现新版本 " + status.latestVersion
            alert.informativeText = "更新会替换当前安装的 Cloud Harness.app。安装完成后需要重启应用。"
            alert.addButton(withTitle: "安装更新")
            alert.addButton(withTitle: "取消")
            alert.beginSheetModal(for: self.window) { response in
                guard response == .alertFirstButtonReturn else { return }
                self.installAvailableUpdate()
            }
        }
    }

    private func installAvailableUpdate() {
        guard !updateActivity.busy, !quitting else { return }
        updateActivity.label = "正在安装更新…"
        runHelperUpdate(arguments: ["update", "--yes", "--json"]) { [weak self] code, stdout, stderr in
            guard let self else { return }
            self.updateActivity.label = ""
            guard !self.quitting else { return }
            guard code == 0, let result = self.decodeUpdateStatus(stdout), result.updated else {
                self.notify("无法安装更新：" + self.updateErrorText(stdout: stdout, stderr: stderr))
                return
            }
            let alert = NSAlert()
            alert.messageText = "已更新到 " + result.latestVersion
            alert.informativeText = "重启 Cloud Harness 后使用新版本。"
            alert.addButton(withTitle: "立即重启")
            alert.addButton(withTitle: "稍后")
            alert.beginSheetModal(for: self.window) { response in
                if response == .alertFirstButtonReturn { self.restartApplication() }
            }
        }
    }

    private func runHelperUpdate(arguments: [String], completion: @escaping (Int32, Data, Data) -> Void) {
        let executable = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/cloud-harness")
        DispatchQueue.global(qos: .userInitiated).async {
            let process = Process()
            let stdout = Pipe()
            let stderr = Pipe()
            process.executableURL = executable
            process.arguments = arguments
            process.standardOutput = stdout
            process.standardError = stderr
            do {
                try process.run()
                // Drain both descriptors while the helper is running. Keep only bounded diagnostics.
                var channels = [pollfd(fd: stdout.fileHandleForReading.fileDescriptor, events: Int16(POLLIN), revents: 0),
                                pollfd(fd: stderr.fileHandleForReading.fileDescriptor, events: Int16(POLLIN), revents: 0)]
                var buffers = [Data(), Data()]
                var chunk = [UInt8](repeating: 0, count: 16_384)
                let deadline = ProcessInfo.processInfo.systemUptime + 300
                while process.isRunning || channels.contains(where: { $0.fd >= 0 }) {
                    if ProcessInfo.processInfo.systemUptime >= deadline {
                        if process.isRunning { kill(process.processIdentifier, SIGKILL) }
                        DispatchQueue.main.async { completion(-1, Data(), Data("更新超时，请重试。".utf8)) }
                        return
                    }
                    guard poll(&channels, 2, 100) > 0 else { continue }
                    for i in channels.indices where channels[i].revents != 0 {
                        let count = read(channels[i].fd, &chunk, chunk.count)
                        if count > 0 {
                            if buffers[i].count < 1_048_576 { buffers[i].append(contentsOf: chunk.prefix(count)) }
                        } else if count == 0 || errno != EINTR {
                            channels[i].fd = -1
                        }
                    }
                }
                let out = buffers[0], err = buffers[1]
                let code = process.terminationStatus
                DispatchQueue.main.async { completion(code, out, err) }
            } catch {
                let err = error.localizedDescription.data(using: .utf8) ?? Data()
                DispatchQueue.main.async { completion(-1, Data(), err) }
            }
        }
    }

    private func decodeUpdateStatus(_ data: Data) -> HelperUpdateStatus? {
        try? JSONDecoder().decode(HelperUpdateStatus.self, from: data)
    }

    private func updateErrorText(stdout: Data, stderr: Data) -> String {
        let text = String(data: stderr, encoding: .utf8) ?? ""
        if !text.isEmpty { return text.trimmingCharacters(in: .whitespacesAndNewlines) }
        return (String(data: stdout, encoding: .utf8) ?? "未知错误").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func shellQuote(_ value: String) -> String {
        "'" + value.replacingOccurrences(of: "'", with: "'\\''") + "'"
    }

    private func restartApplication() {
        let path = shellQuote(Bundle.main.bundleURL.path)
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/bin/sh")
        process.arguments = ["-c", "sleep 1; open " + path]
        try? process.run()
        NSApp.terminate(nil)
    }

    @objc private func showBrowser() {
        guard !quitting else { return }
        if browser == nil { browser = BrowserWindow { [weak self] in self?.browser = nil } }
        browser?.present()
    }

    func validateMenuItem(_ menuItem: NSMenuItem) -> Bool {
        if menuItem.action == #selector(workspaceCommand(_:)) {
            guard page?.commandsAvailable == true, !openingWorkspace, window.attachedSheet == nil else { return false }
            return menuItem.representedObject as? String != "web-workbench" || page?.store.api.local == true
        }
        return !openingWorkspace && !updateActivity.busy && window.attachedSheet == nil && !quitting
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
        func command(_ menu: NSMenu, _ label: String, _ key: String, _ name: String) {
            let item = menu.addItem(withTitle: label, action: #selector(workspaceCommand(_:)), keyEquivalent: key)
            item.representedObject = name
            item.target = self
        }
        app.addItem(withTitle: "关于 Cloud Harness", action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)), keyEquivalent: "")
        app.addItem(.separator())
        command(app, "设置…", ",", "settings")
        app.addItem(.separator())
        app.addItem(withTitle: "检查更新…", action: #selector(checkForUpdates), keyEquivalent: "").target = self
        app.addItem(.separator())
        app.addItem(withTitle: "隐藏 Cloud Harness", action: #selector(NSApplication.hide(_:)), keyEquivalent: "h")
        app.addItem(withTitle: "退出 Cloud Harness", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")

        let file = submenu("文件")
        command(file, "新对话", "n", "new-chat")
        command(file, "重命名对话…", "", "rename-session")
        command(file, "归档或取消归档对话", "", "archive-session")
        command(file, "删除对话…", "", "delete-session")
        file.addItem(.separator())
        file.addItem(withTitle: "打开工作区…", action: #selector(chooseWorkspace), keyEquivalent: "o").target = self
        file.addItem(withTitle: "输入工作区路径…", action: #selector(enterWorkspacePath), keyEquivalent: "").target = self
        file.addItem(withTitle: "最近工作区", action: nil, keyEquivalent: "").submenu = recentMenu
        refreshRecent()
        file.addItem(withTitle: "关闭窗口", action: #selector(NSWindow.performClose(_:)), keyEquivalent: "w")

        let edit = submenu("编辑")
        for (title, selector, key) in [("撤销", "undo:", "z"), ("重做", "redo:", "Z"),
                                       ("剪切", "cut:", "x"), ("复制", "copy:", "c"),
                                       ("粘贴", "paste:", "v"), ("全选", "selectAll:", "a")] {
            edit.addItem(withTitle: title, action: NSSelectorFromString(selector), keyEquivalent: key)
        }
        let view = submenu("显示")
        command(view, "切换侧栏", "b", "sidebar")
        command(view, "运行详情", "i", "toggle-inspector")
        view.items.last?.keyEquivalentModifierMask = [.command, .option]
        command(view, "停止运行", ".", "stop")
        command(view, "打开 Web 工作台", "", "web-workbench")
        let openBrowser = view.addItem(withTitle: "内置浏览器", action: #selector(showBrowser), keyEquivalent: "b")
        openBrowser.keyEquivalentModifierMask = [.command, .option]
        openBrowser.target = self
        let windows = submenu("窗口")
        windows.addItem(withTitle: "最小化", action: #selector(NSWindow.performMiniaturize(_:)), keyEquivalent: "m")
        windows.addItem(withTitle: "缩放", action: #selector(NSWindow.performZoom(_:)), keyEquivalent: "")
        windows.addItem(withTitle: "进入全屏", action: #selector(NSWindow.toggleFullScreen(_:)), keyEquivalent: "f").keyEquivalentModifierMask = [.command, .control]
        windows.addItem(.separator())
        windows.addItem(withTitle: "前置全部窗口", action: #selector(NSApplication.arrangeInFront(_:)), keyEquivalent: "")
        NSApp.windowsMenu = windows
        NSApp.mainMenu = menu
    }
}
