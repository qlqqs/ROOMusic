package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const slotScanArtist = "A / B, C & D"

func seedSlotArtists(t *testing.T, f *curationFixture) (string, string) {
	t.Helper()
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "合成艺人目录", "合成曲目")
	scan := uuid.New()
	mustExec(t, f.application, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, scan)
	mustExec(t, f.application, `UPDATE tracks SET artist=$2 WHERE id=$1`, track, slotScanArtist)
	mustExec(t, f.application, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES($1,$2,'artist','tag',false,'A feat. B, C & D')`, track, scan)
	publishSearch(t, f.application)
	projectCorrections(t, f.application, release)
	return release, track
}

func slotArtistFields(file string, names ...string) []curation.FillField {
	var fields []curation.FillField
	for _, n := range names {
		fields = append(fields, curation.FillField{Target: file, Field: "artist", Value: n, Source: curation.FillCitation{File: file, Tag: "artist", Quote: n}})
	}
	return fields
}

func requireSlotArtistNames(t *testing.T, f *curationFixture, track, want string) {
	t.Helper()
	got := programString(t, f.application, `SELECT coalesce(string_agg(n.spelling,' | ' ORDER BY c.position),'')
		FROM artist_effective_credits c JOIN artist_names n ON n.id=c.name_id WHERE c.track_id=$1 AND c.role='track_artist'`, track)
	if got != want {
		t.Fatalf("有效曲目艺人 %q，期望 %q", got, want)
	}
}

func TestPostgreSQLCorrectionSlotArtistRounds(t *testing.T) {
	for _, tc := range []struct {
		name, decision, disposition, names string
		reconcile                          model.CorrectionReconcile
	}{
		{"保留", "keep", "keep", "A | B | C | D", model.CorrectionReconcile{Kept: 1}},
		{"撤回", "scan", "scan", "A | B, C & D", model.CorrectionReconcile{Reverted: 1}},
		{"缺答", "", "keep", "A | B | C | D", model.CorrectionReconcile{Defaulted: 1}},
		{"新值", "", "new", "A", model.CorrectionReconcile{Changed: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSchedulerFixture(t, WithCurationModel(false, model.Options{}))
			f.configure(t, &f.admin)
			f.enable(t)
			release, track := seedSlotArtists(t, f.curationFixture)
			run, item := claimCorrection(t, f.writer)
			respond := func(names ...string) func(schedulerRequest) {
				return func(q schedulerRequest) {
					m := correctionRequestItems(t, q, 1)[0]
					var cells []string
					if len(names) > 0 {
						cells = []string{"f1.artist"}
					}
					raw := answerJSON(t, map[string]any{"items": []any{answerRow(m, fillTestStatus(m, cells...), slotArtistFields("f1", names...)...)}})
					q.reply <- q.frame(t, map[string]string{"content": string(raw)}, "stop")
				}
			}
			write := func(row model.CorrectionRow) {
				t.Helper()
				requireCurationOK(t, f.writer.CompleteCorrection(t.Context(), run, f.batch(t, "model"), f.admin.id, "test-main", item, row.Checks, row.Slots))
			}
			write(runSlotModel(t, f, item, respond("A", "B", "C", "D")))
			owner := correctionScopeOperation(t, f.curationFixture, item)
			requireSlotArtistNames(t, f.curationFixture, track, "A | B | C | D")
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM local_credit_parts WHERE target_id=$1 AND operation_id=$2 AND parts='["A","B","C","D"]'`, track, owner)
			run, item = claimCorrectionAgain(t, f.curationFixture, release, item)
			key := curation.FillSlot{Target: item.Releases[0].Files[0].ID, Field: "artist"}
			if len(item.Previous[key]) != 4 {
				t.Fatalf("领取第二轮时缺少上一轮的四人署名：%+v", item.Previous)
			}
			var row model.CorrectionRow
			if tc.disposition == "new" {
				row = runSlotModel(t, f, item, respond("A"))
			} else {
				row = runSlotModel(t, f, item, respond(), func(q schedulerRequest) {
					choices := map[string]string{}
					if tc.decision != "" {
						choices["c1"] = tc.decision
					}
					raw := answerJSON(t, map[string]any{"decisions": choices})
					q.reply <- q.frame(t, map[string]string{"content": string(raw)}, "stop")
				})
			}
			if row.Slots[key] != tc.disposition || row.Reconcile != tc.reconcile {
				t.Fatalf("处置 %s，计数 %+v", row.Slots[key], row.Reconcile)
			}
			write(row)
			requireSlotArtistNames(t, f.curationFixture, track, tc.names)
			current := correctionScopeOperation(t, f.curationFixture, item)
			if tc.disposition == "scan" {
				if current != "" {
					t.Errorf("恢复扫描值后仍有模型操作 %s", current)
				}
				b3RequireCount(t, f.application, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND artist=$2`, track, slotScanArtist)
			} else {
				if current == owner || !uuid.Valid(current) {
					t.Fatalf("拆分归属仍为首轮 %q，本轮 %q", owner, current)
				}
				n := 0
				if tc.disposition == "keep" {
					n = 4
					b3RequireCount(t, f.application, 1, `SELECT count(*) FROM local_credit_parts WHERE target_id=$1 AND operation_id=$2 AND parts='["A","B","C","D"]'`, track, current)
				} else {
					b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_values WHERE track_id=$1 AND operation_id=$2 AND field='artist' AND value='A' AND NOT unverified`, track, current)
					b3RequireCount(t, f.application, 0, `SELECT count(*) FROM local_credit_parts WHERE target_id=$1 AND operation_id=$2`, track, current)
				}
				b3RequireCount(t, f.application, n, `SELECT count(*) FROM curation_correction_scopes s,jsonb_array_elements(s.result) c WHERE s.directory_key=$1 AND c->>'field'='artist' AND (c->>'carried')::boolean`, item.ID)
			}
		})
	}
}

