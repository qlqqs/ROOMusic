package program

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/lrclib"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func enabledRefreshFixture(t *testing.T) pendingRefreshFixture {
	t.Helper()
	f := newPendingRefreshFixture(t)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(t.Context(), f.db))
	_, err := f.writer.SetSettings(t.Context(), f.adminID, true)
	requirePendingRefreshOK(t, err)
	return f
}

func notScanning(context.Context) (bool, error) { return false, nil }

// 来源断开期间每次到期只读试探那一张的资料，恢复后等待的全部到期。
func TestPostgreSQLQueueOutageReadsOneAlbum(t *testing.T) {
	const albums = 300
	f := enabledRefreshFixture(t)
	ctx := t.Context()
	ids := make([]string, albums)
	for i := range ids {
		ids[i] = uuid.New()
	}
	f.exec(t, `INSERT INTO release_groups(id) SELECT unnest($1::uuid[])`, ids)
	f.exec(t, `INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
		SELECT id,id,'合成专辑'||id,'合成艺人',$1,id::text,id::text,'ordinary_directory' FROM release_groups`, f.rootID)
	f.exec(t, `INSERT INTO media(id,release_id,position,title) SELECT id,id,1,'合成碟' FROM releases`)
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity)
		SELECT gen_random_uuid(),id,n,'曲'||n,'合成艺人',1,$1,id::text||'/'||n||'.flac','present',now(),'physical',id::text||n FROM releases CROSS JOIN generate_series(1,2) n`, f.rootID)
	tx, err := f.db.BeginTx(ctx, nil)
	requirePendingRefreshOK(t, err)
	defer tx.Rollback()
	requirePendingRefreshOK(t, governance.RefreshFieldLayers(ctx, tx, ids))
	requirePendingRefreshOK(t, tx.Commit())
	var down atomic.Bool
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if down.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"count":0,"offset":0,"releases":[],"release-groups":[],"recordings":[]}`)
	}))
	t.Cleanup(server.Close)
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	mb := musicbrainz.New(sources.Options{BaseURL: server.URL + "/ws/2", MockHost: sources.NewMockHost(server.URL),
		NewClient: func(egress.Options) (*http.Client, error) { return server.Client(), nil }, Limiter: sources.NewLimiter(0, nil, nil),
		After: func(time.Duration) <-chan time.Time {
			ready := make(chan time.Time, 1)
			ready <- time.Now()
			return ready
		}})
	gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: mb, Recordings: mb})
	db := traceQueueDatabase(t, f.db)
	w := NewWorker(db, curation.NewWriter(db, t.TempDir(), nil), gate, notScanning, nil, Options{Now: func() time.Time { return now }})
	requirePendingRefreshOK(t, w.refreshChanged(ctx))
	// 全部已经在等 MusicBrainz，与断开后重启时相同。
	down.Store(true)
	due := now.Add(5 * time.Second)
	f.exec(t, `UPDATE curation_work_states SET status='try_later',needs_work=false,next_attempt_at=$1,match_rule_version=$2,
		result='{"retry":{"kind":"source","source":"musicbrainz","reason":"source_unavailable","step":"name"}}' WHERE subject='release'`, due, MatchRuleVersion)
	f.exec(t, `DELETE FROM curation_work_states WHERE subject<>'release'`)
	requirePendingRefreshOK(t, w.restorePauses(ctx))

	var calls []*scaleSQL
	traced := context.WithValue(ctx, scaleTraceKey{}, &calls)
	tried := map[string]bool{}
	for round := range 4 {
		now = due
		before := hits.Load()
		calls = nil
		requirePendingRefreshOK(t, w.drainQueues(traced, []string{"release"}))
		read := map[string]bool{}
		for _, call := range calls {
			if strings.HasPrefix(call.query, "SELECT releases.id::text,curation_release_file_digest(releases.id)") {
				ids, _ := call.args[len(call.args)-1].([]string)
				for _, id := range ids {
					read[id], tried[id] = true, true
				}
			}
		}
		if len(read) != 1 || hits.Load() != before+1 {
			t.Errorf("第 %d 次到期读了 %d 张专辑的资料、请求 %d 次，期望各 1", round+1, len(read), hits.Load()-before)
		}
		due = w.policy.NextRetry()
	}
	if len(tried) != 4 {
		t.Errorf("四次试探只轮到 %d 张专辑", len(tried))
	}
	if _, ready, _, err := w.queueCounts(ctx, "release"); err != nil || ready != 0 {
		t.Fatalf("断开期间就绪 %d 项，错误 %v", ready, err)
	}

	down.Store(false)
	now = due
	item, found, err := w.probeItem(ctx, "release", "musicbrainz")
	if err != nil || !found {
		t.Fatalf("窗口到期后没有可试探的专辑：%v", err)
	}
	requirePendingRefreshOK(t, w.processQueueItem(ctx, item))
	requirePendingRefreshOK(t, w.wakeSourceWaits(ctx, w.policy.RecoveredSources()))
	if _, ready, _, err := w.queueCounts(ctx, "release"); err != nil || ready != albums-1 {
		t.Errorf("恢复后就绪 %d 项，期望其余 %d 张全部到期，错误 %v", ready, albums-1, err)
	}
}

