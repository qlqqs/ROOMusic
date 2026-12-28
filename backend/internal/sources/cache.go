package sources

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type entry struct {
	ContentType string    `json:"content_type,omitempty"`
	StoredAt    time.Time `json:"stored_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	Status      int       `json:"status"`
	Body        string    `json:"body"`
}

type cache struct {
	dir, source string
	now         func() time.Time
	logger      *slog.Logger
	mu          sync.Mutex
	failures    map[string]time.Time
	nextSweep   time.Time
}

func cacheKey(input string) string {
	key := sha256.Sum256([]byte(input))
	return hex.EncodeToString(key[:])
}

func (c *cache) path(key string) string { return filepath.Join(c.dir, key[:2], key+".json") }

func (c *cache) warning(ctx context.Context) {
	if c.logger != nil {
		c.logger.WarnContext(ctx, "外部源缓存读写失败", "event", "sources.cache.error", "module", "sources", "message", "外部源缓存读写失败", "source", c.source)
	}
}

func readEntry(path string) (entry, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return entry{}, err
	}
	var e entry
	err = json.Unmarshal(b, &e)
	return e, err
}

// readExpiry 只解码到过期时间为止。正文写在最后，一般读几百字节就够；头部读不出过期时间时才读整份文件。
func readExpiry(path string) (time.Time, error) {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, err
	}
	defer f.Close()
	if expires, ok := headExpiry(json.NewDecoder(f)); ok {
		return expires, nil
	}
	e, err := readEntry(path)
	return e.ExpiresAt, err
}

func headExpiry(d *json.Decoder) (expires time.Time, ok bool) {
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return expires, false
	}
	for d.More() {
		key, err := d.Token()
		if err != nil || key == "body" {
			return expires, false
		}
		if key == "expires_at" {
			err = d.Decode(&expires)
			return expires, err == nil
		}
		var skipped json.RawMessage
		if d.Decode(&skipped) != nil {
			return expires, false
		}
	}
	return expires, false
}

func (c *cache) lookup(ctx context.Context, key string, background, readResponse bool) (entry, bool, time.Time) {
	if c.dir == "" {
		return entry{}, false, time.Time{}
	}
	if background {
		c.mu.Lock()
		until := c.failures[key]
		c.mu.Unlock()
		if c.now().Before(until) {
			return entry{}, false, until
		}
	}
	if !readResponse {
		return entry{}, false, time.Time{}
	}
	// 写入是改名替换，不持锁读到的也是完整的旧文件或新文件。
	e, err := readEntry(c.path(key))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			c.warning(ctx)
		}
		return entry{}, false, time.Time{}
	}
	return e, (e.Status == 200 || e.Status == 404) && c.now().Before(e.ExpiresAt), time.Time{}
}

func (c *cache) fail(key string, until time.Time) {
	if c.dir == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if !now.Before(c.nextSweep) {
		for k, until := range c.failures {
			if !now.Before(until) {
				delete(c.failures, k)
			}
		}
		c.nextSweep = now.Add(10 * time.Minute)
	}
	c.failures[key] = until
}

func (c *cache) store(ctx context.Context, key string, status int, body []byte, empty, background bool) {
	c.storeContent(ctx, key, status, body, "", empty, background)
}
func (c *cache) storeContent(ctx context.Context, key string, status int, body []byte, contentType string, empty, background bool) {
	if c.dir == "" {
		return
	}
	ttl := 30 * 24 * time.Hour
	if status == 404 || empty {
		ttl = 24 * time.Hour
	}
	now := c.now()
	e := entry{ContentType: contentType, StoredAt: now, ExpiresAt: now.Add(ttl), Status: status, Body: string(body)}
	c.mu.Lock()
	defer c.mu.Unlock()
	if background {
		delete(c.failures, key)
	}
	if err := writeEntry(c.path(key), e); err != nil {
		c.warning(ctx)
	}
}

func (c *cache) remove(ctx context.Context, key string) {
	if c.dir == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.Remove(c.path(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		c.warning(ctx)
	}
}

func writeEntry(path string, e entry) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".entry-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(e)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

func (c *cache) removeExpired(path string) error {
	expires, err := readExpiry(path)
	if err != nil || c.now().Before(expires) {
		return err
	}
	// 写入也持这把锁，删之前再核对一次，免得删掉刚写入的新内容。
	c.mu.Lock()
	defer c.mu.Unlock()
	if expires, err = readExpiry(path); err != nil || c.now().Before(expires) {
		return err
	}
	return os.Remove(path)
}

func (c *cache) clean(ctx context.Context) {
	err := filepath.WalkDir(c.dir, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				c.warning(ctx)
			}
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, ".json") {
			return nil
		}
		err = c.removeExpired(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			c.warning(ctx)
		}
		return nil
	})
	if err != nil && ctx.Err() == nil {
		c.warning(ctx)
	}
}
