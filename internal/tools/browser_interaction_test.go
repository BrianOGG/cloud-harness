package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/browser"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

type fakeInteractionBrowserRuntime struct {
	*fakeBrowserRuntime

	mu      sync.Mutex
	clicks  []browser.ClickOptions
	types   []browser.TypeOptions
	scrolls []browser.ScrollOptions
	doms    []browser.DOMOptions
	dom     browser.DOMSnapshot
	domErr  error
	typeErr error
}

func (f *fakeInteractionBrowserRuntime) Click(_ context.Context, opts browser.ClickOptions) (browser.Page, error) {
	f.mu.Lock()
	f.clicks = append(f.clicks, opts)
	f.mu.Unlock()
	return browser.Page{URL: f.url, Title: "fixture", OK: true}, nil
}

func (f *fakeInteractionBrowserRuntime) Type(_ context.Context, opts browser.TypeOptions) (browser.Page, error) {
	f.mu.Lock()
	f.types = append(f.types, opts)
	err := f.typeErr
	f.mu.Unlock()
	return browser.Page{URL: f.url, Title: "fixture", OK: true}, err
}

func (f *fakeInteractionBrowserRuntime) Scroll(_ context.Context, opts browser.ScrollOptions) (browser.Page, error) {
	f.mu.Lock()
	f.scrolls = append(f.scrolls, opts)
	f.mu.Unlock()
	return browser.Page{URL: f.url, Title: "fixture", OK: true}, nil
}

func (f *fakeInteractionBrowserRuntime) ReadDOM(_ context.Context, opts browser.DOMOptions) (browser.DOMSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.doms = append(f.doms, opts)
	snapshot := f.dom
	if snapshot.URL == "" {
		snapshot.URL = f.url
		snapshot.Title = "fixture"
	}
	return snapshot, f.domErr
}

func (f *fakeInteractionBrowserRuntime) counts() (int, int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.clicks), len(f.types), len(f.scrolls), len(f.doms)
}

func interactionBrowserFixture(t *testing.T) (*Broker, *fakeInteractionBrowserRuntime, *browser.Manager, *memCharge) {
	t.Helper()
	fake := &fakeInteractionBrowserRuntime{fakeBrowserRuntime: &fakeBrowserRuntime{}}
	manager := browser.NewManagerWithFactory(browser.Options{BaseDir: t.TempDir(), IdleTimeout: time.Hour, JanitorInterval: time.Hour}, func(context.Context, string, browser.SessionOptions) (browser.Runtime, error) {
		return fake, nil
	})
	t.Cleanup(manager.Close)
	charge := &memCharge{b: domain.Budget{MaxToolCalls: 30}}
	broker := NewBroker(charge, memGrants{})
	RegisterBrowser(broker, manager)
	return broker, fake, manager, charge
}

func startInteractionBrowser(t *testing.T, broker *Broker) {
	t.Helper()
	broker.grants = memGrants{grants: []domain.Grant{
		browserGrant(BrowserNavigateName, "https://example.com"),
		browserEgressGrant(BrowserNavigateName, "https://example.com"),
	}}
	res, err := broker.Invoke(context.Background(), Request{
		RunID: "run", SessionID: "ses_test", Tool: BrowserNavigateName,
		Args: json.RawMessage(`{"url":"https://example.com/"}`), ApprovalPossible: true,
	})
	if err != nil || !res.OK {
		t.Fatalf("start browser = %+v, %v", res, err)
	}
}

func interactionGrants() []domain.Grant {
	var grants []domain.Grant
	for _, tool := range []string{BrowserClickName, BrowserTypeName, BrowserScrollName, BrowserReadDOMName} {
		grants = append(grants, browserGrant(tool, "https://example.com"), browserEgressGrant(tool, "https://example.com"))
	}
	return grants
}

