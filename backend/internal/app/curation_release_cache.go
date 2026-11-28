package app

import (
	"time"

	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

// 升级只读 ReleaseByID 的 JSON 响应缓存。GET 键使用 Requester 的规范化地址，
// 投影发行组资料、署名及录音编号，沿用来源缓存的有效期。
func cachedReleaseCredits(directory, baseURL string, now func() time.Time) func(string) (*sources.Release, error) {
	if directory == "" {
		return nil
	}
	if now == nil {
		now = time.Now
	}
	return func(id string) (*sources.Release, error) {
		return musicbrainz.CachedRelease(directory, baseURL, id, now())
	}
}
