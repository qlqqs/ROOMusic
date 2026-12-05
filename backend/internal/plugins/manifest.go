package plugins

import (
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"golang.org/x/net/http/httpguts"
)

const ABIVersion = 1

type Manifest struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Version   string     `json:"version"`
	Author    string     `json:"author"`
	ABI       int        `json:"abi"`
	Upstreams []Upstream `json:"upstreams"`
	Keys      []Key      `json:"keys"`
	FileIDs   []FileID   `json:"file_ids,omitempty"`
}

type FileID struct {
	Key     string   `json:"key"`
	Formats []string `json:"formats"`
	Scope   string   `json:"scope"`
}

var ErrInvalidManifest = i18n.NewError(i18n.T("插件清单无效", "The plugin manifest is invalid"))

func invalidManifestError(detail i18n.Text) error {
	return i18n.WrapError(i18n.T(ErrInvalidManifest.Zh+"："+detail.Zh, ErrInvalidManifest.En+". "+detail.En), ErrInvalidManifest)
}

func validateFileIDs(ids []FileID) error {
	if len(ids) > 8 {
		return invalidManifestError(i18n.T("文件编号声明最多 8 条。", "A plugin can declare up to 8 file identifiers."))
	}
	for _, id := range ids {
		if !label(id.Key, 64) || id.Scope != "album" || len(id.Formats) == 0 {
			return invalidManifestError(i18n.T("文件编号的名称、适用范围或格式无效。", "The file identifier name, scope, or format is invalid."))
		}
		for _, format := range id.Formats {
			switch format {
			case "flac", "mp3", "ogg", "opus", "wav", "m4a", "ape", "wv", "aif", "aiff", "dsf", "dff":
			default:
				return invalidManifestError(i18n.Tf("不支持文件编号格式 %q。", "The file identifier format %q is not supported.", format))
			}
		}
	}
	return nil
}

type Upstream struct {
	ID            string `json:"id"`
	BaseURL       string `json:"base_url"`
	MinIntervalMS int    `json:"min_interval_ms"`
}

type Injection struct {
	In   string `json:"in"`
	Name string `json:"name"`
}

type Key struct {
	Name     string    `json:"name"`
	Optional bool      `json:"optional"`
	Inject   Injection `json:"inject"`
	Upstream string    `json:"upstream"`
}

var pluginID = regexp.MustCompile(`^[a-z0-9-]{3,40}$`)
var upstreamID = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
var keyID = regexp.MustCompile(`^[a-z_]{1,32}$`)

func strict(b []byte, v any) bool {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return utf8.Valid(b) && d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}

func label(v string, n int) bool {
	return len(v) <= n && validLabel(v)
}

func validLabel(v string) bool {
	return strings.TrimSpace(v) != "" && strings.IndexFunc(v, unicode.IsControl) < 0
}

func webURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && label(raw, 2048) && u.Hostname() != "" && u.User == nil && (u.Scheme == "https" || u.Scheme == "http")
}

func parseManifest(b []byte) (Manifest, error) {
	var m Manifest
	if !strict(b, &m) || !pluginID.MatchString(m.ID) || !label(m.Name, 160) || !label(m.Version, 64) || !label(m.Author, 160) {
		return m, i18n.NewError(i18n.T("清单标识、作者、版本或名称无效。", "The manifest ID, author, version, or name is invalid."))
	}
	if m.ABI != ABIVersion {
		return m, i18n.NewError(i18n.Tf("插件 ABI %d 不受支持，当前需要 ABI %d。", "Plugin ABI %d is not supported. ABI %d is required.", m.ABI, ABIVersion))
	}
	if err := validateFileIDs(m.FileIDs); err != nil {
		return m, err
	}
	ups := map[string]bool{}
	for _, up := range m.Upstreams {
		u, ok := webURL(up.BaseURL)
		if !ok || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || !safePath(u.EscapedPath()) || !upstreamID.MatchString(up.ID) || ups[up.ID] || up.MinIntervalMS < 0 || up.MinIntervalMS > 86400000 {
			return m, i18n.NewError(i18n.T("清单中的外部服务地址、标识或请求间隔无效。", "The address, ID, or request interval for an external service in the manifest is invalid."))
		}
		ups[up.ID] = true
	}
	names := map[string]bool{}
	targets := map[string]bool{}
	for _, k := range m.Keys {
		target := k.Upstream + "/" + k.Inject.In + "/" + strings.ToLower(k.Inject.Name)
		if !keyID.MatchString(k.Name) || names[k.Name] || targets[target] || !ups[k.Upstream] || !httpguts.ValidHeaderFieldName(k.Inject.Name) || len(k.Inject.Name) > 128 {
			return m, i18n.NewError(i18n.T("清单中的密钥名称、位置或外部服务无效。", "The key name, location, or external service in the manifest is invalid."))
		}
		switch k.Inject.In {
		case "query":
		case "header":
			switch strings.ToLower(k.Inject.Name) {
			case "host", "user-agent", "accept", "connection", "transfer-encoding", "content-length", "upgrade", "proxy-authorization", "accept-encoding":
				return m, i18n.NewError(i18n.T("密钥不能覆盖请求控制头。", "A key cannot override a request control header."))
			}
		default:
			return m, i18n.NewError(i18n.T("请将密钥位置设为请求标头或查询参数。", "Set the key location to a request header or query parameter."))
		}
		names[k.Name] = true
		targets[target] = true
	}
	if m.Upstreams == nil {
		m.Upstreams = []Upstream{}
	}
	if m.Keys == nil {
		m.Keys = []Key{}
	}
	return m, nil
}

func safePath(raw string) bool {
	if strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "?#\\") {
		return false
	}
	for _, part := range strings.Split(raw, "/") {
		s, err := url.PathUnescape(part)
		if err != nil || s == "." || s == ".." || strings.ContainsAny(s, "/\\%") || strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return false
		}
	}
	return true
}
