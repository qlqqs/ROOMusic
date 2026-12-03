package app

import (
	"maps"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLRejudge(t *testing.T) {
	t.Run("接口计数与选取", testRejudgeSelection)
	t.Run("模型队列顺序", testRejudgePriority)
	t.Run("名字结论", testRejudgeName)
	t.Run("旧名字改写", testRejudgeSuperseded)
	t.Run("艺人对应", testRejudgeCredit)
	t.Run("艺人合并", testRejudgeArtistMerge)
	t.Run("重开不同身份", testRejudgeDifferent)
	t.Run("发行并入", testRejudgeReleaseMerge)
	t.Run("中断恢复", testRejudgeRecovery)
}

func postRejudge(t *testing.T, f *curationFixture, key string, reopened, shadows int) {
	t.Helper()
	r := f.application.request(t, "POST", curationBase+"/judgements/redo", map[string]string{"mode": "all"}, &f.admin, idempotencyHeader(key))
	if r.Code != 200 {
		t.Fatalf("重判 HTTP %d：%s", r.Code, r.Body)
	}
	requireExternalJSON(t, r.Body.Bytes(), map[string]int{"count": reopened + shadows, "reopened": reopened, "rejudged": shadows})
}

func rejudgeShadow(t *testing.T, f *curationFixture, run, op string) string {
	t.Helper()
	return programString(t, f.application, `SELECT s.id FROM curation_pending_items s JOIN curation_pending_items p ON p.id::text=s.evidence->>'of'
	WHERE s.kind='rejudge' AND s.evidence->>'redo_run'=$1 AND s.evidence->>'operation_id'=$2 AND s.evidence->>'requested_by'=$3
	AND s.evidence->>'of_kind'=p.kind`, run, op, f.admin.id)
}

func submitShadow(t *testing.T, f *curationFixture, op, verdict, outcome string) string {
	t.Helper()
	run := uuid.New()
	postRejudge(t, f, run, 0, 1)
	id := rejudgeShadow(t, f, run, op)
	items, err := f.writer.ClaimModelKind(t.Context(), modelConversation(t, f), time.Now(), 1, []string{"release"}, "rejudge", "")
	requireCurationOK(t, err)
	if len(items) != 1 || items[0].ID != id {
		t.Fatalf("应领取影子 %s，得到 %+v", id, items)
	}
	got, err := f.writer.WithReverter(forcedReverter(f)).SubmitRejudge(t.Context(), items[0], verdict, "重查合成证据", "test-main")
	requireCurationOK(t, err)
	if got != outcome {
		t.Fatalf("重判返回 %s，期望 %s", got, outcome)
	}
	requireReleaseMergeResolution(t, f, id, outcome)
	return id
}

// 历史名字项没有领取快照；自动值及其归属通过实际写入接口建立。
func historicalName(t *testing.T, f *curationFixture, target string) (item, op string) {
	t.Helper()
	req := autoRequest(target, "synthetic", "", map[string]any{"title": "模型纠正的标题"})
	req.Source.Kind = "model"
	r, err := f.writer.Apply(t.Context(), req)
	requireCurationOK(t, err)
	row := judgementRedoRow{id: uuid.New(), kind: "verify_name", target: target, status: "resolved", resolution: "model_verified", ruleVersion: program.StoredRuleVersion}
	row.insert(t, f, time.Now())
	mustExec(t, f.application, `UPDATE curation_pending_items SET decision_operation_id=$2 WHERE id=$1`, row.id, r.OperationID)
	return row.id, r.OperationID
}

func testRejudgeSelection(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	_, op := historicalName(t, f, f.a)
	add := func(kind, status, resolution string) judgementRedoRow {
		t.Helper()
		target, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "合成 " + resolution, artist: "合成艺人", tracks: []string{"present"}})
		row := judgementRedoRow{id: uuid.New(), kind: kind, status: status, resolution: resolution, target: target, pair: target, ruleVersion: program.StoredRuleVersion}
		row.insert(t, f, time.Now())
		return row
	}
	rows := []judgementRedoRow{add("verify_name", "shelved", ""), add("verify_name", "resolved", "undetermined"), add("verify_name", "resolved", "kept"), add("verify_artist_merge", "resolved", "different")}
	excluded := []judgementRedoRow{add("verify_name", "resolved", "model_verified"), add("verify_name", "resolved", "suggestion_recorded"), add("verify_artist_credit", "resolved", "user_selected")}
	exceptionRelease, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "人工确认异常", artist: "合成艺人", tracks: []string{"present"}})
	acceptedID, _ := historicalName(t, f, exceptionRelease)
	accepted := judgementRedoRow{id: acceptedID, status: "resolved", resolution: "model_verified"}
	mustExec(t, app, `INSERT INTO curation_model_exceptions(pending_item_id,tool,input,preview,provider,reason_code,status,decided_by,decided_at)
	VALUES($1,'submit_verification','{}','{}','synthetic','no_evidence','accepted',$2,now())`, accepted.id, f.admin.id)
	web := add("verify_name", "resolved", "kept")
	mustExec(t, app, `UPDATE curation_pending_items SET artist_web_generation=1 WHERE id=$1`, web.id)
	excluded = append(excluded, accepted, web)
	_, manual := seedReleaseMergePair(t, f)
	manualReleaseMerge(t, f, f.a, f.b)
	requireReleaseMergeResolution(t, f, manual.ID, "merged")
	path := curationBase + "/judgements/redo"
	key := uuid.New()
	body := map[string]string{"mode": "all"}
	requireAPIError(t, app.request(t, "POST", path, body, &f.ordinary, idempotencyHeader(key)), 403, "forbidden")
	requireAPIError(t, app.request(t, "POST", path, body, &f.admin, map[string]string{"Origin": "https://other.test", "Idempotency-Key": key}), 403, "origin_forbidden")
	for _, h := range []map[string]string{nil, idempotencyHeader("invalid-key")} {
		requireAPIError(t, app.request(t, "POST", path, body, &f.admin, h), 400, "invalid_input")
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_recheck_receipts`)
	counts, err := f.writer.CountAllJudgements(t.Context())
	requireCurationOK(t, err)
	if counts.All != 5 || counts.Untraceable != 1 || !maps.Equal(counts.ByKind, map[string]int{"verify_name": 4, "verify_artist_merge": 1}) {
		t.Fatalf("预览 %+v", counts)
	}
	postRejudge(t, f, key, 4, 1)
	rejudgeShadow(t, f, key, op)
	for _, row := range rows {
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='waiting_model' AND resolution IS NULL
		AND evidence#>>'{redo,run}'=$2 AND (evidence @> '{"rejudge":true}')=$3 AND evidence#>>'{redo,prior_status}'=$4
		AND evidence#>>'{redo,prior_resolution}' IS NOT DISTINCT FROM NULLIF($5,'')`, row.id, key, row.resolution == "different", row.status, row.resolution)
	}
	for _, row := range excluded {
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution=$2 AND NOT evidence ? 'redo'`, row.id, row.resolution)
	}
	later := add("verify_name", "resolved", "kept")
	postRejudge(t, f, key, 4, 1)
	counts, err = f.writer.CountAllJudgements(t.Context())
	requireCurationOK(t, err)
	if counts.All != 1 || counts.Untraceable != 1 {
		t.Fatalf("重放后预览 %+v", counts)
	}
	requireReleaseMergeResolution(t, f, later.id, "kept")
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE kind='rejudge'`)
}

