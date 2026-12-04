package runtime

import (
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func TestRepeatReminderAndNoProgress(t *testing.T) {
	fp := Fingerprint("read_file", []byte(`{"path":"a"}`))
	var obs []Observation
	for i := 0; i < 2; i++ {
		obs = append(obs, Observation{Fingerprint: fp, ResultHash: "h"})
	}
	if NeedsRepeatReminder(obs) {
		t.Fatal("two calls should not warn")
	}
	obs = append(obs, Observation{Fingerprint: fp, ResultHash: "h"})
	if !NeedsRepeatReminder(obs) {
		t.Fatal("three identical calls should warn")
	}
	if Blocked(obs, fp) {
		t.Fatal("three calls should not yet block")
	}
	obs = append(obs, Observation{Fingerprint: fp, ResultHash: "h"})
	if !Blocked(obs, fp) {
		t.Fatal("four identical results should block")
	}
	if domain.DefaultRepeatWarning != 3 || domain.DefaultNoProgressLimit != 4 {
		t.Fatal("thresholds drifted")
	}
	alt := []Observation{
		{Fingerprint: "A", ResultHash: "1"},
		{Fingerprint: "B", ResultHash: "2"},
		{Fingerprint: "A", ResultHash: "1"},
		{Fingerprint: "B", ResultHash: "2"},
	}
	if !AlternatingNoProgress(alt) {
		t.Fatal("A-B-A-B with stable hashes is no progress")
	}
	alt[3].ResultHash = "changed"
	if AlternatingNoProgress(alt) {
		t.Fatal("a changed result is progress")
	}
}

func TestRepeatReminderConfiguredThresholdBoundaries(t *testing.T) {
	fp := Fingerprint("read_file", []byte(`{"path":"a"}`))
	obs := []Observation{{Fingerprint: fp, ResultHash: "h"}}
	if NeedsRepeatReminderWithThreshold(obs, 2) {
		t.Fatal("one call warned at threshold two")
	}
	obs = append(obs, Observation{Fingerprint: fp, ResultHash: "h"})
	if !NeedsRepeatReminderWithThreshold(obs, 2) {
		t.Fatal("two identical calls did not warn at threshold two")
	}
	if NeedsRepeatReminder(obs) {
		t.Fatal("default threshold changed")
	}
	for len(obs) < 5 {
		obs = append(obs, Observation{Fingerprint: fp, ResultHash: "h"})
	}
	if !NeedsRepeatReminderWithThreshold(obs, 5) {
		t.Fatal("five identical calls did not warn at threshold five")
	}
	obs[4].Fingerprint = "different"
	if NeedsRepeatReminderWithThreshold(obs, 5) {
		t.Fatal("a non-identical tail warned")
	}
	for _, threshold := range []int{-1, 1} {
		if NeedsRepeatReminderWithThreshold(obs, threshold) {
			t.Fatalf("invalid repeat threshold %d matched", threshold)
		}
	}
}

func TestBlockedConfiguredThresholdBoundaries(t *testing.T) {
	fp := Fingerprint("read_file", []byte(`{"path":"a"}`))
	var obs []Observation
	for i := 0; i < 4; i++ {
		obs = append(obs, Observation{Fingerprint: fp, ResultHash: "h"})
	}
	if BlockedWithThreshold(obs, fp, 5) {
		t.Fatal("four calls blocked at threshold five")
	}
	obs = append(obs, Observation{Fingerprint: fp, ResultHash: "h"})
	if !BlockedWithThreshold(obs, fp, 5) {
		t.Fatal("five stable calls did not block at threshold five")
	}
	obs[4].ResultHash = "changed"
	if BlockedWithThreshold(obs, fp, 5) {
		t.Fatal("a changed result was treated as no progress")
	}
	for _, threshold := range []int{-1, 3} {
		if BlockedWithThreshold(obs, fp, threshold) {
			t.Fatalf("invalid no-progress threshold %d matched", threshold)
		}
	}
}

func TestAlternatingNoProgressConfiguredThresholdBoundaries(t *testing.T) {
	four := []Observation{
		{Fingerprint: "A", ResultHash: "1"},
		{Fingerprint: "B", ResultHash: "2"},
		{Fingerprint: "A", ResultHash: "1"},
		{Fingerprint: "B", ResultHash: "2"},
	}
	if AlternatingNoProgressWithThreshold(four, 5) {
		t.Fatal("four observations matched a five-observation window")
	}
	five := append(append([]Observation(nil), four...), Observation{Fingerprint: "A", ResultHash: "1"})
	if !AlternatingNoProgressWithThreshold(five, 5) {
		t.Fatal("A-B-A-B-A did not match a five-observation window")
	}
	six := append(append([]Observation(nil), five...), Observation{Fingerprint: "B", ResultHash: "2"})
	if !AlternatingNoProgressWithThreshold(six, 6) {
		t.Fatal("A-B-A-B-A-B did not match a six-observation window")
	}
	six[5].ResultHash = "changed"
	if AlternatingNoProgressWithThreshold(six, 6) {
		t.Fatal("a changed alternating result was treated as no progress")
	}
	for _, threshold := range []int{-1, 3} {
		if AlternatingNoProgressWithThreshold(four, threshold) {
			t.Fatalf("invalid alternating threshold %d matched", threshold)
		}
	}
}

func TestRepeatReminderTextUsesConfiguredThreshold(t *testing.T) {
	if got := RepeatReminderForThreshold(0); got != RepeatReminder {
		t.Fatalf("default reminder changed: %q", got)
	}
	if got := RepeatReminderForThreshold(domain.DefaultRepeatWarning); got != RepeatReminder {
		t.Fatalf("explicit default reminder changed: %q", got)
	}
	if got := RepeatReminderForThreshold(5); !strings.Contains(got, "repeated 5 times") {
		t.Fatalf("custom reminder = %q", got)
	}
}
