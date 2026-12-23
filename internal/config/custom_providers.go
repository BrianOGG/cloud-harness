package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/modelconfig"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

// CustomProvider is the input and private on-disk record. Only CustomProviderInfo may be returned by the API.
type CustomProvider struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	APIKey  string `json:"api_key,omitempty"`
	// KeyStorage is "keychain" when the file holds no key and the macOS
	// Keychain does. It is decided by the store, never by API input.
	KeyStorage       string              `json:"key_storage,omitempty"`
	Protocol         string              `json:"protocol"`
	ProtocolSource   string              `json:"protocol_source"`
	Models           []string            `json:"models"`
	Catalog          []modelconfig.Model `json:"catalog"`
	CatalogFetchedAt *time.Time          `json:"catalog_fetched_at,omitempty"`
}

type CustomProviderInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	HasAPIKey bool   `json:"has_api_key"`
	// KeyStorage is "keychain" or "file"; KeychainAvailable offers the move.
	KeyStorage        string              `json:"key_storage,omitempty"`
	KeychainAvailable bool                `json:"keychain_available,omitempty"`
	Protocol          string              `json:"protocol"`
	ProtocolSource    string              `json:"protocol_source"`
	Models            []string            `json:"models"`
	Catalog           []modelconfig.Model `json:"catalog"`
	CatalogFetchedAt  *time.Time          `json:"catalog_fetched_at,omitempty"`
}

// SavedKeyForBase permits path changes on a provider, but keeps its stored
// credential bound to the original scheme, host and effective port.
func (p CustomProvider) SavedKeyForBase(base string) (string, error) {
	if p.APIKey == "" {
		return "", nil
	}
	original, target := providerOrigin(p.BaseURL), providerOrigin(base)
	if original == "" || original != target {
		return "", domain.E(domain.CodeInvalidArgument, "服务来源已更改，请为新地址输入 API key")
	}
	return p.APIKey, nil
}

func providerOrigin(base string) string {
	valid, err := modelconfig.NormalizeBaseURL(base)
	if err != nil {
		return ""
	}
	u, _ := url.Parse(valid)
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.String()
	} else {
		// DNS is case insensitive for ASCII labels. Avoid folding distinct
		// Unicode names together when deciding whether to reuse a credential.
		host = strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' {
				return r + ('a' - 'A')
			}
			return r
		}, host)
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return ""
		}
		port = strconv.FormatUint(n, 10)
	} else if u.Scheme == "https" {
		port = "443"
	} else {
		port = "80"
	}
	return u.Scheme + "://" + net.JoinHostPort(host, port)
}

type customProviderFile struct {
	Providers []CustomProvider `json:"providers"`
}
type CustomProviderStore struct {
	Directory string
	// Keys resolves keychain-stored keys; nil keeps every key in the file.
	Keys KeyStore
	// NewKeys sends newly entered keys to Keys instead of the file.
	NewKeys bool
}

var providerIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func NewCustomProviderStore() (CustomProviderStore, error) {
	dir, err := security.ConfigDirectory()
	return CustomProviderStore{Directory: dir, Keys: systemKeyStore(), NewKeys: NewKeysInKeychain}, err
}

func (s CustomProviderStore) path() string {
	return filepath.Join(s.Directory, "compatible-providers.json")
}

func (s CustomProviderStore) load() (customProviderFile, error) {
	var data customProviderFile
	raw, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return customProviderFile{}, nil
	}
	if err != nil {
		return data, fmt.Errorf("read compatible provider settings: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&data); err != nil {
		return customProviderFile{}, errors.New("invalid compatible provider settings")
	}
	if data.Providers == nil {
		data.Providers = []CustomProvider{}
	}
	for i := range data.Providers {
		p := &data.Providers[i]
		normalizeCustomProvider(p)
		if p.KeyStorage == KeychainStorage {
			// An unreadable item leaves the provider without a key, which the
			// settings page reports, rather than failing every other provider.
			p.APIKey = ""
			if s.Keys != nil {
				p.APIKey = cachedKeychainKey(s.Keys, keychainAccount(s.Directory, p.ID), sha256.Sum256(raw))
			}
		} else {
			p.KeyStorage = ""
		}
	}
	return data, nil
}

func (s CustomProviderStore) List() ([]CustomProviderInfo, error) {
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	out := make([]CustomProviderInfo, 0, len(data.Providers))
	for _, p := range data.Providers {
		out = append(out, s.info(p))
	}
	return out, nil
}

