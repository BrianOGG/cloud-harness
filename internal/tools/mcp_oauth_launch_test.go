package tools

import (
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestOAuthLaunchExpiryAndConcurrentUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const host = "localhost:12345"
		srv := &mcpServer{}
		set := &MCPSet{servers: []*mcpServer{srv}}
		expired := srv.issueLaunch("location", "state", "http", host)
		time.Sleep(time.Minute)
		if _, _, ok := set.ConsumeOAuthLaunch(expired, host, "http"); ok {
			t.Fatal("expired launch ticket was accepted")
		}

		valid := srv.issueLaunch("location", "state", "http", host)
		var wg sync.WaitGroup
		var successes atomic.Int32
		for range 16 {
			wg.Go(func() {
				location, state, ok := set.ConsumeOAuthLaunch(valid, host, "http")
				if ok && location == "location" && state == "state" {
					successes.Add(1)
				}
			})
		}
		wg.Wait()
		if successes.Load() != 1 {
			t.Fatalf("concurrent launch succeeded %d times", successes.Load())
		}
	})
}
