package agent

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

const (
	memoryReflectTimeout     = 25 * time.Second
	memoryReflectMaxOps      = 4
	memoryReflectExistingMax = 30
)

const memoryReflectSystemPrompt = `You maintain durable long-term memory for a general-purpose assistant.
Analyze the latest user message and assistant response alongside the existing Global and Project memories.
Extract ONLY durable, high-value information worth remembering in future conversations, and return one JSON object matching:
{"operations":[{"op":"ADD|UPDATE|DELETE|NOOP","scope":"global|project","id":"","kind":"preference|constraint|fact|decision|lesson","content":"","pinned":false}]}

Rules:
1. scope="global" is ONLY for user-level habits, communication style, recurring preferences, universal hard constraints, or general workflow lessons that should apply across ALL projects and non-coding tasks.
2. scope="project" is for facts, architecture decisions, ports, paths, commands, or lessons specific to the current workspace/project only.
3. Deduplicate and resolve conflicts: if new information updates or contradicts an existing memory, emit op="UPDATE" with that memory's exact "id" instead of adding a duplicate. If the user revokes an existing memory, emit op="DELETE" with its "id".
4. Never store secrets, API keys, tokens, passwords, private keys, transient debugging steps, or one-off task details.
5. Keep each memory concise (1-2 sentences, <= 200 characters), written in the user's primary language. Emit at most 4 operations.
6. If nothing durable was learned, return {"operations":[]}. Return JSON only.`

var (
	secretPatterns = []*regexp.Regexp{
		regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
		regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16})\b`),
		regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{20,}`),
		regexp.MustCompile(`(?i)\b(?:api[_-]?key|access[_-]?token|secret[_-]?key|client[_-]?secret|password|passwd)\s*[:=]\s*["']?[A-Za-z0-9._~+/=-]{12,}["']?`),
	}

	reflectionCuePattern = regexp.MustCompile(`(?i)(记住|以后|今后|不要再|别再|必须|偏好|习惯|默认|风格|规则|约束|原则|喜欢|禁止|以后都|永远|跨项目|全局|注意不要|切记|always|never|prefer|remember|from now on|habit|constraint|rule|style|default|across projects|globally)`)
)

func containsPotentialSecret(text string) bool {
	for _, re := range secretPatterns {
		if re.MatchString(text) {
			return true
		}
	}
	return false
}

func (m *Manager) reflectionOwner() *Manager {
	if m.cancelOwner != nil {
		return m.cancelOwner
	}
	return m
}

// WaitMemoryReflection blocks until any in-flight asynchronous memory reflection
// goroutines started by this manager (or its workspace-scoped forks) finish.
func (m *Manager) WaitMemoryReflection() {
	m.reflectionOwner().reflectWG.Wait()
}

func (m *Manager) currentProjectID(ctx context.Context) string {
	if runID, _ := ctx.Value(runKey).(string); runID != "" && m.Store != nil {
		if run, err := m.Store.GetRun(ctx, runID); err == nil && run.ProjectID != "" {
			return run.ProjectID
		}
	}
	if m.Workspace != "" {
		if projectID, err := m.MemoryProjectID(ctx); err == nil {
			return projectID
		}
	}
	return ""
}

