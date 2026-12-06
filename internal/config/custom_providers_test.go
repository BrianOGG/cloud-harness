package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func TestCustomProviderDeletePreservesOtherConnectionsAndPrivateMode(t *testing.T) {
	store := CustomProviderStore{Directory: t.TempDir()}
	for _, id := range []string{"first", "second"} {
		if _, err := store.Save(CustomProvider{ID: id, Name: id, BaseURL: "https://example.invalid/v1", Model: "fixture", APIKey: "fixture-only"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Delete("first"); err != nil {
		t.Fatal(err)
	}
	reopened := CustomProviderStore{Directory: store.Directory}
	if _, err := reopened.Get("first"); err == nil {
		t.Fatal("deleted connection still exists")
	}
	if p, err := reopened.Get("second"); err != nil || p.APIKey == "" {
		t.Fatal("other connection changed")
	}
	if err := reopened.Delete("missing"); err == nil {
		t.Fatal("missing connection must return not found")
	} else {
		var de *domain.Error
		if !errors.As(err, &de) || de.Code != domain.CodeNotFound {
			t.Fatal("wrong error for missing connection")
		}
	}
	if err := reopened.Delete("second"); err != nil {
		t.Fatal(err)
	}
	items, err := reopened.List()
	if err != nil || len(items) != 0 {
		t.Fatal("catalog should be empty")
	}
	stat, err := os.Stat(filepath.Join(store.Directory, "compatible-providers.json"))
	if err != nil || stat.Mode().Perm() != 0o600 {
		t.Fatal("delete must retain mode 0600")
	}
}

func TestCustomProviderStorePersistsPrivateKeyWithoutEcho(t *testing.T) {
	store := CustomProviderStore{Directory: t.TempDir()}
	input := CustomProvider{ID: "example", Name: "Example", BaseURL: "https://example.invalid/v1/", Model: "one", APIKey: "test-only-provider-key"}
	info, err := store.Save(input)
	if err != nil || !info.HasAPIKey {
		t.Fatalf("save failed: %v", err)
	}
	public, err := json.Marshal(info)
	if err != nil || bytes.Contains(public, []byte(input.APIKey)) {
		t.Fatal("public settings exposed the key")
	}
	reopened := CustomProviderStore{Directory: store.Directory}
	saved, err := reopened.Get(input.ID)
	if err != nil || saved.APIKey != input.APIKey {
		t.Fatal("key did not survive reopening")
	}
	if key, err := saved.SavedKeyForBase("https://example.invalid:8443"); err == nil || key != "" {
		t.Fatal("saved key must stay bound to its origin")
	}
	stat, err := os.Stat(filepath.Join(store.Directory, "compatible-providers.json"))
	if err != nil || stat.Mode().Perm() != 0o600 {
		t.Fatal("provider file must have mode 0600")
	}
	input.APIKey, input.Model = "", "two"
	if _, err := reopened.Save(input); err != nil {
		t.Fatal(err)
	}
	saved, err = reopened.Get(input.ID)
	if err != nil || saved.APIKey == "" || saved.Model != "two" {
		t.Fatal("blank edit did not preserve existing key")
	}
	list, err := reopened.List()
	if err != nil || len(list) != 1 || !list[0].HasAPIKey {
		t.Fatal("list lost provider metadata")
	}
	public, _ = json.Marshal(list)
	if bytes.Contains(public, []byte(saved.APIKey)) {
		t.Fatal("listing exposed the key")
	}
}

func TestCustomProviderURLValidation(t *testing.T) {
	for _, endpoint := range []string{"http://example.invalid/v1", "http://127.0.0.1.evil.invalid", "file:///tmp/provider", "https://user:password@example.invalid", "https://example.invalid?key=bad", "https://example.invalid#bad", "//example.invalid", "https:///missing"} {
		store := CustomProviderStore{Directory: t.TempDir()}
		if _, err := store.Save(CustomProvider{ID: "bad", Name: "Bad", Model: "test", BaseURL: endpoint, APIKey: "test-only"}); err == nil {
			t.Errorf("accepted invalid URL %q", endpoint)
		}
	}
	for _, endpoint := range []string{"https://example.invalid/v1", "http://localhost:1234/v1", "http://127.0.0.2:1234", "http://[::1]:1234"} {
		store := CustomProviderStore{Directory: t.TempDir()}
		if _, err := store.Save(CustomProvider{ID: "ok", Name: "OK", Model: "test", BaseURL: endpoint, APIKey: "test-only"}); err != nil {
			t.Errorf("rejected URL %q: %v", endpoint, err)
		}
	}
}

func TestProviderOrigin(t *testing.T) {
	for _, tc := range []struct{ base, want string }{
		{"https://EXAMPLE.invalid/catalog", "https://example.invalid:443"},
		{"https://example.invalid:443/v1", "https://example.invalid:443"},
		{"https://example.invalid:8443", "https://example.invalid:8443"},
		{"http://localhost", "http://localhost:80"},
		{"https://localhost", "https://localhost:443"},
		{"http://[0:0:0:0:0:0:0:1]:9000/v1", "http://[::1]:9000"},
		{"", ""},
	} {
		if got := providerOrigin(tc.base); got != tc.want {
			t.Errorf("providerOrigin(%q) = %q, want %q", tc.base, got, tc.want)
		}
	}
}

func TestEditKeylessProvider(t *testing.T) {
	store := CustomProviderStore{Directory: t.TempDir()}
	p := CustomProvider{ID: "local", Name: "local", Model: "chat", BaseURL: "http://localhost:11001"}
	if err := store.write(customProviderFile{Providers: []CustomProvider{p}}); err != nil {
		t.Fatal(err)
	}
	p.BaseURL = "http://localhost:11002"
	got, err := store.Save(p)
	if err != nil || got.HasAPIKey || got.BaseURL != p.BaseURL {
		t.Fatal("editing a keyless record must preserve keyless operation", err)
	}
}

func TestCustomProviderConcurrentSavesPreserveBothRecords(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for _, id := range []string{"a", "b"} {
		wg.Go(func() {
			if _, err := (CustomProviderStore{Directory: dir}).Save(CustomProvider{ID: id, Name: id, BaseURL: "https://example.invalid", Model: "test", APIKey: "test-only"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	rows, err := (CustomProviderStore{Directory: dir}).List()
	if err != nil || len(rows) != 2 {
		t.Fatal("concurrent saves lost a record")
	}
}

type memoryKeys struct {
	items map[string]string
	fail  bool
}

func (m *memoryKeys) Get(account string) (string, error) {
	key, ok := m.items[account]
	if !ok {
		return "", errors.New("missing")
	}
	return key, nil
}

func (m *memoryKeys) Set(account, key string) error {
	if m.fail {
		return errors.New("locked")
	}
	m.items[account] = key
	return nil
}

func (m *memoryKeys) Delete(account string) error {
	delete(m.items, account)
	return nil
}

func TestCustomProviderKeysLiveInTheKeychain(t *testing.T) {
	keys := &memoryKeys{items: map[string]string{}}
	store := CustomProviderStore{Directory: t.TempDir(), Keys: keys, NewKeys: true}
	provider := CustomProvider{ID: "p1", Name: "P1", BaseURL: "https://api.example.com/v1", Model: "m", APIKey: "sk-keychain-secret"}
	info, err := store.Save(provider)
	if err != nil || info.KeyStorage != KeychainStorage || !info.HasAPIKey || !info.KeychainAvailable {
		t.Fatalf("save: %+v %v", info, err)
	}
	raw, err := os.ReadFile(store.path())
	if err != nil || strings.Contains(string(raw), "sk-keychain-secret") || !strings.Contains(string(raw), `"key_storage": "keychain"`) {
		t.Fatalf("the file must hold only the reference: %s %v", raw, err)
	}
	// A store that never writes to the Keychain (the CLI) still resolves it.
	reader := CustomProviderStore{Directory: store.Directory, Keys: keys}
	if got, err := reader.Get("p1"); err != nil || got.APIKey != "sk-keychain-secret" {
		t.Fatalf("resolve: %+v %v", got, err)
	}
	// Saving without a key keeps the stored one where it is.
	provider.APIKey, provider.Name = "", "Renamed"
	if info, err = reader.Save(provider); err != nil || info.KeyStorage != KeychainStorage || !info.HasAPIKey {
		t.Fatalf("resave: %+v %v", info, err)
	}
	// Without a Keychain the provider reports a missing key instead of failing.
	if rows, err := (CustomProviderStore{Directory: store.Directory}).List(); err != nil || len(rows) != 1 || rows[0].HasAPIKey || rows[0].KeyStorage != KeychainStorage {
		t.Fatalf("no keychain: %+v %v", rows, err)
	}
	if err := store.Delete("p1"); err != nil || len(keys.items) != 0 {
		t.Fatalf("delete must remove the item: %v %v", err, keys.items)
	}
}

func TestCustomProviderKeyFallsBackToTheFileAndCanMove(t *testing.T) {
	keys := &memoryKeys{items: map[string]string{}, fail: true}
	store := CustomProviderStore{Directory: t.TempDir(), Keys: keys, NewKeys: true}
	provider := CustomProvider{ID: "p1", Name: "P1", BaseURL: "https://api.example.com/v1", Model: "m", APIKey: "sk-file-secret", KeyStorage: KeychainStorage}
	info, err := store.Save(provider)
	if err != nil || info.KeyStorage != "file" || !info.HasAPIKey {
		t.Fatalf("a locked keychain must not block saving: %+v %v", info, err)
	}
	if _, err := store.MoveKeyToKeychain("p1"); err == nil {
		t.Fatal("moving into a locked keychain must fail")
	}
	if got, _ := store.Get("p1"); got.APIKey != "sk-file-secret" || got.KeyStorage != "" {
		t.Fatalf("a failed move must keep the file key: %+v", got)
	}
	keys.fail = false
	if info, err = store.MoveKeyToKeychain("p1"); err != nil || info.KeyStorage != KeychainStorage {
		t.Fatalf("move: %+v %v", info, err)
	}
	raw, _ := os.ReadFile(store.path())
	if strings.Contains(string(raw), "sk-file-secret") {
		t.Fatalf("the moved key is still in the file: %s", raw)
	}
	if got, _ := store.Get("p1"); got.APIKey != "sk-file-secret" {
		t.Fatalf("the moved key is not readable: %+v", got)
	}
}

func TestCustomProviderKeychainEdgeCases(t *testing.T) {
	keys := &memoryKeys{items: map[string]string{}}
	store := CustomProviderStore{Directory: t.TempDir(), Keys: keys, NewKeys: true}
	provider := CustomProvider{ID: "p1", Name: "P1", BaseURL: "https://api.example.com/v1", Model: "m", APIKey: "sk-first"}
	if _, err := store.Save(provider); err != nil {
		t.Fatal(err)
	}
	account := keychainAccount(store.Directory, "p1")

	// Another process replaces the key and the origin: the file changes, so
	// the key cached for the old file must not be paired with the new URL.
	if got, _ := store.Get("p1"); got.APIKey != "sk-first" {
		t.Fatalf("warm cache: %+v", got)
	}
	keys.items[account] = "sk-second"
	raw, _ := os.ReadFile(store.path())
	if err := os.WriteFile(store.path(), bytes.Replace(raw, []byte("api.example.com"), []byte("other.example.com"), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Get("p1"); got.APIKey != "sk-second" {
		t.Fatalf("stale key paired with a new origin: %+v", got)
	}

	// While the Keychain is unreadable, a blank-key edit keeps the reference.
	saved := keys.items[account]
	delete(keys.items, account)
	forgetCachedKey(account)
	provider.APIKey, provider.BaseURL, provider.Name = "", "https://other.example.com/v1", "Renamed"
	if info, err := store.Save(provider); err != nil || info.KeyStorage != KeychainStorage || info.HasAPIKey {
		t.Fatalf("unreadable edit: %+v %v", info, err)
	}
	keys.items[account] = saved
	forgetCachedKey(account)
	if got, _ := store.Get("p1"); got.APIKey != "sk-second" {
		t.Fatalf("the key did not come back with the Keychain: %+v", got)
	}

	// A fallback to the file removes the old item only once the file is written.
	keys.fail = true
	blocked := filepath.Join(store.Directory, "blocked")
	if err := os.WriteFile(blocked, nil, 0600); err != nil {
		t.Fatal(err)
	}
	broken := CustomProviderStore{Directory: store.Directory, Keys: keys, NewKeys: true}
	if err := os.Chmod(store.Directory, 0500); err != nil {
		t.Fatal(err)
	}
	provider.APIKey = "sk-third"
	_, err := broken.Save(provider)
	_ = os.Chmod(store.Directory, 0700)
	if err == nil {
		t.Skip("the settings directory stayed writable")
	}
	if keys.items[account] != "sk-second" {
		t.Fatalf("a failed save removed the stored key: %v", keys.items)
	}
}

func TestFailedSaveKeepsTheWorkingKeychainKey(t *testing.T) {
	keys := &memoryKeys{items: map[string]string{}}
	store := CustomProviderStore{Directory: t.TempDir(), Keys: keys, NewKeys: true}
	provider := CustomProvider{ID: "p1", Name: "P1", BaseURL: "https://api.example.com/v1", Model: "m", APIKey: "sk-working"}
	if _, err := store.Save(provider); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(store.Directory, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(store.Directory, 0o700) })
	provider.APIKey = "sk-replacement"
	if _, err := store.Save(provider); err == nil {
		t.Skip("the config directory stays writable for this user")
	}
	if got := keys.items[keychainAccount(store.Directory, "p1")]; got != "sk-working" {
		t.Fatalf("a failed save replaced the stored key with %q", got)
	}
}
