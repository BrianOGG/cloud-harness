package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
	contextpkg "github.com/BrianOGG/cloud-harness/internal/context"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/hooks"
	"github.com/BrianOGG/cloud-harness/internal/imageinput"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/rules"
	"github.com/BrianOGG/cloud-harness/internal/runtime"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/tools"
	"github.com/BrianOGG/cloud-harness/internal/trace"
)

type sessionKeyType struct{}
type activeManagerKey struct{}

var sessionKey sessionKeyType

func withActiveManager(ctx context.Context, m *Manager) context.Context {
	if m == nil {
		return ctx
	}
	return context.WithValue(ctx, activeManagerKey{}, m)
}

func (m *Manager) activeManager(ctx context.Context) *Manager {
	if ctx != nil {
		if active, ok := ctx.Value(activeManagerKey{}).(*Manager); ok && active != nil {
			return active
		}
	}
	return m
}

const (
	maxPlanBytes            = 32 * 1024
	maxToolMessageBytes     = 32 << 10
	maxRetrieveMessageBytes = 64 << 10
)

func executeUpdatePlan(_ context.Context, args json.RawMessage) (json.RawMessage, error) {
	var body struct {
		Plan string `json:"plan"`
	}
	if err := json.Unmarshal(args, &body); err != nil {
		return nil, domain.E(domain.CodeInvalidArgument, "update_plan requires a string plan")
	}
	if strings.TrimSpace(body.Plan) == "" {
		return nil, domain.E(domain.CodeInvalidArgument, "plan must not be empty")
	}
	if len(body.Plan) > maxPlanBytes {
		return nil, domain.E(domain.CodeInvalidArgument, "plan exceeds 32KiB limit")
	}
	return json.Marshal(map[string]any{
		"accepted": true,
		"bytes":    len(body.Plan),
	})
}

