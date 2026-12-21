package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

type localAdmin struct {
	address string
	token   string
	client  http.Client
}

func newLocalAdmin(address string) (*localAdmin, error) {
	transport := &http.Transport{DisableKeepAlives: true}
	admin := &localAdmin{client: http.Client{
		Transport: transport, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if socket := adminSocket(); address == "" && socket != "" {
		if _, err := os.Lstat(socket); err == nil {
			admin.address = "127.0.0.1"
			transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			}
			return admin, nil
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	cfg, err := config.Load("", nil)
	if err != nil {
		return nil, errors.New("无法读取本机服务配置。")
	}
	if address == "" {
		address = cfg.ListenAddr
	}
	host, port, err := net.SplitHostPort(address)
	n, portErr := strconv.ParseUint(port, 10, 16)
	if host == "localhost" {
		host = "127.0.0.1"
	}
	if err != nil || portErr != nil || n == 0 || !net.ParseIP(host).IsLoopback() {
		return nil, errors.New("管理命令仅支持本机回环地址，例如 127.0.0.1:19421。")
	}
	if cfg.HTTPToken == "" {
		return nil, errors.New("请启动用户服务，或通过 CLOUD_HARNESS_HTTP_TOKEN 配置本机服务令牌。")
	}
	admin.address, admin.token = net.JoinHostPort(host, port), cfg.HTTPToken
	return admin, nil
}

func (a *localAdmin) do(method, path string, data, result any) error {
	var body io.Reader
	if data != nil {
		raw, err := json.Marshal(data)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, "http://"+a.address+path, body)
	if err != nil {
		return errors.New("管理请求无效。")
	}
	req.Header.Set("Content-Type", "application/json")
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return errors.New("无法连接本机服务，请检查服务状态与地址。")
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("本机鉴权失败，请检查服务令牌与权限。")
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return errors.New("未找到资源或服务版本不支持此操作。")
	case http.StatusConflict:
		return errors.New("设置冲突，请检查当前连接方式和配置目录权限。")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("本机服务请求失败（HTTP %d）。", resp.StatusCode)
	}
	if result != nil && json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(result) != nil {
		return errors.New("本机服务响应格式无效。")
	}
	return nil
}

type adminDevice struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Scope string `json:"scope"`
}

type adminBot struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Enabled     bool   `json:"enabled"`
	MainID      string `json:"main_id"`
	AutoFetchMB int64  `json:"auto_fetch_mb"`
	Peers       []struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		URL          string `json:"url"`
		Workspace    string `json:"workspace"`
		Capabilities string `json:"capabilities"`
	} `json:"peers"`
}

type adminRemote struct {
	Enabled   bool   `json:"enabled"`
	Autostart bool   `json:"autostart"`
	Address   string `json:"address,omitempty"`
	Mode      string `json:"mode,omitempty"`
	Port      int    `json:"port,omitempty"`
	Tailscale string `json:"tailscale,omitempty"`
	Message   string `json:"message,omitempty"`
}

func cmdAdmin(args []string, stdout, stderr io.Writer) int {
	if len(args) < 2 {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	command := args[0] + " " + args[1]
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	address := fs.String("addr", "", "本机服务回环地址和端口")
	method, path := http.MethodGet, "/v1/"+args[0]
	var body, result any
	switch command {
	case "remote status", "remote enable", "remote disable":
		path = "/v1/settings/remote/service"
		port := 8443
		if args[1] == "enable" {
			fs.IntVar(&port, "port", 8443, "Tailscale Serve HTTPS 端口")
		}
		if fs.Parse(args[2:]) != nil || fs.NArg() != 0 || port < 1 || port > 65535 {
			_, _ = fmt.Fprintln(stderr, "请指定 1–65535 的 HTTPS 端口。")
			return 2
		}
		switch args[1] {
		case "enable":
			method, body = http.MethodPut, map[string]int{"port": port}
		case "disable":
			method = http.MethodDelete
		}
		result = &adminRemote{}
	case "bot status", "bot enable", "bot disable", "bot configure":
		var mainID string
		var mb int64 = 25
		if args[1] == "configure" {
			fs.StringVar(&mainID, "main-id", "", "默认 Bot 的服务 ID，留空清除")
			fs.Int64Var(&mb, "auto-fetch-mb", mb, "自动获取文件上限（1–1024 MB）")
		}
		if fs.Parse(args[2:]) != nil || fs.NArg() != 0 || mb < 1 || mb > 1024 {
			_, _ = fmt.Fprintln(stderr, "Bot 设置无效。")
			return 2
		}
		switch args[1] {
		case "enable", "disable":
			method, body = http.MethodPatch, map[string]bool{"enabled": args[1] == "enable"}
		case "configure":
			patch := map[string]any{}
			fs.Visit(func(f *flag.Flag) {
				switch f.Name {
				case "main-id":
					patch["main_id"] = strings.TrimSpace(mainID)
				case "auto-fetch-mb":
					patch["auto_fetch_mb"] = mb
				}
			})
			if len(patch) == 0 {
				_, _ = fmt.Fprintln(stderr, "请指定 --main-id 或 --auto-fetch-mb。")
				return 2
			}
			method, body = http.MethodPatch, patch
		}
		result = &adminBot{}
	case "devices list":
		if fs.Parse(args[2:]) != nil || fs.NArg() != 0 {
			return 2
		}
		result = &[]adminDevice{}
	case "devices issue":
		name := fs.String("name", "", "设备名称")
		scope := fs.String("scope", "client", "client、dispatch 或 approve")
		if fs.Parse(args[2:]) != nil || fs.NArg() != 0 || strings.TrimSpace(*name) == "" ||
			(*scope != "client" && *scope != "dispatch" && *scope != "approve") {
			_, _ = fmt.Fprintln(stderr, "请提供设备名称及有效权限（client、dispatch、approve）。")
			return 2
		}
		method, body = http.MethodPost, map[string]string{"name": strings.TrimSpace(*name), "scope": *scope}
		result = &struct {
			adminDevice
			Token string `json:"token"`
		}{}
	case "devices revoke":
		if fs.Parse(args[2:]) != nil || fs.NArg() != 1 || strings.TrimSpace(fs.Arg(0)) == "" ||
			strings.ContainsAny(fs.Arg(0), "/\\") || fs.Arg(0) == "." || fs.Arg(0) == ".." {
			_, _ = fmt.Fprintln(stderr, "请提供设备 ID。")
			return 2
		}
		method, path = http.MethodDelete, path+"/"+url.PathEscape(fs.Arg(0))
	default:
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}
	admin, err := newLocalAdmin(*address)
	if err == nil {
		err = admin.do(method, path, body, result)
	}
	if err != nil {
		printCLIError(stderr, err)
		return 1
	}
	if result == nil {
		_, _ = fmt.Fprintln(stdout, "设备令牌已撤销。")
		return 0
	}
	return writeJSON(stdout, result)
}