func TestBrowserInteractionSchemasAndAuthorizationFacts(t *testing.T) {
	broker, _, _, _ := interactionBrowserFixture(t)
	want := map[string]struct {
		readonly bool
		side     string
	}{
		BrowserClickName:   {false, security.SideReversible},
		BrowserTypeName:    {false, security.SideReversible},
		BrowserScrollName:  {false, security.SideReversible},
		BrowserReadDOMName: {true, security.SideObservation},
	}
	for _, name := range BrowserToolNames() {
		if !IsBrowserTool(name) || !broker.Has(name) {
			t.Fatalf("%s is not registered as a browser tool", name)
		}
	}
	for name, expected := range want {
		fact, ok := broker.Lookup(name)
		if !ok || fact.Readonly != expected.readonly || fact.SideEffect != expected.side || !fact.Egress || fact.DataClassification != security.ClassSensitive || fact.Idempotent {
			t.Fatalf("%s fact = %+v, %v", name, fact, ok)
		}
	}
	for _, spec := range BrowserSpecs(nil) {
		if !json.Valid(spec.Parameters) {
			t.Fatalf("%s schema is invalid: %s", spec.Name, spec.Parameters)
		}
		var schema map[string]any
		if err := json.Unmarshal(spec.Parameters, &schema); err != nil {
			t.Fatal(err)
		}
		if schema["additionalProperties"] != false {
			t.Fatalf("%s schema permits unknown fields", spec.Name)
		}
	}
}

func TestBrowserInteractionValidationDoesNotChargeOrExecute(t *testing.T) {
	broker, fake, _, charge := interactionBrowserFixture(t)
	tests := []struct {
		tool string
		args string
	}{
		{BrowserClickName, `{"x":1}`},
		{BrowserClickName, `{"x":-1,"y":1}`},
		{BrowserClickName, `{"x":1281,"y":1}`},
		{BrowserClickName, `{"x":1,"y":1,"button":"secondary"}`},
		{BrowserClickName, `{"x":1,"y":1,"click_count":4}`},
		{BrowserClickName, `{"x":1,"y":1,"method":"Runtime.evaluate"}`},
		{BrowserTypeName, `{"text":""}`},
		{BrowserTypeName, `{"text":"bad\u0000text"}`},
		{BrowserTypeName, `{"text":"` + strings.Repeat("x", browser.MaxInputTextBytes+1) + `"}`},
		{BrowserScrollName, `{}`},
		{BrowserScrollName, `{"delta_y":0}`},
		{BrowserScrollName, `{"delta_y":3001}`},
		{BrowserScrollName, `{"delta_y":1,"x":-1}`},
		{BrowserReadDOMName, `{"max_nodes":-1}`},
		{BrowserReadDOMName, `{"max_nodes":1001}`},
		{BrowserReadDOMName, `{"max_bytes":65537}`},
		{BrowserReadDOMName, `{"expression":"alert(1)"}`},
		{BrowserReadDOMName, `null`},
	}
	for i, tc := range tests {
		t.Run(tc.tool+"_"+strconv.Itoa(i), func(t *testing.T) {
			res, err := broker.Invoke(context.Background(), Request{
				RunID: "run", SessionID: "ses_test", Tool: tc.tool, Args: json.RawMessage(tc.args), ApprovalPossible: true,
			})
			if err != nil || res.Error == nil || res.Error.Code != domain.CodeInvalidArgument || res.Dispatched {
				t.Fatalf("result = %+v, %v", res, err)
			}
		})
	}
	if clicks, types, scrolls, dom := fake.counts(); clicks != 0 || types != 0 || scrolls != 0 || dom != 0 {
		t.Fatalf("invalid calls executed: %d %d %d %d", clicks, types, scrolls, dom)
	}
	if charge.b.UsedToolCalls != 0 {
		t.Fatalf("invalid calls consumed %d budget", charge.b.UsedToolCalls)
	}
}

