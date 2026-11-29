package transport

import (
	"net/http"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

func (s *Server) mcpContext(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var selected *tools.MCPSelection
	if r.Method == http.MethodPost {
		selected = &tools.MCPSelection{}
		if err := decode(r, selected); err != nil {
			writeErr(w, err)
			return
		}
		if selected.ID == "" {
			writeErr(w, domain.E(domain.CodeInvalidArgument, "请选择资源或模板"))
			return
		}
	}
	items, input, err := s.MCP.ContextItems(r.Context(), r.PathValue("name"), r.PathValue("kind"), selected)
	if err != nil {
		writeErr(w, err)
		return
	}
	if selected != nil {
		writeJSON(w, 200, input)
		return
	}
	writeJSON(w, 200, items)
}
