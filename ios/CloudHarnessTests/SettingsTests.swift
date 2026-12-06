import XCTest
@testable import CloudHarness

final class ProviderDraftTests: XCTestCase {
    private func provider(hasKey: Bool = true) throws -> CustomProvider {
        let json = """
        {"id":"p1","name":"Demo","base_url":"https://api.example.com/v1","model":"chat-a","has_api_key":\(hasKey),
         "protocol":"anthropic","protocol_source":"manual","models":["chat-b"],
         "catalog":[{"id":"chat-a","display_name":"Chat A","context_window":200000,"spec_source":"manual"},
                    {"id":"chat-b"},{"id":"text-embedding-3"},{"id":"voice","category":"other"}],
         "catalog_fetched_at":"2026-12-01T00:00:00Z"}
        """
        return try APIClient.decode(CustomProvider.self, from: Data(json.utf8))
    }

    func testDecodesProviderAndClassifiesModels() throws {
        let value = try provider()
        XCTAssertEqual(value.enabled, ["chat-b", "chat-a"])
        XCTAssertEqual(value.catalog?.map(\.isChat), [true, true, false, false])
        XCTAssertEqual(value.catalog?.first?.specs, ["上下文 200K"])
    }

    func testSavedKeyIsKeptOnlyForTheSameOrigin() throws {
        var draft = ProviderDraft(try provider())
        XCTAssertFalse(draft.keyRequired)
        draft.baseURL = "https://api.example.com:443/v2"
        XCTAssertFalse(draft.keyRequired)
        draft.baseURL = "https://other.example.com/v1"
        XCTAssertTrue(draft.keyRequired)
        XCTAssertFalse(draft.canDetect)
        XCTAssertTrue(ProviderDraft(nil).keyRequired)
        XCTAssertFalse(ProviderDraft(try provider(hasKey: false)).keyRequired)
    }

    func testDefaultStaysEnabledAndInputRoundTrips() throws {
        var draft = ProviderDraft(try provider())
        draft.setEnabled("chat-a", false)
        XCTAssertTrue(draft.isEnabled("chat-a"))
        XCTAssertEqual(draft.add("voice"), "该模型不是对话模型，无法启用。")
        XCTAssertNil(draft.add(" chat-c "))
        draft.model = "chat-c"
        draft.setEnabled("chat-b", false)
        let input = try draft.input()
        XCTAssertEqual(input.models, ["chat-c", "chat-a"])
        XCTAssertNil(input.apiKey)
        XCTAssertEqual(input.protocolSource, "manual")
        XCTAssertEqual(input.catalog.count, 4)
        XCTAssertEqual(draft.detectInput.providerId, "p1")
        XCTAssertEqual(draft.detectInput.protocol, "anthropic")
    }

    func testInputRejectsMissingOrNonChatDefault() {
        var draft = ProviderDraft(nil)
        XCTAssertThrowsError(try draft.input()) { XCTAssertEqual($0 as? ProviderDraft.Invalid, .message("请先启用模型并设为默认。")) }
        draft.catalog = [CatalogModel(id: "whisper-1")]
        draft.model = "whisper-1"
        draft.enabled = ["whisper-1"]
        XCTAssertThrowsError(try draft.input()) {
            XCTAssertEqual($0 as? ProviderDraft.Invalid, .message("默认模型不是对话模型，请选择对话模型。"))
        }
    }

    func testDetectionKeepsManualSpecsAndPicksAChatDefault() throws {
        var draft = ProviderDraft(try provider())
        let result = try APIClient.decode(ModelDetection.self, from: Data("""
        {"protocol":"openai","models":[{"id":"tts-1"},{"id":"chat-a","display_name":"Renamed"},{"id":"chat-z"}],
         "fetched_at":"2026-12-06T00:00:00Z","alternatives":["anthropic"]}
        """.utf8))
        draft.apply(result)
        XCTAssertEqual(draft.proto, .openai)
        XCTAssertEqual(draft.catalog.map(\.title), ["tts-1", "Chat A", "chat-z"])
        XCTAssertEqual(draft.model, "chat-a")
        XCTAssertEqual(draft.choices.map(\.id), ["chat-b", "chat-a", "tts-1", "chat-z"])

        var fresh = ProviderDraft(nil)
        fresh.apply(result)
        XCTAssertEqual(fresh.model, "chat-a")
        XCTAssertEqual(fresh.enabled, ["chat-a"])
    }
}

