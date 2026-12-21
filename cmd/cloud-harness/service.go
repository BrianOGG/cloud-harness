package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

const userUnit = "cloud-harness.service"

func cmdService(args []string, stdout, stderr io.Writer) int {
	if runtime.GOOS != "linux" {
		_, _ = fmt.Fprintln(stderr, "systemd 用户服务仅支持 Linux。")
		return 1
	}
	run := func(args ...string) int {
		cmd := exec.Command("systemctl", append([]string{"--user", "--no-pager"}, args...)...)
		cmd.Stdout, cmd.Stderr = stdout, stderr
		if err := cmd.Run(); err != nil {
			_, _ = fmt.Fprintln(stderr, "systemctl 执行失败，请检查用户会话与 systemd 用户总线。", err)
			return 1
		}
		return 0
	}
	if len(args) == 1 {
		switch args[0] {
		case "start", "restart", "stop", "status":
			return run(args[0], userUnit)
		}
	}
	if len(args) == 0 || args[0] != "install" {
		_, _ = fmt.Fprintln(stderr, "用法：cloud-harness service install [--workspace 目录] | start | restart | stop | status")
		return 2
	}
	fs := flag.NewFlagSet("service install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	workspace := fs.String("workspace", ".", "服务工作区")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 {
		return 2
	}
	if err := installUserUnit(*workspace); err != nil {
		printCLIError(stderr, err)
		return 1
	}
	if run("daemon-reload") != 0 || run("enable", userUnit) != 0 {
		return 1
	}
	return run("restart", userUnit)
}

// Use the installed binary itself so updates at the same path take effect on
// restart. Quote percent specifiers and disable systemd environment expansion.
func installUserUnit(workspace string) error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	workspace, err = filepath.Abs(workspace)
	if err != nil {
		return err
	}
	info, err := os.Stat(workspace)
	if err != nil || !info.IsDir() {
		return errors.New("工作区必须是已有目录。")
	}
	quote := func(path string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(path) + `"`
	}
	if strings.ContainsAny(binary+workspace, "\r\n") {
		return errors.New("服务路径不能包含换行符。")
	}
	unit := fmt.Sprintf(`[Unit]
Description=Cloud Harness
After=network.target

[Service]
Type=notify
ExecStart=:%s serve --user-service --addr 127.0.0.1:0 --workspace %s
RuntimeDirectory=cloud-harness
RuntimeDirectoryMode=0700
UMask=0077
Restart=on-failure
RestartSec=5
TimeoutStopSec=30
KillMode=mixed

[Install]
WantedBy=default.target
`, quote(binary), quote(workspace))
	dir = filepath.Join(dir, "systemd", "user")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".cloud-harness-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, writeErr := f.WriteString(unit)
	if err := f.Close(); err != nil {
		return err
	}
	if writeErr != nil {
		return writeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, userUnit))
}

func adminSocket() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if runtime.GOOS != "linux" || !filepath.IsAbs(dir) {
		return ""
	}
	return filepath.Join(dir, "cloud-harness", "admin.sock")
}

func configureUserService(cfg *config.Config, desktop bool) error {
	local, err := config.IsLoopback(cfg.ListenAddr)
	if err != nil || !local || desktop || adminSocket() == "" {
		return errors.New("用户服务需要 Linux 用户运行目录和本机回环地址。")
	}
	if cfg.HTTPToken == "" {
		var secret [32]byte
		_, _ = rand.Read(secret[:])
		cfg.HTTPToken = hex.EncodeToString(secret[:])
	}
	return nil
}

// Do not let systemctl report success until a subsequent management command
// can connect. Binding the TCP socket alone precedes database initialization.
func notifyServiceReady() error {
	socket := os.Getenv("NOTIFY_SOCKET")
	if socket == "" {
		return nil
	}
	conn, err := net.Dial("unixgram", socket)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_, err = io.WriteString(conn, "READY=1")
	return err
}

// The private systemd RuntimeDirectory supplies local owner authentication.
// Keep the primary bearer inside this process and restrict the bridge to the
// management endpoints used by the CLI.
func startServiceAdmin(primary *http.Server, token string) (func(), error) {
	path := adminSocket()
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil || !dir.IsDir() || dir.Mode().Perm() != 0700 || token == "" {
		return nil, errors.New("需要 systemd 创建的私有运行目录（0700）。")
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	owner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host, r.RemoteAddr = "127.0.0.1", "127.0.0.1:0"
		r.Header.Set("Authorization", "Bearer "+token)
		primary.Handler.ServeHTTP(w, r)
	})
	mux.Handle("/v1/settings/remote/service", owner)
	mux.Handle("/v1/bot", owner)
	mux.Handle("/v1/devices", owner)
	mux.Handle("/v1/devices/{id}", owner)
	admin := &http.Server{Handler: mux, ReadHeaderTimeout: primary.ReadHeaderTimeout, ReadTimeout: primary.ReadTimeout, WriteTimeout: primary.WriteTimeout, IdleTimeout: primary.IdleTimeout}
	go func() {
		if err := admin.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			_, _ = fmt.Fprintln(os.Stderr, "管理套接字中断：", err)
		}
	}()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if admin.Shutdown(ctx) != nil {
			_ = admin.Close()
		}
	}, nil
}
