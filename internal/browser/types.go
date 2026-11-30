// Package browser supervises session-scoped Chromium instances and exposes a
// deliberately narrow navigation, screenshot, and screencast interface.
package browser

import (
	"context"
	"time"
)

// Page is the observable state after a navigation or status read.
type Page struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	OK    bool   `json:"ok"`
}

// Screenshot is a JPEG image suitable for a vision model. Data is transient
// and is never written to the event store by the browser package.
type Screenshot struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	OK        bool   `json:"ok"`
	Data      []byte `json:"-"`
	MediaType string `json:"media_type,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
}

// Frame is one live screencast frame. Frames are ephemeral by design.
// Viewport dimensions are CSS device-independent pixels from CDP metadata;
// image dimensions are the encoded JPEG bitmap's actual pixels.
type Frame struct {
	Data           []byte
	MediaType      string
	ViewportWidth  int
	ViewportHeight int
	ImageWidth     int
	ImageHeight    int
	At             time.Time
}

// Status is the session-browser state exposed to the authenticated web UI.
type Status struct {
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
	Active    bool   `json:"active"`
	Starting  bool   `json:"starting,omitempty"`
	Ready     bool   `json:"ready"`
	URL       string `json:"url,omitempty"`
	Title     string `json:"title,omitempty"`
	Error     string `json:"error,omitempty"`
}

// Runtime is the narrow interface implemented by the CDP runtime and faked in
// unit tests. Implementations serialize target-affecting operations.
type Runtime interface {
	Navigate(ctx context.Context, url string) (Page, error)
	Screenshot(ctx context.Context, fullPage bool) (Screenshot, error)
	SubscribeFrames(ctx context.Context) (<-chan Frame, error)
	Status(ctx context.Context) (Status, error)
	Close(ctx context.Context) error
}

// SessionOptions are the launch settings for one session browser.
type SessionOptions struct {
	BinaryPath string
	BaseDir    string
}

// RuntimeFactory starts one isolated browser runtime.
type RuntimeFactory func(ctx context.Context, sessionID string, opts SessionOptions) (Runtime, error)
