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
	"time"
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

// Resolve updates by the stored publisher and slug, independent of search ranking.
func (c catalogClient) latestSkill(w http.ResponseWriter, r *http.Request) {
	owner, slug := r.URL.Query().Get("owner"), r.URL.Query().Get("slug")
	if !clawHubIdentifier.MatchString(owner) || !clawHubIdentifier.MatchString(slug) {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "请提供有效的发布者和技能标识"))
		return
	}
	body, err := c.get(r.Context(), clawHubAPI+"/skills/"+url.PathEscape(slug), url.Values{"ownerHandle": {owner}}, clawHubMetadataBytes)
	if err != nil {
		catalogError(w, err)
		return
	}
	var detail struct {
		Skill         struct{ Slug string }
		Owner         struct{ Handle string }
		LatestVersion struct{ Version string }
	}
	if json.Unmarshal(body, &detail) != nil || detail.Skill.Slug != slug || detail.Owner.Handle != owner || !clawHubVersion.MatchString(detail.LatestVersion.Version) {
		catalogError(w, errors.New("ClawHub 未返回该来源的最新版本"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, skills.SkillOrigin{Owner: owner, Slug: slug, Version: detail.LatestVersion.Version})
}

type clawHubFile struct {
	Path        string
	Size        *int64
	SHA256      string
	ContentType string
	Type        string
	Mode        json.RawMessage
	Target      string
	LinkTarget  string
	Symlink     json.RawMessage
}

type clawHubPreview struct {
	Plan    *skills.BundlePlan `json:"plan,omitempty"`
	Files   []string           `json:"files"`
	Content string             `json:"content,omitempty"`
	Reason  string             `json:"reason,omitempty"`
}

func (c catalogClient) previewSkill(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	owner, slug, version := q.Get("owner"), q.Get("slug"), q.Get("version")
	if !clawHubIdentifier.MatchString(owner) || !clawHubIdentifier.MatchString(slug) || !clawHubVersion.MatchString(version) {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "请提供有效的 ClawHub 发布者、技能标识和确切版本"))
		return
	}
	scope := q.Get("scope")
	apply := r.Method == http.MethodPost
	var expected struct {
		Digest   string `json:"digest"`
		Revision string `json:"revision"`
	}
	if apply {
		if err := decode(r, &expected); err != nil {
			writeErr(w, err)
			return
		}
		if len(expected.Digest) != 64 || scope == "" {
			writeErr(w, domain.E(domain.CodeInvalidArgument, "请先预览此作用域的版本"))
			return
		}
	}
	if scope != "" && (scope != "project" && scope != "global" || c.workspace == nil) {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "技能作用域不可用"))
		return
	}
	// Bound the aggregate latency, including a server that stalls on each file.
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	preview, bundle, err := c.fetchBundle(ctx, skills.SkillOrigin{Owner: owner, Slug: slug, Version: version})
	if err != nil {
		catalogError(w, err)
		return
	}
	if preview.Reason != "" && apply {
		writeErr(w, domain.E(domain.CodeConflict, preview.Reason))
		return
	}
	if scope != "" && preview.Reason == "" {
		workspace := *c.workspace
		if c.root != nil {
			if workspace, err = c.root(r); err != nil {
				writeErr(w, err)
				return
			}
		}
		plan, err := skills.ReviewSkillBundle(workspace, scope, bundle, expected.Digest, expected.Revision)
		if err != nil {
			writeErr(w, err)
			return
		}
		preview.Plan = &plan
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, preview)
}

