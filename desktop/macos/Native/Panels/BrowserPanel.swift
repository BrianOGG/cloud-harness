import AppKit
import SwiftUI

@MainActor
@Observable
final class BrowserModel {
    let api: APIClient
    let session: String
    var status: BrowserPanelStatus?
    var address = ""
    // A successful address-bar action is not a change in the input-control lease.
    private(set) var manualDestination: String?
    var error: String?
    var navigating = false
    var hasFrame = false
    private(set) var zoom = 100
    private(set) var maximumZoom = 175
    /// Present while this window holds control of the page.
    var token: String?
    @ObservationIgnored weak var view: BrowserFrameView?
    @ObservationIgnored private var tasks: [Task<Void, Never>] = []
    @ObservationIgnored private var queue: [[String: Any]] = []
    @ObservationIgnored private var flushing = false
    @ObservationIgnored private var editing = false
    @ObservationIgnored private var desiredViewport = NSSize(width: 1280, height: 800)
    @ObservationIgnored private var sentViewport = NSSize(width: 1280, height: 800)
    @ObservationIgnored private var viewportTask: Task<Void, Never>?

    init(api: APIClient, session: String) {
        self.api = api
        self.session = session
    }

    var controlling: Bool { token != nil }
    var controlledElsewhere: Bool { !controlling && status?.control?.owner == "user" }

    var message: String? {
        guard let status else { return "正在连接浏览器。" }
        if !status.enabled { return "此服务未启用内置浏览器。" }
        if !status.available { return "主机未安装 Chromium 或 Chrome。" }
        if status.starting == true { return "正在启动浏览器。" }
        if !status.active { return "输入网址，或等待 Agent 打开网页。" }
        if !status.ready { return "正在连接浏览器。" }
        return hasFrame ? nil : "等待浏览器画面。"
    }

    func start() {
        stop()
        tasks = [
            Task {
                while !Task.isCancelled {
                    await refresh()
                    try? await Task.sleep(for: .seconds(2))
                }
            },
            Task {
                while !Task.isCancelled {
                    if status?.active == true {
                        do {
                            for try await frame in api.browserFrames(session) {
                                hasFrame = true
                                view?.show(frame)
                            }
                        } catch {}
                    }
                    try? await Task.sleep(for: .milliseconds(800))
                }
            },
            Task {
                while !Task.isCancelled {
                    try? await Task.sleep(for: .seconds(5))
                    guard let token, !Task.isCancelled else { continue }
                    do { _ = try await api.browserHeartbeat(session, token: token) }
                    catch { if !Task.isCancelled && self.token == token { lost(error) } }
                }
            },
        ]
    }

    func stop() {
        tasks.forEach { $0.cancel() }
        tasks = []
    }

    /// Hands control back before the panel goes away so the agent is not blocked until the lease expires.
    func leave() {
        stop()
        viewportTask?.cancel()
        viewportTask = nil
        let releaseToken = token
        token = nil
        queue.removeAll()
        Task { [api, session] in
            _ = try? await api.browserViewport(session, width: 1280, height: 800)
            if let releaseToken { _ = try? await api.browserRelease(session, token: releaseToken) }
        }
    }

    func setEditing(_ editing: Bool) { self.editing = editing }

    func setZoom(_ value: Int) {
        zoom = min(maximumZoom, max(75, value))
        viewportDidResize(desiredViewport)
    }