final class SettingsDecodingTests: XCTestCase {
    func testDecodesUsageWithUnknownCostAndCacheRate() throws {
        let json = """
        {"days":30,"start_date":"2026-11-07","end_date":"2026-12-06","tz_offset_minutes":480,"available_models":["demo"],
         "summary":{"total_tokens":1305,"input_tokens":896,"output_tokens":409,"cached_tokens":0,"cache_creation_tokens":0,
           "reasoning_tokens":0,"cache_reported_input_tokens":0,"cache_hit_rate":null,"model_calls":14,"active_days":1,
           "current_streak":1,"longest_streak":1,"peak_day":"2026-12-06","peak_day_tokens":1305,
           "avg_output_tok_per_sec":30.58,"total_latency_ms":13373,"estimated_cost_usd":null},
         "daily":[{"date":"2026-12-06","total_tokens":1305,"input_tokens":896,"output_tokens":409,"cached_tokens":0,
           "reasoning_tokens":0,"cache_reported_input_tokens":0,"model_calls":14,"latency_ms":13373,
           "estimated_cost_usd":null,"top_model":"demo"}],
         "by_model":[{"model":"demo","provider":"openai","total_tokens":1305,"input_tokens":896,"output_tokens":409,
           "cached_tokens":0,"reasoning_tokens":0,"cache_reported_input_tokens":0,"cache_hit_rate":null,"model_calls":14,
           "latency_ms":13373,"avg_output_tok_per_sec":30.58,"estimated_cost_usd":null,"share":1}]}
        """
        let usage = try APIClient.decode(UsageAnalytics.self, from: Data(json.utf8))
        XCTAssertEqual(usage.summary.totalTokens, 1305)
        XCTAssertNil(usage.summary.estimatedCostUsd)
        XCTAssertNotNil(usage.daily.first?.day)
        XCTAssertEqual(usage.byModel.first?.providerLabel, "openai")
        XCTAssertEqual(Format.cost(nil), "未知")
        XCTAssertEqual(Format.cost(0.01234), "$0.0123")
        XCTAssertEqual(Format.percent(nil), "未上报")
        XCTAssertEqual(Format.compact(1_250_000), "1.2M")
        XCTAssertEqual(Format.compact(2000), "2K")
    }

    func testDecodesStatsDoctorAndRoles() throws {
        let stats = try APIClient.decode(StatsView.self, from: Data("""
        {"sessions":4,"runs":5,"events":27,"active_runs":2,"failed_runs":1,"model_calls":8,
         "usage":{"input_tokens":256,"output_tokens":96,"cached_tokens":0,"cache_hit_rate":0,"cost":null},
         "budget":{"model_used":8,"model_max":100,"tool_used":3,"tool_max":100},
         "policy":{"allow":2,"ask":1,"deny":0},"hooks":{"total":6,"warnings":0,"blocked":0},
         "recent_errors":[{"run_id":"run_1","session_id":"ses_1","type":"run.failed","message":"boom","at":"2026-11-19T18:30:00Z"}]}
        """.utf8))
        XCTAssertEqual(stats.activeRuns, 2)
        XCTAssertEqual(stats.recentErrors?.first?.message, "boom")

        let doctor = try APIClient.decode([DoctorCheck].self, from: Data("""
        [{"name":"oracle","status":"ok","detail":"x","oracle":{"consultations":0}},{"name":"failed_runs","status":"warn","detail":"1","run_id":"run_1"}]
        """.utf8))
        XCTAssertEqual(doctor.map(\.status), ["ok", "warn"])

        let roles = try APIClient.decode(ModelRoles.self, from: Data("""
        {"version":3,"planner":{"model_id":"a","fallback_model_id":""},"executor":{"model_id":"","fallback_model_id":""},
         "fast":{"model_id":"","fallback_model_id":""}}
        """.utf8))
        XCTAssertEqual(roles.planner.modelId, "a")
    }

