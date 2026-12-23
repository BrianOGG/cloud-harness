package browser

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

type leaseTestRuntime struct {
	mu          sync.Mutex
	navigations []string
	inputs      [][]InputEvent
	viewports   [][2]int
	ready       bool
	closed      int
}

func (r *leaseTestRuntime) Navigate(_ context.Context, url string) (Page, error) {
	r.mu.Lock()
	r.navigations = append(r.navigations, url)
	r.mu.Unlock()
	return Page{URL: url, Title: "fixture", OK: true}, nil
}

func (r *leaseTestRuntime) Screenshot(context.Context, bool) (Screenshot, error) {
	return Screenshot{OK: true}, nil
}

func (r *leaseTestRuntime) SubscribeFrames(context.Context) (<-chan Frame, error) {
	ch := make(chan Frame)
	close(ch)
	return ch, nil
}

func (r *leaseTestRuntime) DispatchInput(_ context.Context, events []InputEvent) error {
	r.mu.Lock()
	r.inputs = append(r.inputs, append([]InputEvent(nil), events...))
	r.mu.Unlock()
	return nil
}

func (r *leaseTestRuntime) SetViewport(_ context.Context, width, height int) error {
	r.mu.Lock()
	r.viewports = append(r.viewports, [2]int{width, height})
	r.mu.Unlock()
	return nil
}

func (r *leaseTestRuntime) Status(ctx context.Context) (Status, error) {
	if err := ctx.Err(); err != nil {
		return Status{}, err
	}
	return Status{Ready: r.ready, URL: "https://example.com/", Title: "fixture"}, nil
}

func (r *leaseTestRuntime) Close(context.Context) error {
	r.mu.Lock()
	r.closed++
	r.mu.Unlock()
	return nil
}

func (r *leaseTestRuntime) closeCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

func (r *leaseTestRuntime) counts() (int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.navigations), len(r.inputs)
}

type leaseTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *leaseTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *leaseTestClock) Advance(delta time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(delta)
	c.mu.Unlock()
}

func newLeaseTestManager(t *testing.T) (*Manager, *leaseTestRuntime, *leaseTestClock) {
	t.Helper()
	runtime := &leaseTestRuntime{ready: true}
	clock := &leaseTestClock{now: time.Now()}
	manager := NewManagerWithFactory(Options{
		BaseDir: t.TempDir(), IdleTimeout: time.Hour, JanitorInterval: time.Hour,
		ControlLeaseTTL: 10 * time.Second, Now: clock.Now,
	}, func(context.Context, string, SessionOptions) (Runtime, error) { return runtime, nil })
	t.Cleanup(manager.Close)
	return manager, runtime, clock
}

func startLeaseTestBrowser(t *testing.T, manager *Manager) {
	t.Helper()
	if _, err := manager.Navigate(context.Background(), "ses_test", "https://example.com/"); err != nil {
		t.Fatal(err)
	}
}

func TestControlAcquireRequiresLiveReadyBrowser(t *testing.T) {
	manager, _, _ := newLeaseTestManager(t)
	if _, err := manager.AcquireControl(context.Background(), "ses_test"); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("acquire before start = %v", err)
	}
}

