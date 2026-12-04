package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/history"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

const (
	memoryConsolidationMergeThreshold   = 0.78
	memoryConsolidationPromoteThreshold = 0.84
	memoryConsolidationLongEntryRunes   = 240
	memoryConsolidationStaleAfter       = 30 * 24 * time.Hour
	memoryConsolidationMaxOperations    = 100
)

// Consolidator builds auditable suggestions only. It never writes formal
// memories; ApplyMemoryOperations is the separate optimistic storage boundary.
type Consolidator struct {
	Store storage.Store
	Now   func() time.Time
}

func NewConsolidator(store storage.Store, now func() time.Time) *Consolidator {
	if now == nil {
		now = time.Now
	}
	return &Consolidator{Store: store, Now: now}
}

func (m *Manager) MemoryConsolidator() *Consolidator {
	return NewConsolidator(m.Store, m.now)
}

func (c *Consolidator) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now().UTC()
}

func normalizeConsolidationScope(scope, projectID string) (string, string, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	projectID = strings.TrimSpace(projectID)
	switch scope {
	case "":
		if projectID != "" {
			scope = storage.MemoryScopeProject
		} else {
			scope = storage.MemoryScopeGlobal
		}
	case storage.MemoryScopeAll, storage.MemoryScopeGlobal:
		projectID = ""
	case storage.MemoryScopeProject:
		if projectID == "" {
			return "", "", domain.E(domain.CodeConflict, "当前没有可用的项目工作区，无法整理项目记忆")
		}
	default:
		return "", "", domain.E(domain.CodeInvalidArgument, "记忆作用域必须是 all、global 或 project")
	}
	return scope, projectID, nil
}

// BuildMemoryConsolidationPreview is the deterministic, model-independent
// consolidation engine. Similarity combines multilingual token containment and
// character n-grams, while conflicts in numbers, paths, identifiers, or negation
// prevent unsafe merges.
func (m *Manager) BuildMemoryConsolidationPreview(ctx context.Context, scope, projectID string) (storage.MemoryPreview, error) {
	return m.MemoryConsolidator().BuildPreview(ctx, scope, projectID)
}

