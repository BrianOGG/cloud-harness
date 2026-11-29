package transport

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
)

// https://registry.modelcontextprotocol.io/openapi.json describes the versioned directory.
// Search only reads metadata from this fixed endpoint, never a publisher's URL.
const mcpRegistryEndpoint = "https://registry.modelcontextprotocol.io/v0.1/servers"
const mcpRegistryPageSize = 20

type registryMCPServer struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Version     string `json:"version"`
	WebsiteURL  string `json:"websiteUrl"`
	Repository  struct {
		URL string `json:"url"`
	} `json:"repository"`
	Remotes []struct {
		Type      string                     `json:"type"`
		URL       string                     `json:"url"`
		Variables map[string]json.RawMessage `json:"variables"`
		Headers   []struct {
			Required bool   `json:"isRequired"`
			Value    string `json:"value"`
		} `json:"headers"`
	} `json:"remotes"`
	Packages []struct {
		Registry   string `json:"registryType"`
		Identifier string `json:"identifier"`
		Version    string `json:"version"`
	} `json:"packages"`
}

type catalogMCPItem struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Version     string   `json:"version"`
	SourceURL   string   `json:"source_url"`
	Remotes     []string `json:"remotes"`
	Packages    []string `json:"packages"`
	Notes       []string `json:"notes,omitempty"`
}