func (s CustomProviderStore) Get(id string) (CustomProvider, error) {
	data, err := s.load()
	if err != nil {
		return CustomProvider{}, err
	}
	for _, p := range data.Providers {
		if p.ID == id {
			return p, nil
		}
	}
	return CustomProvider{}, domain.E(domain.CodeNotFound, "custom provider not found")
}

func (s CustomProviderStore) Save(input CustomProvider) (CustomProviderInfo, error) {
	unlock, err := security.LockSettingsFile(s.path())
	if err != nil {
		return CustomProviderInfo{}, err
	}
	defer unlock()
	input.ID = strings.TrimSpace(input.ID)
	input.Name = strings.TrimSpace(input.Name)
	input.Model = strings.TrimSpace(input.Model)
	input.BaseURL = strings.TrimRight(strings.TrimSpace(input.BaseURL), "/")
	input.KeyStorage = ""
	newKey := input.APIKey != ""
	if !providerIDPattern.MatchString(input.ID) || input.Name == "" || len(input.Name) > 100 || input.Model == "" || len(input.Model) > 200 {
		return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, "provider id, display name, model, and base URL are required")
	}
	base, err := modelconfig.NormalizeBaseURL(input.BaseURL)
	if err != nil {
		return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, err.Error())
	}
	input.BaseURL = base
	normalizeCustomProvider(&input)
	if !modelconfig.ValidProtocol(input.Protocol) || (input.ProtocolSource != "auto" && input.ProtocolSource != "manual") {
		return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, "无效的模型服务协议或来源")
	}
	if len(input.Models) > modelconfig.MaxCatalogModels || len(input.Catalog) > modelconfig.MaxCatalogModels {
		return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, "模型列表最多 1000 项")
	}
	if modelconfig.LikelyNonChatModelID(input.Model) {
		return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, "所选模型不支持聊天，请选择聊天模型")
	}
	for _, model := range input.Models {
		if model == "" || len(model) > 200 {
			return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, "无效的模型 ID")
		}
		if modelconfig.LikelyNonChatModelID(model) {
			return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, "模型 "+model+" 不支持聊天，请移除后重试")
		}
	}
	for _, model := range input.Catalog {
		if !validModelMetadata(model) || model.ID == "" || len(model.ID) > 200 || len(model.DisplayName) > 500 || model.Thinking != "" && model.Thinking != "unknown" && model.Thinking != "supported" && model.Thinking != "unsupported" {
			return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, "无效的模型列表")
		}
	}
	data, err := s.load()
	if err != nil {
		return CustomProviderInfo{}, err
	}
	found := false
	afterWrite, undo := func() {}, func() {}
	for i, p := range data.Providers {
		if p.ID == input.ID {
			found = true
			if input.APIKey == "" {
				input.APIKey, err = p.SavedKeyForBase(input.BaseURL)
				if err != nil {
					return CustomProviderInfo{}, err
				}
				// An unreadable Keychain key keeps its reference for the same
				// origin, so it works again once the Keychain is readable.
				if origin := providerOrigin(p.BaseURL); input.APIKey != "" || (origin != "" && origin == providerOrigin(input.BaseURL)) {
					input.KeyStorage = p.KeyStorage
				}
			}
			if newKey {
				previous := ""
				if p.KeyStorage == KeychainStorage {
					previous = p.APIKey
				}
				afterWrite, undo = s.storeNewKey(&input, p.KeyStorage == KeychainStorage, previous)
			} else if p.KeyStorage == KeychainStorage && input.KeyStorage != KeychainStorage && s.Keys != nil {
				afterWrite = func() { _ = s.Keys.Delete(keychainAccount(s.Directory, input.ID)) }
			}
			data.Providers[i] = input
			break
		}
	}
	if !found {
		if input.APIKey == "" {
			return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, "API key is required for a new custom provider")
		}
		afterWrite, undo = s.storeNewKey(&input, false, "")
		data.Providers = append(data.Providers, input)
	}
	if err := s.write(data); err != nil {
		undo()
		return CustomProviderInfo{}, err
	}
	afterWrite()
	return s.info(input), nil
}