    /// Debounce live surface resizing; CDP viewport changes reflow the page, so
    /// sending every AppKit layout pass would make dragging the divider jittery.
    func viewportDidResize(_ size: NSSize) {
        guard size.width >= 240, size.height >= 240 else { return }
        // Keep both CSS dimensions above Chromium's minimum at every zoom step.
        maximumZoom = min(175, Int(min(size.width, size.height) / 240 * 4) * 25)
        zoom = min(zoom, maximumZoom)
        desiredViewport = size
        viewportTask?.cancel()
        viewportTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(180))
            guard !Task.isCancelled, let self else { return }
            await self.syncViewport()
        }
    }

    private func syncViewport() async {
        guard status?.active == true else { return }
        let factor = CGFloat(zoom) / 100
        let width = min(1280, max(240, Int((desiredViewport.width / factor).rounded())))
        let height = min(1000, max(240, Int((desiredViewport.height / factor).rounded())))
        guard width != Int(sentViewport.width) || height != Int(sentViewport.height) else { return }
        do {
            try await api.browserViewport(session, width: width, height: height)
            sentViewport = NSSize(width: width, height: height)
        } catch {}
    }

    private func refresh() async {
        let previous = token
        do {
            let next = try await api.browserStatus(session)
            guard !Task.isCancelled, previous == token else { return }
            status = next
            if !editing, !navigating, let url = next.url, url != "about:blank" { address = url }
            if token != nil, next.control?.owner != "user" {
                token = nil
                queue.removeAll()
            }
            if !next.active { hasFrame = false } else { await syncViewport() }
        } catch {
            if status == nil { self.error = panelMessage(error) }
        }
    }

    func navigate(to destination: URL? = nil) async {
        guard !controlledElsewhere else { return }
        var target = (destination?.absoluteString ?? address).trimmingCharacters(in: .whitespaces)
        guard !target.isEmpty else { return }
        if !target.contains("://") { target = (target.hasPrefix("localhost") || target.hasPrefix("127.") ? "http://" : "https://") + target }
        guard let url = URL(string: target), let host = url.host, !host.isEmpty,
              ["http", "https"].contains(url.scheme?.lowercased() ?? ""),
              url.user == nil, url.password == nil, (1...65535).contains(url.port ?? 80) else {
            error = "请输入不含用户名或密码的 HTTP 或 HTTPS 网址，端口范围为 1–65535。"
            return
        }
        navigating = true
        address = target
        defer { navigating = false }
        do {
            let page = try await api.browserNavigate(session, url: target, token: token)
            address = page.url
            manualDestination = page.url
            error = nil
            await refresh()
            await syncViewport()
        } catch { self.error = panelMessage(error) }
    }

    func takeControl() async {
        guard !controlledElsewhere, !controlling else { return }
        do {
            let control = try await api.browserAcquire(session)
            guard let token = control.controlToken, !token.isEmpty else { throw APIError(status: 0, message: "浏览器控制权响应不完整。") }
            self.token = token
            error = nil
            view?.window?.makeFirstResponder(view)
        } catch { self.error = panelMessage(error) }
    }

    /// Sends the browser-side navigation mouse buttons through the same audited input path as manual control.
    func navigateHistory(back: Bool) async {
        if token == nil { await takeControl() }
        guard token != nil else { return }
        let button = back ? "back" : "forward"
        let bit = back ? 8 : 16
        let x = Double(Int(sentViewport.width)) / 2, y = Double(Int(sentViewport.height)) / 2
        enqueue(["type": "mouse_move", "x": x, "y": y, "button": "none", "buttons": 0, "modifiers": 0])
        enqueue(["type": "mouse_down", "x": x, "y": y, "button": button, "buttons": bit, "click_count": 1, "modifiers": 0])
        enqueue(["type": "mouse_up", "x": x, "y": y, "button": button, "buttons": 0, "click_count": 1, "modifiers": 0])
    }

    func releaseControl() async {
        guard let token else { return }
        self.token = nil
        error = nil
        queue.removeAll()
        do { _ = try await api.browserRelease(session, token: token) }
        catch { self.error = "交还控制失败，控制权将在超时后自动释放。" }
        await refresh()
    }

    private func lost(_ error: Error) {
        token = nil
        queue.removeAll()
        self.error = (error as? APIError)?.message ?? "浏览器控制权已失效。"
    }

    func enqueue(_ event: [String: Any]) {
        guard controlling else { return }
        // Only the latest pointer position matters while a batch is in flight.
        if event["type"] as? String == "mouse_move", queue.last?["type"] as? String == "mouse_move" { queue.removeLast() }
        queue.append(event)
        guard !flushing else { return }
        flushing = true
        Task {
            defer { flushing = false }
            while let token, !queue.isEmpty {
                let batch = Array(queue.prefix(32))
                queue.removeFirst(batch.count)
                do { try await api.browserInput(session, token: token, events: batch) }
                catch { if self.token == token { lost(error); return } }
                // Pointer moves arrive far faster than the page needs them.
                try? await Task.sleep(for: .milliseconds(25))
            }
        }
    }
}

struct BrowserPanel: View {
    let api: APIClient
    let session: String?
    @Binding var destination: URL?

