package program

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

const (
	mergedOld       = "10000000-0000-4000-8000-000000000001"
	mergedRelease   = "10000000-0000-4000-8000-000000000002"
	mergedGroup     = "10000000-0000-4000-8000-000000000003"
	mergedArtist    = "10000000-0000-4000-8000-000000000004"
	mergedRecording = "10000000-0000-4000-8000-000000000005"
)

// 识别用到的查询全部经过真实客户端，跳转、缓存和正文校验都与线上相同。
type pagedMusicBrainz struct{ groupBudgetMusicBrainz }

func (c pagedMusicBrainz) SearchReleasePage(ctx context.Context, q curation.ReleaseSearch) (curation.ReleasePage, error) {
	page, err := c.Client.SearchReleasePage(ctx, musicbrainz.ReleaseSearch(q))
	counts := make(map[string]curation.ReleaseCounts, len(page.Counts))
	for id, n := range page.Counts {
		counts[id] = curation.ReleaseCounts(n)
	}
	return curation.ReleasePage{PageInfo: page.PageInfo, Items: page.Items, Counts: counts}, err
}

func (c pagedMusicBrainz) SearchRecordingPage(ctx context.Context, q curation.RecordingSearch) (curation.RecordingPage, error) {
	page, err := c.Client.SearchRecordingPage(ctx, musicbrainz.RecordingSearch(q))
	return curation.RecordingPage{PageInfo: page.PageInfo, Items: page.Items, ReleaseCounts: page.ReleaseCounts}, err
}

func (c pagedMusicBrainz) SearchArtistPage(ctx context.Context, name string) (curation.ArtistPage, error) {
	page, err := c.Client.SearchArtistPage(ctx, name)
	return curation.ArtistPage{PageInfo: page.PageInfo, Items: page.Items}, err
}

// mergedServer 按路径给出正文；编号等于 mergedOld 的实体一律跳转到现用编号。
type mergedServer struct {
	mu      sync.Mutex
	calls   []string
	respond func(path, query string, offset int) any
	target  string
	close   func()
	client  pagedMusicBrainz
}

