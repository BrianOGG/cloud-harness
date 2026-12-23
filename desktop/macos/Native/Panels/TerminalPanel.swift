import AppKit
import SwiftUI

@MainActor
@Observable
final class TerminalModel {
    enum Status: Equatable {
        case connecting, running, exited(Int), failed(String)
        case closing, closeFailed(String), closed
    }

    let api: APIClient
    let session: String?
    var status = Status.connecting
    var shell = ""
    private(set) var inputFailure: String?
    @ObservationIgnored var emulator = TerminalEmulator(cols: 80, rows: 24)
    @ObservationIgnored weak var view: TerminalNSView?
    @ObservationIgnored private var id: String?
    @ObservationIgnored private var streaming: Task<Void, Never>?
    @ObservationIgnored private var writer: Task<Void, Never>?
    @ObservationIgnored private var input: AsyncStream<String>.Continuation?
    @ObservationIgnored private var resizing: Task<Void, Never>?

    init(api: APIClient, session: String?) {
        self.api = api
        self.session = session
    }

    func connect(restart: Bool = false) {
        if case .closing = status { return }
        if case .closeFailed = status { return }
        stop()
        id = nil
        inputFailure = nil
        status = .connecting
        let cols = emulator.cols, rows = emulator.rows
        streaming = Task {
            do {
                let info = try await api.ensureTerminal(session: session, cols: cols, rows: rows, restart: restart)
                try Task.checkCancellation()
                id = info.id
                shell = info.shell
                status = info.running ? .running : .exited(info.exitCode)
                if info.running { startWriter(info.id) }
                // Input sent while the stream reconnects is kept by the server; a dropped stream replays a snapshot.
                while !Task.isCancelled {
                    do {
                        for try await event in api.terminalStream(info.id) {
                            try Task.checkCancellation()
                            switch event {
                            case .snapshot(let data, let running, let code):
                                emulator.reset()
                                emulator.feed(data)
                                status = running ? .running : .exited(code)
                            case .output(let data): emulator.feed(data)
                            case .exit(let code): status = .exited(code)
                            }
                            view?.contentChanged()
                        }
                    } catch is CancellationError { return }
                    catch let error as APIError where error.status == 404 || error.status == 501 { throw error }
                    catch {}
                    if case .exited = status { return }
                    try await Task.sleep(for: .seconds(1))
                }
            } catch is CancellationError {
            } catch {
                if !Task.isCancelled { status = .failed(panelMessage(error)) }
            }
        }
    }

    private func startWriter(_ id: String) {
        let (stream, continuation) = AsyncStream.makeStream(of: String.self)
        input = continuation
        writer = Task { [weak self, api] in
            // Do not send subsequent bytes after a missing response: some bytes
            // may already have arrived, and silently replaying them is unsafe.
            for await text in stream {
                guard !Task.isCancelled else { return }
                do {
                    try await api.terminalInput(id, text)
                } catch {
                    guard !Task.isCancelled, let self, self.id == id else { return }
                    self.input?.finish()
                    self.input = nil
                    self.inputFailure = "输入可能未完整送达。已暂停后续输入，不会重放按键："
                        + panelMessage(error)
                    return
                }
            }
        }
    }

    func resumeInput() {
        guard status == .running, inputFailure != nil, input == nil, let id else { return }
        inputFailure = nil
        startWriter(id)
    }

    var canRestart: Bool {
        switch status {
        case .closing, .closeFailed: false
        default: true
        }
    }

    func send(_ text: String) {
        guard status == .running, !text.isEmpty else { return }
        input?.yield(text)
    }

    func resize(cols: Int, rows: Int) {
        guard cols != emulator.cols || rows != emulator.rows else { return }
        emulator.resize(cols: cols, rows: rows)
        resizing?.cancel()
        resizing = Task {
            try? await Task.sleep(for: .milliseconds(120))
            guard !Task.isCancelled, let id else { return }
            try? await api.terminalResize(id, cols: cols, rows: rows)
        }
    }

    /// Stops following the shell; it keeps running on the server and is rejoined on the next connect.
    func stop() {
        streaming?.cancel()
        writer?.cancel()
        input?.finish()
        input = nil
    }

    func end() {
        guard status != .closing, let id else { return }
        stop()
        status = .closing
        Task {
            do {
                try await api.closeTerminal(id)
            } catch let error as APIError where error.status == 404 {
                // A prior DELETE may have succeeded even though its reply was lost.
            } catch {
                status = .closeFailed("无法确认 Shell 已关闭：" + panelMessage(error))
                return
            }
            self.id = nil
            inputFailure = nil
            status = .closed
        }
    }
}

