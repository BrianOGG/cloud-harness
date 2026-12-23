import Foundation

/// A minimal VT100/xterm screen model: enough for shells, pagers and common full-screen tools.
struct TerminalEmulator {
    struct Style: Equatable {
        var foreground: Int?
        var background: Int?
        var bold = false
        var dim = false
        var italic = false
        var underline = false
        var inverse = false
    }

    struct Cell: Equatable {
        var character: Character = " "
        var style = Style()
    }

    private(set) var cols: Int
    private(set) var rows: Int
    private(set) var screen: [[Cell]]
    private(set) var scrollback: [[Cell]] = []
    private(set) var cursorRow = 0
    private(set) var cursorCol = 0
    private(set) var cursorVisible = true
    private(set) var applicationCursor = false
    private(set) var bracketedPaste = false
    private(set) var title = ""

    private var style = Style()
    private var top = 0
    private var bottom: Int
    private var wrapPending = false
    private var saved: (row: Int, col: Int, style: Style)?
    private var primary: (screen: [[Cell]], row: Int, col: Int)?
    private var pending = [UInt8]()

    private enum State { case ground, escape, csi, osc, oscEscape, charset }
    private var state = State.ground
    private var sequence = [UInt8]()
    private static let maxScrollback = 5000

    init(cols: Int, rows: Int) {
        self.cols = max(2, cols)
        self.rows = max(1, rows)
        bottom = self.rows - 1
        screen = Array(repeating: Array(repeating: Cell(), count: self.cols), count: self.rows)
    }

    private var blank: Cell { Cell(character: " ", style: Style(background: style.background)) }
    private func blankRow() -> [Cell] { Array(repeating: blank, count: cols) }

    mutating func resize(cols newCols: Int, rows newRows: Int) {
        let newCols = max(2, newCols), newRows = max(1, newRows)
        guard newCols != cols || newRows != rows else { return }
        func resized(_ cells: [[Cell]], cursor: Int) -> (screen: [[Cell]], overflow: Int) {
            let overflow = min(max(0, cells.count - newRows), max(0, cursor - (newRows - 1)))
            var result = cells.dropFirst(overflow).prefix(newRows).map { row in
                row.count >= newCols ? Array(row.prefix(newCols)) : row + Array(repeating: Cell(), count: newCols - row.count)
            }
            while result.count < newRows { result.append(Array(repeating: Cell(), count: newCols)) }
            return (result, overflow)
        }

        let active = resized(screen, cursor: cursorRow)
        if let main = primary {
            let resizedMain = resized(main.screen, cursor: main.row)
            scrollback.append(contentsOf: main.screen.prefix(resizedMain.overflow))
            primary = (resizedMain.screen, main.row - resizedMain.overflow, min(main.col, newCols - 1))
        } else {
            scrollback.append(contentsOf: screen.prefix(active.overflow))
        }
        if scrollback.count > Self.maxScrollback { scrollback.removeFirst(scrollback.count - Self.maxScrollback) }
        screen = active.screen
        cols = newCols
        rows = newRows
        top = 0
        bottom = rows - 1
        cursorRow = min(cursorRow - active.overflow, rows - 1)
        cursorCol = min(cursorCol, cols - 1)
        wrapPending = false
    }

    mutating func reset() {
        self = TerminalEmulator(cols: cols, rows: rows)
    }

    // MARK: Input

    mutating func feed(_ data: Data) {
        for byte in data { consume(byte) }
    }

