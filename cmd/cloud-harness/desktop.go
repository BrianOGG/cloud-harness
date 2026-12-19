package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

// The desktop parent sends one random bearer as 64 hex characters and a newline,
// then keeps its end of the anonymous pipe open for the lifetime of the host.
func configureDesktopHost(cfg *config.Config, parent io.Reader) error {
	host, _, err := net.SplitHostPort(cfg.ListenAddr)
	if err != nil || host != "127.0.0.1" {
		return errors.New("desktop host requires an IPv4 loopback listener")
	}
	var line [65]byte
	if _, err := io.ReadFull(parent, line[:]); err != nil || line[64] != '\n' {
		return errors.New("invalid desktop startup credential")
	}
	token := string(line[:64])
	if _, err := hex.DecodeString(token); err != nil {
		return errors.New("invalid desktop startup credential")
	}
	cfg.Browser.HighDPI = true
	cfg.HTTPToken = token
	cfg.HTTPAllowedHosts = nil
	return nil
}

// EOF always ends the helper. Once ready, the native parent can first ask
// whether closing it would interrupt an execution. Only this pipe can reserve
// an idle shutdown. A busy reply leaves the runtime accepting work.
func watchDesktopParent(parent io.Reader, stdout io.Writer, ready <-chan func() bool, stop func()) {
	defer stop()
	var prepare func() bool
	var cmd [1]byte
	for {
		if _, err := io.ReadFull(parent, cmd[:]); err != nil || cmd[0] != '?' {
			return
		}
		if prepare == nil {
			select {
			case prepare = <-ready:
			default:
				return // protocol violation: request before the startup handshake
			}
		}
		reply := "busy"
		if prepare() {
			reply = "idle"
		}
		if _, err := fmt.Fprintln(stdout, reply); err != nil {
			return
		}
	}
}
