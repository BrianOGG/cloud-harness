import SwiftUI

/// One cloud shell: the screen model, its output stream and an ordered input queue.
@MainActor @Observable
final class TerminalLink {
    private(set) var emulator = TerminalEmulator(cols: 80, rows: 24)
    private(set) var running = false
    private(set) var failure: String?
    private(set) var closing = false
    private(set) var closed = false
    private(set) var closeFailure: String?
    private let api: CloudAPI
    private let session: String?
    private var id: String?
    private var stream: Task<Void, Never>?
    private var outbox = ""
    private var sending = false

    init(api: CloudAPI, session: String?) {
        self.api = api
        self.session = session
    }

    private struct View: Decodable { let id: String; let running: Bool }
    private struct Open: Encodable { let sessionId: String?; let cols, rows: Int; let restart: Bool? }
    private struct Chunk: Decodable { let data: String?; let running: Bool? }

    func open(cols: Int, rows: Int, restart: Bool = false) async {
        guard !closing, closeFailure == nil, !closed || restart else { return }
        stream?.cancel()
        failure = nil
        do {
            let view: View = try await api.post("terminal/sessions", body: Open(sessionId: session, cols: cols, rows: rows,
                                                                                restart: restart ? true : nil))
            try Task.checkCancellation()
            id = view.id
            closed = false
            running = view.running
            emulator = TerminalEmulator(cols: cols, rows: rows)
            stream = Task { [weak self] in await self?.listen(view.id) }
        } catch {
            if !Task.isCancelled { failure = error.localizedDescription }
        }
    }

    private func listen(_ id: String) async {
        while !Task.isCancelled {
            do {
                for try await event in api.events("terminal/sessions/\(id)/stream") {
                    guard !Task.isCancelled, self.id == id else { return }
                    let chunk = try? JSONDecoder().decode(Chunk.self, from: event.data)
                    let bytes = chunk?.data.flatMap { Data(base64Encoded: $0) } ?? Data()
                    switch event.name {
                    case "terminal.snapshot":
                        emulator.reset()
                        emulator.feed(bytes)
                        running = chunk?.running ?? true
                    case "terminal.output": emulator.feed(bytes)
                    case "terminal.exit": running = false
                    default: break
                    }
                }
            } catch {
                if Task.isCancelled { return }
                if (error as? CloudError) != nil {
                    failure = error.localizedDescription
                    return
                }
            }
            if !running { return }
            try? await Task.sleep(for: .seconds(1))
        }
    }

    func send(_ text: String) {
        guard id != nil, running, !closing, closeFailure == nil, !text.isEmpty else { return }
        outbox += text
        guard !sending else { return }
        sending = true
        Task {
            defer { sending = false }
            while !outbox.isEmpty, !closing, closeFailure == nil, let id {
                let batch = String(outbox.prefix(4096))
                outbox.removeFirst(batch.count)
                do {
                    _ = try await api.write("POST", "terminal/sessions/\(id)/input", body: ["data": batch])
                } catch {
                    outbox = ""
                    failure = error.localizedDescription
                }
            }
        }
    }

    func paste(_ text: String) {
        let body = text.replacingOccurrences(of: "\r\n", with: "\r").replacingOccurrences(of: "\n", with: "\r")
        send(emulator.bracketedPaste ? "\u{1B}[200~" + body + "\u{1B}[201~" : body)
    }

    func resize(cols: Int, rows: Int) async {
        guard let id, cols != emulator.cols || rows != emulator.rows else { return }
        emulator.resize(cols: cols, rows: rows)
        _ = try? await api.write("POST", "terminal/sessions/\(id)/resize", body: ["cols": cols, "rows": rows])
    }

    /// Leaving the pane keeps the cloud shell alive so it can be resumed.
    func disconnect() { stream?.cancel() }

