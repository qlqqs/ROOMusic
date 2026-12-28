package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

type redoStageFixture struct {
	*schedulerFixture
	programClock *programClock
	releases     []string
}

func newRedoStageFixture(t *testing.T, albums int, beforeMusicBrainz func(*http.Request), modelClock *programClock) *redoStageFixture {
	t.Helper()
	clock := newProgramClock()
	// 程序第一次整理必须早于后续真实扫描的数据库时间。
	clock.now.Store(time.Now().Add(-time.Minute).UnixNano())
	programOptions := clock.options()

	modelOptions := model.Options{Now: clock.options().Now}
	if modelClock != nil {
		modelOptions = model.Options{Now: modelClock.options().Now, PollInterval: 20 * time.Millisecond, BatchSize: 1}
	}
	upstream, err := upstreammock.New(upstreammock.Options{Scenarios: map[string]string{"musicbrainz": "not_found"}})
	requireCurationOK(t, err)
	musicBrainz := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if beforeMusicBrainz != nil {
			beforeMusicBrainz(r)
		}
		r.URL.Path = "/musicbrainz/ws/2" + strings.TrimPrefix(r.URL.Path, "/mb")
		upstream.ServeHTTP(w, r)
	})
	f := newSchedulerFixtureWithSources(t, nil, musicBrainz, withPausedScanTimers, redoTestBackup(t),
		WithCurationProgram(true, programOptions), WithCurationModel(modelClock != nil, modelOptions))
	clock.wait(t)
	r := &redoStageFixture{schedulerFixture: f, programClock: clock}
	r.musicBrainz(t, false)
	for _, source := range []string{"coverartarchive", "lrclib"} {
		f.update(t, http.MethodPut, curationBase+"/sources/"+source, map[string]bool{"enabled": false})
	}
	for album := range albums {
		title := fmt.Sprintf("合成专辑%d", album+1)
		directory := redoAlbumDirectory(album)
		for track := 1; track <= 2; track++ {
			file := filepath.Join(f.application.allowedRoot, directory, fmt.Sprintf("%02d.flac", track))
			writeSyntheticTrack(t, file, byte(41+album*2+track), "ALBUM="+title, "ARTIST=合成艺人",
				"ALBUMARTIST=合成艺人", fmt.Sprintf("TRACKNUMBER=%d", track), fmt.Sprintf("TITLE=合成曲%d", track),
				fmt.Sprintf("BARCODE=12345678901%d", album+1), "COMMENT=2024")
		}
	}
	scanAndConfirmCuration(t, f.application, &f.admin)
	for album := range albums {
		r.releases = append(r.releases, programString(t, f.application, `SELECT id FROM releases WHERE relative_directory=$1`, redoAlbumDirectory(album)))
	}
	f.enable(t)
	clock.advance(t, time.Second)
	b3RequireCount(t, f.application, albums, `SELECT count(*) FROM curation_correction_scopes`)
	mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='done',finished_at=now()`)
	// 从真实扫描证据建立历史未匹配状态，使后续查询能区分普通识别与本运行入队。
	evidence, err := f.writer.LoadCurationEvidence(t.Context(), r.releases)
	requireCurationOK(t, err)
	for _, release := range r.releases {
		entry := evidence[release]
		if entry.ID != release {
			t.Fatalf("缺少发行 %s 的扫描证据", release)
		}
		requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, curation.WorkState{
			Subject: "release", TargetID: release, Status: "unmatched",
			RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion, LocalRuleVersion: program.LocalRuleVersion,
			InputDigest: program.ReleaseDigest(entry), IdentityDigest: program.IdentityDigest(entry), GapDigest: program.GapDigest(entry), FileDigest: entry.FileDigest,
		}))
	}
	return r
}

func redoAlbumDirectory(index int) string {
	return fmt.Sprintf("合成目录%d", index+1)
}

func (f *redoStageFixture) musicBrainz(t *testing.T, enabled bool) {
	t.Helper()
	f.update(t, http.MethodPut, curationBase+"/sources/musicbrainz", map[string]bool{"enabled": enabled})
}

func (f *redoStageFixture) startAndWaitForScan(t *testing.T, mode string) *apicontract.RedoRun {
	t.Helper()
	run := startRedoRun(t, f.curationFixture, mode, uuid.New())
	if mode == apicontract.RedoSettled {
		waitRedoProgress(t, f.curationFixture, run.ID, "running", "scan", func(current *apicontract.RedoRun) bool {
			var started bool
			requireCurationOK(t, f.application.database.QueryRowContext(t.Context(), "SELECT scan_id IS NOT NULL FROM curation_redo_runs WHERE id=$1", run.ID).Scan(&started))
			return started && current.BackupName != nil
		})
	}
	if status := waitForScanToFinish(t, f.application, redoScanID(t, f.curationFixture, run)); status != "succeeded" {
		t.Fatalf("重扫的程序扫描为 %s", status)
	}
	waiting := waitRedoProgress(t, f.curationFixture, run.ID, "running", "scan", redoReason("等待程序整理完成一轮"))
	requireRedoStages(t, waiting, "running", "pending", "pending", "pending")
	requireNoRedoQueue(t, f.curationFixture, run.ID)
	return run
}

func (f *redoStageFixture) startCorrections(t *testing.T, mode string) *apicontract.RedoRun {
	t.Helper()
	run := f.startAndWaitForScan(t, mode)
	f.finishProgramPass(t, run)
	current := waitRedoProgress(t, f.curationFixture, run.ID, "running", "corrections", nil)
	requireRedoStages(t, current, "done", "running", "pending", "pending")
	if current.StageIndex != len(current.Stages)-3 || !redoRemaining(current, len(f.releases)) {
		t.Fatalf("模型修正阶段应有 %d 个范围：%+v", len(f.releases), current)
	}
	return run
}

func (f *redoStageFixture) finishProgramPass(t *testing.T, run *apicontract.RedoRun) {
	t.Helper()
	var scanFinished time.Time
	err := f.application.database.QueryRowContext(t.Context(), `SELECT finished_at FROM scan_runs WHERE id=$1`, redoScanID(t, f.curationFixture, run)).Scan(&scanFinished)
	requireCurationOK(t, err)
	f.programClock.now.Store(scanFinished.UnixNano())
	f.programClock.advance(t, time.Second)
}

func (f *redoStageFixture) judgement(t *testing.T, target, status, resolution string) string {
	t.Helper()
	return f.settle(t, f.verification(t, target).ID, status, resolution)
}

// 艺人身份核对不查 MusicBrainz，来源停用期间照常等待和领取。
func (f *redoStageFixture) identityJudgement(t *testing.T, target, status, resolution string) string {
	t.Helper()
	left, right := uuid.New(), uuid.New()
	mustExec(t, f.application, `INSERT INTO artists(id,initial_name) VALUES($1,'合成甲团'),($2,'合成乙团')`, left, right)
	return f.settle(t, queueModelVerification(t, f.schedulerFixture, "verify_artist_merge", curation.VerificationCandidate{
		ReleaseID: target, Field: "artist", Before: "合成甲团", After: "合成乙团", ArtistA: left, ArtistB: right,
	}), status, resolution)
}

func (f *redoStageFixture) settle(t *testing.T, id, status, resolution string) string {
	t.Helper()
	mustExec(t, f.application, `UPDATE curation_pending_items SET status=$2,resolution=NULLIF($3,''),
		resolved_at=CASE WHEN $2='resolved' THEN now() END WHERE id=$1`, id, status, resolution)
	return id
}

func (f *redoStageFixture) claimCorrection(t *testing.T) (string, curation.FillItem) {
	t.Helper()
	claims, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
	requireCurationOK(t, err)
	if len(claims) == 0 {
		t.Fatal("没有可领取的修正")
	}
	id := uuid.New()
	items, err := f.writer.ClaimCorrections(t.Context(), id, claims[:1])
	requireCurationOK(t, err)
	if len(items) != 1 {
		t.Fatalf("修正领取 %+v", items)
	}
	return id, items[0]
}

func (f *redoStageFixture) finishCorrection(t *testing.T) {
	t.Helper()
	id, item := f.claimCorrection(t)
	completeCorrection(t, f.curationFixture, id, f.batch(t, "model"), item)
}

func (f *redoStageFixture) claimJudgement(t *testing.T, id, kind string) curation.PendingItem {
	t.Helper()
	pending := f.item(t, id)
	items, err := f.writer.ClaimModelKind(t.Context(), modelConversation(t, f.curationFixture),
		time.Now(), 1, []string{"release"}, kind, pending.TargetID)
	requireCurationOK(t, err)
	if len(items) != 1 || items[0].ID != id {
		t.Fatalf("应领取判断 %s，实际 %+v", id, items)
	}
	return items[0]
}

func (f *redoStageFixture) finishJudgement(t *testing.T, id string) {
	t.Helper()
	item := f.claimJudgement(t, id, "verify")
	requireCurationOK(t, f.writer.FinishModelItem(t.Context(), item, item.ConversationID, "kept"))
}

func testRedoRunStages(t *testing.T, mode string) {
	f := newRedoStageFixture(t, 2, nil, nil)
	app := f.application
	f.configure(t, &f.admin)
	run := f.startCorrections(t, mode)

	// 用同一批已扫描的发行制造一个未定状态和一个已定状态。
	unsettled, settled := f.releases[0], f.releases[1]
	mustExec(t, app, `UPDATE curation_work_states SET status='matched',needs_work=false WHERE subject='release' AND target_id=$1`, settled)
	first := f.judgement(t, unsettled, "resolved", "undetermined")
	second := f.judgement(t, settled, "resolved", "kept")
	if mode == apicontract.RedoSettled {
		mustExec(t, app, `UPDATE curation_work_states s SET identity_digest=p.identity_digest,
			status=CASE WHEN s.target_id=$1 THEN 'unmatched' ELSE 'matched' END
			FROM curation_pending_items p WHERE s.subject='release' AND p.target_id=s.target_id AND p.id IN ($2,$3)`,
			unsettled, first, second)
	}
	f.musicBrainz(t, true)
	preview := redoPreview(t, f.curationFixture)
	requireRedoAvailability(t, preview.Model, "")
	requireRedoAvailability(t, preview.Query.RedoAvailability, "")
	if preview.Query.Unsettled != 1 || preview.Query.All != 2 || preview.Judgement.Unsettled != 1 || preview.Judgement.All != 2 ||
		preview.Run == nil || preview.Run.ID != run.ID {
		t.Fatalf("阶段范围或预览的活动运行不符：%+v", preview)
	}
	if mode == apicontract.RedoSettled {
		b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting'`)
		mustExec(t, app, `UPDATE curation_pending_items SET status='waiting_model',resolution=NULL,resolved_at=NULL WHERE id=$1`, first)
	} else {
		b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_correction_scopes s JOIN curation_redo_runs r
			ON r.stage_stamp=s.redo_requested_at WHERE r.id=$1 AND s.status='done'`, run.ID)
	}
	f.finishCorrection(t)
	current := waitRedoProgress(t, f.curationFixture, run.ID, "running", "corrections", func(r *apicontract.RedoRun) bool { return redoRemaining(r, 1) })
	requireRedoStages(t, current, "done", "running", "pending", "pending")
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_work_states WHERE redo_requested_at IS NOT NULL`)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_pending_items WHERE evidence#>>'{redo,run}'=$1`, run.ID)

	f.finishCorrection(t)
	query := waitRedoProgress(t, f.curationFixture, run.ID, "running", "query", nil)
	requireRedoStages(t, query, "done", "done", "running", "pending")
	redoAll := mode == apicontract.RedoSettled
	targets := []string{unsettled}
	if redoAll {
		targets = append(targets, settled)
	}
	if query.StageIndex != len(query.Stages)-2 || !redoRemaining(query, len(targets)) {
		t.Fatalf("查询阶段应有 %d 张发行：%+v", len(targets), query)
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_correction_scopes WHERE redo_requested_at IS NOT NULL OR run_id IS NOT NULL`)
	b3RequireCount(t, app, len(targets), `SELECT count(*) FROM curation_work_states s JOIN curation_redo_runs r ON r.stage_stamp=s.redo_requested_at
		WHERE r.id=$1 AND s.target_id=ANY($2::uuid[]) AND s.manual_requested_at=r.stage_stamp AND (s.result ? 'full_requery')=$3`, run.ID, targets, redoAll)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_pending_items WHERE evidence#>>'{redo,run}'=$1`, run.ID)

	f.programClock.advance(t, time.Minute)
	judge := waitRedoProgress(t, f.curationFixture, run.ID, "running", "judgement", nil)
	requireRedoStages(t, judge, "done", "done", "done", "running")
	items := []string{first}
	if judge.StageIndex != len(judge.Stages)-1 || !redoRemaining(judge, len(items)) {
		t.Fatalf("判断阶段应有 %d 项：%+v", len(items), judge)
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_work_states WHERE redo_requested_at IS NOT NULL`)
	if !redoAll {
		b3RequireCount(t, app, len(items), `SELECT count(*) FROM curation_pending_items WHERE id=ANY($1::uuid[])
			AND evidence#>>'{redo,run}'=$2 AND status='waiting_model' AND resolution IS NULL`, items, run.ID)
	}
	if redoAll {
		// 本轮新登记的介绍即使仍在等待，也不属于判断阶段。
		f.enableDescriptions(t)
		requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, descriptionState("album_description", settled)))
	}
	modelWaitResolution(t, f.schedulerFixture, second, "kept")
	for _, item := range items {
		f.finishJudgement(t, item)
	}
	requireRedoDone(t, f.curationFixture, run.ID)
	if redoAll {
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items p JOIN curation_redo_runs r ON p.created_at>=r.started_at
 WHERE r.id=$1 AND p.kind='release_description' AND p.target_id=$2 AND p.status='waiting_model'`, run.ID, settled)
	}
}

func testRedoRunSkipModel(t *testing.T, paused bool) {
	f := newRedoStageFixture(t, 1, nil, nil)
	app := f.application
	modelReason := "还没配置整理模型"
	if paused {
		f.configure(t, &f.admin)
		requireRedoAvailability(t, redoPreview(t, f.curationFixture).Model, "")
		state, err := f.writer.ModelState(t.Context())
		requireCurationOK(t, err)
		if state.ConfigKey == "" {
			t.Fatal("模型配置尚未同步")
		}
		err = f.writer.SetModelFailure(t.Context(), state.ConfigKey, curation.ModelFailure{Class: "configuration", Message: "合成配置故障"},
			f.programClock.options().Now())
		requireCurationOK(t, err)
		modelReason = "模型层已暂停"
	}
	preview := redoPreview(t, f.curationFixture)
	requireRedoAvailability(t, preview.Model, modelReason)
	requireRedoAvailability(t, preview.Query.RedoAvailability, "MusicBrainz 已停用")
	item := f.judgement(t, f.releases[0], "resolved", "undetermined")
	run := f.startAndWaitForScan(t, apicontract.RedoSettled)
	f.musicBrainz(t, true)
	requireRedoAvailability(t, redoPreview(t, f.curationFixture).Query.RedoAvailability, "")
	f.finishProgramPass(t, run)
	query := waitRedoProgress(t, f.curationFixture, run.ID, "running", "query", nil)
	requireRedoStages(t, query, "done", "skipped", "running", "pending")
	if !redoRemaining(query, 1) || !slices.Equal(query.Skipped, []string{"corrections"}) {
		t.Fatalf("跳过修正后应查询一张发行：%+v", query)
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_correction_scopes WHERE redo_requested_at IS NOT NULL OR run_id IS NOT NULL`)
	f.programClock.advance(t, time.Minute)
	requireRedoDone(t, f.curationFixture, run.ID, "corrections", "judgement")
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_pending_items WHERE id=$1`, item)
	requireNoRedoQueue(t, f.curationFixture, run.ID)
}

func testRedoRunSkipQuery(t *testing.T) {
	f := newRedoStageFixture(t, 1, nil, nil)
	f.configure(t, &f.admin)
	run := f.startCorrections(t, apicontract.RedoKeepSettled)
	item := f.identityJudgement(t, f.releases[0], "resolved", "undetermined")
	f.finishCorrection(t)
	judge := waitRedoProgress(t, f.curationFixture, run.ID, "running", "judgement", nil)
	requireRedoStages(t, judge, "done", "done", "skipped", "running")
	if !redoRemaining(judge, 1) || !slices.Equal(judge.Skipped, []string{"query"}) {
		t.Fatalf("跳过查询后应判断一项：%+v", judge)
	}
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_work_states WHERE redo_requested_at IS NOT NULL`)
	f.finishJudgement(t, item)
	requireRedoDone(t, f.curationFixture, run.ID, "query")
}

