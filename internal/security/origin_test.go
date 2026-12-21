package security

import "testing"

func TestBrowserPortRange(t *testing.T) {
	for _, port := range []string{"0", "65536", "99999"} {
		if _, _, err := NormalizeHTTPURL("http://localhost:" + port); err == nil {
			t.Errorf("accepted invalid port %s", port)
		}
	}
	for _, port := range []string{"1", "65535"} {
		if _, _, err := NormalizeHTTPURL("http://[::1]:" + port); err != nil {
			t.Errorf("port %s: %v", port, err)
		}
	}
}

func TestNormalizeHTTPURLAndLoopback(t *testing.T) {
	for _, bad := range []string{"", "example.com", "javascript:alert(1)", "file:///etc/passwd", "about:blank", "http://user@example.com", "http://user:pass@example.com", "http://exa mple.com", "http://"} {
		if _, _, err := NormalizeHTTPURL(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	url, origin, err := NormalizeHTTPURL("HTTPS://EXAMPLE.COM:443/a/../x?q=1")
	if err != nil || url != "https://example.com/a/../x?q=1" || origin != "https://example.com" {
		t.Fatalf("normalize = %q %q %v", url, origin, err)
	}
	for _, loopback := range []string{"http://localhost", "http://localhost:3000", "http://127.0.0.1", "http://[::1]:8080"} {
		_, origin, err := NormalizeHTTPURL(loopback)
		if err != nil || !IsLoopbackOrigin(origin) {
			t.Errorf("%s not literal loopback: origin=%q err=%v", loopback, origin, err)
		}
	}
	for _, hostile := range []string{"http://localhost.attacker.test", "http://localhost.", "http://2130706433", "http://[::ffff:127.0.0.1]"} {
		_, origin, err := NormalizeHTTPURL(hostile)
		if err == nil && IsLoopbackOrigin(origin) {
			t.Errorf("%s falsely loopback", hostile)
		}
	}
}

func TestOriginGlobMatchesDNSLabels(t *testing.T) {
	for _, tc := range []struct {
		glob, origin string
		want         bool
	}{
		{"https://**.example.com", "https://app.example.com", true},
		{"https://**.example.com", "https://deep.app.example.com", true},
		{"https://**.example.com", "https://example.com", true},
		{"https://*.example.com", "https://app.example.com", true},
		{"https://*.example.com", "https://deep.app.example.com", false},
		{"https://example.com", "https://example.com", true},
		{"http://example.com", "https://example.com", false},
		{"https://**.example.com", "https://badexample.com", false},
	} {
		if got := MatchOriginGlob(tc.glob, tc.origin); got != tc.want {
			t.Errorf("%q vs %q = %v want %v", tc.glob, tc.origin, got, tc.want)
		}
	}
}

func TestBrowserApprovalModes(t *testing.T) {
	p := &Policy{Workspace: t.TempDir()}
	for _, tool := range []string{"browser_navigate", "browser_screenshot", "browser_click", "browser_type", "browser_scroll", "browser_read_dom"} {
		for _, tc := range []struct {
			mode, origin string
			want         Effect
		}{
			{"ask", "http://localhost:3000", EffectAsk},
			{"safe", "http://localhost:3000", EffectAsk},
			{"workspace-write", "http://localhost:3000", EffectAllow},
			{"workspace-write", "http://localhost.attacker.test", EffectAsk},
			{"workspace-write", "https://example.com", EffectAsk},
			{"full-auto", "https://example.com", EffectAllow},
		} {
			req := PolicyRequest{Tool: tool, Origin: tc.origin}
			if got := ApplyApprovalMode(tc.mode, p, req, PolicyDecision{Effect: EffectAsk}); got.Effect != tc.want {
				t.Errorf("%s %s %s=%s want %s", tool, tc.mode, tc.origin, got.Effect, tc.want)
			}
		}
	}
}
