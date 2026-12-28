package app

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLRequeryAllPlugins(t *testing.T) {
	f := newIdentificationFixture(t, "group-a")
	app := f.integrationTestApplication
	matched, _ := f.release(t, identTitle, false)
	unmatched, _ := f.release(t, "合成未收录专辑", false)
	manual, _ := f.release(t, "合成人工指定专辑", false)
	steward, _ := f.release(t, "合成管家指定专辑", false)
	f.run(t)
	f.result(t, matched, identFirst, "matched")
	f.result(t, unmatched, identFirst, "unmatched")

	// 复制实际插件匹配行的归属，构造两个受保护的来源结论。
	for _, entry := range []struct{ release, origin string }{
		{manual, `jsonb_build_object('source','curation','confirmed_by',$3::uuid::text)`},
		{steward, `jsonb_build_object('source','curation','provider','steward','actor',$3::uuid::text)`},
	} {
		op := uuid.New()
		mustExec(t, app, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
			expected_revision,result_revision,before_state,after_state,response,request_id,origin)
			VALUES($1,$3,'external_link','release',$2,$1,'synthetic',1,2,'{}','{}','{}','synthetic',`+entry.origin+`)`,
			op, entry.release, f.admin.id)
		mustExec(t, app, `UPDATE curation_release_match_results SET status='matched',match_operation_id=$3 WHERE release_id=$1 AND source=$2`, entry.release, identFirst, op)
		mustExec(t, app, `INSERT INTO external_links(id,object_type,object_id,source,external_id,method,confidence,operation_id)
			SELECT $1,object_type,$2,source,external_id,method,confidence,$3 FROM external_links WHERE object_id=$4 AND source=$5`,
			uuid.New(), entry.release, op, matched, identFirst)
	}

	writer := curation.NewWriter(app.database, app.dataDirectory, nil)
	counts, err := writer.RequeryCounts(t.Context())
	requireCurationOK(t, err)
	if counts.All != 2 || counts.Excluded != 2 || counts.Unsettled != 1 {
		t.Fatalf("插件重查范围 = %+v，期望 all=2 excluded=2 unsettled=1", counts)
	}
	f.enable(t, "musicbrainz", true)
	counts, err = writer.RequeryCounts(t.Context())
	requireCurationOK(t, err)
	if counts.All != 4 || counts.Excluded != 0 {
		t.Fatalf("同一发行的 MB 和插件工作应只算一次：%+v", counts)
	}
	f.enable(t, "musicbrainz", false)

	// 换一张候选发行，仍由真实插件路由匹配合成曲表。
	f.mock.mu.Lock()
	f.mock.groups = []string{"group-new"}
	f.mock.albumOffset = 1
	f.mock.calls = nil
	f.mock.mu.Unlock()
	// 模拟插件 HTTP 响应已经过期，保留数据库里的原匹配、快照和查询结论。
	cacheDirs, err := filepath.Glob(filepath.Join(app.dataDirectory, "sources", "cache", identFirst+".*"))
	requireCurationOK(t, err)
	if len(cacheDirs) == 0 {
		t.Fatal("未生成插件 HTTP 缓存夹具")
	}
	for _, dir := range cacheDirs {
		requireCurationOK(t, os.RemoveAll(dir))
	}
	requireStewardAPIStatus(t, app.request(t, http.MethodPost, curationBase+"/requery", map[string]string{"scope": "all"},
		&f.admin, idempotencyHeader(uuid.New())), http.StatusOK)
	f.count(t, 2, `SELECT count(*) FROM curation_work_states WHERE subject='plugin_release'
		AND target_id IN ($1,$2) AND redo_requested_at IS NOT NULL`, matched, unmatched)
	f.count(t, 0, `SELECT count(*) FROM curation_work_states WHERE subject='plugin_release'
		AND target_id IN ($1,$2) AND redo_requested_at IS NOT NULL`, manual, steward)
	f.run(t)
	f.mock.mu.Lock()
	calls := slices.Clone(f.mock.calls)
	f.mock.mu.Unlock()
	if len(calls) < 2 {
		t.Fatalf("匹配与未匹配的发行都应重新调用插件：%v", calls)
	}
	r := f.result(t, matched, identFirst, "conflict")
	if r.Reason != "requery_disagrees" || !slices.Contains(r.Conflicts, "requery_disagrees") {
		t.Fatalf("重查换版应报告 requery_disagrees：%+v", r)
	}
	f.count(t, 3, `SELECT count(*) FROM external_links WHERE object_type='release' AND source=$1
		AND object_id IN ($2,$3,$4) AND external_id='album-1'`, identFirst, matched, manual, steward)
	f.count(t, 0, `SELECT count(*) FROM curation_work_states WHERE redo_requested_at IS NOT NULL`)
	f.result(t, unmatched, identFirst, "unmatched")
}

func TestPostgreSQLRequeryAllPluginsKeepSettled(t *testing.T) {
	for _, mbMatched := range []bool{false, true} {
		name := "等待插件未匹配和冲突"
		if mbMatched {
			name = "MB已匹配时不重问插件"
		}
		t.Run(name, func(t *testing.T) {
			p := newIdentificationFixture(t, "group-a")
			app := p.integrationTestApplication
			p.clock.now.Store(time.Now().UnixNano())
			f := &curationFixture{operationsEnvironment: &operationsEnvironment{groupEnvironment: &groupEnvironment{
				application: app, admin: p.admin, rootID: p.root,
			}}, writer: curation.NewWriter(app.database, app.dataDirectory, nil)}
			albums := []string{"合成未收录", "合成有冲突"}
			if mbMatched {
				p.enable(t, "musicbrainz", true)
				albums = []string{"潮线以北"}
			}
			for i, album := range albums {
				for j, song := range []string{"潮汐信箱", "细雨码头"} {
					tags := []string{"ALBUM=" + album, "ARTIST=纸屿", "ALBUMARTIST=纸屿", "TITLE=" + song, "TRACKNUMBER=" + []string{"1", "2"}[j]}
					if mbMatched {
						tags = append(tags, "MUSICBRAINZ_ALBUMID=30000000-0000-4000-8000-000000000001")
					}
					writeFreshRedoTrack(t, filepath.Join(app.allowedRoot, redoAlbumDirectory(i), []string{"01.flac", "02.flac"}[j]),
						byte(91+i*2+j), []int{180, 192}[j], tags...)
				}
			}
			scanAndConfirmCuration(t, app, &p.admin)
			var finished time.Time
			requireCurationOK(t, app.database.QueryRowContext(t.Context(), `SELECT max(finished_at) FROM scan_runs`).Scan(&finished))
			// 首轮整理停在首次扫描的终态时间，下一次扫描必须等自己的一轮整理。
			p.clock.now.Store(finished.UnixNano())
			p.clock.advance(t, 0)
			for i := range albums {
				id := programString(t, app, `SELECT id FROM releases WHERE relative_directory=$1`, redoAlbumDirectory(i))
				if mbMatched {
					p.result(t, id, "musicbrainz", "matched")
				}
				p.result(t, id, identFirst, "unmatched")
				if !mbMatched && i == 1 {
					mustExec(t, app, `UPDATE curation_release_match_results SET status='conflict',reason='different_release_groups'
						WHERE release_id=$1 AND source=$2`, id, identFirst)
				}
			}
			p.mock.mu.Lock()
			p.mock.calls = nil
			p.mock.mu.Unlock()
			const conclusions = `SELECT string_agg(concat_ws('/',source,status,checked_at,match_operation_id),',' ORDER BY source) FROM curation_release_match_results`
			before := programString(t, app, conclusions)
			// 登记之后可能马上处理完，所以记下重做期间登记过的每一行。
			mustExec(t, app, `CREATE TABLE redo_marks(subject text,target_id uuid)`)
			mustExec(t, app, `CREATE FUNCTION mark_redo() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
				INSERT INTO redo_marks VALUES(NEW.subject,NEW.target_id); RETURN NEW; END $$`)
			mustExec(t, app, `CREATE TRIGGER mark_redo BEFORE INSERT OR UPDATE ON curation_work_states FOR EACH ROW
				WHEN (NEW.redo_requested_at IS NOT NULL) EXECUTE FUNCTION mark_redo()`)
			run := startRedoRun(t, f, apicontract.RedoKeepSettled, uuid.New())
			if status := waitForScanToFinish(t, app, redoScanID(t, f, run)); status != "succeeded" {
				t.Fatalf("重扫状态 = %s，期望 succeeded", status)
			}
			waitRedoProgress(t, f, run.ID, "running", "scan", redoReason("等待程序整理完成一轮"))
			var finishedRedo time.Time
			requireCurationOK(t, app.database.QueryRowContext(t.Context(), `SELECT finished_at FROM scan_runs WHERE id=$1`, redoScanID(t, f, run)).Scan(&finishedRedo))
			p.clock.now.Store(finishedRedo.UnixNano())
			p.clock.advance(t, time.Second)
			if mbMatched {
				requireRedoDone(t, f, run.ID, "corrections", "judgement")
				p.count(t, 0, `SELECT count(*) FROM redo_marks`)
				p.wantCalls(t)
				if after := programString(t, app, conclusions); after != before {
					t.Errorf("已认出的专辑不应改动任何来源的结论：%s → %s", before, after)
				}
				return
			}
			waitRedoProgress(t, f, run.ID, "running", "query", func(current *apicontract.RedoRun) bool {
				return redoRemaining(current, len(albums))
			})
			p.count(t, len(albums), `SELECT count(*) FROM curation_work_states WHERE subject='plugin_release' AND redo_requested_at IS NOT NULL`)
			p.count(t, 0, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND redo_requested_at IS NOT NULL`)
			p.run(t)
			requireRedoDone(t, f, run.ID, "corrections", "judgement")
			p.count(t, len(albums), `SELECT count(DISTINCT target_id) FROM redo_marks WHERE subject='plugin_release'`)
			p.count(t, 0, `SELECT count(*) FROM curation_work_states WHERE redo_requested_at IS NOT NULL`)
		})
	}
}