// 名字核对要查 MusicBrainz。来源停用时它们留在队列里，重做的判断阶段不等它们；重新启用后照常领取。
func testRedoRunNamesWithoutSource(t *testing.T, mode string) {
	f := newRedoStageFixture(t, 1, nil, nil)
	f.configure(t, &f.admin)
	run := f.startCorrections(t, mode)
	status, resolution := "resolved", "undetermined"
	if mode == apicontract.RedoSettled {
		status, resolution = "waiting_model", ""
	}
	item := f.judgement(t, f.releases[0], status, resolution)
	f.finishCorrection(t)
	requireRedoDone(t, f.curationFixture, run.ID, "query")
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='waiting_model'`, item)
	f.musicBrainz(t, true)
	f.finishJudgement(t, item)
}

func testRedoRunModelWait(t *testing.T) {
	clock := newProgramClock()
	f := newRedoStageFixture(t, 1, nil, clock)
	f.configure(t, &f.admin)
	const limit = 30000
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]any{"daily_token_limit": limit, "model_concurrency": 1})
	requireCurationOK(t, f.writer.AddModelUsage(t.Context(), clock.options().Now(), limit, 0, 0, 0))
	run := f.startCorrections(t, apicontract.RedoKeepSettled)
	item := f.identityJudgement(t, f.releases[0], "resolved", "undetermined")
	waitRedoProgress(t, f.curationFixture, run.ID, "running", "corrections", redoReason("已达到每日模型用量上限"))
	requireCurationRuleRequestCount(t, f.schedulerFixture, 0)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_pending_items WHERE evidence#>>'{redo,run}'=$1`, run.ID)

	clock.now.Store(curation.NextBudgetDay(clock.options().Now()).UnixNano())
	req := f.next(t, false)
	correction := correctionRequestItems(t, req, 1)[0]
	req.answerFill(t, correction)

	waitRedoProgress(t, f.curationFixture, run.ID, "running", "judgement", nil)
	req = f.nextAfterPatrol(t)
	requireCurationRuleItems(t, req, item)
	req.fail <- schedulerHTTPFailure{status: http.StatusServiceUnavailable, retryAfter: "600"}
	retryAt := clock.options().Now().Add(10 * time.Minute)
	modelStatus := requireCurationRulePause(t, f.schedulerFixture, "temporary", &retryAt)
	if modelStatus.ReasonDetail == nil || *modelStatus.ReasonDetail == "" {
		t.Fatal("模型临时故障没有原因")
	}
	current := waitRedoProgress(t, f.curationFixture, run.ID, "running", "judgement", redoReason(*modelStatus.ReasonDetail))
	if !redoRemaining(current, 1) {
		t.Fatalf("临时故障期间应保留判断：%+v", current)
	}
	modelRequests := f.requestCount.Load()
	clock.now.Store(retryAt.Add(-time.Second).UnixNano())
	requireCurationRuleRequestCount(t, f.schedulerFixture, modelRequests)
	clock.now.Store(retryAt.UnixNano())
	req = f.nextAfterPatrol(t)
	requireCurationRuleItems(t, req, item)
	req.answerItems(t, curation.VerificationInput{ItemID: item, Verdict: "undetermined", Reason: "恢复后仍没有依据"})
	modelWaitResolution(t, f.schedulerFixture, item, "kept")
	requireRedoDone(t, f.curationFixture, run.ID, "query")
}