    private mutating func consume(_ byte: UInt8) {
        switch state {
        case .ground:
            if byte >= 0x80 || !pending.isEmpty && byte >= 0x20 {
                pending.append(byte)
                flushText(final: false)
            } else if byte == 0x1B {
                flushText(final: true)
                state = .escape
            } else if byte < 0x20 || byte == 0x7F {
                flushText(final: true)
                control(byte)
            } else {
                put(Character(UnicodeScalar(byte)))
            }
        case .escape:
            switch byte {
            case UInt8(ascii: "["): sequence.removeAll(keepingCapacity: true); state = .csi
            case UInt8(ascii: "]"): sequence.removeAll(keepingCapacity: true); state = .osc
            case UInt8(ascii: "("), UInt8(ascii: ")"), UInt8(ascii: "#"), UInt8(ascii: "%"): state = .charset
            case UInt8(ascii: "7"): saved = (cursorRow, cursorCol, style); state = .ground
            case UInt8(ascii: "8"): restoreCursor(); state = .ground
            case UInt8(ascii: "D"): lineFeed(); state = .ground
            case UInt8(ascii: "E"): cursorCol = 0; lineFeed(); state = .ground
            case UInt8(ascii: "M"): reverseIndex(); state = .ground
            case UInt8(ascii: "c"): reset()
            default: state = .ground
            }
        case .charset:
            state = .ground
        case .csi:
            if byte >= 0x40 && byte <= 0x7E {
                csi(final: byte)
                state = .ground
            } else if byte == 0x1B {
                state = .escape
            } else if byte < 0x20 {
                control(byte)
            } else if sequence.count < 64 {
                sequence.append(byte)
            }
        case .osc:
            if byte == 0x07 { osc(); state = .ground }
            else if byte == 0x1B { state = .oscEscape }
            else if sequence.count < 1024 { sequence.append(byte) }
        case .oscEscape:
            osc()
            state = byte == UInt8(ascii: "\\") ? .ground : .escape
            if state == .escape { consume(byte) }
        }
    }

    /// Emits the complete UTF-8 characters buffered so far; a split sequence waits for its remaining bytes.
    private mutating func flushText(final: Bool) {
        guard !pending.isEmpty else { return }
        var length = pending.count
        if !final {
            // Find the start of the last scalar and check whether it is complete.
            var start = pending.count - 1
            while start > 0, pending[start] & 0xC0 == 0x80, pending.count - start < 4 { start -= 1 }
            let lead = pending[start]
            let need = lead >= 0xF0 ? 4 : lead >= 0xE0 ? 3 : lead >= 0xC0 ? 2 : 1
            if pending.count - start < need { length = start }
        }
        guard length > 0 else { return }
        for character in String(decoding: pending.prefix(length), as: UTF8.self) { put(character) }
        pending.removeFirst(length)
    }

    private mutating func control(_ byte: UInt8) {
        switch byte {
        case 0x08: if cursorCol > 0 { cursorCol -= 1 }; wrapPending = false
        case 0x09: cursorCol = min(cols - 1, (cursorCol / 8 + 1) * 8); wrapPending = false
        case 0x0A, 0x0B, 0x0C: lineFeed()
        case 0x0D: cursorCol = 0; wrapPending = false
        default: break
        }
    }

    private static func width(_ character: Character) -> Int {
        guard let scalar = character.unicodeScalars.first else { return 1 }
        let value = scalar.value
        if value < 0x1100 { return 1 }
        if scalar.properties.isEmojiPresentation { return 2 }
        return (0x1100...0x115F).contains(value) || (0x2E80...0xA4CF).contains(value) || (0xAC00...0xD7A3).contains(value)
            || (0xF900...0xFAFF).contains(value) || (0xFE30...0xFE4F).contains(value) || (0xFF00...0xFF60).contains(value)
            || (0xFFE0...0xFFE6).contains(value) || (0x20000...0x3FFFD).contains(value) ? 2 : 1
    }

    private mutating func put(_ character: Character) {
        let width = Self.width(character)
        if wrapPending || cursorCol + width > cols {
            cursorCol = 0
            lineFeed()
        }
        screen[cursorRow][cursorCol] = Cell(character: character, style: style)
        // The second column of a wide character holds an empty placeholder.
        if width == 2, cursorCol + 1 < cols { screen[cursorRow][cursorCol + 1] = Cell(character: "\u{0}", style: style) }
        if cursorCol + width >= cols {
            cursorCol = cols - 1
            wrapPending = true
        } else {
            cursorCol += width
        }
    }

