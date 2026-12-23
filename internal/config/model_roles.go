package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

// ModelRoleBinding is the Web-facing selection for one model role. The
// resolved model/provider fields are persisted with the selection so CLI runs
// can use the same routing without reconstructing the Web model catalog.
type ModelRoleBinding struct {
	ModelID         string `json:"model_id"`
	FallbackModelID string `json:"fallback_model_id"`
	Model           string `json:"model,omitempty"`
	FallbackModel   string `json:"fallback_model,omitempty"`
	ProviderID      string `json:"provider_id,omitempty"`
}

// ModelRoleSettings is stored in the user configuration directory. Version is
// optimistic concurrency metadata for the Web settings API.
type ModelRoleSettings struct {
	Version  int              `json:"version"`
	Planner  ModelRoleBinding `json:"planner"`
	Executor ModelRoleBinding `json:"executor"`
	Fast     ModelRoleBinding `json:"fast"`
}

// ModelRoleModel is the resolved catalog entry for a selected model ID.
type ModelRoleModel struct {
	Model         string
	FallbackModel string
	ProviderID    string
}

// ModelRoleResolver resolves a Web model ID to the model and provider used by
// the runtime. Implementations must not perform inference.
type ModelRoleResolver func(id string) (ModelRoleModel, bool)

func modelRolePath() (string, error) {
	dir, err := security.ConfigDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "model-roles.json"), nil
}

// LoadModelRoleSettings reads Web-selected role bindings. A missing file means
// no Web overrides and keeps process/file/environment routing unchanged.
func LoadModelRoleSettings() (ModelRoleSettings, error) {
	path, err := modelRolePath()
	if err != nil {
		return ModelRoleSettings{}, err
	}
	return loadModelRoleSettings(path)
}

func loadModelRoleSettings(path string) (ModelRoleSettings, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ModelRoleSettings{}, nil
	}
	if err != nil {
		return ModelRoleSettings{}, fmt.Errorf("read model role settings: %w", err)
	}
	var settings ModelRoleSettings
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&settings); err != nil {
		return ModelRoleSettings{}, domain.E(domain.CodeInvalidArgument, "invalid model role settings: "+err.Error())
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return ModelRoleSettings{}, domain.E(domain.CodeInvalidArgument, "model role settings must contain a single JSON object")
	}
	if settings.Version < 0 {
		return ModelRoleSettings{}, domain.E(domain.CodeInvalidArgument, "model role settings version must not be negative")
	}
	for _, item := range []struct {
		role    ModelRole
		binding ModelRoleBinding
	}{{RolePlanner, settings.Planner}, {RoleExecutor, settings.Executor}, {RoleFast, settings.Fast}} {
		if err := validateStoredModelRoleBinding(item.role, item.binding); err != nil {
			return ModelRoleSettings{}, err
		}
	}
	return settings, nil
}

// SaveModelRoleSettings validates and atomically persists Web role bindings.
// The first save uses version 0; later saves must match the stored version.
func SaveModelRoleSettings(input ModelRoleSettings, resolve ModelRoleResolver) (ModelRoleSettings, error) {
	if resolve == nil {
		return ModelRoleSettings{}, domain.E(domain.CodeInvalidArgument, "model resolver is required")
	}
	path, err := modelRolePath()
	if err != nil {
		return ModelRoleSettings{}, err
	}
	unlock, err := security.LockSettingsFile(path)
	if err != nil {
		return ModelRoleSettings{}, err
	}
	defer unlock()
	current, err := loadModelRoleSettings(path)
	if err != nil {
		return ModelRoleSettings{}, err
	}
	if input.Version != current.Version {
		return ModelRoleSettings{}, domain.E(domain.CodeConflict, "model role settings changed; reload and try again")
	}
	for _, item := range []struct {
		role    ModelRole
		binding *ModelRoleBinding
	}{{RolePlanner, &input.Planner}, {RoleExecutor, &input.Executor}, {RoleFast, &input.Fast}} {
		if err := resolveModelRoleBinding(item.role, item.binding, resolve); err != nil {
			return ModelRoleSettings{}, err
		}
	}
	input.Version = current.Version + 1
	if err := writeModelRoleSettings(path, input); err != nil {
		return ModelRoleSettings{}, err
	}
	return input, nil
}