// Delete changes only the connection catalog, not session or run preferences.
func (s CustomProviderStore) Delete(id string) error {
	unlock, err := security.LockSettingsFile(s.path())
	if err != nil {
		return err
	}
	defer unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	for i, p := range data.Providers {
		if p.ID == id {
			data.Providers = append(data.Providers[:i], data.Providers[i+1:]...)
			if err := s.write(data); err != nil {
				return err
			}
			if p.KeyStorage == KeychainStorage && s.Keys != nil {
				forgetCachedKey(keychainAccount(s.Directory, id))
				_ = s.Keys.Delete(keychainAccount(s.Directory, id))
			}
			return nil
		}
	}
	return domain.E(domain.CodeNotFound, "custom provider not found")
}

// Callers hold the catalog file lock. Replacement uses a private temporary file.
func (s CustomProviderStore) write(data customProviderFile) error {
	if err := os.MkdirAll(s.Directory, 0o700); err != nil {
		return err
	}
	// Keychain-held keys are in memory only; the file keeps the reference.
	disk := customProviderFile{Providers: append([]CustomProvider(nil), data.Providers...)}
	for i := range disk.Providers {
		if disk.Providers[i].KeyStorage == KeychainStorage {
			disk.Providers[i].APIKey = ""
		}
	}
	raw, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Directory, ".compatible-providers-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer func() { _ = os.Remove(name) }()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, s.path()); err != nil {
		return err
	}
	return nil
}

func normalizeCustomProvider(p *CustomProvider) {
	if p.Protocol == "" {
		p.Protocol = "openai"
	}
	if p.ProtocolSource == "" {
		p.ProtocolSource = "manual"
	}
	models := make([]string, 0, len(p.Models)+1)
	seen := map[string]bool{}
	for _, model := range append([]string{p.Model}, p.Models...) {
		model = strings.TrimSpace(model)
		if model != "" && !seen[model] {
			models = append(models, model)
			seen[model] = true
		}
	}
	p.Models = models
	if p.Catalog == nil {
		p.Catalog = []modelconfig.Model{}
	}
}

// storeNewKey puts a newly entered key in the Keychain when this store uses
// it. A Keychain failure keeps the key in the private file so saving still
// works. The returned func removes a superseded item; run it only after the
// file is written, so a failed write still points at a key that exists.
func (s CustomProviderStore) storeNewKey(p *CustomProvider, hadItem bool, previous string) (afterWrite, undo func()) {
	account := keychainAccount(s.Directory, p.ID)
	forgetCachedKey(account)
	if s.Keys != nil && s.NewKeys && s.Keys.Set(account, p.APIKey) == nil {
		p.KeyStorage = KeychainStorage
		// The config still names the old key when its write fails, so put that key back.
		return func() {}, func() {
			forgetCachedKey(account)
			if previous != "" {
				_ = s.Keys.Set(account, previous)
			} else if !hadItem {
				_ = s.Keys.Delete(account)
			}
		}
	}
	p.KeyStorage = ""
	if hadItem && s.Keys != nil {
		return func() { _ = s.Keys.Delete(account) }, func() {}
	}
	return func() {}, func() {}
}

// MoveKeyToKeychain moves a file-stored key. The file copy is removed only
// after the Keychain has returned the same key.
func (s CustomProviderStore) MoveKeyToKeychain(id string) (CustomProviderInfo, error) {
	unlock, err := security.LockSettingsFile(s.path())
	if err != nil {
		return CustomProviderInfo{}, err
	}
	defer unlock()
	if s.Keys == nil {
		return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, "此系统没有可用的钥匙串")
	}
	data, err := s.load()
	if err != nil {
		return CustomProviderInfo{}, err
	}
	for i, p := range data.Providers {
		if p.ID != id {
			continue
		}
		if p.KeyStorage == KeychainStorage && p.APIKey != "" {
			return s.info(p), nil
		}
		if p.APIKey == "" {
			return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, "该服务没有可迁移的 API key，请重新输入")
		}
		forgetCachedKey(keychainAccount(s.Directory, id))
		if err := s.Keys.Set(keychainAccount(s.Directory, id), p.APIKey); err != nil {
			return CustomProviderInfo{}, domain.E(domain.CodeConflict, "无法写入钥匙串，密钥仍保存在配置文件中")
		}
		p.KeyStorage = KeychainStorage
		data.Providers[i] = p
		if err := s.write(data); err != nil {
			return CustomProviderInfo{}, err
		}
		return s.info(p), nil
	}
	return CustomProviderInfo{}, domain.E(domain.CodeNotFound, "custom provider not found")
}

