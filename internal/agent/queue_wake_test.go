package agent

import (
	"context"
	"testing"
	"time"
)

func TestQueuesWakeOnRootManagerWithoutWaitingForFallback(t *testing.T) {
	old := queueFallback
	queueFallback = time.Hour
	t.Cleanup(func() { queueFallback = old })

	root := &Manager{}
	scoped := &Manager{cancelOwner: root}
	woken := func(w *queueWake) bool {
		select {
		case <-w.wait():
			return true
		default:
			return false
		}
	}
	if woken(&root.followUpWake) || woken(&root.goalWake) {
		t.Fatal("woken before any change")
	}
	// A finished execution in a scoped manager and repeated wakes coalesce.
	scoped.trackCancel("run_a", func() {})
	scoped.untrackCancel("run_a")
	scoped.WakeQueues()
	if !woken(&root.followUpWake) || !woken(&root.goalWake) {
		t.Fatal("root queues were not woken")
	}
	if woken(&root.followUpWake) || woken(&root.goalWake) || woken(&scoped.goalWake) {
		t.Fatal("wakes did not coalesce on the root")
	}

	// The goal loop reconciles again on a wake, long before the fallback.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { root.RunGoalQueue(ctx, nil); close(done) }()
	root.WakeQueues()
	deadline := time.After(5 * time.Second)
	for len(root.goalWake.wait()) > 0 {
		select {
		case <-deadline:
			t.Fatal("goal queue did not consume the wake")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	<-done
}
