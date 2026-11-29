package tools

import (
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

func TestDesktopOAuthCanOnlyChangeLoopbackPort(t *testing.T) {
	const active = "127.0.0.1:52000"
	for _, registered := range []string{
		"http://localhost:51000" + config.MCPOAuthCallbackPath,
		"http://127.0.0.2:51000" + config.MCPOAuthCallbackPath,
		"https://example.invalid" + config.MCPOAuthCallbackPath,
		"https://127.0.0.1:51000" + config.MCPOAuthCallbackPath,
		"http://127.0.0.1:51000/other/callback",
		"http://127.0.0.1:51000" + config.MCPOAuthCallbackPath + "?extra=1",
	} {
		if _, _, err := oauthRedirectURI(registered, active, "http", active); err == nil {
			t.Errorf("accepted a difference beyond the loopback port: %s", registered)
		}
	}
}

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