type lyricsLookup func(context.Context) error

func (f lyricsLookup) LyricsFor(ctx context.Context, _ sources.LyricsQuery) (sources.Lyrics, error) {
	return sources.Lyrics{}, f(ctx)
}

func (f lyricsLookup) SearchLyrics(ctx context.Context, _ sources.LyricsQuery) ([]sources.Lyrics, error) {
	return nil, f(ctx)
}

// 不属于任何一项的错误照旧结束整轮，不给正在处理的那一项计次。
func TestPostgreSQLQueueStopsWholeRound(t *testing.T) {
	for _, tc := range []struct {
		name, code string
	}{
		{"上下文取消", ""}, {"整理停用", "curation_disabled"}, {"整理暂停", "curation_paused"}, {"正在扫描", "scan_running"},
		{"读工作状态失败", ""}, {"写工作状态失败", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := enabledRefreshFixture(t)
			release, _ := f.release(t, "合成专辑", "合成艺人")
			f.exec(t, `UPDATE tracks SET duration_seconds=180`)
			f.refreshLayers(t, release)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var scanning atomic.Bool
			lookups := 0
			finder := lyricsLookup(func(ctx context.Context) error {
				lookups++
				switch tc.name {
				case "上下文取消":
					cancel()
					return ctx.Err()
				case "整理停用":
					_, err := f.writer.SetSettings(t.Context(), f.adminID, false)
					requirePendingRefreshOK(t, err)
				case "整理暂停":
					_, err := f.writer.SetPaused(t.Context(), f.adminID, true)
					requirePendingRefreshOK(t, err)
				case "正在扫描":
					scanning.Store(true)
				case "读工作状态失败":
					f.exec(t, `ALTER TABLE curation_work_states RENAME COLUMN retry_count TO hidden_retry_count`)
				case "写工作状态失败":
					f.exec(t, `CREATE FUNCTION reject_state() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture rejected state'; END $$`)
					f.exec(t, `CREATE TRIGGER reject_state BEFORE INSERT OR UPDATE ON curation_work_states FOR EACH ROW EXECUTE FUNCTION reject_state()`)
				}
				return sources.ErrInvalidResponse
			})
			gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: lrclib.Declaration(), Lyrics: finder})
			w := NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return scanning.Load(), nil }, nil, Options{})
			err := w.drainQueues(ctx, []string{"lyrics"})
			if err == nil || lookups != 1 || tc.code != "" && failureCode(err) != tc.code || tc.name == "上下文取消" && !errors.Is(err, context.Canceled) {
				t.Fatalf("应在第一次查询后结束整轮，查询 %d 次，错误 %v", lookups, err)
			}
			if tc.name == "读工作状态失败" {
				f.exec(t, `ALTER TABLE curation_work_states RENAME COLUMN hidden_retry_count TO retry_count`)
			}
			var charged int
			requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM curation_work_states
				WHERE subject='lyrics' AND (status<>'pending' OR retry_count<>0 OR result ? 'retry')`).Scan(&charged))
			if charged != 0 {
				t.Errorf("有 %d 首歌被计了失败", charged)
			}
		})
	}
}

// 没有关联发行的艺人退避到期后仍能领取。
func TestPostgreSQLQueueRetriesArtistWithoutRelease(t *testing.T) {
	f := enabledRefreshFixture(t)
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	artist, due := uuid.New(), now.Add(10*time.Minute)
	f.exec(t, `INSERT INTO artists(id,initial_name) VALUES($1,'没有发行的艺人')`, artist)
	f.exec(t, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work,retry_count,next_attempt_at,result)
		VALUES('artist_media',$1,$2,'fixture','try_later',false,1,$3,'{"retry":{"kind":"album","source":"wikipedia","reason":"request_failed"}}')`,
		artist, resourceRuleVersion, due)
	w := NewWorker(f.db, f.writer, curation.NewSources(f.db), notScanning, nil, Options{Now: func() time.Time { return now }})
	if item, found, err := w.nextQueueItem(t.Context(), "artist_media"); err != nil || found {
		t.Fatalf("退避期间不应领取，得到 %+v，错误 %v", item, err)
	}
	w.forgetEmptyQueues("artist_media")
	now = due
	if item := requireQueueItem(t, w, "artist_media"); item.TargetID != artist || item.ReleaseID != "" {
		t.Fatalf("应领取艺人 %s，实际 %+v", artist, item)
	}
}

