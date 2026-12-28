// Package musicbrainz 提供 MusicBrainz 的实体查询和发行、录音、艺人查找。
package musicbrainz

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func Declaration() sources.Declaration {
	return sources.Declaration{ID: "musicbrainz", Name: "MusicBrainz", Capabilities: []sources.Capability{sources.ReleaseLookup, sources.RecordingLookup, sources.ArtistLookup}, DefaultEnabled: true, MinInterval: 1100 * time.Millisecond}
}

type Options = sources.Options
type Client struct {
	cacheReads  *CacheReads
	baseURL     string
	cacheDir    string
	now         func() time.Time
	requests    *sources.Requester
	saveRelease func(context.Context, string, string, json.RawMessage, time.Time) error
}

func New(opts Options) *Client {
	base := strings.TrimRight(opts.BaseURL, "/")
	if base == "" {
		base = "https://musicbrainz.org/ws/2"
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	opts.MaxRedirects, opts.AllowRedirect = 1, serviceRedirect(base)
	return &Client{baseURL: base, cacheDir: opts.DataDirectory, now: opts.Now, requests: sources.NewRequester(Declaration(), opts)}
}

// 条目合并后，按旧编号读取返回 301，指向同类条目的新编号并保留查询参数，一次到位。
// 只放行配置地址之下的这一跳，其余跳转照旧拒绝。
func serviceRedirect(base string) func(*url.URL) bool {
	service, err := url.Parse(base)
	if err != nil {
		return nil
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	return func(u *url.URL) bool {
		return u.Scheme == service.Scheme && strings.EqualFold(u.Hostname(), service.Hostname()) && port(u) == port(service) &&
			strings.HasPrefix(u.Path, strings.TrimRight(service.Path, "/")+"/")
	}
}

// 合并后旧编号读到的正文是现用编号。正文编号合法就视为合并，不合法仍是坏响应。
func entityIDValid(requested, got string) bool {
	return strings.EqualFold(got, requested) || uuid.Valid(got)
}

// WithReleaseSnapshots 让整理查找保存原文；客户端副本共用限流器和响应缓存。
func (c Client) WithReleaseSnapshots(save func(context.Context, string, string, json.RawMessage, time.Time) error) sources.ReleaseFinder {
	c.saveRelease = save
	return &c
}

func (c *Client) BaseURL() string                       { return c.baseURL }
func (c *Client) Limiter() *sources.Limiter             { return c.requests.Limiter() }
func (c *Client) StartCacheCleanup(ctx context.Context) { c.requests.StartCacheCleanup(ctx) }

func (c *Client) get(ctx context.Context, path string, params url.Values, decode func([]byte) (bool, bool)) error {
	params.Set("fmt", "json")
	fetched, err := c.requests.GetJSONWithCacheTime(ctx, c.baseURL+"/"+path+"?"+params.Encode(), decode)
	if err == nil && c.cacheReads != nil {
		if fetched.IsZero() {
			c.cacheReads.live = true
		} else if c.cacheReads.oldest.IsZero() || fetched.Before(c.cacheReads.oldest) {
			c.cacheReads.oldest = fetched
		}
	}
	return err
}

// CacheReads 汇总一次查询中各页的来源。全部来自缓存时采用最早的抓取时间。
type CacheReads struct {
	live   bool
	oldest time.Time
}

func (r *CacheReads) FetchedAt() *time.Time {
	if r.live || r.oldest.IsZero() {
		return nil
	}
	return &r.oldest
}

// WithCacheReads 返回只在本次同步查询内记录抓取时间的客户端副本。
func (c Client) WithCacheReads(r *CacheReads) *Client {
	c.cacheReads = r
	return &c
}

func (c *Client) Lookup(ctx context.Context, entity, mbid string, inc []string) (Entity, error) {
	if !uuid.Valid(mbid) {
		return Entity{}, sources.ErrInvalidQuery
	}
	params := url.Values{}
	if len(inc) > 0 {
		params.Set("inc", strings.Join(inc, " "))
	}
	var result Entity
	err := c.get(ctx, entity+"/"+strings.ToLower(mbid), params, func(body []byte) (bool, bool) {
		var item Entity
		if json.Unmarshal(body, &item) != nil || !entityIDValid(mbid, item.ID) {
			return false, false
		}
		if entity == "release" && slices.Contains(inc, "recordings") && slices.Contains(inc, "discids") && !completeReleaseTracks(item) {
			return false, false
		}
		result = item
		return false, true
	})
	// 发行、录音、艺人沿用请求的编号，与本地登记和快照保持一致；发行组返回现用编号，
	// 调用方用它核对发行里嵌套的组。
	if err == nil && entity != "release-group" {
		result.ID = strings.ToLower(mbid)
	}
	return result, err
}

func (c *Client) Search(ctx context.Context, entity, query string, limit int) ([]Entity, error) {
	params := url.Values{"query": {query}, "limit": {strconv.Itoa(limit)}}
	return c.entities(ctx, entity, params, entity+"s", limit)
}

func (c *Client) entities(ctx context.Context, path string, params url.Values, key string, limit int) ([]Entity, error) {
	items, _, err := c.entityPage(ctx, path, params, key, limit)
	return items, err
}

func (c *Client) entityPage(ctx context.Context, path string, params url.Values, key string, limit int) ([]Entity, PageInfo, error) {
	var results []Entity
	info := PageInfo{Limit: limit, Query: params.Get("query")}
	err := c.get(ctx, path, params, func(body []byte) (bool, bool) {
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &fields) != nil {
			return false, false
		}
		var items []Entity
		if json.Unmarshal(fields[key], &items) != nil || !validEntities(items) {
			return false, false
		}
		if raw := fields["count"]; raw != nil && json.Unmarshal(raw, &info.Count) != nil {
			return false, false
		}
		if raw := fields["offset"]; raw != nil && json.Unmarshal(raw, &info.Offset) != nil {
			return false, false
		}
		info.Returned = len(items)
		if limit > 0 && len(items) > limit {
			items = items[:limit]
		}
		results = items
		if info.Count != nil && info.Offset != nil && *info.Offset == 0 && *info.Count == len(items) && len(items) == info.Returned {
			ids := make(map[string]bool, len(items))
			for _, row := range items {
				if uuid.Valid(row.ID) {
					ids[strings.ToLower(row.ID)] = true
				}
			}
			info.Complete = len(ids) == len(items)
		}
		return len(items) == 0, true
	})
	return results, info, err
}

func validEntities(items []Entity) bool {
	if items == nil {
		return false
	}
	for _, item := range items {
		if item.ID == "" {
			return false
		}
	}
	return true
}
