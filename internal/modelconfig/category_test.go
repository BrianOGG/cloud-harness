package modelconfig

import "testing"

func TestFilterChatModelsKeepsConversationEntriesOnly(t *testing.T) {
	models := []Model{
		{ID: "step-5", Category: "chat"},
		{ID: "stepaudio-2.5-tts", Category: "other"},
		{ID: "text-embedding-3", Category: "other"},
		{ID: "vision-chat", Category: "chat", InputModalities: []string{"text", "image"}},
		{ID: "audio-only", Category: "chat", InputModalities: []string{"audio"}},
	}
	got := FilterChatModels(models)
	if len(got) != 2 || got[0].ID != "step-5" || got[1].ID != "vision-chat" {
		t.Fatalf("FilterChatModels = %#v", got)
	}
}

func TestLikelyNonChatModelIDIsConservative(t *testing.T) {
	for _, id := range []string{"stepaudio-2.5-tts", "whisper-1", "text-embedding-3", "rerank-v2"} {
		if !LikelyNonChatModelID(id) {
			t.Fatalf("%s should be rejected", id)
		}
	}
	for _, id := range []string{"step-5", "my-private-model", "vision-chat"} {
		if LikelyNonChatModelID(id) {
			t.Fatalf("%s should remain available", id)
		}
	}
}