func (m *Manager) ensureTools() {
	if m.Broker == nil {
		return
	}
	m.registerBotTools()
	if m.Workspace != "" {
		_ = tools.EnsureLocal(m.Broker, m.Workspace)
	} else if !m.Broker.Has("edit_file") || !m.Broker.Has("list_dir") || !m.Broker.Has("list_files") || !m.Broker.Has("grep") || !m.Broker.Has("git_status") || !m.Broker.Has("git_diff") || !m.Broker.Has("git_log") {
		_ = tools.EnsureLocal(m.Broker, ".")
	}
	if m.Browser != nil {
		tools.EnsureBrowser(m.Broker, m.Browser)
	}
	if !m.Broker.Has(searchMCPName) {
		_ = m.Broker.Register(searchMCPSpec())
	}
	if !m.Broker.Has(tools.ToolAskOracle) {
		_ = m.Broker.Register(tools.AskOracleSpec())
	}
	if !m.Broker.Has("update_plan") {
		_ = m.Broker.Register(tools.Spec{
			Name: "update_plan", Description: "Replace the current run plan (non-empty string, max 32 KiB).",
			Required: []string{"plan"}, Readonly: true, Idempotent: true, SideEffectClass: "none",
			Parameters: json.RawMessage(`{"type":"object","properties":{"plan":{"type":"string"}},"required":["plan"],"additionalProperties":false}`),
			Execute:    executeUpdatePlan,
		})
	}
	if !m.Broker.Has(tools.LoadSkillName) {
		_ = m.Broker.Register(tools.LoadSkillSpecFunc(func(ctx context.Context) string {
			return m.activeManager(ctx).Workspace
		}))
	}
	if !m.Broker.Has("retrieve_resource") {
		_ = m.Broker.Register(tools.Spec{
			Name: "retrieve_resource", Description: "Load one history row by id at summary, excerpt, or verbatim precision.",
			Required: []string{"id"}, Readonly: true, Idempotent: true, SideEffectClass: "none",
			Parameters: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"},"precision":{"type":"string"}},"required":["id"],"additionalProperties":false}`),
			Execute: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
				mgr := m.activeManager(ctx)
				session, _ := ctx.Value(sessionKey).(string)
				var body struct {
					ID        string `json:"id"`
					Precision string `json:"precision"`
				}
				if err := json.Unmarshal(args, &body); err != nil || body.ID == "" {
					return nil, domain.E(domain.CodeInvalidArgument, "id is required")
				}
				doc, err := mgr.Store.GetHistory(ctx, body.ID)
				if err != nil {
					return nil, err
				}
				if doc.SessionID != session && (mgr.Depth > 0 || BotTopic(session) || BotTopic(doc.SessionID) || BotJob(session)) {
					return nil, domain.E(domain.CodeAuthDenied, "history row is outside this session")
				}
				return json.Marshal(map[string]string{
					"id": doc.SourceID, "session_id": doc.SessionID, "precision": body.Precision, "text": contextpkg.Present(doc.RawText, body.Precision),
				})
			},
		})
	}
	if !m.Broker.Has("retrieve_history") {
		_ = m.Broker.Register(tools.Spec{
			Name: "retrieve_history", Description: "Search conversation history across the current session (default), the current project, or all sessions.",
			Required: []string{"query"}, Readonly: true, Idempotent: true, SideEffectClass: "none",
			Parameters: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"Keywords, identifiers, or paths to search."},"scope":{"type":"string","enum":["session","project","all"],"description":"Search scope: session (default), project (all sessions in this workspace), or all (cross-project)."}},"required":["query"],"additionalProperties":false}`),
			Execute: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
				mgr := m.activeManager(ctx)
				session, _ := ctx.Value(sessionKey).(string)
				if session == "" || mgr.Store == nil {
					return nil, domain.E(domain.CodeToolError, "history is unavailable")
				}
				var body struct {
					Query string `json:"query"`
					Scope string `json:"scope"`
				}
				if err := json.Unmarshal(args, &body); err != nil {
					return nil, domain.E(domain.CodeInvalidArgument, "query is required")
				}
				if BotTopic(session) && body.Scope != "" && body.Scope != "session" && mgr.Depth == 0 {
					runID, _ := ctx.Value(runKey).(string)
					hits, err := mgr.Store.SearchBotTopics(ctx, runID, body.Query)
					if err != nil {
						return nil, err
					}
					return json.Marshal(hits)
				}
				if BotJob(session) || BotTopic(session) {
					body.Scope = "session"
				}
				hits, err := mgr.Store.SearchHistoryByScope(ctx, body.Scope, session, mgr.currentProjectID(ctx), body.Query, 10)
				if err != nil {
					return nil, err
				}
				return json.Marshal(hits)
			},
		})
	}
	if !m.Broker.Has(domain.ToolSaveMemory) {
		_ = m.Broker.Register(tools.Spec{
			Name:        domain.ToolSaveMemory,
			Description: "Persist, update, or delete a durable long-term memory. Use scope='global' for cross-project user preferences, constraints, and habits; use scope='project' for workspace-specific facts, decisions, or lessons. Never store secrets or credentials.",
			Readonly:    true, Idempotent: true, SideEffectClass: "none",
			Parameters: json.RawMessage(`{"type":"object","properties":{"op":{"type":"string","enum":["add","update","delete"],"description":"Operation to perform (default: add)."},"scope":{"type":"string","enum":["global","project"],"description":"Memory scope: global applies across all projects; project applies only to the current workspace."},"kind":{"type":"string","enum":["preference","constraint","fact","decision","lesson"],"description":"Category of memory."},"content":{"type":"string","description":"Concise durable memory statement (1 to 500 characters). Required for add and update."},"id":{"type":"string","description":"Existing memory id. Required for update and delete."},"pinned":{"type":"boolean","description":"Pin high-priority constraints or preferences so they are always injected first."}},"additionalProperties":false}`),
			Execute: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
				return m.activeManager(ctx).executeSaveMemory(ctx, args)
			},
		})
	}
	if !m.Broker.Has(domain.ToolPoll) {
		_ = m.Broker.Register(tools.Spec{
			Name: domain.ToolPoll, Description: "Poll a readonly tool until a JSON field matches or the attempt cap is hit.",
			Required: []string{"target_tool", "until", "max_attempts"}, Readonly: true, Idempotent: true, SideEffectClass: "none",
			Parameters: json.RawMessage(`{"type":"object","properties":{"target_tool":{"type":"string"},"target_args":{"type":"object"},"until":{"type":"object"},"interval_seconds":{"type":"number"},"max_attempts":{"type":"number"},"timeout_seconds":{"type":"number"}},"required":["target_tool","until","max_attempts"],"additionalProperties":false}`),
			Execute: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
				return m.activeManager(ctx).executePoll(ctx, args)
			},
		})
	}
	if !m.Broker.Has(domain.ToolExecuteProgram) {
		_ = m.Broker.Register(tools.Spec{
			Name: domain.ToolExecuteProgram, Description: "Run a pre-authorized Starlark script. The script cannot request new permissions.",
			Required: []string{"script", "allow"}, Readonly: true, Idempotent: false, SideEffectClass: "none",
			Parameters: json.RawMessage(`{"type":"object","properties":{"script":{"type":"string"},"allow":{"type":"array","items":{"type":"string"}},"confirm_side_effects":{"type":"array","items":{"type":"string"}}},"required":["script","allow"],"additionalProperties":false}`),
			Execute: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
				return m.activeManager(ctx).executeProgram(ctx, args)
			},
		})
	}
	if !m.Broker.Has(domain.ToolDelegateTask) {
		_ = m.Broker.Register(tools.Spec{
			Name: domain.ToolDelegateTask, Description: "Run a child task with its own trace, checkpoint, and budget. Optionally select an agent: built-in explorer or reviewer, or a workspace definition in .agents/agents/*.md.",
			Required: []string{"goal"}, Readonly: true, Idempotent: false, SideEffectClass: "none",
			Parameters: json.RawMessage(`{"type":"object","properties":{"goal":{"type":"string"},"agent":{"type":"string","description":"Optional child-agent definition name."},"relevant_context":{"type":"string"},"success_criteria":{"type":"string","description":"Natural-language conditions for the subtask to count as done."},"output_contract":{"type":"string","description":"Expected output shape or format."},"allowed_tools":{"type":"array","items":{"type":"string"}},"max_model_calls":{"type":"number"},"max_tool_calls":{"type":"number"}},"required":["goal"],"additionalProperties":false}`),
			Execute: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
				return m.activeManager(ctx).executeDelegate(ctx, args)
			},
		})
	}
	m.registerGoalTools()
	if !m.Broker.Has(domain.ToolFinishTurn) {
		_ = m.Broker.Register(tools.Spec{
			Name:            domain.ToolFinishTurn,
			Description:     "End the current turn with a final answer, turn summary, and structured memory updates. Must be the only tool call in the response.",
			Required:        []string{"final_answer"},
			Readonly:        true,
			Idempotent:      true,
			SideEffectClass: "none",
			Parameters:      json.RawMessage(`{"type":"object","properties":{"final_answer":{"type":"string","description":"User-visible final response for this turn."},"turn_summary":{"type":"string","description":"Concise summary of the turn."},"memory_delta":{"type":"array","description":"Structured session memory updates from this turn.","items":{"type":"object","properties":{"op":{"type":"string","description":"Memory operation: ADD, UPDATE, DELETE, or NOOP."},"section":{"type":"string","description":"Memory section: facts, decisions, pending, references, goal, or progress."},"id":{"type":"string","description":"Entry identifier for facts or decisions."},"text":{"type":"string","description":"Statement or value to store."},"fact":{"type":"string","description":"Shorthand text when adding a fact."},"reason":{"type":"string","description":"Rationale when recording a decision."},"source":{"type":"string","description":"Source turn, invocation, or document id."}},"required":["op"],"additionalProperties":false}},"source_refs":{"type":"array","description":"Source identifiers referenced in this turn.","items":{"type":"string"}}},"required":["final_answer"],"additionalProperties":false}`),
		})
	}
	if !m.Broker.Has(domain.ToolAskUser) {
		_ = m.Broker.Register(tools.Spec{
			Name:            domain.ToolAskUser,
			Description:     "Pause the run and ask the user a question when a decision is needed from the user. Must be the only tool call in the response.",
			Required:        []string{"question"},
			Readonly:        true,
			Idempotent:      true,
			SideEffectClass: "none",
			Parameters:      json.RawMessage(`{"type":"object","properties":{"question":{"type":"string","description":"Question to ask the user."}},"required":["question"],"additionalProperties":false}`),
		})
	}
}

type loopState struct {
	botSession          string
	responseItems       []domain.ResponseItem
	ruleScope           *rules.Scope
	modelID             string
	model               string
	fallbackModel       string
	providerID          string
	executionProviderID string
	executionModel      string
	approvalMode        string
	reasoningEffort     string
	// summaryOff stops summary attempts for this stretch of the run after one
	// fails, so a broken summary model costs one model call, not one per step.
	summaryOff             bool
	sensitive              bool
	observedClassification security.Classification
	reminded               bool
	obs                    []runtime.Observation
	versions               map[string]int
	toolRefs               map[string]string
	prefixN                int
	userAt                 int
	repoMapLoaded          bool
	repoMapText            string
	snapshots              workspaceSnapshotState
	policy                 *security.Policy
	policyRecorded         map[string]bool
	policyDenials          map[string]string
	approvalReasons        map[string]string
	planTools              planToolRegistry
	goalID                 string
	mcpSelected            []string
	policyErr              error
	toolImages             map[string][]provider.Image
	hooks                  *hooks.Engine
	hookPre                map[string]bool
	hookDenials            map[string]*domain.Error
	hookErr                error
}

func (st *loopState) observe(class security.Classification) {
	if st == nil {
		return
	}
	st.observedClassification = security.HighestClassification(st.observedClassification, class)
}

func (st *loopState) dataClassification() security.Classification {
	if st == nil {
		return security.ClassPublic
	}
	observed := st.observedClassification
	if observed == "" {
		observed = security.ClassPublic
	}
	if st.sensitive {
		observed = security.HighestClassification(observed, security.ClassSensitive)
	}
	return security.HighestClassification(observed)
}

func (st *loopState) setToolRef(providerCallID, invID string) {
	if providerCallID == "" || invID == "" {
		return
	}
	if st.toolRefs == nil {
		st.toolRefs = map[string]string{}
	}
	st.toolRefs[providerCallID] = invID
}

func (st *loopState) version(id string) int {
	if st.versions == nil {
		st.versions = map[string]int{}
	}
	if v, ok := st.versions[id]; ok && v > 0 {
		return v
	}
	return 1
}

func (st *loopState) setVersion(id string, v int) {
	if st.versions == nil {
		st.versions = map[string]int{}
	}
	st.versions[id] = v
}

func (m *Manager) loopFrom(ctx context.Context, run storage.Run, leaseVersion int64, messages []provider.Message, continuation []domain.ResponseItem, contProvider string, st *loopState) (storage.Run, error) {
	if st == nil {
		st = &loopState{}
	}
	ctx = withActiveManager(ctx, m)
	st.botSession = run.SessionID
	ctx = m.withRunDurationGuard(ctx, run.ID)
	ctx, err := m.withModelRouting(ctx)
	if err != nil {
		return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
	}
	model := providerFromContext(ctx, m.Provider)
	var profiled *provider.ProfileProvider
	reloadExecutor := true
	// A consultation can switch the planner and executor's shared profile.
	ctx = m.withOracle(ctx, run.ID, leaseVersion, func() { reloadExecutor = true })
	if hasImages(messages) {
		if !provider.SupportsModelImages(providerFromContext(ctx, m.Provider), st.model) {
			return m.finish(ctx, run, domain.EventFatal, "", domain.E(domain.CodeProviderConfig, "configured provider/model does not support image input"))
		}
		for i := range messages {
			for j := range messages[i].Images {
				if len(messages[i].Images[j].Data) > 0 {
					continue
				}
				ref := messages[i].Images[j]
				if ref.Uploaded {
					data, err := m.Store.RunImage(ctx, run.ID, ref.SHA256)
					if err != nil {
						return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
					}
					image, err := imageinput.Upload(data)
					if err != nil || image.SHA256 != ref.SHA256 {
						return m.finish(ctx, run, domain.EventFatal, "", domain.E(domain.CodeInvalidArgument, "stored image is invalid"))
					}
					messages[i].Images[j] = image
					continue
				}
				images, err := imageinput.Reload([]provider.Image{ref})
				if err != nil {
					return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
				}
				messages[i].Images[j] = images[0]
			}
		}
	}
	stopHeartbeat := m.startLeaseHeartbeat(ctx, run.ID, leaseVersion)
	defer stopHeartbeat()
	corrections := 0
	for {
		if err := ctx.Err(); err != nil {
			current, gerr := m.Store.GetRun(context.WithoutCancel(ctx), run.ID)
			if gerr == nil && (current.Status == domain.RunCancelled || current.Status == domain.RunCompleted || current.Status == domain.RunFailed) {
				return current, nil
			}
			return m.finish(context.WithoutCancel(ctx), run, domain.EventCancel, "", domain.E(domain.CodeCancelled, "run cancelled"))
		}
		if err := m.Store.HeartbeatLease(ctx, run.ID, m.owner(), leaseVersion, m.now(), m.now().Add(m.leaseFor())); err != nil {
			return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
		}
		if err := m.requireRunDuration(ctx, run.ID); err != nil {
			if isDurationBudgetErr(err) {
				return m.waitForDurationBudget(ctx, run, err, messages, continuation, contProvider, st)
			}
			return storage.Run{}, err
		}
		if reloadExecutor {
			profiled, err = m.profiledModel(ctx, run.ID, leaseVersion, config.RoleExecutor)
			if err != nil {
				if ctx.Err() != nil {
					return m.Cancel(context.WithoutCancel(ctx), run.ID)
				}
				return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
			}
			if profiled != nil {
				// Keep custom, child and legacy checkpoint instructions verbatim.
				if m.System == "" && len(messages) > 0 && messages[0].Role == "system" && strings.HasPrefix(messages[0].Content, defaultIdentity) {
					profiled.SystemForModel = func(model string) string {
						return sessionSystem(model) + m.botInstructions(run.SessionID)
					}
				}
				model = profiled
			}
			st.executionProviderID, st.executionModel = st.providerID, st.model
			if profiled != nil {
				st.executionModel = profiled.Model
				if selected, _ := ctx.Value(runModelKey{}).(string); selected == "" {
					routing, _ := ctx.Value(modelRoutingKey{}).(config.ModelRouting)
					if _, profile, ok := routing.Profile(config.RoleExecutor); ok && profile.ProviderID != "" {
						st.executionProviderID = profile.ProviderID
					}
				}
			}
			reloadExecutor = false
		}
		repeatThreshold := m.repeatWarningThreshold()
		if runtime.NeedsRepeatReminderWithThreshold(st.obs, repeatThreshold) && !st.reminded {
			messages = append(messages, provider.Message{Role: "user", Content: runtime.RepeatReminderForThreshold(repeatThreshold)})
			st.reminded = true
		}
		steered, err := m.applySteering(ctx, run, leaseVersion, &messages, st)
		if err != nil {
			return storage.Run{}, err
		}
		if steered {
			continuation, contProvider = nil, ""
		}
		beforePrefix := ""
		if st.prefixN > 0 && st.prefixN <= len(messages) {
			beforePrefix = contextpkg.PrefixHash(toContext(messages[:st.prefixN]))
		}
		// Compaction comes before this step's charge: a summary is a model
		// call of its own, and the step must not run on a budget it used up.
		compacted, err := m.compactContext(ctx, run, leaseVersion, messages, st)
		if err != nil {
			if isDurationBudgetErr(err) {
				return m.waitForDurationBudget(ctx, run, err, messages, continuation, contProvider, st)
			}
			if cause := asDomain(err); cause.LimitKind == goalTokenLimit {
				return m.finish(ctx, run, domain.EventFatal, "", cause)
			}
			return m.finishWithCheckpoint(ctx, run, domain.EventBudgetExhausted, "", asDomain(err), messages, continuation, contProvider, st)
		}
		messages = compacted
		if err := m.Store.RequireLease(ctx, run.ID, m.owner(), leaseVersion, m.now()); err != nil {
			return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
		}
		if err := m.Store.Charge(ctx, run.ID, domain.ChargeModel, 1); err != nil {
			if !domain.IsCode(err, domain.CodeBudget) {
				return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
			}
			return m.finishWithCheckpoint(ctx, run, domain.EventBudgetExhausted, "", asDomain(err), messages, continuation, contProvider, st)
		}
		var prefix []provider.Message
		if st.prefixN > 0 && st.prefixN <= len(messages) {
			prefix = append([]provider.Message(nil), messages[:st.prefixN]...)
			if got := contextpkg.PrefixHash(toContext(prefix)); beforePrefix != "" && got != beforePrefix {
				continuation = nil
				contProvider = ""
			}
		}
		requestMessages := m.withRepoMap(ctx, run, messages, st)
		started := time.Now()
		resp, err := m.completeRunModel(ctx, run.ID, model, provider.Request{
			Model:           m.Model,
			ReasoningEffort: st.reasoningEffort,
			OnReasoningFallback: func(ev provider.ReasoningFallbackEvent) {
				_ = m.event(ctx, run.ID, provider.ReasoningFallbackEventType, ev)
			},
			Messages:             requestMessages,
			Prefix:               prefix,
			Tools:                m.offerMCPTools(st),
			Continuation:         continuation,
			ContinuationProvider: contProvider,
			OnDelta:              m.deltaSink(run.ID),
		})
		m.endDeltas(run.ID, err == nil)
		usage := m.annotateUsage(model, m.Model, resp)
		if err == nil && usage.Model != "" {
			// Complete may have switched a profiled provider to its backup.
			st.executionModel = usage.Model
		}
		if usage.LatencyMS == 0 {
			usage.LatencyMS = time.Since(started).Milliseconds()
		}
		// Tokens a failed call reported are spent too.
		m.chargeUsage(ctx, run.ID, usage)
		if err != nil {
			m.recordFailedUsage(ctx, run.ID, resp, usage)
			if cause := asDomain(err); cause.LimitKind == goalTokenLimit {
				return m.finish(ctx, run, domain.EventFatal, "", cause)
			}
			if isDurationBudgetErr(err) {
				return m.waitForDurationBudget(ctx, run, err, messages, continuation, contProvider, st)
			}
			if profiled != nil {
				if ctx.Err() != nil {
					return m.Cancel(context.WithoutCancel(ctx), run.ID)
				}
				if domain.IsCode(err, domain.CodeBudget) {
					return m.finishWithCheckpoint(ctx, run, domain.EventBudgetExhausted, "", asDomain(err), messages, continuation, contProvider, st)
				}
			}
			return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
		}
		if err := m.Store.HeartbeatLease(ctx, run.ID, m.owner(), leaseVersion, m.now(), m.now().Add(m.leaseFor())); err != nil {
			return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
		}
		visible, blob, err := domain.SplitForStorage(resp)
		if err != nil {
			return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
		}
		batch, planErr := domain.PlanBatch(run.ID, resp, domain.NewID)
		responseID := domain.NewID("rsp_")
		if err := m.Store.SaveModelResponse(ctx, storage.StoredResponse{
			ID: responseID, RunID: run.ID, Provider: resp.Provider, ProviderResponseID: resp.ProviderResponseID,
			Complete: resp.Complete, Usage: usage, Items: visible, Opaque: blob, Action: batch.Action, CreatedAt: m.now(),
		}); err != nil {
			return storage.Run{}, err
		}
		st.responseItems = resp.Items
		if text := domain.IndexableText(resp.Items); batch.Action != domain.ActionAnswer && text != "" && !domain.ContainsOpaqueBytes([]byte(text), resp.Items) {
			m.indexDoc(ctx, responseID, run.SessionID, text, "model")
		}
		event := map[string]any{
			"response_id": responseID, "provider": resp.Provider, "model": usage.Model, "action": batch.Action,
			"prefix_hash":  contextpkg.PrefixHash(toContext(prefix)),
			"input_tokens": usage.InputTokens, "cached_input_tokens": usage.CachedInputTokens,
			"output_tokens": usage.OutputTokens, "latency_ms": usage.LatencyMS,
			"cost_usd": usage.CostUSD, "cost_known": usage.CostKnown,
		}
		if usage.CacheReported {
			event["cache_creation_input_tokens"] = usage.CacheCreationInputTokens
		}
		if usage.ReasoningReported {
			event["reasoning_tokens"] = usage.ReasoningTokens
		}
		if err := m.event(ctx, run.ID, "model.completed", event); err != nil {
			return storage.Run{}, err
		}
		// A correction typed while this request was streaming supersedes the
		// proposed action before any invocation, grant or final answer commits.
		steered, err = m.applySteering(ctx, run, leaseVersion, &messages, st)
		if err != nil {
			return storage.Run{}, err
		}
		if steered {
			continuation, contProvider = nil, ""
			continue
		}
		// Let the model see newly applicable instructions before the proposed
		// batch can write files or enter an approval wait. No call was dispatched.
		if st.ruleScope != nil && planErr == nil && resp.Complete {
			if paths := m.ruleTargets(batch, st); len(paths) > 0 {
				oldPrefix := st.prefixN
				messages = m.injectProjectRules(ctx, run, messages, st, paths)
				if st.prefixN != oldPrefix {
					_ = m.event(ctx, run.ID, "rules.replan", map[string]string{"response_id": responseID})
					continuation, contProvider = nil, ""
					continue
				}
			}
		}
		stored := storage.StoredBatch{
			ID: batch.ID, ModelResponseID: responseID, RunID: run.ID,
			Status: batch.Status, Action: batch.Action, Invocations: batch.Invocations,
			ProtocolError: batch.ProtocolError,
		}
		if len(batch.Invocations) > 0 || batch.Status == domain.BatchProtocolError {
			if err := m.Store.SaveBatch(ctx, stored); err != nil {
				return storage.Run{}, err
			}
		}
		if planErr != nil || !resp.Complete {
			corrections++
			if corrections > 1 || !resp.Complete {
				cause := asDomain(planErr)
				if cause == nil {
					cause = domain.E(domain.CodeProtocol, "incomplete response was not dispatched")
				}
				return m.finish(ctx, run, domain.EventFatal, "", cause)
			}
			messages = append(messages, provider.Message{Role: "user", Content: "The previous tool call was rejected before execution: " + planErr.Error() + ". Choose a valid action. Do not repeat a mixed control call."})
			continuation = nil
			contProvider = ""
			continue
		}
		corrections = 0
		if batch.Action == domain.ActionAnswer && batch.Status == domain.BatchComplete {
			return m.commitAnswer(ctx, run, resp, batch, responseID, messages, st)
		}
		if batch.Action == domain.ActionAskUser && len(batch.Invocations) == 1 {
			if err := batch.BeginUserWait(batch.Invocations[0].ID); err != nil {
				return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
			}
			stored.Status = batch.Status
			stored.Invocations = batch.Invocations
			if err := m.Store.UpdateBatch(ctx, stored); err != nil {
				return storage.Run{}, err
			}
			return m.finishWithCheckpoint(ctx, run, domain.EventAskUser, "", nil, messages, resp.Items, resp.Provider, st)
		}
		driveErr := m.driveDelegates(ctx, run, &batch, st)
		persist := ctx
		if ctx.Err() != nil {
			persist = context.WithoutCancel(ctx)
			if current, err := m.Store.GetRun(persist, run.ID); err == nil && domain.TerminalRun(current.Status) {
				return current, nil
			}
		}
		if isDurationBudgetErr(driveErr) {
			return m.waitForDurationBudget(ctx, run, driveErr, messages, nil, "", st)
		}
		if errors.Is(driveErr, domain.ErrChildWaiting) {
			stored.Status = batch.Status
			stored.Action = batch.Action
			stored.Invocations = batch.Invocations
			if err := m.Store.UpdateBatch(persist, stored); err != nil {
				return storage.Run{}, err
			}
			if err := m.syncChildCompletions(persist, run.ID); err != nil {
				return storage.Run{}, err
			}
			ready, err := m.childWaitReady(persist, run.ID)
			if err != nil {
				return storage.Run{}, err
			}
			if !ready {
				if err := m.batchEvent(persist, run.ID, batch); err != nil {
					return storage.Run{}, err
				}
				return m.waitForChildCheckpoint(persist, run, messages, resp.Items, resp.Provider, st)
			}
			// A child was resumed while the original parent execution was
			// unwinding. Consume the now-complete batch here instead of losing
			// the wakeup or creating a second parent lease holder.
			batches, err := m.Store.LoadBatches(persist, run.ID)
			if err != nil || len(batches) == 0 {
				return storage.Run{}, err
			}
			latest := batches[len(batches)-1]
			batch = domain.Batch{ID: latest.ID, RunID: latest.RunID, Action: latest.Action, Status: latest.Status, Invocations: latest.Invocations}
			stored = latest
			for _, inv := range batch.Invocations {
				st.setVersion(inv.ID, inv.Version)
			}
			if err := m.resumeInlineParent(persist, run.ID); err != nil {
				return storage.Run{}, err
			}
		}
		if driveErr != nil && !errors.Is(driveErr, domain.ErrUnknownOutcome) && !errors.Is(driveErr, domain.ErrChildWaiting) && batch.Status != domain.BatchProtocolError && ctx.Err() == nil {
			return m.finish(ctx, run, domain.EventFatal, "", asDomain(driveErr))
		} else if errors.Is(driveErr, domain.ErrUnknownOutcome) {
			if err := m.saveCheckpoint(persist, run, messages, resp.Items, resp.Provider, st); err != nil {
				return storage.Run{}, err
			}
			current, gerr := m.Store.GetRun(persist, run.ID)
			if gerr != nil {
				return storage.Run{}, gerr
			}
			if current.Status == domain.RunWaiting && current.WaitReason == domain.WaitChild {
				return m.finishWithCheckpoint(persist, current, domain.EventNeedsReconcile, "", domain.E(domain.CodeConflict, "a tool result is unknown and was not replayed"), messages, resp.Items, resp.Provider, st)
			}
			return current, nil
		}
		stored.Status = batch.Status
		stored.Action = batch.Action
		stored.Invocations = batch.Invocations
		if len(batch.Invocations) > 0 {
			if err := m.Store.UpdateBatch(persist, stored); err != nil {
				return storage.Run{}, err
			}
		}
		if ctx.Err() != nil {
			return m.finishCancelled(persist, run)
		}
		if durationErr := batchDurationBudgetError(batch); durationErr != nil {
			return m.waitForDurationBudget(ctx, run, durationErr, messages, nil, "", st)
		}
		if err := m.batchEvent(ctx, run.ID, batch); err != nil {
			return storage.Run{}, err
		}
		switch batch.Status {
		case domain.BatchWaitingApproval:
			if err := m.recordPendingApproval(ctx, run, batch); err != nil {
				return storage.Run{}, err
			}
			return m.finishWithCheckpoint(ctx, run, domain.EventApproval, "", nil, messages, resp.Items, resp.Provider, st)
		case domain.BatchNeedsReconciliation:
			return m.finishWithCheckpoint(ctx, run, domain.EventNeedsReconcile, "", domain.E(domain.CodeConflict, "a tool result is unknown and was not replayed"), messages, resp.Items, resp.Provider, st)
		}
		messages = append(messages, assistantMessage(resp))
		messages = append(messages, toolResultMessages(batch, st, provider.SupportsModelImages(model, st.model))...)
		if m.failOnToolBudget {
			for _, inv := range batch.Invocations {
				if inv.Result != nil && inv.Result.Error != nil && inv.Result.Error.Code == domain.CodeBudget {
					return m.finishWithCheckpoint(ctx, run, domain.EventBudgetExhausted, "", inv.Result.Error, messages, resp.Items, resp.Provider, st)
				}
			}
		}
		continuation = resp.Items
		contProvider = resp.Provider
	}
}

func hasImages(messages []provider.Message) bool {
	for _, message := range messages {
		if len(message.Images) > 0 {
			return true
		}
	}
	return false
}

func (m *Manager) commitAnswer(ctx context.Context, run storage.Run, resp domain.ModelResponse, batch domain.Batch, responseID string, messages []provider.Message, st *loopState) (storage.Run, error) {
	answer := resp.Text()
	summary := ""
	refs := "[]"
	var deltas []contextpkg.Delta
	syncSummary := false
	if len(batch.Invocations) == 1 && batch.Invocations[0].Name == domain.ToolFinishTurn {
		syncSummary = true
		answer = jsonString(batch.Invocations[0].Arguments, "final_answer")
		summary = jsonString(batch.Invocations[0].Arguments, "turn_summary")
		if raw := jsonField(batch.Invocations[0].Arguments, "source_refs"); len(raw) > 0 {
			refs = string(raw)
		}
		if raw := jsonField(batch.Invocations[0].Arguments, "memory_delta"); len(raw) > 0 {
			parsed, err := contextpkg.ParseDeltas(raw)
			if err != nil {
				return m.finish(ctx, run, domain.EventFatal, "", asDomain(err))
			}
			deltas = parsed
		}
	}
	finishCtx := storage.WithProvisionalAnswer(ctx, run.ID, responseID)
	var finished storage.Run
	var err error
	if st != nil && st.goalID != "" {
		// The initial checkpoint may precede sensitive reads or a change of
		// execution model. Preserve the actual routing alongside completion
		// before letting the independent goal worker read the run.
		finished, err = m.finishWithCheckpoint(finishCtx, run, domain.EventFinalAnswer, answer, nil, messages, nil, "", st)
	} else {
		finished, err = m.finish(finishCtx, run, domain.EventFinalAnswer, answer, nil)
	}
	if err != nil || finished.Status != domain.RunCompleted {
		return finished, err
	}
	answer = finished.FinalAnswer
	if text := domain.IndexableText(resp.Items); text != "" && !domain.ContainsOpaqueBytes([]byte(text), resp.Items) {
		m.indexDoc(ctx, responseID, run.SessionID, text, "model")
	}
	if answer != "" && !domain.ContainsOpaqueBytes([]byte(answer), resp.Items) {
		m.indexDoc(ctx, "ans_"+run.TurnID, run.SessionID, answer, "answer")
	}
	if syncSummary {
		if strings.TrimSpace(summary) == "" {
			summary = generatedSummary(answer)
		}
		summaryErr := m.persistSummary(ctx, finished, summary, refs, deltas)
		m.scheduleMemoryReflection(ctx, finished, answer)
		m.scheduleAutoCompaction(ctx, finished)
		m.maybeScheduleMemoryConsolidation(ctx, finished)
		return finished, summaryErr
	}
	m.scheduleMemoryReflection(ctx, finished, answer)
	now := m.now()
	job := storage.SummaryJob{
		ID: domain.NewID("sumjob_"), SessionID: finished.SessionID, TurnID: finished.TurnID, RunID: finished.ID,
		Kind: storage.SummaryJobKindTurn, Status: storage.SummaryJobPending, CreatedAt: now, UpdatedAt: now,
	}
	if err := m.Store.SaveSummaryJob(ctx, job); err != nil {
		m.scheduleAutoCompaction(ctx, finished)
		m.maybeScheduleMemoryConsolidation(ctx, finished)
		return finished, nil
	}
	_ = m.runOrScheduleSummaryJob(ctx, finished, job, answer)
	m.scheduleAutoCompaction(ctx, finished)
	m.maybeScheduleMemoryConsolidation(ctx, finished)
	return finished, nil
}

func (m *Manager) gate(ctx context.Context, run storage.Run, st *loopState) func(domain.Invocation) domain.GateDecision {
	auth := m.authorizer()
	return func(inv domain.Invocation) domain.GateDecision {
		dec, err := auth.Authorize(ctx, run, st, inv)
		if err != nil {
			if st != nil {
				st.policyErr = err
			}
			return domain.GateDeny
		}
		if st != nil {
			switch dec.Gate {
			case domain.GateDeny:
				if dec.Reason != "" && (dec.Source == AuthSourcePolicy || dec.Source == AuthSourceCommandGuard || dec.Source == AuthSourceSensitiveGate) {
					return st.denyPolicy(inv, dec.Reason)
				}
			case domain.GateNeedsApproval:
				if dec.Reason != "" {
					st.setApprovalReason(inv.ID, dec.Reason)
				}
			}
		}
		return dec.Gate
	}
}

func (st *loopState) setApprovalReason(invID, reason string) {
	if st == nil || invID == "" || reason == "" {
		return
	}
	if st.approvalReasons == nil {
		st.approvalReasons = make(map[string]string)
	}
	st.approvalReasons[invID] = reason
}

func (m *Manager) goalAwareDefaultAllow(name string) []string {
	allowed := append([]string(nil), m.oracleDefaultAllow(name)...)
	if isGoalTool(name) {
		allowed = append(allowed, name)
	}
	return allowed
}

func (m *Manager) execute(ctx context.Context, run storage.Run, st *loopState) domain.ExecFunc {
	return func(inv domain.Invocation) (json.RawMessage, error) {
		if err := m.checkToolExecution(ctx, run, st, inv); err != nil {
			return nil, err
		}
		running := inv
		running.Status = domain.InvRunning
		running.Dispatched = true
		running.Result = nil
		nextVer, err := m.commitInv(ctx, run.ID, running, st.version(inv.ID))
		if err != nil {
			return nil, err
		}
		st.setVersion(inv.ID, nextVer)
		if m.CrashOnTool != "" && m.CrashOnTool == inv.Name {
			return nil, domain.ErrUnknownOutcome
		}
		return m.executeStarted(ctx, run, st, inv)
	}
}

func (m *Manager) checkToolExecution(ctx context.Context, run storage.Run, st *loopState, inv domain.Invocation) error {
	if err := m.requireRunDuration(ctx, run.ID); err != nil {
		return err
	}
	if err := m.authorizer().CheckExecution(ctx, run, st, inv); err != nil {
		return err
	}
	fp := runtime.Fingerprint(inv.Name, inv.Arguments)
	noProgressLimit := m.noProgressLimit()
	if st != nil && (runtime.BlockedWithThreshold(st.obs, fp, noProgressLimit) || (runtime.AlternatingNoProgressWithThreshold(st.obs, noProgressLimit) && fingerprintInTailWithThreshold(st.obs, fp, noProgressLimit))) {
		return domain.E("no_progress", "repeated tool calls made no progress; replan and do not repeat this call")
	}
	if m.Broker == nil {
		return domain.E(domain.CodeToolError, "no tool broker is configured")
	}
	return nil
}

// executeStarted runs an invocation whose RUNNING transition is already
// committed. Concurrent independent delegates use the same broker, hook,
// budget, and result-commit path as serial Drive.
func (m *Manager) executeStarted(ctx context.Context, run storage.Run, st *loopState, inv domain.Invocation) (json.RawMessage, error) {
	if err := m.requireRunDuration(ctx, run.ID); err != nil {
		return nil, err
	}
	child := m.isChildRun(run)
	fp := runtime.Fingerprint(inv.Name, inv.Arguments)
	callCtx := withActiveManager(ctx, m)
	if child {
		callCtx = context.WithValue(callCtx, childExecutionKey{}, true)
	}
	if inv.Name == searchMCPName {
		callCtx = context.WithValue(callCtx, mcpCatalogKey{}, m.filteredRegistry(st.planTools, st.goalID != ""))
	}
	res, err := m.invokeHooked(callCtx, run, st, inv, tools.Request{
		RunID: run.ID, SessionID: run.SessionID, ChildRun: child, InvocationID: inv.ID, Tool: inv.Name, Args: inv.Arguments,
		DefaultAllow:       m.goalAwareDefaultAllow(inv.Name),
		IdempotencyKey:     jsonString(inv.Arguments, "idempotency_key"),
		ApprovalPossible:   false,
		ApprovalMode:       st.approvalMode,
		SensitiveSeen:      st.sensitive,
		DataClassification: st.dataClassification(),
		Egress:             isEgressTool(m.Broker, inv.Name, inv.Arguments),
		Now:                m.now(),
	})
	if err != nil {
		return nil, err
	}
	if res.NeedsApproval {
		return nil, domain.E(domain.CodeAuthDenied, "approval required")
	}
	if res.Error != nil && domain.IsCode(res.Error, domain.CodeChildWaiting) {
		return nil, domain.ErrChildWaiting
	}
	if res.Dispatched {
		st.observe(res.DataClassification)
	}
	if res.Error != nil {
		if res.UncertainOutcome {
			return nil, domain.ErrUncertainOutcome
		}
		if inv.Name == tools.ToolAskOracle && !res.Dispatched && res.Error.Code == domain.CodeBudget {
			return nil, m.oracleFailure(ctx, run.ID, res.Error)
		}
		return nil, res.Error
	}
	data := res.Data
	var stagedImages []storage.ToolImageArtifact
	if len(res.Attachments) > 0 {
		images := make([]provider.Image, 0, len(res.Attachments))
		persisted := true
		for _, attachment := range res.Attachments {
			if len(attachment.Data) == 0 {
				continue
			}
			artifactPath := ""
			artifact, stageErr := m.Store.StageToolImage(ctx, run.ID, inv.ID, storage.ToolImageInput{
				MediaType: attachment.MediaType, Data: attachment.Data, Width: attachment.Width, Height: attachment.Height,
			})
			if stageErr != nil {
				persisted = false
			} else {
				artifactPath = artifact.Path
				stagedImages = append(stagedImages, artifact)
			}
			images = append(images, provider.Image{
				Path: artifactPath, MediaType: attachment.MediaType, SizeBytes: len(attachment.Data), Width: attachment.Width, Height: attachment.Height,
				SHA256: fmt.Sprintf("%x", sha256.Sum256(attachment.Data)), Data: attachment.Data,
			})
			if !persisted {
				break
			}
		}
		if !persisted {
			for _, artifact := range stagedImages {
				_ = m.Store.RemoveStagedToolImage(context.WithoutCancel(ctx), artifact)
			}
			stagedImages = nil
			for i := range images {
				images[i].Path = ""
			}
		}
		data = toolDataWithImages(data, stagedImages, len(stagedImages) > 0)
		if len(images) > 0 {
			if st.toolImages == nil {
				st.toolImages = map[string][]provider.Image{}
			}
			st.toolImages[inv.ID] = images
		}
	}
	if inv.Name == searchMCPName {
		var page mcpPage
		if json.Unmarshal(data, &page) == nil {
			st.mcpSelected = page.Names
		}
	}
	if len(data) == 0 {
		data = json.RawMessage(`{}`)
	}
	if inv.Name == "read_file" && tools.SensitivePath(jsonString(inv.Arguments, "path")) {
		st.sensitive = true
		st.observe(security.ClassSensitive)
	}
	if isOrdinaryTool(inv.Name) {
		st.obs = append(st.obs, runtime.Observation{Fingerprint: fp, ResultHash: runtime.HashResult(data)})
	}
	done := inv
	done.Status = domain.InvSucceeded
	done.Dispatched = true
	done.Result = &domain.CallResult{OK: true, Data: data}
	nextVer, err := m.commitInv(ctx, run.ID, done, st.version(inv.ID), stagedImages...)
	if err != nil {
		for _, artifact := range stagedImages {
			_ = m.Store.RemoveStagedToolImage(context.WithoutCancel(ctx), artifact)
		}
		return nil, err
	}
	st.setVersion(inv.ID, nextVer)
	if text := string(data); !domain.ContainsOpaqueBytes(data, st.responseItems) {
		m.indexDoc(ctx, inv.ID, run.SessionID, text, "tool")
		if st != nil {
			st.setToolRef(inv.ProviderCallID, inv.ID)
		}
	}
	return data, nil
}

func (m *Manager) finishCancelled(ctx context.Context, run storage.Run) (storage.Run, error) {
	current, err := m.Store.GetRun(ctx, run.ID)
	if err == nil && (current.Status == domain.RunCancelled || current.Status == domain.RunCompleted || current.Status == domain.RunFailed) {
		return current, nil
	}
	return m.finish(ctx, run, domain.EventCancel, "", domain.E(domain.CodeCancelled, "run cancelled"))
}

func (m *Manager) commitInv(ctx context.Context, runID string, inv domain.Invocation, expected int, artifacts ...storage.ToolImageArtifact) (int, error) {
	payload := map[string]any{"status": inv.Status, "tool": inv.Name, "provider_call_id": inv.ProviderCallID}
	ev, err := trace.Persistent(runID, "invocation."+string(inv.Status), payload, m.now())
	if err != nil {
		return expected, err
	}
	ev.InvocationID = inv.ID
	if err := m.Store.CommitInvocation(ctx, runID, inv, int64(expected), ev, artifacts...); err != nil {
		return expected, err
	}
	return expected + 1, nil
}

func isOrdinaryTool(name string) bool {
	switch name {
	case domain.ToolFinishTurn, domain.ToolAskUser, domain.ToolUpdatePlan, domain.ToolPoll, domain.ToolExecuteProgram, domain.ToolDelegateTask, tools.ToolAskOracle:
		return false
	default:
		return true
	}
}

func fingerprintInTailWithThreshold(obs []runtime.Observation, fp string, threshold int) bool {
	if !runtime.AlternatingNoProgressWithThreshold(obs, threshold) {
		return false
	}
	if threshold == 0 {
		threshold = domain.DefaultNoProgressLimit
	}
	w := obs[len(obs)-threshold:]
	return fp == w[0].Fingerprint || fp == w[1].Fingerprint
}

func (m *Manager) startLeaseHeartbeat(ctx context.Context, runID string, leaseVersion int64) func() {
	store := m.Store
	ttl := m.leaseFor()
	if store == nil || runID == "" || ttl <= 0 {
		return func() {}
	}
	interval := ttl / 3
	if interval <= 0 {
		interval = time.Millisecond
	}
	owner := m.owner()
	nowFn := m.Now
	now := func() time.Time {
		if nowFn != nil {
			return nowFn()
		}
		return time.Now().UTC()
	}
	hbCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				t := now()
				if err := store.HeartbeatLease(hbCtx, runID, owner, leaseVersion, t, t.Add(ttl)); err != nil {
					return
				}
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func (m *Manager) installGrants(ctx context.Context, run storage.Run) error {
	var grants []domain.Grant
	if m.Depth > 0 {
		grants = m.childGrants(ctx, run)
	} else {
		grants = append(grants, m.Grants...)
		add := func(name, scope string) {
			grants = append(grants, domain.Grant{
				ID: domain.NewID("grd_"), Subject: "harness", RunID: run.ID, Tool: name, Op: "call", ResourceScope: scope, State: "active",
			})
		}
		if m.Workspace != "" {
			add("read_file", m.Workspace)
			add("list_dir", m.Workspace)
			add("list_files", m.Workspace)
			add("grep", m.Workspace)
			add("git_status", m.Workspace)
			add("git_diff", m.Workspace)
			add("git_log", m.Workspace)
			add("run_command", m.Workspace)
		}
		add("update_plan", "")
		add("retrieve_history", "")
		add("retrieve_resource", "")
		add(domain.ToolSaveMemory, "")
		add(tools.LoadSkillName, "")
		add(domain.ToolPoll, "")
		add(domain.ToolExecuteProgram, "")
		add(domain.ToolDelegateTask, "")
		if m.Bot != nil && !run.PlanMode {
			for _, name := range botToolNames {
				if botToolAllowed(run.SessionID, name) {
					add(name, "")
				}
			}
		}
	}
	for _, g := range grants {
		if g.ID == "" {
			g.ID = domain.NewID("grd_")
		}
		if g.RunID == "" {
			g.RunID = run.ID
		}
		if g.State == "" {
			g.State = "active"
		}
		if g.Op == "" {
			g.Op = "call"
		}
		if err := m.Store.SaveGrant(ctx, g, m.now()); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) parentAllowsWorkspaceReadTool(ctx context.Context, run storage.Run, tool string) bool {
	if m.Workspace == "" {
		return false
	}
	if m.parentHasWorkspaceToolGrant(ctx, run, tool) {
		return true
	}
	if m.Store == nil || run.ParentRunID == "" {
		return true
	}
	parentGrants, err := m.Store.ListGrants(ctx, run.ParentRunID, run.SessionID, m.now())
	if err != nil {
		return false
	}
	return len(parentGrants) == 0
}

func (m *Manager) parentHasWorkspaceWriteGrant(ctx context.Context, run storage.Run) bool {
	return m.parentHasWorkspaceToolGrant(ctx, run, "write_file")
}

func (m *Manager) parentHasWorkspaceToolGrant(ctx context.Context, run storage.Run, tool string) bool {
	if m.Workspace == "" {
		return false
	}
	for _, g := range m.Grants {
		if (g.State == "" || g.State == "active") && g.Tool == tool && (g.Op == "" || g.Op == "call") && g.InvocationID == "" && g.ResourceScope == m.Workspace {
			return true
		}
	}
	if m.Store == nil || run.ParentRunID == "" {
		return false
	}
	parentGrants, err := m.Store.ListGrants(ctx, run.ParentRunID, run.SessionID, m.now())
	if err != nil {
		return false
	}
	for _, g := range parentGrants {
		if (g.State == "" || g.State == "active") && g.Tool == tool && (g.Op == "" || g.Op == "call") && g.InvocationID == "" && g.ResourceScope == m.Workspace {
			return true
		}
	}
	return false
}

func (m *Manager) toolDefs() []provider.ToolDefinition {
	return m.offerMCPTools(&loopState{})
}

func (m *Manager) filteredRegistry(planTools planToolRegistry, goalLinked ...bool) []tools.PublicSpec {
	if m.Broker == nil {
		return nil
	}
	m.ensureTools()
	hasAllowed := m.Depth > 0 && (m.definitionToolLimit || len(m.AllowedTools) > 0)
	allowed := map[string]bool{}
	for _, name := range m.AllowedTools {
		allowed[name] = true
	}
	linked := len(goalLinked) > 0 && goalLinked[0]
	var out []tools.PublicSpec
	for _, spec := range m.Broker.Descriptors() {
		if isGoalTool(spec.Name) && !linked {
			continue
		}
		if planTools.unknown(spec.Name) != nil {
			continue
		}
		if m.Depth > 0 && rootOnlyTool(spec.Name) {
			continue
		}
		if hasAllowed && spec.Name != domain.ToolFinishTurn && !allowed[spec.Name] {
			continue
		}
		out = append(out, spec)
	}
	return out
}

func assistantMessage(resp domain.ModelResponse) provider.Message {
	msg := provider.Message{
		Role:                 "assistant",
		Content:              resp.Text(),
		ContinuationProvider: resp.Provider,
	}
	msg.ToolCalls = append(msg.ToolCalls, resp.ToolCalls()...)
	msg.Continuation = cloneNonUsageItems(resp.Items)
	return msg
}

func cloneNonUsageItems(items []domain.ResponseItem) []domain.ResponseItem {
	if len(items) == 0 {
		return nil
	}
	var out []domain.ResponseItem
	for _, item := range domain.CloneItems(items) {
		if item.Kind == domain.ItemUsage {
			continue
		}
		out = append(out, item)
	}
	return out
}

func toolMessageCap(toolName string) int {
	if toolName == "retrieve_resource" {
		return maxRetrieveMessageBytes
	}
	return maxToolMessageBytes
}

func marshalCompactJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	raw := buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return raw, nil
}

func capToolResultData(toolName string, data json.RawMessage) (any, bool) {
	capBytes := toolMessageCap(toolName)
	if len(data) <= capBytes {
		return json.RawMessage(data), false
	}
	// Preserve structured metadata (path, start_line, exit_code, etc.) by
	// middle-clipping oversized string fields when the payload is a JSON object.
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err == nil && len(obj) > 0 {
		var largeKeys []string
		for k, v := range obj {
			if s, ok := v.(string); ok && len(s) > 1024 {
				largeKeys = append(largeKeys, k)
			}
		}
		if len(largeKeys) > 0 {
			textBudget := max(capBytes*3/4, 2048)
			perField := max(textBudget/len(largeKeys), 1024)
			for _, k := range largeKeys {
				obj[k] = contextpkg.ClipMiddle(obj[k].(string), perField)
			}
			if _, hasTrunc := obj["truncated"]; hasTrunc {
				obj["truncated"] = true
			}
			if clipped, err := marshalCompactJSON(obj); err == nil && len(clipped) <= capBytes {
				return json.RawMessage(clipped), true
			}
		}
	}
	return contextpkg.ClipMiddle(string(data), max(capBytes*3/4, 2048)), true
}

func toolResultMessages(batch domain.Batch, st *loopState, vision bool) []provider.Message {
	var out []provider.Message
	for _, inv := range batch.Invocations {
		body := map[string]any{"untrusted": true, "source": "tool", "provider_call_id": inv.ProviderCallID}
		if inv.Result != nil {
			body["ok"] = inv.Result.OK
			if len(inv.Result.Data) > 0 {
				capped, truncated := capToolResultData(inv.Name, inv.Result.Data)
				body["data"] = capped
				if truncated {
					body["truncated"] = true
					body["original_bytes"] = len(inv.Result.Data)
					if inv.ID != "" {
						body["ref"] = inv.ID
					}
					body["hint"] = "Output exceeded the context entry limit and its middle was omitted. Full output is saved under ref; use retrieve_resource with this id, grep, or read_file with start_line/end_line for omitted sections."
				}
			} else {
				body["data"] = json.RawMessage(inv.Result.Data)
			}
			if inv.Result.Error != nil {
				body["error"] = inv.Result.Error
			}
		}
		raw, err := marshalCompactJSON(body)
		if err != nil {
			raw = []byte(`{"untrusted":true}`)
		}
		message := provider.Message{Role: "tool", ToolCallID: inv.ProviderCallID, Ref: inv.ID, Content: string(raw)}
		if vision && st != nil && len(st.toolImages[inv.ID]) > 0 {
			message.Images = append(message.Images, st.toolImages[inv.ID]...)
		}
		out = append(out, message)
	}
	return out
}

// batchEvent records the state of a batch. A denial, a skip, and a
// reconciliation change invocations without running them, so no
// invocation event reports those outcomes.
func (m *Manager) batchEvent(ctx context.Context, runID string, batch domain.Batch) error {
	return m.event(ctx, runID, "tool.batch", map[string]any{
		"batch_id": batch.ID, "status": batch.Status, "calls": callTrace(batch),
	})
}

func callTrace(batch domain.Batch) []map[string]any {
	out := make([]map[string]any, 0, len(batch.Invocations))
	for _, inv := range batch.Invocations {
		ok := false
		if inv.Result != nil {
			ok = inv.Result.OK
		}
		out = append(out, map[string]any{
			"ordinal": inv.Ordinal, "provider_call_id": inv.ProviderCallID,
			"name": inv.Name, "status": inv.Status, "ok": ok,
		})
	}
	return out
}

func generatedSummary(answer string) string {
	a := strings.TrimSpace(answer)
	if len(a) > 500 {
		a = a[:500]
	}
	if a == "" {
		a = "(empty answer)"
	}
	return "Turn summary: " + a
}

func jsonString(raw json.RawMessage, key string) string {
	field := jsonField(raw, key)
	if len(field) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(field, &s); err != nil {
		return ""
	}
	return s
}

func jsonField(raw json.RawMessage, key string) json.RawMessage {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m[key]
}

func isEgressTool(b *tools.Broker, name string, args json.RawMessage) bool {
	if name == "run_command" {
		return tools.CommandMayEgress(jsonString(args, "command"))
	}
	if name == "http_fetch" || name == tools.ToolAskOracle || tools.IsBrowserTool(name) || (isBotTool(name) && name != "list_hosts") {
		return true
	}
	if strings.HasPrefix(name, "mcp.") && b != nil {
		if fact, ok := b.Lookup(name); ok && (!fact.Readonly || fact.Egress) {
			return true
		}
	}
	return false
}
