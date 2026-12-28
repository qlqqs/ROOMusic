package sources

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

var cacheTestNow = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func newTestCache(t *testing.T) (*cache, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	return &cache{dir: t.TempDir(), source: "synthetic", now: func() time.Time { return cacheTestNow },
		logger: slog.New(slog.NewTextHandler(&logs, nil)), failures: map[string]time.Time{}}, &logs
}

func (c *cache) putRaw(t *testing.T, name, content string) string {
	t.Helper()
	key := cacheKey(name)
	path := c.path(key)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return key
}

func (c *cache) exists(t *testing.T, key string) bool {
	t.Helper()
	_, err := os.Stat(c.path(key))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// 写入的文件只读头部就能得到过期时间：正文开始之后的读取器一读就报错，也不影响结果。
func TestCacheExpiryReadsHeadOnly(t *testing.T) {
	c, _ := newTestCache(t)
	want := cacheTestNow.Add(30 * 24 * time.Hour)
	key := cacheKey("大文件")
	c.storeContent(t.Context(), key, 200, bytes.Repeat([]byte("正文"), 1<<20), "application/json", false, false)
	content, err := os.ReadFile(c.path(key))
	if err != nil {
		t.Fatal(err)
	}
	body := bytes.Index(content, []byte(`"body"`))
	if body < 0 {
		t.Fatalf("缓存文件缺少正文字段：%s", content[:200])
	}
	broken := errors.New("读到了正文")
	reader := io.MultiReader(bytes.NewReader(content[:body]), iotest.ErrReader(broken))
	if got, ok := headExpiry(json.NewDecoder(reader)); !ok || !got.Equal(want) {
		t.Fatalf("只有头部时过期时间 %v、%t，期望 %v", got, ok, want)
	}

	// 解码器按块读取，整份几 MB 的文件只读到头部所在的块。
	counted := &countingReader{r: bytes.NewReader(content)}
	if got, ok := headExpiry(json.NewDecoder(counted)); !ok || !got.Equal(want) || counted.n > 8<<10 {
		t.Fatalf("过期时间 %v、%t，读了 %d 字节（全文 %d），期望不超过 8 KB", got, ok, counted.n, len(content))
	}
}

type countingReader struct {
	r io.Reader
	n int
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.n += n
	return n, err
}

func TestCacheClean(t *testing.T) {
	past, future := cacheTestNow.Add(-time.Second).Format(time.RFC3339), cacheTestNow.Add(time.Second).Format(time.RFC3339)
	now := cacheTestNow.Format(time.RFC3339)
	head := func(expires string) string {
		return `{"content_type":"application/json","stored_at":"2026-02-01T00:00:00Z","expires_at":"` + expires + `","status":200,"body":`
	}
	long := strings.Repeat("正文", 4096)
	for _, tc := range []struct {
		name, content string
		kept, warned  bool
	}{
		{"已过期", head(past) + `"` + long + `"}`, false, false},
		{"正好到期", head(now) + `"{}"}`, false, false},
		{"未过期", head(future) + `"` + long + `"}`, true, false},
		{"没有类型的旧文件", `{"stored_at":"2026-02-01T00:00:00Z","expires_at":"` + past + `","status":404,"body":""}`, false, false},
		// 过期时间写在正文后面时头部读不到，整份读。
		{"过期时间在正文后且已过期", `{"status":200,"body":"` + long + `","expires_at":"` + past + `"}`, false, false},
		{"过期时间在正文后且未过期", `{"status":200,"body":"` + long + `","expires_at":"` + future + `"}`, true, false},
		{"缺过期时间", `{"stored_at":"2026-02-01T00:00:00Z","status":200,"body":"` + long + `"}`, false, false},
		// 正文损坏、头部完整的按过期时间处理。
		{"正文截断且已过期", head(past) + `"` + long, false, false},
		{"正文截断且未过期", head(future) + `"` + long, true, false},
		// 头部读不出时判断不了，留着并记日志。
		{"不是 JSON", "损坏的文件", true, true},
		{"过期时间写坏", head("不是时间") + `"{}"}`, true, true},
		{"空文件", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, logs := newTestCache(t)
			key := c.putRaw(t, tc.name, tc.content)
			c.clean(t.Context())
			if c.exists(t, key) != tc.kept || strings.Contains(logs.String(), "sources.cache.error") != tc.warned {
				t.Fatalf("清理后保留=%t、日志 %q，期望保留=%t、记日志=%t", c.exists(t, key), logs, tc.kept, tc.warned)
			}
		})
	}

	t.Run("只看缓存文件", func(t *testing.T) {
		c, logs := newTestCache(t)
		other := filepath.Join(c.dir, ".entry-半成品")
		if err := os.WriteFile(other, []byte(head(past)+`""}`), 0o600); err != nil {
			t.Fatal(err)
		}
		c.clean(t.Context())
		if _, err := os.Stat(other); err != nil || logs.Len() != 0 {
			t.Fatalf("清理动了别的文件：%v，日志 %q", err, logs)
		}
	})
}