func TestBrowserInteractionApprovalEgressAndOriginExtraction(t *testing.T) {
	broker, fake, _, charge := interactionBrowserFixture(t)
	startInteractionBrowser(t, broker)
	resources, err := broker.ExtractRequestResources(Request{
		Tool: BrowserClickName, SessionID: "ses_test", Args: json.RawMessage(`{"x":10,"y":20}`),
	})
	if err != nil || len(resources) != 1 || resources[0] != "https://example.com" {
		t.Fatalf("origin resources = %q, %v", resources, err)
	}
	broker.grants = memGrants{}
	calls := []struct {
		tool string
		args string
	}{
		{BrowserClickName, `{"x":10,"y":20}`},
		{BrowserTypeName, `{"text":"hello"}`},
		{BrowserScrollName, `{"delta_y":240}`},
		{BrowserReadDOMName, `{}`},
	}
	for _, call := range calls {
		res, err := broker.Invoke(context.Background(), Request{
			RunID: "run", SessionID: "ses_test", Tool: call.tool, Args: json.RawMessage(call.args), ApprovalPossible: true,
		})
		if err != nil || !res.NeedsApproval || res.Dispatched {
			t.Fatalf("%s approval = %+v, %v", call.tool, res, err)
		}
	}
	if clicks, types, scrolls, dom := fake.counts(); clicks != 0 || types != 0 || scrolls != 0 || dom != 0 {
		t.Fatalf("approval-only calls executed: %d %d %d %d", clicks, types, scrolls, dom)
	}
	if charge.b.UsedToolCalls != 1 {
		t.Fatalf("approval-only calls consumed budget: %d", charge.b.UsedToolCalls)
	}

	for _, call := range calls {
		broker.grants = memGrants{grants: []domain.Grant{browserGrant(call.tool, "https://example.com")}}
		res, err := broker.Invoke(context.Background(), Request{
			RunID: "run", SessionID: "ses_test", Tool: call.tool, Args: json.RawMessage(call.args), ApprovalPossible: true,
		})
		if err != nil || !res.NeedsApproval || res.Dispatched {
			t.Fatalf("%s call grant without egress = %+v, %v", call.tool, res, err)
		}
		broker.grants = memGrants{grants: []domain.Grant{browserGrant(call.tool, "https://example.com"), browserEgressGrant(call.tool, "https://example.com")}}
		res, err = broker.Invoke(context.Background(), Request{
			RunID: "run", SessionID: "ses_test", Tool: call.tool, Args: json.RawMessage(call.args), ApprovalPossible: true,
		})
		if err != nil || !res.OK || !res.Dispatched || res.DataClassification != security.ClassSensitive {
			t.Fatalf("%s authorized call = %+v, %v", call.tool, res, err)
		}
	}
	if clicks, types, scrolls, dom := fake.counts(); clicks != 1 || types != 1 || scrolls != 1 || dom != 1 {
		t.Fatalf("authorized calls = %d %d %d %d", clicks, types, scrolls, dom)
	}
	if charge.b.UsedToolCalls != 5 {
		t.Fatalf("used tool calls = %d, want navigation plus four dispatches", charge.b.UsedToolCalls)
	}
}

func TestBrowserInteractionUsesBrokerDispatchObserver(t *testing.T) {
	broker, fake, _, _ := interactionBrowserFixture(t)
	startInteractionBrowser(t, broker)
	broker.grants = memGrants{}
	observed := 0
	ctx := WithDispatchObserver(context.Background(), func(context.Context, Request) func() {
		observed++
		return func() {}
	})
	denied, err := broker.Invoke(ctx, Request{RunID: "run", SessionID: "ses_test", Tool: BrowserClickName, Args: json.RawMessage(`{"x":1,"y":1}`)})
	if err != nil || denied.Error == nil || denied.Error.Code != domain.CodeAuthDenied || observed != 0 {
		t.Fatalf("denied dispatch observation = %+v, %v, observed=%d", denied, err, observed)
	}
	broker.grants = memGrants{grants: interactionGrants()}
	allowed, err := broker.Invoke(ctx, Request{RunID: "run", SessionID: "ses_test", Tool: BrowserClickName, Args: json.RawMessage(`{"x":1,"y":1}`)})
	if err != nil || !allowed.OK || observed != 1 {
		t.Fatalf("allowed dispatch observation = %+v, %v, observed=%d", allowed, err, observed)
	}
	if clicks, _, _, _ := fake.counts(); clicks != 1 {
		t.Fatalf("observed clicks = %d", clicks)
	}
}