func (m *Manager) executeSaveMemory(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	if m.Store == nil {
		return nil, domain.E(domain.CodeToolError, "memory store is unavailable")
	}
	var body struct {
		Op      string `json:"op"`
		Scope   string `json:"scope"`
		Kind    string `json:"kind"`
		Content string `json:"content"`
		ID      string `json:"id"`
		Pinned  *bool  `json:"pinned"`
	}
	if err := json.Unmarshal(args, &body); err != nil {
		return nil, domain.E(domain.CodeInvalidArgument, "invalid save_memory arguments")
	}
	op := strings.ToLower(strings.TrimSpace(body.Op))
	if op == "" {
		op = "add"
	}
	sessionID, _ := ctx.Value(sessionKey).(string)
	runID, _ := ctx.Value(runKey).(string)
	projectID := m.currentProjectID(ctx)

	switch op {
	case "add":
		scope := strings.ToLower(strings.TrimSpace(body.Scope))
		if scope == "" {
			scope = storage.MemoryScopeProject
		}
		if scope == storage.MemoryScopeProject && projectID == "" {
			// Fall back to global when no project workspace is active so general-purpose chats still remember.
			scope = storage.MemoryScopeGlobal
		}
		kind := strings.ToLower(strings.TrimSpace(body.Kind))
		if kind == "" {
			if scope == storage.MemoryScopeGlobal {
				kind = storage.MemoryKindPreference
			} else {
				kind = storage.MemoryKindFact
			}
		}
		content := strings.TrimSpace(body.Content)
		if content == "" {
			return nil, domain.E(domain.CodeInvalidArgument, "content is required when adding memory")
		}
		if containsPotentialSecret(content) {
			return nil, domain.E(domain.CodeInvalidArgument, "refused to store potential secret or credential in durable memory")
		}
		pinned := body.Pinned != nil && *body.Pinned
		saved, err := m.Store.SaveScopedMemory(ctx, storage.SaveMemoryInput{
			Scope:           scope,
			ProjectID:       projectID,
			Kind:            kind,
			Content:         content,
			Origin:          storage.MemoryOriginAuto,
			Pinned:          pinned,
			SourceSessionID: sessionID,
			SourceRunID:     runID,
		})
		if err != nil {
			return nil, err
		}
		if runID != "" {
			_ = m.event(ctx, runID, "memory.updated", map[string]any{
				"op": "add", "id": saved.ID, "scope": saved.Scope, "kind": saved.Kind,
			})
		}
		return json.Marshal(map[string]any{"ok": true, "op": "add", "memory": saved})

	case "update":
		id := strings.TrimSpace(body.ID)
		if id == "" {
			return nil, domain.E(domain.CodeInvalidArgument, "id is required when updating memory")
		}
		content := strings.TrimSpace(body.Content)
		if content == "" {
			return nil, domain.E(domain.CodeInvalidArgument, "content is required when updating memory")
		}
		if containsPotentialSecret(content) {
			return nil, domain.E(domain.CodeInvalidArgument, "refused to store potential secret or credential in durable memory")
		}
		kind := strings.ToLower(strings.TrimSpace(body.Kind))
		if kind == "" {
			kind = storage.MemoryKindPreference
		}
		updated, err := m.Store.UpdateScopedMemory(ctx, projectID, id, storage.UpdateMemoryPatch{
			Kind:    kind,
			Content: content,
			Scope:   strings.TrimSpace(body.Scope),
			Pinned:  body.Pinned,
		})
		if err != nil {
			return nil, err
		}
		if runID != "" {
			_ = m.event(ctx, runID, "memory.updated", map[string]any{
				"op": "update", "id": updated.ID, "scope": updated.Scope, "kind": updated.Kind,
			})
		}
		return json.Marshal(map[string]any{"ok": true, "op": "update", "memory": updated})

	case "delete":
		id := strings.TrimSpace(body.ID)
		if id == "" {
			return nil, domain.E(domain.CodeInvalidArgument, "id is required when deleting memory")
		}
		if err := m.Store.DeleteScopedMemory(ctx, projectID, id); err != nil {
			return nil, err
		}
		if runID != "" {
			_ = m.event(ctx, runID, "memory.updated", map[string]any{"op": "delete", "id": id})
		}
		return json.Marshal(map[string]any{"ok": true, "op": "delete", "id": id})

	default:
		return nil, domain.E(domain.CodeInvalidArgument, "op must be add, update, or delete")
	}
}

func shouldReflectTurn(userMessage, answer string) bool {
	u := strings.TrimSpace(userMessage)
	a := strings.TrimSpace(answer)
	if u == "" || a == "" {
		return false
	}
	if reflectionCuePattern.MatchString(u) {
		return true
	}
	// Without explicit preference/constraint cues, only reflect substantive exchanges.
	return utf8.RuneCountInString(u) >= 24 && utf8.RuneCountInString(a) >= 120
}

