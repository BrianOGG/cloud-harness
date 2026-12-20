package domain

import (
	"math"
	"time"
)

// Budget is the hard limit ledger for one run. Nested work charges the
// parent with ChargeNested so a child, script, or poll cannot spend past
// the parent totals.
//
// Call counts are charged before the work runs. Tokens and cost are only
// known after a model call returns, so they are recorded with AddUsage and
// enforced on the next model charge: a run can pass MaxTokens or MaxCostUSD
// by at most one call. Zero for any maximum means no limit.
type Budget struct {
	Reply           ReplyUsage `json:"reply_usage,omitzero"`
	MaxModelCalls   int        `json:"max_model_calls"`
	UsedModelCalls  int        `json:"used_model_calls"`
	MaxToolCalls    int        `json:"max_tool_calls"`
	UsedToolCalls   int        `json:"used_tool_calls"`
	MaxScriptCalls  int        `json:"max_script_calls"`
	UsedScriptCalls int        `json:"used_script_calls"`
	MaxChildRuns    int        `json:"max_child_runs"`
	UsedChildRuns   int        `json:"used_child_runs"`

	// MaxChildConcurrency bounds simultaneously active child runs. It is
	// configuration carried by the budget; enforcement belongs to child
	// scheduling rather than the call-count ledger.
	MaxChildConcurrency int `json:"max_child_concurrency"`

	// MaxDurationSec limits one run's total wall-clock lifetime from CreatedAt,
	// including time spent WAITING and across resumes. Zero means unlimited.
	// Enforcement happens before new model, tool, or child work; an in-flight
	// call is allowed to return, but no new side effect starts after the limit.
	MaxDurationSec int `json:"max_duration_sec"`

	// MaxTokens limits input plus output tokens across every model call of
	// the run. Cached input and cache creation tokens are part of the input.
	MaxTokens                    int64 `json:"max_tokens"`
	UsedInputTokens              int64 `json:"used_input_tokens"`
	UsedOutputTokens             int64 `json:"used_output_tokens"`
	UsedCachedInputTokens        int64 `json:"used_cached_input_tokens"`
	UsedCacheCreationInputTokens int64 `json:"used_cache_creation_input_tokens"`
	UsedReasoningTokens          int64 `json:"used_reasoning_tokens"`
	UsedModelLatencyMS           int64 `json:"used_model_latency_ms,omitempty"`
	CacheReported                bool  `json:"cache_reported"`
	ReasoningReported            bool  `json:"reasoning_reported"`
	// MaxCostUSD limits the estimated cost from configured model prices.
	// Calls to a model without a price add tokens but no cost.
	MaxCostUSD  float64 `json:"max_cost_usd"`
	UsedCostUSD float64 `json:"used_cost_usd"`
	// Compared with UsedModelCalls to distinguish partial pricing and a known zero.
	PricedModelCalls int `json:"priced_model_calls,omitempty"`
}

// ReplyUsage captures the run at completion before summaries and verification.
type ReplyUsage struct {
	Captured      bool  `json:"captured"`
	Input         int64 `json:"used_input_tokens"`
	Output        int64 `json:"used_output_tokens"`
	Cached        int64 `json:"used_cached_input_tokens"`
	Reasoning     int64 `json:"used_reasoning_tokens"`
	LatencyMS     int64 `json:"used_model_latency_ms"`
	CacheReported bool  `json:"cache_reported"`
}

// UsageCharge is what one model call spent.
type UsageCharge struct {
	InputTokens              int
	OutputTokens             int
	CachedInputTokens        int
	CacheCreationInputTokens int
	ReasoningTokens          int
	LatencyMS                int64
	CacheReported            bool
	ReasoningReported        bool
	CostUSD                  float64
	CostKnown                bool
}

// BudgetExtension raises limits on a run that waits for budget.
type BudgetExtension struct {
	ModelCalls int
	Tokens     int64
	CostUSD    float64
	// DurationSec raises an existing finite duration limit. An unlimited
	// duration stays unlimited, matching token and cost extensions.
	DurationSec int
}

const (
	// DefaultMaxModelCalls is the confirmed per-run main-model cap.
	DefaultMaxModelCalls = 100
	// DefaultMaxToolCalls bounds ordinary broker dispatches.
	DefaultMaxToolCalls = 300
	// DefaultMaxScriptCalls bounds broker calls made from a program.
	DefaultMaxScriptCalls = 50
	// DefaultMaxChildRuns bounds delegated child runs.
	DefaultMaxChildRuns = 4
	// DefaultMaxChildConcurrency is the configured child-scheduling limit.
	DefaultMaxChildConcurrency = 4
	// DefaultRepeatWarning is the confirmed identical-call reminder threshold.
	DefaultRepeatWarning = 3
	// DefaultNoProgressLimit is the placeholder sliding-window length.
	// A later eval may calibrate it. M2 blocks the same operation at this length
	// when the result hash does not change.
	DefaultNoProgressLimit = 4
)

// ChargeKind selects which counter a charge applies to.
type ChargeKind string

const (
	ChargeModel  ChargeKind = "model"
	ChargeTool   ChargeKind = "tool"
	ChargeScript ChargeKind = "script"
	ChargeChild  ChargeKind = "child"
)

// DefaultBudget returns the built-in per-run limits.
func DefaultBudget() Budget {
	return Budget{
		MaxModelCalls:       DefaultMaxModelCalls,
		MaxToolCalls:        DefaultMaxToolCalls,
		MaxScriptCalls:      DefaultMaxScriptCalls,
		MaxChildRuns:        DefaultMaxChildRuns,
		MaxChildConcurrency: DefaultMaxChildConcurrency,
		MaxDurationSec:      0,
	}
}

