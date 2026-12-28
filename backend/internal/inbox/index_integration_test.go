package inbox

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

// 远长于任何用例，读取期间不会重建。
const never = time.Hour

func list(t *testing.T, r *Reader, view, category string, page, size int) Page {
	t.Helper()
	result, err := r.List(t.Context(), view, category, page, size)
	must(t, err)
	return result
}

// patient 让 r 等到重建完成再返回，结果不取决于机器快慢。在首次读取之后调用。
func patient(r *Reader) *Reader {
	r.cache.Wait = time.Minute
	return r
}

// awaitClaims 等 r 的待认领集合成为 want（键，按集合的次序）。集合重建时请求最多等 1 秒，机器很慢时要多取几次。
func awaitClaims(t *testing.T, r *Reader, want []string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		set, err := r.governance.ClaimSet(t.Context())
		must(t, err)
		got := make([]string, len(set))
		for i := range set {
			id, _ := set.Entry(i)
			got[i] = claimPrefix + id
		}
		if slices.Equal(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("待认领集合 %v，期望 %v", got, want)
		}
	}
}

func keys(page Page) []string {
	result := make([]string, len(page.Items))
	for i, item := range page.Items {
		result[i] = item.Key
	}
	return result
}

func without(items []string, gone ...string) []string {
	return slices.DeleteFunc(slices.Clone(items), func(key string) bool { return slices.Contains(gone, key) })
}

func requireKeys(t *testing.T, step string, page Page, want []string) {
	t.Helper()
	if got := keys(page); !slices.Equal(got, want) {
		t.Errorf("%s：项 %v，期望 %v", step, got, want)
	}
}

func encoded(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	must(t, err)
	return string(raw)
}

// difference 摘出两段 JSON 从第一处不同开始的部分。
func difference(got, want string) string {
	i := 0
	for i < min(len(got), len(want)) && got[i] == want[i] {
		i++
	}
	cut := func(s string) string { return s[max(0, i-80):min(len(s), i+160)] }
	return "\n…" + cut(got) + "…\n期望\n…" + cut(want) + "…"
}

// requireSamePages 逐页核对 r 与现算的结果相同，直到最后一页之后的空页。
func requireSamePages(t *testing.T, r, current *Reader, view, category string, size int) {
	t.Helper()
	for page := 1; ; page++ {
		got, want := list(t, r, view, category, page, size), list(t, current, view, category, page, size)
		if got, want := encoded(t, got), encoded(t, want); got != want {
			t.Errorf("%s/%s 每页 %d 的第 %d 页：%s", view, category, size, page, difference(got, want))
		}
		if len(want.Items) == 0 {
			return
		}
	}
}

func TestPostgreSQLInboxCachedPagesMatchCurrentQueries(t *testing.T) {
	f := newFixture(t)
	f.seedAll()
	r, executed := f.reader(never, never)
	current, currentExecuted := f.reader(never, never)
	current.limit = 0

	// 括号别名、两种人工覆盖与名字绑定都在样本里起作用。
	pairs := encoded(t, list(t, r, "open", "artist", 1, 50))
	if !strings.Contains(pairs, `"bracket_alias"`) || !strings.Contains(pairs, artistKey(f.artist("甲02"), f.artist("甲03"))) {
		t.Errorf("艺人候选里没有括号别名或绑定后的艺人对")
	}
	for _, n := range []string{"00", "01", "02"} {
		if key := artistKey(f.artist("甲"+n), f.artist("乙"+n)); strings.Contains(pairs, key) {
			t.Errorf("第 %s 对应被人工覆盖或绑定排除", n)
		}
	}

	// 样本要覆盖每个类别和每种键，两个视图都不止一页，并且有时间相同而种类不同的项，否则下面的对照没有意义。
	kinds := map[string]bool{}
	for view, names := range categories {
		first := list(t, r, view, "", 1, 100)
		for _, name := range names {
			if first.Summary[view][name] == 0 {
				t.Errorf("样本缺少 %s/%s：%v", view, name, first.Summary)
			}
		}
		if total := first.Pagination.Total; total != len(first.Items) || view == "open" && total <= 50 || total <= 7 {
			t.Errorf("%s 有 %d 项，本页 %d 项", view, total, len(first.Items))
		}
		ties := 0
		for i, item := range first.Items {
			parts := strings.Split(item.Key, ":")
			kind := view + ":" + parts[0]
			if parts[0] == "artist" {
				kind += ":" + parts[1]
				if parts[1] == "identity" {
					kind += ":" + parts[2]
				}
			}
			kinds[kind] = true
			if i > 0 && item.At.Equal(first.Items[i-1].At) && item.Kind != first.Items[i-1].Kind {
				ties++
			}
		}
		if ties == 0 {
			t.Errorf("%s 没有时间相同而种类不同的相邻项", view)
		}
	}
	want := map[string]bool{"open:release": true, "open:report": true, "open:claim": true, "open:artist:name": true, "open:artist:same_external": true,
		"open:artist:identity:exception": true, "open:artist:identity:pending": true, "done:release": true, "done:artist:name": true}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("样本的种类 %v，期望 %v", kinds, want)
	}

	t.Run("逐页对照", func(t *testing.T) {
		for view, names := range categories {
			for _, category := range append([]string{""}, names...) {
				t.Run(view+"/"+category, func(t *testing.T) {
					t.Parallel()
					for _, size := range []int{7, 50} {
						requireSamePages(t, r, current, view, category, size)
					}
				})
			}
		}
	})
	// 翻页与切换类别都用首次读取建好的索引。
	executed.require(t, "缓存路径", 1, 0)
	currentExecuted.mu.Lock()
	defer currentExecuted.mu.Unlock()
	if currentExecuted.current < 30 {
		t.Errorf("对照只现算了 %d 次，没有走到现算路径", currentExecuted.current)
	}
}

