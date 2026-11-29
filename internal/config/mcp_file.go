package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

// MCPFile edits the active CLI configuration when supplied, otherwise a
// dedicated configuration file in the user's existing settings directory.
type MCPFile struct {
	Path      string
	Dedicated bool
}

func ActiveMCPFile(directory string) MCPFile {
	if path := os.Getenv("CLOUD_HARNESS_CONFIG"); path != "" {
		return MCPFile{Path: path}
	}
	return MCPFile{Path: filepath.Join(directory, "mcp-servers.json"), Dedicated: true}
}

func LoadDefaultMCPServers() ([]MCPServerConfig, error) {
	dir, err := security.ConfigDirectory()
	if err != nil {
		return nil, err
	}
	file := ActiveMCPFile(dir)
	raw, err := os.ReadFile(file.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var doc struct {
		Servers []MCPServerConfig `json:"servers"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !json.Valid(raw) || d.Decode(&doc) != nil {
		return nil, errors.New("invalid MCP settings file")
	}
	return doc.Servers, nil
}

// Change replaces only the named record and retains unrelated settings as
// raw JSON. Check the live record against disk before applying an edit.
func (f MCPFile) Change(name string, old, next *MCPServerConfig) error {
	path, err := filepath.EvalSymlinks(f.Path)
	if err != nil {
		if !f.Dedicated || !errors.Is(err, os.ErrNotExist) {
			return err
		}
		path = f.Path
	}
	unlock, err := security.LockSettingsFile(path)
	if err != nil {
		return err
	}
	defer unlock()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && f.Dedicated {
		raw = []byte("{}")
	} else if err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return errors.New("invalid MCP settings document")
	}
	primaryKey, primary, err := mcpEntries(doc, "servers")
	if err != nil {
		return err
	}
	aliasKey, alias, err := mcpEntries(doc, "mcp_servers")
	if err != nil {
		return err
	}
	key, entries := primaryKey, primary
	if len(primary) == 0 && (len(alias) > 0 || (doc[primaryKey] == nil && doc[aliasKey] != nil)) {
		key, entries = aliasKey, alias
	}
	index := -1
	conflict := domain.E(domain.CodeConflict, "磁盘上的服务配置已更改，请重新启动服务后重试。")
	for i, entry := range entries {
		var c MCPServerConfig
		if err := json.Unmarshal(entry, &c); err != nil {
			return errors.New("invalid MCP settings entry")
		}
		if c.Name != name {
			continue
		}
		if index >= 0 || old == nil || !sameMCPConfig(*old, c) {
			return conflict
		}
		index = i
	}
	if old != nil && index < 0 {
		return conflict
	}
	if next != nil {
		entry, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if index == -1 {
			entries = append(entries, entry)
		} else {
			entries[index] = entry
		}
	} else if index >= 0 {
		// The CLI falls back to mcp_servers when servers is empty. Do not
		// accidentally activate a dormant list at the next restart.
		if key == primaryKey && len(entries) == 1 && len(alias) > 0 {
			return domain.E(domain.CodeConflict, "请先清理备用 mcp_servers 列表，再删除最后一个服务。")
		}
		entries = slices.Delete(entries, index, index+1)
	}
	doc[key], err = json.Marshal(entries)
	if err != nil {
		return err
	}
	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mcp-edit-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err = tmp.Write(append(body, '\n')); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

// Compare the persisted fields so an empty omitempty field matches its
// value after a JSON round trip. Args also accepts null, [] or omission
// for a command without arguments.
func sameMCPConfig(live, disk MCPServerConfig) bool {
	if len(live.Args) == 0 && len(disk.Args) == 0 {
		disk.Args = live.Args
	}
	want, liveErr := json.Marshal(live)
	got, diskErr := json.Marshal(disk)
	return liveErr == nil && diskErr == nil && bytes.Equal(want, got)
}

// Match Config's case-insensitive JSON field decoding, retaining the spelling
// already on disk. Multiple spellings in one object give ambiguous precedence.
func mcpEntries(doc map[string]json.RawMessage, field string) (string, []json.RawMessage, error) {
	key := field
	var entries []json.RawMessage
	found := false
	for k, raw := range doc {
		if !strings.EqualFold(k, field) {
			continue
		}
		if found || json.Unmarshal(raw, &entries) != nil {
			return "", nil, domain.E(domain.CodeConflict, "MCP 配置字段重复或格式错误，请检查配置文件。")
		}
		key, found = k, true
	}
	return key, entries, nil
}