func TestControlLeaseRaceHasOneWinnerAndPausesAgentNavigation(t *testing.T) {
	manager, runtime, _ := newLeaseTestManager(t)
	startLeaseTestBrowser(t, manager)
	ctx := context.Background()
	const contenders = 32
	type result struct {
		state ControlState
		err   error
	}
	results := make(chan result, contenders)
	var wg sync.WaitGroup
	for range contenders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			state, err := manager.AcquireControl(ctx, "ses_test")
			results <- result{state, err}
		}()
	}
	wg.Wait()
	close(results)
	var winner ControlState
	wins, conflicts := 0, 0
	for result := range results {
		if result.err == nil {
			wins++
			winner = result.state
			continue
		}
		if domain.IsCode(result.err, domain.CodeLease) {
			conflicts++
		}
	}
	if wins != 1 || conflicts != contenders-1 {
		t.Fatalf("acquire wins=%d conflicts=%d, want 1 and %d", wins, conflicts, contenders-1)
	}
	if winner.Owner != ControlOwnerUser || winner.ControlToken == "" || winner.ExpiresAt == nil {
		t.Fatalf("winner state = %+v", winner)
	}

	before, _ := runtime.counts()
	if _, err := manager.Navigate(ctx, "ses_test", "https://agent.example/"); !domain.IsCode(err, domain.CodeLease) {
		t.Fatalf("agent navigate during user control = %v", err)
	} else if err.Error() != "lease_conflict: 你正在控制，Agent 暂停操作" {
		t.Fatalf("agent pause error = %q", err.Error())
	}
	if navigations, _ := runtime.counts(); navigations != before {
		t.Fatalf("agent navigation ran while user held the lease")
	}
	if _, err := manager.NavigateUser(ctx, "ses_test", "https://user.example/", winner.ControlToken); err != nil {
		t.Fatalf("user navigation with lease: %v", err)
	}
	if _, err := manager.ReleaseControl(ctx, "ses_test", winner.ControlToken); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Navigate(ctx, "ses_test", "https://agent.example/"); err != nil {
		t.Fatalf("agent navigate after handback: %v", err)
	}
}

func TestControlHeartbeatTimeoutReleasesLease(t *testing.T) {
	manager, _, clock := newLeaseTestManager(t)
	startLeaseTestBrowser(t, manager)
	ctx := context.Background()
	lease, err := manager.AcquireControl(ctx, "ses_test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.HeartbeatControl(ctx, "ses_test", lease.ControlToken); err != nil {
		t.Fatal(err)
	}
	clock.Advance(11 * time.Second)
	status, err := manager.Status(ctx, "ses_test")
	if err != nil {
		t.Fatal(err)
	}
	if status.Control.Owner != ControlOwnerAgent {
		t.Fatalf("control after heartbeat timeout = %+v", status.Control)
	}
	if _, err := manager.Navigate(ctx, "ses_test", "https://agent.example/"); err != nil {
		t.Fatalf("agent remained paused after lease timeout: %v", err)
	}
}

func TestControlInputRequiresValidTokenAndInvalidTokenFailsClosed(t *testing.T) {
	manager, runtime, _ := newLeaseTestManager(t)
	startLeaseTestBrowser(t, manager)
	ctx := context.Background()
	lease, err := manager.AcquireControl(ctx, "ses_test")
	if err != nil {
		t.Fatal(err)
	}
	event := InputEvent{Type: InputMouseMove, X: 20, Y: 30, Button: "none"}
	if err := manager.DispatchUserInput(ctx, "ses_test", "stale-token", []InputEvent{event}); !domain.IsCode(err, domain.CodeLease) {
		t.Fatalf("stale-token input = %v", err)
	}
	status, err := manager.Status(ctx, "ses_test")
	if err != nil {
		t.Fatal(err)
	}
	if status.Control.Owner != ControlOwnerAgent {
		t.Fatalf("stale token did not fail closed: %+v", status.Control)
	}
	if _, inputs := runtime.counts(); inputs != 0 {
		t.Fatal("input with a stale token reached the runtime")
	}

	lease, err = manager.AcquireControl(ctx, "ses_test")
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.DispatchUserInput(ctx, "ses_test", lease.ControlToken, []InputEvent{event}); err != nil {
		t.Fatal(err)
	}
	if _, inputs := runtime.counts(); inputs != 1 {
		t.Fatalf("runtime inputs = %d, want 1", inputs)
	}
}