func (c *Consolidator) BuildPreview(ctx context.Context, scope, projectID string) (storage.MemoryPreview, error) {
	if c.Store == nil {
		return storage.MemoryPreview{}, domain.E(domain.CodeConflict, "memory store is unavailable")
	}
	scope, projectID, err := normalizeConsolidationScope(scope, projectID)
	if err != nil {
		return storage.MemoryPreview{}, err
	}
	rows, err := c.Store.ListAllMemoriesForConsolidation(ctx)
	if err != nil {
		return storage.MemoryPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return storage.MemoryPreview{}, err
	}
	candidates := make([]storage.ProjectMemory, 0, len(rows))
	for _, row := range rows {
		if row.Status != storage.MemoryStatusActive {
			continue
		}
		if scope == storage.MemoryScopeProject && (row.Scope != storage.MemoryScopeProject || row.ProjectID != projectID) {
			continue
		}
		row.Content = security.Redact(row.Content)
		candidates = append(candidates, row)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Scope != candidates[j].Scope {
			return candidates[i].Scope < candidates[j].Scope
		}
		if candidates[i].ProjectID != candidates[j].ProjectID {
			return candidates[i].ProjectID < candidates[j].ProjectID
		}
		if candidates[i].Pinned != candidates[j].Pinned {
			return candidates[i].Pinned
		}
		if candidates[i].Kind != candidates[j].Kind {
			return memoryKindPriority(candidates[i].Kind) > memoryKindPriority(candidates[j].Kind)
		}
		if candidates[i].UpdatedAt != candidates[j].UpdatedAt {
			return candidates[i].UpdatedAt > candidates[j].UpdatedAt
		}
		return candidates[i].ID > candidates[j].ID
	})

	operations := []storage.MemoryOperation{}
	used := map[string]bool{}
	add := func(op storage.MemoryOperation) {
		if len(operations) >= memoryConsolidationMaxOperations {
			return
		}
		op.ID = domain.NewID("memop_")
		op.Before = security.Redact(op.Before)
		op.After = security.Redact(op.After)
		op.Reason = security.Redact(op.Reason)
		if op.SourceBefores != nil {
			for id, before := range op.SourceBefores {
				op.SourceBefores[id] = security.Redact(before)
			}
		}
		operations = append(operations, op)
	}

	// Cross-project commonality is considered before local deduplication so the
	// preview can propose one durable global memory and archive its project copies.
	if scope == storage.MemoryScopeGlobal || scope == storage.MemoryScopeAll {
		promotable := make([]storage.ProjectMemory, 0, len(candidates))
		for _, row := range candidates {
			if row.Scope == storage.MemoryScopeProject && globalSafeMemoryKind(row.Kind) {
				promotable = append(promotable, row)
			}
		}
		for i := 0; i < len(promotable) && len(operations) < memoryConsolidationMaxOperations; i++ {
			if err := ctx.Err(); err != nil {
				return storage.MemoryPreview{}, err
			}
			leader := promotable[i]
			if used[leader.ID] {
				continue
			}
			group := []storage.ProjectMemory{leader}
			projects := map[string]struct{}{leader.ProjectID: {}}
			for j := i + 1; j < len(promotable); j++ {
				if err := ctx.Err(); err != nil {
					return storage.MemoryPreview{}, err
				}
				other := promotable[j]
				if used[other.ID] || other.Kind != leader.Kind || other.ProjectID == leader.ProjectID {
					continue
				}
				if _, ok := projects[other.ProjectID]; ok {
					continue
				}
				if memorySimilarity(leader.Content, other.Content) < memoryConsolidationPromoteThreshold || memoryConflict(leader.Content, other.Content) {
					continue
				}
				group = append(group, other)
				projects[other.ProjectID] = struct{}{}
			}
			if len(projects) < 2 {
				continue
			}
			target := chooseMemoryTarget(group)
			sources := make([]string, 0, len(group))
			befores := map[string]string{}
			for _, row := range group {
				used[row.ID] = true
				if row.ID != target.ID {
					sources = append(sources, row.ID)
					befores[row.ID] = row.Content
				}
			}
			add(storage.MemoryOperation{
				Type: storage.MemoryOperationPromote, MemoryID: target.ID,
				Before: target.Content, After: mergeMemoryContents(group), Reason: fmt.Sprintf("在 %d 个项目中重复出现，建议提升为全局记忆", len(projects)),
				SourceMemoryIDs: sources, SourceBefores: befores, Kind: target.Kind,
				Scope: storage.MemoryScopeGlobal, ProjectID: "",
			})
		}
	}

	// Greedy semantic merge groups within one scope/project. Pinned and
	// constraint rows are preferred as the surviving target.
	for i := 0; i < len(candidates) && len(operations) < memoryConsolidationMaxOperations; i++ {
		if err := ctx.Err(); err != nil {
			return storage.MemoryPreview{}, err
		}
		leader := candidates[i]
		if used[leader.ID] {
			continue
		}
		group := []storage.ProjectMemory{leader}
		for j := i + 1; j < len(candidates); j++ {
			if err := ctx.Err(); err != nil {
				return storage.MemoryPreview{}, err
			}
			other := candidates[j]
			if used[other.ID] || other.Scope != leader.Scope || other.ProjectID != leader.ProjectID || other.Kind != leader.Kind {
				continue
			}
			if memorySimilarity(leader.Content, other.Content) < memoryConsolidationMergeThreshold || memoryConflict(leader.Content, other.Content) {
				continue
			}
			group = append(group, other)
		}
		if len(group) < 2 {
			continue
		}
		target := chooseMemoryTarget(group)
		sources := make([]string, 0, len(group))
		befores := map[string]string{}
		for _, row := range group {
			used[row.ID] = true
			if row.ID != target.ID {
				sources = append(sources, row.ID)
				befores[row.ID] = row.Content
			}
		}
		add(storage.MemoryOperation{
			Type: storage.MemoryOperationMerge, MemoryID: target.ID,
			Before: target.Content, After: mergeMemoryContents(group), Reason: fmt.Sprintf("语义相似，合并 %d 条重复记忆", len(group)),
			SourceMemoryIDs: sources, SourceBefores: befores, Kind: target.Kind,
		})
	}

	now := c.now()
	for _, row := range candidates {
		if err := ctx.Err(); err != nil {
			return storage.MemoryPreview{}, err
		}
		if used[row.ID] || len(operations) >= memoryConsolidationMaxOperations {
			continue
		}
		if utf8.RuneCountInString(row.Content) > memoryConsolidationLongEntryRunes {
			after := compressMemoryContent(row.Content, 220)
			if after != row.Content {
				add(storage.MemoryOperation{
					Type: storage.MemoryOperationCompress, MemoryID: row.ID,
					Before: row.Content, After: after, Kind: row.Kind,
					Reason: fmt.Sprintf("长条目 %d 字，压缩为 %d 字", utf8.RuneCountInString(row.Content), utf8.RuneCountInString(after)),
				})
				used[row.ID] = true
			}
		}
	}
	for _, row := range candidates {
		if err := ctx.Err(); err != nil {
			return storage.MemoryPreview{}, err
		}
		if used[row.ID] || len(operations) >= memoryConsolidationMaxOperations {
			continue
		}
		if row.Pinned || row.Kind == storage.MemoryKindConstraint {
			continue
		}
		updatedAt, err := time.Parse(time.RFC3339Nano, row.UpdatedAt)
		if err != nil || now.Sub(updatedAt) < memoryConsolidationStaleAfter || row.HitCount != 0 || row.LastHitAt != "" {
			continue
		}
		add(storage.MemoryOperation{
			Type: storage.MemoryOperationArchive, MemoryID: row.ID,
			Before: row.Content, Reason: fmt.Sprintf("连续 %d 天零命中且未更新，建议软归档", int(now.Sub(updatedAt)/(24*time.Hour))),
		})
		used[row.ID] = true
	}
	return storage.MemoryPreview{Operations: operations}, nil
}

