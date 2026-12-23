package agent

import (
	"context"
	"encoding/json"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/hooks"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/rules"
	"github.com/BrianOGG/cloud-harness/internal/runtime"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

type snapshot struct {
	RuleScope              *rules.Scope            `json:"rule_scope,omitempty"`
	ReasoningEffort        string                  `json:"reasoning_effort,omitempty"`
	ModelID                string                  `json:"model_id,omitempty"`
	Model                  string                  `json:"model,omitempty"`
	FallbackModel          string                  `json:"fallback_model,omitempty"`
	ProviderID             string                  `json:"provider_id,omitempty"`
	ExecutionProviderID    string                  `json:"execution_provider_id,omitempty"`
	ExecutionModel         string                  `json:"execution_model,omitempty"`
	ApprovalMode           string                  `json:"approval_mode,omitempty"`
	Messages               []provider.Message      `json:"messages"`
	Continuation           []domain.ResponseItem   `json:"continuation,omitempty"`
	ContProvider           string                  `json:"cont_provider,omitempty"`
	Observations           []runtime.Observation   `json:"observations,omitempty"`
	ToolRefs               map[string]string       `json:"tool_refs,omitempty"`
	SensitiveRead          bool                    `json:"sensitive_read,omitempty"`
	ObservedClassification security.Classification `json:"observed_classification,omitempty"`
	Reminded               bool                    `json:"reminded,omitempty"`
	PrefixN                int                     `json:"prefix_n,omitempty"`
	UserAt                 int                     `json:"user_at,omitempty"`
	RepoMapLoaded          bool                    `json:"repo_map_loaded,omitempty"`
	RepoMapText            string                  `json:"repo_map_text,omitempty"`
	WorkspaceSnapshots     workspaceSnapshotState  `json:"workspace_snapshots,omitempty"`
	Policy                 *security.Policy        `json:"policy,omitempty"`
	ApprovalReasons        map[string]string       `json:"approval_reasons,omitempty"`
	MCPSelected            []string                `json:"mcp_selected,omitempty"`
	PlanMode               bool                    `json:"plan_mode,omitempty"`
	GoalID                 string                  `json:"goal_id,omitempty"`
	Hooks                  *hooks.Config           `json:"hooks,omitempty"`
}

func (m *Manager) saveCheckpoint(ctx context.Context, run storage.Run, messages []provider.Message, continuation []domain.ResponseItem, contProvider string, st *loopState) error {
	return m.writeCheckpoint(ctx, run, messages, continuation, contProvider, st, false)
}

func (m *Manager) writeCheckpoint(ctx context.Context, run storage.Run, messages []provider.Message, continuation []domain.ResponseItem, contProvider string, st *loopState, initial bool) error {
	raw, err := marshalCheckpoint(messages, continuation, contProvider, st)
	if err != nil {
		return err
	}
	if initial {
		// Version zero keeps this fallback behind every existing checkpoint,
		// including when a caller uses a frozen clock for the whole run.
		return m.Store.SaveCheckpoint(ctx, run.ID, 0, raw, m.now())
	}
	current, err := m.Store.GetRun(ctx, run.ID)
	if err != nil {
		return err
	}
	return m.Store.SaveCheckpoint(ctx, run.ID, current.Version, raw, m.now())
}

func (m *Manager) loadCheckpoint(ctx context.Context, runID string) (snapshot, error) {
	raw, err := m.Store.LatestCheckpoint(ctx, runID)
	if err != nil {
		return snapshot{}, err
	}
	var snap snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return snapshot{}, err
	}
	return snap, nil
}

func marshalCheckpoint(messages []provider.Message, continuation []domain.ResponseItem, contProvider string, st *loopState) ([]byte, error) {
	snap := snapshot{Messages: messages, Continuation: continuation, ContProvider: contProvider}
	if st != nil {
		snap.RuleScope = st.ruleScope
		snap.ModelID = st.modelID
		snap.Model = st.model
		snap.FallbackModel = st.fallbackModel
		snap.ProviderID = st.providerID
		snap.ExecutionProviderID = st.executionProviderID
		snap.ExecutionModel = st.executionModel
		snap.ApprovalMode = st.approvalMode
		snap.ReasoningEffort = st.reasoningEffort
		snap.Observations = st.obs
		if len(st.toolRefs) > 0 {
			snap.ToolRefs = make(map[string]string, len(st.toolRefs))
			for k, v := range st.toolRefs {
				snap.ToolRefs[k] = v
			}
		}
		snap.SensitiveRead = st.sensitive
		snap.ObservedClassification = st.dataClassification()
		snap.Reminded = st.reminded
		snap.PrefixN = st.prefixN
		snap.UserAt = st.userAt
		snap.RepoMapLoaded = st.repoMapLoaded
		snap.RepoMapText = st.repoMapText
		snap.WorkspaceSnapshots = st.snapshots
		snap.Policy = st.policy
		if len(st.approvalReasons) > 0 {
			snap.ApprovalReasons = make(map[string]string, len(st.approvalReasons))
			for k, v := range st.approvalReasons {
				snap.ApprovalReasons[k] = v
			}
		}
		snap.MCPSelected = st.mcpSelected
		snap.PlanMode = st.planTools != nil
		snap.GoalID = st.goalID
		if st.hooks != nil {
			snap.Hooks = st.hooks.Config
		}
	}
	return json.Marshal(snap)
}
