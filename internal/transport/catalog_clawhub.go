package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	skills "github.com/BrianOGG/cloud-harness/internal/context"
	"github.com/BrianOGG/cloud-harness/internal/domain"
)

const (
	clawHubSite          = "https://clawhub.ai"
	clawHubAPI           = clawHubSite + "/api/v1"
	clawHubSearchLimit   = 20
	clawHubMetadataBytes = 512 << 10
)

var (
	clawHubIdentifier = regexp.MustCompile(`^[\pL\pN_-][\pL\pN_.-]{0,127}$`)
	clawHubVersion    = regexp.MustCompile(`^v?[0-9][0-9A-Za-z.+-]{0,127}$`)
)

type clawHubSkillItem struct {
	Name        string `json:"name"`
	Owner       string `json:"owner"`
	Slug        string `json:"slug"`
	Version     string `json:"version"`
	Description string `json:"description"`
	SourceURL   string `json:"source_url"`
}

func (c catalogClient) searchSkills(w http.ResponseWriter, r *http.Request) {
	q, ok := catalogQuery(w, r)
	if !ok {
		return
	}
	// The skill-family package search includes latestVersion in the same
	// response. The legacy skill search can return a null version.
	params := url.Values{"q": {q}, "family": {"skill"}, "limit": {strconv.Itoa(clawHubSearchLimit)}}
	body, err := c.get(r.Context(), clawHubAPI+"/packages/search", params, clawHubMetadataBytes)
	if err != nil {
		catalogError(w, err)
		return
	}
	var result struct {
		Results []struct {
			Package struct {
				Family, DisplayName, Name, OwnerHandle, LatestVersion, Summary string
			}
		}
	}
	if err := json.Unmarshal(body, &result); err != nil {
		catalogError(w, err)
		return
	}
	if result.Results == nil {
		catalogError(w, errors.New("ClawHub 搜索响应缺少结果列表"))
		return
	}
	items := make([]clawHubSkillItem, 0, min(len(result.Results), clawHubSearchLimit))
	for _, hit := range result.Results {
		p := hit.Package
		if p.Family != "skill" || !clawHubIdentifier.MatchString(p.Name) || !clawHubIdentifier.MatchString(p.OwnerHandle) {
			continue
		}
		name := strings.TrimSpace(p.DisplayName)
		if name == "" {
			name = p.Name
		}
		version := p.LatestVersion
		if !clawHubVersion.MatchString(version) {
			version = "" // Listing remains available without an importable version.
		}
		items = append(items, clawHubSkillItem{
			Name: name, Owner: p.OwnerHandle, Slug: p.Name, Version: version,
			Description: p.Summary, SourceURL: clawHubSite + "/" + url.PathEscape(p.OwnerHandle) + "/skills/" + url.PathEscape(p.Name),
		})
		if len(items) == clawHubSearchLimit {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string][]clawHubSkillItem{"items": items})
}

type clawHubFile struct {
	Path        string
	Size        *int64
	SHA256      string
	ContentType string
}

type clawHubPreview struct {
	Files   []string `json:"files"`
	Content string   `json:"content,omitempty"`
	Reason  string   `json:"reason,omitempty"`
}

func (c catalogClient) previewSkill(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	owner, slug, version := q.Get("owner"), q.Get("slug"), q.Get("version")
	if !clawHubIdentifier.MatchString(owner) || !clawHubIdentifier.MatchString(slug) || !clawHubVersion.MatchString(version) {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "请提供有效的 ClawHub 发布者、技能标识和确切版本"))
		return
	}
	base := clawHubAPI + "/skills/" + url.PathEscape(slug)
	params := url.Values{"ownerHandle": {owner}}
	body, err := c.get(r.Context(), base+"/versions/"+url.PathEscape(version), params, clawHubMetadataBytes)
	if err != nil {
		catalogError(w, err)
		return
	}
	var manifest struct {
		Skill   struct{ Slug string }
		Version struct {
			Version string
			Files   []clawHubFile
		}
	}
	if err := json.Unmarshal(body, &manifest); err != nil {
		catalogError(w, err)
		return
	}
	if manifest.Skill.Slug != slug || manifest.Version.Version != version {
		catalogError(w, errors.New("ClawHub 返回的技能或版本与请求不符"))
		return
	}
	files := manifest.Version.Files
	preview := clawHubPreview{Files: make([]string, 0, len(files))}
	for _, file := range files {
		preview.Files = append(preview.Files, file.Path)
	}
	if len(files) != 1 || files[0].Path != "SKILL.md" {
		preview.Reason = "此版本的文件清单不符合导入要求。仅支持只包含一个根目录 SKILL.md 的技能。"
	} else {
		params.Set("version", version)
		params.Set("path", "SKILL.md")
		preview.Content, preview.Reason, err = c.clawHubDocument(r.Context(), base+"/file", params, files[0])
		if err != nil {
			catalogError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, preview)
}

func (c catalogClient) clawHubDocument(ctx context.Context, endpoint string, params url.Values, file clawHubFile) (content, reason string, err error) {
	const sizeReason = "SKILL.md 超过 64 KiB，无法导入。"
	if file.Size == nil || *file.Size < 0 {
		return "", "文件清单缺少有效的 SKILL.md 大小。", nil
	}
	if *file.Size > skills.MaxSkillBytes {
		return "", sizeReason, nil
	}
	if file.ContentType != "" {
		// ClawHub sometimes stores ordinary Markdown as application/octet-stream.
		// For that generic type (and an omitted type), validate the actual bytes.
		mediaType, _, _ := mime.ParseMediaType(file.ContentType)
		switch mediaType {
		case "application/octet-stream", "text/markdown", "text/plain", "text/x-markdown":
		default:
			return "", "此版本的 SKILL.md 未标为 Markdown 或纯文本。", nil
		}
	}
	digest, err := hex.DecodeString(file.SHA256)
	if err != nil || len(digest) != sha256.Size {
		return "", "文件清单缺少有效的 SKILL.md SHA-256 摘要。", nil
	}
	// Request the original bytes. The upstream preview option can escape the
	// document and would no longer match the published checksum.
	data, err := c.get(ctx, endpoint, params, skills.MaxSkillBytes)
	if err != nil {
		var sizeError *http.MaxBytesError
		if errors.As(err, &sizeError) {
			return "", sizeReason, nil
		}
		return "", "", err
	}
	hash := sha256.Sum256(data)
	if int64(len(data)) != *file.Size || !bytes.Equal(hash[:], digest) {
		return "", "SKILL.md 的大小或 SHA-256 摘要与版本清单不符。", nil
	}
	if bytes.IndexFunc(data, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) >= 0 {
		return "", "SKILL.md 包含非文本控制字符。", nil
	}
	if err := skills.ValidateSkillImport(data); err != nil {
		return "", "SKILL.md 无法导入：" + err.Error(), nil
	}
	return string(data), "", nil
}