// 项数正好等于上限时仍然缓存，多一项就每次现算，结果相同。
func TestPostgreSQLInboxIndexLimit(t *testing.T) {
	f := newFixture(t)
	for n := range 3 {
		f.unmatched(fmt.Sprintf("未匹配 %d", n), minutes(n))
	}
	f.report("后台报告", minutes(1))
	f.claimable("旧版本", minutes(1)) // 认领项不在索引里，不占上限。
	f.publishArtists()
	var want string
	for _, tc := range []struct{ limit, current int }{{4, 0}, {3, 3}} { // 空类别的计数另见下一条用例。
		r, executed := f.reader(never, never)
		r.limit = tc.limit
		var pages []any
		for _, page := range []Page{list(t, r, "open", "", 1, 50), list(t, r, "open", "source", 1, 2), list(t, r, "done", "", 1, 50)} {
			pages = append(pages, page.Items, page.Pagination)
		}
		got := encoded(t, pages)
		executed.require(t, fmt.Sprintf("上限 %d", tc.limit), 1, tc.current)
		if want == "" {
			want = got
			if total := list(t, r, "open", "", 1, 50).Pagination.Total; total != 5 {
				t.Fatalf("样本有 %d 项，期望 5 项", total)
			}
		} else if got != want {
			t.Errorf("现算与缓存的结果不同：%s", difference(got, want))
		}
	}
}

// 现算时也要给出两个视图的全部类别，空类别为 0。
func TestPostgreSQLInboxCurrentPageKeepsEmptyCategories(t *testing.T) {
	f := newFixture(t)
	f.unmatched("未匹配", minutes(0))
	f.publishArtists()
	cached, _ := f.reader(never, never)
	if got, want := list(t, f.current(), "open", "", 1, 50).Summary, list(t, cached, "open", "", 1, 50).Summary; !reflect.DeepEqual(got, want) {
		t.Errorf("现算的计数 %v，期望 %v", got, want)
	}
}

