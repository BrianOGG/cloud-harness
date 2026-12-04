package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/browser"
	"github.com/BrianOGG/cloud-harness/internal/domain"
)

type fakeBrowserRuntime struct {
	url       string
	navigated int
}

func (f *fakeBrowserRuntime) Navigate(_ context.Context, url string) (browser.Page, error) {
	f.url = url
	f.navigated++
	return browser.Page{URL: url, Title: "fixture", OK: true}, nil
}
func (f *fakeBrowserRuntime) Screenshot(context.Context, bool) (browser.Screenshot, error) {
	jpeg, _ := base64.StdEncoding.DecodeString("/9j/4AAQSkZJRgABAQAAAQABAAD/2w==")
	return browser.Screenshot{URL: f.url, Title: "fixture", OK: true, Data: jpeg, MediaType: "image/jpeg", Width: 1280, Height: 800}, nil
}
func (f *fakeBrowserRuntime) SubscribeFrames(context.Context) (<-chan browser.Frame, error) {
	ch := make(chan browser.Frame)
	close(ch)
	return ch, nil
}
func (f *fakeBrowserRuntime) DispatchInput(context.Context, []browser.InputEvent) error { return nil }
func (f *fakeBrowserRuntime) Status(context.Context) (browser.Status, error) {
	return browser.Status{Ready: true, URL: f.url, Title: "fixture"}, nil
}
func (f *fakeBrowserRuntime) Close(context.Context) error { return nil }

func browserFixture(t *testing.T) (*Broker, *fakeBrowserRuntime) {
	t.Helper()
	fake := &fakeBrowserRuntime{}
	manager := browser.NewManagerWithFactory(browser.Options{BaseDir: t.TempDir(), IdleTimeout: time.Hour}, func(context.Context, string, browser.SessionOptions) (browser.Runtime, error) { return fake, nil })
	t.Cleanup(manager.Close)
	broker := NewBroker(&memCharge{b: domain.Budget{MaxToolCalls: 20}}, memGrants{})
	RegisterBrowser(broker, manager)
	return broker, fake
}

func browserGrant(tool, origin string) domain.Grant {
	return domain.Grant{Subject: "test", SessionID: "ses_test", Tool: tool, Op: "call", ResourceScope: origin, State: "active"}
}

func browserEgressGrant(tool, origin string) domain.Grant {
	g := browserGrant(tool, origin)
	g.Op = "egress"
	return g
}

func TestBrowserNavigateValidationAndOriginExtraction(t *testing.T) {
	broker, fake := browserFixture(t)
	for _, raw := range []string{"file:///etc/passwd", "javascript:alert(1)", "about:blank", "http://user:pass@example.com/", "ftp://example.com/"} {
		res, err := broker.Invoke(context.Background(), Request{RunID: "run", SessionID: "ses_test", Tool: BrowserNavigateName, Args: json.RawMessage(`{"url":` + strconvQuote(raw) + `}`), ApprovalPossible: true})
		if err != nil || res.Error == nil || (res.Error.Code != domain.CodeInvalidArgument && res.Error.Code != domain.CodeAuthDenied) || fake.navigated != 0 {
			t.Fatalf("%s result=%+v err=%v navigated=%d", raw, res, err, fake.navigated)
		}
	}
	_, ok := broker.Lookup(BrowserNavigateName)
	if !ok {
		t.Fatal("navigate not registered")
	}
	resources, err := broker.ExtractResources(BrowserNavigateName, json.RawMessage(`{"url":"https://EXAMPLE.COM:443/a"}`))
	if err != nil || len(resources) != 1 || resources[0] != "https://example.com" {
		t.Fatalf("resources=%q err=%v", resources, err)
	}
}

func TestBrowserToolsUseGrantsAndReturnImageAttachment(t *testing.T) {
	broker, fake := browserFixture(t)
	grants := memGrants{grants: []domain.Grant{
		browserGrant(BrowserNavigateName, "https://example.com"), browserEgressGrant(BrowserNavigateName, "https://example.com"),
		browserGrant(BrowserScreenshotName, "https://example.com"), browserEgressGrant(BrowserScreenshotName, "https://example.com"),
	}}
	broker.grants = grants
	ctx := context.Background()
	nav, err := broker.Invoke(ctx, Request{RunID: "run", SessionID: "ses_test", Tool: BrowserNavigateName, Args: json.RawMessage(`{"url":"https://example.com/start"}`), ApprovalPossible: true})
	if err != nil || !nav.OK || fake.navigated != 1 {
		t.Fatalf("navigate=%+v err=%v", nav, err)
	}
	var body map[string]any
	if json.Unmarshal(nav.Data, &body) != nil || body["url"] != "https://example.com/start" || body["title"] != "fixture" {
		t.Fatalf("navigate data=%s", nav.Data)
	}
	shot, err := broker.Invoke(ctx, Request{RunID: "run", SessionID: "ses_test", Tool: BrowserScreenshotName, Args: json.RawMessage(`{}`), ApprovalPossible: true})
	if err != nil || !shot.OK || len(shot.Attachments) != 1 {
		t.Fatalf("screenshot=%+v err=%v", shot, err)
	}
	if string(shot.Data) == "" || json.Valid(shot.Data) == false || len(shot.Attachments[0].Data) == 0 || shot.Attachments[0].MediaType != "image/jpeg" {
		t.Fatalf("bad screenshot result data=%s attachments=%+v", shot.Data, shot.Attachments)
	}
	var decoded map[string]any
	_ = json.Unmarshal(shot.Data, &decoded)
	for _, key := range []string{"data", "image", "base64"} {
		if _, exists := decoded[key]; exists {
			t.Fatalf("tool JSON leaks image bytes: %s", shot.Data)
		}
	}
}

func TestBrowserToolsApprovalAndSensitiveEgress(t *testing.T) {
	broker, fake := browserFixture(t)
	ctx := context.Background()
	nav, err := broker.Invoke(ctx, Request{RunID: "run", SessionID: "ses_test", Tool: BrowserNavigateName, Args: json.RawMessage(`{"url":"https://example.com/"}`), ApprovalPossible: true})
	if err != nil || !nav.NeedsApproval || nav.Dispatched || fake.navigated != 0 {
		t.Fatalf("navigate approval=%+v err=%v", nav, err)
	}
	granted := memGrants{grants: []domain.Grant{browserGrant(BrowserNavigateName, "https://example.com")}}
	broker.grants = granted
	sensitive, err := broker.Invoke(ctx, Request{RunID: "run", SessionID: "ses_test", Tool: BrowserNavigateName, Args: json.RawMessage(`{"url":"https://example.com/"}`), ApprovalPossible: true, SensitiveSeen: true})
	if err != nil || sensitive.NeedsApproval || sensitive.Dispatched || sensitive.Error == nil || sensitive.Error.Code != domain.CodeAuthDenied {
		t.Fatalf("legacy sensitive egress guard=%+v err=%v", sensitive, err)
	}
	granted.grants = append(granted.grants, browserEgressGrant(BrowserNavigateName, "https://example.com"))
	broker.grants = granted
	allowed, err := broker.Invoke(ctx, Request{RunID: "run", SessionID: "ses_test", Tool: BrowserNavigateName, Args: json.RawMessage(`{"url":"https://example.com/"}`), ApprovalPossible: true, SensitiveSeen: true})
	if err != nil || !allowed.OK || !allowed.Dispatched {
		t.Fatalf("explicit sensitive egress grant=%+v err=%v", allowed, err)
	}
}

func strconvQuote(value string) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}
