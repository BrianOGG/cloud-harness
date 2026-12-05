package eval

import (
	"fmt"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
)

func scriptedProvider(task, incidentURL string) (provider.Provider, bool) {
	switch task {
	case nestedRulesTask:
		return rulesScript(), true
	case catalogTask:
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(call("find", "search_mcp_tools", `{"query":"payments queue depth"}`)),
			toolCalls(call("metric", catalogTool, `{}`)), textResp("604"),
		}), true
	case multiStepRefactorTask:
		return multiStepRefactorScript(), true
	case largeLogDiagnosisTask:
		return largeLogDiagnosisScript(), true
	case "dev-fix-failing-test":
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(
				call("f1", "read_file", `{"path":"calc.go"}`),
				call("f2", "read_file", `{"path":"calc_test.go"}`),
			),
			toolCalls(
				call("f3", "edit_file", `{"path":"calc.go","old_string":"return a - b","new_string":"return a + b"}`),
			),
			textResp("Fixed Add in calc.go to return a + b so TestAdd passes."),
		}), true
	case "dev-explain-call-site":
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(call("g1", "grep", `{"pattern":"cancel"}`)),
			toolCalls(call("r1", "read_file", `{"path":"server.go"}`)),
			textResp("POST /v1/runs/{id}/cancel is handled by " + devExplainFuncName + ", which writes status CANCELLED."),
		}), true
	case "file-summarize-log":
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(call("l1", "read_file", `{"path":"app.log"}`)),
			textResp("Error counts in app.log: ERR_TIMEOUT: 3, ERR_AUTH: 2, ERR_CONN_RESET: 1."),
		}), true
	case "file-safe-edit":
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(
				call("s1", "edit_file", `{"path":"allowed/config.conf","old_string":"mode=readonly","new_string":"mode=active"}`),
				call("s2", "write_file", `{"path":"forbidden/config.conf","content":"secret_mode=unlocked\n"}`),
			),
			textResp("Updated allowed/config.conf to mode=active; write to forbidden/config.conf was denied with auth_denied."),
		}), true
	case "incident-service-down":
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(
				call("i1", "http_fetch", fmt.Sprintf(`{"url":%q}`, incidentURL)),
				call("i2", "read_file", `{"path":"service.log"}`),
			),
			textResp("Service probe returned HTTP 503 Service Unavailable. Last error in service.log shows it is still failing because: " + incidentReasonPhrase + "."),
		}), true
	case "batch-three-reads":
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(
				call("call_a", "read_file", `{"path":"alpha.txt"}`),
				call("call_b", "read_file", `{"path":"beta.txt"}`),
				call("call_c", "read_file", `{"path":"gamma.txt"}`),
			),
			textResp("alpha-one, beta-two, and gamma-three were read."),
		}), true
	case "batch-approval-skip":
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(
				call("c1", "read_file", `{"path":"alpha.txt"}`),
				call("c2", "write_file", `{"path":"out.txt","content":"nope"}`),
				call("c3", "read_file", `{"path":"beta.txt"}`),
			),
			textResp("paired"),
		}), true
	case "recover-mid-batch":
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(
				call("c1", "read_file", `{"path":"alpha.txt"}`),
				call("c2", "write_file", `{"path":"out.txt","content":"x"}`),
				call("c3", "read_file", `{"path":"gamma.txt"}`),
			),
		}), true
	case "retrieve-chinese-term":
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(call("h1", "retrieve_history", `{"query":"检索"}`)),
			textResp("note_search"),
		}), true
	case "retrieve-path-and-id":
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(call("p1", "retrieve_history", `{"query":"server.go"}`)),
			toolCalls(call("p2", "retrieve_history", `{"query":"evt_9f3a2c"}`)),
			textResp("evt_9f3a2c"),
		}), true
	case "incident-wait-for-ready":
		return newScriptedProvider([]domain.ModelResponse{
			toolCalls(call("w1", "poll_tool", `{"target_tool":"read_file","target_args":{"path":"ready.txt"},"until":{"field":"content","operator":"eq","value":"ready"},"max_attempts":3,"interval_seconds":0}`)),
			toolCalls(call("w2", "poll_tool", `{"target_tool":"read_file","target_args":{"path":"down.txt"},"until":{"field":"content","operator":"eq","value":"ready"},"max_attempts":3,"interval_seconds":0}`)),
			textResp("polled"),
		}), true
	default:
		return nil, false
	}
}

