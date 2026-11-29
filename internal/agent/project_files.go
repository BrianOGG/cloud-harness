package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	contextpkg "github.com/BrianOGG/cloud-harness/internal/context"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

func checkProjectFiles(workspace string, files []string) error {
	if workspace == "" || len(files) > contextpkg.MaxFileReferences {
		return domain.E(domain.CodeInvalidArgument, "请在已绑定的工作区内选择最多 10 个文件")
	}
	policy, err := security.LoadPolicy(workspace)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(files))
	for _, path := range files {
		if seen[path] {
			return domain.E(domain.CodeInvalidArgument, "项目文件重复："+path)
		}
		seen[path] = true
		if err := tools.CheckProjectFile(policy, path); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) projectFileContext(ctx context.Context, run storage.Run, policy *security.Policy, files []string, existing []contextpkg.Reference) (string, []contextpkg.Reference, error) {
	fileCount := len(files)
	for _, ref := range existing {
		if ref.Type == "file" {
			fileCount++
		}
	}
	if fileCount > contextpkg.MaxFileReferences {
		return "", nil, domain.E(domain.CodeInvalidArgument, "每轮最多可引用 10 个文件")
	}
	if m.Broker == nil {
		return "", nil, domain.E(domain.CodeToolError, "工作区文件读取工具不可用")
	}
	var block strings.Builder
	var refs []contextpkg.Reference
	for _, path := range files {
		if err := tools.CheckProjectFile(policy, path); err != nil {
			return "", nil, err
		}
		args, _ := json.Marshal(map[string]string{"path": path})
		result, err := m.Broker.Invoke(ctx, tools.Request{RunID: run.ID, SessionID: run.SessionID, InvocationID: domain.NewID("inv_ref_"), Tool: "read_file", ProjectFile: true, Args: args, Now: m.now()})
		if err != nil {
			return "", nil, err
		}
		if result.Error != nil {
			return "", nil, result.Error
		}
		var body struct {
			Content   string
			Truncated bool
		}
		if err := json.Unmarshal(result.Data, &body); err != nil {
			return "", nil, err
		}
		fmt.Fprintf(&block, "\n\n[file %q]\n%s", path, body.Content)
		if body.Truncated {
			block.WriteString("\n[truncated at 8KiB]")
		}
		refs = append(refs, contextpkg.Reference{Type: "file", Path: path, Bytes: len(body.Content)})
	}
	return block.String(), refs, nil
}

// Persist only the user's text and attachment labels in conversation history.
// CLI images keep their existing transcript behavior.
func (opts RunOptions) visibleInput(message string) string {
	var labels []string
	for _, name := range opts.Files {
		labels = append(labels, "文件 · "+name)
	}
	uploaded := 0
	for _, image := range opts.Images {
		if image.Uploaded {
			uploaded++
		}
	}
	if uploaded > 0 {
		labels = append(labels, fmt.Sprintf("图片 · %d 张", uploaded))
	}
	if len(labels) == 0 {
		return message
	}
	if message != "" {
		message += "\n\n"
	}
	return message + strings.Join(labels, "\n")
}
