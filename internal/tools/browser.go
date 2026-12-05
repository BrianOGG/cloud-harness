package tools

import (
	"context"
	"encoding/json"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/browser"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

const (
	BrowserNavigateName   = "browser_navigate"
	BrowserScreenshotName = "browser_screenshot"
	BrowserClickName      = "browser_click"
	BrowserTypeName       = "browser_type"
	BrowserScrollName     = "browser_scroll"
	BrowserReadDOMName    = "browser_read_dom"
)

// RegisterBrowser adds the session-scoped browser tools. The executor receives
// the broker's trusted session id; model arguments never select the session.
func RegisterBrowser(b *Broker, sessions *browser.Manager) {
	for _, spec := range BrowserSpecs(sessions) {
		_ = b.Register(spec)
	}
}

func EnsureBrowser(b *Broker, sessions *browser.Manager) {
	for _, spec := range BrowserSpecs(sessions) {
		if !b.Has(spec.Name) {
			_ = b.Register(spec)
		}
	}
}

func BrowserSpecs(sessions *browser.Manager) []Spec {
	specs := []Spec{browserNavigateSpec(sessions), browserScreenshotSpec(sessions)}
	return append(specs, browserInteractionSpecs(sessions)...)
}

// BrowserToolNames is the complete browser authorization family. Approval
// resume and child-run policy use it so newly added interaction tools cannot
// accidentally fall back to invocation-scoped or child-visible grants.
func BrowserToolNames() []string {
	return []string{
		BrowserNavigateName, BrowserScreenshotName, BrowserClickName,
		BrowserTypeName, BrowserScrollName, BrowserReadDOMName,
	}
}

func browserSession(ctx context.Context) (string, error) {
	req, _ := ctx.Value(requestKey).(Request)
	if req.SessionID == "" {
		return "", domain.E(domain.CodeToolError, "browser tool requires a Cloud Harness session")
	}
	return req.SessionID, nil
}

func browserUnavailable() error {
	return domain.E(domain.CodeToolError, "browser runtime is unavailable")
}

func browserCurrentOrigin(sessions *browser.Manager, sessionID string) (string, error) {
	if sessions == nil || sessionID == "" {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	st, err := sessions.Status(ctx, sessionID)
	cancel()
	if err != nil {
		return "", err
	}
	if !st.Active || st.URL == "" {
		return "", nil
	}
	_, origin, err := security.NormalizeHTTPURL(st.URL)
	if err != nil {
		return "", nil
	}
	return origin, nil
}

func validateBrowserURL(raw string) (string, string, error) {
	canonical, origin, err := security.NormalizeHTTPURL(raw)
	if err != nil {
		return "", "", domain.E(domain.CodeInvalidArgument, "invalid browser URL: "+err.Error())
	}
	return canonical, origin, nil
}

func browserNavigateSpec(sessions *browser.Manager) Spec {
	return Spec{
		Name: BrowserNavigateName,
		Description: "Navigate this session's server-side Chromium browser to an HTTP or HTTPS URL. " +
			"The user can watch the same browser in the Cloud Harness preview. URL credentials and non-HTTP schemes are rejected.",
		Required: []string{"url"}, Readonly: false, Idempotent: false, SideEffectClass: security.SideReversible, EgressScope: "origin",
		DataClassification: string(security.ClassSensitive),
		Parameters:         json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","description":"HTTP or HTTPS URL without credentials."}},"required":["url"],"additionalProperties":false}`),
		ExtractResources: func(args json.RawMessage) ([]string, error) {
			_, origin, err := validateBrowserURL(jsonStringField(args, "url"))
			if err != nil {
				return nil, err
			}
			return []string{origin}, nil
		},
		Execute: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
			if sessions == nil {
				return nil, browserUnavailable()
			}
			sessionID, err := browserSession(ctx)
			if err != nil {
				return nil, err
			}
			canonical, _, err := validateBrowserURL(jsonStringField(args, "url"))
			if err != nil {
				return nil, err
			}
			page, err := sessions.Navigate(ctx, sessionID, canonical)
			if err != nil {
				return nil, domain.E(domain.CodeToolError, err.Error())
			}
			return json.Marshal(map[string]any{"ok": page.OK, "url": page.URL, "title": page.Title})
		},
	}
}

func browserScreenshotSpec(sessions *browser.Manager) Spec {
	return Spec{
		Name:        BrowserScreenshotName,
		Description: "Capture a JPEG screenshot of this session's current Chromium page. The JSON result contains url, title, ok, image_persisted, and, when persistence succeeds, image_artifacts metadata; it never contains image bytes. When image_persisted is true, the user can open the screenshot in this tool call's details card in the chat process view. Do not say the image is \"above,\" attached to your reply, or visible to the user when image_persisted is false or absent. Vision-capable models also receive the image as structured image input; text-only models receive only this metadata.",
		Readonly:    true, Idempotent: false, SideEffectClass: security.SideObservation, EgressScope: "origin",
		DataClassification: string(security.ClassSensitive),
		Parameters:         json.RawMessage(`{"type":"object","properties":{"full_page":{"type":"boolean","description":"Capture beyond the viewport when true; default false."}},"additionalProperties":false}`),
		ExtractRequestResources: func(req Request) ([]string, error) {
			origin, err := browserCurrentOrigin(sessions, req.SessionID)
			if err != nil || origin == "" {
				return nil, err
			}
			return []string{origin}, nil
		},
		ExecuteWithAttachments: func(ctx context.Context, args json.RawMessage) (json.RawMessage, []ImageAttachment, error) {
			if sessions == nil {
				return nil, nil, browserUnavailable()
			}
			sessionID, err := browserSession(ctx)
			if err != nil {
				return nil, nil, err
			}
			var body struct {
				FullPage bool `json:"full_page"`
			}
			if len(args) > 0 {
				if err := json.Unmarshal(args, &body); err != nil {
					return nil, nil, domain.E(domain.CodeInvalidArgument, "browser_screenshot arguments must be a JSON object")
				}
			}
			shot, err := sessions.Screenshot(ctx, sessionID, body.FullPage)
			if err != nil {
				return nil, nil, domain.E(domain.CodeToolError, err.Error())
			}
			data, err := json.Marshal(map[string]any{"ok": shot.OK, "url": shot.URL, "title": shot.Title})
			if err != nil {
				return nil, nil, err
			}
			return data, []ImageAttachment{{MediaType: shot.MediaType, Data: shot.Data, Width: shot.Width, Height: shot.Height}}, nil
		},
	}
}

func jsonStringField(raw json.RawMessage, key string) string {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return ""
	}
	var value string
	if err := json.Unmarshal(object[key], &value); err != nil {
		return ""
	}
	return value
}

func IsBrowserTool(name string) bool {
	switch name {
	case BrowserNavigateName, BrowserScreenshotName, BrowserClickName, BrowserTypeName, BrowserScrollName, BrowserReadDOMName:
		return true
	default:
		return false
	}
}