func testRedoRunCancelCorrections(t *testing.T) {
	f := newRedoStageFixture(t, 2, nil, nil)
	f.configure(t, &f.admin)
	run := f.startCorrections(t, apicontract.RedoKeepSettled)
	claim, item := f.claimCorrection(t)
	release := item.Releases[0]
	field := curation.FillField{Target: release.ID, Field: "year", Value: "2024",
		Source: curation.FillCitation{File: release.Files[0].ID, Tag: "COMMENT", Quote: "2024"}}
	if check := curation.CheckFillFields(item, []curation.FillField{field})[0]; !check.Accepted || !check.Different {
		t.Fatalf("合成修正应补上扫描中缺失的年份：%+v", check)
	}
	canceled := cancelRedoRun(t, f.curationFixture, run.ID)
	requireRedoStages(t, canceled, "done", "running", "pending", "pending")
	requireNoRedoQueue(t, f.curationFixture, run.ID)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE run_id=$1`, claim)
	completeCorrection(t, f.curationFixture, claim, f.batch(t, "model"), item, field)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND field='year' AND value=$2`, field.Target, field.Value)
	ready, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
	requireCurationOK(t, err)
	if len(ready) != 0 {
		t.Fatalf("取消后仍可重复领取修正：%+v", ready)
	}
}

