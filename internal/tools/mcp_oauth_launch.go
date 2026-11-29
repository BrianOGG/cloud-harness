package tools

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net/netip"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

// A server has at most one pending PKCE transaction and one browser handoff.
type oauthLaunch struct {
	ticket, location, state, scheme, host string
	expires                               time.Time
}

func (s *MCPSet) BeginDesktopOAuth(ctx context.Context, name, host, scheme, desktopAddr string) (string, error) {
	if scheme != "http" && scheme != "https" {
		return "", errors.New("invalid desktop callback scheme")
	}
	ticket, _, _, err := s.beginOAuth(ctx, name, host, scheme, desktopAddr)
	return ticket, err
}

func oauthRedirectURI(registered, host, desktopScheme, desktopAddr string) (uri string, secure bool, err error) {
	mismatch := errors.New("open Settings at the configured OAuth callback origin")
	u, err := config.ParseMCPEndpoint(registered)
	if err != nil || (desktopScheme != "" && (u.Scheme != desktopScheme || u.EscapedPath() != config.MCPOAuthCallbackPath)) {
		return "", false, mismatch
	}
	if desktopAddr != "" {
		// RFC 8252 permits only the port of the registered loopback IP redirect
		// to vary. Take that port from the helper listener, never from Host.
		addr, err := netip.ParseAddrPort(desktopAddr)
		if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 || desktopScheme != "http" ||
			host != desktopAddr || u.Hostname() != addr.Addr().String() {
			return "", false, mismatch
		}
		u.Host = desktopAddr
		return u.String(), false, nil
	}
	if !strings.EqualFold(u.Host, host) {
		return "", false, mismatch
	}
	return registered, u.Scheme == "https", nil
}

func (srv *mcpServer) issueLaunch(location, state, scheme, host string) string {
	ticket := rand.Text()
	srv.launch.Store(&oauthLaunch{
		ticket: ticket, location: location, state: state,
		scheme: scheme, host: host, expires: time.Now().Add(time.Minute),
	})
	return ticket
}

// ConsumeOAuthLaunch also runs for unauthenticated browser GETs. Looking up
// an unknown ticket must not wait for upstream discovery or token exchanges.
func (s *MCPSet) ConsumeOAuthLaunch(ticket, host, scheme string) (location, state string, ok bool) {
	if s == nil || ticket == "" {
		return "", "", false
	}
	for _, srv := range s.snapshot() {
		p := srv.launch.Load()
		if p == nil || subtle.ConstantTimeCompare([]byte(ticket), []byte(p.ticket)) != 1 ||
			scheme != p.scheme || !strings.EqualFold(host, p.host) {
			continue
		}
		if srv.launch.CompareAndSwap(p, nil) && time.Now().Before(p.expires) {
			return p.location, p.state, true
		}
	}
	return "", "", false
}
