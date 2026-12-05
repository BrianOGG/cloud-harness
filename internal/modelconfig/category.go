package modelconfig

import "strings"

// ModelCategory leaves unfamiliar/manual IDs in the primary conversation list.
func ModelCategory(id, name string) string {
	text := strings.ToLower(id + " " + name)
	for _, hint := range []string{"tts", "asr", "realtime", "real-time", "whisper", "embedding", "embed-", "image", "video", "router", "rerank", "transcrib", "speech"} {
		if strings.Contains(text, hint) {
			return "other"
		}
	}
	return "chat"
}

// ChatModel reports whether a catalog entry belongs in the conversation picker.
func ChatModel(model Model) bool {
	if model.Category != "" && model.Category != "chat" {
		return false
	}
	if len(model.InputModalities) > 0 {
		text := false
		for _, modality := range model.InputModalities {
			if strings.EqualFold(strings.TrimSpace(modality), "text") {
				text = true
				break
			}
		}
		if !text {
			return false
		}
	}
	return model.Category == "chat" || ModelCategory(model.ID, model.DisplayName) == "chat"
}

// FilterChatModels removes known non-conversation entries without changing order.
func FilterChatModels(models []Model) []Model {
	out := make([]Model, 0, len(models))
	for _, model := range models {
		if ChatModel(model) {
			out = append(out, model)
		}
	}
	return out
}

// LikelyNonChatModelID catches obvious manual audio/embedding entries while
// leaving unfamiliar model IDs available for custom providers.
func LikelyNonChatModelID(id string) bool {
	text := strings.ToLower(strings.TrimSpace(id))
	for _, hint := range []string{"tts", "asr", "whisper", "embedding", "embed-", "rerank", "transcrib", "speech"} {
		if strings.Contains(text, hint) {
			return true
		}
	}
	return false
}
