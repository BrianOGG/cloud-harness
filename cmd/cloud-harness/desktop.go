package main

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

// The desktop parent sends one random bearer as 64 hex characters and a newline,
// then keeps its end of the anonymous pipe open for the lifetime of the host.
func configureDesktopHost(cfg *config.Config, parent io.Reader, stop context.CancelFunc) error {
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
	cfg.HTTPToken = token
	cfg.HTTPAllowedHosts = nil
	go func() {
		var end [1]byte
		_, _ = io.ReadFull(parent, end[:])
		stop()
	}()
	return nil
}
