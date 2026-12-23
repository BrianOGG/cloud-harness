// Foundation-only regression. From the repository root:
// swiftc desktop/macos/Native/Panels/TerminalEmulator.swift tests/macos-terminal/main.swift -o /tmp/cloud-harness-terminal-test
// /tmp/cloud-harness-terminal-test
import Foundation

func line(_ cells: [TerminalEmulator.Cell]) -> String { String(cells.map(\.character)) }

var terminal = TerminalEmulator(cols: 12, rows: 6)
terminal.feed(Data("first\r\nsecond\r\nthird\r\nfourth\r\nfifth\r\nmain$ ".utf8))
precondition(terminal.cursorRow == 5 && terminal.cursorCol == 6)
terminal.feed(Data("\u{1B}[?1049hALTERNATE".utf8))
precondition(line(terminal.screen[0]).hasPrefix("ALTERNATE"))
terminal.resize(cols: 10, rows: 3)
precondition(terminal.screen.count == 3 && terminal.screen.allSatisfy { $0.count == 10 })
terminal.feed(Data("\u{1B}[?1049l".utf8))
precondition(terminal.screen.count == 3)
precondition(terminal.screen.allSatisfy { $0.count == 10 })
precondition(line(terminal.screen[2]).hasPrefix("main$ "))
precondition(terminal.cursorRow == 2 && terminal.cursorCol == 6)
precondition(terminal.scrollback.count == 3 && line(terminal.scrollback[0]).hasPrefix("first"))
terminal.feed(Data("A".utf8))
precondition(line(terminal.screen[2]).hasPrefix("main$ A"))

terminal.feed(Data("\u{1B}[?1049hOTHER".utf8))
terminal.resize(cols: 16, rows: 8)
terminal.feed(Data("\u{1B}[?1049l".utf8))
precondition(terminal.screen.count == 8 && terminal.screen.allSatisfy { $0.count == 16 })
precondition(line(terminal.screen[2]).hasPrefix("main$ A"))
precondition(terminal.cursorCol == 7)
print("PASS: resize preserves the saved terminal screen and cursor across alternate screen exit")
