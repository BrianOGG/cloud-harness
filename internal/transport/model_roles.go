package transport

import (
	"net/http"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

func (s *Server) modelRoles(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		settings, err := config.LoadModelRoleSettings()
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, settings)
		return
	}
	var input config.ModelRoleSettings
	if err := decode(r, &input); err != nil {
		writeErr(w, err)
		return
	}
	settings, err := config.SaveModelRoleSettings(input, s.resolveModelRoleModel)
	if err != nil {
		writeErr(w, err)
		return
	}
	if s.Manager != nil {
		base, _ := s.Manager.ModelRoutingSnapshot()
		routing, err := settings.Apply(base)
		if err != nil {
			writeErr(w, err)
			return
		}
		s.Manager.SetModelRouting(routing)
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) resolveModelRoleModel(id string) (config.ModelRoleModel, bool) {
	option, ok := s.modelOption(id)
	if !ok {
		return config.ModelRoleModel{}, false
	}
	return config.ModelRoleModel{
		Model:         option.Model,
		FallbackModel: option.FallbackModel,
		ProviderID:    option.ProviderID,
	}, true
}