func TestSetViewportDoesNotStartBrowserAndAppliesToLiveRuntime(t *testing.T) {
	manager, runtime, _ := newLeaseTestManager(t)
	ctx := context.Background()
	if err := manager.SetViewport(ctx, "ses_test", 420, 640); err != nil {
		t.Fatal(err)
	}
	runtime.mu.Lock()
	before := len(runtime.viewports)
	runtime.mu.Unlock()
	if before != 0 {
		t.Fatal("inactive viewport resize reached the runtime")
	}
	startLeaseTestBrowser(t, manager)
	if err := manager.SetViewport(ctx, "ses_test", 420, 640); err != nil {
		t.Fatal(err)
	}
	runtime.mu.Lock()
	viewports := append([][2]int(nil), runtime.viewports...)
	runtime.mu.Unlock()
	if len(viewports) != 1 || viewports[0] != [2]int{420, 640} {
		t.Fatalf("runtime viewports = %#v", viewports)
	}
	if err := manager.SetViewport(ctx, "ses_test", 120, 640); err == nil {
		t.Fatal("accepted an undersized viewport")
	}
}

func TestCanceledViewportResizeDoesNotCloseLiveRuntime(t *testing.T) {
	manager, runtime, _ := newLeaseTestManager(t)
	startLeaseTestBrowser(t, manager)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = manager.SetViewport(ctx, "ses_test", 420, 640)
	if got := runtime.closeCount(); got != 0 {
		t.Fatalf("canceled resize closed the live browser %d times", got)
	}
}

func TestSubscribeFramesDoesNotStartBrowser(t *testing.T) {
	var starts atomic.Int32
	manager := NewManagerWithFactory(Options{BaseDir: t.TempDir(), IdleTimeout: time.Hour, JanitorInterval: time.Hour}, func(context.Context, string, SessionOptions) (Runtime, error) {
		starts.Add(1)
		return &leaseTestRuntime{ready: true}, nil
	})
	t.Cleanup(manager.Close)
	if _, err := manager.SubscribeFrames(context.Background(), "ses_test"); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("frames without a live browser = %v", err)
	}
	if got := starts.Load(); got != 0 {
		t.Fatalf("frame subscription started Chromium %d times", got)
	}
}

type blockedNavigationRuntime struct {
	leaseTestRuntime
	entered chan struct{}
	resume  chan struct{}
}

func (r *blockedNavigationRuntime) Navigate(ctx context.Context, url string) (Page, error) {
	close(r.entered)
	select {
	case <-r.resume:
		return r.leaseTestRuntime.Navigate(ctx, url)
	case <-ctx.Done():
		return Page{}, ctx.Err()
	}
}

func TestReapIdleDoesNotBlockAnUnrelatedSession(t *testing.T) {
	slow := &blockedNavigationRuntime{leaseTestRuntime: leaseTestRuntime{ready: true}, entered: make(chan struct{}), resume: make(chan struct{})}
	fast := &leaseTestRuntime{ready: true}
	manager := NewManagerWithFactory(Options{BaseDir: t.TempDir(), IdleTimeout: time.Hour, JanitorInterval: time.Hour},
		func(_ context.Context, id string, _ SessionOptions) (Runtime, error) {
			if id == "ses_slow" {
				return slow, nil
			}
			return fast, nil
		})
	defer manager.Close()
	defer close(slow.resume)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := manager.Navigate(ctx, "ses_fast", "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = manager.Navigate(ctx, "ses_slow", "https://example.com/") }()
	select {
	case <-slow.entered:
	case <-ctx.Done():
		t.Fatal("navigation did not start")
	}

	reaped := make(chan struct{})
	go func() { manager.reapIdle(time.Now()); close(reaped) }()
	select {
	case <-reaped:
	case <-ctx.Done():
		t.Fatal("reaper waited for in-flight navigation")
	}
	if got, err := manager.Status(ctx, "ses_fast"); err != nil || !got.Ready {
		t.Fatalf("unrelated session status = %+v, %v", got, err)
	}
}