    func close() async {
        guard !closing, let id else { return }
        closing = true
        closeFailure = nil
        outbox = ""
        defer { closing = false }
        do {
            try await api.action("DELETE", "terminal/sessions/\(id)")
        } catch let error as CloudError where error.status == 404 {
            // An absent terminal also confirms that this session is gone.
        } catch {
            closeFailure = "无法确认终端已关闭：" + error.localizedDescription
            return
        }
        stream?.cancel()
        self.id = nil
        running = false
        failure = nil
        closed = true
    }
}

/// An invisible first responder that turns software and hardware keys into terminal input.
struct KeyCatcher: UIViewRepresentable {
    let focused: Bool
    var application = false
    let send: (String) -> Void

    final class Catcher: UIView, UIKeyInput {
        var send: (String) -> Void = { _ in }
        var application = false
        var hasText: Bool { true }
        var autocorrectionType = UITextAutocorrectionType.no
        var autocapitalizationType = UITextAutocapitalizationType.none
        var spellCheckingType = UITextSpellCheckingType.no
        var smartQuotesType = UITextSmartQuotesType.no
        var smartDashesType = UITextSmartDashesType.no
        var keyboardType = UIKeyboardType.asciiCapable
        override var canBecomeFirstResponder: Bool { true }

        func insertText(_ text: String) { send(text.replacingOccurrences(of: "\n", with: "\r")) }
        func deleteBackward() { send("\u{7F}") }

        private func sequence(_ key: UIKey) -> String? {
            let arrow = application ? "\u{1B}O" : "\u{1B}["
            switch key.keyCode {
            case .keyboardUpArrow: return arrow + "A"
            case .keyboardDownArrow: return arrow + "B"
            case .keyboardRightArrow: return arrow + "C"
            case .keyboardLeftArrow: return arrow + "D"
            case .keyboardHome: return arrow + "H"
            case .keyboardEnd: return arrow + "F"
            case .keyboardPageUp: return "\u{1B}[5~"
            case .keyboardPageDown: return "\u{1B}[6~"
            case .keyboardDeleteForward: return "\u{1B}[3~"
            case .keyboardEscape: return "\u{1B}"
            case .keyboardTab: return key.modifierFlags.contains(.shift) ? "\u{1B}[Z" : "\t"
            default:
                guard key.modifierFlags.contains(.control), !key.modifierFlags.contains(.command),
                      let scalar = key.charactersIgnoringModifiers.uppercased().unicodeScalars.first,
                      (0x40...0x5F).contains(scalar.value) else { return nil }
                return String(UnicodeScalar(UInt8(scalar.value & 0x1F)))
            }
        }

        override func pressesBegan(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
            var rest = Set<UIPress>()
            for press in presses {
                if let key = press.key, let text = sequence(key) { send(text) } else { rest.insert(press) }
            }
            if !rest.isEmpty { super.pressesBegan(rest, with: event) }
        }
    }

    func makeUIView(context: Context) -> Catcher { Catcher() }

    func updateUIView(_ view: Catcher, context: Context) {
        view.send = send
        view.application = application
        DispatchQueue.main.async {
            if focused, !view.isFirstResponder, view.window != nil { view.becomeFirstResponder() }
            if !focused, view.isFirstResponder { view.resignFirstResponder() }
        }
    }
}

struct TerminalPane: View {
    @State private var link: TerminalLink
    @State private var focused = false
    @State private var control = false
    @State private var grid = CGSize.zero
    private static let font = UIFont.monospacedSystemFont(ofSize: 13, weight: .regular)
    private static let cell = CGSize(width: ("W" as NSString).size(withAttributes: [.font: font]).width,
                                     height: ceil(font.lineHeight))

    init(api: CloudAPI, session: String?) {
        _link = State(initialValue: TerminalLink(api: api, session: session))
    }