func TestBrowserInteractionChildRunsCannotUseSessionGrants(t *testing.T) {
	broker, fake, _, _ := interactionBrowserFixture(t)
	startInteractionBrowser(t, broker)
	broker.grants = memGrants{grants: interactionGrants()}
	for _, call := range []struct {
		tool string
		args string
	}{
		{BrowserClickName, `{"x":10,"y":20}`},
		{BrowserTypeName, `{"text":"hello"}`},
		{BrowserScrollName, `{"delta_y":240}`},
		{BrowserReadDOMName, `{}`},
	} {
		res, err := broker.Invoke(context.Background(), Request{
			RunID: "run_child", SessionID: "ses_test", ChildRun: true,
			Tool: call.tool, Args: json.RawMessage(call.args), ApprovalPossible: true,
		})
		if err != nil || res.Error == nil || res.Error.Code != domain.CodeAuthDenied || res.Dispatched {
			t.Fatalf("child %s = %+v, %v", call.tool, res, err)
		}
	}
	if clicks, types, scrolls, dom := fake.counts(); clicks != 0 || types != 0 || scrolls != 0 || dom != 0 {
		t.Fatalf("child browser input executed: %d %d %d %d", clicks, types, scrolls, dom)
	}
}

func TestBrowserInteractionToolsRespectHumanLease(t *testing.T) {
	broker, fake, manager, _ := interactionBrowserFixture(t)
	startInteractionBrowser(t, broker)
	broker.grants = memGrants{grants: interactionGrants()}
	lease, err := manager.AcquireControl(context.Background(), "ses_test")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []struct {
		tool string
		args string
	}{
		{BrowserClickName, `{"x":10,"y":20}`},
		{BrowserTypeName, `{"text":"hello"}`},
		{BrowserScrollName, `{"delta_y":240}`},
	} {
		res, err := broker.Invoke(context.Background(), Request{
			RunID: "run", SessionID: "ses_test", Tool: call.tool, Args: json.RawMessage(call.args),
		})
		if err != nil || res.Error == nil || res.Error.Code != domain.CodeLease || !res.Dispatched {
			t.Fatalf("%s during lease = %+v, %v", call.tool, res, err)
		}
	}
	if clicks, types, scrolls, dom := fake.counts(); clicks != 0 || types != 0 || scrolls != 0 || dom != 0 {
		t.Fatalf("input reached runtime during lease: %d %d %d %d", clicks, types, scrolls, dom)
	}
	res, err := broker.Invoke(context.Background(), Request{RunID: "run", SessionID: "ses_test", Tool: BrowserReadDOMName, Args: json.RawMessage(`{}`)})
	if err != nil || !res.OK {
		t.Fatalf("read_dom during lease = %+v, %v", res, err)
	}
	if _, err := manager.ReleaseControl(context.Background(), "ses_test", lease.ControlToken); err != nil {
		t.Fatal(err)
	}
	res, err = broker.Invoke(context.Background(), Request{RunID: "run", SessionID: "ses_test", Tool: BrowserClickName, Args: json.RawMessage(`{"x":10,"y":20}`)})
	if err != nil || !res.OK {
		t.Fatalf("click after handback = %+v, %v", res, err)
	}
}