func resolveModelRoleBinding(role ModelRole, binding *ModelRoleBinding, resolve ModelRoleResolver) error {
	binding.ModelID = strings.TrimSpace(binding.ModelID)
	binding.FallbackModelID = strings.TrimSpace(binding.FallbackModelID)
	if binding.ModelID == "" {
		if binding.FallbackModelID != "" {
			return domain.E(domain.CodeInvalidArgument, fmt.Sprintf("model_roles.%s fallback requires a primary model", role))
		}
		*binding = ModelRoleBinding{}
		return nil
	}
	primary, ok := resolve(binding.ModelID)
	if !ok || primary.Model == "" {
		return domain.E(domain.CodeInvalidArgument, fmt.Sprintf("model_roles.%s refers to unknown model %q", role, binding.ModelID))
	}
	binding.Model = primary.Model
	binding.ProviderID = primary.ProviderID
	binding.FallbackModel = ""
	if binding.FallbackModelID != "" {
		if binding.FallbackModelID == binding.ModelID {
			return domain.E(domain.CodeInvalidArgument, fmt.Sprintf("model_roles.%s fallback must differ from the primary model", role))
		}
		fallback, ok := resolve(binding.FallbackModelID)
		if !ok || fallback.Model == "" {
			return domain.E(domain.CodeInvalidArgument, fmt.Sprintf("model_roles.%s refers to unknown fallback model %q", role, binding.FallbackModelID))
		}
		if fallback.ProviderID != primary.ProviderID {
			return domain.E(domain.CodeInvalidArgument, fmt.Sprintf("model_roles.%s fallback must use the same provider as the primary model", role))
		}
		binding.FallbackModel = fallback.FallbackModel
		if binding.FallbackModel == "" {
			binding.FallbackModel = fallback.Model
		}
	}
	return nil
}

func validateStoredModelRoleBinding(role ModelRole, binding ModelRoleBinding) error {
	if binding.ModelID == "" {
		if binding.FallbackModelID != "" || binding.Model != "" || binding.FallbackModel != "" || binding.ProviderID != "" {
			return domain.E(domain.CodeInvalidArgument, fmt.Sprintf("model_roles.%s has fallback data without a primary model", role))
		}
		return nil
	}
	if binding.Model == "" {
		return domain.E(domain.CodeInvalidArgument, fmt.Sprintf("model_roles.%s is missing its resolved model", role))
	}
	if binding.FallbackModelID != "" && binding.FallbackModel == "" {
		return domain.E(domain.CodeInvalidArgument, fmt.Sprintf("model_roles.%s is missing its resolved fallback model", role))
	}
	return nil
}

// Apply returns a copy of base with Web-selected roles applied. Existing
// process/file/environment roles remain in place for unbound roles.
func (s ModelRoleSettings) Apply(base ModelRouting) (ModelRouting, error) {
	if base.webBase != nil {
		base = *base.webBase
	}
	base.ModelProfiles = maps.Clone(base.ModelProfiles)
	out := base
	out.webBase = &base
	out.ModelProfiles = make(map[string]ModelProfile, len(base.ModelProfiles)+3)
	maps.Copy(out.ModelProfiles, base.ModelProfiles)
	for _, item := range []struct {
		role    ModelRole
		binding ModelRoleBinding
	}{{RolePlanner, s.Planner}, {RoleExecutor, s.Executor}, {RoleFast, s.Fast}} {
		if item.binding.ModelID == "" {
			continue
		}
		if err := validateStoredModelRoleBinding(item.role, item.binding); err != nil {
			return ModelRouting{}, err
		}
		stem := "web-" + string(item.role)
		name := stem
		for suffix := 2; ; suffix++ {
			if _, exists := out.ModelProfiles[name]; !exists {
				break
			}
			name = fmt.Sprintf("%s-%d", stem, suffix)
		}
		out.ModelProfiles[name] = ModelProfile{
			Model:         item.binding.Model,
			FallbackModel: item.binding.FallbackModel,
			ProviderID:    item.binding.ProviderID,
		}
		switch item.role {
		case RolePlanner:
			out.ModelRoles.Planner = name
		case RoleExecutor:
			out.ModelRoles.Executor = name
		case RoleFast:
			out.ModelRoles.Fast = name
		}
	}
	if err := out.validate(); err != nil {
		return ModelRouting{}, err
	}
	return out, nil
}

func writeModelRoleSettings(path string, settings ModelRoleSettings) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create model role settings directory: %w", err)
	}
	raw, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("encode model role settings: %w", err)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".model-roles-*")
	if err != nil {
		return fmt.Errorf("create model role settings: %w", err)
	}
	name := f.Name()
	defer func() { _ = os.Remove(name) }()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("secure model role settings: %w", err)
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		return fmt.Errorf("write model role settings: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync model role settings: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close model role settings: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("replace model role settings: %w", err)
	}
	return nil
}