func TestPostgreSQLCorrectionSlotRejectionWindow(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	seedCorrectionGateHistory(t, f, f.b, 3, 1)
	// 正常项一拒两过；混入的五行被拒和一行通过均不应改变 1/3。
	raw := json.RawMessage(`[{"accepted":false,"carried":true},{"accepted":false,"carried":true},{"accepted":true,"carried":true},
		{"accepted":false,"reason":"missing_status"},{"accepted":false,"reason":"missing_value"},{"accepted":false,"reason":"status_conflict"}]`)
	mustExec(t, f.application, `UPDATE curation_correction_scopes SET result=result||$1::jsonb WHERE directory_key='gate-history'`, raw)
	got := correctionProgress(t, f).RejectionRate
	if got == nil || *got != 1.0/3 {
		t.Fatalf("含沿用与答题卡错误时拒绝率 %v，期望 1/3", got)
	}
}

func claimCorrection(t *testing.T, w *curation.Writer) (string, curation.FillItem) {
	t.Helper()
	claims, err := w.ReadyCorrections(t.Context(), time.Now(), nil)
	requireCurationOK(t, err)
	if len(claims) != 1 {
		t.Fatalf("期望一个可领范围，实际 %+v", claims)
	}
	run := uuid.New()
	items, err := w.ClaimCorrections(t.Context(), run, claims)
	requireCurationOK(t, err)
	if len(items) != 1 {
		t.Fatalf("领取范围 %+v", items)
	}
	return run, items[0]
}

func completeCorrection(t *testing.T, f *curationFixture, run, batch string, item curation.FillItem, fields ...curation.FillField) {
	t.Helper()
	checks := curation.CheckFillFields(item, fields)
	requireCurationOK(t, f.writer.CompleteCorrection(t.Context(), run, batch, f.admin.id, "mock-model", item, checks))
}

func correctionPathAlbum(r curation.FillRelease) curation.FillField {
	file := r.Files[0]
	dir := path.Dir(file.Path)
	segment := strings.Count(dir, "/")
	return curation.FillField{Target: r.ID, Field: "album", Value: path.Base(dir),
		Source: curation.FillCitation{File: file.ID, Segment: &segment, Quote: path.Base(dir)}}
}