    var body: some View {
        if let session {
            BrowserSessionView(model: BrowserModel(api: api, session: session), destination: $destination)
        } else {
            ContentUnavailableView("选择对话开始浏览", systemImage: "globe", description: Text("从侧栏选择一个对话，或发送第一条消息，再输入网址。"))
        }
    }
}

private struct BrowserSessionView: View {
    @State var model: BrowserModel
    @Binding var destination: URL?
    @FocusState private var addressFocused: Bool
    @State private var showingTools = false

    private var pageURL: URL? {
        guard let value = model.status?.url, let url = URL(string: value),
              ["https", "http"].contains(url.scheme?.lowercased() ?? "") else { return nil }
        return url
    }

    private var browserTools: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text("缩放")
                Spacer()
                Button("缩小", systemImage: "minus") { model.setZoom(model.zoom - 25) }
                    .labelStyle(.iconOnly).disabled(model.zoom <= 75)
                Button("\(model.zoom)%") { model.setZoom(100) }.monospacedDigit().help("恢复原始大小")
                Button("放大", systemImage: "plus") { model.setZoom(model.zoom + 25) }
                    .labelStyle(.iconOnly).disabled(model.zoom >= model.maximumZoom)
            }
            Divider()
            Button("复制网址", systemImage: "link") {
                if let pageURL { RunsFormat.copy(pageURL.absoluteString) }
                showingTools = false
            }.disabled(pageURL == nil)
            Button("复制当前画面", systemImage: "camera") {
                model.view?.copyFrame()
                showingTools = false
            }.disabled(!model.hasFrame)
            Button("在系统浏览器打开", systemImage: "arrow.up.right.square") {
                if let pageURL { NSWorkspace.shared.open(pageURL) }
                showingTools = false
            }.disabled(pageURL == nil)
        }
        .buttonStyle(NativeQuietButtonStyle())
        .font(.callout).padding(12).frame(width: 220)
    }

    var body: some View {
        @Bindable var model = model
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                if model.status?.active == true, !model.controlledElsewhere {
                    Button("后退", systemImage: "chevron.left") { Task { await model.navigateHistory(back: true) } }
                        .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle())
                        .keyboardShortcut("[", modifiers: .command).help("后退（⌘[，会接管浏览器控制）")
                    Button("前进", systemImage: "chevron.right") { Task { await model.navigateHistory(back: false) } }
                        .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle())
                        .keyboardShortcut("]", modifiers: .command).help("前进（⌘]，会接管浏览器控制）")
                    Button("重新载入", systemImage: "arrow.clockwise") { Task { await model.navigate() } }
                        .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle()).disabled(model.address.isEmpty || model.navigating)
                        .keyboardShortcut("r", modifiers: .command).help("重新载入（⌘R）")
                }
                TextField("输入网址", text: $model.address)
                    .disabled(model.controlledElsewhere)
                    .textFieldStyle(.plain).focused($addressFocused)
                    .padding(.horizontal, 8).frame(height: 28)
                    .background(NativeDesign.canvas, in: RoundedRectangle(cornerRadius: 8))
                    .overlay {
                        RoundedRectangle(cornerRadius: 8)
                            .strokeBorder(addressFocused ? Color.accentColor.opacity(0.75) : NativeDesign.hairline)
                            .allowsHitTesting(false)
                    }
                    .onSubmit {
                        addressFocused = false
                        Task { await model.navigate() }
                    }
                    .onChange(of: addressFocused) { model.setEditing(addressFocused) }
                if model.navigating { ProgressView().controlSize(.small) }
                if model.controlling {
                    Button("交还控制", systemImage: "hand.raised.slash") { Task { await model.releaseControl() } }
                        .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle())
                        .help("把浏览器交还给 Agent")
                } else if model.status?.active == true, !model.controlledElsewhere {
                    Button("接管控制", systemImage: "hand.point.up.left") { Task { await model.takeControl() } }
                        .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle())
                        .disabled(model.status?.ready != true).help("接管后可用鼠标和键盘直接操作页面")
                }
                Button("浏览器工具", systemImage: "ellipsis") { showingTools.toggle() }
                    .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle())
                    .help("缩放、复制和打开网页")
                    .popover(isPresented: $showingTools) { browserTools }
            }
            .padding(.horizontal, 12).padding(.vertical, 8).background(.bar)
            .background { Button("") { addressFocused = true }.keyboardShortcut("l", modifiers: .command).hidden() }
            if let error = model.error { PanelError(message: error) }
            Divider()
            ZStack {
                NativeDesign.canvas
                BrowserSurface(model: model)
                if let message = model.message {
                    ContentUnavailableView("浏览器", systemImage: "globe", description: Text(message))
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .background(NativeDesign.canvas)
                }
            }
            if model.message == nil || model.controlling {
                HStack(spacing: 6) {
                    Image(systemName: model.controlling || model.controlledElsewhere ? "person" : "cpu")
                    Text(model.controlledElsewhere ? "其他窗口正在控制，只读预览" : model.controlling ? "你正在控制" : "Agent 可操作 · 未手动接管")
                        .fixedSize(horizontal: true, vertical: false)
                    Spacer()
                    if let url = model.manualDestination, url == model.status?.url {
                        Label("手动打开", systemImage: "return").lineLimit(1).help(url)
                    } else if let title = model.status?.title, !title.isEmpty {
                        Text(title).lineLimit(1)
                    }
                }
                .font(.caption).foregroundStyle(.secondary)
                .padding(.horizontal, 12).padding(.vertical, 5).background(.bar)
            }
        }
        .onAppear { model.start() }
        .onChange(of: destination, initial: true) {
            guard let url = destination else { return }
            destination = nil
            addressFocused = false
            Task { await model.navigate(to: url) }
        }
        .onDisappear { model.leave() }
    }
}