func testRedoRunCancelQuery(t *testing.T) {
	outbound := make(chan string, 8)
	resume := make(chan struct{})
	var releaseResponse sync.Once
	t.Cleanup(func() { releaseResponse.Do(func() { close(resume) }) })
	beforeQuery := func(r *http.Request) {
		if query := r.URL.Query().Get("query"); r.URL.Path == "/mb/release" && strings.Contains(query, "barcode:") {
			select {
			case outbound <- query:
			case <-r.Context().Done():
				return
			}
			select {
			case <-resume:
			case <-r.Context().Done():
				return
			}
		}
	}
	f := newRedoStageFixture(t, 2, beforeQuery, nil)
	f.configure(t, &f.admin)
	run := f.startCorrections(t, apicontract.RedoKeepSettled)
	f.musicBrainz(t, true)
	f.finishCorrection(t)
	f.finishCorrection(t)
	query := waitRedoProgress(t, f.curationFixture, run.ID, "running", "query", nil)
	if !redoRemaining(query, 2) {
		t.Fatalf("取消前应排入两张发行：%+v", query)
	}

	// 发出一条程序整理时钟信号，等替身确认实际出站再取消。
	clock := f.programClock
	clock.tick <- time.Unix(0, clock.now.Add(int64(time.Minute)))
	var requested string
	select {
	case requested = <-outbound:
	case <-time.After(10 * time.Second):
		t.Fatal("重查未到达 MusicBrainz 替身")
	}
	var index int
	switch {
	case strings.Contains(requested, "123456789011"):
		index = 0
	case strings.Contains(requested, "123456789012"):
		index = 1
	default:
		t.Fatalf("MusicBrainz 请求的条码不属于合成发行：%q", requested)
	}
	inFlight, waiting := f.releases[index], f.releases[1-index]
	before := b3WorkState(t, f.application, "release", inFlight)
	cancelRedoRun(t, f.curationFixture, run.ID)
	requireNoRedoQueue(t, f.curationFixture, run.ID)
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_work_states WHERE subject='release'
		AND target_id IN ($1,$2) AND manual_requested_at IS NULL AND NOT needs_work AND NOT result ? 'full_requery'`, inFlight, waiting)
	releaseResponse.Do(func() { close(resume) })
	clock.wait(t)

	after := b3WorkState(t, f.application, "release", inFlight)
	if !after.UpdatedAt.After(before.UpdatedAt) || after.ManualRequestedAt != nil || after.RedoRequestedAt != nil {
		t.Fatalf("取消后的在途查询应写回一次，之前 %+v，之后 %+v", before, after)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND checked_at=$2`, inFlight, clock.options().Now())
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND checked_at=$2`, waiting, clock.options().Now())
	f.programClock.advance(t, time.Minute)
	select {
	case request := <-outbound:
		t.Fatalf("取消后的查询被再次领取：%s", request)
	default:
	}
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_work_states WHERE subject='release'
		AND target_id IN ($1,$2) AND NOT needs_work AND manual_requested_at IS NULL AND redo_requested_at IS NULL`, inFlight, waiting)
}

