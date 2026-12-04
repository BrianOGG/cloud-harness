package domain

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

func TestBudgetAddUsageTracksBreakdownAndReportedFields(t *testing.T) {
	b := Budget{}.AddUsage(UsageCharge{
		InputTokens: 100, OutputTokens: 40, CachedInputTokens: 30,
		CacheCreationInputTokens: 12, ReasoningTokens: 9, LatencyMS: 1250, CacheReported: true,
	})
	b = b.AddUsage(UsageCharge{InputTokens: 5, OutputTokens: 2, LatencyMS: 350, ReasoningReported: true, CostKnown: true})
	if b.PricedModelCalls != 1 || b.UsedCostUSD != 0 {
		t.Fatalf("expected one known-zero cost and one unknown cost: %+v", b)
	}
	if b.UsedInputTokens != 105 || b.UsedOutputTokens != 42 || b.UsedCachedInputTokens != 30 ||
		b.UsedCacheCreationInputTokens != 12 || b.UsedReasoningTokens != 9 || b.UsedModelLatencyMS != 1600 ||
		!b.CacheReported || !b.ReasoningReported {
		t.Fatalf("budget usage breakdown=%+v", b)
	}
}

func TestBudgetReadsLegacyJSONWithoutUsageBreakdown(t *testing.T) {
	var b Budget
	if err := json.Unmarshal([]byte(`{"max_tokens":100,"used_input_tokens":12,"used_output_tokens":4,"used_cached_input_tokens":3}`), &b); err != nil {
		t.Fatal(err)
	}
	if b.UsedInputTokens != 12 || b.UsedOutputTokens != 4 || b.UsedCachedInputTokens != 3 ||
		b.UsedCacheCreationInputTokens != 0 || b.UsedReasoningTokens != 0 || b.CacheReported || b.ReasoningReported ||
		b.MaxDurationSec != 0 {
		t.Fatalf("legacy budget decoded incorrectly: %+v", b)
	}
}

func TestUsageLegacyJSONAndReportedZeroRoundTrip(t *testing.T) {
	var usage Usage
	if err := json.Unmarshal([]byte(`{"input_tokens":12,"output_tokens":4,"cached_input_tokens":3}`), &usage); err != nil {
		t.Fatal(err)
	}
	if usage.CacheReported || usage.ReasoningReported || usage.CacheCreationInputTokens != 0 || usage.ReasoningTokens != 0 {
		t.Fatalf("legacy usage=%+v", usage)
	}
	zero := Usage{CacheReported: true, ReasoningReported: true}
	raw, err := json.Marshal(zero)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip Usage
	if err := json.Unmarshal(raw, &roundTrip); err != nil || roundTrip != zero {
		t.Fatalf("zero usage=%+v err=%v", roundTrip, err)
	}
}

func TestTokenAndCostLimitsRefuseTheNextModelCall(t *testing.T) {
	b := Budget{MaxModelCalls: 10, MaxToolCalls: 10, MaxTokens: 100, MaxCostUSD: 0.5}
	b, err := b.Charge(ChargeModel, 1)
	if err != nil {
		t.Fatal(err)
	}
	// A call that is already paid for is recorded even when it crosses the limit.
	b = b.AddUsage(UsageCharge{InputTokens: 90, OutputTokens: 30, CachedInputTokens: 40, CostUSD: 0.1})
	if b.UsedTokens() != 120 || b.UsedInputTokens != 90 || b.UsedOutputTokens != 30 || b.UsedCachedInputTokens != 40 || b.UsedCostUSD != 0.1 {
		t.Fatalf("usage not recorded: %+v", b)
	}
	if _, err := b.Charge(ChargeModel, 1); !IsCode(err, CodeBudget) || err.Error() == "" {
		t.Fatalf("model call past the token limit: %v", err)
	}
	if _, err := b.Charge(ChargeTool, 1); err != nil {
		t.Fatalf("token limit refused a tool call: %v", err)
	}

	cost := Budget{MaxModelCalls: 10, MaxCostUSD: 0.5}.AddUsage(UsageCharge{InputTokens: 1, CostUSD: 0.5})
	if _, err := cost.Charge(ChargeModel, 1); !IsCode(err, CodeBudget) {
		t.Fatalf("model call past the cost limit: %v", err)
	}
	unlimited := Budget{MaxModelCalls: 10}.AddUsage(UsageCharge{InputTokens: 1 << 40, CostUSD: 1e9})
	if _, err := unlimited.Charge(ChargeModel, 1); err != nil {
		t.Fatalf("zero limits are unlimited: %v", err)
	}
	bad := Budget{}.AddUsage(UsageCharge{InputTokens: -5, OutputTokens: -5, CostUSD: math.NaN()})
	if bad.UsedTokens() != 0 || bad.UsedCostUSD != 0 {
		t.Fatalf("invalid usage was recorded: %+v", bad)
	}
}

