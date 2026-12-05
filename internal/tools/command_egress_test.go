package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

func TestCommandMayEgressSafeLocalMatrix(t *testing.T) {
	for _, tc := range []struct {
		command string
		egress  bool
	}{
		{"pwd", false},
		{"go test ./...", false},
		{"git diff --stat", false},
		{"printf '%s' hello", false},
		{"curl https://example.test", true},
		{"echo hi | nc example.test 80", true},
		{"bash -c 'curl https://example.test'", true},
		{"python script.py", true},
		{"go test -exec ./script.sh ./...", true},
		{"", true},
	} {
		if got := CommandMayEgress(tc.command); got != tc.egress {
			t.Errorf("CommandMayEgress(%q) = %v, want %v", tc.command, got, tc.egress)
		}
	}
}

func TestBrokerClassifiesRunCommandPerInvocation(t *testing.T) {
	b := NewBroker(&memCharge{b: domain.Budget{MaxToolCalls: 2}}, memGrants{})
	if err := b.Register(Spec{
		Name: "run_command", Readonly: true, SideEffectClass: security.SideNone,
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":true}`), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		command string
		allow   bool
	}{
		{"pwd", true},
		{"go test ./...", true},
		{"curl https://example.test", false},
	} {
		res, err := b.Authorize(context.Background(), Request{
			RunID: "run", SessionID: "ses", Tool: "run_command",
			Args:         json.RawMessage(`{"command":"` + tc.command + `"}`),
			DefaultAllow: []string{"run_command"}, DataClassification: security.ClassSecret,
		})
		if err != nil {
			t.Fatal(err)
		}
		if tc.allow && !res.OK {
			t.Errorf("safe-local %q denied: %+v", tc.command, res)
		}
		if !tc.allow && (res.OK || res.Error == nil || res.Error.Code != domain.CodeAuthDenied) {
			t.Errorf("egress %q was not denied: %+v", tc.command, res)
		}
	}
}