func (s CustomProviderStore) info(p CustomProvider) CustomProviderInfo {
	info := providerInfo(p)
	info.KeychainAvailable = s.Keys != nil
	return info
}

func providerInfo(p CustomProvider) CustomProviderInfo {
	storage := p.KeyStorage
	if storage == "" && p.APIKey != "" {
		storage = "file"
	}
	return CustomProviderInfo{KeyStorage: storage, ID: p.ID, Name: p.Name, BaseURL: p.BaseURL, Model: p.Model, HasAPIKey: p.APIKey != "", Protocol: p.Protocol, ProtocolSource: p.ProtocolSource, Models: p.Models, Catalog: p.Catalog, CatalogFetchedAt: p.CatalogFetchedAt}
}

// UpdateCatalog atomically replaces only the cache. Concurrent edits cannot be
// overwritten by a refresh that started against an earlier URL/key/protocol.
func (s CustomProviderStore) UpdateCatalog(before CustomProvider, result modelconfig.Detection) (CustomProviderInfo, error) {
	unlock, err := security.LockSettingsFile(s.path())
	if err != nil {
		return CustomProviderInfo{}, err
	}
	defer unlock()
	data, err := s.load()
	if err != nil {
		return CustomProviderInfo{}, err
	}
	for i, p := range data.Providers {
		if p.ID != before.ID {
			continue
		}
		if p.BaseURL != before.BaseURL || p.APIKey != before.APIKey || p.Protocol != before.Protocol {
			return CustomProviderInfo{}, domain.E(domain.CodeConflict, "服务配置已更改，请重新刷新")
		}
		if len(result.Models) > modelconfig.MaxCatalogModels {
			return CustomProviderInfo{}, domain.E(domain.CodeInvalidArgument, "模型列表最多 1000 项")
		}
		p.Catalog, p.CatalogFetchedAt = result.Models, &result.FetchedAt
		data.Providers[i] = p
		if err := s.write(data); err != nil {
			return CustomProviderInfo{}, err
		}
		return s.info(p), nil
	}
	return CustomProviderInfo{}, domain.E(domain.CodeNotFound, "custom provider not found")
}

// ResolveModelID also accepts the original custom:<id> selection indefinitely.
func (s CustomProviderStore) ResolveModelID(id string) (CustomProvider, string, error) {
	raw := strings.TrimPrefix(id, "custom:")
	providerID, model, _ := strings.Cut(raw, "/")
	p, err := s.Get(providerID)
	if err != nil {
		return CustomProvider{}, "", err
	}
	if model == "" {
		model = p.Model
	}
	if modelconfig.LikelyNonChatModelID(model) {
		return CustomProvider{}, "", domain.E(domain.CodeInvalidArgument, "所选模型不支持聊天，请选择聊天模型")
	}
	for _, entry := range p.Catalog {
		if entry.ID == model && !modelconfig.ChatModel(entry) {
			return CustomProvider{}, "", domain.E(domain.CodeInvalidArgument, "所选模型不支持聊天，请选择聊天模型")
		}
	}
	for _, enabled := range p.Models {
		if enabled == model {
			return p, model, nil
		}
	}
	return CustomProvider{}, "", domain.E(domain.CodeInvalidArgument, "selected model is not enabled")
}

func validModelMetadata(m modelconfig.Model) bool {
	if m.Category != "" && m.Category != "chat" && m.Category != "other" {
		return false
	}
	if m.ReasoningType != "" && m.ReasoningType != "toggle" && m.ReasoningType != "effort" {
		return false
	}
	if m.ContextWindow < 0 || m.ContextWindow > modelconfig.MaxTokenLimit {
		return false
	}
	if m.MaxOutputTokens < 0 || m.MaxOutputTokens > modelconfig.MaxTokenLimit {
		return false
	}
	if m.SpecSource != "" && m.SpecSource != "provider" && m.SpecSource != "models.dev" && m.SpecSource != "mixed" && m.SpecSource != "manual" {
		return false
	}
	if len(m.InputModalities) > 16 {
		return false
	}
	for _, modality := range m.InputModalities {
		if modality == "" || len(modality) > 32 {
			return false
		}
	}
	if len(m.ReasoningValues) > 32 {
		return false
	}
	for _, value := range m.ReasoningValues {
		if len(value) > 32 {
			return false
		}
	}
	return true
}
