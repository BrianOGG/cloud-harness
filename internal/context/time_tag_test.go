package context

import (
	"testing"
	"time"
)

func TestFormatMessageTimeTagAndGapThresholds(t *testing.T) {
	origLocal := time.Local
	t.Cleanup(func() { time.Local = origLocal })

	time.Local = time.UTC
	base := time.Date(2026, 12, 3, 10, 0, 12, 0, time.UTC)

	if got := FormatMessageTimeTag(time.Time{}, base); got != "" {
		t.Fatalf("zero time = %q, want empty", got)
	}
	if got := FormatMessageTimeTag(base, time.Time{}); got != "[2026-12-03 10:00 UTC]" {
		t.Fatalf("first turn = %q", got)
	}
	if got := FormatMessageTimeTag(base.Add(15*time.Minute), base); got != "[2026-12-03 10:15 UTC]" {
		t.Fatalf("15m gap should omit delta, got %q", got)
	}
	if got := FormatMessageTimeTag(base.Add(45*time.Minute), base); got != "[2026-12-03 10:45 UTC (+45m)]" {
		t.Fatalf("45m gap = %q", got)
	}
	if got := FormatMessageTimeTag(base.Add(5*time.Hour), base); got != "[2026-12-03 15:00 UTC (+5h)]" {
		t.Fatalf("5h gap = %q", got)
	}
	if got := FormatMessageTimeTag(base.Add(72*time.Hour), base); got != "[2026-12-06 10:00 UTC (+3d)]" {
		t.Fatalf("3d gap = %q", got)
	}

	// Non-UTC timezone renders explicit numeric offset.
	time.Local = time.FixedZone("CST", 8*3600)
	if got := FormatMessageTimeTag(base, time.Time{}); got != "[2026-12-03 18:00 +08:00]" {
		t.Fatalf("CST timestamp = %q", got)
	}
	if got := FormatDateTimestamp(base); got != "2026-12-03" {
		t.Fatalf("date = %q", got)
	}
}

func TestEstimateCountsMessageTimeTag(t *testing.T) {
	plain := Estimate([]Message{{Role: "user", Content: "hi"}})
	tagged := Estimate([]Message{{Role: "user", Content: "hi", TimeTag: "[2026-12-03 18:00 +08:00 (+3d)]"}})
	if tagged <= plain {
		t.Fatalf("Estimate did not count TimeTag: plain=%d tagged=%d", plain, tagged)
	}
}
