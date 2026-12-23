package agent

import (
	"context"
	"encoding/json"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

type modelRoutingKey struct{}
type runProviderKey struct{}
type runModelKey struct{}
type runFallbackModelKey struct{}

func (m *Manager) ModelRoutingSnapshot() (config.ModelRouting, bool) {
	m.modelRoutingMu.RLock()
	defer m.modelRoutingMu.RUnlock()
	if m.ModelRouting == nil {
		return config.ModelRouting{}, false
	}
	return *m.ModelRouting, true
}

// SetModelRouting replaces the live role routing used by subsequent model
// calls. Running loops keep the routing snapshot captured in their context.
func (m *Manager) SetModelRouting(routing config.ModelRouting) {
	m.modelRoutingMu.Lock()
	defer m.modelRoutingMu.Unlock()
	m.ModelRouting = &routing
}

func providerFromContext(ctx context.Context, fallback provider.Provider) provider.Provider {
	if selected, ok := ctx.Value(runProviderKey{}).(provider.Provider); ok && selected != nil {
		return selected
	}
	return fallback
}

func (m *Manager) withRunProvider(ctx context.Context, runID string) (context.Context, error) {
	if _, ok := ctx.Value(runProviderKey{}).(provider.Provider); ok || runID == "" || m.Store == nil {
		return ctx, nil
	}
	raw, err := m.Store.LatestCheckpoint(ctx, runID)
	if domain.IsCode(err, domain.CodeNotFound) {
		return ctx, nil
	}
	if err != nil {
		return ctx, err
	}
	var snap snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return ctx, domain.E(domain.CodeCorrupt, "model routing checkpoint is invalid").WithRef(runID)
	}
	if snap.ProviderID == "" {
		return ctx, nil
	}
	if m.ProviderResolver == nil {
		return ctx, domain.E(domain.CodeProviderConfig, "selected custom provider is unavailable")
	}
	resolved, err := m.ProviderResolver(snap.ProviderID)
	if err != nil {
		return ctx, err
	}
	if resolved == nil {
		return ctx, domain.E(domain.CodeProviderConfig, "selected custom provider is unavailable")
	}
	return context.WithValue(ctx, runProviderKey{}, resolved), nil
}

func (m *Manager) withModelRouting(ctx context.Context) (context.Context, error) {
	if _, ok := ctx.Value(modelRoutingKey{}).(config.ModelRouting); ok {
		return ctx, nil
	}
	// A worktree manager gets its routing from the manager that owns the run.
	for source := m; source != nil; source = source.cancelOwner {
		if routing, ok := source.ModelRoutingSnapshot(); ok {
			return context.WithValue(ctx, modelRoutingKey{}, routing), nil
		}
	}
	routing, err := config.LoadModelRouting()
	if err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, modelRoutingKey{}, routing), nil
}

func (m *Manager) profiledModel(ctx context.Context, runID string, leaseVersion int64, role config.ModelRole) (*provider.ProfileProvider, error) {
	routing, _ := ctx.Value(modelRoutingKey{}).(config.ModelRouting)
	name, profile, ok := routing.Profile(role)
	selected, _ := ctx.Value(runModelKey{}).(string)
	explicit := role == config.RoleExecutor && selected != ""
	if explicit {
		fallback, _ := ctx.Value(runFallbackModelKey{}).(string)
		name, profile, ok = "", config.ModelProfile{Model: selected, FallbackModel: fallback}, true
	}
	if !ok {
		return nil, nil
	}
	inner := providerFromContext(ctx, m.Provider)
	if profile.ProviderID != "" {
		if m.ProviderResolver == nil {
			return nil, domain.E(domain.CodeProviderConfig, "selected model role requires a custom provider resolver")
		}
		resolved, err := m.ProviderResolver(profile.ProviderID)
		if err != nil {
			return nil, err
		}
		if resolved == nil {
			return nil, domain.E(domain.CodeProviderConfig, "selected model role provider is unavailable")
		}
		inner = resolved
	}
	if role == config.RoleFast && m.Summarizer != nil && profile.ProviderID == "" {
		inner = m.Summarizer
	}
	if role == config.RoleExecutor && m.childModelOverride {
		profile = config.ModelProfile{Model: m.Model}
	}
	if profile.FallbackModel != "" {
		// The durable switch event also restores the selected model after a wait
		// or restart. Roles sharing a named profile share its switch in this run.
		var events []storage.Event
		var err error
		if reader, ok := m.Store.(interface {
			EventsByType(context.Context, string, string) ([]storage.Event, error)
		}); ok {
			events, err = reader.EventsByType(ctx, runID, provider.FallbackEventType)
		} else {
			events, err = m.Store.ListEvents(ctx, runID, 0)
		}
		if err != nil {
			return nil, err
		}
		for _, event := range events {
			if event.Type != provider.FallbackEventType {
				continue
			}
			var ev provider.FallbackEvent
			if json.Unmarshal(event.Payload, &ev) == nil {
				switched, _, _ := routing.Profile(config.ModelRole(ev.Role))
				if (explicit && ev.Role == string(role) || !explicit && switched == name) && ev.FromModel == profile.Model && ev.ToModel == profile.FallbackModel {
					profile = config.ModelProfile{Model: ev.ToModel}
					break
				}
			}
		}
	}
	requireLease := func(ctx context.Context) error {
		if leaseVersion == 0 {
			return nil // Summary jobs run after the answer has been committed.
		}
		return m.Store.RequireLease(ctx, runID, m.owner(), leaseVersion, m.now())
	}
	return &provider.ProfileProvider{
		Provider: inner, Role: string(role), Model: profile.Model, FallbackModel: profile.FallbackModel,
		BeforeAttempt: func(ctx context.Context, additional bool) error {
			if err := m.requireRunDuration(ctx, runID); err != nil {
				return err
			}
			// Executor and planner already charge for their first call. Summary
			// jobs using fast charge here instead of after a successful response.
			if additional || role == config.RolePlanner {
				if err := requireLease(ctx); err != nil {
					return err
				}
			}
			if additional || role == config.RoleFast {
				return m.Store.Charge(ctx, runID, domain.ChargeModel, 1)
			}
			return nil
		},
		OnFallback: func(ctx context.Context, ev provider.FallbackEvent) error {
			if err := requireLease(ctx); err != nil {
				return err
			}
			return m.event(ctx, runID, provider.FallbackEventType, ev)
		},
	}, nil
}

