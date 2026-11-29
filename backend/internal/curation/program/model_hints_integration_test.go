package program

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

type judgeMusicBrainz struct{ *musicbrainz.Client }

func (c judgeMusicBrainz) SearchReleasePage(ctx context.Context, q curation.ReleaseSearch) (curation.ReleasePage, error) {
	page, err := c.Client.SearchReleasePage(ctx, musicbrainz.ReleaseSearch(q))
	return curation.ReleasePage{PageInfo: curation.PageInfo(page.PageInfo), Items: page.Items}, err
}

func TestPostgreSQLJudgeHTTPBudget(t *testing.T) {
	for _, tc := range []struct {
		name, conflict, lastRequest                string
		initial, want, wantUsed                    int
		retryCode                                  int
		selected, cached, truncated, hit, redirect bool
		afterGroupBudget                           bool
	}{
		{name: "新判断十五次上限", want: 15, wantUsed: 15, conflict: "request_limit"},
		{name: "3.4.1_程序发行组用完15次后runJudge仍有15次", afterGroupBudget: true, want: 15, wantUsed: 15, conflict: "request_limit"},
		{name: "工作者重建沿用已花五次", initial: 5, want: 10, wantUsed: 15, conflict: "request_limit"},
		{name: "已用完不出站", initial: 15, wantUsed: 15, conflict: "request_limit"},
		{name: "429 短重试不扣次数", want: 16, wantUsed: 15, retryCode: http.StatusTooManyRequests, conflict: "request_limit"},
		{name: "503 短重试不扣次数", want: 16, wantUsed: 15, retryCode: http.StatusServiceUnavailable, conflict: "request_limit"},
		{name: "跳转不扣次数", want: 16, wantUsed: 15, redirect: true, conflict: "request_limit"},
		{name: "已用完仍可读取缓存", initial: 15, wantUsed: 15, selected: true, cached: true, hit: true},
		{name: "第十五次详情核实成功", lastRequest: "detail", want: 15, wantUsed: 15, hit: true},
		{name: "第十五次搜索仍缺详情", lastRequest: "search", want: 15, wantUsed: 15, conflict: "request_limit"},
		{name: "所选候选命中后各组零出站", selected: true, want: 1, wantUsed: 1, hit: true},
		{name: "不完整列表跳到下一组", truncated: true, want: 3, wantUsed: 3, hit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			f := newPendingRefreshFixture(t)
			release, first := f.release(t, "合成短专辑", "合成艺人")
			f.exec(t, `UPDATE tracks SET scan_tags='{"comments":[{"key":"COMMENT","value":"CAT-A CAT-B CAT-C"}]}' WHERE id=$1`, first)
			f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release)
			f.refreshLayers(t, release)
			byID, err := f.writer.LoadCurationEvidence(ctx, []string{release})
			requirePendingRefreshOK(t, err)
			e := byID[release]
			state := curation.WorkState{Subject: "release", TargetID: release, Status: "unmatched", RuleVersion: StoredRuleVersion, MatchRuleVersion: MatchRuleVersion, Generation: 1}
			releaseInputs(e).record(&state)
			requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))

			const remote = "30000000-0000-4000-8000-000000000001"
			var candidates json.RawMessage
			evidence := PendingEvidence(e)
			if tc.afterGroupBudget {
				group := newGroupBudgetHTTP(t, e, 0, nil)
				previous, err := Match(ctx, e, group.client, group.client)
				requirePendingRefreshOK(t, err)
				checkGroupBudgetConclusion(t, previous, false)
				evidence["match_snapshot"] = previous.savedSnapshot()
			}
			answer := curation.JudgeAnswer{Decision: "judge"}
			catalogs := []string{"CAT-A", "CAT-B", "CAT-C"}
			if tc.selected {
				answer.SelectedID = remote
				candidates = jsonValue([]Candidate{{ExternalID: remote, Method: "tag_id"}})
				catalogs = catalogs[:2]
			}
			for _, cat := range catalogs {
				var group curation.JudgeGroup
				group.Identifier.Kind, group.Identifier.Value = "catalog_number", cat
				answer.Groups = append(answer.Groups, group)
			}
			for _, name := range []string{"线索一", "线索二"} {
				answer.Groups = append(answer.Groups, curation.JudgeGroup{Name: curation.JudgeName{Release: name}})
			}
			requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, curation.PendingItem{
				TargetID: release, Kind: "release_match", RuleVersion: StoredRuleVersion,
				InputDigest: state.InputDigest, IdentityDigest: state.IdentityDigest, Evidence: jsonValue(evidence), Candidates: candidates,
			}))
			item := f.claim(t, release, "release_match")
			answer.ItemID = item.ID
			requirePendingRefreshOK(t, f.writer.SubmitJudge(ctx, item, answer))
			f.exec(t, `UPDATE curation_work_states SET result=jsonb_set(result,'{judge,used}',to_jsonb($2::int))
                WHERE subject='release' AND target_id=$1`, release, tc.initial)
			var raw []byte
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT result->'judge' FROM curation_work_states WHERE subject='release' AND target_id=$1`, release).Scan(&raw))
			var cursor curation.JudgeCursor
			requirePendingRefreshOK(t, json.Unmarshal(raw, &cursor))

			var mu sync.Mutex
			type request struct {
				path, query string
				redirected  bool
			}
			var requests []request
			groupID, recA, recB := uuid.New(), uuid.New(), uuid.New()
			nWrong := 15
			if tc.lastRequest != "" {
				nWrong = 10
			}
			rows := make([]map[string]string, 0, nWrong+1)
			for i := range nWrong {
				id := fmt.Sprintf("10000000-0000-4000-8000-%012d", i+1)
				rows = append(rows, map[string]string{"id": id, "title": "不同的发行"})
			}
			if tc.lastRequest == "detail" {
				rows = append(rows, map[string]string{"id": remote, "title": "合成短专辑"})
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query := r.URL.Query().Get("query")
				mu.Lock()
				requests = append(requests, request{r.URL.Path, query, r.URL.Query().Get("redirected") == "1"})
				n := len(requests)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				switch {
				case tc.retryCode != 0 && n == 1:
					w.Header().Set("Retry-After", "0")
					http.Error(w, "合成短重试", tc.retryCode)
				case tc.redirect && n == 1:
					q := r.URL.Query()
					q.Set("redirected", "1")
					http.Redirect(w, r, r.URL.Path+"?"+q.Encode(), http.StatusFound)
				case r.URL.Path == "/release/"+remote:
					fmt.Fprintf(w, `{"id":%q,"title":"合成短专辑","artist-credit":[{"name":"合成艺人"}],"release-group":{"id":%q},
						"media":[{"position":1,"track-count":2,"tracks":[
						{"position":1,"title":"曲1","length":100000,"recording":{"id":%q}},
						{"position":2,"title":"曲2","length":100000,"recording":{"id":%q}}]}]}`, remote, groupID, recA, recB)
				case strings.HasPrefix(r.URL.Path, "/release/"):
					http.NotFound(w, r)
				case r.URL.Path != "/release":
					t.Errorf("非预期 HTTP 路径 %s", r.URL.Path)
					http.NotFound(w, r)
				case tc.truncated && strings.Contains(query, `CAT\-A`):
					_, _ = w.Write([]byte(`{"count":50,"offset":0,"releases":[]}`))
				case tc.truncated && strings.Contains(query, `CAT\-B`):
					fmt.Fprintf(w, `{"count":1,"offset":0,"releases":[{"id":%q,"label-info":[{"catalog-number":"CAT-B"}]}]}`, remote)
				case tc.lastRequest == "search" && strings.Contains(query, "线索二"):
					fmt.Fprintf(w, `{"count":1,"offset":0,"releases":[{"id":%q,"title":"合成短专辑"}]}`, remote)
				case strings.Contains(query, "线索一"):
					if err := json.NewEncoder(w).Encode(map[string]any{"count": len(rows), "offset": 0, "releases": rows}); err != nil {
						t.Error(err)
					}
				default:
					_, _ = w.Write([]byte(`{"count":0,"offset":0,"releases":[]}`))
				}
			}))
			defer server.Close()
			mockHost := sources.NewMockHost(server.URL)
			client := musicbrainz.New(sources.Options{
				BaseURL: server.URL, DataDirectory: t.TempDir(), Limiter: sources.NewLimiter(0, nil, nil),
				MockHost: mockHost, MaxRedirects: 1,
				AllowRedirect: func(target *url.URL) bool { return mockHost.Matches(target) },
				NewClient:     func(egress.Options) (*http.Client, error) { return server.Client(), nil },
			})
			gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: judgeMusicBrainz{client}})
			_, err = f.writer.SetSettings(ctx, f.adminID, true)
			requirePendingRefreshOK(t, err)
			_, err = gate.SetEnabled(ctx, "musicbrainz", f.adminID, true)
			requirePendingRefreshOK(t, err)
			if tc.cached {
				finder, _ := gate.ReleaseFinder("musicbrainz")
				_, err = finder.ReleaseByID(ctx, remote)
				requirePendingRefreshOK(t, err)
				mu.Lock()
				if len(requests) != 1 {
					t.Errorf("预热缓存应发起一次查询，实际 %v", requests)
				}
				requests = nil
				mu.Unlock()
			}

			w := NewWorker(f.db, f.writer, gate, nil, nil, Options{})
			got, err := w.runJudge(ctx, e, &cursor)
			requirePendingRefreshOK(t, err)
			if tc.hit {
				wantSoftAlbumMatch(t, got, "release", remote)
				if !got.FoundViaHint || !slices.Equal(got.Pairs, []TrackPair{{e.Tracks[0].ID, recA}, {e.Tracks[1].ID, recB}}) {
					t.Fatalf("应记录线索来源并核实两首录音：%+v", got)
				}
			} else if got.Status == "matched" || !slices.Equal(got.Conflicts, []string{tc.conflict}) {
				t.Fatalf("结论 %s/%v，期望未匹配且原因为 %s", got.Status, got.Conflicts, tc.conflict)
			}

			mu.Lock()
			calls := slices.Clone(requests)
			mu.Unlock()
			if len(calls) != tc.want {
				t.Fatalf("实际 HTTP %d 次，期望 %d：%v", len(calls), tc.want, calls)
			}
			switch {
			case tc.retryCode != 0 && calls[0] != calls[1]:
				t.Errorf("短重试应重发首个请求：%v", calls[:2])
			case tc.redirect && (calls[0].query != calls[1].query || !calls[1].redirected):
				t.Errorf("跳转应继续同一次线索请求：%v", calls[:2])
			case tc.truncated && (!strings.Contains(calls[0].query, `CAT\-A`) || !strings.Contains(calls[1].query, `CAT\-B`) || calls[2].path != "/release/"+remote):
				t.Errorf("首组截断后应查下一组和详情：%v", calls)
			case tc.lastRequest == "search" &&
				(calls[len(calls)-1].path != "/release" || !strings.Contains(calls[len(calls)-1].query, "线索二")):
				t.Errorf("最后一个预算应花在末组线索的搜索：%v", calls)
			case tc.hit && !tc.cached && calls[len(calls)-1].path != "/release/"+remote:
				t.Errorf("最后一个请求应核实发行详情：%v", calls)
			}
			var saved int
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT (result->'judge'->>'used')::int FROM curation_work_states WHERE subject='release' AND target_id=$1`, release).Scan(&saved))
			if saved != tc.wantUsed || cursor.Used != tc.wantUsed {
				t.Fatalf("已用出站次数落库=%d、游标=%d，期望 %d", saved, cursor.Used, tc.wantUsed)
			}
		})
	}
}
