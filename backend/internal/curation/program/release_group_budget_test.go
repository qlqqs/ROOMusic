package program

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

type judgeMusicBrainz struct{ *musicbrainz.Client }

func (c judgeMusicBrainz) SearchReleasePage(ctx context.Context, q curation.ReleaseSearch) (curation.ReleasePage, error) {
	page, err := c.Client.SearchReleasePage(ctx, musicbrainz.ReleaseSearch(q))
	return curation.ReleasePage{PageInfo: curation.PageInfo(page.PageInfo), Items: page.Items}, err
}

type groupBudgetMusicBrainz struct{ judgeMusicBrainz }

func (c groupBudgetMusicBrainz) ReleaseGroupDetails(ctx context.Context, id string) (curation.ReleaseGroupDetails, error) {
	return c.ReleaseGroupForMatch(ctx, id)
}

const budgetGroupID = "20000000-0000-4000-8000-000000000001"

func budgetEditionID(n int) string {
	return fmt.Sprintf("30000000-0000-4000-8000-%012d", n)
}

type groupBudgetHTTP struct {
	mu          sync.Mutex
	requests    []string
	detailCalls []int
	client      groupBudgetMusicBrainz
}

func newGroupBudgetHTTP(t *testing.T, e catalog.CurationEvidence, passing int, fault func(http.ResponseWriter, *http.Request, int) bool) *groupBudgetHTTP {
	t.Helper()
	h := &groupBudgetHTTP{}
	credit := []map[string]string{{"name": e.Artist}}
	var editions []map[string]any
	for i := 1; i <= 20; i++ {
		editions = append(editions, map[string]any{"id": budgetEditionID(i), "title": e.Title, "artist-credit": credit,
			"media": []map[string]int{{"position": 1, "track-count": len(e.Tracks)}}, "label-info": []any{}})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		path := r.URL.Path
		detail := 0
		if id, ok := strings.CutPrefix(path, "/release/"); ok {
			_, _ = fmt.Sscanf(id, "30000000-0000-4000-8000-%d", &detail)
		}
		h.mu.Lock()
		h.requests = append(h.requests, r.URL.RequestURI())
		if detail != 0 {
			h.detailCalls = append(h.detailCalls, detail)
		}
		h.mu.Unlock()
		if fault != nil && fault(w, r, detail) {
			return
		}

		w.Header().Set("Content-Type", "application/json")
		var body any
		switch {
		case strings.HasPrefix(path, "/isrc/"):
			http.NotFound(w, r)
			return
		case path == "/release" && q.Get("release-group") == budgetGroupID:
			if q.Get("offset") != "0" || q.Get("limit") != "100" || q.Get("inc") != "media labels" {
				t.Errorf("识别用版本清单未携带曲数和厂牌请求：%s", r.URL)
			}
			body = map[string]any{"release-count": len(editions), "release-offset": 0, "releases": editions}
		case path == "/release":
			offset, _ := strconv.Atoi(q.Get("offset"))
			total := 301
			rows := make([]map[string]any, min(100, total-offset))
			for i := range rows {
				rows[i] = map[string]any{"id": budgetEditionID(1000 + offset + i)}
			}
			body = map[string]any{"count": total, "offset": offset, "releases": rows}
		case path == "/release-group":
			body = map[string]any{"count": 1, "offset": 0, "release-groups": []map[string]any{{
				"id": budgetGroupID, "title": e.Title, "artist-credit": credit,
			}}}
		case path == "/release-group/"+budgetGroupID:
			// 关联列表不含曲数，真实客户端会使用包含介质与厂牌的浏览接口。
			body = map[string]any{"id": budgetGroupID, "title": e.Title, "releases": []map[string]string{{"id": budgetEditionID(1)}}}
		case detail >= 1 && detail <= len(editions):
			var tracks []map[string]any
			for i, track := range e.Tracks {
				length := int64(track.DurationSeconds * 1000)
				if detail != passing {
					length += 200000
				}
				tracks = append(tracks, map[string]any{"position": i + 1, "title": track.Title, "length": length,
					"recording": map[string]string{"id": fmt.Sprintf("40000000-0000-4000-8000-%012d", i+1)}})
			}
			body = map[string]any{"id": budgetEditionID(detail), "title": e.Title, "artist-credit": credit,
				"release-group": map[string]string{"id": budgetGroupID, "title": e.Title},
				"media":         []map[string]any{{"position": 1, "format": "CD", "track-count": len(tracks), "tracks": tracks}}}
		default:
			t.Errorf("非预期的合成 HTTP 请求 %s", r.URL)
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(body); err != nil && r.Context().Err() == nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	host := sources.NewMockHost(server.URL)
	h.client = groupBudgetMusicBrainz{judgeMusicBrainz{musicbrainz.New(sources.Options{
		BaseURL: server.URL, DataDirectory: t.TempDir(), Limiter: sources.NewLimiter(0, nil, nil),
		MockHost: host, MaxRedirects: 1, AllowRedirect: host.Matches,
		NewClient: func(egress.Options) (*http.Client, error) { return server.Client(), nil },
		After: func(time.Duration) <-chan time.Time {
			ready := make(chan time.Time, 1)
			ready <- time.Time{}
			return ready
		},
	})}}
	return h
}

func (h *groupBudgetHTTP) calls() ([]string, []int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.requests), slices.Clone(h.detailCalls)
}

func checkGroupBudgetConclusion(t *testing.T, got MatchResult, wantGroup bool) {
	t.Helper()
	if got.Snapshot.GroupRequestsUsed != 15 {
		t.Fatalf("设计 3.4.1：发行组首发计数 = %d，期望 15", got.Snapshot.GroupRequestsUsed)
	}
	if wantGroup {
		wantMatch(t, got, "matched")
		if got.Level != "release_group" || got.GroupID != budgetGroupID || !got.MultipleEditions ||
			got.Release != nil || got.Snapshot.CandidateSetComplete || got.Method != "search" || got.FoundViaHint {
			t.Fatalf("额度用完前只有一版通过，应认组且版本存疑，得到 %+v", got)
		}
	} else {
		wantMatch(t, got, "uncertain", "request_limit")
	}
}

func TestAlbumGroupBudget341FirstFifteen(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		priorISRC, passing, retry  int
		cache, redirect, wantGroup bool
	}{
		{name: "前12次ISRC不计_第15次通过后第16次不出站", priorISRC: 12, passing: 12, wantGroup: true},
		{name: "第16次才可能通过_记录request_limit", passing: 13},
		{name: "已缓存详情不消耗额度", cache: true, passing: 13, wantGroup: true},
		{name: "429短重试不计", retry: http.StatusTooManyRequests, passing: 12, wantGroup: true},
		{name: "503短重试不计", retry: http.StatusServiceUnavailable, passing: 12, wantGroup: true},
		{name: "HTTP跳转不计", redirect: true, passing: 12, wantGroup: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := b3Album(4)
			var isrcs []string
			for i := range tc.priorISRC {
				id := fmt.Sprintf("USABC23%05d", i+1)
				e.Tracks[i/3].Identifiers["isrc"] = append(e.Tracks[i/3].Identifiers["isrc"], id)
				isrcs = append(isrcs, "/isrc/"+id)
			}
			var faulted atomic.Bool
			h := newGroupBudgetHTTP(t, e, tc.passing, func(w http.ResponseWriter, r *http.Request, detail int) bool {
				if detail != 1 || (tc.retry == 0 && !tc.redirect) || faulted.Swap(true) {
					return false
				}
				if tc.redirect {
					q := r.URL.Query()
					q.Set("redirected", "1")
					http.Redirect(w, r, r.URL.Path+"?"+q.Encode(), http.StatusFound)
				} else {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(tc.retry)
				}
				return true
			})
			if tc.cache {
				if _, err := h.client.ReleaseByID(t.Context(), budgetEditionID(1)); err != nil {
					t.Fatal(err)
				}
			}
			// 用来源的非分页录音接口逐个查询 ISRC，确保这些首发确实经过 HTTP。
			rf := struct{ sources.RecordingFinder }{h.client}
			got, err := Match(t.Context(), e, h.client, rf)
			if err != nil {
				t.Fatal(err)
			}
			checkGroupBudgetConclusion(t, got, tc.wantGroup)
			calls, details := h.calls()
			var prior []string
			for _, call := range calls {
				if strings.HasPrefix(call, "/isrc/") {
					path, _, _ := strings.Cut(call, "?")
					prior = append(prior, path)
				}
			}
			last, extra := 12, 0
			if tc.cache {
				last = 13
				extra++
			}
			wantDetails := []int{1}
			if tc.retry != 0 || tc.redirect {
				wantDetails = append(wantDetails, 1)
				extra++
			}
			for i := 2; i <= last; i++ {
				wantDetails = append(wantDetails, i)
			}
			if !slices.Equal(prior, isrcs) || !slices.Equal(details, wantDetails) || len(calls) != tc.priorISRC+3+15+extra {
				t.Fatalf("出站请求 %d，ISRC = %v，详情 = %v，期望 %v；请求列表 %v", len(calls), prior, details, wantDetails, calls)
			}
			if tc.redirect && !slices.ContainsFunc(calls, func(call string) bool { return strings.Contains(call, "redirected=1") }) {
				t.Fatalf("缺少同一首发中的跳转请求：%v", calls)
			}
		})
	}
}

