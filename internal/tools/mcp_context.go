package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

type MCPCapabilities struct {
	Tools     *struct{} `json:"tools"`
	Resources *struct{} `json:"resources"`
	Prompts   *struct{} `json:"prompts"`
}
type MCPArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}
type MCPEntry struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Arguments   []MCPArgument `json:"arguments,omitempty"`
}
type MCPSelection struct {
	ID        string            `json:"id"`
	Arguments map[string]string `json:"arguments,omitempty"`
}

// MCPInput is a text-only snapshot explicitly selected by the caller. Never
// interpret its fields as messages, instructions, file paths or RPC methods.
type MCPInput struct {
	Server string `json:"server"`
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Text   string `json:"text"`
}

func ValidMCPInputs(inputs []MCPInput) bool {
	if len(inputs) > 4 {
		return false
	}
	total := 0
	for _, i := range inputs {
		total += len(i.Text)
		if total > MaxMCPResultBytes || len(i.Server) > 128 || !mcpServerNameRE.MatchString(i.Server) || i.Kind != "resources" && i.Kind != "prompts" || !mcpIdentifier(i.ID) || i.Text == "" {
			return false
		}
	}
	return true
}

func mcpIdentifier(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 2048 && strings.IndexFunc(s, unicode.IsControl) < 0
}

type ContextRPC func(context.Context, string, map[string]any) (json.RawMessage, error)

// Bind all pages and the subsequent read to one initialized connection
// generation. Taking a context snapshot must never restart a stdio process.
func (s *StdioMCP) ContextRPC() (MCPCapabilities, ContextRPC) {
	s.mu.Lock()
	defer s.mu.Unlock()
	conn := s.conn
	if conn == nil || !s.initialized || s.closed || s.shutdown {
		return MCPCapabilities{}, nil
	}
	return s.capabilities, func(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
		raw, _, err := s.callDetailed(ctx, conn, method, params)
		return raw, err
	}
}

