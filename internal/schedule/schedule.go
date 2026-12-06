// Package schedule evaluates the Cron expressions used by scheduled tasks.
package schedule

import (
	"strings"
	"time"
	_ "time/tzdata" // Windows and minimal images ship no zone database.

	"github.com/robfig/cron/v3"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

// Standard five-field expressions only. Descriptors such as @every would
// bypass the minimum interval, and a TZ= prefix would bypass Location.
var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// Location resolves an IANA name. The empty name is the server's local zone.
func Location(name string) (*time.Location, error) {
	if name == "" {
		return time.Local, nil
	}
	if name == "Local" {
		return nil, domain.E(domain.CodeInvalidArgument, "时区应为 IANA 名称，例如 Asia/Shanghai")
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, domain.E(domain.CodeInvalidArgument, "时区应为 IANA 名称，例如 Asia/Shanghai")
	}
	return loc, nil
}

// Next returns the first matching instant strictly after the given one.
func Next(expr, timezone string, after time.Time) (time.Time, error) {
	loc, err := Location(timezone)
	if err != nil {
		return time.Time{}, err
	}
	if len(expr) > 200 || strings.ContainsAny(expr, "=@") {
		return time.Time{}, invalid()
	}
	spec, err := parser.Parse(expr)
	if err != nil {
		return time.Time{}, invalid()
	}
	next := spec.Next(after.In(loc))
	if next.IsZero() {
		// e.g. "0 0 31 2 *" parses but never fires.
		return time.Time{}, domain.E(domain.CodeInvalidArgument, "Cron 表达式没有可触发的时间")
	}
	return next, nil
}

func invalid() error {
	return domain.E(domain.CodeInvalidArgument, "Cron 表达式应为 5 段：分 时 日 月 周，例如 0 9 * * 1-5")
}