type catalogMCPPage struct {
	Items      []catalogMCPItem `json:"items"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

func validRegistryCursor(cursor string) bool {
	return len(cursor) <= 1024 && utf8.ValidString(cursor) && strings.IndexFunc(cursor, unicode.IsControl) == -1
}

func (c catalogClient) searchMCP(w http.ResponseWriter, r *http.Request) {
	q, ok := catalogQuery(w, r)
	if !ok {
		return
	}
	if utf8.RuneCountInString(q) < 3 {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "MCP Registry 搜索至少需要 3 个字符。"))
		return
	}
	query := r.URL.Query()
	cursor := query.Get("cursor")
	if len(query["cursor"]) > 1 || !validRegistryCursor(cursor) {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "无效的 MCP Registry 分页游标。"))
		return
	}
	params := url.Values{"search": {q}, "version": {"latest"}, "limit": {strconv.Itoa(mcpRegistryPageSize)}}
	if cursor != "" {
		params.Set("cursor", cursor)
	}
	raw, err := c.get(r.Context(), mcpRegistryEndpoint, params, 1<<20)
	if err != nil {
		catalogError(w, err)
		return
	}
	var page struct {
		Servers []struct {
			Server registryMCPServer `json:"server"`
			Meta   struct {
				Official struct {
					Status string `json:"status"`
				} `json:"io.modelcontextprotocol.registry/official"`
			} `json:"_meta"`
		} `json:"servers"`
		Metadata *struct {
			Count      *int   `json:"count"`
			NextCursor string `json:"nextCursor"`
		} `json:"metadata"`
	}
	if json.Unmarshal(raw, &page) != nil || page.Metadata == nil || page.Metadata.Count == nil ||
		*page.Metadata.Count != len(page.Servers) || len(page.Servers) > mcpRegistryPageSize {
		catalogError(w, errors.New("MCP Registry 返回了无效的结果"))
		return
	}
	next := page.Metadata.NextCursor
	if !validRegistryCursor(next) || (next != "" && next == cursor) {
		catalogError(w, errors.New("MCP Registry 返回了无效的分页游标"))
		return
	}
	result := catalogMCPPage{Items: make([]catalogMCPItem, 0, len(page.Servers)), NextCursor: next}
	for _, entry := range page.Servers {
		if entry.Server.Name != "" && entry.Server.Version != "" && entry.Meta.Official.Status != "deleted" {
			result.Items = append(result.Items, entry.Server.item(entry.Meta.Official.Status))
		}
	}
	writeJSON(w, http.StatusOK, result)
}

// Registry links are suggestions from third-party publishers. Match the MCP
// form's URL restrictions and only offer literal public HTTPS addresses.
var registryDNSName = regexp.MustCompile(`(?i)^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+(?:[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?)$`)

func registryHTTPS(raw string) string {
	u, err := config.ParseMCPEndpoint(raw)
	if err != nil || u.Scheme != "https" || len(raw) > 4096 || strings.ContainsAny(raw, "\\#") ||
		strings.ContainsAny(u.Path, "{}<>\\") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Is6() && !strings.HasPrefix(u.Host, "[") {
			return ""
		}
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
			return ""
		}
	} else if strings.HasPrefix(u.Host, "[") || !registryDNSName.MatchString(host) || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return ""
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return ""
		}
	}
	return u.String()
}

// A publisher's instructions may use a query or a section anchor. Only
// configured transport endpoints need the MCP client's stricter path rules.
func registrySourceURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 4096 {
		return ""
	}
	base := *u
	base.RawQuery, base.ForceQuery, base.Fragment, base.RawFragment = "", false, "", ""
	if registryHTTPS(base.String()) == "" {
		return ""
	}
	return u.String()
}

func (s registryMCPServer) item(status string) catalogMCPItem {
	item := catalogMCPItem{Name: s.Name, Title: s.Title, Description: s.Description, Version: s.Version,
		SourceURL: registrySourceURL(s.Repository.URL), Remotes: []string{}, Packages: []string{}}
	if item.Title == "" {
		item.Title = item.Name
	}
	if item.SourceURL == "" {
		item.SourceURL = registrySourceURL(s.WebsiteURL)
	}
	if item.SourceURL == "" {
		item.SourceURL = mcpRegistryEndpoint + "/" + url.PathEscape(s.Name) + "/versions/" + url.PathEscape(s.Version)
	}
	note := func(text string) {
		if !slices.Contains(item.Notes, text) {
			item.Notes = append(item.Notes, text)
		}
	}
	for _, pkg := range s.Packages {
		if pkg.Identifier == "" || pkg.Registry == "" {
			continue
		}
		if strings.Contains(pkg.Identifier, "://") && registryHTTPS(pkg.Identifier) == "" {
			continue
		}
		label := pkg.Registry + ": " + pkg.Identifier
		if pkg.Version != "" {
			label += " (" + pkg.Version + ")"
		}
		if !slices.Contains(item.Packages, label) && len(item.Packages) < 20 {
			item.Packages = append(item.Packages, label)
		}
	}
	if status == "deprecated" {
		note("此版本已弃用，请查看来源了解替代方案。")
		return item
	}
	for _, remote := range s.Remotes {
		if remote.Type != "streamable-http" {
			note("部分远端使用当前不支持的传输协议。")
			continue
		}
		endpoint := registryHTTPS(remote.URL)
		if endpoint == "" || len(remote.Variables) > 0 {
			note("部分地址包含模板或不符合远端服务的 HTTPS 地址要求。")
			continue
		}
		headerNeeded := false
		for _, header := range remote.Headers {
			if header.Required || header.Value != "" {
				headerNeeded = true
				break
			}
		}
		if headerNeeded {
			note("部分远端需要设置请求头，请查看来源中的认证和配置说明。")
			continue
		}
		if len(remote.Headers) > 0 {
			note("发布方声明了可配置的请求头，请核对来源中的认证说明。")
		}
		if !slices.Contains(item.Remotes, endpoint) && len(item.Remotes) < 20 {
			item.Remotes = append(item.Remotes, endpoint)
		}
	}
	if len(item.Remotes) == 0 && len(item.Packages) > 0 {
		note("软件包的本地安装和配置方式见来源。")
	}
	if len(item.Remotes) == 0 && len(item.Notes) == 0 {
		note("此条目没有可直接填写的远端地址，请查看来源。")
	}
	return item
}
