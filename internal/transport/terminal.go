package transport

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

const (
	terminalDefaultCols  = 80
	terminalDefaultRows  = 24
	terminalMinCols      = 20
	terminalMaxCols      = 400
	terminalMinRows      = 5
	terminalMaxRows      = 150
	terminalRingMaxBytes = 64 << 10 // 64 KiB scrollback replay on reconnect
	terminalMaxSessions  = 16
	terminalMaxInputLen  = 64 << 10
)

// TerminalSessionView describes an active or exited workspace PTY shell.
type TerminalSessionView struct {
	ID        string `json:"id"`
	Workspace string `json:"workspace"`
	Shell     string `json:"shell"`
	Cols      int    `json:"cols"`
	Rows      int    `json:"rows"`
	Running   bool   `json:"running"`
	ExitCode  int    `json:"exit_code"`
}

// TerminalManager owns workspace-scoped interactive PTY shell sessions for the
// HTTP API server.
type TerminalManager struct {
	mu         sync.Mutex
	byID       map[string]*terminalSession
	byScopeKey map[string]*terminalSession
	closed     bool
}

type terminalSubscriber struct {
	ch chan []byte
}

type terminalSession struct {
	id        string
	scopeKey  string
	workspace string
	shell     string
	pty       *os.File
	cmd       *exec.Cmd

	mu       sync.Mutex
	cols     int
	rows     int
	running  bool
	exitCode int
	ring     []byte
	subs     map[*terminalSubscriber]struct{}
	done     chan struct{}
}

// NewTerminalManager creates an interactive workspace terminal registry.
func NewTerminalManager() *TerminalManager {
	return &TerminalManager{
		byID:       map[string]*terminalSession{},
		byScopeKey: map[string]*terminalSession{},
	}
}

// Close terminates all running PTY shells owned by the manager.
func (m *TerminalManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	list := make([]*terminalSession, 0, len(m.byID))
	for _, ts := range m.byID {
		list = append(list, ts)
	}
	m.byID = map[string]*terminalSession{}
	m.byScopeKey = map[string]*terminalSession{}
	m.mu.Unlock()

	for _, ts := range list {
		ts.stop()
	}
}

func clampTerminalSize(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = terminalDefaultCols
	}
	if rows <= 0 {
		rows = terminalDefaultRows
	}
	if cols < terminalMinCols {
		cols = terminalMinCols
	} else if cols > terminalMaxCols {
		cols = terminalMaxCols
	}
	if rows < terminalMinRows {
		rows = terminalMinRows
	} else if rows > terminalMaxRows {
		rows = terminalMaxRows
	}
	return cols, rows
}

func resolveInteractiveShell() string {
	for _, candidate := range []string{os.Getenv("SHELL"), "/bin/bash", "/usr/bin/bash", "/bin/sh"} {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" || !filepath.IsAbs(candidate) {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return "/bin/sh"
}

func buildTerminalEnv(workspace string) []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "TERM", "COLORTERM", "CLOUD_HARNESS_GITHUB_TOKEN", "PWD":
			continue
		}
		env = append(env, entry)
	}
	env = append(env,
		"TERM=xterm-256color",
		"COLORTERM=truecolor",
		"PWD="+workspace,
	)
	if os.Getenv("LANG") == "" {
		env = append(env, "LANG=C.UTF-8")
	}
	return env
}