func newMergedServer(t *testing.T, target string, respond func(path, query string, offset int) any) *mergedServer {
	t.Helper()
	s := &mergedServer{respond: respond, target: target}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/ws/2/")
		s.mu.Lock()
		s.calls = append(s.calls, path)
		s.mu.Unlock()
		if kind, ok := strings.CutSuffix(path, "/"+mergedOld); ok {
			http.Redirect(w, r, "/ws/2/"+kind+"/"+s.target+"?"+r.URL.RawQuery, http.StatusMovedPermanently)
			return
		}
		q := r.URL.Query()
		offset, _ := strconv.Atoi(q.Get("offset"))
		if group := q.Get("release-group"); group != "" {
			path += "?release-group=" + group
		}
		body := s.respond(path, q.Get("query"), offset)
		if body == nil {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"Not Found"}`)
			return
		}
		if err := json.NewEncoder(w).Encode(body); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	s.close = server.Close
	s.client = pagedMusicBrainz{groupBudgetMusicBrainz{judgeMusicBrainz{musicbrainz.New(sources.Options{
		BaseURL: server.URL + "/ws/2", DataDirectory: t.TempDir(), Limiter: sources.NewLimiter(0, nil, nil),
		NewClient: func(egress.Options) (*http.Client, error) { return server.Client(), nil },
	})}}}
	return s
}

func (s *mergedServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

// matchTwice 联网识别一次，再关掉服务用保存的页识别一次，两次结论必须相同。
func (s *mergedServer) matchTwice(t *testing.T, e catalog.CurationEvidence) MatchResult {
	t.Helper()
	run := func() MatchResult {
		got, err := matchWithOptions(t.Context(), e, s.client, s.client, nil, MatchOptions{Artists: s.client})
		if err != nil {
			t.Fatalf("识别出错：%v，请求 %v", err, s.requests())
		}
		return got
	}
	online := run()
	s.close()
	offline := run()
	if offline.Status != online.Status || offline.Level != online.Level || offline.GroupID != online.GroupID ||
		!slices.Equal(offline.Conflicts, online.Conflicts) || !slices.Equal(offline.AcceptedDifferences, online.AcceptedDifferences) ||
		!reflect.DeepEqual(offline.Release, online.Release) || !reflect.DeepEqual(offline.Pairs, online.Pairs) {
		t.Fatalf("离线结论 %+v，联网 %+v", offline, online)
	}
	return online
}

func mergedCredit(name string) []any {
	return []any{map[string]any{"name": name, "artist": map[string]any{"id": mergedArtist, "name": name}}}
}

func mergedRecordingID(n int) string { return fmt.Sprintf("20000000-0000-4000-8000-%012d", n) }

func mergedReleaseBody(id string, e catalog.CurationEvidence) map[string]any {
	var tracks []any
	for i, t := range e.Tracks {
		length := t.DurationSeconds * 1000
		tracks = append(tracks, map[string]any{"position": i + 1, "id": fmt.Sprintf("30000000-0000-4000-8000-%012d", i+1), "title": t.Title, "length": length,
			"recording": map[string]any{"id": mergedRecordingID(i + 1), "title": t.Title, "length": length, "isrcs": []any{}}})
	}
	return map[string]any{"id": id, "title": e.Title, "status": "Official", "date": "2001", "artist-credit": mergedCredit(e.Artist),
		"release-group": map[string]any{"id": mergedGroup, "title": e.Title, "primary-type": "Album"}, "label-info": []any{},
		"media": []any{map[string]any{"position": 1, "format": "CD", "track-count": len(tracks), "discs": []any{}, "tracks": tracks}}}
}

// 标签里的编号在 MusicBrainz 已经合并：请求旧编号会跳转，正文是新编号，照样认到。
func TestMergedIdentifiersStillMatch(t *testing.T) {
	for _, count := range []int{2, 8} {
		for _, tc := range []struct {
			tag, difference string
		}{
			{"mb_release", ""}, {"mb_release_group", "group_tag_mismatch"},
			{"mb_recording", "recording_tag_mismatch"}, {"mb_album_artist", "artist_tag_mismatch"},
		} {
			t.Run(fmt.Sprintf("%s/%d首", tc.tag, count), func(t *testing.T) {
				e, _ := b3Album(count)
				want := mergedRelease
				if tc.tag == "mb_release" {
					want = mergedOld
				}
				for i := range e.Tracks {
					e.Tracks[i].Identifiers["mb_release"] = []string{want}
				}
				e.Tracks[0].Identifiers[tc.tag] = []string{mergedOld}
				s := newMergedServer(t, mergedRelease, func(path, _ string, _ int) any {
					if path == "release/"+mergedRelease {
						return mergedReleaseBody(mergedRelease, e)
					}
					return nil
				})
				got := s.matchTwice(t, e)
				var differences []string
				if tc.difference != "" {
					differences = []string{tc.difference}
				}
				wantSoftAlbumMatch(t, got, "release", want, differences...)
				if got.Method != "tag_id" || len(got.Pairs) != count {
					t.Fatalf("应按编号直接认到全部曲目：方法 %s，对应 %d 首", got.Method, len(got.Pairs))
				}
			})
		}
	}
	t.Run("散曲的录音编号", func(t *testing.T) {
		e, _ := b3Album(1)
		e.CandidateKind = "loose_unknown"
		e.Tracks[0].Identifiers["mb_recording"] = []string{mergedOld}
		s := newMergedServer(t, mergedRecording, func(path, _ string, _ int) any {
			if path == "recording/"+mergedRecording {
				return map[string]any{"id": mergedRecording, "title": e.Tracks[0].Title, "length": e.Tracks[0].DurationSeconds * 1000,
					"artist-credit": mergedCredit(e.Tracks[0].Artist), "isrcs": []any{}, "releases": []any{}}
			}
			return nil
		})
		got := s.matchTwice(t, e)
		wantMatch(t, got, "matched")
		if len(got.Pairs) != 1 || got.Pairs[0].RecordingID != mergedOld {
			t.Fatalf("录音沿用请求的编号：%+v", got.Pairs)
		}
	})
}

// 发行组搜索索引还留着旧编号、版本又上百：组详情跳转后按现用编号认组。本地年份没有对应版本时也走这条路。
func TestMergedGroupAfterNarrowedToNothing(t *testing.T) {
	for _, groupID := range []string{mergedGroup, mergedOld} {
		t.Run(groupID, func(t *testing.T) {
			e, _ := b3Album(8)
			e.Year = 1979
			var editions []any
			for i := range 130 {
				editions = append(editions, mergedReleaseBody(fmt.Sprintf("40000000-0000-4000-8000-%012d", i+1), e))
			}
			group := map[string]any{"id": mergedGroup, "title": e.Title, "primary-type": "Album", "artist-credit": mergedCredit(e.Artist),
				"releases": editions[:25]}
			page := func(offset int) []any { return editions[min(offset, len(editions)):min(offset+100, len(editions))] }
			s := newMergedServer(t, mergedGroup, func(path, query string, offset int) any {
				switch {
				case path == "release" && strings.Contains(query, "date:1979"):
					return map[string]any{"count": 0, "offset": offset, "releases": []any{}}
				case path == "release":
					return map[string]any{"count": len(editions), "offset": offset, "releases": page(offset)}
				case path == "release-group":
					return map[string]any{"count": 1, "offset": 0, "release-groups": []any{map[string]any{"id": groupID, "title": e.Title,
						"primary-type": "Album", "artist-credit": mergedCredit(e.Artist)}}}
				case path == "release-group/"+mergedGroup:
					return group
				case strings.HasPrefix(path, "release?release-group="):
					return map[string]any{"release-count": len(editions), "release-offset": offset, "releases": page(offset)}
				case strings.HasPrefix(path, "release/"):
					for _, row := range editions {
						if body := row.(map[string]any); "release/"+body["id"].(string) == path {
							return body
						}
					}
				case path == "artist/"+mergedArtist:
					return map[string]any{"id": mergedArtist, "name": e.Artist, "aliases": []any{}}
				}
				return nil
			})
			got := s.matchTwice(t, e)
			wantMatch(t, got, "matched")
			if got.Level != "release_group" || got.GroupID != mergedGroup {
				t.Fatalf("应按现用编号认到发行组，得到 %s/%s", got.Level, got.GroupID)
			}
		})
	}
}