func globalSafeMemoryKind(kind string) bool {
	return kind == storage.MemoryKindPreference || kind == storage.MemoryKindConstraint || kind == storage.MemoryKindLesson
}

func chooseMemoryTarget(rows []storage.ProjectMemory) storage.ProjectMemory {
	target := rows[0]
	for _, row := range rows[1:] {
		if row.Pinned && !target.Pinned {
			target = row
			continue
		}
		if row.Pinned == target.Pinned {
			if memoryKindPriority(row.Kind) > memoryKindPriority(target.Kind) {
				target = row
				continue
			}
			if row.Kind == target.Kind && utf8.RuneCountInString(row.Content) > utf8.RuneCountInString(target.Content) {
				target = row
			}
		}
	}
	return target
}

var memorySemanticStopWords = map[string]bool{
	"the": true, "a": true, "an": true, "and": true, "or": true, "to": true, "of": true, "in": true,
	"on": true, "for": true, "with": true, "is": true, "are": true, "was": true, "were": true, "be": true,
	"what": true, "when": true, "where": true, "which": true, "who": true, "how": true, "why": true,
	"did": true, "do": true, "does": true, "we": true, "i": true, "you": true, "it": true, "this": true,
	"that": true, "these": true, "those": true, "from": true, "about": true,
}

func semanticTokens(text string) map[string]struct{} {
	tokens := map[string]struct{}{}
	for _, token := range history.Analyze(text).FTSTokens {
		token = strings.ToLower(strings.TrimSpace(token))
		if utf8.RuneCountInString(token) < 2 || memorySemanticStopWords[token] {
			continue
		}
		tokens[token] = struct{}{}
	}
	return tokens
}

