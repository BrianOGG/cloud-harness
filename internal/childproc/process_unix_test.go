//go:build unix

package childproc

import (
	"context"
	"io"
	"os/exec"
	"testing"
	"time"
)

func TestTimeoutWithChildHoldingOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 5 & wait")
	Configure(cmd)
	defer Cleanup(cmd)
	cmd.Stdout = io.Discard
	started := time.Now()
	if err := cmd.Run(); err == nil || ctx.Err() == nil || time.Since(started) > 2*time.Second {
		t.Fatalf("supervised command failed to honor deadline: %v after %v", err, time.Since(started))
	}
}
