package browser

import "testing"

func TestDevToolsPathFromListeningLine(t *testing.T) {
	stderr := &tailBuffer{}
	_, _ = stderr.Write([]byte("noise\nDevTools listening on ws://127.0.0.1:43593/devtools/browser/e87133a0-a681-44e3-8129-9d6a988b0c6f\nmore\n"))
	path, ok := devToolsPathFromListeningLine(stderr, 43593)
	if !ok || path != "/devtools/browser/e87133a0-a681-44e3-8129-9d6a988b0c6f" {
		t.Fatalf("path=%q ok=%v", path, ok)
	}
	if _, ok := devToolsPathFromListeningLine(stderr, 1234); ok {
		t.Fatal("accepted a DevTools URL for a different port")
	}
	foreign := &tailBuffer{}
	_, _ = foreign.Write([]byte("DevTools listening on ws://192.168.1.1:43593/devtools/browser/abcd\n"))
	if _, ok := devToolsPathFromListeningLine(foreign, 43593); ok {
		t.Fatal("accepted a non-loopback DevTools URL")
	}
}