func TestPostgreSQLCorrectionScopeProjectionAndInFlightEvidence(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	a, trackA := seedCorrectionRelease(t, f.application, f.rootID, "同目录", "扫描甲")
	b, trackB := seedCorrectionRelease(t, f.application, f.rootID, "同目录", "扫描乙")
	projectCorrections(t, f.application, a, b)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting' AND cardinality(release_ids)=2`)
	batch := f.batch(t, "model")
	run, item := claimCorrection(t, f.writer)
	stale := correctionPathAlbum(item.Releases[0])
	// 只改原始文件名，提交必须重建出处才能发现变化。
	mustExec(t, f.application, `UPDATE tracks SET relative_path='同目录/新文件.flac' WHERE id=$1`, trackA)
	completeCorrection(t, f, run, batch, item, stale)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting' AND run_id IS NULL AND attempts=0 AND source_digest<>$1`, item.Digest)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_correction_values`)
	run, item = claimCorrection(t, f.writer)
	completeCorrection(t, f, run, batch, item)
	// 规则与模型状态可以变化，原始出处未变时应保留完成结果。
	mustExec(t, f.application, `UPDATE curation_model_state SET config_key='新配置', model_key='新模型' WHERE id`)
	projectCorrections(t, f.application, a, b)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE status='done' AND model='mock-model' AND source_digest=$1`, item.Digest)

	mustExec(t, f.application, `UPDATE releases SET relative_directory='新目录' WHERE id=$1`, b)
	mustExec(t, f.application, `UPDATE tracks SET relative_path='新目录/扫描乙.flac' WHERE id=$1`, trackB)
	projectCorrections(t, f.application, a, b)
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting' AND cardinality(release_ids)=1`)
	mustExec(t, f.application, `UPDATE releases SET relative_directory='同目录' WHERE id=$1`, b)
	mustExec(t, f.application, `UPDATE tracks SET relative_path='同目录/扫描乙.flac' WHERE id=$1`, trackB)
	projectCorrections(t, f.application, a, b)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE cardinality(release_ids)=2`)
	mustExec(t, f.application, `UPDATE tracks SET source_status='missing' WHERE id=$1`, trackB)
	projectCorrections(t, f.application, a, b)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids=ARRAY[$1::uuid] AND status='waiting'`, a)
	mustExec(t, f.application, `UPDATE tracks SET source_status='missing' WHERE id=$1`, trackA)
	projectCorrections(t, f.application, a)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_correction_scopes`)
}

func restartCorrectionScheduler(t *testing.T, f *curationFixture) {
	t.Helper()
	f.application.shutdown()
	requireCurationOK(t, f.application.app.WaitForCurationProgram(t.Context()))
	ctx, stop := context.WithCancel(t.Context())
	cfg := config.Server{DataDirectory: f.application.dataDirectory}
	app := New(ctx, cfg, f.application.database, testFrontend(), slog.New(slog.NewTextHandler(io.Discard, nil)), func(o *options) {
		o.pauseCatalogMaintenance = true
		o.disableProgram = true
	}, WithCurationModel(true, model.Options{PollInterval: 20 * time.Millisecond}))
	t.Cleanup(func() {
		stop()
		wait, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, join := range []func(context.Context) error{app.WaitForScanScheduler, app.WaitForScans, app.WaitForCurationProgram, app.WaitForCatalogMaintenance, app.WaitForZones, app.ShutdownSteward} {
			requireCurationOK(t, join(wait))
		}
	})
}

func TestPostgreSQLCorrectionScopeRestartRejectsOldRun(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	release, _ := seedCorrectionRelease(t, f.application, f.rootID, "重启目录", "扫描标题")
	projectCorrections(t, f.application, release)
	run, item := claimCorrection(t, f.writer)
	batch, err := f.writer.OpenBatch(t.Context(), "model")
	requireCurationOK(t, err)
	restartCorrectionScheduler(t, f)
	schedulerWait(t, "重启释放修正领取", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting' AND run_id IS NULL AND claimed_at IS NULL`) == 1
	})
	newRun, current := claimCorrection(t, f.writer)
	completeCorrection(t, f, run, batch.ID, item, correctionPathAlbum(item.Releases[0]))
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE status='in_progress' AND run_id=$1`, newRun)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_correction_values`)
	completeCorrection(t, f, newRun, f.batch(t, "model"), current, correctionPathAlbum(current.Releases[0]))
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_values WHERE value='重启目录'`)
}

func TestPostgreSQLCorrectionWritesAuthorityAndArtistProjection(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "出处专辑", "扫描专辑")
	tagRun := uuid.New()
	const originalTitle = "合成曲 (Live) [FLAC]"
	const originalArtist = "青空 feat. 白云 & 青空"
	mustExec(t, f.application, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, tagRun)
	mustExec(t, f.application, `UPDATE tracks SET title=$2,artist=$3 WHERE id=$1`, track, originalTitle, originalArtist)
	mustExec(t, f.application, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES($1,$2,'title','tag',false,$3),($1,$2,'artist','tag',false,$4)`, track, tagRun, originalTitle, originalArtist)
	manual := f.application.request(t, "PATCH", "/api/v1/releases/"+release+"/corrections", map[string]any{"expected_revision": 1, "changes": map[string]any{"year": autoIntent(2025)}}, &f.admin, map[string]string{"Idempotency-Key": uuid.New()})
	if manual.Code != 200 {
		t.Fatalf("人工修正 HTTP %d：%s", manual.Code, manual.Body)
	}
	mustExec(t, f.application, `UPDATE releases SET album_artist='合成艺人' WHERE id=$1`, release)
	mustExec(t, f.application, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES($1,$2,'album_artist','tag',false,'合成艺人')`, track, tagRun)
	mustExec(t, f.application, `UPDATE tracks SET scan_tags='{"comments":[{"key":"COMMENT","value":"2024"}]}' WHERE id=$1`, track)
	projectCorrections(t, f.application, release)
	run, item := claimCorrection(t, f.writer)
	r := item.Releases[0]
	file := r.Files[0].ID
	fields := []curation.FillField{
		correctionPathAlbum(r),
		{Target: file, Field: "title", Value: "合成曲 (Live)", Source: curation.FillCitation{File: file, Tag: "title", Quote: originalTitle}},
		{Target: release, Field: "year", Value: "2024", Source: curation.FillCitation{File: file, Tag: "COMMENT", Quote: "2024"}},
		{Target: release, Field: "album_artist", Value: "合成艺人", Source: curation.FillCitation{File: file, Tag: "album_artist", Quote: "合成艺人"}},
	}
	for _, artist := range []string{"青空", "白云", "青空"} {
		fields = append(fields, curation.FillField{Target: file, Field: "artist", Value: artist, Source: curation.FillCitation{File: file, Tag: "artist", Quote: artist}})
	}
	checks := curation.CheckFillFields(item, fields)
	for i, check := range checks {
		if !check.Accepted || check.Different != (i != 3) {
			t.Fatalf("字段 %d 应通过核对并按扫描值判断是否变化：%+v", i, check)
		}
	}
	completeCorrection(t, f, run, f.batch(t, "model"), item, fields...)
	b3RequireCount(t, f.application, 3, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND field IN ('album','title','artist')`, release)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND field='year' AND value='2024'`, release)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND field='album_artist'`, release)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM local_credit_parts WHERE target_id=$1 AND parts='["青空","白云","青空"]' AND joins='[" feat. "," & "]'`, track)
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM artist_credits WHERE track_id=$1 AND role='track_artist' AND layer='auto'`, track)

	batch := f.batch(t, "program")
	replacement := autoRequest(release, "musicbrainz", batch, map[string]any{"title": "外部专辑"})

	external, err := f.writer.Apply(t.Context(), replacement)
	requireCurationOK(t, err)
	if len(external.Written) != 1 || len(external.Skipped) != 0 {
		t.Fatalf("外部值应保存路径专辑名的对应值，实际 %+v", external)
	}
	title, err := f.writer.ApplyTrack(t.Context(), curation.TrackRequest{
		TrackID: track, ReleaseID: release, BatchID: batch, Key: uuid.New(), Source: replacement.Source,
		Fields: map[string]catalog.CorrectionIntent{"title": autoIntent("外部曲名")},
	})
	requireCurationOK(t, err)
	if len(title.Written) != 1 {
		t.Fatalf("外部曲名写入 %+v", title)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM track_external_values WHERE track_id=$1 AND operation_id=$2`, track, title.OperationID)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND title='合成曲 (Live)'`, track)
	f.undo(t, external.OperationID)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title='出处专辑' AND year=2025`, release)
}

func TestPostgreSQLCorrectionLocalAssistOnlyStructural(t *testing.T) {
	f := newCurationFixture(t)
	textOnly, track := seedCorrectionRelease(t, f.application, f.rootID, "合成艺人 - 合成专辑", "合成艺人 - 合成专辑")
	structural, unnumbered := seedCorrectionRelease(t, f.application, f.rootID, "缺曲号目录", "缺曲号发行")
	mustExec(t, f.application, `UPDATE tracks SET position=0 WHERE id=$1`, unnumbered)
	refreshFixtureLayers(t, f.application, structural)
	old := uuid.New()
	mustExec(t, f.application, `INSERT INTO curation_pending_items(id,target_type,target_id,kind,status,rule_version,input_digest,evidence)
		VALUES($1,'release',$2,'local_cleanup','waiting_model',$3,'old','{"reasons":["compound_title"]}')`, old, textOnly, program.LocalRuleVersion-1)
	projectAssist(t, f.application, textOnly, structural)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution='inputs_changed'`, old)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_pending_items WHERE target_id=$1 AND kind='local_cleanup' AND status<>'resolved'`, textOnly)
	p := assistItem(t, f.application, structural)
	if p.RuleVersion != program.LocalRuleVersion || !strings.Contains(string(p.Evidence), "missing_position") {
		t.Fatalf("结构范围应继续建项，实际 %+v", p)
	}
	if strings.Contains(string(p.Evidence), "compound_title") {
		t.Fatalf("结构范围仍发送文字理由 %s", p.Evidence)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM tracks WHERE id=$1 AND position=1`, track)
}