func memorySimilarity(a, b string) float64 {
	a = strings.ToLower(strings.TrimSpace(a))
	b = strings.ToLower(strings.TrimSpace(b))
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	ta, tb := semanticTokens(a), semanticTokens(b)
	intersection := 0
	for token := range ta {
		if _, ok := tb[token]; ok {
			intersection++
		}
	}
	union := len(ta) + len(tb) - intersection
	if union == 0 {
		return 0
	}
	jaccard := float64(intersection) / float64(union)
	containment := 0.0
	if min(len(ta), len(tb)) > 0 {
		containment = float64(intersection) / float64(min(len(ta), len(tb)))
	}
	score := jaccard
	if containment > score {
		score = containment * 0.97
	}
	short, long := a, b
	if utf8.RuneCountInString(short) > utf8.RuneCountInString(long) {
		short, long = long, short
	}
	if utf8.RuneCountInString(short) >= 6 && strings.Contains(long, short) {
		score = 0.94
	}
	return score
}

func memoryConflict(a, b string) bool {
	extract := func(text string) map[string]struct{} {
		values := map[string]struct{}{}
		for _, exact := range history.Analyze(text).Exact {
			values[strings.ToLower(exact.Term)] = struct{}{}
		}
		return values
	}
	ea, eb := extract(a), extract(b)
	if len(ea) > 0 && len(eb) > 0 {
		for value := range ea {
			if _, ok := eb[value]; !ok {
				return true
			}
		}
		for value := range eb {
			if _, ok := ea[value]; !ok {
				return true
			}
		}
	}
	negations := func(text string) int {
		text = strings.ToLower(text)
		count := 0
		for _, marker := range []string{"不要", "禁止", "不能", "不许", "别再", "必须", "never", "not ", "no ", "must", "only", "不要"} {
			count += strings.Count(text, marker)
		}
		return count
	}
	return (negations(a) > 0) != (negations(b) > 0)
}

func mergeMemoryContents(rows []storage.ProjectMemory) string {
	parts := []string{}
	seen := map[string]struct{}{}
	for _, row := range rows {
		for _, part := range strings.Split(row.Content, "\n") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			key := strings.ToLower(strings.Join(strings.Fields(part), " "))
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			parts = append(parts, part)
		}
	}
	return compressMemoryContent(strings.Join(parts, "；"), 500)
}

func compressMemoryContent(content string, maxRunes int) string {
	content = strings.TrimSpace(content)
	if utf8.RuneCountInString(content) <= maxRunes {
		return content
	}
	segments := []string{}
	var current strings.Builder
	flush := func() {
		part := strings.TrimSpace(current.String())
		current.Reset()
		if part != "" {
			segments = append(segments, part)
		}
	}
	for _, r := range content {
		if strings.ContainsRune("。！？!?；;\n", r) {
			flush()
			continue
		}
		current.WriteRune(r)
	}
	flush()
	if len(segments) <= 1 {
		return clipMemoryRunes(content, maxRunes)
	}
	unique := make([]string, 0, len(segments))
	seen := map[string]struct{}{}
	for _, segment := range segments {
		key := strings.ToLower(strings.Join(strings.Fields(segment), " "))
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, segment)
	}
	// Keep early context and any clause carrying durable identifiers/rules.
	selected := []string{}
	if len(unique) > 0 {
		selected = append(selected, unique[0])
	}
	for _, segment := range unique[1:] {
		if memoryClauseImportant(segment) {
			selected = append(selected, segment)
		}
	}
	for _, segment := range unique {
		if len(selected) >= 4 {
			break
		}
		found := false
		for _, existing := range selected {
			if existing == segment {
				found = true
				break
			}
		}
		if !found {
			selected = append(selected, segment)
		}
	}
	return clipMemoryRunes(strings.Join(selected, "；"), maxRunes)
}

func memoryClauseImportant(segment string) bool {
	for _, exact := range history.Analyze(segment).Exact {
		if exact.Term != "" {
			return true
		}
	}
	lower := strings.ToLower(segment)
	for _, marker := range []string{"必须", "不要", "禁止", "默认", "约束", "must", "never", "default", "constraint"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func clipMemoryRunes(text string, maxRunes int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	if maxRunes <= 1 {
		return "…"
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}
