package transport

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

// Distinguish paired credentials (including revoked ones) from unrelated
// Authorization headers that older clients send to tokenless servers.
const deviceTokenPrefix = "chd_"

type deviceInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Scope string `json:"scope"`
}

type deviceRecord struct {
	deviceInfo
	Digest string `json:"sha256"`
}

type deviceState struct {
	ServiceID string         `json:"service_id"`
	Devices   []deviceRecord `json:"devices"`
}

type deviceStore struct {
	mu      sync.Mutex
	memory  deviceState
	active  map[*deviceRequest]struct{}
	polling bool
}

func deviceDigest(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func (state deviceState) find(token string) deviceRecord {
	if !strings.HasPrefix(token, deviceTokenPrefix) || len(token) != len(deviceTokenPrefix)+64 {
		return deviceRecord{}
	}
	digest := deviceDigest(token)
	for _, d := range state.Devices {
		if subtle.ConstantTimeCompare([]byte(digest), []byte(d.Digest)) == 1 {
			return d
		}
	}
	return deviceRecord{}
}

// readDevicesLocked reads a complete snapshot. Other processes publish updates
// by rename, so authenticating requests don't have to take the file lock.
func (s *Server) readDevicesLocked() (deviceState, error) {
	if s.StateDir == "" {
		return s.devices.memory, nil
	}
	path := filepath.Join(s.StateDir, "devices.json")
	info, err := os.Lstat(path)
	if err != nil {
		return deviceState{}, err
	}
	if !info.Mode().IsRegular() {
		return deviceState{}, errors.New("invalid device store")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return deviceState{}, err
	}
	var state deviceState
	if err := json.Unmarshal(raw, &state); err != nil || state.ServiceID == "" {
		return deviceState{}, errors.New("invalid device store")
	}
	return state, nil
}

func saveDeviceState(path string, state deviceState) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "devices.json.*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	err = json.NewEncoder(tmp).Encode(state)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// updateDevices serializes creation and revocation across listeners and
// processes. A nil edit initializes the service identity only if missing.
func (s *Server) updateDevices(edit func(*deviceState) error) (deviceState, error) {
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	path := filepath.Join(s.StateDir, "devices.json")
	if s.StateDir != "" {
		unlock, err := security.LockSettingsFile(path)
		if err != nil {
			return deviceState{}, err
		}
		defer unlock()
	}
	state, err := s.readDevicesLocked()
	if err != nil && !os.IsNotExist(err) {
		return deviceState{}, err
	}
	if state.ServiceID == "" {
		state.ServiceID = domain.NewID("svc_")
	} else if edit == nil {
		return state, nil
	}
	if edit != nil {
		if s.StateDir == "" {
			state.Devices = slices.Clone(state.Devices)
		}
		if err := edit(&state); err != nil {
			return deviceState{}, err
		}
	}
	if s.StateDir == "" {
		s.devices.memory = state
	} else if err := saveDeviceState(path, state); err != nil {
		return deviceState{}, err
	}
	s.devices.cancelRevoked(state)
	return state, nil
}

// ServiceID is stable across restarts. An unreadable store has no usable
// identity, and must never be silently replaced with a new one.
func (s *Server) ServiceID() string {
	state, err := s.updateDevices(nil)
	if err != nil {
		return ""
	}
	return state.ServiceID
}

// ValidApprovalToken checks the separate X-Approval-Token credential.
func (s *Server) ValidApprovalToken(token string) bool {
	s.devices.mu.Lock()
	defer s.devices.mu.Unlock()
	state, err := s.readDevicesLocked()
	return err == nil && state.find(token).Scope == "approve"
}

func (s *Server) manageDevices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.DeviceScope(r) != "owner" || !s.directLocal(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		writeErr(w, domain.E(domain.CodeAuthDenied, "请在本机管理设备令牌。"))
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		state, err := s.updateDevices(nil)
		if err != nil {
			writeErr(w, err)
			return
		}
		list := make([]deviceInfo, len(state.Devices))
		for i, d := range state.Devices {
			list[i] = d.deviceInfo
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		s.createDevice(w, r)
	case http.MethodDelete:
		_, err := s.updateDevices(func(state *deviceState) error {
			for i, d := range state.Devices {
				if d.ID == r.PathValue("id") {
					state.Devices = slices.Delete(state.Devices, i, i+1)
					return nil
				}
			}
			return domain.E(domain.CodeNotFound, "未找到设备。")
		})
		if err != nil {
			writeErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) createDevice(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	if err := decode(r, &input); err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "设备信息无效。"))
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || utf8.RuneCountInString(input.Name) > 128 || strings.ContainsFunc(input.Name, unicode.IsControl) {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "请填写 1 至 128 个字符的设备名称。"))
		return
	}
	switch input.Scope {
	case "client", "dispatch", "approve":
	default:
		writeErr(w, domain.E(domain.CodeInvalidArgument, "设备权限无效。"))
		return
	}
	info := deviceInfo{ID: domain.NewID("dev_"), Name: input.Name, Scope: input.Scope}
	var key [32]byte
	_, _ = rand.Read(key[:])
	token := deviceTokenPrefix + hex.EncodeToString(key[:])
	_, err := s.updateDevices(func(state *deviceState) error {
		state.Devices = append(state.Devices, deviceRecord{deviceInfo: info, Digest: deviceDigest(token)})
		return nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		deviceInfo
		Token string `json:"token"`
	}{info, token})
}
