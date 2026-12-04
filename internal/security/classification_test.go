package security

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func TestClassificationValidationAndText(t *testing.T) {
	if got, err := NormalizeClassification(""); err != nil || got != ClassInternal {
		t.Fatalf("empty classification = %q, %v", got, err)
	}
	for _, class := range []Classification{ClassPublic, ClassInternal, ClassSensitive, ClassSecret} {
		got, err := NormalizeClassification(string(class))
		if err != nil || got != class || !ValidClassification(string(class)) {
			t.Fatalf("normalize %q = %q, %v", class, got, err)
		}
	}
	if _, err := NormalizeClassification("classified"); err == nil {
		t.Fatal("unknown classification was accepted")
	}
	if HighestClassification(ClassPublic) != ClassPublic || HighestClassification(ClassPublic, ClassInternal, ClassSensitive) != ClassSensitive || HighestClassification(ClassSecret, ClassSensitive) != ClassSecret {
		t.Fatal("classification ordering is wrong")
	}
	if got := ClassifyText("ordinary operational text"); got != ClassInternal {
		t.Fatalf("ordinary text = %q", got)
	}
	if got := ClassifyTextAs(ClassPublic, "ordinary operational text"); got != ClassPublic {
		t.Fatalf("explicit public text = %q", got)
	}
	if got, err := ClassifyJSON([]byte(`{"note":"ordinary"}`), ClassPublic); err != nil || got != ClassPublic {
		t.Fatalf("explicit public JSON = %q, %v", got, err)
	}
	if got := ClassifyText("contact private@example.test"); got != ClassSensitive {
		t.Fatalf("contact text = %q", got)
	}
	if got := ClassifyTextAs(ClassPublic, "sk-1234567890abcdefghij123456"); got != ClassSecret {
		t.Fatalf("explicit public hid a secret: %q", got)
	}
}

func TestStructuredRedactionAndClassification(t *testing.T) {
	raw := []byte(`{"token":"nested-token-value","message":"sk-1234567890abcdefghij123456","items":[{"password":"hunter2password","note":"ordinary"}]}`)
	redacted, class, err := RedactJSONAndClassify(raw, ClassPublic)
	if err != nil {
		t.Fatal(err)
	}
	if class != ClassSecret {
		t.Fatalf("classification = %q", class)
	}
	for _, secret := range []string{"nested-token-value", "sk-1234567890abcdefghij123456", "hunter2password"} {
		if strings.Contains(string(redacted), secret) {
			t.Fatalf("structured redaction leaked %q: %s", secret, redacted)
		}
	}
	var value map[string]any
	if err := json.Unmarshal(redacted, &value); err != nil {
		t.Fatal(err)
	}
	if value["token"] != Redacted || value["message"] != Redacted {
		t.Fatalf("unexpected redacted value: %#v", value)
	}
	if _, err := RedactJSON([]byte(`{"token":"unterminated`)); err == nil {
		t.Fatal("invalid JSON was accepted")
	}
	text, class := RedactTextAndClassify(`{"token":"history-token-value","note":"ordinary"}`, ClassInternal)
	if class != ClassSecret || strings.Contains(text, "history-token-value") || !strings.Contains(text, Redacted) {
		t.Fatalf("history JSON pipeline = %q, %q", text, class)
	}
}

func TestDecideDataClassificationEgressMatrix(t *testing.T) {
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	callGrant := grant("remote", "", time.Time{})
	egressGrant := domain.Grant{ID: "egress", Tool: "remote", Op: "egress", State: "active", RunID: "run"}
	expiredEgress := egressGrant
	expiredEgress.ValidUntil = now.Add(-time.Second)
	policyAllow := PolicyDecision{Effect: EffectAllow, Source: "test", Rule: "allow"}
	tests := []struct {
		name    string
		class   Classification
		grants  []domain.Grant
		request Request
		allow   bool
		ask     bool
	}{
		{name: "secret denies even explicit grant and approval", class: ClassSecret, grants: []domain.Grant{callGrant, egressGrant}, request: Request{ApprovalPossible: true, Policy: &policyAllow}},
		{name: "sensitive denies without grant or approval", class: ClassSensitive, grants: []domain.Grant{callGrant}, request: Request{Policy: &policyAllow}},
		{name: "sensitive asks with approval", class: ClassSensitive, request: Request{ApprovalPossible: true}, ask: true},
		{name: "sensitive allows explicit egress grant", class: ClassSensitive, grants: []domain.Grant{egressGrant}, allow: true},
		{name: "expired egress grant does not allow", class: ClassSensitive, grants: []domain.Grant{expiredEgress}, request: Request{ApprovalPossible: false}},
		{name: "legacy sensitive seen remains a hard guard", class: ClassPublic, request: Request{SensitiveSeen: true, ApprovalPossible: true}},
		{name: "legacy sensitive seen allows explicit egress grant", class: ClassPublic, grants: []domain.Grant{egressGrant}, request: Request{SensitiveSeen: true, ApprovalPossible: true}, allow: true},
		{name: "public retains existing grant rule", class: ClassPublic, grants: []domain.Grant{callGrant}, allow: true},
		{name: "internal retains existing grant rule", class: ClassInternal, grants: []domain.Grant{callGrant}, allow: true},
		{name: "invalid class fails closed", class: Classification("unknown"), grants: []domain.Grant{callGrant, egressGrant}, request: Request{ApprovalPossible: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := tc.request
			req.RunID, req.SessionID, req.Tool = "run", "ses", "remote"
			req.Egress = true
			req.DataClassification = tc.class
			req.Now = now
			got := Decide(tc.grants, req)
			if got.Allow != tc.allow || got.NeedsApproval != tc.ask {
				t.Fatalf("decision = %+v, want allow=%v ask=%v", got, tc.allow, tc.ask)
			}
		})
	}
}

func TestEgressGrantHonorsInvocationScope(t *testing.T) {
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	grant := domain.Grant{ID: "egress", Tool: "remote", Op: "egress", State: "active", RunID: "run", InvocationID: "inv-1", ResourceScope: "https://example.com"}
	req := Request{RunID: "run", Tool: "remote", Egress: true, DataClassification: ClassSensitive, Now: now, InvocationID: "inv-2", Resources: []string{"https://example.com"}}
	if got := Decide([]domain.Grant{grant}, req); got.Allow {
		t.Fatalf("invocation-scoped egress grant widened: %+v", got)
	}
	req.InvocationID = "inv-1"
	if got := Decide([]domain.Grant{grant}, req); !got.Allow {
		t.Fatalf("matching invocation egress grant denied: %+v", got)
	}
	req.Resources = []string{"https://other.example"}
	if got := Decide([]domain.Grant{grant}, req); got.Allow {
		t.Fatalf("resource-scoped egress grant widened: %+v", got)
	}
}

func TestClassificationDoesNotChangeReadonlyDefault(t *testing.T) {
	got := Decide(nil, Request{Tool: "read_file", Readonly: true, SideEffectClass: SideNone, DefaultAllow: []string{"read_file"}, DataClassification: ClassSensitive})
	if !got.Allow {
		t.Fatalf("non-egress readonly default changed: %+v", got)
	}
}
