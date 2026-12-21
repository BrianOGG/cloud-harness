package transport

import (
	"context"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

type deviceContextKey struct{}

func withDevice(r *http.Request, info deviceInfo) *http.Request {
	ctx := context.WithValue(r.Context(), deviceContextKey{}, info)
	if info.Scope != "owner" {
		// Even a direct connection to the primary listener can carry a
		// paired credential. Keep existing local settings checks in force.
		ctx = context.WithValue(ctx, remoteRequestKey{}, true)
	}
	return r.WithContext(ctx)
}

// DeviceScope returns owner, client, dispatch, or "" for a public request.
func (s *Server) DeviceScope(r *http.Request) string {
	info, _ := r.Context().Value(deviceContextKey{}).(deviceInfo)
	return info.Scope
}

// DeviceID is empty for legacy credentials and unauthenticated requests.
func (s *Server) DeviceID(r *http.Request) string {
	info, _ := r.Context().Value(deviceContextKey{}).(deviceInfo)
	return info.ID
}

type deviceRequest struct {
	record deviceRecord
	cancel context.CancelFunc
}

// Called under mu, after publishing a change or refreshing the snapshot.
func (store *deviceStore) cancelRevoked(state deviceState) {
	for req := range store.active {
		if !slices.Contains(state.Devices, req.record) {
			req.cancel()
			delete(store.active, req)
		}
	}
}

// In-process revocations cancel immediately. While a device is connected,
// also notice revocations by another process sharing this state directory.
func (s *Server) pollDevices() {
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	if len(s.devices.active) > 0 {
		state, _ := s.readDevicesLocked() // Fail closed on an unreadable store.
		s.devices.cancelRevoked(state)
	}
	s.devices.polling = len(s.devices.active) > 0
	if s.devices.polling {
		time.AfterFunc(s.pollInterval(), s.pollDevices)
	}
}

func (s *Server) authorizeDevice(r *http.Request) (*http.Request, func()) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(token, deviceTokenPrefix) || len(r.Header.Values("Authorization")) != 1 {
		return nil, nil
	}
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	state, err := s.readDevicesLocked()
	if err != nil {
		return nil, nil
	}
	d := state.find(token)
	if d.ID == "" || (d.Scope != "client" && d.Scope != "dispatch") {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(r.Context())
	req := &deviceRequest{record: d, cancel: cancel}
	if s.devices.active == nil {
		s.devices.active = make(map[*deviceRequest]struct{})
	}
	s.devices.active[req] = struct{}{}
	if s.StateDir != "" && !s.devices.polling {
		s.devices.polling = true
		time.AfterFunc(s.pollInterval(), s.pollDevices)
	}
	return withDevice(r.WithContext(ctx), d.deviceInfo), func() {
		cancel()
		s.devices.mu.Lock()
		delete(s.devices.active, req)
		s.devices.mu.Unlock()
	}
}

func dispatchAllowed(r *http.Request) bool {
	p := r.URL.Path
	// Authorize only canonical paths, before ServeMux can redirect or
	// interpret an escaped separator differently from the scope check.
	if p != r.URL.EscapedPath() || path.Clean(p) != strings.TrimSuffix(p, "/") {
		return false
	}
	return strings.HasPrefix(p, "/v1/delegations/") || (p == "/v1/bot" && r.Method == http.MethodGet)
}

func (s *Server) serveDevice(api http.Handler, w http.ResponseWriter, r *http.Request) bool {
	request, release := s.authorizeDevice(r)
	if request == nil {
		return false
	}
	defer release()
	if s.DeviceScope(request) == "dispatch" && !dispatchAllowed(request) {
		writeErr(w, domain.E(domain.CodeAuthDenied, "此令牌仅可用于任务委派。"))
		return true
	}
	s.serveAPI(api, w, request)
	return true
}
