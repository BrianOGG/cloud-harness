package agent

import (
	"context"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

// AuthSource identifies which permission layer decided a tool invocation.
type AuthSource string

const (
	AuthSourceGoalScope     AuthSource = "goal_scope"
	AuthSourcePlanMode      AuthSource = "plan_mode"
	AuthSourceChildLimit    AuthSource = "child_limit"
	AuthSourcePolicy        AuthSource = "policy"
	AuthSourceCommandGuard  AuthSource = "command_guard"
	AuthSourceSensitiveGate AuthSource = "sensitive_egress"
	AuthSourceBrokerGrant   AuthSource = "broker_grant"
	AuthSourceInvalidArgs   AuthSource = "invalid_arguments"
)

// AuthDecision is the structured result of Authorizer.Authorize.
type AuthDecision struct {
	Gate   domain.GateDecision
	Source AuthSource
	Reason string
}

// Authorizer consolidates pre-dispatch and execution-time tool permission
// decisions across goal scope, plan mode, child tool limits, workspace policy,
// approval mode, command guards, sensitive-egress protection, hooks, and broker grants.
type Authorizer struct {
	manager *Manager
}

func (m *Manager) authorizer() *Authorizer {
	return &Authorizer{manager: m}
}

// Authorize evaluates whether an invocation may execute, needs user approval,
// or must be denied before dispatch, always returning an explicit source and reason.
func (a *Authorizer) Authorize(ctx context.Context, run storage.Run, st *loopState, inv domain.Invocation) (AuthDecision, error) {
	m := a.manager
	child := m.isChildRun(run)
	if isBotTool(inv.Name) && !botToolAllowed(run.SessionID, inv.Name) {
		return AuthDecision{Gate: domain.GateDeny, Source: AuthSourceChildLimit, Reason: "Bot tool unavailable for this session"}, nil
	}

	if isGoalTool(inv.Name) {
		if st == nil || st.goalID == "" {
			return AuthDecision{
				Gate:   domain.GateDeny,
				Source: AuthSourceGoalScope,
				Reason: "unknown tool " + inv.Name,
			}, nil
		}
		return AuthDecision{
			Gate:   domain.GateAllow,
			Source: AuthSourceGoalScope,
			Reason: "active session goal tool",
		}, nil
	}
	if st != nil {
		if err := st.planTools.unknown(inv.Name); err != nil {
			return AuthDecision{
				Gate:   domain.GateDeny,
				Source: AuthSourcePlanMode,
				Reason: err.Error(),
			}, nil
		}
	}
	if excludedByChildToolLimit(ctx, inv.Name) {
		return AuthDecision{
			Gate:   domain.GateDeny,
			Source: AuthSourceChildLimit,
			Reason: "tool " + inv.Name + " is excluded by child agent tool limit",
		}, nil
	}
	if child && rootOnlyTool(inv.Name) {
		return AuthDecision{
			Gate:   domain.GateDeny,
			Source: AuthSourceChildLimit,
			Reason: "tool " + inv.Name + " is only available to the root run",
		}, nil
	}

	var policy security.PolicyDecision
	if st != nil {
		var err error
		policy, err = m.decidePolicy(ctx, run, st, inv)
		if err != nil {
			return AuthDecision{Gate: domain.GateDeny, Source: AuthSourcePolicy, Reason: err.Error()}, err
		}
		if policy.Effect == security.EffectDeny {
			return AuthDecision{
				Gate:   domain.GateDeny,
				Source: AuthSourcePolicy,
				Reason: policy.Reason(),
			}, nil
		}
	}

	approvalMode := ""
	if st != nil {
		approvalMode = st.approvalMode
	}
	if inv.Name == "run_command" {
		if _, err := tools.CommandWorkDir(m.Workspace, jsonString(inv.Arguments, "cwd"), approvalMode); err != nil {
			if domain.IsCode(err, domain.CodeInvalidArgument) {
				// Let execution return the structured invalid_argument tool error.
				return AuthDecision{
					Gate:   domain.GateAllow,
					Source: AuthSourceInvalidArgs,
					Reason: err.Error(),
				}, nil
			}
			return AuthDecision{
				Gate:   domain.GateDeny,
				Source: AuthSourceCommandGuard,
				Reason: err.Error(),
			}, nil
		}
	}

	if policy.Effect == security.EffectAllow {
		if m.Broker == nil {
			return AuthDecision{Gate: domain.GateDeny, Source: AuthSourceBrokerGrant, Reason: "no tool broker is configured"}, nil
		}
		if st != nil && isEgressTool(m.Broker, inv.Name, inv.Arguments) && (st.sensitive || st.dataClassification() == security.ClassSensitive || st.dataClassification() == security.ClassSecret) {
			guard, guardErr := m.Broker.Authorize(ctx, tools.Request{
				RunID: run.ID, SessionID: run.SessionID, ChildRun: child, InvocationID: inv.ID, Tool: inv.Name, Args: inv.Arguments,
				SensitiveSeen: st.sensitive, DataClassification: st.dataClassification(), Egress: true, Now: m.now(),
			})
			if guardErr != nil {
				return AuthDecision{Gate: domain.GateDeny, Source: AuthSourcePolicy, Reason: guardErr.Error()}, guardErr
			}
			if !guard.OK && (guard.Error == nil || guard.Error.Code != domain.CodeInvalidArgument) {
				return AuthDecision{
					Gate:   domain.GateDeny,
					Source: AuthSourceSensitiveGate,
					Reason: "sensitive or secret data cannot be sent externally without explicit egress authority",
				}, nil
			}
		}
		allowed, err := m.allowPolicyInvocation(ctx, run, st, inv, policy)
		if err != nil {
			return AuthDecision{Gate: domain.GateDeny, Source: AuthSourcePolicy, Reason: err.Error()}, err
		}
		if allowed {
			return AuthDecision{
				Gate:   domain.GateAllow,
				Source: AuthSourcePolicy,
				Reason: policy.Reason(),
			}, nil
		}
	}

	if st != nil && st.dataClassification() == security.ClassSecret && isEgressTool(m.Broker, inv.Name, inv.Arguments) {
		return AuthDecision{
			Gate:   domain.GateDeny,
			Source: AuthSourceSensitiveGate,
			Reason: "secret data cannot be sent externally",
		}, nil
	}

	if inv.Name == "run_command" && tools.Dangerous(jsonString(inv.Arguments, "command"), m.Workspace) {
		return AuthDecision{
			Gate:   domain.GateNeedsApproval,
			Source: AuthSourceCommandGuard,
			Reason: "dangerous command matches destructive/shell guard and requires explicit approval",
		}, nil
	}

	if m.Broker == nil {
		return AuthDecision{Gate: domain.GateDeny, Source: AuthSourceBrokerGrant, Reason: "no tool broker is configured"}, nil
	}
	res, err := m.Broker.Authorize(ctx, tools.Request{
		RunID: run.ID, SessionID: run.SessionID, ChildRun: child, InvocationID: inv.ID, Tool: inv.Name, Args: inv.Arguments,
		DefaultAllow:       m.goalAwareDefaultAllow(inv.Name),
		ApprovalPossible:   policyApprovalPossible(inv.Name),
		SensitiveSeen:      st != nil && st.sensitive,
		DataClassification: st.dataClassification(),
		Egress:             isEgressTool(m.Broker, inv.Name, inv.Arguments),
		Now:                m.now(),
	})
	if err != nil || (res.Error != nil && !res.NeedsApproval && !res.OK) {
		if res.NeedsApproval {
			return AuthDecision{
				Gate:   domain.GateNeedsApproval,
				Source: AuthSourceBrokerGrant,
				Reason: approvalReasonText(inv, approvalMode, policy),
			}, nil
		}
		if res.Error != nil && res.Error.Code == domain.CodeInvalidArgument {
			return AuthDecision{
				Gate:   domain.GateAllow,
				Source: AuthSourceInvalidArgs,
				Reason: res.Error.Message,
			}, nil
		}
		reason := "tool authorization denied"
		if res.Error != nil && res.Error.Message != "" {
			reason = res.Error.Message
		} else if err != nil {
			reason = err.Error()
		}
		source := AuthSourceBrokerGrant
		if st != nil && isEgressTool(m.Broker, inv.Name, inv.Arguments) {
			class := st.dataClassification()
			if st.sensitive || class == security.ClassSensitive || class == security.ClassSecret {
				source = AuthSourceSensitiveGate
			}
		}
		return AuthDecision{
			Gate:   domain.GateDeny,
			Source: source,
			Reason: reason,
		}, nil
	}
	if res.NeedsApproval {
		return AuthDecision{
			Gate:   domain.GateNeedsApproval,
			Source: AuthSourceBrokerGrant,
			Reason: approvalReasonText(inv, approvalMode, policy),
		}, nil
	}
	return AuthDecision{
		Gate:   domain.GateAllow,
		Source: AuthSourceBrokerGrant,
		Reason: "authorized by active grant or read-only default",
	}, nil
}

// CheckExecution enforces execution-time scope, policy, and PreToolUse hook checks
// right before a gated invocation is dispatched.
func (a *Authorizer) CheckExecution(ctx context.Context, run storage.Run, st *loopState, inv domain.Invocation) error {
	m := a.manager
	if isGoalTool(inv.Name) && (st == nil || st.goalID == "") {
		return domain.E(domain.CodeToolError, "unknown tool "+inv.Name)
	}
	if st != nil {
		if err := st.planTools.unknown(inv.Name); err != nil {
			return err
		}
	}
	if m.isChildRun(run) && rootOnlyTool(inv.Name) {
		return domain.E(domain.CodeAuthDenied, "tool "+inv.Name+" is only available to the root run")
	}
	if st != nil {
		policy, err := m.decidePolicy(ctx, run, st, inv)
		if err != nil {
			return err
		}
		if policy.Effect == security.EffectDeny {
			return domain.E(domain.CodeAuthDenied, policy.Reason())
		}
	}
	return m.preToolHooks(ctx, run, st, inv)
}

// ExplainApproval produces a human-readable explanation for why a pending
// invocation requires approval when a checkpoint did not already store one.
func (a *Authorizer) ExplainApproval(run storage.Run, inv domain.Invocation, approvalMode string) string {
	m := a.manager
	if inv.Name == "run_command" && tools.Dangerous(jsonString(inv.Arguments, "command"), m.Workspace) {
		return "dangerous command matches destructive/shell guard and requires explicit approval"
	}
	return approvalReasonText(inv, approvalMode, security.PolicyDecision{})
}

func approvalReasonText(inv domain.Invocation, approvalMode string, policy security.PolicyDecision) string {
	if policy.Effect == security.EffectAsk && policy.Source != "" && policy.Source != "default" {
		if reason := strings.TrimSpace(policy.Reason()); reason != "" {
			return reason
		}
	}
	mode := strings.TrimSpace(approvalMode)
	if mode == "" {
		mode = "ask"
	}
	switch {
	case inv.Name == "write_file" || inv.Name == "edit_file":
		return "file modification requires approval in " + mode + " mode"
	case inv.Name == "run_command":
		return "command execution requires approval in " + mode + " mode"
	case tools.IsBrowserTool(inv.Name):
		return "browser access requires origin approval"
	case strings.HasPrefix(inv.Name, "mcp."):
		return "external MCP tool " + inv.Name + " requires approval"
	default:
		return "tool " + inv.Name + " requires approval in " + mode + " mode"
	}
}