func TestBrowserReadDOMRedactsAndPreservesClassificationForLoop(t *testing.T) {
	broker, fake, _, _ := interactionBrowserFixture(t)
	startInteractionBrowser(t, broker)
	fake.dom = browser.DOMSnapshot{
		URL: "https://example.com/", Title: "fixture",
		Text: "hello api_key=supersecret123456\ncontact alice@example.com", Nodes: 3,
	}
	broker.grants = memGrants{grants: interactionGrants()}
	first, err := broker.Invoke(context.Background(), Request{RunID: "run", SessionID: "ses_test", Tool: BrowserReadDOMName, Args: json.RawMessage(`{}`)})
	if err != nil || !first.OK {
		t.Fatalf("read_dom = %+v, %v", first, err)
	}
	if strings.Contains(string(first.Data), "supersecret123456") || !strings.Contains(string(first.Data), security.Redacted) {
		t.Fatalf("DOM result was not redacted: %s", first.Data)
	}
	if first.DataClassification != security.ClassSecret || !strings.Contains(string(first.Data), `"data_classification":"secret"`) {
		t.Fatalf("original secret classification was lost: class=%s data=%s", first.DataClassification, first.Data)
	}

	second, err := broker.Invoke(context.Background(), Request{
		RunID: "run", SessionID: "ses_test", Tool: BrowserReadDOMName, Args: json.RawMessage(`{}`),
		DataClassification: first.DataClassification, SensitiveSeen: true,
	})
	if err != nil || second.Error == nil || second.Error.Code != domain.CodeAuthDenied || second.Dispatched {
		t.Fatalf("accumulated secret egress = %+v, %v", second, err)
	}
	if _, _, _, dom := fake.counts(); dom != 1 {
		t.Fatalf("secret-class follow-up dispatched %d DOM reads", dom-1)
	}
}

func TestBrowserReadDOMResultEnforcesLimitsAfterRedaction(t *testing.T) {
	broker, fake, _, _ := interactionBrowserFixture(t)
	startInteractionBrowser(t, broker)
	fake.dom = browser.DOMSnapshot{
		URL: "https://example.com/", Title: "fixture", Nodes: 999,
		Text: strings.Repeat("api_key=1234567890 ", 20),
	}
	broker.grants = memGrants{grants: interactionGrants()}
	res, err := broker.Invoke(context.Background(), Request{
		RunID: "run", SessionID: "ses_test", Tool: BrowserReadDOMName,
		Args: json.RawMessage(`{"max_nodes":3,"max_bytes":64}`),
	})
	if err != nil || !res.OK {
		t.Fatalf("bounded read_dom = %+v, %v", res, err)
	}
	var body struct {
		Text      string `json:"text"`
		Truncated bool   `json:"truncated"`
		Nodes     int    `json:"nodes"`
	}
	if err := json.Unmarshal(res.Data, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Text) > 64 || !utf8.ValidString(body.Text) || !body.Truncated || body.Nodes != 3 {
		t.Fatalf("bounded DOM result = %+v", body)
	}
	if strings.Contains(string(res.Data), "1234567890") {
		t.Fatalf("bounded DOM leaked a credential: %s", res.Data)
	}
}

func TestBrowserInteractionErrorsAreRedactedAndBudgetIsEnforced(t *testing.T) {
	broker, fake, _, charge := interactionBrowserFixture(t)
	startInteractionBrowser(t, broker)
	broker.grants = memGrants{grants: interactionGrants()}
	fake.typeErr = errors.New("password=supersecret123456")
	res, err := broker.Invoke(context.Background(), Request{
		RunID: "run", SessionID: "ses_test", Tool: BrowserTypeName, Args: json.RawMessage(`{"text":"hello"}`),
	})
	if err != nil || res.Error == nil || res.Error.Code != domain.CodeToolError || strings.Contains(res.Error.Message, "supersecret123456") {
		t.Fatalf("redacted error = %+v, %v", res, err)
	}
	charge.b.UsedToolCalls = charge.b.MaxToolCalls
	res, err = broker.Invoke(context.Background(), Request{
		RunID: "run", SessionID: "ses_test", Tool: BrowserClickName, Args: json.RawMessage(`{"x":1,"y":1}`),
	})
	if err != nil || res.Error == nil || res.Error.Code != domain.CodeBudget || res.Dispatched {
		t.Fatalf("budget result = %+v, %v", res, err)
	}
	if clicks, _, _, _ := fake.counts(); clicks != 0 {
		t.Fatalf("budget-denied click executed %d times", clicks)
	}
}