// 第一次判断不持锁，判断过期后才加锁复核。两次之间换上的新文件不能删。
func TestCacheCleanKeepsFileWrittenAfterFirstCheck(t *testing.T) {
	for _, replace := range []bool{true, false} {
		c, _ := newTestCache(t)
		key := cacheKey("刚过期的文件")
		c.storeContent(t.Context(), key, 200, []byte("旧内容"), "", false, false)
		later := cacheTestNow.Add(31 * 24 * time.Hour)
		checks := 0
		c.now = func() time.Time {
			checks++
			locked := !c.mu.TryLock()
			if !locked {
				c.mu.Unlock()
			}
			if locked != (checks == 2) {
				t.Errorf("第 %d 次判断持锁=%t，期望先不持锁判断，再持锁复核", checks, locked)
			}
			if checks == 1 && replace {
				if err := writeEntry(c.path(key), entry{StoredAt: later, ExpiresAt: later.Add(time.Hour), Status: 200, Body: "新内容"}); err != nil {
					t.Fatal(err)
				}
			}
			return later
		}
		c.clean(t.Context())
		if checks != 2 || c.exists(t, key) != replace {
			t.Fatalf("换上新文件=%t：判断 %d 次，文件还在=%t", replace, checks, c.exists(t, key))
		}
	}
}

// 清理或写入占着锁时，查询照常读文件；后台查询只在查失败表时等锁，读文件时已经放开。
func TestCacheLookupReadsWithoutLock(t *testing.T) {
	c, _ := newTestCache(t)
	key := cacheKey("查询")
	c.storeContent(t.Context(), key, 200, []byte("内容"), "", false, false)
	type result struct {
		body string
		hit  bool
	}
	lookup := func(background bool) chan result {
		done := make(chan result, 1)
		go func() {
			e, hit, _ := c.lookup(t.Context(), key, background, true)
			done <- result{e.Body, hit}
		}()
		return done
	}
	c.mu.Lock()
	select {
	case got := <-lookup(false):
		if got != (result{"内容", true}) {
			t.Errorf("持锁期间读到 %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("锁被占用时查询没有返回")
	}
	c.mu.Unlock()

	calls := 0
	c.now = func() time.Time {
		// 每次取时间都在锁外：比对失败期限一次，比对文件过期时间一次。
		if calls++; !c.mu.TryLock() {
			t.Error("后台查询读文件时仍占着锁")
		} else {
			c.mu.Unlock()
		}
		return cacheTestNow
	}
	if got := <-lookup(true); got != (result{"内容", true}) || calls != 2 {
		t.Errorf("后台查询读到 %+v，取时间 %d 次", got, calls)
	}
	c.failures[key] = cacheTestNow.Add(time.Minute)
	if _, hit, until := c.lookup(t.Context(), key, true, true); hit || !until.Equal(cacheTestNow.Add(time.Minute)) {
		t.Errorf("失败期限内的后台查询命中=%t、期限 %v", hit, until)
	}
}