// 处理一项之后立即再读：这一项已不在页上，其余项不变，后面的项不往前补；重建之后计数与次序同现算。
func TestPostgreSQLInboxHandledItemsLeaveImmediately(t *testing.T) {
	f := newFixture(t)
	f.seedAll()
	target := f.release("接替的新版本", "合成乐团", "合成乐团", "present", minutes(500))
	reviewed := f.release("只有一条问题", "合成乐团", "合成乐团", "present", minutes(2))
	f.uncertain(reviewed)
	testsupport.PendingArtworkFixture(t, f.db, reviewed)
	testsupport.CompleteAttentionFixture(t, f.db, reviewed)
	f.publishArtists()
	source := strings.TrimPrefix(keys(list(t, f.current(), "open", "claim", 2, 2))[0], "claim:")
	report := f.text(`SELECT id::text FROM steward_reports ORDER BY created_at LIMIT 1`)
	store := governance.NewStore(f.db)
	const size = 7
	for _, tc := range []struct {
		name, key string
		handle    func()
	}{
		{"忽略一对艺人", artistKey(f.artist("甲09"), f.artist("乙09")), func() {
			f.ignorePair("甲09", "乙09")
		}},
		{"认领一个旧版本", "claim:" + source, func() {
			preview, err := store.PreviewClaim(t.Context(), source, target)
			must(t, err)
			request := governance.ClaimRequest{ReleaseID: target, ExpectedRevision: preview.Revision, SourceID: source, SourceRevision: preview.SourceRevision, Preview: preview.Token}
			f.run(operations.TypeReleaseClaim, request.Fingerprint(), governance.ClaimExecutor(request))
		}},
		{"核对一条问题", "release:" + reviewed, func() {
			issues, err := store.LoadReleaseIssues(t.Context(), reviewed)
			must(t, err)
			basis, err := store.LoadIssueBasisToken(t.Context(), reviewed, titleIssue)
			must(t, err)
			request := governance.IssueReviewRequest{ReleaseID: reviewed, ExpectedRevision: issues.Revision, Issue: titleIssue, Action: governance.IssueReview, Basis: basis}
			f.run(operations.TypeReleaseIssueReview, request.Fingerprint(), governance.IssueReviewExecutor(request))
		}},
		{"关掉一个报告", "report:" + report, func() {
			f.exec(`UPDATE steward_reports SET state='closed',closed_at=now() WHERE id=$1`, report)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lagging, executed := f.reader(never, never)
			prompt, _ := f.reader(0, 0)
			pages := func() (result []Page) {
				for page := 1; page <= 20; page++ {
					result = append(result, list(t, lagging, "open", "", page, size))
				}
				return result
			}
			before := pages()
			at := slices.IndexFunc(before, func(page Page) bool { return slices.Contains(keys(page), tc.key) })
			if at < 0 || len(before[at+1].Items) == 0 {
				t.Fatalf("%s 应在中间的一页，实际在第 %d 页", tc.key, at+1)
			}
			list(t, prompt, "open", "", 1, size)
			patient(prompt)

			tc.handle()
			after := pages()
			for i := range before {
				requireKeys(t, fmt.Sprintf("第 %d 页", i+1), after[i], without(keys(before[i]), tc.key))
				// 计数来自索引，重建之前不变。
				if !reflect.DeepEqual(after[i].Summary, before[i].Summary) || after[i].Pagination != before[i].Pagination {
					t.Errorf("第 %d 页的计数 %+v，期望仍是 %+v", i+1, after[i].Summary, before[i].Summary)
				}
			}
			executed.require(t, "重建间隔之内", 1, 0)

			// 间隔已过。
			current := f.current()
			awaitClaims(t, prompt, keys(list(t, current, "open", "claim", 1, 50)))
			for _, view := range []string{"open", "done"} {
				requireSamePages(t, prompt, current, view, "", 50)
			}
			if got, want := list(t, prompt, "open", "", 1, 50).Pagination.Total, before[0].Pagination.Total-1; got != want {
				t.Errorf("重建之后共 %d 项，期望 %d 项", got, want)
			}
		})
	}
}

// ignorePair 忽略一对艺人现在的全部名字对。
func (f *fixture) ignorePair(left, right string) {
	f.t.Helper()
	ignored, a, b := true, f.artist(left), f.artist(right)
	ka, kb := f.key(left), f.key(right)
	request := governance.ArtistCandidateIgnoreRequest{ArtistID: a, ExpectedRevision: f.revision(a), OtherArtistID: b, OtherExpectedRevision: f.revision(b),
		KeyPairs: []governance.ArtistKeyPair{{LeftKeyID: min(ka, kb), RightKeyID: max(ka, kb)}}, Ignored: &ignored}
	must(f.t, request.Normalize())
	f.run(operations.TypeArtistCandidateIgnore, request.Fingerprint(), governance.NewArtistGovernance(nil).CandidateIgnoreExecutor(request))
}

