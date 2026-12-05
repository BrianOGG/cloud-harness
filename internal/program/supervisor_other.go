//go:build !linux

package program

import "context"

func supervise(context.Context, wire, Invoker) (Result, error) {
	reason := staticDisableReason()
	return Result{Probe: Probe{GOOS: "disabled", Reason: reason}}, disabled(reason)
}
