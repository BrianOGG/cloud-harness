package transport

import (
	"net/http"
	"strconv"
)

// toolImage serves one persisted tool image artifact. The route is inside the
// ordinary /v1 guard, so bearer, Host, and Origin checks are identical to the
// other run APIs; the artifact reference itself is not a capability.
func (s *Server) toolImage(w http.ResponseWriter, r *http.Request) {
	artifact, data, err := s.Manager.Store.ReadToolImage(r.Context(), r.PathValue("id"), r.PathValue("image"))
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", artifact.MediaType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
