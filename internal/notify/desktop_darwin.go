package notify

import (
	"context"
	"os/exec"
)

type desktop struct{}

func newDesktop() (Channel, error) { return &desktop{}, nil }

func (*desktop) Send(ctx context.Context, event Event) error {
	// Pass notification text as arguments, never as AppleScript source.
	const script = `on run argv
 display notification (item 2 of argv) with title (item 1 of argv)
end run`
	return exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script, "Cloud Harness · "+event.EventType, notificationBody(event)).Run()
}