// 每个队列都说明在等哪个来源、为什么、什么时候再试；只剩自己在退避的项时写它自己的原因。
func TestPostgreSQLQueueProgressExplainsWaiting(t *testing.T) {
	f := enabledRefreshFixture(t)
	release, track := f.release(t, "合成专辑", "合成艺人")
	artist := uuid.New()
	f.exec(t, `INSERT INTO artists(id,initial_name) VALUES($1,'等待资料的艺人')`, artist)
	now := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	retryAt := now.Add(10 * time.Minute)
	for _, row := range []struct{ subject, target, source string }{
		{"release", release, "musicbrainz"}, {"plugin_release", release, "plugin:synthetic"}, {"lyrics", track, "lrclib"},
		{"artwork", release, "coverartarchive"}, {"album_description", release, "wikipedia"}, {"artist_media", artist, "fanarttv"},
	} {
		for _, tc := range []struct {
			kind, reason string
			unnamed      bool // 说不出来源
		}{
			{"source", "source_unavailable", false}, {"source", "rate_limited", false}, {"album", "request_failed", false},
			{"album", "internal_error", false}, {"album", "internal_error", true},
		} {
			name, source := row.subject+"/"+tc.reason, row.source
			if tc.unnamed {
				name, source = name+"/说不出来源", ""
			}
			t.Run(name, func(t *testing.T) {
				f.exec(t, `DELETE FROM curation_work_states`)
				// 专辑介绍和插件要等识别有了结论才轮到。
				f.exec(t, `INSERT INTO curation_work_states(subject,target_id,queue_release_id,rule_version,match_rule_version,input_digest,status,needs_work)
					VALUES('release',$1,$1,$2,$2,'fixture','unmatched',false)`, release, MatchRuleVersion)
				f.exec(t, `INSERT INTO curation_work_states(subject,target_id,queue_release_id,rule_version,match_rule_version,input_digest,status,needs_work,next_attempt_at,result)
					VALUES($1,$2,CASE WHEN $1<>'artist_media' THEN $3::uuid END,$4,$4,'fixture','try_later',false,$5,
					jsonb_build_object('retry',jsonb_build_object('kind',$6::text,'source',$7::text,'reason',$8::text)))
					ON CONFLICT(subject,target_id) DO UPDATE SET status='try_later',next_attempt_at=excluded.next_attempt_at,result=excluded.result`,
					row.subject, row.target, release, MatchRuleVersion, retryAt, tc.kind, source, tc.reason)
				w := NewWorker(f.db, f.writer, curation.NewSources(f.db), notScanning, nil, Options{Now: func() time.Time { return now }})
				if tc.kind == "source" {
					requirePendingRefreshOK(t, w.restorePauses(t.Context()))
				}
				queues, err := w.QueueProgress(t.Context())
				requirePendingRefreshOK(t, err)
				i := slices.Index(curation.ProgramQueueSubjects[:], row.subject)
				q := queues[i]
				if q.ID != row.subject || q.State != "paused" || q.Remaining != 1 || q.Ready != 0 || (q.Source == nil) != tc.unnamed || q.Source != nil && *q.Source != source ||
					q.PauseReason == nil || *q.PauseReason != tc.reason || q.RetryAt == nil || !q.RetryAt.Equal(retryAt) {
					t.Errorf("应说明在等 %q（%s）到 %s，实际 %s", source, tc.reason, retryAt, jsonValue(q))
				}
			})
		}
	}
}

