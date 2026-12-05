package mock

import (
	"bytes"
	"context"
	"encoding/base64"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
)

func TestContinuationRoundTripKeepsOpaqueBytes(t *testing.T) {
	sig := []byte("SIG-MOCK-OPAQUE-1")
	payload := []byte(`{"reasoning":"SECRET-MOCK-PAYLOAD"}`)
	scripted := domain.ModelResponse{
		Provider: "mock",
		Complete: true,
		Items: []domain.ResponseItem{
			{Ordinal: 0, Kind: domain.ItemText, Text: "visible"},
			{Ordinal: 1, Kind: domain.ItemOpaque, Opaque: &domain.OpaqueItem{Provider: "mock", Kind: "reasoning", Payload: payload, Signature: sig}},
			{Ordinal: 2, Kind: domain.ItemToolCall, ToolCall: &domain.ToolCall{ProviderCallID: "c1", Name: "read_file", Arguments: []byte(`{"path":"a"}`)}},
		},
	}
	m := &Mock{Responses: []domain.ModelResponse{scripted}}
	first, err := m.Complete(context.Background(), provider.Request{Messages: []provider.Message{{Role: "user", Content: "go"}}})
	if err != nil {
		t.Fatal(err)
	}
	cont, degraded, err := domain.PrepareContinuation("mock", first)
	if err != nil || degraded {
		t.Fatalf("degraded=%v err=%v", degraded, err)
	}
	if _, err := m.Complete(context.Background(), provider.Request{
		Messages:             []provider.Message{{Role: "user", Content: "go"}},
		ContinuationProvider: "mock",
		Continuation:         cont,
	}); err != nil {
		t.Fatal(err)
	}
	got := m.Requests[1].Continuation
	if len(got) != 3 || got[1].Kind != domain.ItemOpaque {
		t.Fatalf("continuation %#v", got)
	}
	if !bytes.Equal(got[1].Opaque.Signature, sig) || !bytes.Equal(got[1].Opaque.Payload, payload) {
		t.Fatal("mock continuation changed opaque bytes")
	}
	if got[2].ToolCall.ProviderCallID != "c1" || got[0].Text != "visible" {
		t.Fatal("order changed")
	}
	got[1].Opaque.Signature[0] = 'X'
	if scripted.Items[1].Opaque.Signature[0] == 'X' {
		t.Fatal("request log aliases the scripted signature")
	}
}

func TestMockRecordsImageMetadataWithoutPayload(t *testing.T) {
	data, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC")
	if err != nil {
		t.Fatal(err)
	}
	image := provider.Image{MediaType: "image/png", Width: 1, Height: 1, Data: data}
	m := &Mock{}
	_, err = m.Complete(context.Background(), provider.Request{Messages: []provider.Message{{
		Role: "user", Content: "check this", Images: []provider.Image{image},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Requests) != 1 || len(m.Requests[0].Messages[0].Images) != 1 {
		t.Fatalf("mock request image count: %+v", m.Requests)
	}
	got := m.Requests[0].Messages[0].Images[0]
	if got.Width != 1 || got.Height != 1 || got.MediaType != "image/png" || got.SizeBytes != len(image.Data) || len(got.Data) != 0 {
		t.Fatalf("mock recorded payload or lost metadata: %+v", got)
	}
}
