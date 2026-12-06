import Foundation

// These types decode with the plain decoder: memory ids are dictionary keys and must not be case-converted.

struct ProjectMemory: Decodable, Identifiable, Hashable {
    var id: String
    var scope: String?
    var kind: String
    var content: String
    var origin: String?
    var pinned: Bool?
    var hitCount: Int?
    var lastHitAt: String?
    var status: String?
    var archiveReason: String?
    var sourceSessionId: String?
    var sourceRunId: String?
    var sourceAvailable: Bool?
    var updatedAt: String?

    enum CodingKeys: String, CodingKey {
        case id, scope, kind, content, origin, pinned, status
        case hitCount = "hit_count", lastHitAt = "last_hit_at", archiveReason = "archive_reason"
        case sourceSessionId = "source_session_id", sourceRunId = "source_run_id"
        case sourceAvailable = "source_available", updatedAt = "updated_at"
    }

    var isGlobal: Bool { scope == "global" }
    var isPinned: Bool { pinned == true }
    var isArchived: Bool { status == "archived" }
}

enum MemoryText {
    static let kinds: [(id: String, label: String)] = [("preference", "偏好"), ("constraint", "约束"), ("decision", "决定"), ("fact", "事实"), ("lesson", "教训")]
    static func kind(_ id: String) -> String { kinds.first { $0.id == id }?.label ?? id }
    static let scopes: [(id: String, label: String)] = [("global", "全局（跨所有项目生效）"), ("project", "当前项目")]
    static let consolidationScopes: [(id: String, label: String)] = [("all", "全部记忆"), ("global", "仅全局记忆"), ("project", "仅当前项目")]
    static let operations = ["merge": "合并", "compress": "压缩", "archive": "归档", "promote": "提升为全局", "update": "更新"]
    static let jobStatus = ["pending": "排队中", "running": "正在整理", "done": "预览完成", "failed": "整理失败", "applied": "已应用"]

    static func sorted(_ items: [ProjectMemory]) -> [ProjectMemory] {
        items.sorted { a, b in
            if a.isPinned != b.isPinned { return a.isPinned }
            if a.isGlobal != b.isGlobal { return a.isGlobal }
            return (a.updatedAt ?? "") > (b.updatedAt ?? "")
        }
    }
}

struct MemoryDraft {
    var kind: String
    var content: String
    var scope: String?
    var pinned: Bool?

    var json: [String: Any] {
        var body: [String: Any] = ["kind": kind, "content": content]
        if let scope { body["scope"] = scope }
        if let pinned { body["pinned"] = pinned }
        return body
    }
}

struct MemoryOperation: Decodable, Identifiable, Hashable {
    var id: String
    var type: String
    var memoryId: String
    var before: String?
    var after: String?
    var reason: String?
    var sourceMemoryIds: [String]?
    var sourceBefores: [String: String]?
    var kind: String?
    var scope: String?
    var pinned: Bool?

    enum CodingKeys: String, CodingKey {
        case id, type, before, after, reason, kind, scope, pinned
        case memoryId = "memory_id", sourceMemoryIds = "source_memory_ids", sourceBefores = "source_befores"
    }
}

struct MemoryApplyResult: Decodable, Hashable {
    var appliedOperationIds: [String]?
    var operations: [MemoryOperation]?
    var appliedAt: String?

    enum CodingKeys: String, CodingKey {
        case operations
        case appliedOperationIds = "applied_operation_ids", appliedAt = "applied_at"
    }
}

struct MemoryJob: Decodable, Identifiable, Hashable {
    struct Preview: Decodable, Hashable { var operations: [MemoryOperation]? }

    var id: String
    var scope: String?
    var status: String
    var attempts: Int
    var preview: Preview?
    var result: MemoryApplyResult?
    var lastError: String?

    enum CodingKeys: String, CodingKey {
        case id, scope, status, attempts, preview, result
        case lastError = "last_error"
    }

    var operations: [MemoryOperation] { preview?.operations ?? [] }
    var running: Bool { status == "pending" || status == "running" }
}

extension APIClient {
    private static let memories = "/v1/project-memories"
    private static func memory(_ id: String) -> String { memories + "/" + segment(id) }

    func projectMemories(includeArchived: Bool) async throws -> [ProjectMemory] {
        try await get(Self.memories + (includeArchived ? "?include_archived=true" : ""))
    }

    func createMemory(_ draft: MemoryDraft) async throws -> ProjectMemory { try await post(Self.memories, draft.json) }
    func correctMemory(_ id: String, _ draft: MemoryDraft) async throws { try await run("PUT", Self.memory(id), json: draft.json) }
    func removeMemory(_ id: String) async throws { try await run("DELETE", Self.memory(id)) }
    func restoreMemory(_ id: String) async throws -> ProjectMemory { try await post(Self.memory(id) + "/restore") }

    func memoryJobs(scope: String) async throws -> [MemoryJob] {
        try await get(Self.memories + "/jobs" + Self.query([("scope", scope), ("limit", "20")]))
    }

    func memoryJob(_ id: String) async throws -> MemoryJob { try await get(Self.memories + "/jobs/" + Self.segment(id)) }
    func retryMemoryJob(_ id: String) async throws -> MemoryJob { try await post(Self.memories + "/jobs/" + Self.segment(id) + "/retry") }
    func previewConsolidation(scope: String) async throws -> MemoryJob { try await post(Self.memories + "/consolidations/preview", ["scope": scope]) }

    func applyConsolidation(_ id: String, operations: [String]) async throws -> MemoryJob {
        try await post(Self.memories + "/consolidations/" + Self.segment(id) + "/apply", ["operation_ids": operations])
    }
}
