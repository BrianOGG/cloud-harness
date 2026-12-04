package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

func TestRegisterValidatesAndLookupExposesClassification(t *testing.T) {
	broker := NewBroker(&memCharge{b: domain.Budget{MaxToolCalls: 10}}, memGrants{})
	if err := broker.Register(Spec{Name: "bad", DataClassification: "classified"}); err == nil {
		t.Fatal("invalid classification was accepted")
	}
	if broker.Has("bad") {
		t.Fatal("invalid spec was registered")
	}
	if err := broker.Register(Spec{Name: "secret_tool", DataClassification: string(security.ClassSecret), Readonly: true, SideEffectClass: security.SideNone}); err != nil {
		t.Fatal(err)
	}
	fact, ok := broker.Lookup("secret_tool")
	if !ok || fact.DataClassification != security.ClassSecret {
		t.Fatalf("lookup = %+v, %v", fact, ok)
	}
}

func TestBrokerClassificationEgressMatrix(t *testing.T) {
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	callGrant := domain.Grant{ID: "call", Tool: "remote", Op: "call", State: "active", RunID: "run"}
	egressGrant := domain.Grant{ID: "egress", Tool: "remote", Op: "egress", State: "active", RunID: "run"}
	tests := []struct {
		name       string
		class      security.Classification
		grants     []domain.Grant
		approval   bool
		sensitive  bool
		wantOK     bool
		wantAsk    bool
		wantDenied bool
	}{
		{name: "secret always denied", class: security.ClassSecret, grants: []domain.Grant{callGrant, egressGrant}, approval: true, wantDenied: true},
		{name: "sensitive denied by default", class: security.ClassSensitive, grants: []domain.Grant{callGrant}, wantDenied: true},
		{name: "sensitive approval", class: security.ClassSensitive, approval: true, wantAsk: true},
		{name: "sensitive explicit egress grant", class: security.ClassSensitive, grants: []domain.Grant{egressGrant}, wantOK: true},
		{name: "legacy sensitive seen remains denied", class: security.ClassPublic, sensitive: true, approval: true, wantDenied: true},
		{name: "public existing grant", class: security.ClassPublic, grants: []domain.Grant{callGrant}, wantOK: true},
		{name: "internal existing grant", class: security.ClassInternal, grants: []domain.Grant{callGrant}, wantOK: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			broker := NewBroker(&memCharge{b: domain.Budget{MaxToolCalls: 5}}, memGrants{grants: tc.grants})
			if err := broker.Register(Spec{
				Name: "remote", Readonly: true, SideEffectClass: security.SideNone,
				DataClassification: string(tc.class), EgressScope: "origin",
				Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
					calls++
					return json.RawMessage(`{"ok":true}`), nil
				},
			}); err != nil {
				t.Fatal(err)
			}
			got, err := broker.Invoke(context.Background(), Request{
				RunID: "run", Tool: "remote", Args: json.RawMessage(`{}`), Now: now,
				ApprovalPossible: tc.approval, SensitiveSeen: tc.sensitive,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.OK != tc.wantOK || got.NeedsApproval != tc.wantAsk {
				t.Fatalf("result = %+v, want ok=%v ask=%v", got, tc.wantOK, tc.wantAsk)
			}
			if tc.wantDenied && (got.Error == nil || got.Error.Code != domain.CodeAuthDenied) {
				t.Fatalf("expected auth denial: %+v", got)
			}
			if tc.wantOK && (!got.Dispatched || calls != 1) {
				t.Fatalf("allowed call did not dispatch once: %+v calls=%d", got, calls)
			}
			if !tc.wantOK && (got.Dispatched || calls != 0) {
				t.Fatalf("blocked call dispatched: %+v calls=%d", got, calls)
			}
		})
	}
}

func TestSensitiveReadonlyNonEgressKeepsDefault(t *testing.T) {
	broker := NewBroker(&memCharge{b: domain.Budget{MaxToolCalls: 2}}, memGrants{})
	if err := broker.Register(Spec{Name: "inspect", Readonly: true, SideEffectClass: security.SideNone, DataClassification: string(security.ClassSensitive), Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{"ok":true}`), nil
	}}); err != nil {
		t.Fatal(err)
	}
	got, err := broker.Invoke(context.Background(), Request{RunID: "run", Tool: "inspect", Args: json.RawMessage(`{}`), DefaultAllow: []string{"inspect"}})
	if err != nil || !got.OK || !got.Dispatched {
		t.Fatalf("readonly default = %+v, %v", got, err)
	}
}

func TestBrowserToolsAreSensitive(t *testing.T) {
	broker, _ := browserFixture(t)
	for _, name := range []string{BrowserNavigateName, BrowserScreenshotName} {
		fact, ok := broker.Lookup(name)
		if !ok || fact.DataClassification != security.ClassSensitive {
			t.Fatalf("%s fact = %+v, %v", name, fact, ok)
		}
	}
}