private struct BrowserSurface: NSViewRepresentable {
    let model: BrowserModel

    func makeNSView(context: Context) -> BrowserFrameView {
        let view = BrowserFrameView(model: model)
        model.view = view
        return view
    }

    func updateNSView(_ view: BrowserFrameView, context: Context) {}
}

/// Shows the latest frame and forwards mouse and keyboard events in viewport coordinates.
final class BrowserFrameView: NSView {
    private let model: BrowserModel
    private var image: NSImage?
    private var viewport = NSSize(width: 1280, height: 800)
    private var buttons = 0
    private var tracking: NSTrackingArea?

    init(model: BrowserModel) {
        self.model = model
        super.init(frame: .zero)
        setAccessibilityLabel("浏览器画面")
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override var isFlipped: Bool { true }
    override var acceptsFirstResponder: Bool { true }
    override func becomeFirstResponder() -> Bool { needsDisplay = true; return true }
    override func resignFirstResponder() -> Bool { needsDisplay = true; return true }

    override func layout() {
        super.layout()
        MainActor.assumeIsolated { model.viewportDidResize(bounds.size) }
    }

    func show(_ frame: BrowserFrame) {
        guard let next = NSImage(data: frame.data) else { return }
        image = next
        if frame.viewportWidth > 0, frame.viewportHeight > 0 { viewport = NSSize(width: frame.viewportWidth, height: frame.viewportHeight) }
        needsDisplay = true
    }

    func copyFrame() {
        guard let image else { return }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.writeObjects([image])
    }

    private var content: NSRect {
        guard bounds.width > 0, bounds.height > 0 else { return .zero }
        let scale = min(bounds.width / viewport.width, bounds.height / viewport.height)
        let size = NSSize(width: viewport.width * scale, height: viewport.height * scale)
        return NSRect(x: (bounds.width - size.width) / 2, y: (bounds.height - size.height) / 2, width: size.width, height: size.height)
    }

    override func draw(_ dirtyRect: NSRect) {
        guard let image else { return }
        let rect = content
        image.draw(in: rect, from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true, hints: [.interpolation: NSImageInterpolation.high.rawValue])
        if controlling, window?.firstResponder === self {
            NSColor.controlAccentColor.setStroke()
            let ring = NSBezierPath(rect: rect.insetBy(dx: 1, dy: 1))
            ring.lineWidth = 2
            ring.stroke()
        }
    }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        if let tracking { removeTrackingArea(tracking) }
        let area = NSTrackingArea(rect: .zero, options: [.mouseMoved, .activeInKeyWindow, .inVisibleRect], owner: self)
        addTrackingArea(area)
        tracking = area
    }

    private var controlling: Bool { MainActor.assumeIsolated { model.controlling } }

    private func send(_ event: [String: Any]) {
        MainActor.assumeIsolated { model.enqueue(event) }
    }

