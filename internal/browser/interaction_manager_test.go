package browser

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

type interactionLeaseRuntime struct {
	*leaseTestRuntime

	mu     sync.Mutex
	clicks []ClickOptions
	types  []TypeOptions
	scroll []ScrollOptions
	dom    []DOMOptions

	clickEntered chan struct{}
	clickRelease chan struct{}
}

func (r *interactionLeaseRuntime) Click(_ context.Context, opts ClickOptions) (Page, error) {
	if r.clickEntered != nil {
		close(r.clickEntered)
		<-r.clickRelease
	}
	r.mu.Lock()
	r.clicks = append(r.clicks, opts)
	r.mu.Unlock()
	return Page{URL: "https://example.com/", Title: "fixture", OK: true}, nil
}

func (r *interactionLeaseRuntime) Type(_ context.Context, opts TypeOptions) (Page, error) {
	r.mu.Lock()
	r.types = append(r.types, opts)
	r.mu.Unlock()
	return Page{URL: "https://example.com/", Title: "fixture", OK: true}, nil
}

func (r *interactionLeaseRuntime) Scroll(_ context.Context, opts ScrollOptions) (Page, error) {
	r.mu.Lock()
	r.scroll = append(r.scroll, opts)
	r.mu.Unlock()
	return Page{URL: "https://example.com/", Title: "fixture", OK: true}, nil
}

func (r *interactionLeaseRuntime) ReadDOM(_ context.Context, opts DOMOptions) (DOMSnapshot, error) {
	r.mu.Lock()
	r.dom = append(r.dom, opts)
	r.mu.Unlock()
	return DOMSnapshot{URL: "https://example.com/", Title: "fixture", Text: "button: Submit", Nodes: 2}, nil
}

func (r *interactionLeaseRuntime) interactionCounts() (int, int, int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.clicks), len(r.types), len(r.scroll), len(r.dom)
}

func newInteractionLeaseManager(t *testing.T) (*Manager, *interactionLeaseRuntime, *leaseTestClock) {
	t.Helper()
	runtime := &interactionLeaseRuntime{leaseTestRuntime: &leaseTestRuntime{ready: true}}
	clock := &leaseTestClock{now: time.Now()}
	manager := NewManagerWithFactory(Options{
		BaseDir: t.TempDir(), IdleTimeout: time.Hour, JanitorInterval: time.Hour,
		ControlLeaseTTL: 10 * time.Second, Now: clock.Now,
	}, func(context.Context, string, SessionOptions) (Runtime, error) { return runtime, nil })
	t.Cleanup(manager.Close)
	if _, err := manager.Navigate(context.Background(), "ses_test", "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	return manager, runtime, clock
}

func TestUserLeaseRejectsAgentInputButAllowsObservation(t *testing.T) {
	manager, runtime, _ := newInteractionLeaseManager(t)
	ctx := context.Background()
	lease, err := manager.AcquireControl(ctx, "ses_test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.AgentClick(ctx, "ses_test", ClickOptions{X: 1, Y: 1}); !domain.IsCode(err, domain.CodeLease) {
		t.Fatalf("agent click during lease = %v", err)
	}
	if _, err := manager.AgentType(ctx, "ses_test", TypeOptions{Text: "x"}); !domain.IsCode(err, domain.CodeLease) {
		t.Fatalf("agent type during lease = %v", err)
	}
	if _, err := manager.AgentScroll(ctx, "ses_test", ScrollOptions{DeltaY: 10}); !domain.IsCode(err, domain.CodeLease) {
		t.Fatalf("agent scroll during lease = %v", err)
	}
	if clicks, types, scrolls, dom := runtime.interactionCounts(); clicks != 0 || types != 0 || scrolls != 0 || dom != 0 {
		t.Fatalf("agent input reached runtime during lease: %d %d %d %d", clicks, types, scrolls, dom)
	}
	if _, err := manager.AgentReadDOM(ctx, "ses_test", DOMOptions{}); err != nil {
		t.Fatalf("observation during human control = %v", err)
	}
	if _, err := manager.Screenshot(ctx, "ses_test", false); err != nil {
		t.Fatalf("existing screenshot behavior changed during lease = %v", err)
	}
	if _, _, _, dom := runtime.interactionCounts(); dom != 1 {
		t.Fatalf("DOM observations = %d, want 1", dom)
	}
	if err := manager.DispatchUserInput(ctx, "ses_test", lease.ControlToken, []InputEvent{{Type: InputMouseMove, X: 2, Y: 2, Button: "none"}}); err != nil {
		t.Fatalf("human input during its lease = %v", err)
	}
	if _, err := manager.ReleaseControl(ctx, "ses_test", lease.ControlToken); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.AgentClick(ctx, "ses_test", ClickOptions{X: 1, Y: 1}); err != nil {
		t.Fatalf("agent click after handback = %v", err)
	}
}

func TestExpiredLeaseAllowsAgentInput(t *testing.T) {
	manager, runtime, clock := newInteractionLeaseManager(t)
	ctx := context.Background()
	if _, err := manager.AcquireControl(ctx, "ses_test"); err != nil {
		t.Fatal(err)
	}
	clock.Advance(11 * time.Second)
	if _, err := manager.AgentType(ctx, "ses_test", TypeOptions{Text: "after timeout"}); err != nil {
		t.Fatalf("agent type after lease timeout = %v", err)
	}
	if _, types, _, _ := runtime.interactionCounts(); types != 1 {
		t.Fatalf("types after timeout = %d", types)
	}
}

func TestAgentInputLeaseCheckAndDispatchAreAtomic(t *testing.T) {
	manager, runtime, _ := newInteractionLeaseManager(t)
	ctx := context.Background()
	runtime.clickEntered = make(chan struct{})
	runtime.clickRelease = make(chan struct{})
	clickDone := make(chan error, 1)
	go func() {
		_, err := manager.AgentClick(ctx, "ses_test", ClickOptions{X: 1, Y: 1})
		clickDone <- err
	}()
	select {
	case <-runtime.clickEntered:
	case <-time.After(time.Second):
		t.Fatal("agent click did not enter runtime")
	}

	acquireDone := make(chan error, 1)
	go func() {
		_, err := manager.AcquireControl(ctx, "ses_test")
		acquireDone <- err
	}()
	select {
	case err := <-acquireDone:
		t.Fatalf("human takeover interleaved with agent dispatch: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(runtime.clickRelease)
	if err := <-clickDone; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-acquireDone:
		if err != nil {
			t.Fatalf("human takeover after completed agent dispatch = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("human takeover did not proceed after agent dispatch")
	}
	if _, err := manager.AgentType(ctx, "ses_test", TypeOptions{Text: "must not run"}); !domain.IsCode(err, domain.CodeLease) {
		t.Fatalf("agent input after atomic takeover = %v", err)
	}
}

func TestUnsupportedInteractionRuntimeReturnsStructuredError(t *testing.T) {
	runtime := &leaseTestRuntime{ready: true}
	manager := NewManagerWithFactory(Options{BaseDir: t.TempDir(), IdleTimeout: time.Hour, JanitorInterval: time.Hour}, func(context.Context, string, SessionOptions) (Runtime, error) {
		return runtime, nil
	})
	t.Cleanup(manager.Close)
	startLeaseTestBrowser(t, manager)
	if _, err := manager.AgentClick(context.Background(), "ses_test", ClickOptions{X: 1, Y: 1}); !domain.IsCode(err, domain.CodeToolError) {
		t.Fatalf("unsupported runtime error = %v", err)
	}
}
