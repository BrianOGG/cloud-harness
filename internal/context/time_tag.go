package context

import (
	"fmt"
	"time"
)

const minGapAnnotation = 30 * time.Minute

// FormatMessageTimeTag formats an immutable, cache-friendly timestamp tag for a
// user message. Because both at and prevAt are fixed persisted timestamps, the
// tag for turn N is byte-for-byte identical when turn N executes and later when
// turn N is replayed in conversation history, preserving provider prefix cache.
func FormatMessageTimeTag(at, prevAt time.Time) string {
	if at.IsZero() {
		return ""
	}
	stamp := FormatMinuteTimestamp(at)
	if !prevAt.IsZero() {
		if gap := at.Sub(prevAt); gap >= minGapAnnotation {
			return "[" + stamp + " (" + formatGap(gap) + ")]"
		}
	}
	return "[" + stamp + "]"
}

// FormatMinuteTimestamp formats a timestamp at minute granularity with an
// explicit timezone offset (e.g. "2026-12-03 10:48 UTC" or "2026-12-03 18:48 +08:00").
func FormatMinuteTimestamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	t := at.Local()
	_, offset := t.Zone()
	if offset == 0 {
		return t.UTC().Format("2006-01-02 15:04 UTC")
	}
	return t.Format("2006-01-02 15:04 -07:00")
}

// FormatDateTimestamp formats a timestamp as a compact calendar date (YYYY-MM-DD)
// in the server's local timezone for long-lived memories.
func FormatDateTimestamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.Local().Format("2006-01-02")
}

func formatGap(d time.Duration) string {
	if d < 2*time.Hour {
		return fmt.Sprintf("+%dm", int(d/time.Minute))
	}
	if d < 48*time.Hour {
		return fmt.Sprintf("+%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("+%dd", int(d/(24*time.Hour)))
}
