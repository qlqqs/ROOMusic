package updatecheck

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/buildinfo"
)

// 版本各段没有前导零，先比位数再比字典序，可覆盖超过机器整数的版本号。
func newerVersion(current, latest string) bool {
	if !buildinfo.ValidVersion(current) || !buildinfo.ValidVersion(latest) || strings.Contains(latest, "-") {
		return false
	}
	core, _, prerelease := strings.Cut(current, "-")
	installed := strings.Split(core, ".")
	for i, part := range strings.Split(latest, ".") {
		if len(part) != len(installed[i]) {
			return len(part) > len(installed[i])
		}
		if part != installed[i] {
			return part > installed[i]
		}
	}
	return prerelease
}

func (s *Service) fetch(ctx context.Context) (version, releaseURL, code string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.endpoint, nil)
	if err != nil {
		return "", "", "network"
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ROOMusic/"+s.options.Version)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := s.client.Do(req)
	if resp != nil {
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", "", "http_" + strconv.Itoa(resp.StatusCode)
		}
	}
	if err != nil {
		return "", "", "network"
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", "invalid_response"
	}
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return "", "", "network"
	}
	var r struct {
		Tag        string `json:"tag_name"`
		URL        string `json:"html_url"`
		Draft      *bool  `json:"draft"`
		Prerelease *bool  `json:"prerelease"`
	}
	if len(body) > limit || json.Unmarshal(body, &r) != nil || r.Draft == nil || *r.Draft || r.Prerelease == nil || *r.Prerelease {
		return "", "", "invalid_response"
	}
	version = strings.TrimPrefix(r.Tag, "v")
	if !buildinfo.ValidVersion(version) || strings.Contains(version, "-") || !strings.HasPrefix(r.URL, buildinfo.ProjectURL+"/releases/") {
		return "", "", "invalid_response"
	}
	return version, r.URL, ""
}
