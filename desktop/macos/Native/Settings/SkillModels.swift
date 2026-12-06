import Foundation

struct ScopedSkill: Decodable, Identifiable, Hashable {
    var name: String
    var description: String?
    var scope: String
    var effective: Bool
    var id: String { scope + "/" + name }
}

struct SkillOrigin: Codable, Hashable {
    var owner: String
    var slug: String
    var version: String
}

struct SkillDocument: Decodable, Hashable {
    var origin: SkillOrigin?
    var modified: Bool?
    var name: String
    var description: String?
    var scope: String
    var content: String
    var truncated: Bool
    var revision: String?
}

enum SkillScope {
    static func label(_ scope: String) -> String { scope == "global" ? "全局" : "项目" }
    static let options: [(id: String, label: String)] = [("project", "项目 · 当前工作区"), ("global", "全局 · 所有项目")]
}

/// The CLI supports a small single-line frontmatter format. Edits keep the original
/// header intact, including unknown keys and whitespace.
enum SkillText {
    static func split(_ content: String) throws -> (header: String, body: String) {
        guard let regex = try? NSRegularExpression(pattern: "\n---\r?(?:\n|$)"),
              let match = regex.firstMatch(in: content, range: NSRange(content.startIndex..., in: content)),
              let range = Range(match.range, in: content) else {
            throw APIError(status: 0, message: "找不到 SKILL.md 元数据结束行")
        }
        return (String(content[..<range.upperBound]), String(content[range.upperBound...]))
    }

    /// The CLI strips one surrounding pair of quotes, with no escape processing.
    private static func scalar(_ value: String) -> String {
        let text = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.hasPrefix("'") || text.hasPrefix("\"") ? "\"" + text + "\"" : text
    }

    static func new(name: String, description: String, body: String) -> String {
        "---\nname: \(name)\ndescription: \(scalar(description))\n---\n\(body)"
    }

    static func edit(_ content: String, oldDescription: String, description: String, body: String) throws -> String {
        let original = try split(content)
        var header = original.header
        if description != oldDescription,
           let regex = try? NSRegularExpression(pattern: "^([^\\S\\r\\n]*description[^\\S\\r\\n]*:[^\\S\\r\\n]*)[^\\r\\n]*", options: [.anchorsMatchLines]),
           let match = regex.firstMatch(in: header, range: NSRange(header.startIndex..., in: header)),
           let whole = Range(match.range, in: header), let prefix = Range(match.range(at: 1), in: header) {
            header.replaceSubrange(whole, with: String(header[prefix]) + scalar(description))
        }
        if body == original.body { return header + body }
        let crlf = header.contains("\r\n")
        if !header.hasSuffix("\n") { header += crlf ? "\r\n" : "\n" }
        var next = body
        let bareNewline = original.body.range(of: "(?<!\r)\n", options: .regularExpression) != nil
        if crlf && !bareNewline { next = next.replacingOccurrences(of: "\r?\n", with: "\r\n", options: .regularExpression) }
        return header + next
    }
}

struct CatalogEntry: Decodable, Identifiable, Hashable {
    var name: String
    var version: String?
    var description: String?
    var sourceUrl: String?
    var owner: String?
    var slug: String?
    var title: String?
    var remotes: [String]?
    var packages: [String]?
    var notes: [String]?

    var id: String { identity }
    var identity: String { owner.map { $0 + "/" + (slug ?? "") } ?? name }
    var heading: String { title?.isEmpty == false ? title! : name }
    var source: URL? { sourceUrl.flatMap { $0.hasPrefix("https://") ? URL(string: $0) : nil } }
    var origin: SkillOrigin? {
        guard let owner, let slug else { return nil }
        return SkillOrigin(owner: owner, slug: slug, version: version ?? "")
    }
}

struct CatalogPage: Decodable {
    var items: [CatalogEntry]?
    var nextCursor: String?
}

struct SkillChange: Decodable, Identifiable {
    var path: String
    var kind: String
    var before: String?
    var after: String?
    var oldSha256: String?
    var sha256: String?
    var id: String { path }
    var action: String { ["added": "新增", "modified": "修改", "removed": "移除"][kind] ?? kind }
}

struct SkillPlan: Decodable {
    var name: String
    var digest: String
    var revision: String?
    var manualImport: Bool?
    var installed: SkillOrigin?
    var changes: [SkillChange]?
    var reason: String?
}

struct SkillPreview: Decodable {
    var files: [String]?
    var content: String?
    var reason: String?
    var plan: SkillPlan?
}

extension APIClient {
    private static func definition(_ scope: String, _ name: String) -> String {
        "/v1/skill-definitions/" + segment(scope) + "/" + segment(name)
    }

    func skillDefinitions() async throws -> [ScopedSkill] { try await fetch("/v1/skill-definitions") }
    func skillDocument(_ skill: ScopedSkill) async throws -> SkillDocument { try await fetch(Self.definition(skill.scope, skill.name)) }

    func createSkill(scope: String, content: String) async throws -> SkillDocument {
        try await call("POST", "/v1/skill-definitions/" + Self.segment(scope), json: ["content": content])
    }

    func updateSkill(_ doc: SkillDocument, content: String) async throws -> SkillDocument {
        var body: [String: Any] = ["content": content]
        if let revision = doc.revision { body["revision"] = revision }
        return try await call("PUT", Self.definition(doc.scope, doc.name), json: body)
    }

    func removeSkill(_ doc: SkillDocument) async throws {
        try await run("DELETE", Self.definition(doc.scope, doc.name), json: doc.revision.map { ["revision": $0] } ?? [:])
    }

    func catalog(_ kind: String, query: String, cursor: String?) async throws -> CatalogPage {
        try await fetch("/v1/catalog/" + kind + Self.query([("q", query), ("cursor", cursor)]))
    }

    private static func release(_ origin: SkillOrigin, _ version: String, _ scope: String) -> String {
        query([("owner", origin.owner), ("slug", origin.slug), ("version", version), ("scope", scope)])
    }

    func skillPreview(_ origin: SkillOrigin, version: String, scope: String) async throws -> SkillPreview {
        try await fetch("/v1/catalog/skills/preview" + Self.release(origin, version, scope))
    }

    func installSkill(_ origin: SkillOrigin, version: String, scope: String, plan: SkillPlan) async throws {
        var body: [String: Any] = ["digest": plan.digest]
        if let revision = plan.revision { body["revision"] = revision }
        try await run("POST", "/v1/catalog/skills/install" + Self.release(origin, version, scope), json: body)
    }

    func latestSkillVersion(_ origin: SkillOrigin) async throws -> String {
        let latest: SkillOrigin = try await fetch("/v1/catalog/skills/latest" + Self.query([("owner", origin.owner), ("slug", origin.slug)]))
        return latest.version
    }
}
