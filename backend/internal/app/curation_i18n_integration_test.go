package app

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQL操作依据按请求语言显示并保留历史原文(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	const zh, en = "依据合成发行资料", "Based on synthetic release data"
	req := autoRequest(f.a, "fixture", "", map[string]any{"label": "合成厂牌"})
	req.Source.Basis = ""
	req.Source.BasisText = i18n.T(zh, en)
	applied, err := f.writer.Apply(t.Context(), req)
	requireCurationOK(t, err)
	if !uuid.Valid(applied.OperationID) {
		t.Fatalf("缺少新写入的操作：%+v", applied)
	}

	legacyID := uuid.New()
	const original = "历史操作依据 / original"
	mustExec(t, f.application, `INSERT INTO operations
		(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,origin)
		VALUES($1,$2,'release_correction','release',$3,$4,'synthetic-legacy-basis',1,2,'{}','{}','{}','synthetic',jsonb_build_object('basis',$5::text))`,
		legacyID, f.admin.id, f.b, uuid.New(), original)

	for _, tc := range []struct {
		name    string
		headers map[string]string
		basis   string
	}{
		{"缺省中文", nil, zh},
		{"请求英文", map[string]string{"X-ROOMusic-Locale": "en"}, en},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := f.application.request(t, http.MethodGet, "/api/v1/operations", nil, &f.admin, tc.headers)
			if response.Code != http.StatusOK {
				t.Fatalf("读取操作记录 HTTP %d：%s", response.Code, response.Body)
			}
			var result struct {
				Items []struct {
					ID     string `json:"id"`
					Origin struct {
						Basis string `json:"basis"`
					} `json:"origin"`
				} `json:"items"`
			}
			requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &result))
			got := make(map[string]string, len(result.Items))
			for _, item := range result.Items {
				got[item.ID] = item.Origin.Basis
			}
			for id, want := range map[string]string{applied.OperationID: tc.basis, legacyID: original} {
				if got[id] != want {
					t.Errorf("操作 %s 的依据 = %q，期望 %q", id, got[id], want)
				}
			}
		})
	}
}

func TestPostgreSQL重做原因按请求语言显示并保留历史中文(t *testing.T) {
	f := newRedoStageFixture(t, 1, nil, nil)
	run := f.startAndWaitForScan(t, apicontract.RedoKeepSettled)
	requireReason := func(id, want string, headers map[string]string) {
		t.Helper()
		response := f.application.request(t, http.MethodGet, curationBase+"/progress", nil, &f.admin, headers)
		if response.Code != http.StatusOK {
			t.Fatalf("读取重做进度 HTTP %d：%s", response.Code, response.Body)
		}
		var progress struct {
			Run *apicontract.RedoRun `json:"redo_run"`
		}
		requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &progress))
		if progress.Run == nil || progress.Run.ID != id || progress.Run.Reason == nil || *progress.Run.Reason != want {
			t.Fatalf("重做 %s 的原因应为 %q，实际响应 %s", id, want, response.Body)
		}
	}
	english := map[string]string{"X-ROOMusic-Locale": "en"}
	requireReason(run.ID, "等待程序整理完成一轮", nil)
	requireReason(run.ID, "Waiting for a curation pass to finish.", english)

	cancelRedoRun(t, f.curationFixture, run.ID)
	legacyID := uuid.New()
	const original = "历史重做原因"
	mustExec(t, f.application, `INSERT INTO curation_redo_runs
		(id,mode,state,stage,reason,requested_by,request_key,started_at,finished_at)
		SELECT $1,mode,'failed','scan',$2,requested_by,$3,started_at+interval '1 second',finished_at+interval '1 second'
		FROM curation_redo_runs WHERE id=$4`, legacyID, original, uuid.New(), run.ID)
	requireReason(legacyID, original, english)
}