func testRejudgePriority(t *testing.T) {
	f := newSchedulerFixture(t)
	f.update(t, "PUT", curationBase+"/settings", map[string]any{"enabled": true, "model_concurrency": 1})
	_, op := historicalName(t, f.curationFixture, f.a)
	run := uuid.New()
	postRejudge(t, f.curationFixture, run, 0, 1)
	shadow := rejudgeShadow(t, f.curationFixture, run, op)
	verify := f.verification(t, f.b)
	schedulerCorrectionScopes(t, f, 1)
	f.configure(t, &f.admin)
	first := f.next(t, false)
	requireCurationRuleItems(t, first, verify.ID)
	first.keepName(t, verify.ID, "保留本地名称")
	second := f.next(t, false)
	correction := correctionRequestItems(t, second, 1)[0]
	second.answerItems(t, map[string]any{"item_id": correction.ID, "digest": correction.Digest, "status": fillTestStatus(correction), "fields": []curation.FillField{}})
	last := f.next(t, false)
	requireCurationRuleItems(t, last, shadow)
	last.answerItems(t, curation.VerificationInput{ItemID: shadow, Verdict: "undetermined", Reason: "历史资料不足"})
	modelWaitResolution(t, f, shadow, "rejudge_unchanged")
}

func testRejudgeName(t *testing.T) {
	sample := liveGapsEditions(3)
	f := newSchedulerFixtureWithSources(t, nil, liveGapsSource(t, sample))
	const before = "回廊衷声"
	target, _ := liveGapsLocal(t, f, sample, before)
	f.enable(t)
	group := sample.External.Releases[0]
	link := curationCLinkRequest(target, "", curationCLink("release_group_match", target, group.Group))
	link.Method = "search"
	applied := curationCApplyLinks(t, f.curationFixture, link)
	item := queueModelVerification(t, f, "verify_name", curation.VerificationCandidate{ReleaseID: target, Field: "title", Before: before, After: group.GroupTitle, ExternalType: "release_group", ExternalID: group.Group, ExternalValue: group.GroupTitle, OperationID: applied.OperationID, Structure: true})
	f.configure(t, &f.admin)
	f.next(t, false).answerItems(t, curation.VerificationInput{ItemID: item, Verdict: "typo", Reason: "组内版本证实错字"})
	modelWaitResolution(t, f, item, "model_verified")
	op := programString(t, f.application, `SELECT decision_operation_id FROM curation_pending_items WHERE id=$1`, item)
	initial := countRows(t, f.application, `SELECT count(*) FROM operations`)
	for _, verdict := range []string{"typo", "undetermined", "keep"} {
		run := uuid.New()
		postRejudge(t, f.curationFixture, run, 0, 1)
		id := rejudgeShadow(t, f.curationFixture, run, op)
		q := f.next(t, false)
		requireCurationRuleItems(t, q, id)
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items s JOIN curation_pending_items p ON p.id=$2
		WHERE s.id=$1 AND s.evidence->'snapshot'=p.evidence->'decision_snapshot' AND s.evidence#>>'{snapshot,evidence,before}'=$3`, id, item, before)
		q.answerItems(t, curation.VerificationInput{ItemID: id, Verdict: verdict, Reason: "重新核对组内标题"})
		if verdict == "keep" {
			modelWaitResolution(t, f, id, "rejudge_replaced")
			requireReleaseMergeResolution(t, f.curationFixture, item, "kept")
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title=$2`, target, before)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_suppressions s JOIN operations r ON r.id=s.operation_id
			WHERE r.reverts_operation_id=$1 AND s.target_id=$2 AND s.subject='title' AND s.value->>'value'=$3`, op, target, group.GroupTitle)
		} else {
			modelWaitResolution(t, f, id, "rejudge_unchanged")
			requireReleaseMergeResolution(t, f.curationFixture, item, "model_verified")
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND decision_operation_id=$2`, item, op)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND evidence->>'outcome'='rejudge_unchanged'`, id)
			b3RequireCount(t, f.application, initial, `SELECT count(*) FROM operations`)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM catalog_automatic_values WHERE release_id=$1 AND field='title' AND text_value=$2 AND operation_id=$3`, target, group.GroupTitle, op)
		}
	}
}

func testRejudgeSuperseded(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	item, op := historicalName(t, f, f.a)
	req := autoRequest(f.a, "synthetic", "", map[string]any{"title": "后来写入的新标题"})
	req.Source.Kind = "model"
	newer, err := f.writer.Apply(t.Context(), req)
	requireCurationOK(t, err)
	shadow := submitShadow(t, f, op, "keep", "rejudge_superseded")
	requireReleaseMergeResolution(t, f, item, "kept")
	f.textOwner(t, "title", "后来写入的新标题", newer.OperationID)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items p JOIN curation_suppressions s ON s.operation_id=(p.evidence->>'revert_operation_id')::uuid
	WHERE p.id=$1 AND s.target_id=$2 AND s.subject='title' AND s.value->>'value'='模型纠正的标题'`, shadow, f.a)
}