    var body: some View {
        VStack(spacing: 0) {
            GeometryReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 0) {
                        let history = link.emulator.scrollback
                        ForEach(history.indices, id: \.self) { line(history[$0], cursor: nil) }
                        ForEach(link.emulator.screen.indices, id: \.self) { row in
                            line(link.emulator.screen[row],
                                 cursor: row == link.emulator.cursorRow && link.emulator.cursorVisible && link.running
                                    ? link.emulator.cursorCol : nil)
                            .id("screen-\(row)")
                        }
                    }
                    .padding(.horizontal, 8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .defaultScrollAnchor(.bottom)
                .contentShape(Rectangle())
                .onTapGesture { focused = true }
                .onChange(of: proxy.size, initial: true) { _, size in grid = size }
            }
            .background { KeyCatcher(focused: focused, application: link.emulator.applicationCursor, send: type) }
            .overlay {
                if link.closing {
                    ProgressView("正在关闭终端…")
                        .padding(20).background(.regularMaterial, in: RoundedRectangle(cornerRadius: 22))
                } else if let message = link.closeFailure {
                    RetryNotice(message: message) { Task { await link.close() } }
                        .padding(20).background(.regularMaterial, in: RoundedRectangle(cornerRadius: 22)).padding(20)
                } else if let failure = link.failure {
                    RetryNotice(message: failure) { Task { await start(restart: false) } }
                        .padding(20).background(.regularMaterial, in: RoundedRectangle(cornerRadius: 22)).padding(20)
                }
            }
            keys
        }
        .background(Color.cloudSurface)
        .clipShape(RoundedRectangle(cornerRadius: 18))
        .padding(.horizontal, 10).padding(.bottom, 10)
        .task(id: grid) {
            guard grid.width > 60, grid.height > 40 else { return }
            try? await Task.sleep(for: .milliseconds(180))
            guard !Task.isCancelled else { return }
            if link.failure == nil, link.closeFailure == nil, !link.closing, !link.closed,
               link.emulator.scrollback.isEmpty, !link.running { await start(restart: false) }
            else { await link.resize(cols: size.cols, rows: size.rows) }
        }
        .onDisappear { link.disconnect() }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("云端终端")
    }

    private var size: (cols: Int, rows: Int) {
        (max(20, Int((grid.width - 16) / Self.cell.width)), max(6, Int(grid.height / Self.cell.height)))
    }

    private func start(restart: Bool) async {
        await link.open(cols: size.cols, rows: size.rows, restart: restart)
    }

    private func type(_ text: String) {
        if control, let scalar = text.uppercased().unicodeScalars.first, (0x40...0x5F).contains(scalar.value) {
            control = false
            link.send(String(UnicodeScalar(UInt8(scalar.value & 0x1F))))
        } else {
            link.send(text)
        }
    }

    private var keys: some View {
        let arrow = link.emulator.applicationCursor ? "\u{1B}O" : "\u{1B}["
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                if link.closing || link.closeFailure != nil {
                    Text(link.closing ? "正在关闭终端…" : "终端关闭未确认").font(.footnote).foregroundStyle(.secondary)
                } else if link.running {
                    key("esc") { link.send("\u{1B}") }
                    key("tab") { link.send("\t") }
                    Button { control.toggle() } label: {
                        Text("ctrl").font(.footnote.monospaced().weight(.medium))
                            .foregroundStyle(control ? Color.cloudPaper : .primary)
                            .padding(.horizontal, 12).frame(minWidth: 44, minHeight: 36)
                            .background(control ? Color.cloudBlue : Color.primary.opacity(0.07), in: Capsule())
                            .frame(minHeight: 44)
                    }
                    .buttonStyle(.plain).accessibilityAddTraits(control ? .isSelected : [])
                    symbol("arrow.left", "左") { link.send(arrow + "D") }
                    symbol("arrow.down", "下") { link.send(arrow + "B") }
                    symbol("arrow.up", "上") { link.send(arrow + "A") }
                    symbol("arrow.right", "右") { link.send(arrow + "C") }
                    symbol("doc.on.clipboard", "粘贴") {
                        if let text = UIPasteboard.general.string { link.paste(text) }
                    }
                    symbol(focused ? "keyboard.chevron.compact.down" : "keyboard", focused ? "收起键盘" : "键盘") {
                        focused.toggle()
                    }
                    symbol("xmark", "结束终端") { Task { await link.close() } }
                } else if link.failure == nil {
                    if link.closed { Text("终端已关闭").font(.footnote).foregroundStyle(.secondary) }
                    Button { Task { await start(restart: true) } } label: {
                        Label("重新开始", systemImage: "arrow.clockwise").font(.footnote.weight(.medium))
                            .padding(.horizontal, 14).frame(minHeight: 36)
                            .background(Color.cloudBlue.opacity(0.12), in: Capsule()).frame(minHeight: 44)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 8)
        }
        .frame(height: 48)
        .background(Color.primary.opacity(0.03))
    }

    private func key(_ title: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title).font(.footnote.monospaced().weight(.medium))
                .padding(.horizontal, 12).frame(minWidth: 44, minHeight: 36)
                .background(Color.primary.opacity(0.07), in: Capsule()).frame(minHeight: 44)
        }
        .buttonStyle(.plain)
    }

    private func symbol(_ name: String, _ label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: name).font(.footnote.weight(.semibold))
                .frame(width: 44, height: 36)
                .background(Color.primary.opacity(0.07), in: Capsule()).frame(minHeight: 44)
        }
        .buttonStyle(.plain).accessibilityLabel(label)
    }

    private func line(_ cells: [TerminalEmulator.Cell], cursor: Int?) -> some View {
        var text = AttributedString()
        var run = ""
        var style = TerminalEmulator.Style()
        var marked = false
        func flush() {
            guard !run.isEmpty else { return }
            var part = AttributedString(run)
            let inverse = style.inverse != marked
            let foreground = style.foreground.map(Self.color)
            let background = style.background.map(Self.color)
            part.foregroundColor = inverse ? (background ?? Color.cloudSurface) : (foreground ?? Color.primary)
            if inverse { part.backgroundColor = foreground ?? Color.primary } else if let background { part.backgroundColor = background }
            if style.dim { part.foregroundColor = (part.foregroundColor ?? .primary).opacity(0.6) }
            if style.underline { part.underlineStyle = .single }
            var font = Font.system(size: Self.font.pointSize, design: .monospaced)
            if style.bold { font = font.bold() }
            if style.italic { font = font.italic() }
            part.font = font
            text += part
            run = ""
        }
        let end = max((cells.lastIndex { $0.character != " " || $0.style.background != nil || $0.style.inverse } ?? -1) + 1,
                      (cursor ?? -1) + 1)
        for (index, cell) in cells.prefix(end).enumerated() {
            let here = index == cursor
            if cell.style != style || here != marked {
                flush()
                style = cell.style
                marked = here
            }
            run.append(cell.character)
        }
        flush()
        return Text(text).lineLimit(1).fixedSize()
            .frame(height: Self.cell.height, alignment: .leading)
    }

    private static let palette: [Color] = [
        (0.10, 0.10, 0.10), (0.80, 0.20, 0.18), (0.18, 0.65, 0.25), (0.75, 0.60, 0.10),
        (0.20, 0.40, 0.90), (0.70, 0.30, 0.75), (0.15, 0.65, 0.75), (0.75, 0.75, 0.75),
        (0.45, 0.45, 0.45), (0.95, 0.35, 0.32), (0.30, 0.80, 0.38), (0.90, 0.78, 0.25),
        (0.40, 0.58, 1.00), (0.85, 0.48, 0.90), (0.35, 0.82, 0.90), (0.97, 0.97, 0.97),
    ].map { Color(.sRGB, red: $0.0, green: $0.1, blue: $0.2) }

    private static func color(_ index: Int) -> Color {
        if index >= 0x1000000 {
            return Color(.sRGB, red: Double(index >> 16 & 255) / 255, green: Double(index >> 8 & 255) / 255,
                         blue: Double(index & 255) / 255)
        }
        if index < 16 { return palette[max(0, index)] }
        if index < 232 {
            let value = index - 16
            func level(_ step: Int) -> Double { step == 0 ? 0 : Double(55 + step * 40) / 255 }
            return Color(.sRGB, red: level(value / 36), green: level(value / 6 % 6), blue: level(value % 6))
        }
        return Color(.sRGB, white: Double(8 + (min(index, 255) - 232) * 10) / 255)
    }
}