// 匹配名巡检里读不回的对应只跳过那一张；来源不可用时停在原处，下次从它继续。
func TestPostgreSQLMatchNamesPatrolContinues(t *testing.T) {
	const albums = matchNamePageSize + 6
	f := enabledRefreshFixture(t)
	ctx := t.Context()
	ids := make([]string, albums)
	for i := range ids {
		ids[i], _ = f.release(t, fmt.Sprintf("合成专辑%d", i), "合成艺人")
	}
	slices.Sort(ids)
	f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id)
		SELECT id,$1,'external_link','release',id,gen_random_uuid(),'test',1,2,'{}','{}','{}','test' FROM releases`, f.adminID)
	f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id)
		SELECT gen_random_uuid(),'musicbrainz','release',id,gen_random_uuid()::text,'search','strong',id FROM releases`)
	disabled := operations.Conflict("source_disabled", i18n.T("来源已停用。", "The source is disabled."))
	for _, tc := range []struct {
		name   string
		fail   func(id string, call int) error
		down   bool
		visits []string // 依次读取的发行
		rounds int
	}{
		{"坏对应都跳过", func(id string, _ int) error {
			return []error{sources.ErrNotFound, sources.ErrInvalidResponse, staleItem(), errors.New("结构对不上"), nil}[slices.Index(ids, id)%5]
		}, false, ids, 2},
		{"来源断开后从原处继续", func(id string, call int) error {
			if id == ids[4] && call <= 3 {
				return sources.ErrUnavailable
			}
			return nil
		}, true, slices.Concat(ids[:5], ids[4:5], ids[4:5], ids[4:]), 5},
		{"只有一张一直不可用", func(id string, _ int) error {
			if id == ids[4] {
				return sources.ErrUnavailable
			}
			return nil
		}, false, slices.Concat(ids[:5], ids[4:]), 3},
		{"MusicBrainz 停用", func(string, int) error { return disabled }, false, ids[:1], 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var visits []string
			calls := map[string]int{}
			w := NewWorker(f.db, f.writer, curation.NewSources(f.db), notScanning, nil, Options{RefreshMatchNames: func(_ context.Context, id string) error {
				visits = append(visits, id)
				calls[id]++
				return tc.fail(id, calls[id])
			}})
			if tc.down {
				w.policy.RestorePause(sources.QueuePause{Source: "musicbrainz", Reason: "source_unavailable", RetryAt: time.Now().Add(time.Hour)})
			}
			var after string
			var finished bool
			var err error
			rounds := 0
			for ; !finished && rounds < 10; rounds++ {
				after, finished, err = w.backfillMatchNames(ctx, after)
				// 出错会让程序歇一分钟并跳过后面的步骤。
				requirePendingRefreshOK(t, err)
			}
			if !finished || rounds != tc.rounds || !slices.Equal(visits, tc.visits) {
				t.Errorf("%d 轮后走完=%t，依次读取 %v，期望 %d 轮、%v", rounds, finished, visits, tc.rounds, tc.visits)
			}
		})
	}
}