func (m *Manager) injectModelPlan(ctx context.Context, run storage.Run, leaseVersion int64, messages []provider.Message, text string) ([]provider.Message, error) {
	planner, err := m.profiledModel(ctx, run.ID, leaseVersion, config.RolePlanner)
	if err != nil {
		return nil, err
	}
	if planner == nil {
		// An explicit run selection also supplies the default planning model.
		// Keep configured planner roles, but never fall back to another provider
		// merely because no planner role was mapped.
		if selected, _ := ctx.Value(runModelKey{}).(string); selected != "" {
			planner, err = m.profiledModel(ctx, run.ID, leaseVersion, config.RoleExecutor)
			if err != nil {
				return nil, err
			}
		}
		if planner == nil {
			scoped := &Manager{Store: m.Store, Provider: providerFromContext(ctx, m.Provider), Now: m.Now, ModelPrices: m.prices()}
			return scoped.injectPlan(ctx, run, messages, text), nil
		}
	}
	stopHeartbeat := m.startLeaseHeartbeat(ctx, run.ID, leaseVersion)
	defer stopHeartbeat()
	// Bind a provider for this call without changing Manager.Provider or the
	// planner's existing prompt, history lookup, and event code.
	scoped := &Manager{Store: m.Store, Provider: planner, Now: m.Now, ModelPrices: m.prices()}
	messages = scoped.injectPlan(ctx, run, messages, text)
	return messages, ctx.Err()
}

func (m *Manager) retryModelSummaries(ctx context.Context, sessionID string) {
	jobs, err := m.Store.ListOpenSummaryJobs(ctx, sessionID)
	if err != nil {
		return
	}
	for _, job := range jobs {
		if job.Kind == storage.SummaryJobKindCompact {
			// A running row after a process restart is recoverable. Reset it
			// here, then schedule it after the newly started run finishes so
			// compaction never covers an actively executing turn.
			if job.Status == storage.SummaryJobRunning {
				job.Status = storage.SummaryJobPending
				job.UpdatedAt = m.now()
				_ = m.Store.UpdateSummaryJob(ctx, job)
			}
			continue
		}
		if !summaryJobRetryable(job) {
			continue
		}
		run, err := m.Store.GetRun(ctx, job.RunID)
		if err != nil {
			continue
		}
		_ = m.runOrScheduleSummaryJob(ctx, run, job, run.FinalAnswer)
	}
}

func (m *Manager) runModelSummary(ctx context.Context, run storage.Run, job storage.SummaryJob, answer string) error {
	if m.Summarizer != nil {
		var err error
		ctx, err = m.withRunProvider(ctx, run.ID)
		if err != nil {
			return m.failSummaryJob(ctx, job, err)
		}
	}
	if m.Summarizer == nil {
		return m.runSummaryJob(ctx, run, job, answer)
	}
	fast, err := m.profiledModel(ctx, run.ID, 0, config.RoleFast)
	if err != nil {
		return m.failSummaryJob(ctx, job, err)
	}
	if fast == nil {
		return m.runSummaryJob(ctx, run, job, answer)
	}
	scoped := &Manager{Store: prepaidSummaryStore{Store: m.Store, runID: run.ID}, Summarizer: fast, Now: m.Now, ModelPrices: m.prices(), cancelOwner: m}
	return scoped.runSummaryJob(ctx, run, job, answer)
}

// The summary helper normally charges on success. A profiled summary has
// already charged before each attempt, so skip only that legacy debit.
type prepaidSummaryStore struct {
	storage.Store
	runID string
}

func (s prepaidSummaryStore) Charge(ctx context.Context, runID string, kind domain.ChargeKind, n int) error {
	if runID == s.runID && kind == domain.ChargeModel && n == 1 {
		return nil
	}
	return s.Store.Charge(ctx, runID, kind, n)
}
