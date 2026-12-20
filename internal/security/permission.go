// Package security decides whether a tool call is authorized.
// The agent gate and broker share these decisions; only the broker executes tools.
package security

import (
	"encoding/json"
	"path"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

const (
	SideNone         = "none"
	SideReversible   = "reversible"
	SideIrreversible = "irreversible"
	// SideObservation is a read-only observation that can carry sensitive
	// external content back to the model. It has no target-side effect, but it
	// is approval-visible rather than an ordinary local read.
	SideObservation = "observation"
)

// Request is one broker call. Resources are paths or ids already extracted
// from arguments. UnresolvedResources means extraction failed; the decision is deny.
type Request struct {
	RunID               string
	SessionID           string
	ChildRun            bool
	InvocationID        string
	Tool                string
	SideEffectClass     string
	Readonly            bool
	Resources           []string
	UnresolvedResources bool
	DefaultAllow        []string
	ApprovalPossible    bool
	SensitiveSeen       bool
	// DataClassification is the highest class of data involved in this call.
	// Brokers combine the tool spec class with the run's observed maximum.
	DataClassification Classification
	Egress             bool
	Now                time.Time
	Policy             *PolicyDecision
	// Children may use policy to refuse calls, but allow cannot add grants.
	RestrictPolicyAllow bool
}

// Decision is the permission result. Allow and NeedsApproval are mutually exclusive.
type Decision struct {
	Allow         bool
	NeedsApproval bool
	Reason        string
}

// Decide applies scoped grants. A grant for the same tool name with a different
// resource scope does not match. Expired and revoked grants are ignored.
func Decide(grants []domain.Grant, req Request) Decision {
	if req.Now.IsZero() {
		req.Now = time.Now()
	}
	if req.UnresolvedResources {
		return Decision{Reason: "resource scope could not be resolved"}
	}
	if req.Policy != nil && req.Policy.Effect == EffectDeny {
		return Decision{Reason: req.Policy.Reason()}
	}
	if req.Egress {
		observed, err := NormalizeClassification(string(req.DataClassification))
		if err != nil {
			return Decision{Reason: err.Error()}
		}
		if req.SensitiveSeen {
			// SensitiveSeen is the pre-classification guard. Keep it active even
			// when a caller has not yet adopted DataClassification.
			observed = HighestClassification(observed, ClassSensitive)
		}
		if observed == ClassSecret {
			return Decision{Reason: "secret data cannot be sent externally"}
		}
		if req.SensitiveSeen {
			// Preserve the pre-classification hard guard: approval alone never
			// bypassed SensitiveSeen. An explicit egress grant still authorizes
			// non-secret data, now with expiry/session checks.
			for _, g := range grants {
				if egressGrantMatches(g, req) {
					return Decision{Allow: true, Reason: "explicit egress grant"}
				}
			}
			return Decision{Reason: "sensitive data cannot be sent externally"}
		}
		if observed == ClassSensitive {
			for _, g := range grants {
				if egressGrantMatches(g, req) {
					return Decision{Allow: true, Reason: "explicit egress grant"}
				}
			}
			if req.ApprovalPossible {
				return Decision{NeedsApproval: true, Reason: "sensitive data egress requires explicit approval"}
			}
			return Decision{Reason: "sensitive data cannot be sent externally without an egress grant or approval"}
		}
	}
	if req.Policy != nil && req.Policy.Effect == EffectAllow && !req.RestrictPolicyAllow {
		return Decision{Allow: true, Reason: req.Policy.Reason()}
	}
	for _, g := range grants {
		if !grantMatches(g, req) {
			continue
		}
		return Decision{Allow: true, Reason: "matching grant"}
	}
	if req.Readonly && req.SideEffectClass == SideNone && listed(req.DefaultAllow, req.Tool) && len(req.Resources) == 0 {
		return Decision{Allow: true, Reason: "readonly tool with no resource scope"}
	}
	// A read-only MCP tool still delegates work to a separate process.
	if req.ApprovalPossible && req.Readonly && req.SideEffectClass == SideNone && strings.HasPrefix(req.Tool, "mcp.") {
		return Decision{NeedsApproval: true, Reason: "external MCP tool requires approval"}
	}
	if req.ApprovalPossible && (req.SideEffectClass == SideReversible || req.SideEffectClass == SideIrreversible || req.SideEffectClass == SideObservation) {
		reason := "side effect requires approval"
		if req.SideEffectClass == SideObservation {
			reason = "external observation requires approval"
		}
		return Decision{NeedsApproval: true, Reason: reason}
	}
	return Decision{Reason: "no matching grant"}
}

func isBrowserTool(name string) bool {
	switch name {
	case "browser_navigate", "browser_screenshot", "browser_click", "browser_type", "browser_scroll", "browser_read_dom":
		return true
	default:
		return false
	}
}

func egressGrantMatches(g domain.Grant, req Request) bool {
	if g.State != "active" || g.Tool != req.Tool || g.Op != "egress" {
		return false
	}
	if g.RunID != "" && g.RunID != req.RunID {
		return false
	}
	if g.SessionID != "" && g.SessionID != req.SessionID {
		return false
	}
	if g.InvocationID != "" && (req.InvocationID == "" || g.InvocationID != req.InvocationID) {
		return false
	}
	if !resourcesAllowed(g.ResourceScope, req.Resources) {
		return false
	}
	if !g.ValidUntil.IsZero() && !g.ValidUntil.After(req.Now) {
		return false
	}
	if req.ChildRun && g.RunID == "" && isBrowserTool(req.Tool) {
		return false
	}
	return true
}

func grantMatches(g domain.Grant, req Request) bool {
	if g.State != "" && g.State != "active" {
		return false
	}
	if g.Tool != req.Tool {
		return false
	}
	if req.ChildRun && g.RunID == "" && isBrowserTool(req.Tool) {
		return false
	}
	if g.Op != "" && g.Op != "call" {
		return false
	}
	if !g.ValidUntil.IsZero() && !g.ValidUntil.After(req.Now) {
		return false
	}
	if g.RunID != "" && g.RunID != req.RunID {
		return false
	}
	if g.SessionID != "" && g.SessionID != req.SessionID {
		return false
	}
	if g.InvocationID != "" {
		if req.InvocationID == "" || g.InvocationID != req.InvocationID || g.RunID == "" {
			return false
		}
		if g.Subject == "policy" && len(req.Resources) > 1 {
			var scopes []string
			if json.Unmarshal([]byte(g.ResourceScope), &scopes) != nil || len(scopes) != len(req.Resources) {
				return false
			}
			for i, resource := range req.Resources {
				if clean(scopes[i]) != clean(resource) {
					return false
				}
			}
			return true
		}
		return exactResourcesAllowed(g.ResourceScope, req.Resources, req.Tool)
	}
	return resourcesAllowed(g.ResourceScope, req.Resources)
}

func exactResourcesAllowed(scope string, resources []string, tool string) bool {
	if len(resources) == 0 {
		return scope == ""
	}
	if scope == "" || len(resources) != 1 {
		return false
	}
	if tool == "run_command" {
		return scope == resources[0]
	}
	return clean(scope) == clean(resources[0])
}

func resourcesAllowed(scope string, resources []string) bool {
	if len(resources) == 0 {
		return scope == ""
	}
	if scope == "" {
		return false
	}
	scope = clean(scope)
	for _, r := range resources {
		r = clean(r)
		if r != scope && !strings.HasPrefix(r, scope+"/") {
			return false
		}
	}
	return true
}

func clean(p string) string {
	p = strings.ReplaceAll(p, `\`, `/`)
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

func listed(items []string, want string) bool {
	for _, it := range items {
		if it == want {
			return true
		}
	}
	return false
}