func TestBudgetExtendRaisesOnlyExistingLimits(t *testing.T) {
	b := Budget{MaxModelCalls: 1, MaxTokens: 100, MaxCostUSD: 1}
	got, err := b.Extend(BudgetExtension{ModelCalls: 2, Tokens: 50, CostUSD: 0.25})
	if err != nil || got.MaxModelCalls != 3 || got.MaxTokens != 150 || got.MaxCostUSD != 1.25 {
		t.Fatalf("extended=%+v err=%v", got, err)
	}
	got, err = Budget{MaxModelCalls: 1}.Extend(BudgetExtension{Tokens: 50, CostUSD: 1})
	if err != nil || got.MaxTokens != 0 || got.MaxCostUSD != 0 {
		t.Fatalf("an unlimited limit became limited: %+v err=%v", got, err)
	}
	for _, x := range []BudgetExtension{{}, {ModelCalls: -1}, {Tokens: -1}, {CostUSD: -1}, {DurationSec: -1}, {CostUSD: math.Inf(1)}, {CostUSD: math.NaN()}} {
		if _, err := b.Extend(x); !IsCode(err, CodeInvalidArgument) {
			t.Fatalf("extension %+v accepted: %v", x, err)
		}
	}
}

func TestDefaultBudgetKeepsExistingLimitsAndAddsChildConcurrency(t *testing.T) {
	b := DefaultBudget()
	if b.MaxModelCalls != DefaultMaxModelCalls ||
		b.MaxToolCalls != DefaultMaxToolCalls ||
		b.MaxScriptCalls != DefaultMaxScriptCalls ||
		b.MaxChildRuns != DefaultMaxChildRuns ||
		b.MaxChildConcurrency != DefaultMaxChildConcurrency ||
		b.MaxDurationSec != 0 {
		t.Fatalf("default budget = %+v", b)
	}
	if DefaultMaxChildConcurrency != 4 || DefaultRepeatWarning != 3 || DefaultNoProgressLimit != 4 {
		t.Fatalf("runtime defaults drifted: child concurrency=%d repeat=%d no-progress=%d", DefaultMaxChildConcurrency, DefaultRepeatWarning, DefaultNoProgressLimit)
	}
}

func TestBudgetMaxDurationSecJSONRoundTrip(t *testing.T) {
	want := Budget{MaxDurationSec: 90}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["max_duration_sec"]) != "90" {
		t.Fatalf("max_duration_sec missing from JSON: %s", raw)
	}
	var got Budget
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.MaxDurationSec != 90 {
		t.Fatalf("round trip = %+v", got)
	}
}

func TestBudgetDurationLimitUsesCreatedAtWallClock(t *testing.T) {
	created := time.Date(2026, 12, 4, 10, 0, 0, 400_000_000, time.UTC)
	limited := Budget{MaxDurationSec: 10}
	for _, tc := range []struct {
		name string
		now  time.Time
		want bool
	}{
		{name: "before", now: created.Add(10*time.Second - time.Nanosecond)},
		{name: "exact boundary", now: created.Add(10 * time.Second), want: true},
		{name: "after", now: created.Add(11 * time.Second), want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := limited.DurationErr(created, tc.now)
			if tc.want {
				if !IsCode(err, CodeBudget) || asDomain(err).LimitKind != LimitDuration {
					t.Fatalf("duration error = %v", err)
				}
			} else if err != nil {
				t.Fatalf("duration refused before boundary: %v", err)
			}
		})
	}
	if err := (Budget{}).DurationErr(created, created.Add(100*365*24*time.Hour)); err != nil {
		t.Fatalf("zero duration was not unlimited: %v", err)
	}
	if err := limited.DurationErr(time.Time{}, created.Add(time.Hour)); err != nil {
		t.Fatalf("missing CreatedAt invented a deadline: %v", err)
	}
}

func TestBudgetExtendDurationOnlyAndKeepUnlimited(t *testing.T) {
	b := Budget{MaxDurationSec: 10, UsedModelCalls: 3}
	got, err := b.Extend(BudgetExtension{DurationSec: 5})
	if err != nil || got.MaxDurationSec != 15 || got.UsedModelCalls != 3 || b.MaxDurationSec != 10 {
		t.Fatalf("duration extension=%+v original=%+v err=%v", got, b, err)
	}
	unlimited, err := (Budget{MaxDurationSec: 0}).Extend(BudgetExtension{DurationSec: 5})
	if err != nil || unlimited.MaxDurationSec != 0 {
		t.Fatalf("unlimited duration became limited: %+v %v", unlimited, err)
	}
}
