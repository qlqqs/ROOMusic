package app

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
)

const backgroundLoudnessSamples = "background-loudness"

func TestPostgreSQLBackgroundQueuesAPISamples(t *testing.T) {
	f := newSchedulerFixture(t, WithCurationModel(false, model.Options{Now: newProgramClock().options().Now}))
	samples := newAPISampleRecorder(t, f.application)
	samples.scope = "background"
	samples.forbid(f.admin.token)
	const path = "/api/v1/admin/background/queues"
	read := func(sample string) map[string]backgroundQueue {
		t.Helper()
		response := f.application.request(t, http.MethodGet, path, nil, &f.admin, nil)
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s HTTP %d %s", path, response.Code, response.Body)
		}
		var body struct{ Items []map[string]json.RawMessage }
		requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &body))
		wantIDs := []string{"release", "artwork", "lyrics", "artist_media", "fingerprint", "plugin_release", "album_description", "local", "correction", "judgement", "artist_web", "description_model", "sonic", "loudness"}
		var gotIDs []string
		rows := make(map[string]backgroundQueue, len(wantIDs))
		for _, item := range body.Items {
			for _, key := range []string{"id", "state", "reason", "remaining", "eta_seconds", "retry_at", "source_name"} {
				if _, exists := item[key]; !exists {
					t.Errorf("队列行缺少 %q 字段：%v", key, item)
				}
			}
			var row backgroundQueue
			encoded, err := json.Marshal(item)
			requireCurationOK(t, err)
			requireCurationOK(t, json.Unmarshal(encoded, &row))
			gotIDs = append(gotIDs, row.ID)
			rows[row.ID] = row
			if row.Remaining < 0 || row.ETASeconds != nil && (row.State != "running" || *row.ETASeconds < 0) ||
				row.RetryAt != nil && row.State != "waiting" && row.State != "paused" {
				t.Errorf("队列进度字段不符合合同：%s", encoded)
			}
		}
		if !slices.Equal(gotIDs, wantIDs) {
			t.Fatalf("队列顺序 = %v，期望 %v", gotIDs, wantIDs)
		}
		if sample != "" {
			samples.record("background/queues-"+sample, response, http.StatusOK)
		}
		return rows
	}
	checkModelLayers := func(sample, state, reason string) {
		t.Helper()
		rows := read(sample)
		for _, id := range []string{"correction", "description_model"} {
			requireBackgroundState(t, rows[id], state, reason)
		}
	}
	fresh := read("fresh")
	for _, id := range []string{"release", "artwork", "lyrics", "artist_media", "fingerprint", "plugin_release", "album_description", "local", "correction", "judgement", "description_model"} {
		requireBackgroundState(t, fresh[id], "disabled", "curation_off")
	}
	requireBackgroundState(t, fresh["sonic"], "disabled", "sonic_off")
	listener := f.application.createUser(t, "user")
	response := f.application.request(t, http.MethodGet, path, nil, &listener, nil)
	if response.Code != http.StatusForbidden {
		t.Errorf("成员读取后台队列 HTTP %d，期望 403", response.Code)
	}
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{"enabled": true})
	checkModelLayers("model-missing", "unconfigured", "model_missing")
	f.configure(t, &f.admin)
	layerOff := read("")
	for _, id := range []string{"correction", "judgement", "description_model"} {
		requireBackgroundState(t, layerOff[id], "disabled", "layer_off")
	}

	f.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{"correction_enabled": true, "judgement_enabled": true})
	initial := read("")
	requireBackgroundState(t, initial["correction"], "done", "")
	requireBackgroundState(t, initial["description_model"], "disabled", "layer_off")
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{"description_enabled": true})
	releases := schedulerCorrectionScopes(t, f, 3)
	// 超过一小时的完成记录不计入估速。
	mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='done',finished_at=now()-interval '2 hours' WHERE $1=ANY(release_ids)`, releases[0])
	withoutETA := read("")["correction"]
	requireBackgroundState(t, withoutETA, "running", "")
	if withoutETA.Remaining != 2 || withoutETA.ETASeconds != nil {
		t.Errorf("修正剩余=%d ETA=%v，期望 2 和 null", withoutETA.Remaining, withoutETA.ETASeconds)
	}
	mustExec(t, f.application, `UPDATE curation_correction_scopes SET finished_at=now()-interval '30 minutes' WHERE $1=ANY(release_ids)`, releases[0])
	retry := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	// 限流和连不上时写明是哪个来源，只是这一张的请求失败时不写。
	blocked := map[string]struct{ source, reason, state, shown, name string }{
		"release":      {"musicbrainz", "rate_limited", "paused", "rate_limited", "MusicBrainz"},
		"artwork":      {"coverartarchive", "source_unavailable", "paused", "source_unavailable", "Cover Art Archive"},
		"artist_media": {"musicbrainz", "request_failed", "waiting", "waiting_for_retry", ""},
	}
	for subject, b := range blocked {
		requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, curation.WorkState{
			Subject: subject, TargetID: releases[0], RuleVersion: 1, InputDigest: "fixture",
			Status: "try_later", NextAttemptAt: &retry, Result: json.RawMessage(`{"retry":{"source":"` + b.source + `","reason":"` + b.reason + `"}}`),
		}))
	}
	mustExec(t, f.application, `UPDATE curation_work_states SET queue_release_id=target_id, needs_work=false WHERE target_id=$1`, releases[0])
	mustExec(t, f.application, `INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence,claimed_at)
 SELECT 'release',id,'release_description',status,1,'介绍','{}',CASE WHEN status='in_progress' THEN now() END
 FROM unnest($1::uuid[],ARRAY['waiting_model','waiting_route','in_progress']) AS items(id,status)`, releases)
	expireProgressCache(t, f.application, &f.admin)
	running := read("running")
	requireBackgroundState(t, running["description_model"], "running", "")
	if n := running["description_model"].Remaining; n != 3 {
		t.Errorf("补全剩余 %d，期望含等待、等待路线和处理中共 3 项", n)
	}
	correction := running["correction"]
	requireBackgroundState(t, correction, "running", "")
	if correction.Remaining != 2 || correction.ETASeconds == nil || *correction.ETASeconds != 7200 {
		t.Errorf("修正剩余=%d ETA=%v，期望 2 和 7200", correction.Remaining, correction.ETASeconds)
	}
	for id, row := range running {
		b, ok := blocked[id]
		if ok {
			requireBackgroundState(t, row, b.state, b.shown)
			if row.RetryAt == nil || !row.RetryAt.Equal(retry) {
				t.Errorf("%s 的重试时间 %v，期望 %v", id, row.RetryAt, retry)
			}
		}
		if (row.SourceName != nil) != (b.name != "") || row.SourceName != nil && *row.SourceName != b.name {
			t.Errorf("%s 的来源名 %v，期望 %q", id, row.SourceName, b.name)
		}
	}
	now := f.clock.options().Now()
	requireCurationOK(t, f.writer.AddModelUsage(t.Context(), now, 20000, 0, 0, 0))
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]int{"daily_token_limit": 20000})
	limited := read("")
	for _, id := range []string{"correction", "description_model"} {
		row := limited[id]
		requireBackgroundState(t, row, "paused", "daily_limit")
		if row.RetryAt == nil || !row.RetryAt.Equal(curation.NextBudgetDay(now)) {
			t.Errorf("日额度重试时间错误 %+v", row)
		}
	}
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]any{"correction_paused": true, "daily_token_limit": nil})
	correctionPaused := read("")
	requireBackgroundState(t, correctionPaused["correction"], "paused", "layer_paused")
	requireBackgroundState(t, correctionPaused["description_model"], "running", "")
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{"correction_paused": false, "description_paused": true})
	descriptionPaused := read("")
	requireBackgroundState(t, descriptionPaused["correction"], "running", "")
	requireBackgroundState(t, descriptionPaused["description_model"], "paused", "layer_paused")
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{"description_paused": false})
	mustExec(t, f.application, `UPDATE curation_model_state SET correction_pause='correction_rejections' WHERE id`)
	autoPaused := read("correction-auto-paused")
	requireBackgroundState(t, autoPaused["correction"], "auto_paused", "correction_rejections")
	requireBackgroundState(t, autoPaused["description_model"], "running", "")
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{"paused": true})
	checkModelLayers("", "paused", "curation_paused")
	mustExec(t, f.application, `UPDATE curation_settings SET enabled_by=$1 WHERE id=1`, listener.id)
	checkModelLayers("enabler-unavailable", "stopped", "enabler_unavailable")
	samples.finish()
}

func TestPostgreSQLBackgroundQueuesLoudnessModesAPISamples(t *testing.T) {
	analyzer, err := analysis.Open(t.Context(), requireTestFFmpeg(t))
	if err != nil {
		t.Fatal(err)
	}
	app := newAudioAnalysisAPIApp(t, analyzer, false, "", 1)
	admin := app.createUser(t, "admin")
	samples := newAPISampleRecorder(t, app)
	samples.scope = backgroundLoudnessSamples
	samples.forbid(admin.token)

	for _, mode := range []string{"off", "playback"} {
		t.Run(mode, func(t *testing.T) {
			updated := app.request(t, http.MethodPut, audioAnalysisSettingsURL, map[string]string{"loudness_mode": mode}, &admin, nil)
			if updated.Code != http.StatusOK {
				t.Fatalf("设置响度挡位 HTTP %d：%s", updated.Code, updated.Body)
			}
			if mode == "off" {
				library := createPlaybackLibrary(t, app)
				library.addTrack(t, app, playbackTrackSpec{relative: "pending.flac", content: flacBytes(1234)})
			}
			response := app.request(t, http.MethodGet, "/api/v1/admin/background/queues", nil, &admin, nil)
			if response.Code != http.StatusOK {
				t.Fatalf("读取后台队列 HTTP %d：%s", response.Code, response.Body)
			}
			var body struct{ Items []backgroundQueue }
			requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &body))
			index := slices.IndexFunc(body.Items, func(row backgroundQueue) bool { return row.ID == "loudness" })
			if index < 0 {
				t.Fatal("后台队列缺少响度行")
			}
			row := body.Items[index]
			requireBackgroundState(t, row, "disabled", "loudness_"+mode)
			if row.Remaining != 1 || row.ETASeconds != nil || row.RetryAt != nil {
				t.Fatalf("响度队列 = %+v，期望 1 首待分析，预估与重试时间为 null", row)
			}
			samples.record("background/queues-loudness-"+mode, response, http.StatusOK)
		})
	}
	samples.finish()
}
