package schedule

import (
	"testing"
	"time"
)

func TestNextHonoursTimezoneAndDST(t *testing.T) {
	after := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ expr, zone, want string }{
		{"0 9 * * 1-5", "Asia/Shanghai", "2026-03-09T01:00:00Z"},
		{"0 9 * * *", "America/New_York", "2026-03-07T14:00:00Z"},
		// Clocks move forward on 8 March; 09:00 local is an hour earlier in UTC.
		{"0 9 8 3 *", "America/New_York", "2026-03-08T13:00:00Z"},
		{"*/15 * * * *", "UTC", "2026-03-07T12:15:00Z"},
		// Lord Howe moves forward 30 minutes at 02:00 on 4 October.
		{"0 3 4 10 *", "Australia/Lord_Howe", "2026-10-03T16:00:00Z"},
		{"0 3 5 10 *", "Australia/Lord_Howe", "2026-10-04T16:00:00Z"},
	} {
		got, err := Next(tc.expr, tc.zone, after)
		if err != nil || got.UTC().Format(time.RFC3339) != tc.want {
			t.Errorf("Next(%q, %q) = %v, %v; want %s", tc.expr, tc.zone, got.UTC(), err, tc.want)
		}
	}
}

func TestNextRejectsUnsupportedInput(t *testing.T) {
	for _, tc := range []struct{ expr, zone string }{
		{"", "UTC"}, {"* * * *", "UTC"}, {"* * * * * *", "UTC"}, {"@every 1s", "UTC"},
		{"TZ=UTC 0 9 * * *", "UTC"}, {"CRON_TZ=UTC 0 9 * * *", "UTC"}, {"61 * * * *", "UTC"},
		{"0 0 31 2 *", "UTC"}, {"0 0 31 2 *", "America/New_York"}, {"0 0 31 2 *", "Australia/Lord_Howe"},
		{"0 9 * * *", "Mars/Olympus"}, {"0 9 * * *", "Local"},
	} {
		if got, err := Next(tc.expr, tc.zone, time.Now()); err == nil {
			t.Errorf("Next(%q, %q) = %v, want error", tc.expr, tc.zone, got)
		}
	}
}
