package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLCurationRecheckAndShelvedRound2(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	shelved, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "合成搁置专辑", artist: "合成乐队", tracks: []string{"present"}})
	matched, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "合成已匹配专辑", artist: "合成乐队", tracks: []string{"present"}})
	hidden, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "合成不可见专辑", artist: "合成乐队", tracks: []string{"missing"}})
	mustExec(t, app, `UPDATE releases SET catalog_number='SYN-SHELVED' WHERE id IN ($1,$2)`, f.a, shelved)
	refreshFixtureLayers(t, app, f.a, shelved)
	for _, row := range []struct{ id, status string }{
		{f.a, "conflict"}, {f.b, "unmatched"}, {shelved, "done"}, {matched, "matched"}, {hidden, "conflict"},
	} {
		mustExec(t, app, `INSERT INTO curation_work_states(subject,target_id,rule_version,match_rule_version,input_digest,status,needs_work,next_attempt_at)
			VALUES('release',$1,$2,$2,'synthetic',$3,false,now()+interval '1 day')`, row.id, program.MatchRuleVersion, row.status)
	}
	unidentified, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "合成识别不足专辑", artist: "合成乐队", tracks: []string{"present"}})
	pureDone, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "合成已结束专辑", artist: "合成乐队", tracks: []string{"present"}})
	mustExec(t, app, `INSERT INTO curation_work_states(subject,target_id,rule_version,match_rule_version,input_digest,status,needs_work,next_attempt_at)
		SELECT 'release',id,$3,$3,'synthetic','done',false,now()+interval '1 day' FROM releases WHERE id IN ($1,$2)`,
		unidentified, pureDone, program.MatchRuleVersion)
	seedUnidentifiedMetadataIssue(t, app, unidentified)
	at := time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC)
	seed := func(target, route string, when time.Time) string {
		t.Helper()
		requireCurationOK(t, curation.UpsertPendingItem(t.Context(), app.database, curation.PendingItem{
			TargetID: target, Kind: "release_match", RuleVersion: program.StoredRuleVersion,
			InputDigest: "synthetic", Evidence: json.RawMessage(`{}`), Route: route,
		}))
		id := programString(t, app, `SELECT id FROM curation_pending_items WHERE target_id=$1`, target)
		mustExec(t, app, `UPDATE curation_pending_items SET status='shelved',model_stop_code='no_result',shelved_reason='模型没给出结果',
			empty_count=3,attempts=2,next_attempt_at=now()+interval '1 day',updated_at=$2 WHERE id=$1`, id, when)
		return id
	}
	first := seed(shelved, "lookup", at)
	second := seed(f.a, "select", at.Add(-time.Hour))
	seed(hidden, "select", at.Add(time.Hour))

	member := app.createUser(t, "user")
	for _, id := range []string{f.a, shelved, unidentified, pureDone, matched, hidden} {
		path := curationBase + "/releases/" + id
		want := http.StatusAccepted
		switch id {
		case matched, pureDone:
			want = http.StatusConflict
		case hidden:
			want = http.StatusNotFound
		}
		if r := app.request(t, http.MethodPost, path+"/recheck", nil, &f.admin, nil); r.Code != want {
			t.Errorf("单张重查 %s HTTP %d，期望 %d，响应 %s", id, r.Code, want, r.Body)
		}
		if id != hidden {
			var dto struct {
				Recheckable *bool `json:"recheckable"`
			}
			getJSON(t, app, &f.admin, path+"/match-results", &dto)
			if dto.Recheckable == nil || *dto.Recheckable != (want == http.StatusAccepted) {
				t.Errorf("发行 %s 的可重查标记实际 %+v，期望 %t", id, dto, want == http.StatusAccepted)
			}
		}
	}
	var progress curation.Progress
	getJSON(t, app, &f.admin, curationBase+"/progress", &progress)
	if progress.Releases.Recheckable != 4 {
		t.Errorf("可重查发行数 %d，期望 4", progress.Releases.Recheckable)
	}

	var listing struct {
		Items []struct {
			ID, Title, Artist, Reason string
			ReleaseID                 string    `json:"release_id"`
			ShelvedAt                 time.Time `json:"shelved_at"`
		}
		Pagination struct{ Total int }
	}
	getJSON(t, app, &f.admin, curationBase+"/shelved?page=1&page_size=1", &listing)
	if len(listing.Items) != 1 || listing.Pagination.Total != 2 {
		t.Errorf("搁置分页应只统计两条可见项，实际 %+v", listing)
	}
	if len(listing.Items) == 1 {
		row := listing.Items[0]
		if row.ID != first || row.ReleaseID != shelved || row.Title != "合成搁置专辑" || row.Artist != "合成乐队" || row.Reason != "no_result" || !row.ShelvedAt.Equal(at) {
			t.Errorf("最新可见搁置项应带专辑、艺人、原因和时间，实际 %+v", row)
		}
	}
	if r := app.request(t, http.MethodGet, curationBase+"/shelved", nil, &member, nil); r.Code != http.StatusForbidden {
		t.Errorf("成员读取搁置列表 HTTP %d，期望 403", r.Code)
	}

	post := func(path, key string, actor *integrationTestUser, status, count int) {
		t.Helper()
		r := app.request(t, http.MethodPost, curationBase+path, nil, actor, map[string]string{"Idempotency-Key": key})
		if r.Code != status {
			t.Fatalf("%s HTTP %d，期望 %d，响应 %s", path, r.Code, status, r.Body)
		}
		if status == http.StatusOK {
			var dto struct{ Count *int }
			requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &dto))
			if dto.Count == nil || *dto.Count != count {
				t.Errorf("%s 期望排队 %d，响应 %s", path, count, r.Body)
			}
		}
	}
	post("/recheck", uuid.New(), &member, http.StatusForbidden, 0)
	post("/recheck", "", &f.admin, http.StatusBadRequest, 0)
	key := uuid.New()
	post("/recheck", key, &f.admin, http.StatusOK, 4)
	for _, id := range []string{f.a, f.b, shelved, unidentified} {
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_work_states WHERE target_id=$1 AND needs_work AND manual_requested_at IS NOT NULL AND next_attempt_at<=now()`, id)
	}
	for _, id := range []string{matched, hidden, pureDone} {
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_work_states WHERE target_id=$1 AND NOT needs_work AND manual_requested_at IS NULL AND next_attempt_at>now()`, id)
	}
	mustExec(t, app, `UPDATE curation_work_states SET needs_work=false,manual_requested_at=NULL WHERE target_id=$1`, f.a)
	post("/recheck", key, &f.admin, http.StatusOK, 4)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_work_states WHERE target_id=$1 AND NOT needs_work AND manual_requested_at IS NULL`, f.a)
	post("/shelved/retry", key, &f.admin, http.StatusConflict, 0)

	single := "/shelved/" + first + "/retry"
	post(single, uuid.New(), &f.admin, http.StatusOK, 1)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='waiting_route' AND route='lookup'
		AND empty_count=0 AND attempts=0 AND next_attempt_at IS NULL AND model_stop_code IS NULL AND shelved_reason IS NULL`, first)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='shelved'`, second)
	post("/shelved/retry", uuid.New(), &f.admin, http.StatusOK, 1)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='waiting_model' AND empty_count=0 AND next_attempt_at IS NULL`, second)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE target_id=$1 AND status='shelved'`, hidden)
}

func TestPostgreSQLCurationSourceKeyRestoresFingerprintRound2(t *testing.T) {
	var acoust atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/lookup":
			if form := b3LookupForm(t, r); form.Get("fingerprint") == "" {
				t.Error("声纹查询缺少合成音频指纹")
			}
			acoust.Add(1)
			io.WriteString(w, `{"status":"ok","results":[]}`)
		case "/mb/release":
			io.WriteString(w, `{"count":0,"releases":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	app, clock, admin := b3ProgramApp(t, b3RealFingerprinter(t), server)
	clock.now.Store(time.Now().UTC().Add(time.Hour).UnixNano())
	release, tracks := b3ReleaseTracks(t, app, b3Root(t, app), "合成未收录专辑", "合成未收录艺人", 2)
	for i, tone := range []string{b3LowTone, b3HighTone} {
		file := tracks[i] + ".flac"
		b3GenerateAudio(t, filepath.Join(app.allowedRoot, file), tone)
		b3TrackSnapshot(t, app, tracks[i], file, []float64{12, 16}[i])
	}

	b3SetHTTPKey(t, app, &admin, "user", b3UserKey)
	b3Enable(t, app, admin)
	clock.advance(t, time.Minute)
	first := b3WorkState(t, app, "release", release)
	if first.Status != "unmatched" || first.NextAttemptAt == nil || acoust.Load() != 0 {
		t.Fatalf("缺应用密钥时应按名称走完并跳过声纹，状态 %+v，声纹请求 %d", first, acoust.Load())
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND result->'skipped_sources'->>'acoustid'='fingerprint'`, release)

	var progress curation.Progress
	getJSON(t, app, &admin, curationBase+"/progress", &progress)
	q := progress.Queues[4]
	if q.ID != "fingerprint" || q.State != "disabled" || q.InactiveReason == nil || *q.InactiveReason != "key_missing" ||
		q.Source == nil || *q.Source != "acoustid" || q.MissingKey != "application" || q.ETASeconds != nil {
		t.Errorf("声纹进度应返回 AcoustID 缺应用密钥，实际 %+v", q)
	}

	b3SetHTTPKey(t, app, &admin, "application", b3AppKey)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND needs_work AND next_attempt_at<=now()`, release)
	clock.advance(t, time.Minute)
	after := b3WorkState(t, app, "release", release)
	if after.Generation != first.Generation+1 || acoust.Load() != 2 {
		t.Errorf("补齐密钥后应在定期重查前补查两首，代次 %d -> %d，声纹请求 %d", first.Generation, after.Generation, acoust.Load())
	}
	progress = curation.Progress{}
	getJSON(t, app, &admin, curationBase+"/progress", &progress)
	if progress.Queues[4].State == "disabled" || progress.Queues[4].InactiveReason != nil {
		t.Errorf("声纹来源恢复后应清除停用原因，实际 %+v", progress.Queues[4])
	}
}