func (m *TerminalManager) Ensure(scopeKey, workspace string, cols, rows int, restart bool) (*terminalSession, error) {
	if !ptySupported {
		return nil, domain.E(domain.CodeNotImplemented, "当前操作系统暂不支持交互式 PTY 终端")
	}
	cols, rows = clampTerminalSize(cols, rows)

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, domain.E(domain.CodeConflict, "终端服务已关闭")
	}
	if m.byID == nil {
		m.byID = map[string]*terminalSession{}
		m.byScopeKey = map[string]*terminalSession{}
	}
	existing := m.byScopeKey[scopeKey]
	if existing != nil && !restart && existing.isRunning() && existing.workspace == workspace {
		m.mu.Unlock()
		_ = existing.resize(cols, rows)
		return existing, nil
	}
	if existing != nil {
		delete(m.byScopeKey, scopeKey)
		delete(m.byID, existing.id)
	}
	// Evict any exited sessions if we are near the cap.
	if len(m.byID) >= terminalMaxSessions {
		for id, ts := range m.byID {
			if !ts.isRunning() {
				delete(m.byID, id)
				if m.byScopeKey[ts.scopeKey] == ts {
					delete(m.byScopeKey, ts.scopeKey)
				}
			}
		}
	}
	if len(m.byID) >= terminalMaxSessions {
		m.mu.Unlock()
		if existing != nil {
			existing.stop()
		}
		return nil, domain.E(domain.CodeResourceLimit, "同时打开的终端数量已达上限，请先关闭其他终端")
	}
	m.mu.Unlock()

	if existing != nil {
		existing.stop()
	}

	shell := resolveInteractiveShell()
	ptyFile, cmd, err := startShellPTY(shell, workspace, buildTerminalEnv(workspace), cols, rows)
	if err != nil {
		return nil, domain.E(domain.CodeToolError, "启动终端失败："+err.Error())
	}

	ts := &terminalSession{
		id:        domain.NewID("term_"),
		scopeKey:  scopeKey,
		workspace: workspace,
		shell:     filepath.Base(shell),
		pty:       ptyFile,
		cmd:       cmd,
		cols:      cols,
		rows:      rows,
		running:   true,
		subs:      map[*terminalSubscriber]struct{}{},
		done:      make(chan struct{}),
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		ts.stop()
		return nil, domain.E(domain.CodeConflict, "终端服务已关闭")
	}
	if prev := m.byScopeKey[scopeKey]; prev != nil {
		delete(m.byID, prev.id)
		go prev.stop()
	}
	m.byID[ts.id] = ts
	m.byScopeKey[scopeKey] = ts
	m.mu.Unlock()

	go ts.pumpOutput()
	return ts, nil
}

func (m *TerminalManager) Get(id string) *terminalSession {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.byID[id]
}

func (m *TerminalManager) Remove(id string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	ts := m.byID[id]
	if ts != nil {
		delete(m.byID, id)
		if m.byScopeKey[ts.scopeKey] == ts {
			delete(m.byScopeKey, ts.scopeKey)
		}
	}
	m.mu.Unlock()
	if ts != nil {
		ts.stop()
		return true
	}
	return false
}

func (ts *terminalSession) view() TerminalSessionView {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return TerminalSessionView{
		ID:        ts.id,
		Workspace: ts.workspace,
		Shell:     ts.shell,
		Cols:      ts.cols,
		Rows:      ts.rows,
		Running:   ts.running,
		ExitCode:  ts.exitCode,
	}
}

func (ts *terminalSession) isRunning() bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.running
}

func (ts *terminalSession) writeInput(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	ts.mu.Lock()
	running := ts.running
	ptyFile := ts.pty
	ts.mu.Unlock()
	if !running || ptyFile == nil {
		return domain.E(domain.CodeConflict, "终端进程已退出，请点击重启终端")
	}
	for len(data) > 0 {
		n, err := ptyFile.Write(data)
		if err != nil {
			return domain.E(domain.CodeToolError, "写入终端失败："+err.Error())
		}
		data = data[n:]
	}
	return nil
}

func (ts *terminalSession) resize(cols, rows int) error {
	cols, rows = clampTerminalSize(cols, rows)
	ts.mu.Lock()
	ts.cols = cols
	ts.rows = rows
	running := ts.running
	ptyFile := ts.pty
	ts.mu.Unlock()
	if !running || ptyFile == nil {
		return nil
	}
	return setPTYWinsize(ptyFile, cols, rows)
}

func (ts *terminalSession) subscribe() (sub *terminalSubscriber, snapshot []byte, running bool, exitCode int) {
	sub = &terminalSubscriber{ch: make(chan []byte, 128)}
	ts.mu.Lock()
	snapshot = append([]byte(nil), ts.ring...)
	running = ts.running
	exitCode = ts.exitCode
	if running {
		ts.subs[sub] = struct{}{}
	}
	ts.mu.Unlock()
	return sub, snapshot, running, exitCode
}

func (ts *terminalSession) unsubscribe(sub *terminalSubscriber) {
	ts.mu.Lock()
	delete(ts.subs, sub)
	ts.mu.Unlock()
}

func (ts *terminalSession) pumpOutput() {
	defer close(ts.done)
	buf := make([]byte, 4096)
	for {
		n, err := ts.pty.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			ts.mu.Lock()
			ts.ring = append(ts.ring, chunk...)
			if len(ts.ring) > terminalRingMaxBytes {
				ts.ring = append([]byte(nil), ts.ring[len(ts.ring)-terminalRingMaxBytes:]...)
			}
			for sub := range ts.subs {
				select {
				case sub.ch <- chunk:
				default:
					// Slow subscriber: drop oldest unread chunk so live PTY never stalls.
					select {
					case <-sub.ch:
					default:
					}
					select {
					case sub.ch <- chunk:
					default:
					}
				}
			}
			ts.mu.Unlock()
		}
		if err != nil {
			break
		}
	}

	exitCode := 0
	if ts.cmd != nil {
		if waitErr := ts.cmd.Wait(); waitErr != nil {
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				exitCode = exitErr.ExitCode()
			} else {
				exitCode = 1
			}
		}
	}

	ts.mu.Lock()
	ts.running = false
	ts.exitCode = exitCode
	for sub := range ts.subs {
		close(sub.ch)
		delete(ts.subs, sub)
	}
	ts.mu.Unlock()
	_ = ts.pty.Close()
}