func TestAlbumGroupBudget341ResumesCursor(t *testing.T) {
	e, _ := b3Album(4)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var interrupted atomic.Bool
	h := newGroupBudgetHTTP(t, e, 12, func(w http.ResponseWriter, r *http.Request, detail int) bool {
		if detail != 6 || interrupted.Swap(true) {
			return false
		}
		cancel()
		return true
	})
	cursor := &matchRetry{Files: "synthetic-file-digest"}
	if _, err := matchWithOptions(ctx, e, h.client, h.client, nil, MatchOptions{retry: cursor}); !errors.Is(err, context.Canceled) {
		t.Fatalf("中断应返回 context.Canceled，得到 %v", err)
	}
	raw, err := json.Marshal(cursor)
	if err != nil {
		t.Fatal(err)
	}
	if cursor.Step != "name" || cursor.RequestsUsed != 9 || !strings.Contains(string(raw), `"requests_used":9`) {
		t.Fatalf("组搜索、组清单及前六版首发共用九次，游标 = %s", raw)
	}

	var restored matchRetry
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	restored.resume = restored.Step
	got, err := matchWithOptions(t.Context(), e, h.client, h.client, nil, MatchOptions{retry: &restored})
	if err != nil {
		t.Fatal(err)
	}
	checkGroupBudgetConclusion(t, got, false)
	_, details := h.calls()
	if restored.RequestsUsed != 15 || !slices.Equal(details, []int{1, 2, 3, 4, 5, 6, 6, 7, 8, 9, 10, 11}) {
		t.Fatalf("恢复应用剩余六次并复用缓存，游标 %d，详情序列 %v", restored.RequestsUsed, details)
	}
}
