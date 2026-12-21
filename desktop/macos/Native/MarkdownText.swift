import SwiftUI

extension EnvironmentValues {
    @Entry var messageRoot: URL? = nil
}

/// Block-level Markdown: paragraphs, headings, lists, quotes and fenced code.
struct MarkdownText: View {
    enum Block: Hashable {
        case paragraph(String)
        case heading(Int, String)
        case bullet(String, String)
        case quote(String)
        case code(String, String)
        case rule
        case table([[String]])
    }

    let blocks: [Block]
    @Environment(\.messageRoot) private var messageRoot

    init(_ source: String) { blocks = Self.parse(source) }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(Array(blocks.enumerated()), id: \.offset) { _, block in
                switch block {
                case .paragraph(let text):
                    inline(text)
                case .heading(let level, let text):
                    inline(text)
                        .font(.system(size: level <= 1 ? 18 : level == 2 ? 16 : 14, weight: .semibold))
                        .padding(.top, 5)
                case .bullet(let marker, let text):
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(marker).foregroundStyle(.secondary).monospacedDigit()
                        inline(text)
                    }
                case .quote(let text):
                    inline(text).foregroundStyle(.secondary).padding(.leading, 10)
                        .overlay(alignment: .leading) { Rectangle().fill(.quaternary).frame(width: 3) }
                case .code(let language, let text):
                    CodeBlock(language: language, text: text)
                case .rule:
                    Divider()
                case .table(let rows):
                    table(rows)
                }
            }
        }
        .font(.system(size: 13.5))
        .lineSpacing(3)
        .textSelection(.enabled)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func table(_ rows: [[String]]) -> some View {
        // Propose a concrete width before measuring multiline cells. With an
        // unconstrained horizontal Grid, long paths could get a one-line row.
        var widths: [CGFloat] = []
        for row in rows {
            for (index, cell) in row.enumerated() {
                if index == widths.count { widths.append(64) }
                let width = (cell as NSString).size(withAttributes: [.font: NSFont.boldSystemFont(ofSize: 13)]).width
                widths[index] = max(widths[index], min(224, ceil(width)))
            }
        }
        return ScrollView(.horizontal) {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(rows.enumerated()), id: \.offset) { index, cells in
                    HStack(alignment: .top, spacing: 16) {
                        ForEach(Array(cells.enumerated()), id: \.offset) { column, cell in
                            inline(cell)
                                .fontWeight(index == 0 ? .semibold : .regular)
                                .fixedSize(horizontal: false, vertical: true)
                                .frame(width: widths[column], alignment: .leading)
                        }
                    }
                    .padding(.vertical, 7)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .overlay(alignment: .bottom) {
                        Rectangle().fill(NativeDesign.hairline).frame(height: index == 0 ? 1 : 0.5)
                    }
                }
            }
            .font(.system(size: 12.5))
            .padding(.horizontal, 4)
        }
        .scrollIndicators(.visible, axes: .horizontal)
        .accessibilityHint("可左右滚动查看其余列")
    }

    private func inline(_ text: String) -> Text {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        let parsed = (try? AttributedString(markdown: text, options: options)) ?? AttributedString(text)
        return Text(MessageLinks.detect(in: parsed, root: messageRoot))
    }

    static func parse(_ source: String) -> [Block] {
        var blocks: [Block] = []
        var paragraph: [String] = []
        var fence: (language: String, lines: [String])?
        var tableRows: [[String]] = []
        func cells(_ row: String) -> [String] {
            var parts = row.replacingOccurrences(of: "\\|", with: "\u{1}").components(separatedBy: "|")
            if parts.first?.isEmpty == true { parts.removeFirst() }
            if parts.last?.isEmpty == true { parts.removeLast() }
            return parts.map { $0.replacingOccurrences(of: "\u{1}", with: "|").trimmingCharacters(in: .whitespaces)
                .replacingOccurrences(of: #"(?i)<br\s*/?>"#, with: "\n", options: .regularExpression) }
        }
        func flushTable() {
            guard !tableRows.isEmpty else { return }
            blocks.append(.table(tableRows))
            tableRows = []
        }
        func flush() {
            flushTable()
            if !paragraph.isEmpty { blocks.append(.paragraph(paragraph.joined(separator: "\n"))); paragraph = [] }
        }
        for line in source.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n") {
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if fence != nil {
                if trimmed.hasPrefix("```"), let open = fence {
                    blocks.append(.code(open.language, open.lines.joined(separator: "\n")))
                    fence = nil
                } else {
                    fence?.lines.append(line)
                }
                continue
            }
            if trimmed.hasPrefix("```") {
                flush()
                fence = (String(trimmed.dropFirst(3)).trimmingCharacters(in: .whitespaces), [])
            } else if trimmed.isEmpty {
                flush()
            } else if trimmed.hasPrefix("#"), let space = trimmed.firstIndex(of: " "),
                      trimmed[..<space].allSatisfy({ $0 == "#" }), trimmed[..<space].count <= 6 {
                flush()
                blocks.append(.heading(trimmed[..<space].count, String(trimmed[trimmed.index(after: space)...])))
            } else if trimmed.contains("-"), trimmed.contains("|"), trimmed.allSatisfy({ "|-: ".contains($0) }),
                      let header = paragraph.last, header.contains("|") {
                // A delimiter row turns the line above it into a table header.
                paragraph.removeLast()
                flush()
                tableRows.append(cells(header.trimmingCharacters(in: .whitespaces)))
            } else if ["---", "***", "___"].contains(trimmed) {
                flush(); blocks.append(.rule)
            } else if trimmed.hasPrefix("- ") || trimmed.hasPrefix("* ") || trimmed.hasPrefix("+ ") {
                flush(); blocks.append(.bullet("•", String(trimmed.dropFirst(2))))
            } else if let dot = trimmed.firstIndex(of: "."), dot != trimmed.startIndex,
                      trimmed[..<dot].allSatisfy({ ("0"..."9").contains($0) }), trimmed[dot...].hasPrefix(". ") {
                flush(); blocks.append(.bullet(trimmed[..<dot] + ".", String(trimmed[dot...].dropFirst(2))))
            } else if trimmed.hasPrefix(">") {
                flush(); blocks.append(.quote(String(trimmed.dropFirst()).trimmingCharacters(in: .whitespaces)))
            } else if !tableRows.isEmpty, trimmed.contains("|") {
                tableRows.append(cells(trimmed))
            } else {
                flushTable()
                paragraph.append(line)
            }
        }
        // A reply still streaming may end inside an open fence.
        if let open = fence { blocks.append(.code(open.language, open.lines.joined(separator: "\n"))) }
        flush()
        return blocks
    }
}