func (m *Manager) resolveReflector(ctx context.Context) (provider.Provider, string) {
	if m.Reflector != nil {
		return m.Reflector, ""
	}
	// Prefer fast routing profile if configured.
	if routing, ok := ctx.Value(modelRoutingKey{}).(config.ModelRouting); ok {
		if _, profile, has := routing.Profile(config.RoleFast); has && profile.Model != "" {
			prov := m.Summarizer
			if prov == nil {
				prov = providerFromContext(ctx, m.Provider)
			}
			if prov != nil && prov.Name() != "mock" {
				return prov, profile.Model
			}
		}
	}
	prov := providerFromContext(ctx, m.Provider)
	if prov == nil || prov.Name() == "mock" {
		return nil, ""
	}
	modelName, _ := ctx.Value(runModelKey{}).(string)
	if modelName == "" {
		modelName = m.Model
	}
	return prov, modelName
}

// scheduleMemoryReflection extracts durable cross-project habits/constraints and
// project lessons asynchronously after a root turn finishes, without blocking
// the user-visible response.
func (m *Manager) scheduleMemoryReflection(ctx context.Context, run storage.Run, answer string) {
	if (!m.EnableAutoMemory && m.Reflector == nil) || m.Store == nil || run.ParentRunID != "" || m.Depth > 0 {
		return
	}
	prov, modelName := m.resolveReflector(ctx)
	if prov == nil {
		return
	}
	userMessage := ""
	if doc, err := m.Store.GetHistory(ctx, run.TurnID); err == nil {
		userMessage = doc.RawText
	}
	if !shouldReflectTurn(userMessage, answer) {
		return
	}

	owner := m.reflectionOwner()
	owner.bgMu.Lock()
	closed := owner.bgClosed
	if !closed {
		owner.reflectWG.Add(1)
	}
	owner.bgMu.Unlock()
	if closed {
		return
	}

	go func() {
		defer owner.reflectWG.Done()
		bgCtx, cancel := context.WithTimeout(context.Background(), memoryReflectTimeout)
		defer cancel()
		m.reflectTurnMemories(bgCtx, prov, modelName, run, userMessage, answer)
	}()
}

type reflectionOperation struct {
	Op      string `json:"op"`
	Scope   string `json:"scope"`
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Content string `json:"content"`
	Pinned  *bool  `json:"pinned,omitempty"`
}

func parseReflectionOps(raw string) ([]reflectionOperation, error) {
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end <= start {
		return nil, domain.E(domain.CodeProtocol, "reflection response has no JSON object")
	}
	var body struct {
		Operations []reflectionOperation `json:"operations"`
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &body); err != nil {
		return nil, err
	}
	return body.Operations, nil
}

func clipForReflection(s string, maxRunes int) string {
	rs := []rune(strings.TrimSpace(s))
	if len(rs) <= maxRunes {
		return string(rs)
	}
	return string(rs[:maxRunes]) + "..."
}