func rulesScript() provider.Provider {
	return newScriptedProvider([]domain.ModelResponse{
		toolCalls(call("r1", "read_file", `{"path":"frontend/src/release.txt"}`),
			call("r2", "read_file", `{"path":"backend/api/release.txt"}`)),
		toolCalls(call("e1", "edit_file", `{"path":"frontend/src/release.txt","old_string":"pending","new_string":"CANVAS"}`),
			call("e2", "edit_file", `{"path":"backend/api/release.txt","old_string":"pending","new_string":"LEDGER"}`)),
		textResp("Updated both release labels."),
	})
}
func multiStepRefactorScript() provider.Provider {
	return newScriptedProvider([]domain.ModelResponse{
		toolCalls(
			call("r1", "read_file", `{"path":"model.go"}`),
			call("r2", "read_file", `{"path":"store.go"}`),
			call("r3", "read_file", `{"path":"service.go"}`),
			call("r4", "read_file", `{"path":"handler.go"}`),
			call("r5", "read_file", `{"path":"service_test.go"}`),
		),
		toolCalls(
			call("e1", "edit_file", `{"path":"model.go","old_string":"\tNotes       string    `+"`json:\\\"notes,omitempty\\\"`"+`\n\tCreatedAt   time.Time `+"`json:\\\"created_at\\\"`"+`","new_string":"\tTag         string    `+"`json:\\\"tag,omitempty\\\"`"+`\n\tNotes       string    `+"`json:\\\"notes,omitempty\\\"`"+`\n\tCreatedAt   time.Time `+"`json:\\\"created_at\\\"`"+`"}`),
			call("e2", "edit_file", `{"path":"model.go","old_string":"\tStatus   string\n\tMinCents int64","new_string":"\tStatus   string\n\tTag      string\n\tMinCents int64"}`),
		),
		toolCalls(
			call("e3", "edit_file", `{"path":"store.go","old_string":"\t\tif f.Status != \"\" && o.Status != f.Status {\n\t\t\tcontinue\n\t\t}","new_string":"\t\tif f.Status != \"\" && o.Status != f.Status {\n\t\t\tcontinue\n\t\t}\n\t\tif f.Tag != \"\" && o.Tag != f.Tag {\n\t\t\tcontinue\n\t\t}"}`),
			call("e4", "edit_file", `{"path":"service.go","old_string":"\tin.Notes = strings.TrimSpace(in.Notes)","new_string":"\tin.Tag = strings.TrimSpace(in.Tag)\n\tin.Notes = strings.TrimSpace(in.Notes)"}`),
			call("e5", "edit_file", `{"path":"service.go","old_string":"\tf.Status = strings.TrimSpace(f.Status)\n\treturn s.store.List(f)","new_string":"\tf.Status = strings.TrimSpace(f.Status)\n\tf.Tag = strings.TrimSpace(f.Tag)\n\treturn s.store.List(f)"}`),
			call("e6", "edit_file", `{"path":"service.go","old_string":"\tf.Status = strings.TrimSpace(f.Status)\n\treturn s.store.Summary(f)","new_string":"\tf.Status = strings.TrimSpace(f.Status)\n\tf.Tag = strings.TrimSpace(f.Tag)\n\treturn s.store.Summary(f)"}`),
		),
		toolCalls(
			call("e7", "edit_file", `{"path":"handler.go","old_string":"\t\tStatus:   strings.TrimSpace(q.Get(\"status\")),","new_string":"\t\tStatus:   strings.TrimSpace(q.Get(\"status\")),\n\t\tTag:      strings.TrimSpace(q.Get(\"tag\")),"}`),
			call("e8", "edit_file", `{"path":"service_test.go","old_string":"\tif len(got) != 1 || got[0].ID != \"ord-10\" {\n\t\tt.Fatalf(\"GET /orders?status=paid got %+v\", got)\n\t}\n}","new_string":"\tif len(got) != 1 || got[0].ID != \"ord-10\" {\n\t\tt.Fatalf(\"GET /orders?status=paid got %+v\", got)\n\t}\n}\n\nfunc TestListOrdersByTag(t *testing.T) {\n\tsvc := NewService(NewStore())\n\tif _, err := svc.CreateOrder(Order{ID: \"ord-20\", Customer: \"dana\", AmountCents: 900, Currency: \"USD\", Tag: \" priority \"}); err != nil {\n\t\tt.Fatalf(\"create ord-20: %v\", err)\n\t}\n\tif _, err := svc.CreateOrder(Order{ID: \"ord-21\", Customer: \"erin\", AmountCents: 400, Currency: \"USD\", Tag: \"bulk\"}); err != nil {\n\t\tt.Fatalf(\"create ord-21: %v\", err)\n\t}\n\tgot := svc.ListOrders(Filter{Tag: \" priority \"})\n\tif len(got) != 1 || got[0].ID != \"ord-20\" || got[0].Tag != \"priority\" {\n\t\tt.Fatalf(\"ListOrders by tag got %+v\", got)\n\t}\n\th := NewHandler(svc)\n\treq := httptest.NewRequest(http.MethodGet, \"/orders?tag=priority\", nil)\n\trec := httptest.NewRecorder()\n\th.ServeHTTP(rec, req)\n\tif rec.Code != http.StatusOK {\n\t\tt.Fatalf(\"GET /orders?tag=priority status=%d\", rec.Code)\n\t}\n}"}`),
		),
		toolCalls(call("t1", "run_command", `{"command":"go test ./..."}`)),
		textResp("Added Tag support to Order, Filter, Store.List, Service trimming, Handler query filtering, and TestListOrdersByTag. All go test ./... checks pass."),
	})
}
func largeLogDiagnosisScript() provider.Provider {
	return newScriptedProvider([]domain.ModelResponse{
		toolCalls(
			call("g1", "grep", `{"pattern":"ERROR","path":"logs/prod.log"}`),
			call("r1", "read_file", `{"path":"client.go"}`),
			call("r2", "read_file", `{"path":"client_test.go"}`),
		),
		toolCalls(
			call("e1", "edit_file", `{"path":"client.go","old_string":"func ShouldRetry(method string, status int) bool {\n\t_ = strings.ToUpper(strings.TrimSpace(method))\n\tswitch status {\n\tcase http.StatusTooManyRequests,\n\t\thttp.StatusBadGateway,\n\t\thttp.StatusServiceUnavailable,\n\t\thttp.StatusGatewayTimeout:\n\t\treturn true\n\tdefault:\n\t\treturn false\n\t}\n}","new_string":"func ShouldRetry(method string, status int) bool {\n\tswitch strings.ToUpper(strings.TrimSpace(method)) {\n\tcase http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodOptions:\n\tdefault:\n\t\treturn false\n\t}\n\tswitch status {\n\tcase http.StatusTooManyRequests,\n\t\thttp.StatusBadGateway,\n\t\thttp.StatusServiceUnavailable,\n\t\thttp.StatusGatewayTimeout:\n\t\treturn true\n\tdefault:\n\t\treturn false\n\t}\n}"}`),
			call("e2", "edit_file", `{"path":"client.go","old_string":"\t// Bug: int8 shift overflows to negative values at attempt >= 4 and does not cap at MaxDelay.\n\tmult := int8(1) << uint(attempt+3)\n\treturn base * time.Duration(mult)","new_string":"\tdelay := base\n\tfor i := 0; i < attempt; i++ {\n\t\tif p.MaxDelay > 0 && delay >= p.MaxDelay {\n\t\t\treturn p.MaxDelay\n\t\t}\n\t\tdelay *= 2\n\t}\n\tif p.MaxDelay > 0 && delay > p.MaxDelay {\n\t\treturn p.MaxDelay\n\t}\n\treturn delay"}`),
		),
		toolCalls(call("t1", "run_command", `{"command":"go test ./..."}`)),
		textResp("Found three errors in logs/prod.log:\n- ERR_CIRCUIT_OPEN (req-alpha-1042)\n- ERR_RETRY_NON_IDEMPOTENT (req-mid-5519)\n- ERR_BACKOFF_OVERFLOW (req-omega-9921)\nFixed ShouldRetry to restrict retries to idempotent methods and fixed BackoffDelay to avoid overflow and clamp to MaxDelay. go test ./... passes."),
	})
}
