package transport

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type tailscaleInfo struct {
	cli   string
	state string
	host  string
}

func tailscaleCLI() string {
	for _, path := range []string{"tailscale", "/Applications/Tailscale.app/Contents/MacOS/Tailscale", "/opt/homebrew/bin/tailscale", "/usr/local/bin/tailscale", "/usr/bin/tailscale"} {
		if file, err := exec.LookPath(path); err == nil && filepath.IsAbs(file) {
			return file
		}
	}
	return ""
}

func (ts tailscaleInfo) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, ts.cli, args...)
	// The macOS app bundle doubles as the CLI, even when launched by Finder.
	cmd.Env = []string{"TAILSCALE_BE_CLI=1", "HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH")}
	cmd.WaitDelay = time.Second
	return cmd
}

func detectTailscale(parent context.Context) tailscaleInfo {
	ts := tailscaleInfo{cli: tailscaleCLI(), state: "missing"}
	if ts.cli == "" {
		return ts
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	ts.state = "offline"
	data, err := ts.command(ctx, "status", "--json").Output()
	var status struct {
		BackendState string
		Self         struct{ DNSName string }
	}
	if err == nil && json.Unmarshal(data, &status) == nil && status.BackendState == "Running" {
		ts.host = strings.TrimSuffix(status.Self.DNSName, ".")
		if ts.host != "" && !strings.ContainsAny(ts.host, " /:@?#") {
			ts.state = "ready"
		}
	}
	return ts
}

// Foreground Serve removes only this session's mapping when the child exits.
// Do not reset the host's other services or create persistent Funnel routes.
func (ts tailscaleInfo) serve(startup, life context.Context, port int, address, upstream string) (<-chan struct{}, error) {
	cmd := ts.command(life, "serve", "--https="+strconv.Itoa(port), "http://"+upstream)
	reader, writer := io.Pipe()
	cmd.Stdout = writer
	cmd.Stderr = writer
	if err := cmd.Start(); err != nil {
		return nil, errors.New("无法启动 Tailscale Serve。")
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		_ = writer.Close()
		close(exited)
	}()
	result := make(chan error, 1)
	go func() {
		defer func() { _ = reader.Close() }()
		scanner := bufio.NewScanner(reader)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			switch {
			case strings.TrimSuffix(line, "/") == address:
				result <- nil
			case strings.Contains(line, "https://login.tailscale.com/"):
				result <- errors.New("请在 Tailscale 管理台的 DNS 设置中启用 HTTPS 证书后重试。")
			default:
				continue
			}
			_, _ = io.Copy(io.Discard, reader)
			return
		}
		result <- errors.New("无法启动 Tailscale Serve，请检查当前用户的 Serve 权限或更换 HTTPS 端口。")
	}()
	select {
	case err := <-result:
		return exited, err
	case <-startup.Done():
		return nil, startup.Err()
	case <-time.After(10 * time.Second):
		return nil, errors.New("启动 Tailscale Serve 超时，请确认已启用 HTTPS 证书。")
	}
}