    private mutating func lineFeed() {
        wrapPending = false
        if cursorRow == bottom { scrollUp(1) } else if cursorRow < rows - 1 { cursorRow += 1 }
    }

    private mutating func reverseIndex() {
        wrapPending = false
        if cursorRow == top { scrollDown(1) } else if cursorRow > 0 { cursorRow -= 1 }
    }

    private mutating func scrollUp(_ count: Int) {
        for _ in 0..<min(count, bottom - top + 1) {
            let line = screen.remove(at: top)
            if top == 0, primary == nil {
                scrollback.append(line)
                if scrollback.count > Self.maxScrollback { scrollback.removeFirst(scrollback.count - Self.maxScrollback) }
            }
            screen.insert(blankRow(), at: bottom)
        }
    }

    private mutating func scrollDown(_ count: Int) {
        for _ in 0..<min(count, bottom - top + 1) {
            screen.remove(at: bottom)
            screen.insert(blankRow(), at: top)
        }
    }

    private mutating func restoreCursor() {
        guard let saved else { return }
        cursorRow = min(saved.row, rows - 1)
        cursorCol = min(saved.col, cols - 1)
        style = saved.style
        wrapPending = false
    }

    private mutating func osc() {
        let text = String(decoding: sequence, as: UTF8.self)
        if text.hasPrefix("0;") || text.hasPrefix("2;") { title = String(text.dropFirst(2)) }
    }

    // MARK: CSI

    private mutating func csi(final: UInt8) {
        let text = String(decoding: sequence, as: UTF8.self)
        let isPrivate = text.hasPrefix("?")
        guard isPrivate || !(text.first.map { "<=>!".contains($0) } ?? false), !text.contains("$"), !text.contains(" ") else { return }
        let values = text.drop { $0 == "?" }.split(separator: ";", omittingEmptySubsequences: false).map { Int($0.split(separator: ":").first ?? "") ?? 0 }
        func arg(_ index: Int, _ fallback: Int = 1) -> Int {
            index < values.count && values[index] > 0 ? values[index] : fallback
        }
        wrapPending = false
        switch Character(UnicodeScalar(final)) {
        case "A": cursorRow = max(cursorRow >= top ? top : 0, cursorRow - arg(0))
        case "B", "e": cursorRow = min(cursorRow <= bottom ? bottom : rows - 1, cursorRow + arg(0))
        case "C", "a": cursorCol = min(cols - 1, cursorCol + arg(0))
        case "D": cursorCol = max(0, cursorCol - arg(0))
        case "E": cursorRow = min(rows - 1, cursorRow + arg(0)); cursorCol = 0
        case "F": cursorRow = max(0, cursorRow - arg(0)); cursorCol = 0
        case "G", "`": cursorCol = min(cols - 1, arg(0) - 1)
        case "d": cursorRow = min(rows - 1, arg(0) - 1)
        case "H", "f":
            cursorRow = min(rows - 1, arg(0) - 1)
            cursorCol = min(cols - 1, arg(1) - 1)
        case "J": eraseDisplay(values.first ?? 0)
        case "K": eraseLine(values.first ?? 0)
        case "L" where (top...bottom).contains(cursorRow):
            for _ in 0..<min(arg(0), bottom - cursorRow + 1) { screen.remove(at: bottom); screen.insert(blankRow(), at: cursorRow) }
        case "M" where (top...bottom).contains(cursorRow):
            for _ in 0..<min(arg(0), bottom - cursorRow + 1) { screen.remove(at: cursorRow); screen.insert(blankRow(), at: bottom) }
        case "P":
            let count = min(arg(0), cols - cursorCol)
            screen[cursorRow].removeSubrange(cursorCol..<cursorCol + count)
            screen[cursorRow].append(contentsOf: Array(repeating: blank, count: count))
        case "@":
            let count = min(arg(0), cols - cursorCol)
            screen[cursorRow].insert(contentsOf: Array(repeating: blank, count: count), at: cursorCol)
            screen[cursorRow].removeLast(count)
        case "X":
            for col in cursorCol..<min(cols, cursorCol + arg(0)) { screen[cursorRow][col] = blank }
        case "S": scrollUp(arg(0))
        case "T": scrollDown(arg(0))
        case "m": sgr(values)
        case "r":
            let first = arg(0) - 1, last = arg(1, rows) - 1
            if first < last, last < rows { top = first; bottom = last } else { top = 0; bottom = rows - 1 }
            cursorRow = 0; cursorCol = 0
        case "s": saved = (cursorRow, cursorCol, style)
        case "u": restoreCursor()
        case "h" where isPrivate: values.forEach { mode($0, true) }
        case "l" where isPrivate: values.forEach { mode($0, false) }
        default: break
        }
    }