// DurationErr reports whether the total wall-clock lifetime from createdAt has
// reached MaxDurationSec. Waiting time counts, and resume never moves createdAt.
// A zero limit is unlimited. The comparison uses whole seconds plus nanoseconds
// so the exact boundary is exhausted without converting large limits to a
// potentially overflowing time.Duration.
func (b Budget) DurationErr(createdAt, now time.Time) error {
	if b.MaxDurationSec <= 0 || createdAt.IsZero() || now.Before(createdAt) {
		return nil
	}
	elapsedSeconds := now.Unix() - createdAt.Unix()
	limitSeconds := int64(b.MaxDurationSec)
	if elapsedSeconds != limitSeconds {
		if elapsedSeconds < limitSeconds {
			return nil
		}
	} else if now.Nanosecond() < createdAt.Nanosecond() {
		return nil
	}
	return E(CodeBudget, "run duration budget exhausted").WithLimitKind(LimitDuration)
}

// Charge returns an updated budget or CodeBudget without mutating the receiver.
func (b Budget) Charge(kind ChargeKind, n int) (Budget, error) {
	if n <= 0 {
		return b, E(CodeInvalidArgument, "charge must be positive")
	}
	next := b
	switch kind {
	case ChargeModel:
		if b.UsedModelCalls+n > b.MaxModelCalls {
			return b, E(CodeBudget, "model call budget exhausted")
		}
		if err := b.SpendErr(); err != nil {
			return b, err
		}
		next.UsedModelCalls += n
	case ChargeTool:
		if b.UsedToolCalls+n > b.MaxToolCalls {
			return b, E(CodeBudget, "tool call budget exhausted")
		}
		next.UsedToolCalls += n
	case ChargeScript:
		if b.UsedScriptCalls+n > b.MaxScriptCalls {
			return b, E(CodeBudget, "script call budget exhausted")
		}
		next.UsedScriptCalls += n
	case ChargeChild:
		if b.UsedChildRuns+n > b.MaxChildRuns {
			return b, E(CodeBudget, "child run budget exhausted")
		}
		next.UsedChildRuns += n
	default:
		return b, E(CodeInvalidArgument, "unknown charge kind "+string(kind))
	}
	return next, nil
}

// ChargeNested charges the parent and the child. If either would exceed its
// own cap, both returned budgets are the inputs.
func ChargeNested(parent, child Budget, kind ChargeKind, n int) (Budget, Budget, error) {
	np, err := parent.Charge(kind, n)
	if err != nil {
		return parent, child, err
	}
	nc, err := child.Charge(kind, n)
	if err != nil {
		return parent, child, err
	}
	return np, nc, nil
}

// UsedTokens is the count MaxTokens applies to.
func (b Budget) UsedTokens() int64 {
	return b.UsedInputTokens + b.UsedOutputTokens
}

// SpendErr reports a token or cost limit that has already been reached. A
// model call is refused while it is non-nil.
func (b Budget) SpendErr() error {
	if b.MaxTokens > 0 && b.UsedTokens() >= b.MaxTokens {
		return E(CodeBudget, "token budget exhausted")
	}
	if b.MaxCostUSD > 0 && b.UsedCostUSD >= b.MaxCostUSD {
		return E(CodeBudget, "cost budget exhausted")
	}
	return nil
}

// AddUsage records what a finished model call spent. It never fails: the
// tokens are already spent, and the next model charge is the one refused.
func (b Budget) AddUsage(u UsageCharge) Budget {
	b.UsedInputTokens += int64(max(u.InputTokens, 0))
	b.UsedOutputTokens += int64(max(u.OutputTokens, 0))
	b.UsedCachedInputTokens += int64(max(u.CachedInputTokens, 0))
	b.UsedCacheCreationInputTokens += int64(max(u.CacheCreationInputTokens, 0))
	b.UsedReasoningTokens += int64(max(u.ReasoningTokens, 0))
	b.UsedModelLatencyMS += max(u.LatencyMS, 0)
	b.CacheReported = b.CacheReported || u.CacheReported
	b.ReasoningReported = b.ReasoningReported || u.ReasoningReported
	if u.CostKnown {
		b.PricedModelCalls++
	}
	if u.CostUSD > 0 && !math.IsNaN(u.CostUSD) && !math.IsInf(u.CostUSD, 0) {
		b.UsedCostUSD += u.CostUSD
	}
	return b
}

// Extend raises the limits. A limit that is unlimited (zero) stays unlimited.
func (b Budget) Extend(x BudgetExtension) (Budget, error) {
	if x.ModelCalls < 0 || x.Tokens < 0 || x.CostUSD < 0 || x.DurationSec < 0 || math.IsNaN(x.CostUSD) || math.IsInf(x.CostUSD, 0) {
		return b, E(CodeInvalidArgument, "budget extension must not be negative")
	}
	if x.ModelCalls == 0 && x.Tokens == 0 && x.CostUSD == 0 && x.DurationSec == 0 {
		return b, E(CodeInvalidArgument, "budget extension must add model calls, tokens, cost, or duration")
	}
	b.MaxModelCalls += x.ModelCalls
	if b.MaxTokens > 0 {
		b.MaxTokens += x.Tokens
	}
	if b.MaxCostUSD > 0 {
		b.MaxCostUSD += x.CostUSD
	}
	if b.MaxDurationSec > 0 {
		b.MaxDurationSec += x.DurationSec
	}
	return b, nil
}
