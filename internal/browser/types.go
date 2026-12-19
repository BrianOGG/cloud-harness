// Package browser supervises session-scoped Chromium instances and exposes a
// deliberately narrow navigation, screenshot, screencast, and input interface.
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
	ViewportWidth  int    `json:"-"`
	ViewportHeight int    `json:"-"`
	URL            string `json:"url"`
	Title          string `json:"title"`
	OK             bool   `json:"ok"`
	Data           []byte `json:"-"`
	MediaType      string `json:"media_type,omitempty"`
	Width          int    `json:"width,omitempty"`
	Height         int    `json:"height,omitempty"`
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

const (
	// ControlOwnerAgent is the default browser mutation owner. ControlOwnerUser
	// is present only while a live, unexpired human control lease exists.
	ControlOwnerAgent = "agent"
	ControlOwnerUser  = "user"
)

// ControlState is the public lease state. ControlToken is returned only once,
// to the caller that explicitly acquires the lease; status and heartbeat
// responses never echo it back.
type ControlState struct {
	Owner        string     `json:"owner"`
	ControlToken string     `json:"control_token,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
}

// Status is the session-browser state exposed to the authenticated web UI.
type Status struct {
	Enabled   bool         `json:"enabled"`
	Available bool         `json:"available"`
	Active    bool         `json:"active"`
	Starting  bool         `json:"starting,omitempty"`
	Ready     bool         `json:"ready"`
	URL       string       `json:"url,omitempty"`
	Title     string       `json:"title,omitempty"`
	Error     string       `json:"error,omitempty"`
	Control   ControlState `json:"control"`
}

// Runtime is the narrow interface implemented by the CDP runtime and faked in
// unit tests. Implementations serialize target-affecting operations.
type Runtime interface {
	Navigate(ctx context.Context, url string) (Page, error)
	Screenshot(ctx context.Context, fullPage bool) (Screenshot, error)
	SubscribeFrames(ctx context.Context) (<-chan Frame, error)
	DispatchInput(ctx context.Context, events []InputEvent) error
	Status(ctx context.Context) (Status, error)
	Close(ctx context.Context) error
}

// ClickOptions identifies a viewport click. Button and ClickCount are optional
// at tool boundaries; the runtime applies the same defaults as human input.
type ClickOptions struct {
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Button     string  `json:"button,omitempty"`
	ClickCount int     `json:"click_count,omitempty"`
}

// TypeOptions inserts Unicode text into the currently focused control. Clear
// first selects the focused editable value with Control+A and Backspace.
type TypeOptions struct {
	Text  string `json:"text"`
	Clear bool   `json:"clear,omitempty"`
}

// ScrollOptions injects one wheel event. X/Y default to the viewport center
// when both are zero; both deltas are bounded by the human-input executor.
type ScrollOptions struct {
	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
	DeltaX float64 `json:"delta_x,omitempty"`
	DeltaY float64 `json:"delta_y"`
}

// DOMOptions bounds both traversal work and returned UTF-8 text. Zero values
// select conservative defaults; callers may lower them but not raise the caps.
type DOMOptions struct {
	MaxNodes int `json:"max_nodes,omitempty"`
	MaxBytes int `json:"max_bytes,omitempty"`
}

// DOMSnapshot is a compact, model-facing accessibility/text view of the main
// frame. It intentionally omits scripts, styles, hidden content, password
// values, and embedded frame documents. Truncated reports any omitted content.
type DOMSnapshot struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
	Nodes     int    `json:"nodes"`
}

// InteractionRuntime is optional so older navigation/screenshot test fakes
// remain valid. chromiumRuntime implements it, and Manager fails with a
// structured error rather than silently skipping an unsupported operation.
type InteractionRuntime interface {
	Runtime
	Click(ctx context.Context, opts ClickOptions) (Page, error)
	Type(ctx context.Context, opts TypeOptions) (Page, error)
	Scroll(ctx context.Context, opts ScrollOptions) (Page, error)
	ReadDOM(ctx context.Context, opts DOMOptions) (DOMSnapshot, error)
}

// ViewportRuntime is optional so older test fakes remain valid. It is used by
// live previews to match the browser layout viewport to the visible surface.
type ViewportRuntime interface {
	Runtime
	SetViewport(ctx context.Context, width, height int) error
}

// SessionOptions are the launch settings for one session browser.
type SessionOptions struct {
	HighDPI    bool
	BinaryPath string
	BaseDir    string
}

// RuntimeFactory starts one isolated browser runtime.
type RuntimeFactory func(ctx context.Context, sessionID string, opts SessionOptions) (Runtime, error)