    func testFallbackMustShareTheProvider() throws {
        let models = try APIClient.decode([ModelOption].self, from: Data("""
        [{"id":"a","name":"A","provider":"openai","provider_id":"p1"},{"id":"b","name":"","model":"b-model","provider":"openai","provider_id":"p2"},
         {"id":"c","name":"C","provider":"openai"},{"id":"d","name":"D","provider":"openai"}]
        """.utf8))
        XCTAssertFalse(ModelRolesView.sameProvider(models[0], models[1]))
        XCTAssertFalse(ModelRolesView.sameProvider(models[0], models[2]))
        XCTAssertTrue(ModelRolesView.sameProvider(models[2], models[3]))
        XCTAssertEqual(models[1].label, "b-model")
    }
}

final class ProviderDraftEndpointTests: XCTestCase {
    func testChangingOriginDropsKeyAndCatalog() {
        var draft = ProviderDraft(nil)
        draft.baseURL = "https://a.example/v1"
        draft.key = "secret"
        draft.catalog = [CatalogModel(id: "m")]
        draft.fetchedAt = "t"
        draft.baseURL = "https://a.example/v1/ "
        XCTAssertEqual(draft.catalog.map(\.id), ["m"])
        draft.baseURL = "https://a.example/v2"
        XCTAssertEqual(draft.key, "secret")
        XCTAssertTrue(draft.catalog.isEmpty)
        XCTAssertNil(draft.fetchedAt)
        draft.baseURL = "https://b.example/v2"
        XCTAssertEqual(draft.key, "")
    }

    func testDetectionKeepsManualSpecsOfEnabledUnlistedModel() {
        var draft = ProviderDraft(nil)
        var custom = CatalogModel(id: "custom")
        custom.specSource = "manual"
        var unused = CatalogModel(id: "unused")
        unused.specSource = "manual"
        draft.catalog = [custom, unused]
        draft.setEnabled("custom", true)
        draft.apply(ModelDetection(protocol: "openai", models: [CatalogModel(id: "listed")], fetchedAt: "t", alternatives: nil))
        XCTAssertEqual(draft.catalog.map(\.id), ["custom", "listed"])
        draft.apply(ModelDetection(protocol: "openai", models: (0..<1000).map { CatalogModel(id: "m\($0)") }, fetchedAt: "t", alternatives: nil))
        XCTAssertEqual(draft.catalog.count, 1000)
        XCTAssertEqual(draft.catalog.first?.id, "custom")
    }
}

final class ReviewFixTests: XCTestCase {
    private func budget(_ json: String) throws -> Budget { try APIClient.decode(Budget.self, from: Data(json.utf8)) }

    func testBudgetExtensionRaisesEveryReachedLimit() throws {
        let calls = try budget(#"{"max_model_calls":100,"used_model_calls":100,"max_tokens":0,"max_cost_usd":0}"#).raise
        XCTAssertEqual(calls.body.extraModelCalls, 10)
        XCTAssertNil(calls.body.extraTokens)

        let spend = try budget("""
        {"max_model_calls":100,"used_model_calls":5,"max_tokens":1000,"used_input_tokens":900,"used_output_tokens":300,
         "max_cost_usd":2,"used_cost_usd":2.5}
        """).raise
        XCTAssertNil(spend.body.extraModelCalls)
        XCTAssertEqual(spend.body.extraTokens, 700)
        XCTAssertEqual(spend.body.extraCostUsd, 1.5)
        XCTAssertEqual(spend.label, "增加 700 个 token、$1.50 费用上限并继续")
    }

    func testQueryEscapesPlus() {
        let client = APIClient(config: HostConfig(baseURL: URL(string: "http://h:1/p")!, token: ""))
        let request = client.makeRequest("GET", "/v1/workspace-dirs", query: [URLQueryItem(name: "path", value: "/a+b c/d&e")])
        XCTAssertEqual(request.url?.absoluteString, "http://h:1/p/v1/workspace-dirs?path=/a%2Bb%20c/d%26e")
    }
}