enum MessageLinks {
    private static let bareLink = #/(?i)(?:^|[\s\[\(\x60"\x27，。；！？、：（【])((?:https?://|file:///)[^\s<>"\x60，。；！？、（）【】]+|(?:[\w.~@+-]+/|/)*[\w@+-]+\.(?:html?|mdx?|markdown|txt|pdf|json|toml|ya?ml|csv|tsx?|jsx?|css|swift|go|rs|py|sh|sql|png|jpe?g|gif|webp|svg|log|xml)(?::\d+(?::\d+)?|#L\d+)?(?![a-z0-9_]))/#

    // Keep the Markdown parser's labels and styles. Also recognize bare URLs
    // and common workspace filenames, including paths quoted as inline code.
    static func detect(in source: AttributedString, root: URL?) -> AttributedString {
        func available(_ url: URL) -> Bool {
            if ["https", "http", "mailto"].contains(url.scheme?.lowercased() ?? "") { return true }
            guard let root, let path = filePath(url, root: root.path) else { return false }
            let base = root.resolvingSymlinksInPath()
            let file = base.appendingPathComponent(path).resolvingSymlinksInPath()
            guard file.pathComponents.starts(with: base.pathComponents) else { return false }
            return (try? file.resourceValues(forKeys: [.isRegularFileKey]))?.isRegularFile == true
        }
        var result = source
        for run in source.runs {
            let text = String(source[run.range].characters)
            if let link = run.link {
                guard available(link) else {
                    result[run.range].link = nil
                    continue
                }
                // Foundation sometimes includes adjacent Chinese punctuation
                // and the rest of the sentence in an automatic URL.
                guard text.contains(where: { "，。；！？、（）【】".contains($0) }),
                      URL(string: text) == link, ["https", "http"].contains(link.scheme ?? "") else { continue }
                result[run.range].link = nil
            }
            if run.inlinePresentationIntent?.contains(.code) == true,
               text.contains(" "), !text.contains("\n"),
               text.wholeMatch(of: #/[^<>|]*\.[a-zA-Z][a-zA-Z0-9]{0,9}/#) != nil {
                if let url = URL(string: text), available(url) { result[run.range].link = url }
                continue
            }
            for match in text.matches(of: bareLink) {
                var token = match.output.1
                while let last = token.last, ".,;:!?)]}”’'".contains(last) { token = token.dropLast() }
                guard let url = URL(string: String(token)), available(url) else { continue }
                let offset = text.distance(from: text.startIndex, to: token.startIndex)
                let start = source.characters.index(run.range.lowerBound, offsetBy: offset)
                let end = source.characters.index(start, offsetBy: token.count)
                result[start..<end].link = url
            }
        }
        return result
    }

