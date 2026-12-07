package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

type memCharge struct{ b domain.Budget }

func (m *memCharge) Charge(_ context.Context, _ string, kind domain.ChargeKind, n int) error {
	next, err := m.b.Charge(kind, n)
	if err != nil {
		return err
	}
	m.b = next
	return nil
}

type memGrants struct{ grants []domain.Grant }

func (m memGrants) ListGrants(context.Context, string, string, time.Time) ([]domain.Grant, error) {
	return m.grants, nil
}

func TestAsDomainUnwrapsDomainError(t *testing.T) {
	wrapped := fmt.Errorf("storage lookup: %w", domain.E(domain.CodeNotFound, "record not found").WithRef("run_missing"))
	got := asDomain(wrapped)
	if got == nil || got.Code != domain.CodeNotFound || got.Ref != "run_missing" {
		t.Fatalf("asDomain=%+v, want structured not_found with ref", got)
	}
}

func TestBrokerDenyAndBudgetDoNotExecute(t *testing.T) {
	charge := &memCharge{b: domain.Budget{MaxToolCalls: 1}}
	b := NewBroker(charge, memGrants{})
	calls := 0
	_ = b.Register(Spec{
		Name: "write_file", SideEffectClass: "irreversible", Required: []string{"path"},
		ExtractResources: func(args json.RawMessage) ([]string, error) {
			var m map[string]string
			if err := json.Unmarshal(args, &m); err != nil {
				return nil, err
			}
			return []string{m["path"]}, nil
		},
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			calls++
			return json.RawMessage(`{"ok":true}`), nil
		},
	})
	res, err := b.Invoke(context.Background(), Request{RunID: "run", Tool: "write_file", Args: json.RawMessage(`{"path":"/tmp/a"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Dispatched || calls != 0 || res.Error == nil || res.Error.Code != domain.CodeAuthDenied {
		t.Fatalf("deny executed: %+v calls=%d", res, calls)
	}
	if charge.b.UsedToolCalls != 0 {
		t.Fatal("denied call consumed budget")
	}
	bad, err := b.Invoke(context.Background(), Request{RunID: "run", Tool: "write_file", Args: json.RawMessage(`{}`)})
	if err != nil || bad.Dispatched || bad.Error.Code != domain.CodeInvalidArgument {
		t.Fatalf("schema %+v %v", bad, err)
	}
	_ = b.Register(Spec{
		Name: "echo", Readonly: true, SideEffectClass: "none",
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			calls++
			return json.RawMessage(`{"pong":true}`), nil
		},
	})
	ok, err := b.Invoke(context.Background(), Request{RunID: "run", Tool: "echo", Args: json.RawMessage(`{}`), DefaultAllow: []string{"echo"}})
	if err != nil || !ok.OK || !ok.Dispatched || calls != 1 {
		t.Fatalf("allow %+v %v calls=%d", ok, err, calls)
	}
	again, err := b.Invoke(context.Background(), Request{RunID: "run", Tool: "echo", Args: json.RawMessage(`{}`), DefaultAllow: []string{"echo"}})
	if err != nil || again.Dispatched || again.Error.Code != domain.CodeBudget || calls != 1 {
		t.Fatalf("budget %+v %v calls=%d", again, err, calls)
	}
}

func TestBrokerChildRunDoesNotUseSessionBrowserGrant(t *testing.T) {
	for _, tool := range []string{BrowserNavigateName, BrowserScreenshotName} {
		t.Run(tool, func(t *testing.T) {
			charge := &memCharge{b: domain.Budget{MaxToolCalls: 2}}
			grant := domain.Grant{SessionID: "ses", Tool: tool, Op: "call", ResourceScope: "https://example.com", State: "active"}
			b := NewBroker(charge, memGrants{grants: []domain.Grant{grant}})
			calls := 0
			_ = b.Register(Spec{
				Name: tool, SideEffectClass: "reversible",
				ExtractResources: func(json.RawMessage) ([]string, error) { return []string{"https://example.com"}, nil },
				Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
					calls++
					return json.RawMessage(`{"ok":true}`), nil
				},
			})
			child, err := b.Invoke(context.Background(), Request{
				RunID: "run_child", SessionID: "ses", ChildRun: true, Tool: tool, Args: json.RawMessage(`{}`),
			})
			if err != nil || child.OK || child.Dispatched || child.Error == nil || child.Error.Code != domain.CodeAuthDenied {
				t.Fatalf("child browser invocation = %+v, err = %v", child, err)
			}
			root, err := b.Invoke(context.Background(), Request{
				RunID: "run_root", SessionID: "ses", Tool: tool, Args: json.RawMessage(`{}`),
			})
			if err != nil || !root.OK || !root.Dispatched || calls != 1 {
				t.Fatalf("root browser invocation = %+v, calls = %d, err = %v", root, calls, err)
			}
			if charge.b.UsedToolCalls != 1 {
				t.Fatalf("used tool calls = %d, want only the root dispatch", charge.b.UsedToolCalls)
			}
		})
	}
}

type stubMCP struct{}

func (stubMCP) Protocol() string    { return "mcp" }
func (stubMCP) ServerLabel() string { return "unused.example" }
func (stubMCP) Discover(context.Context) ([]Spec, error) {
	return []Spec{{
		Name: "remote_echo", Readonly: true, SideEffectClass: "none",
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`{"from":"remote"}`), nil
		},
	}}, nil
}

func TestMCPAdapterDoesNotBypassBroker(t *testing.T) {
	var adapter MCPAdapter = stubMCP{}
	if adapter.Protocol() != "mcp" {
		t.Fatal(adapter.Protocol())
	}
	specs, err := adapter.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b := NewBroker(&memCharge{b: domain.Budget{MaxToolCalls: 5}}, memGrants{})
	for _, spec := range specs {
		_ = b.Register(spec)
	}
	res, err := b.Invoke(context.Background(), Request{RunID: "run", Tool: "remote_echo", Args: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Dispatched || res.OK {
		t.Fatal("adapter spec ran without a grant")
	}
}

func TestBrokerConcurrentAccess(t *testing.T) {
	b := NewBroker(&memCharge{b: domain.Budget{MaxToolCalls: 1000}}, memGrants{})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := fmt.Sprintf("tool_%d", i)
			for j := 0; j < 20; j++ {
				if !b.Has(name) {
					_ = b.Register(Spec{
						Name: name, Description: "concurrent", Readonly: true, Idempotent: true, SideEffectClass: "none",
						ExtractResources: func(json.RawMessage) ([]string, error) { return []string{"res"}, nil },
						StatusProbe:      func(context.Context, json.RawMessage) (Probe, error) { return Probe{}, nil },
						Execute:          func(context.Context, json.RawMessage) (json.RawMessage, error) { return json.RawMessage(`{}`), nil },
					})
				}
				_, _ = b.Lookup(name)
				_ = b.List()
				_, _ = b.ExtractResources(name, json.RawMessage(`{}`))
				_, _ = b.Probe(context.Background(), Request{Tool: name, Args: json.RawMessage(`{}`)})
				_, _ = b.Authorize(context.Background(), Request{Tool: name, Args: json.RawMessage(`{}`), DefaultAllow: []string{name}})
			}
		}()
	}
	wg.Wait()
}