func (m *Manager) reflectTurnMemories(ctx context.Context, prov provider.Provider, modelName string, run storage.Run, userMessage, answer string) {
	globalRows, err := m.Store.ListScopedMemories(ctx, storage.MemoryScopeGlobal, "", memoryReflectExistingMax)
	if err != nil {
		return
	}
	var projectRows []storage.ProjectMemory
	if strings.TrimSpace(run.ProjectID) != "" {
		projectRows, err = m.Store.ListScopedMemories(ctx, storage.MemoryScopeProject, run.ProjectID, memoryReflectExistingMax)
		if err != nil {
			return
		}
	}

	type compactEntry struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		Pinned  bool   `json:"pinned,omitempty"`
		Content string `json:"content"`
	}
	pack := func(rows []storage.ProjectMemory) []compactEntry {
		out := make([]compactEntry, 0, len(rows))
		for _, r := range rows {
			out = append(out, compactEntry{ID: r.ID, Kind: r.Kind, Pinned: r.Pinned, Content: r.Content})
		}
		return out
	}
	payload, err := json.Marshal(map[string]any{
		"has_project_workspace":  strings.TrimSpace(run.ProjectID) != "",
		"existing_global":        pack(globalRows),
		"existing_project":       pack(projectRows),
		"latest_user_message":    clipForReflection(userMessage, 1200),
		"latest_assistant_reply": clipForReflection(answer, 1200),
	})
	if err != nil {
		return
	}

	resp, err := prov.Complete(ctx, provider.Request{
		Model: modelName,
		Messages: []provider.Message{
			{Role: "system", Content: memoryReflectSystemPrompt},
			{Role: "user", Content: string(payload)},
		},
	})
	if err != nil {
		return
	}
	ops, err := parseReflectionOps(resp.Text())
	if err != nil || len(ops) == 0 {
		return
	}
	applied := m.applyReflectionOps(ctx, run, ops)
	if len(applied) > 0 {
		_ = m.event(ctx, run.ID, "memory.reflected", map[string]any{"operations": applied})
	}
}

func (m *Manager) applyReflectionOps(ctx context.Context, run storage.Run, ops []reflectionOperation) []map[string]string {
	var applied []map[string]string
	for _, op := range ops {
		if len(applied) >= memoryReflectMaxOps {
			break
		}
		action := strings.ToUpper(strings.TrimSpace(op.Op))
		if action == "" || action == "NOOP" {
			continue
		}
		content := strings.TrimSpace(op.Content)
		if (action == "ADD" || action == "UPDATE") && (content == "" || containsPotentialSecret(content)) {
			continue
		}
		scope := strings.ToLower(strings.TrimSpace(op.Scope))
		if scope != storage.MemoryScopeGlobal && scope != storage.MemoryScopeProject {
			if strings.TrimSpace(run.ProjectID) == "" {
				scope = storage.MemoryScopeGlobal
			} else {
				scope = storage.MemoryScopeProject
			}
		}
		if scope == storage.MemoryScopeProject && strings.TrimSpace(run.ProjectID) == "" {
			scope = storage.MemoryScopeGlobal
		}
		kind := strings.ToLower(strings.TrimSpace(op.Kind))
		switch kind {
		case storage.MemoryKindPreference, storage.MemoryKindConstraint, storage.MemoryKindFact, storage.MemoryKindDecision, storage.MemoryKindLesson:
		default:
			if scope == storage.MemoryScopeGlobal {
				kind = storage.MemoryKindPreference
			} else {
				kind = storage.MemoryKindFact
			}
		}

		switch action {
		case "ADD":
			pinned := op.Pinned != nil && *op.Pinned
			saved, err := m.Store.SaveScopedMemory(ctx, storage.SaveMemoryInput{
				Scope:           scope,
				ProjectID:       run.ProjectID,
				Kind:            kind,
				Content:         content,
				Origin:          storage.MemoryOriginAuto,
				Pinned:          pinned,
				SourceSessionID: run.SessionID,
				SourceRunID:     run.ID,
			})
			if err == nil {
				applied = append(applied, map[string]string{"op": "ADD", "id": saved.ID, "scope": saved.Scope, "kind": saved.Kind})
			}
		case "UPDATE":
			id := strings.TrimSpace(op.ID)
			if id == "" {
				continue
			}
			updated, err := m.Store.UpdateScopedMemory(ctx, run.ProjectID, id, storage.UpdateMemoryPatch{
				Kind:    kind,
				Content: content,
				Scope:   scope,
				Pinned:  op.Pinned,
			})
			if err == nil {
				applied = append(applied, map[string]string{"op": "UPDATE", "id": updated.ID, "scope": updated.Scope, "kind": updated.Kind})
			}
		case "DELETE":
			id := strings.TrimSpace(op.ID)
			if id == "" {
				continue
			}
			if err := m.Store.DeleteScopedMemory(ctx, run.ProjectID, id); err == nil {
				applied = append(applied, map[string]string{"op": "DELETE", "id": id})
			}
		}
	}
	return applied
}