func (ts *terminalSession) stop() {
	terminateShellProcess(ts.cmd)
	if ts.pty != nil {
		_ = ts.pty.Close()
	}
	select {
	case <-ts.done:
	case <-time.After(1500 * time.Millisecond):
	}
}

// Server HTTP handlers for interactive workspace terminal.

func (s *Server) terminalMgr() *TerminalManager {
	s.termOnce.Do(func() {
		if s.Terminals == nil {
			s.Terminals = NewTerminalManager()
		}
	})
	return s.Terminals
}

func (s *Server) terminalCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id"`
		Cols      int    `json:"cols"`
		Rows      int    `json:"rows"`
		Restart   bool   `json:"restart"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	wsRoot, err := s.resolveWorkspaceRoot(r.Context(), body.SessionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	scopeKey := strings.TrimSpace(body.SessionID)
	if scopeKey == "" {
		scopeKey = "workspace:" + wsRoot
	}
	ts, err := s.terminalMgr().Ensure(scopeKey, wsRoot, body.Cols, body.Rows, body.Restart)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, ts.view())
}

func (s *Server) terminalInput(w http.ResponseWriter, r *http.Request) {
	ts := s.terminalMgr().Get(r.PathValue("id"))
	if ts == nil {
		writeErr(w, domain.E(domain.CodeNotFound, "终端会话不存在"))
		return
	}
	var body struct {
		Data string `json:"data"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if len(body.Data) > terminalMaxInputLen {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "单次终端输入内容过长"))
		return
	}
	if err := ts.writeInput([]byte(body.Data)); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) terminalResize(w http.ResponseWriter, r *http.Request) {
	ts := s.terminalMgr().Get(r.PathValue("id"))
	if ts == nil {
		writeErr(w, domain.E(domain.CodeNotFound, "终端会话不存在"))
		return
	}
	var body struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if err := ts.resize(body.Cols, body.Rows); err != nil {
		writeErr(w, domain.E(domain.CodeToolError, "调整终端尺寸失败"))
		return
	}
	writeJSON(w, http.StatusOK, ts.view())
}

func (s *Server) terminalDelete(w http.ResponseWriter, r *http.Request) {
	if !s.terminalMgr().Remove(r.PathValue("id")) {
		writeErr(w, domain.E(domain.CodeNotFound, "终端会话不存在"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) terminalStream(w http.ResponseWriter, r *http.Request) {
	ts := s.terminalMgr().Get(r.PathValue("id"))
	if ts == nil {
		writeErr(w, domain.E(domain.CodeNotFound, "终端会话不存在"))
		return
	}
	rearm := s.holdOpen(w)
	sw := &streamWriter{ResponseWriter: w, rearm: rearm}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	writeEvent := func(eventName string, payload any) bool {
		raw, err := json.Marshal(payload)
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(sw, "event: %s\ndata: %s\n\n", eventName, raw); err != nil {
			return false
		}
		sw.Flush()
		return true
	}

	sub, snapshot, running, exitCode := ts.subscribe()
	defer ts.unsubscribe(sub)

	if !writeEvent("terminal.snapshot", map[string]any{
		"data":      base64.StdEncoding.EncodeToString(snapshot),
		"running":   running,
		"exit_code": exitCode,
	}) {
		return
	}
	if !running {
		_ = writeEvent("terminal.exit", map[string]any{"exit_code": exitCode})
		return
	}

	ticker := time.NewTicker(s.heartbeatInterval())
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case chunk, ok := <-sub.ch:
			if !ok {
				v := ts.view()
				_ = writeEvent("terminal.exit", map[string]any{"exit_code": v.ExitCode})
				return
			}
			if !writeEvent("terminal.output", map[string]any{
				"data": base64.StdEncoding.EncodeToString(chunk),
			}) {
				return
			}
		case <-ticker.C:
			if _, err := fmt.Fprint(sw, ": ping\n\n"); err != nil {
				return
			}
			sw.Flush()
		}
	}
}
