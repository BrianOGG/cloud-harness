import Foundation

struct HarnessEvent: Equatable {
    /// Persistent sequence number; 0 for live text.
    var seq: Int
    var type: String
    var data: String

    func json() -> JSONValue? {
        guard let bytes = data.data(using: .utf8) else { return nil }
        return try? JSONDecoder().decode(JSONValue.self, from: bytes)
    }
}

/// Incremental `text/event-stream` decoder matching `web/src/sse.ts`.
struct EventStreamDecoder {
    private(set) var replayComplete = false
    private var line: [UInt8] = []
    private var ignoreNextLF = false
    private var seq = 0
    private var type = ""
    private var data: [String] = []

    var incomplete: Bool { !line.isEmpty || !type.isEmpty || seq != 0 || !data.isEmpty }

    mutating func push<S: Sequence>(_ bytes: S) -> [HarnessEvent] where S.Element == UInt8 {
        var events: [HarnessEvent] = []
        for byte in bytes {
            if let event = push(byte) { events.append(event) }
        }
        return events
    }

    mutating func push(_ byte: UInt8) -> HarnessEvent? {
        if ignoreNextLF {
            ignoreNextLF = false
            if byte == 0x0A { return nil }
        }
        if byte == 0x0D {
            ignoreNextLF = true
            return commitLine()
        }
        if byte == 0x0A { return commitLine() }
        line.append(byte)
        return nil
    }

    private mutating func commitLine() -> HarnessEvent? {
        if line.isEmpty {
            defer { seq = 0; type = ""; data = [] }
            return type.isEmpty ? nil : HarnessEvent(seq: seq, type: type, data: data.joined(separator: "\n"))
        }
        let text = String(decoding: line, as: UTF8.self)
        line.removeAll(keepingCapacity: true)
        if text == ": replay-complete" {
            replayComplete = true
        } else if text.hasPrefix("id:") {
            let value = text.dropFirst(3).trimmingCharacters(in: .whitespaces)
            if !value.isEmpty, value.allSatisfy({ $0.isASCII && $0.isNumber }), let number = Int(value) { seq = number }
        } else if text.hasPrefix("event:") {
            type = text.dropFirst(6).trimmingCharacters(in: .whitespaces)
        } else if text.hasPrefix("data:") {
            var value = text.dropFirst(5)
            if value.first == " " { value = value.dropFirst() }
            data.append(String(value))
        }
        return nil
    }
}