// 已处理的一项被撤销，同样立即从“已处理”消失。
func TestPostgreSQLInboxRevertedItemsLeaveDoneImmediately(t *testing.T) {
	f := newFixture(t)
	f.seedAll()
	r, _ := f.reader(never, never)
	before := list(t, r, "done", "", 1, 100)
	ignored := artistKey(f.artist("甲12"), f.artist("乙12"))
	dismissed := f.text(`SELECT 'release:'||id FROM releases WHERE title='已处理 3'`)
	f.exec(`DELETE FROM artist_candidate_ignores WHERE left_key_id=ANY($1::uuid[]) OR right_key_id=ANY($1::uuid[])`, []string{f.key("甲12")})
	f.exec(`DELETE FROM curation_match_dismissals WHERE release_id=$1`, strings.TrimPrefix(dismissed, "release:"))
	requireKeys(t, "全部", list(t, r, "done", "", 1, 100), without(keys(before), ignored))
	// 这张发行还有核对，仍在“已处理”，但不再属于“已忽略”。
	page := list(t, r, "done", "ignored", 1, 100)
	if got := keys(page); slices.Contains(got, ignored) || slices.Contains(got, dismissed) || len(got) != before.Summary["done"]["ignored"]-2 {
		t.Errorf("已忽略 %v，期望少 %s 与 %s", got, ignored, dismissed)
	}
	i := slices.Index(keys(list(t, r, "done", "", 1, 100)), dismissed)
	if item := list(t, r, "done", "", 1, 100).Items[i]; strings.Contains(string(item.Done), "ignored") || !strings.Contains(string(item.Done), "reviewed") {
		t.Errorf("详情应是现查的结果：%s", item.Done)
	}
}

func TestPostgreSQLInboxNewItemsAppearAfterGap(t *testing.T) {
	f := newFixture(t)
	first := "release:" + f.unmatched("原有", minutes(1))
	f.publishArtists()
	lagging, laggingExecuted := f.reader(never, 0)
	prompt, promptExecuted := f.reader(0, 0)
	for _, r := range []*Reader{lagging, prompt} {
		requireKeys(t, "新增之前", list(t, r, "open", "", 1, 50), []string{first})
	}
	patient(prompt)
	later := "release:" + f.unmatched("后来的", minutes(0))
	page := list(t, lagging, "open", "", 1, 50)
	requireKeys(t, "间隔之内", page, []string{first})
	if page.Pagination.Total != 1 || page.Summary["open"]["source"] != 1 {
		t.Errorf("间隔之内的计数 %v，期望仍是 1 项", page.Summary)
	}
	page = list(t, prompt, "open", "", 1, 50)
	requireKeys(t, "间隔之后", page, []string{later, first})
	if page.Pagination.Total != 2 || page.Summary["open"]["source"] != 2 {
		t.Errorf("间隔之后的计数 %v，期望 2 项", page.Summary)
	}
	// 修订号没再变，不重建。
	list(t, prompt, "open", "source", 1, 50)
	laggingExecuted.require(t, "间隔之内", 1, 0)
	promptExecuted.require(t, "间隔之后", 2, 0)
}