struct TerminalPanel: View {
    @State private var model: TerminalModel

    init(api: APIClient, session: String?) {
        _model = State(initialValue: TerminalModel(api: api, session: session))
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 7) {
                Text(model.shell.isEmpty ? "Shell" : model.shell)
                    .font(.caption).foregroundStyle(.secondary).lineLimit(1)
                Spacer()
                Button("重新启动", systemImage: "arrow.clockwise") { model.connect(restart: true) }
                    .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle()).help("重新启动 Shell").disabled(!model.canRestart)
                Button("结束", systemImage: "xmark.circle") { model.end() }
                    .labelStyle(.iconOnly).buttonStyle(NativeQuietButtonStyle()).help("结束 Shell").disabled(model.status != .running)
            }
            .padding(.horizontal, 10).padding(.vertical, 6)
            .background(.bar)
            Divider()
            switch model.status {
            case .failed(let message): PanelError(message: message) { model.connect() }
            case .closing:
                ProgressView("正在关闭 Shell…").controlSize(.small).padding(6)
            case .closeFailed(let message):
                PanelError(message: message) { model.end() }
            case .closed:
                Label("Shell 已关闭", systemImage: "stop.circle").font(.callout).padding(6)
            case .exited(let code):
                HStack {
                    Label("Shell 已退出（退出码 \(code)）", systemImage: "stop.circle").font(.callout)
                    Spacer()
                    Button("重新启动") { model.connect(restart: true) }.controlSize(.small)
                }
                .padding(.horizontal, 12).padding(.vertical, 6).background(.bar)
            default: EmptyView()
            }
            if model.status == .running, let inputFailure = model.inputFailure {
                HStack {
                    Text(inputFailure).font(.callout)
                    Spacer()
                    Button("恢复输入") { model.resumeInput() }.controlSize(.small)
                }
                .padding(.horizontal, 12).padding(.vertical, 6).background(.bar)
            }
            TerminalSurface(model: model)
                .padding(10)
                .overlay { if model.status == .connecting { ProgressView() } }
        }
        .onAppear { model.connect() }
        .onDisappear { model.stop() }
    }
}

private struct TerminalSurface: NSViewRepresentable {
    let model: TerminalModel

    func makeNSView(context: Context) -> TerminalNSView {
        let view = TerminalNSView(model: model)
        model.view = view
        return view
    }

    func updateNSView(_ view: TerminalNSView, context: Context) {}
}

/// Draws the emulator grid and turns key events into terminal input.
final class TerminalNSView: NSView {
    private let model: TerminalModel
    private let font = NSFont.monospacedSystemFont(ofSize: 12, weight: .regular)
    private let boldFont = NSFont.monospacedSystemFont(ofSize: 12, weight: .bold)
    private let cell: NSSize
    private let inset: CGFloat = 6
    /// Lines scrolled back from the live screen.
    private var offset = 0
    private var scrollRemainder: CGFloat = 0

    init(model: TerminalModel) {
        self.model = model
        let advance = ("W" as NSString).size(withAttributes: [.font: font]).width
        cell = NSSize(width: advance, height: ceil(font.ascender - font.descender + font.leading) + 2)
        super.init(frame: .zero)
        setAccessibilityRole(.textArea)
        setAccessibilityLabel("终端")
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }

    override var isFlipped: Bool { true }
    override var acceptsFirstResponder: Bool { true }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    override func becomeFirstResponder() -> Bool { needsDisplay = true; return true }
    override func resignFirstResponder() -> Bool { needsDisplay = true; return true }
    override func mouseDown(with event: NSEvent) { window?.makeFirstResponder(self) }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        window?.makeFirstResponder(self)
    }

    override func setFrameSize(_ newSize: NSSize) {
        super.setFrameSize(newSize)
        let cols = Int((newSize.width - inset * 2) / cell.width), rows = Int((newSize.height - inset * 2) / cell.height)
        if cols >= 2, rows >= 1 { MainActor.assumeIsolated { model.resize(cols: min(cols, 500), rows: min(rows, 200)) } }
        needsDisplay = true
    }

    func contentChanged() {
        offset = 0
        needsDisplay = true
    }

    override func scrollWheel(with event: NSEvent) {
        scrollRemainder += event.hasPreciseScrollingDeltas ? event.scrollingDeltaY : event.scrollingDeltaY * cell.height
        let lines = Int(scrollRemainder / cell.height)
        guard lines != 0 else { return }
        scrollRemainder -= CGFloat(lines) * cell.height
        let limit = MainActor.assumeIsolated { model.emulator.scrollback.count }
        offset = max(0, min(limit, offset + lines))
        needsDisplay = true
    }

    // MARK: Drawing

    private static let palette: [NSColor] = [
        .init(srgbRed: 0.10, green: 0.10, blue: 0.10, alpha: 1), .init(srgbRed: 0.80, green: 0.20, blue: 0.18, alpha: 1),
        .init(srgbRed: 0.18, green: 0.65, blue: 0.25, alpha: 1), .init(srgbRed: 0.75, green: 0.60, blue: 0.10, alpha: 1),
        .init(srgbRed: 0.20, green: 0.40, blue: 0.90, alpha: 1), .init(srgbRed: 0.70, green: 0.30, blue: 0.75, alpha: 1),
        .init(srgbRed: 0.15, green: 0.65, blue: 0.75, alpha: 1), .init(srgbRed: 0.75, green: 0.75, blue: 0.75, alpha: 1),
        .init(srgbRed: 0.45, green: 0.45, blue: 0.45, alpha: 1), .init(srgbRed: 0.95, green: 0.35, blue: 0.32, alpha: 1),
        .init(srgbRed: 0.30, green: 0.80, blue: 0.38, alpha: 1), .init(srgbRed: 0.90, green: 0.78, blue: 0.25, alpha: 1),
        .init(srgbRed: 0.40, green: 0.58, blue: 1.00, alpha: 1), .init(srgbRed: 0.85, green: 0.48, blue: 0.90, alpha: 1),
        .init(srgbRed: 0.35, green: 0.82, blue: 0.90, alpha: 1), .init(srgbRed: 0.97, green: 0.97, blue: 0.97, alpha: 1),
    ]

    private func color(_ index: Int) -> NSColor {
        if index >= 0x1000000 {
            return NSColor(srgbRed: CGFloat(index >> 16 & 255) / 255, green: CGFloat(index >> 8 & 255) / 255, blue: CGFloat(index & 255) / 255, alpha: 1)
        }
        if index < 16 { return Self.palette[max(0, index)] }
        if index < 232 {
            let value = index - 16
            func level(_ step: Int) -> CGFloat { step == 0 ? 0 : CGFloat(55 + step * 40) / 255 }
            return NSColor(srgbRed: level(value / 36), green: level(value / 6 % 6), blue: level(value % 6), alpha: 1)
        }
        return NSColor(white: CGFloat(8 + (min(index, 255) - 232) * 10) / 255, alpha: 1)
    }

    override func draw(_ dirtyRect: NSRect) {
        let emulator = MainActor.assumeIsolated { model.emulator }
        NSColor.textBackgroundColor.setFill()
        bounds.fill()
        let history = emulator.scrollback
        let first = history.count - offset
        for row in 0..<emulator.rows {
            let index = first + row
            let line = index < history.count ? history[index] : emulator.screen[index - history.count]
            draw(line, at: CGFloat(row) * cell.height + inset)
        }
        guard offset == 0, emulator.cursorVisible else { return }
        let cursor = NSRect(x: inset + CGFloat(emulator.cursorCol) * cell.width, y: inset + CGFloat(emulator.cursorRow) * cell.height, width: cell.width, height: cell.height)
        NSColor.textColor.withAlphaComponent(0.55).setFill()
        if window?.firstResponder === self, window?.isKeyWindow == true { cursor.fill() } else { cursor.frame(withWidth: 1) }
    }

    private func draw(_ line: [TerminalEmulator.Cell], at y: CGFloat) {
        var col = 0
        while col < line.count {
            let style = line[col].style
            var end = col
            var text = ""
            while end < line.count, line[end].style == style {
                if line[end].character != "\u{0}" { text.append(line[end].character) }
                end += 1
            }
            var foreground = style.foreground.map(color) ?? .textColor
            var background = style.background.map(color)
            if style.inverse { (foreground, background) = (background ?? .textBackgroundColor, foreground) }
            if style.dim { foreground = foreground.withAlphaComponent(0.6) }
            let x = inset + CGFloat(col) * cell.width
            if let background {
                background.setFill()
                NSRect(x: x, y: y, width: CGFloat(end - col) * cell.width, height: cell.height).fill()
            }
            if !text.allSatisfy({ $0 == " " }) {
                var attributes: [NSAttributedString.Key: Any] = [.font: style.bold ? boldFont : font, .foregroundColor: foreground]
                if style.underline { attributes[.underlineStyle] = NSUnderlineStyle.single.rawValue }
                if style.italic { attributes[.obliqueness] = 0.18 }
                // Wide characters are positioned per cell so the grid stays aligned with any fallback font.
                if text.unicodeScalars.allSatisfy({ $0.value < 0x1100 }) {
                    (text as NSString).draw(at: NSPoint(x: x, y: y + 1), withAttributes: attributes)
                } else {
                    for index in col..<end where line[index].character != "\u{0}" && line[index].character != " " {
                        (String(line[index].character) as NSString).draw(at: NSPoint(x: inset + CGFloat(index) * cell.width, y: y + 1), withAttributes: attributes)
                    }
                }
            }
            col = end
        }
    }

    // MARK: Keyboard

    private func send(_ text: String) {
        MainActor.assumeIsolated { model.send(text) }
    }

    override func keyDown(with event: NSEvent) {
        let flags = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        if flags.contains(.command) { super.keyDown(with: event); return }
        let application = MainActor.assumeIsolated { model.emulator.applicationCursor }
        let arrow = application ? "\u{1B}O" : "\u{1B}["
        let special: [Int: String] = [
            36: "\r", 76: "\r", 48: flags.contains(.shift) ? "\u{1B}[Z" : "\t", 51: "\u{7F}", 53: "\u{1B}", 117: "\u{1B}[3~",
            126: arrow + "A", 125: arrow + "B", 124: arrow + "C", 123: arrow + "D",
            115: arrow + "H", 119: arrow + "F", 116: "\u{1B}[5~", 121: "\u{1B}[6~",
            122: "\u{1B}OP", 120: "\u{1B}OQ", 99: "\u{1B}OR", 118: "\u{1B}OS", 96: "\u{1B}[15~", 97: "\u{1B}[17~",
            98: "\u{1B}[18~", 100: "\u{1B}[19~", 101: "\u{1B}[20~", 109: "\u{1B}[21~", 103: "\u{1B}[23~", 111: "\u{1B}[24~",
        ]
        if let sequence = special[Int(event.keyCode)] {
            send(sequence)
        } else if flags.contains(.control), let scalar = event.charactersIgnoringModifiers?.lowercased().unicodeScalars.first {
            switch scalar.value {
            case 0x61...0x7A: send(String(UnicodeScalar(UInt8(scalar.value - 0x60))))
            case 0x20, 0x32, 0x40: send("\u{0}")
            case 0x5B: send("\u{1B}")
            case 0x5C: send("\u{1C}")
            case 0x5D: send("\u{1D}")
            case 0x2F, 0x5F: send("\u{1F}")
            default: break
            }
        } else if flags.contains(.option), let text = event.charactersIgnoringModifiers, !text.isEmpty {
            send("\u{1B}" + text)
        } else {
            // Routes through the input method so composed text (e.g. Chinese) arrives via insertText.
            interpretKeyEvents([event])
        }
    }

    override func insertText(_ insertString: Any) {
        send((insertString as? NSAttributedString)?.string ?? insertString as? String ?? "")
    }

    override func doCommand(by selector: Selector) {}

    @objc func paste(_ sender: Any?) {
        guard let text = NSPasteboard.general.string(forType: .string), !text.isEmpty else { return }
        let bracketed = MainActor.assumeIsolated { model.emulator.bracketedPaste }
        let body = text.replacingOccurrences(of: "\r\n", with: "\r").replacingOccurrences(of: "\n", with: "\r")
        send(bracketed ? "\u{1B}[200~" + body + "\u{1B}[201~" : body)
    }

    /// Copies the visible screen; there is no text selection yet.
    @objc func copy(_ sender: Any?) {
        let emulator = MainActor.assumeIsolated { model.emulator }
        let lines = emulator.screen.map { row in
            String(row.map(\.character).filter { $0 != "\u{0}" }).replacingOccurrences(of: "\\s+$", with: "", options: .regularExpression)
        }
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(lines.joined(separator: "\n").trimmingCharacters(in: .newlines), forType: .string)
    }
}