func testRedoRunCancelJudgement(t *testing.T) {
	f := newRedoStageFixture(t, 2, nil, nil)
	f.configure(t, &f.admin)
	run := f.startCorrections(t, apicontract.RedoSettled)
	inFlight := f.identityJudgement(t, f.releases[0], "waiting_model", "")
	settled := f.judgement(t, f.releases[1], "resolved", "kept")
	for range f.releases {
		f.finishCorrection(t)
	}
	judge := waitRedoProgress(t, f.curationFixture, run.ID, "running", "judgement", nil)
	if !redoRemaining(judge, 1) {
		t.Fatalf("应只等待本轮待判断的一项：%+v", judge)
	}
	claimed := f.claimJudgement(t, inFlight, "verify")
	cancelRedoRun(t, f.curationFixture, run.ID)
	requireNoRedoQueue(t, f.curationFixture, run.ID)
	modelWaitResolution(t, f.schedulerFixture, settled, "kept")
	requireCurationOK(t, f.writer.FinishModelItem(t.Context(), claimed, claimed.ConversationID, "kept"))
	modelWaitResolution(t, f.schedulerFixture, inFlight, "kept")
}

func testRedoRunRestart(t *testing.T) {
	f := newRedoStageFixture(t, 1, nil, nil)
	f.configure(t, &f.admin)
	run := f.startCorrections(t, apicontract.RedoSettled)
	original := redoProgress(t, f.curationFixture)
	app := f.application
	app.shutdown()
	requireCurationOK(t, app.app.WaitForCurationProgram(t.Context()))

	// 新进程从同一隔离库读活动记录和目录标记，不重新提交启动请求。
	ctx, stop := context.WithCancel(t.Context())
	settings := config.Server{DataDirectory: app.dataDirectory, InsightsDisabled: true}
	restarted := New(ctx, settings, app.database, testFrontend(), slog.New(slog.NewTextHandler(io.Discard, nil)),
		withPausedScanTimers, func(o *options) {
			o.pauseCatalogMaintenance = true
			o.disableProgram = true
			o.disableModel = true
		})
	t.Cleanup(func() {
		stop()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, join := range []func(context.Context) error{restarted.WaitForScanScheduler, restarted.WaitForScans,
			restarted.WaitForCurationProgram, restarted.WaitForCatalogMaintenance, restarted.WaitForZones, restarted.ShutdownSteward} {
			if err := join(ctx); err != nil {
				t.Error(err)
			}
		}
	})
	app.handler = restarted.Handler()
	if got := redoProgress(t, f.curationFixture); !reflect.DeepEqual(got, original) {
		t.Fatalf("重启前的进度 %+v，重启后的进度 %+v", original, got)
	}
	f.finishCorrection(t)
	requireRedoDone(t, f.curationFixture, run.ID, "query")
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_redo_runs`)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_recheck_receipts WHERE scope='redo/start/redo_settled'`)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM scan_runs WHERE scan_mode='full'`)
}
