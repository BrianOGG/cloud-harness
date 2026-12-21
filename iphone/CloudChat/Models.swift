import Foundation

struct Conversation: Codable, Hashable, Identifiable {
    let id: String
    let title: String?
    let workspace: String?
    var projectWorkspace: String? = nil
    let archivedAt: String?
    let updatedAt: String
    let latestRunStatus: String?
    var bot: Bool? = nil
    var createdAt: String? = nil

    var updatedDate: Date? {
        (try? Date(updatedAt, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true)))
            ?? (try? Date(updatedAt, strategy: .iso8601))
    }

    var label: String {
        if let title, !title.isEmpty {
            if title.hasPrefix("文件 · "), let first = title.split(whereSeparator: \.isNewline).first,
               let name = first.split(separator: "/").last, first.contains("/") {
                return "文件 · \(name)"
            }
            return title.split(whereSeparator: \.isNewline).first.map(String.init) ?? title
        }
        return "对话 · " + String(id.suffix(6))
    }
}

struct Model: Decodable, Identifiable {
    let id: String
    let name: String
    let model: String
    let displayName: String?
    let legacyId: String?
    let category: String?
    let provider: String?
    let providerId: String?
    let providerName: String?
    let thinking: String?
    let supportsImages: Bool?
    let reasoningType: String?
    let reasoningValues: [String]?

    var source: String { providerName ?? provider ?? name }
    var toggleOnly: Bool { thinking == "supported" && reasoningType == "toggle" }

    var efforts: [Effort] {
        if thinking == "unsupported" { return [] }
        if toggleOnly { return [.off, .standard] }
        guard thinking == "supported", reasoningType == "effort" else {
            return [.standard, .off, .low, .medium, .high]
        }
        let values = Set(reasoningValues ?? [])
        return Effort.allCases.filter {
            $0 == .standard || values.contains($0.rawValue) || ($0 == .off && values.contains("none"))
        }
    }

    func effortLabel(_ effort: Effort) -> String {
        if toggleOnly { return effort == .off ? "关闭" : "开启" }
        if effort == .low && !efforts.contains(.low) && efforts.contains(.minimal) { return "极低" }
        return efforts.contains(effort) ? effort.label : "默认"
    }

    var label: String {
        if let displayName, !displayName.isEmpty { return displayName }
        return model.isEmpty ? name : model
    }
}

enum Effort: String, CaseIterable {
    case standard = "default"
    case off, minimal, low, medium, high, xhigh, max

    var label: String {
        switch self {
        case .standard: "默认"
        case .off: "关闭"
        case .minimal: "极低"
        case .low: "低"
        case .medium: "中"
        case .high: "高"
        case .xhigh: "超高"
        case .max: "最高"
        }
    }
}

struct Workspaces: Decodable {
    struct Root: Decodable { let path: String }
    struct Recent: Decodable {
        let path: String
        let exists: Bool
    }

    let roots: [Root]?
    let recent: [Recent]?
    let `default`: String

    var paths: [String] {
        let candidates = [self.default] + (recent ?? []).filter(\.exists).map(\.path) + (roots ?? []).map(\.path)
        var seen: Set<String> = []
        return candidates.filter { !$0.isEmpty && seen.insert($0).inserted }
    }
}

struct Preferences: Decodable {
    let modelId: String
    let reasoningEffort: String?
    let approvalMode: String
    let workMode: String?
}

// The service appends a final paragraph of attachment labels to visibleInput.
struct UserInput {
    let text: String
    var files: [String] = []
    var images: String?

    init(_ content: String) {
        let divider = content.range(of: "\n\n", options: .backwards)
        let labels = content[(divider?.upperBound ?? content.startIndex)...]
        let lines = labels.components(separatedBy: "\n")
        guard lines.allSatisfy({ line in
            if line.hasPrefix("文件 · ") { return line.count > "文件 · ".count }
            return line == lines.last && line.range(of: #"^图片 · \d+ 张$"#, options: .regularExpression) != nil
        }) else {
            text = content
            return
        }
        text = divider.map { String(content[..<$0.lowerBound]) } ?? ""
        for line in lines {
            if line.hasPrefix("文件 · ") {
                files.append(String(line.dropFirst("文件 · ".count)))
            } else {
                images = line
            }
        }
    }
}

struct Message: Decodable, Identifiable {
    let id: String
    let sessionId: String
    let createdAt: String
    let runId: String?
    var turnId: String?
    let role: String
    let kind: String
    let content: String
    let status: String
}

struct Run: Decodable, Identifiable {
    let id: String
    let turnId: String?
    let parentId: String?
    let status: String
    let waitReason: String?
    let question: String?
    let planMode: Bool?
    var pendingInvocation: Invocation?
    let workspace: String?
    let version: Int
    var waitKind: String?
    var budget: Budget?
    var finalAnswer: String?

    var active: Bool { status == "RUNNING" || status == "WAITING" }
    var waiting: Bool { status == "WAITING" }

    private static func optionLines(_ line: Substring) -> [String] {
        let raw = String(line)
        let pattern = #"(?:^|[\s,，;；]+|(?<=[:：?？]))(?=(?:[（(][A-Za-z0-9][）)]|[A-Za-z0-9](?:[.)]\s+|、))\s*\S)"#
        let parts = raw.replacingOccurrences(of: pattern, with: "\n", options: .regularExpression)
            .components(separatedBy: "\n")
        guard parts.count >= 3 else { return [raw] }
        return parts.map {
            $0.replacingOccurrences(of: #"[.。]\s*(?:Please (?:reply|choose|select)|请(?:选择|回答|回复)).*$"#,
                                    with: "", options: [.regularExpression, .caseInsensitive])
                .trimmingCharacters(in: CharacterSet(charactersIn: ",，;；。"))
        }
    }

    static func parseQuestion(_ question: String) -> (prompt: String, choices: [(label: String, value: String)]) {
        let markerPattern = #"^(?:(?:[-*•]\s+)?(?:\*\*)?(?:[（(](?:[A-Za-z]|\d+)[）)](?:\*\*)?\s*|(?:[A-Za-z]|\d+)(?:[、：](?:\*\*)?\s*|[.):](?:\*\*)?\s+))|[-*•]\s+)"#
        var promptLines: [String] = []
        var choices: [(label: String, value: String)] = []
        for rawLine in question.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline).flatMap(optionLines) {
            let trimmed = rawLine.trimmingCharacters(in: .whitespaces)
            if let marker = trimmed.range(of: markerPattern, options: .regularExpression) {
                let text = String(trimmed[marker.upperBound...]).trimmingCharacters(in: .whitespaces)
                let value = text.replacingOccurrences(of: #"\s*[（(]推荐[）)]$"#, with: "", options: .regularExpression)
                if !value.isEmpty {
                    choices.append((text, value))
                    continue
                }
            }
            promptLines.append(String(rawLine))
        }
        guard choices.count > 1 else { return (question, choices) }
        let prompt = promptLines.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
        return (prompt, choices)
    }

    var answerChoices: [(label: String, value: String)] {
        Self.parseQuestion(question ?? "").choices
    }

    var questionPrompt: String {
        Self.parseQuestion(question ?? "").prompt
    }
}

struct Invocation: Decodable {
    let invocationId: String
    let tool: String
    let argsSummary: String
    let resources: [String]?
    let warnings: [String]?
    var details: String?
}