    /// Clicks in the letterbox only focus the view; drags that leave the page are clamped to its edge.
    private func point(_ event: NSEvent, clamp: Bool) -> NSPoint? {
        let rect = content
        guard rect.width > 0 else { return nil }
        let location = convert(event.locationInWindow, from: nil)
        guard clamp || rect.contains(location) else { return nil }
        let x = min(rect.maxX, max(rect.minX, location.x)), y = min(rect.maxY, max(rect.minY, location.y))
        return NSPoint(x: (x - rect.minX) / rect.width * viewport.width, y: (y - rect.minY) / rect.height * viewport.height)
    }

    // CDP modifier bits are Alt=1, Control=2, Meta=4, Shift=8.
    private func modifiers(_ event: NSEvent) -> Int {
        let flags = event.modifierFlags
        return (flags.contains(.option) ? 1 : 0) | (flags.contains(.control) ? 2 : 0) | (flags.contains(.command) ? 4 : 0) | (flags.contains(.shift) ? 8 : 0)
    }

    private static func button(_ number: Int) -> (name: String, bit: Int) {
        switch number {
        case 0: ("left", 1)
        case 1: ("right", 2)
        case 2: ("middle", 4)
        case 3: ("back", 8)
        default: ("forward", 16)
        }
    }

    private func mouse(_ type: String, _ event: NSEvent) {
        guard controlling else { return }
        let (name, bit) = Self.button(event.buttonNumber)
        let pressed = type == "mouse_down"
        if pressed { window?.makeFirstResponder(self) }
        // A release is still delivered when the drag ended outside the page.
        guard let point = point(event, clamp: !pressed) else { return }
        if pressed { buttons |= bit } else { buttons &= ~bit }
        send(["type": type, "x": point.x, "y": point.y, "button": name, "buttons": buttons,
              "click_count": max(1, event.clickCount), "modifiers": modifiers(event)])
    }

    private func move(_ event: NSEvent) {
        guard controlling, let point = point(event, clamp: buttons != 0) else { return }
        send(["type": "mouse_move", "x": point.x, "y": point.y, "button": "none", "buttons": buttons, "modifiers": modifiers(event)])
    }

    override func mouseDown(with event: NSEvent) {
        if controlling { mouse("mouse_down", event) } else { window?.makeFirstResponder(self) }
    }
    override func mouseUp(with event: NSEvent) { mouse("mouse_up", event) }
    override func rightMouseDown(with event: NSEvent) { mouse("mouse_down", event) }
    override func rightMouseUp(with event: NSEvent) { mouse("mouse_up", event) }
    override func otherMouseDown(with event: NSEvent) { mouse("mouse_down", event) }
    override func otherMouseUp(with event: NSEvent) { mouse("mouse_up", event) }
    override func mouseMoved(with event: NSEvent) { move(event) }
    override func mouseDragged(with event: NSEvent) { move(event) }
    override func rightMouseDragged(with event: NSEvent) { move(event) }
    override func otherMouseDragged(with event: NSEvent) { move(event) }

    override func scrollWheel(with event: NSEvent) {
        guard controlling, let point = point(event, clamp: false) else { super.scrollWheel(with: event); return }
        let scale: CGFloat = event.hasPreciseScrollingDeltas ? 1 : 16
        send(["type": "wheel", "x": point.x, "y": point.y, "delta_x": -event.scrollingDeltaX * scale, "delta_y": -event.scrollingDeltaY * scale,
              "modifiers": modifiers(event)])
    }

    // MARK: Keyboard

    /// macOS key code → DOM `key`, DOM `code`, Windows virtual key code.
    private static let named: [UInt16: (String, String, Int)] = [
        36: ("Enter", "Enter", 13), 76: ("Enter", "NumpadEnter", 13), 48: ("Tab", "Tab", 9), 51: ("Backspace", "Backspace", 8),
        53: ("Escape", "Escape", 27), 117: ("Delete", "Delete", 46),
        123: ("ArrowLeft", "ArrowLeft", 37), 126: ("ArrowUp", "ArrowUp", 38), 124: ("ArrowRight", "ArrowRight", 39), 125: ("ArrowDown", "ArrowDown", 40),
        115: ("Home", "Home", 36), 119: ("End", "End", 35), 116: ("PageUp", "PageUp", 33), 121: ("PageDown", "PageDown", 34),
        122: ("F1", "F1", 112), 120: ("F2", "F2", 113), 99: ("F3", "F3", 114), 118: ("F4", "F4", 115), 96: ("F5", "F5", 116), 97: ("F6", "F6", 117),
        98: ("F7", "F7", 118), 100: ("F8", "F8", 119), 101: ("F9", "F9", 120), 109: ("F10", "F10", 121), 103: ("F11", "F11", 122), 111: ("F12", "F12", 123),
    ]