func (s *MCPSet) ContextItems(ctx context.Context, name, kind string, selected *MCPSelection) ([]MCPEntry, *MCPInput, error) {
	srv, err := s.named(name)
	if err != nil {
		return nil, nil, domain.E(domain.CodeNotFound, "找不到 MCP 服务")
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.closed || srv.adapter == nil || !srv.adapter.Alive() {
		return nil, nil, domain.E(domain.CodeConflict, "请先连接 MCP 服务")
	}
	caps, call := srv.adapter.ContextRPC()
	if call == nil || !((kind == "resources" && caps.Resources != nil) || (kind == "prompts" && caps.Prompts != nil)) {
		return nil, nil, domain.E(domain.CodeInvalidArgument, "此服务未声明该 MCP 能力")
	}
	ctx, cancel := context.WithTimeout(ctx, DefaultMCPTimeout)
	defer cancel()
	entries, err := listContext(ctx, call, kind)
	if err != nil || selected == nil {
		return entries, nil, err
	}
	// Re-list before reading. The web client cannot choose an unlisted file URI
	// or send undeclared arguments to a configured local or authenticated server.
	for _, entry := range entries {
		if entry.ID != selected.ID {
			continue
		}
		params := map[string]any{"uri": entry.ID}
		method := "resources/read"
		if err := validatePromptArgs(entry.Arguments, selected.Arguments); err != nil {
			return nil, nil, err
		}
		if kind == "prompts" {
			method = "prompts/get"
			params = map[string]any{"name": entry.ID}
			if len(selected.Arguments) > 0 {
				params["arguments"] = selected.Arguments
			}
		}
		raw, err := call(ctx, method, params)
		if err != nil {
			return nil, nil, contextRPCError(err)
		}
		text, err := contextText(kind, raw)
		if err != nil {
			return nil, nil, err
		}
		return nil, &MCPInput{Server: name, Kind: kind, ID: entry.ID, Text: text}, nil
	}
	return nil, nil, domain.E(domain.CodeConflict, "所选条目已改变，请刷新")
}

func contextRPCError(err error) error {
	if errors.Is(err, ErrMCPAuthorization) {
		return domain.E(domain.CodeAuthDenied, "服务要求授权，请在 MCP 设置中检查权限")
	}
	return domain.E(domain.CodeToolError, "MCP 请求失败，请检查服务连接")
}

func badContext() error {
	return domain.E(domain.CodeToolError, "MCP 清单无效或超出大小限制")
}

func listContext(ctx context.Context, call ContextRPC, kind string) ([]MCPEntry, error) {
	entries := []MCPEntry{}
	cursor := ""
	seenID := map[string]bool{}
	seenCursor := map[string]bool{}
	total := 0
	for range 8 {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := call(ctx, kind+"/list", params)
		if err != nil {
			return nil, contextRPCError(err)
		}
		total += len(raw)
		var page struct {
			Resources, Prompts []struct {
				Name, URI, Description string
				Arguments              []MCPArgument
			}
			NextCursor string
		}
		if total > 256<<10 || json.Unmarshal(raw, &page) != nil {
			return nil, badContext()
		}
		items := page.Resources
		if kind == "prompts" {
			items = page.Prompts
		}
		if items == nil || len(entries)+len(items) > 256 {
			return nil, badContext()
		}
		for _, item := range items {
			id := item.Name
			args := item.Arguments
			if kind == "resources" {
				id = item.URI
				args = nil
			}
			if !mcpIdentifier(id) || !mcpIdentifier(item.Name) || seenID[id] || len(item.Description) > 8192 || len(args) > 16 {
				return nil, badContext()
			}
			names := map[string]bool{}
			for _, a := range args {
				if !mcpIdentifier(a.Name) || names[a.Name] || len(a.Description) > 2048 {
					return nil, badContext()
				}
				names[a.Name] = true
			}
			seenID[id] = true
			entries = append(entries, MCPEntry{ID: id, Name: item.Name, Description: item.Description, Arguments: args})
		}
		cursor = page.NextCursor
		if cursor == "" {
			return entries, nil
		}
		if len(cursor) > 2048 || seenCursor[cursor] {
			return nil, badContext()
		}
		seenCursor[cursor] = true
	}
	return nil, badContext()
}

func validatePromptArgs(spec []MCPArgument, args map[string]string) error {
	if len(args) > len(spec) {
		return domain.E(domain.CodeInvalidArgument, "模板参数不匹配")
	}
	allowed := map[string]bool{}
	for _, a := range spec {
		if a.Required && strings.TrimSpace(args[a.Name]) == "" {
			return domain.E(domain.CodeInvalidArgument, "请填写模板必填参数")
		}
		allowed[a.Name] = true
	}
	for k, v := range args {
		if !allowed[k] || len(v) > 2048 {
			return domain.E(domain.CodeInvalidArgument, "模板参数未知或过长")
		}
	}
	return nil
}

func contextText(kind string, raw json.RawMessage) (string, error) {
	var result struct {
		Contents []struct{ Text *string }
		Messages []struct {
			Role    string
			Content struct {
				Type string
				Text *string
			}
		}
	}
	if len(raw) > 128<<10 || json.Unmarshal(raw, &result) != nil {
		return "", badContext()
	}
	var parts []string
	unsupported := domain.E(domain.CodeInvalidArgument, "仅支持 64 KiB 以内的文本内容")
	if kind == "resources" {
		if len(result.Contents) > 64 {
			return "", unsupported
		}
		for _, v := range result.Contents {
			if v.Text == nil {
				return "", unsupported
			}
			parts = append(parts, *v.Text)
		}
	} else {
		if len(result.Messages) > 64 {
			return "", unsupported
		}
		for _, m := range result.Messages {
			if m.Content.Type != "text" || m.Content.Text == nil || m.Role != "assistant" && m.Role != "user" {
				return "", unsupported
			}
			parts = append(parts, fmt.Sprintf("[%s] %s", m.Role, *m.Content.Text))
		}
	}
	text := strings.Join(parts, "\n\n")
	if text == "" || len(text) > MaxMCPResultBytes {
		return "", unsupported
	}
	return text, nil
}
