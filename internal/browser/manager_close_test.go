package browser

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type closeTestRuntime struct {
	*leaseTestRuntime
	closes atomic.Int32
}

func (r *closeTestRuntime) Close(ctx context.Context) error {
	r.closes.Add(1)
	return r.leaseTestRuntime.Close(ctx)
}

func TestManagerCloseClosesEveryRuntimeExactlyOnce(t *testing.T) {
	var runtimes []*closeTestRuntime
	manager := NewManagerWithFactory(Options{BaseDir: t.TempDir(), IdleTimeout: time.Hour, JanitorInterval: time.Hour}, func(context.Context, string, SessionOptions) (Runtime, error) {
		rt := &closeTestRuntime{leaseTestRuntime: &leaseTestRuntime{ready: true}}
		runtimes = append(runtimes, rt)
		return rt, nil
	})
	for _, sessionID := range []string{"ses_one", "ses_two"} {
		if _, err := manager.Navigate(t.Context(), sessionID, "https://example.com/"); err != nil {
			t.Fatal(err)
		}
	}
	manager.Close()
	manager.Close()
	for i, rt := range runtimes {
		if got := rt.closes.Load(); got != 1 {
			t.Fatalf("runtime %d closes=%d; want 1", i, got)
		}
	}
	if _, err := manager.Navigate(t.Context(), "ses_after_close", "https://example.com/"); err == nil {
		t.Fatal("navigate after Close succeeded")
	}
}

func TestManagerCloseWaitsForStartingRuntimeAndClosesIt(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	rt := &closeTestRuntime{leaseTestRuntime: &leaseTestRuntime{ready: true}}
	manager := NewManagerWithFactory(Options{BaseDir: t.TempDir(), IdleTimeout: time.Hour, JanitorInterval: time.Hour}, func(ctx context.Context, _ string, _ SessionOptions) (Runtime, error) {
		close(entered)
		select {
		case <-release:
			return rt, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	defer manager.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	navigateDone := make(chan error, 1)
	go func() {
		_, err := manager.Navigate(ctx, "ses_starting", "https://example.com/")
		navigateDone <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("browser factory did not start")
	}

	closeDone := make(chan struct{})
	go func() {
		manager.Close()
		close(closeDone)
	}()
	select {
	case <-manager.stop:
	case <-ctx.Done():
		t.Fatal("manager Close did not begin")
	}
	close(release)

	select {
	case err := <-navigateDone:
		if err == nil {
			t.Fatal("navigate succeeded after supervisor close")
		}
	case <-ctx.Done():
		t.Fatal("navigate did not unwind after supervisor close")
	}
	select {
	case <-closeDone:
	case <-ctx.Done():
		t.Fatal("manager Close returned before startup cleanup")
	}
	if got := rt.closes.Load(); got != 1 {
		t.Fatalf("runtime closes=%d; want 1", got)
	}
}
