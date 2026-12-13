import Foundation

enum ReplyBlock: Equatable {
    case text(String)
    case code(language: String, body: String)
    case quote(String)
    case table([[String]])

    static func parse(_ source: String) -> [ReplyBlock] {
        let lines = source.components(separatedBy: "\n")
        var blocks = [ReplyBlock]()
        var paragraph = [String]()
        var index = 0

        func flush() {
            let value = paragraph.joined(separator: "\n").trimmingCharacters(in: .newlines)
            if !value.isEmpty { blocks.append(.text(value)) }
            paragraph.removeAll(keepingCapacity: true)
        }

        while index < lines.count {
            let line = lines[index]
            if let (marker, info) = fence(line) {
                flush()
                index += 1
                let start = index
                while index < lines.count {
                    if let (end, rest) = fence(lines[index]), end.hasPrefix(marker), rest.isEmpty { break }
                    index += 1
                }
                blocks.append(.code(language: info, body: lines[start..<index].joined(separator: "\n")))
                if index < lines.count { index += 1 }
            } else if line.hasPrefix(">") {
                flush()
                var quote = [String]()
                while index < lines.count && lines[index].hasPrefix(">") {
                    quote.append(lines[index].dropFirst().trimmingCharacters(in: .whitespaces))
                    index += 1
                }
                blocks.append(.quote(quote.joined(separator: "\n")))
            } else if index + 1 < lines.count, line.contains("|"),
                      let header = tableHeader(line, separator: lines[index + 1]) {
                flush()
                var rows = [header]
                index += 2
                while index < lines.count && lines[index].contains("|") {
                    let row = cells(lines[index])
                    guard row.count == header.count else { break }
                    rows.append(row)
                    index += 1
                }
                blocks.append(.table(rows))
            } else {
                paragraph.append(line)
                index += 1
            }
        }
        flush()
        return blocks
    }

    private static func fence(_ line: String) -> (String, String)? {
        let trimmed = line.drop(while: { $0 == " " })
        guard line.distance(from: line.startIndex, to: trimmed.startIndex) <= 3,
              let first = trimmed.first, first == "`" || first == "~" else { return nil }
        let marker = trimmed.prefix { $0 == first }
        guard marker.count >= 3 else { return nil }
        let info = trimmed.dropFirst(marker.count).trimmingCharacters(in: .whitespacesAndNewlines)
        guard first != "`" || !info.contains("`") else { return nil }
        return (String(marker), info)
    }

    private static func cells(_ line: String) -> [String] {
        var row = line.trimmingCharacters(in: .whitespaces)[...]
        if row.first == "|" { row = row.dropFirst() }
        if row.last == "|" { row = row.dropLast() }
        return row.split(separator: "|", omittingEmptySubsequences: false)
            .map { $0.trimmingCharacters(in: .whitespaces) }
    }

    private static func tableHeader(_ line: String, separator: String) -> [String]? {
        let header = cells(line)
        let dividers = cells(separator)
        guard header.count == dividers.count, dividers.allSatisfy({ cell in
            let rule = cell.trimmingCharacters(in: CharacterSet(charactersIn: ":"))
            return rule.count >= 3 && rule.allSatisfy { $0 == "-" }
        }) else { return nil }
        return header
    }
}