// 识别队列还长时改了标签的专辑，在取下一项之前就复核好旧修正；要求重新修正后模型马上能领取。
func TestPostgreSQLQueueReverifiesBeforeNextItem(t *testing.T) {
	f := enabledRefreshFixture(t)
	ctx := t.Context()
	corrected, _ := f.release(t, "合成唱片", "合成乐队")
	completeVersionClueCorrection(t, f, corrected, versionClueCitation{"edition", "Deluxe Edition", "合成唱片 (Deluxe Edition)"})
	for i := range 5 {
		f.release(t, fmt.Sprintf("排队专辑%d", i), "合成艺人")
	}
	changeTags := func(comment string) {
		f.exec(t, `UPDATE tracks SET scan_tags=jsonb_set(scan_tags,'{comments}',(scan_tags->'comments')||jsonb_build_array(jsonb_build_object('key','COMMENT','value',$2::text)))
			WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, corrected, comment)
		projectVersionClueScopes(t, f, corrected)
		f.refreshLayers(t, corrected)
	}
	shown := func() (edition string, verify int) {
		requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT coalesce((SELECT edition FROM release_effective WHERE id=$1),''),
			(SELECT verify_version FROM curation_correction_scopes WHERE $1::uuid=ANY(release_ids))`, corrected).Scan(&edition, &verify))
		return
	}
	if edition, verify := shown(); edition != "Deluxe Edition" || verify != curation.FillVerifyVersion {
		t.Fatalf("起始修正应已显示，版本 %q、核对版本 %d", edition, verify)
	}
	var titles []string
	finder := &albumTypeSourceFixture{editionQueryFixture: &editionQueryFixture{byName: func(q curation.ReleaseSearch) curation.ReleasePage {
		if len(titles) > 0 && titles[len(titles)-1] == q.Title {
			return editionPage()
		}
		titles = append(titles, q.Title)
		switch len(titles) {
		case 1:
			changeTags("改过一次")
			if edition, verify := shown(); edition != "" || verify != 0 {
				t.Errorf("改标签后旧修正应等待复核，版本 %q、核对版本 %d", edition, verify)
			}
		case 2:
			if edition, verify := shown(); edition != "Deluxe Edition" || verify != curation.FillVerifyVersion {
				t.Errorf("取下一项前旧修正应已复核并显示，版本 %q、核对版本 %d", edition, verify)
			}
			changeTags("改过两次")
			_, err := f.writer.RetryCorrections(ctx, f.adminID, uuid.New(), corrected)
			requirePendingRefreshOK(t, err)
		case 3:
			claims, err := f.writer.ReadyCorrections(ctx, time.Now(), nil)
			requirePendingRefreshOK(t, err)
			if !slices.ContainsFunc(claims, func(c curation.CorrectionClaim) bool { return slices.Contains(c.Releases, corrected) }) {
				t.Errorf("要求重新修正后应能领取，得到 %+v", claims)
			}
		}
		return editionPage()
	}}}
	w := newAlbumTypeWorker(t, f, finder, Options{})
	w.db = traceQueueDatabase(t, f.db)
	requirePendingRefreshOK(t, w.refreshChanged(ctx))
	requirePendingRefreshOK(t, w.drainQueues(ctx, []string{"release"}))
	if len(titles) < 5 {
		t.Fatalf("排队专辑应都查过，实际 %v", titles)
	}

	// 没有待复核的范围时，每次只问一句有没有。
	traced := traceQueueDatabase(t, f.db)
	var calls []*scaleSQL
	requirePendingRefreshOK(t, curation.NewWriter(traced, t.TempDir(), nil).ReverifyCorrections(context.WithValue(ctx, scaleTraceKey{}, &calls)))
	if len(calls) != 1 || !strings.HasPrefix(calls[0].query, "SELECT EXISTS(") {
		t.Errorf("没有待复核范围时执行了 %d 句查询", len(calls))
	}
}

