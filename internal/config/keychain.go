package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// KeyStore holds provider API keys outside the settings file.
type KeyStore interface {
	Get(account string) (string, error)
	Set(account, key string) error
	Delete(account string) error
}

// KeychainStorage marks a provider whose key lives in the macOS Keychain.
const KeychainStorage = "keychain"

// NewKeysInKeychain is set by the desktop host: keys entered there go to the
// Keychain. Every macOS process can still read a key that is already there.
var NewKeysInKeychain bool

const keychainService = "com.cloudharness.provider-key"

// The account binds an item to one settings directory, so separate
// configurations (and tests) never share a credential.
func keychainAccount(directory, id string) string {
	sum := sha256.Sum256([]byte(directory))
	return hex.EncodeToString(sum[:8]) + ":" + id
}

func systemKeyStore() KeyStore {
	if runtime.GOOS != "darwin" {
		return nil
	}
	if _, err := exec.LookPath(securityTool); err != nil {
		return nil
	}
	return sharedKeychain
}

const securityTool = "/usr/bin/security"

var sharedKeychain = &securityKeychain{}

// securityKeychain drives /usr/bin/security, so the unsigned CLI and the
// ad-hoc signed desktop helper reach the same login-keychain items without cgo.
type securityKeychain struct{ mu sync.Mutex }

// keyCache spares a process launch per settings read. An entry is tied to the
// exact settings file it was read for: another process that replaces a key
// also rewrites the file, so a key is never paired with a newer base URL.
var keyCache = struct {
	sync.Mutex
	items map[string]cachedKey
}{items: map[string]cachedKey{}}

type cachedKey struct {
	key  string
	file [sha256.Size]byte
	read time.Time
}

// forgetCachedKey must precede every write to account in this process, which
// may leave the settings file byte-identical.
func forgetCachedKey(account string) {
	keyCache.Lock()
	delete(keyCache.items, account)
	keyCache.Unlock()
}

func cachedKeychainKey(keys KeyStore, account string, file [sha256.Size]byte) string {
	keyCache.Lock()
	defer keyCache.Unlock()
	if hit, ok := keyCache.items[account]; ok && hit.file == file && time.Since(hit.read) < 30*time.Second {
		return hit.key
	}
	key, err := keys.Get(account)
	if err != nil || key == "" {
		delete(keyCache.items, account)
		return ""
	}
	keyCache.items[account] = cachedKey{key: key, file: file, read: time.Now()}
	return key
}

func (k *securityKeychain) run(stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, securityTool, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return strings.TrimSuffix(out.String(), "\n"), err
}

func (k *securityKeychain) Get(account string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	key, err := k.run("", "find-generic-password", "-s", keychainService, "-a", account, "-w")
	if err != nil || key == "" {
		return "", errors.New("the key is not readable from the macOS Keychain")
	}
	return key, nil
}

func (k *securityKeychain) Set(account, key string) error {
	k.mu.Lock()
	// The key travels on stdin as hex, never in the argument list.
	_, err := k.run("add-generic-password -U -s "+keychainService+" -a "+account+" -l \"Cloud Harness model key\" -X "+hex.EncodeToString([]byte(key))+"\n", "-i")
	k.mu.Unlock()
	if err != nil {
		return errors.New("the macOS Keychain rejected the key")
	}
	// The tool reports some failures only on stderr; trust what reads back.
	if stored, err := k.Get(account); err != nil || stored != key {
		_ = k.Delete(account)
		return errors.New("the macOS Keychain did not keep the key")
	}
	return nil
}

func (k *securityKeychain) Delete(account string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	_, err := k.run("", "delete-generic-password", "-s", keychainService, "-a", account)
	return err
}