    private func keyEvent(_ type: String, _ event: NSEvent) -> [String: Any]? {
        var payload: [String: Any] = ["type": type, "modifiers": modifiers(event)]
        if let (key, code, virtual) = Self.named[event.keyCode] {
            payload["key"] = key; payload["code"] = code; payload["windows_virtual_key_code"] = virtual
            return payload
        }
        if event.keyCode == 49 {
            payload["key"] = " "; payload["code"] = "Space"; payload["windows_virtual_key_code"] = 32
            return payload
        }
        guard let key = event.characters, !key.isEmpty, key.utf8.count <= 64 else { return nil }
        payload["key"] = key
        if let scalar = event.charactersIgnoringModifiers?.uppercased().unicodeScalars.first, scalar.isASCII {
            if scalar.properties.isAlphabetic { payload["code"] = "Key" + String(scalar); payload["windows_virtual_key_code"] = Int(scalar.value) }
            else if ("0"..."9").contains(Character(scalar)) { payload["code"] = "Digit" + String(scalar); payload["windows_virtual_key_code"] = Int(scalar.value) }
        }
        return payload
    }

    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        // While controlling, ⌘ shortcuts such as ⌘A/⌘C belong to the page; ⌘V pastes the Mac clipboard as text.
        guard controlling, window?.firstResponder === self, event.modifierFlags.contains(.command),
              let key = event.charactersIgnoringModifiers?.lowercased(), ["a", "c", "x", "z", "v"].contains(key) else { return super.performKeyEquivalent(with: event) }
        if key == "v" {
            if let text = NSPasteboard.general.string(forType: .string), !text.isEmpty { send(["type": "text", "text": text]) }
            return true
        }
        // Keep Chromium shortcuts on Control, except macOS select-all: injected
        // modifier state alone does not run that editing command through CDP.
        for type in ["key_down", "key_up"] {
            var payload: [String: Any] = ["type": type, "key": key, "code": "Key" + key.uppercased(),
                                          "windows_virtual_key_code": Int(key.uppercased().unicodeScalars.first!.value), "modifiers": key == "a" ? 4 : 2]
            if key == "a", type == "key_down" { payload["commands"] = ["selectAll"] }
            send(payload)
        }
        return true
    }

    override func keyDown(with event: NSEvent) {
        guard controlling else { super.keyDown(with: event); return }
        let flags = event.modifierFlags
        let printable = Self.named[event.keyCode] == nil && !flags.contains(.control) && !flags.contains(.command)
        if printable {
            // Text goes through the input method so composed characters arrive whole via insertText.
            interpretKeyEvents([event])
        } else if let payload = keyEvent("key_down", event) {
            if event.keyCode == 49 { spaceDown = true }
            send(payload)
        }
    }

    override func keyUp(with event: NSEvent) {
        guard controlling else { super.keyUp(with: event); return }
        let flags = event.modifierFlags
        if event.keyCode == 49 {
            if spaceDown, let payload = keyEvent("key_up", event) { send(payload) }
            spaceDown = false
            return
        }
        guard Self.named[event.keyCode] != nil || flags.contains(.control) || flags.contains(.command), let payload = keyEvent("key_up", event) else { return }
        send(payload)
    }

    override func insertText(_ insertString: Any) {
        let text = (insertString as? NSAttributedString)?.string ?? insertString as? String ?? ""
        guard !text.isEmpty else { return }
        // A plain space also activates the focused control, so the page needs the key as well as the text.
        // Whatever else the input method or layout produced for the Space key is sent as text only.
        if text == " ", let event = NSApp.currentEvent, event.type == .keyDown, event.keyCode == 49, let payload = keyEvent("key_down", event) {
            spaceDown = true
            send(payload)
        }
        send(["type": "text", "text": text])
    }

    override func doCommand(by selector: Selector) {}

    private var spaceDown = false
}