// 模型写入只更新受影响的专辑；用户和管家写同样的内容仍触发全库重算。
func TestPostgreSQLQueueModelWritesStayLocal(t *testing.T) {
	const albums = 5
	f := enabledRefreshFixture(t)
	ctx := t.Context()
	ids := make([]string, albums)
	for i := range ids {
		ids[i], _ = f.release(t, fmt.Sprintf("合成专辑%d", i), fmt.Sprintf("合成艺人%d", i))
	}
	other, _ := f.release(t, "没有写入的专辑", "其他艺人")
	seedQueueTiedCandidates(t, f, append(slices.Clone(ids), other)...)
	w := NewWorker(traceQueueDatabase(t, f.db), f.writer, curation.NewSources(f.db), notScanning, nil, Options{})
	var calls []*scaleSQL
	traced := context.WithValue(ctx, scaleTraceKey{}, &calls)
	refresh := func(full bool, want ...string) {
		t.Helper()
		calls = nil
		requirePendingRefreshOK(t, w.refreshChanged(traced))
		requireQueueProjection(t, calls, full, want...)
	}
	refresh(true, append(slices.Clone(ids), other)...)
	write := func(tier, id string) {
		t.Helper()
		batch, err := f.writer.OpenBatch(ctx, tier)
		requirePendingRefreshOK(t, err)
		run, source := ctx, curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成依据"}
		if tier == "model" {
			run = curation.WithModelRun(ctx, &curation.ModelRun{ActorID: f.adminID, Model: "synthetic"})
			source = curation.Source{Kind: "model", Provider: "synthetic", Basis: "合成核对结论"}
		}
		applied, err := f.writer.Apply(run, curation.Request{ReleaseID: id, Key: uuid.New(), BatchID: batch.ID, Source: source,
			Fields: map[string]catalog.CorrectionIntent{"edition": {Mode: catalog.CorrectionSet, Value: "合成版本" + tier}}})
		if err != nil || applied.OperationID == "" {
			t.Fatalf("没有写入：%+v，%v", applied, err)
		}
	}
	for _, id := range ids {
		write("model", id)
	}
	refresh(false, ids...)
	refresh(false)

	edit := func(value string, origin *operations.Origin) {
		t.Helper()
		state, err := governance.NewStore(f.db).LoadCorrectionState(ctx, ids[0])
		requirePendingRefreshOK(t, err)
		request := governance.CorrectionRequest{ReleaseID: ids[0], ExpectedRevision: state.Revision,
			Changes: map[string]governance.CorrectionChange{"edition": {Mode: catalog.CorrectionSet, Text: value}}}
		_, err = operations.Run(ctx, f.db, operations.Spec{ActorID: f.adminID, Type: operations.TypeReleaseCorrection, Key: uuid.New(),
			Fingerprint: request.Fingerprint(), Origin: origin}, governance.CorrectionExecutor(request))
		requirePendingRefreshOK(t, err)
	}
	edit("用户填写的版本", nil)
	refresh(true, append(slices.Clone(ids), other)...)
	edit("管家填写的版本", &operations.Origin{Source: "steward", Mode: "operator"})
	refresh(true, append(slices.Clone(ids), other)...)
}

// backfillFinder 在读取一张专辑的 MusicBrainz 详情时先执行 read，用来安排请求途中发生的事。
type backfillFinder struct {
	*albumTypeSourceFixture
	read func(edition string) error
}

func (f *backfillFinder) ReleaseByID(ctx context.Context, id string) (sources.Release, error) {
	if err := f.read(id); err != nil {
		return sources.Release{}, err
	}
	return f.albumTypeSourceFixture.ReleaseByID(ctx, id)
}