    private mutating func mode(_ number: Int, _ on: Bool) {
        switch number {
        case 1: applicationCursor = on
        case 25: cursorVisible = on
        case 2004: bracketedPaste = on
        case 47, 1047, 1049:
            if on, primary == nil {
                primary = (screen, cursorRow, cursorCol)
                screen = Array(repeating: Array(repeating: Cell(), count: cols), count: rows)
                cursorRow = 0; cursorCol = 0
            } else if !on, let primary {
                screen = primary.screen
                cursorRow = min(primary.row, rows - 1)
                cursorCol = min(primary.col, cols - 1)
                self.primary = nil
            }
            top = 0; bottom = rows - 1
        default: break
        }
    }

    private mutating func eraseDisplay(_ mode: Int) {
        switch mode {
        case 0:
            eraseLine(0)
            for row in (cursorRow + 1)..<max(cursorRow + 1, rows) { screen[row] = blankRow() }
        case 1:
            eraseLine(1)
            for row in 0..<cursorRow { screen[row] = blankRow() }
        case 2: for row in 0..<rows { screen[row] = blankRow() }
        case 3: scrollback.removeAll()
        default: break
        }
    }

    private mutating func eraseLine(_ mode: Int) {
        let range = mode == 0 ? cursorCol..<cols : mode == 1 ? 0..<(cursorCol + 1) : 0..<cols
        for col in range { screen[cursorRow][col] = blank }
    }

    private mutating func sgr(_ values: [Int]) {
        var index = 0
        let values = values.isEmpty ? [0] : values
        while index < values.count {
            let value = values[index]
            switch value {
            case 0: style = Style()
            case 1: style.bold = true
            case 2: style.dim = true
            case 3: style.italic = true
            case 4: style.underline = true
            case 7: style.inverse = true
            case 22: style.bold = false; style.dim = false
            case 23: style.italic = false
            case 24: style.underline = false
            case 27: style.inverse = false
            case 30...37: style.foreground = value - 30
            case 39: style.foreground = nil
            case 40...47: style.background = value - 40
            case 49: style.background = nil
            case 90...97: style.foreground = value - 90 + 8
            case 100...107: style.background = value - 100 + 8
            case 38, 48:
                var color: Int?
                if index + 2 < values.count, values[index + 1] == 5 {
                    color = values[index + 2]
                    index += 2
                } else if index + 4 < values.count, values[index + 1] == 2 {
                    // True colour is stored above the 256-colour palette as 0x1RRGGBB.
                    color = 0x1000000 | (values[index + 2] & 255) << 16 | (values[index + 3] & 255) << 8 | (values[index + 4] & 255)
                    index += 4
                }
                if value == 38 { style.foreground = color } else { style.background = color }
            default: break
            }
            index += 1
        }
    }
}
