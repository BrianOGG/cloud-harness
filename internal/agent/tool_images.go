package agent

import (
	"encoding/json"

	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// toolImageMetadata is the public, byte-free shape shared by result_json,
// the model-visible tool result, the trace API, and the web process card.
func toolImageMetadata(artifacts []storage.ToolImageArtifact) []map[string]any {
	out := make([]map[string]any, 0, len(artifacts))
	for _, artifact := range artifacts {
		out = append(out, map[string]any{
			"id":         artifact.ID,
			"sha256":     artifact.SHA256,
			"media_type": artifact.MediaType,
			"width":      artifact.Width,
			"height":     artifact.Height,
			"size_bytes": artifact.SizeBytes,
		})
	}
	return out
}

func toolDataWithImages(data json.RawMessage, artifacts []storage.ToolImageArtifact, persisted bool) json.RawMessage {
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil || object == nil {
		return data
	}
	object["image_persisted"] = persisted
	if persisted && len(artifacts) > 0 {
		object["image_artifacts"] = toolImageMetadata(artifacts)
	} else {
		delete(object, "image_artifacts")
	}
	raw, err := json.Marshal(object)
	if err != nil {
		return data
	}
	return raw
}