// 补写正在等上游时延后被整个清空，失败后不再写回；没有清空或只清了别的专辑时照常延后。
func TestPostgreSQLQueueBackfillClearedMidway(t *testing.T) {
	for _, tc := range []struct {
		name   string
		during func(t *testing.T, f pendingRefreshFixture, w *Worker, other queueItem)
		held   bool
	}{
		{"期间手动重查", func(t *testing.T, f pendingRefreshFixture, w *Worker, _ queueItem) {
			unmatched := programTestRelease(t, f, "没认出的专辑")
			f.exec(t, `INSERT INTO curation_work_states(subject,target_id,queue_release_id,rule_version,match_rule_version,input_digest,status,needs_work)
				VALUES('release',$1,$1,$2,$2,'fixture','unmatched',false)`, unmatched, MatchRuleVersion)
			requirePendingRefreshOK(t, f.writer.RecheckUnlisted(t.Context(), unmatched))
			requirePendingRefreshOK(t, w.refreshChanged(t.Context()))
		}, false},
		{"期间没有清空", func(*testing.T, pendingRefreshFixture, *Worker, queueItem) {}, true},
		{"期间另一张补写成功", func(t *testing.T, _ pendingRefreshFixture, w *Worker, other queueItem) {
			requirePendingRefreshOK(t, w.processQueueItem(t.Context(), other))
			if state := testQueueWorkState(t, w, "release", other.TargetID); !strings.Contains(string(state.Result), `"snapshot_fields_status": "done"`) {
				t.Errorf("另一张应已补写完：%s", state.Result)
			}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := enabledRefreshFixture(t)
			ctx := t.Context()
			now := time.Date(2026, 1, 4, 13, 0, 0, 0, time.UTC)
			finder := &backfillFinder{albumTypeSourceFixture: &albumTypeSourceFixture{editionQueryFixture: &editionQueryFixture{b3MatchFinder: b3MatchFinder{releases: map[string]sources.Release{}}}}}
			seed := func(title string) (string, string) {
				release, edition := programTestRelease(t, f, title), uuid.New()
				finder.releases[edition] = sources.Release{ID: edition, Complete: true}
				f.exec(t, `INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at)
					VALUES('musicbrainz','release',$1,'/synthetic',jsonb_build_object('id',$1::text,'release-group',jsonb_build_object('primary-type','EP')),now())`, edition)
				_, err := f.writer.ApplyLinks(ctx, curation.LinkRequest{
					ReleaseID: release, ExternalSource: "musicbrainz", Method: "tag_id", Confidence: "certain", Key: uuid.New(),
					Source:        curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成既有对应"},
					Links:         []curation.LinkIntent{{ObjectType: "release", ObjectID: release, ExternalID: edition}},
					CheckEvidence: func(context.Context, *sql.Tx) error { return nil },
				})
				requirePendingRefreshOK(t, err)
				requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, release, curation.ReleaseMatchResult{Source: "musicbrainz", Status: "matched", CheckedAt: &now}))
				rows, err := f.writer.LoadCurationEvidence(ctx, []string{release})
				requirePendingRefreshOK(t, err)
				state := curation.WorkState{Subject: "release", TargetID: release, Status: "matched", Generation: 1, RuleVersion: MatchRuleVersion, MatchRuleVersion: MatchRuleVersion,
					Result: jsonValue(map[string]string{"method": "tag_id", "level": "release", "track_fields": "done", "artist_links": "done", "release_merge": "done"})}
				releaseInputs(rows[release]).record(&state)
				requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
				return release, edition
			}
			waiting, edition := seed("正在补写的专辑")
			other, _ := seed("另一张专辑")
			_, err := f.writer.RetryCuration(ctx, f.adminID, uuid.New(), "musicbrainz_fields")
			requirePendingRefreshOK(t, err)

			gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: finder, Recordings: finder})
			w := NewWorker(f.db, f.writer, gate, notScanning, nil, Options{Now: func() time.Time { return now }})
			requirePendingRefreshOK(t, w.refreshChanged(ctx))
			items := map[string]queueItem{}
			for _, id := range []string{waiting, other} {
				item, found, _, err := w.checkQueueCandidate(ctx, "release", id, nil)
				if err != nil || !found {
					t.Fatalf("应能领取待补写的专辑：%v", err)
				}
				items[id] = item
			}
			finder.read = func(id string) error {
				if id != edition {
					return nil
				}
				tc.during(t, f, w, items[other])
				return sources.ErrUnavailable
			}
			if err := w.processQueueItem(ctx, items[waiting]); !errors.Is(err, errAlbumWaiting) {
				t.Fatalf("来源断开时补写应等待，得到 %v", err)
			}
			if held := w.heldBackfills(); slices.Contains(held, waiting) != tc.held {
				t.Errorf("延后的补写 %v，期望含这一张为 %t", held, tc.held)
			}
			if _, found, _, err := w.checkQueueCandidate(ctx, "release", waiting, nil); err != nil || found == tc.held {
				t.Errorf("下一轮能否领取这张 %t，期望 %t，错误 %v", found, !tc.held, err)
			}
		})
	}
}

func programTestRelease(t *testing.T, f pendingRefreshFixture, title string) string {
	t.Helper()
	id, _ := f.release(t, title, "合成艺人")
	f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, id)
	return id
}