func TestPostgreSQLCorrectionLegacyReadingBlocksExternalWrite(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "编码目录", "µåÎí")
	scan := uuid.New()
	mustExec(t, f.application, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, scan)
	mustExec(t, f.application, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES($1,$2,'album','garbled',false,'µåÎí'),
		      ($1,$2,'legacy_bytes_album','tag',false,encode(decode('b5e5ceed','hex'),'base64'))`, track, scan)
	projectCorrections(t, f.application, release)
	run, item := claimCorrection(t, f.writer)
	file := item.Releases[0].Files[0]
	const value = "靛雾"
	if file.Readings["GBK"]["album"] != value {
		t.Fatalf("原始字节应在修正输入中提供可逐字引用的读法：%+v", file.Readings)
	}
	field := curation.FillField{Target: release, Field: "album", Value: value, Source: curation.FillCitation{File: file.ID, Encoding: "GBK", Tag: "album", Quote: value}}
	completeCorrection(t, f, run, f.batch(t, "model"), item, field)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title=$2`, release, value)
	req := autoRequest(release, "musicbrainz", f.batch(t, "program"), map[string]any{"title": "外部专辑"})

	applied, err := f.writer.Apply(t.Context(), req)
	requireCurationOK(t, err)
	if len(applied.Written) != 1 {
		t.Fatalf("旧编码读法应与真实标签同权：%+v", applied)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title=$2`, release, value)
}