// 认领项不存进索引：滞后只来自待认领集合，次序与时间也取自它。
func TestPostgreSQLInboxClaimsFollowClaimSet(t *testing.T) {
	f := newFixture(t)
	release := "release:" + f.unmatched("发行", minutes(2))
	old := "claim:" + f.claimable("原有的旧版本", minutes(3))
	f.publishArtists()
	index, executed := f.reader(never, 0) // 索引不重建，集合随时重建
	claims, _ := f.reader(0, never)       // 索引随时重建，集合不重建
	for _, r := range []*Reader{index, claims} {
		requireKeys(t, "之前", list(t, r, "open", "", 1, 50), []string{release, old})
	}
	patient(claims)
	id := f.claimable("新的旧版本", minutes(1))
	fresh := "claim:" + id
	awaitClaims(t, index, []string{fresh, old})
	page := list(t, index, "open", "", 1, 50)
	requireKeys(t, "索引还没重建", page, []string{fresh, release, old})
	if page.Pagination.Total != 3 || page.Summary["open"]["claim"] != 2 || !page.Items[0].At.Equal(minutes(1)) || !page.Items[2].At.Equal(minutes(3)) {
		t.Errorf("认领项的计数 %v、时间 %v 与 %v", page.Summary, page.Items[0].At, page.Items[2].At)
	}
	requireKeys(t, "只看认领", list(t, index, "open", "claim", 1, 50), []string{fresh, old})
	executed.require(t, "索引还没重建", 1, 0)
	requireKeys(t, "集合还没重建", list(t, claims, "open", "", 1, 50), []string{release, old})

	// 最后看到时间变了，次序随集合变。
	f.exec(`UPDATE tracks SET observed_at=$2 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, strings.TrimPrefix(old, "claim:"), minutes(0))
	f.exec(`UPDATE releases SET title=title||' 改' WHERE id=$1`, strings.TrimPrefix(old, "claim:")) // 观察时间不推进修订号
	awaitClaims(t, index, []string{old, fresh})
	requireKeys(t, "再次看到之后", list(t, index, "open", "", 1, 50), []string{old, fresh, release})

	// 集合没有重建，已处理的靠事务内复核立即消失。
	f.exec(`DELETE FROM release_corrections WHERE release_id=$1`, strings.TrimPrefix(old, "claim:"))
	requireKeys(t, "处理之后", list(t, claims, "open", "claim", 1, 50), []string{})
}

func TestPostgreSQLInboxSourceSwitchesTakeEffectImmediately(t *testing.T) {
	f := newFixture(t)
	unmatched := "release:" + f.unmatched("未匹配", minutes(0))
	id := f.queryError("查询出错", minutes(1))
	testsupport.PendingArtworkFixture(t, f.db, id) // 只有查询失败这一条问题
	failed := "release:" + id
	f.publishArtists()
	r, executed := f.reader(never, never)
	revision := f.text(revisionSQL)
	require := func(step string, want ...string) {
		t.Helper()
		page := list(t, r, "open", "source", 1, 50)
		requireKeys(t, step, page, want)
		if page.Pagination.Total != len(want) || page.Summary["open"]["source"] != len(want) || page.Summary["open"]["all"] != len(want) {
			t.Errorf("%s：计数 %v，期望 %d 项", step, page.Summary, len(want))
		}
	}
	require("启用", unmatched, failed)
	f.source(apicontract.MusicBrainz, false)
	require("停用", unmatched)
	require("停用后再读", unmatched)
	f.source(apicontract.MusicBrainz, true)
	require("再启用", unmatched, failed)
	executed.require(t, "两次开关", 3, 0)
	if now := f.text(revisionSQL); now != revision {
		t.Errorf("开关推进了修订号 %s → %s，这条用例没有验证到开关本身", revision, now)
	}
}

// 开关变化后换的新缓存沿用设置的间隔。
func TestPostgreSQLInboxSwitchedCacheKeepsGap(t *testing.T) {
	f := newFixture(t)
	first := "release:" + f.unmatched("原有", minutes(1))
	f.publishArtists()
	r, _ := f.reader(0, 0)
	list(t, r, "open", "", 1, 50)
	f.source(apicontract.MusicBrainz, false)
	list(t, r, "open", "", 1, 50)
	// 足够等到间隔为 0 的重建，等不到默认的 30 秒。
	r.cache.Wait = 15 * time.Second
	later := "release:" + f.unmatched("后来的", minutes(0))
	requireKeys(t, "开关变化之后新增", list(t, r, "open", "", 1, 50), []string{later, first})
}

// logLines 收日志，来不及取的丢掉。
type logLines chan string

func (l logLines) Write(p []byte) (int, error) {
	select {
	case l <- string(p):
	default:
	}
	return len(p), nil
}

func TestPostgreSQLInboxFailedRebuildKeepsIndex(t *testing.T) {
	f := newFixture(t)
	first := "release:" + f.unmatched("原有", minutes(1))
	f.publishArtists()
	r, _ := f.reader(0, 0)
	read := func(step string, want ...string) {
		t.Helper()
		requireKeys(t, step, list(t, r, "open", "source", 1, 50), want)
	}
	read("故障之前", first)

	logs := make(logLines, 1)
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	defer slog.SetDefault(previous)
	// 只有整库语句读这张表，本页的发行不受影响。
	f.exec(`ALTER TABLE steward_reports RENAME TO steward_reports_unavailable`)
	later := "release:" + f.unmatched("后来的", minutes(0))
	r.cache.Wait = 50 * time.Millisecond
	for failed, deadline := false, time.Now().Add(20*time.Second); !failed; {
		read("重建失败", first)
		select {
		case line := <-logs:
			failed = strings.Contains(line, `"event":"inbox_index_rebuild_failed"`)
		default:
			if time.Now().After(deadline) {
				t.Fatal("没有记录重建失败")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	read("重建失败之后", first)
	patient(r)
	f.exec(`ALTER TABLE steward_reports_unavailable RENAME TO steward_reports`)
	read("恢复之后", later, first)

	// 还没有索引时，构建失败直接返回给请求。
	f.exec(`ALTER TABLE steward_reports RENAME TO steward_reports_unavailable`)
	fresh, _ := f.reader(0, 0)
	if _, err := fresh.List(t.Context(), "open", "source", 1, 50); err == nil {
		t.Error("首次构建失败没有返回错误")
	}
}
