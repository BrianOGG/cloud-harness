import AppKit

// Opt-in CI automation of the packaged native UI, driven through the same store the views use.
@MainActor
enum DesktopSmoke {
    static let requestedTheme: String? = {
        guard let theme = ProcessInfo.processInfo.environment["CLOUD_HARNESS_SMOKE_THEME"],
              ["light", "dark"].contains(theme) else { return nil }
        return theme
    }()
    private(set) static var stage = "启动工作区服务"

    /// Returns nil on success, or the reason the packaged workspace is not usable.
    static func run(_ store: WorkspaceStore, window: NSWindow) async -> String? {
        func wait(_ name: String, seconds: Double = 40, until done: () -> Bool) async -> Bool {
            stage = name
            let deadline = Date().addingTimeInterval(seconds)
            while !done() {
                if Date() > deadline { return false }
                try? await Task.sleep(for: .milliseconds(100))
            }
            return true
        }
        guard await wait("加载会话列表", until: { !store.loadingSessions }) else { return "会话列表未加载。" }
        if let error = store.errorMessage { return "认证请求失败：" + error }
        if let theme = requestedTheme {
            let dark = window.effectiveAppearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua
            guard dark == (theme == "dark") else { return "窗口外观与请求的主题不一致。" }
        }
        guard capture("01-new-chat", window: window) else { return "无法保存新对话截图。" }
        stage = "发送消息"
        guard await store.send("桌面验收：请用一句话回复。"), let session = store.selection else {
            return "消息未被接受：" + (store.errorMessage ?? "未知错误")
        }
        guard await wait("等待回复", until: {
            store.errorMessage != nil || (store.activeRun == nil && store.messages.contains { $0.role == "assistant" })
        }) else { return "未收到回复。" }
        if let error = store.errorMessage { return "运行失败：" + error }
        guard store.sessions.contains(where: { $0.id == session }) else { return "新会话未出现在侧栏。" }
        guard capture("02-chat-completed", window: window) else { return "无法保存对话截图。" }
        guard let panels = WorkspacePanels.state(for: store) else { return "找不到工作台。" }
        panels.show(.inspector)
        let runs = RunsStore.of(store)
        guard await wait("显示已完成的运行详情", until: {
            runs.inspectedRun?.sessionId == session && runs.inspectedRun?.active == false
        }), let run = runs.inspectedRun,
              let changes = try? await store.api.changes(run.id), changes.fileCount == 0
        else { return "无法确认纯文本回复没有改动文件。" }
        let command = TraceCall(id: "fixture", name: "run_command", status: "completed",
                                result: .init(ok: true, data: .object(["exit_code": .number(1)])))
        guard command.failed else { return "非零退出的命令未标为失败。" }
        let frame = window.frame
        defer { window.setFrame(frame, display: true); panels.close() }
        // Let SwiftUI and AppKit commit the observed inspector and window
        // geometry before sampling either screenshot in the CI fixture.
        await Task.yield()
        window.contentView?.layoutSubtreeIfNeeded()
        window.displayIfNeeded()
        guard capture("03-run-summary", window: window) else { return "无法保存运行详情截图。" }
        window.setContentSize(NSSize(width: 860, height: 580))
        await Task.yield()
        window.contentView?.layoutSubtreeIfNeeded()
        window.displayIfNeeded()
        guard capture("04-compact-workbench", window: window) else { return "无法保存窄窗工作台截图。" }
        stage = "done"
        return nil
    }

    // Try WindowServer first. A runner without Screen Recording permission falls back to the AppKit display cache.
    static func capture(_ name: String, window: NSWindow) -> Bool {
        // Existing command-line smoke callers need no screenshot directory.
        guard let directory = ProcessInfo.processInfo.environment["CLOUD_HARNESS_SMOKE_EVIDENCE"],
              !directory.isEmpty else { return true }
        let folder = URL(fileURLWithPath: directory, isDirectory: true)
        guard (try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)) != nil else { return false }
        let output = folder.appendingPathComponent(name + ".png")
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
        process.arguments = ["-x", "-l", String(window.windowNumber), output.path]
        if (try? process.run()) != nil {
            process.waitUntilExit()
            if process.terminationStatus == 0, let image = NSImage(contentsOf: output), image.size.width > 100 {
                print("Desktop smoke capture: \(name) source=WindowServer screencapture")
                return true
            }
        }
        guard let frame = window.contentView?.superview,
              let bitmap = frame.bitmapImageRepForCachingDisplay(in: frame.bounds) else { return false }
        frame.cacheDisplay(in: frame.bounds, to: bitmap)
        guard let png = bitmap.representation(using: .png, properties: [:]),
              (try? png.write(to: output)) != nil else { return false }
        print("Desktop smoke capture: \(name) source=AppKit display cache")
        return true
    }
}