    static func filePath(_ url: URL, root: String, relativeTo folder: String = "") -> String? {
        // Foundation parses the filename in main.go:42 as a URL scheme.
        if url.scheme != nil,
           let match = url.absoluteString.wholeMatch(of: #/([\w.+-]+\.[a-zA-Z0-9]{1,10}):\d+(?::\d+)?/#),
           let file = URL(string: String(match.1)) {
            return filePath(file, root: root, relativeTo: folder)
        }
        guard url.scheme == nil || url.isFileURL, url.host == nil || url.host == "" || url.host == "localhost" else { return nil }
        var path = url.path(percentEncoded: false)
        if let line = path.firstMatch(of: #/:\d+(?::\d+)?$/#) { path.removeSubrange(line.range) }
        guard !path.isEmpty else { return nil }
        let prefix = root.hasSuffix("/") ? root : root + "/"
        if path.hasPrefix("/") {
            guard path.hasPrefix(prefix) else { return nil }
            path = String(path.dropFirst(prefix.count))
        } else if !folder.isEmpty {
            path = folder + "/" + path
        }
        var parts: [Substring] = []
        for part in path.split(separator: "/") where part != "." {
            if part == ".." {
                guard parts.popLast() != nil else { return nil }
            } else {
                parts.append(part)
            }
        }
        return parts.isEmpty ? nil : parts.joined(separator: "/")
    }
}

func highlightedCode(_ source: String) -> AttributedString {
    guard source.utf8.count < 64_000 else { return AttributedString(source) }
    var result = AttributedString()
    var cursor = source.startIndex
    for match in source.matches(of: #/\/\/[^\n]*|"(?:\\.|[^"\\\n])*"|\b(?:import|from|if|else|return|let|var|const|func|function|class|struct|for|in|def|true|false|null|nil|async|await|throw|try|package|type)\b|\b\d+\b/#) {
        result += AttributedString(source[cursor..<match.range.lowerBound])
        var token = AttributedString(source[match.range])
        switch source[match.range.lowerBound] {
        case "/": token.foregroundColor = .secondary
        case "\"": token.foregroundColor = .orange
        case "0"..."9": token.foregroundColor = .primary
        default: token.foregroundColor = .purple
        }
        result += token
        cursor = match.range.upperBound
    }
    result += AttributedString(source[cursor...])
    return result
}

struct CodeBlock: View {
    let language: String
    let text: String
    @State private var copied = false
    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text(language.isEmpty ? "代码" : language)
                    .font(.system(size: 11, weight: .medium, design: .monospaced))
                    .foregroundStyle(.secondary)
                Spacer()
                Button(copied ? "已复制" : "复制", systemImage: copied ? "checkmark" : "doc.on.doc") {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(text, forType: .string)
                    copied = true
                    Task { try? await Task.sleep(for: .seconds(1.5)); copied = false }
                }
                .buttonStyle(NativeQuietButtonStyle()).labelStyle(.iconOnly).controlSize(.small).help("复制代码")
            }
            .padding(.horizontal, 11).padding(.vertical, 3)
            Divider().opacity(0.45)
            ScrollView(.horizontal) {
                Text(highlightedCode(text)).font(.system(size: 12.5, design: .monospaced)).textSelection(.enabled).padding(9)
            }
        }
        .background(NativeDesign.subtleFill(colorScheme: colorScheme), in: RoundedRectangle(cornerRadius: NativeDesign.radiusMedium, style: .continuous))
        .overlay { RoundedRectangle(cornerRadius: NativeDesign.radiusMedium, style: .continuous).strokeBorder(NativeDesign.hairline.opacity(0.55), lineWidth: 0.5) }
    }
}
