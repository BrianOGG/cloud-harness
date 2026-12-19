//go:build linux || darwin

package transport

import (
	"path/filepath"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"golang.org/x/sys/unix"
)

func TestWorkspaceUploadRejectsNamedPipe(t *testing.T) {
	var server Server
	dir := t.TempDir()
	pipe := filepath.Join(dir, "pipe")
	if err := unix.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	// Keep a reader open so a regression fails instead of hanging the suite.
	reader, err := unix.Open(pipe, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(reader) }()
	body := workspaceFileUploadRequest{Data: []byte("upload")}
	if err := server.writeWorkspaceChunk(pipe, body); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("expected conflict for named pipe, got %v", err)
	}
	if err := server.writeWorkspaceChunk(filepath.Join(dir, "regular.txt"), body); err != nil {
		t.Fatal(err)
	}
}