func (c catalogClient) fetchBundle(ctx context.Context, id skills.SkillOrigin) (clawHubPreview, skills.SkillBundle, error) {
	preview := clawHubPreview{Files: []string{}}
	bundle := skills.SkillBundle{SkillOrigin: id, Files: map[string][]byte{}}
	base := clawHubAPI + "/skills/" + url.PathEscape(id.Slug)
	params := url.Values{"ownerHandle": {id.Owner}}
	body, err := c.get(ctx, base+"/versions/"+url.PathEscape(id.Version), params, clawHubMetadataBytes)
	if err != nil {
		return preview, bundle, err
	}
	var manifest struct {
		Owner   struct{ Handle string }
		Skill   struct{ Slug, OwnerHandle string }
		Version struct {
			Version  string
			Files    []clawHubFile
			Security *struct{ Status string }
		}
	}
	if err := json.Unmarshal(body, &manifest); err != nil {
		return preview, bundle, err
	}
	if manifest.Skill.Slug != id.Slug || manifest.Version.Version != id.Version || manifest.Owner.Handle != "" && manifest.Owner.Handle != id.Owner || manifest.Skill.OwnerHandle != "" && manifest.Skill.OwnerHandle != id.Owner {
		return preview, bundle, errors.New("ClawHub 返回的来源或版本与请求不符")
	}
	files := manifest.Version.Files
	for _, f := range files[:min(len(files), skills.MaxBundleFiles)] {
		preview.Files = append(preview.Files, f.Path)
	}
	if scan := manifest.Version.Security; scan != nil && scan.Status != "" && scan.Status != "clean" {
		preview.Reason = "此版本未通过 ClawHub 的安全检查。"
		return preview, bundle, nil
	}
	if len(files) > skills.MaxBundleFiles {
		preview.Reason = "版本超过 32 个文件"
		return preview, bundle, nil
	}
	if err := skills.ValidateBundlePaths(preview.Files); err != nil {
		preview.Reason = err.Error()
		return preview, bundle, nil
	}
	var total int64
	for _, file := range files {
		if reason := file.rejectReason(); reason != "" {
			preview.Reason = file.Path + "：" + reason
			return preview, bundle, nil
		}
		if *file.Size > skills.MaxBundleBytes-total {
			preview.Reason = file.Path + "：技能包总大小超过 512 KiB"
			return preview, bundle, nil
		}
		total += *file.Size
	}
	params.Set("version", id.Version)
	for _, file := range files {
		params.Set("path", file.Path)
		data, err := c.get(ctx, base+"/file", params, *file.Size)
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				preview.Reason = file.Path + " 的大小超过版本清单声明值。"
				if file.Path == "SKILL.md" && *file.Size == skills.MaxSkillBytes {
					preview.Reason = "SKILL.md 超过 64 KiB"
				}
				return preview, bundle, nil
			}
			return preview, bundle, err
		}
		digest, _ := hex.DecodeString(file.SHA256)
		hash := sha256.Sum256(data)
		if int64(len(data)) != *file.Size || !bytes.Equal(digest, hash[:]) {
			preview.Reason = file.Path + " 的大小或 SHA-256 摘要与版本清单不符。"
			return preview, bundle, nil
		}
		if file.Path == "SKILL.md" {
			if bytes.IndexFunc(data, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) >= 0 {
				preview.Reason = "SKILL.md 包含非文本控制字符。"
				return preview, bundle, nil
			}
			if err := skills.ValidateSkillImport(data); err != nil {
				preview.Reason = "SKILL.md：" + err.Error()
				return preview, bundle, nil
			}
		}
		bundle.Files[file.Path] = data
	}
	preview.Content = string(bundle.Files["SKILL.md"])
	return preview, bundle, nil
}

func (file clawHubFile) rejectReason() string {
	if file.Type != "" && file.Type != "file" && file.Type != "regular" || file.Target != "" || file.LinkTarget != "" || len(file.Symlink) > 0 && string(file.Symlink) != "false" && string(file.Symlink) != "null" {
		return "版本包含链接或特殊文件"
	}
	// If upstream supplies a file mode, accept only regular-file metadata.
	if len(file.Mode) > 0 {
		var mode uint32
		var octal string
		if json.Unmarshal(file.Mode, &octal) == nil {
			n, err := strconv.ParseUint(octal, 8, 32)
			if err != nil {
				return "无效的文件模式"
			}
			mode = uint32(n)
		} else if json.Unmarshal(file.Mode, &mode) != nil {
			return "无效的文件模式"
		}
		if mode > 0777 && mode&0170000 != 0100000 {
			return "版本包含链接或特殊文件"
		}
	}
	if file.Size == nil || *file.Size < 0 {
		return "文件清单缺少有效的大小。"
	}
	if file.Path == "SKILL.md" && *file.Size > skills.MaxSkillBytes {
		return "文件超过 64 KiB，无法导入。"
	}
	if digest, err := hex.DecodeString(file.SHA256); err != nil || len(digest) != sha256.Size {
		return "文件清单缺少有效的 SHA-256 摘要。"
	}
	if file.ContentType != "" && file.Path == "SKILL.md" {
		mediaType, _, _ := mime.ParseMediaType(file.ContentType)
		switch mediaType {
		case "application/octet-stream", "text/markdown", "text/plain", "text/x-markdown":
		default:
			return "SKILL.md 未标为 Markdown 或纯文本。"
		}
	}
	return ""
}
