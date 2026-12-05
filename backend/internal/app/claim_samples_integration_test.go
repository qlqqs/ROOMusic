package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 认领样本使用独立的合成库，可单独比较或录制。
func TestPostgreSQLClaimCoverageAPIResponseSamples(t *testing.T) {
	app := newIntegrationTestApplication(t)
	setup := app.request(t, http.MethodPost, "/api/v1/setup/admin", accountBody("curator", sampleAdminPassword), nil, nil)
	requireIdentityBody(t, setup, http.StatusCreated, "curator", "admin", "locale")
	admin := loginPasswordUser(t, app, "curator", sampleAdminPassword, "admin")
	samples := newAPISampleRecorder(t, app)
	samples.scope = "release-claims"
	samples.forbid(admin.token)
	call := func(method, path string, body any, user *integrationTestUser, extraHeaders ...map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		headers := map[string]string{"X-Request-ID": sampleRequestID}
		for _, extra := range extraHeaders {
			for name, value := range extra {
				headers[name] = value
			}
		}
		return app.request(t, method, path, body, user, headers)
	}
	recordClaimSamples(t, app, samples, call, &admin)
	samples.finish()
}

func isClaimAPISample(name string) bool {
	switch name {
	case "releases/get-claimed.json", "operations/list-claims.json", "operations/list-claims-reverted.json",
		"operations/reverted-claim.json", "errors/claim-changed.json", "errors/revision-conflict-claim.json",
		"errors/not-claimable.json", "errors/not-claimable-release.json":
		return true
	}
	return strings.HasPrefix(name, "release-claims/")
}

func TestClaimAPISampleOwnership(t *testing.T) {
	for _, name := range []string{"release-claims/preview.json", "operations/list-claims.json",
		"operations/reverted-claim.json", "releases/get-claimed.json", "errors/claim-changed.json"} {
		if !(&apiSampleRecorder{scope: "release-claims"}).ownsSample(name) || (&apiSampleRecorder{}).ownsSample(name) {
			t.Errorf("认领样本所有权错误：%s", name)
		}
	}
	if (&apiSampleRecorder{scope: "release-claims"}).ownsSample("errors/revert-conflict.json") {
		t.Fatal("通用撤销冲突样本应由原录制器维护")
	}
}

// recordClaimSamples 记录认领读取、预览、执行、撤销及冲突响应。合成发行包含原有的改动、
// 四类新增改动、目标已占用的同键、无配对曲目及留在旧版本的确认不对应。
func recordClaimSamples(t *testing.T, application *integrationTestApplication, samples *apiSampleRecorder, call apiSampleCall, admin *integrationTestUser) {
	t.Helper()
	rootID := uuid.New()
	mustExec(t, application, `INSERT INTO library_roots(id,path,status,revision) VALUES($1::uuid,$2,'active',1)`, rootID, filepath.Join(application.allowedRoot, "claims"))
	albumID := uuid.New()
	mustExec(t, application, `INSERT INTO release_groups(id) VALUES($1::uuid)`, albumID)
	oldTrack, missingTrack, newTrack := "00000000-0000-4000-8000-000000006001", "00000000-0000-4000-8000-000000006002", uuid.New()
	sourceID, _ := insertGroupedRelease(t, application, rootID, groupedRelease{title: "Sample Replaced Album", artist: "Sample Trio", year: 2001,
		groupID: albumID, tracks: []string{"missing", "missing"}, trackIDs: []string{oldTrack, missingTrack}})
	insertGroupedRelease(t, application, rootID, groupedRelease{title: "Sample Replaced Album (reissue)", artist: "Sample Trio", year: 2008, groupID: albumID, tracks: []string{"present"}})
	targetID, _ := insertGroupedRelease(t, application, rootID, groupedRelease{title: "Sample Replaced Album (new rip)", artist: "Sample Trio", year: 2001,
		tracks: []string{"present", "present"}, trackIDs: []string{newTrack, uuid.New()}})
	mustExec(t, application, `UPDATE tracks SET relative_path='replaced/01.flac',
		source_identity=CASE WHEN id=$1 THEN NULL ELSE source_identity END WHERE id IN ($1,$2)`, oldTrack, newTrack)
	mustExec(t, application, `UPDATE releases SET relative_directory='replaced' WHERE id IN ($1::uuid, $2::uuid)`, sourceID, targetID)
	mustExec(t, application, `INSERT INTO release_grouping_evidence(release_id,candidate_kind,rule_id,source_refs,reason) VALUES($1::uuid,'same_dir_split','organizer_v2','["replaced/01.flac","replaced/02.flac"]','same_directory_conflict')`, sourceID)
	mustExec(t, application, `UPDATE release_groups SET default_release_id=$1::uuid WHERE id=$2::uuid`, sourceID, albumID)
	operationID := uuid.New()
	mustExec(t, application, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
		SELECT $1::uuid, id, 'release_correction', 'release', $2::uuid, $3::uuid, 'f', 1, 2, '{}', '{}', '{}', 'sample' FROM users WHERE role = 'admin' ORDER BY created_at LIMIT 1`, operationID, sourceID, uuid.New())
	mustExec(t, application, `INSERT INTO release_corrections(release_id,field,mode,value,operation_id) VALUES($1::uuid,'title','set',to_jsonb('Sample Replaced Album (corrected)'::text),$2::uuid),($1::uuid,'label','set',to_jsonb('Sample Label'::text),$2::uuid)`, sourceID, operationID)
	mustExec(t, application, `INSERT INTO release_issue_reviews(release_id,issue,basis,operation_id)
		SELECT release_id, 'grouping', jsonb_build_object('reason', reason, 'source_refs', source_refs), $2::uuid FROM release_grouping_evidence WHERE release_id=$1::uuid`, sourceID, operationID)
	mustExec(t, application, `INSERT INTO release_corrections(release_id,field,mode,value,operation_id) VALUES
		($1,'label','set','"Sample New Label"',$2),($3,'album_types','set','["album"]',$2),($3,'status','null',NULL,$2)`, targetID, operationID, sourceID)
	mustExec(t, application, `INSERT INTO track_corrections(track_id,field,mode,value,operation_id) VALUES
		($1,'title','set','"Corrected Track"',$4),($1,'lyrics','null',NULL,$4),($2,'title','set','"Unmatched Track"',$4),
		($3,'title','set','"New Track"',$4)`, oldTrack, missingTrack, newTrack, operationID)
	mustExec(t, application, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id) VALUES
		(gen_random_uuid(),'musicbrainz','release',$1,'sample-old-edition','manual','high',$5),
		(gen_random_uuid(),'musicbrainz','release',$2,'sample-new-edition','exact','high',NULL),
		(gen_random_uuid(),'musicbrainz','track',$3,'sample-recording','manual','high',$5),
		(gen_random_uuid(),'musicbrainz','track',$4,'sample-unmatched-recording','manual','high',$5)`, sourceID, targetID, oldTrack, missingTrack, operationID)
	mustExec(t, application, `INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,operation_id,created_by)
		SELECT 'track',v.track_id,'title',v.hash,to_jsonb(v.hash),o.id,o.actor_id
		FROM (VALUES ($1::uuid,'old-style'),($1,'new-style'),($1,'shared-style'),($2,'shared-style'),($3,'unmatched-style'))
			AS v(track_id,hash) CROSS JOIN operations o WHERE o.id=$4`, oldTrack, newTrack, missingTrack, operationID)
	mustExec(t, application, `INSERT INTO release_issue_reviews(release_id,issue,basis,operation_id) VALUES
		($1,'uncertain:'||$2::text||':artist','{}',$4),($1,'model_rejected:model_output','{}',$4),
		($1,'uncertain:'||$3::text||':title','{}',$4)`, sourceID, oldTrack, missingTrack, operationID)
	mustExec(t, application, `INSERT INTO curation_match_dismissals(release_id,source,file_digest,snapshot_id,reason,operation_id)
		VALUES($1,'musicbrainz','old-sample-files',gen_random_uuid(),'Synthetic match dismissal',$2)`, sourceID, operationID)
	refreshFixtureLayers(t, application, sourceID, targetID)

	key := func(suffix string) map[string]string {
		return map[string]string{"Idempotency-Key": "00000000-0000-4000-8000-00000000" + suffix}
	}
	// 读取：待认领的列表与详情（含推荐）、专辑详情用的提示；都在认领之前（认领之后旧版本就不再待认领）。
	samples.record("release-claims/list", call(http.MethodGet, "/api/v1/release-claims", nil, admin), http.StatusOK)
	samples.record("release-claims/get", call(http.MethodGet, claimReadPath(sourceID), nil, admin), http.StatusOK)
	samples.record("release-claims/hints", call(http.MethodGet, claimHintsPath(targetID), nil, admin), http.StatusOK)
	samples.record("errors/not-claimable-release", call(http.MethodGet, claimReadPath(targetID), nil, admin), http.StatusNotFound)
	previewResponse := call(http.MethodGet, claimPreviewPath(targetID, sourceID), nil, admin)
	samples.record("release-claims/preview", previewResponse, http.StatusOK)
	preview := decodeJSONMap(t, previewResponse)
	revision, sourceRevision, token := int64(preview["revision"].(float64)), int64(preview["source_revision"].(float64)), preview["token"].(string)
	mustExec(t, application, `UPDATE tracks SET edit_revision=edit_revision+1 WHERE id=$1`, newTrack)
	samples.record("errors/claim-changed", call(http.MethodPost, claimPath(targetID), claimBody(revision, sourceRevision, sourceID, token), admin, key("0601")), http.StatusConflict)
	mustExec(t, application, `UPDATE tracks SET edit_revision=edit_revision-1 WHERE id=$1`, newTrack)
	samples.record("errors/revision-conflict-claim", call(http.MethodPost, claimPath(targetID), claimBody(revision+5, sourceRevision, sourceID, token), admin, key("0602")), http.StatusConflict)
	samples.record("release-claims/claimed", call(http.MethodPost, claimPath(targetID), claimBody(revision, sourceRevision, sourceID, token), admin, key("0603")), http.StatusOK)
	samples.record("errors/not-claimable", call(http.MethodPost, claimPath(targetID), claimBody(revision+1, sourceRevision+1, sourceID, token), admin, key("0604")), http.StatusConflict)
	samples.record("releases/get-claimed", call(http.MethodGet, "/api/v1/releases/"+targetID, nil, admin), http.StatusOK)
	// 操作记录里的认领：按旧版本（来源）筛选也能找到；撤销之后撤销记录同样带着来源。
	samples.record("operations/list-claims", call(http.MethodGet, "/api/v1/operations?release_id="+sourceID+"&page_size=10", nil, admin), http.StatusOK)
	var claimOperation string
	if err := application.database.QueryRow(`SELECT id::text FROM operations WHERE operation_type='release_claim' ORDER BY created_at DESC, id DESC LIMIT 1`).Scan(&claimOperation); err != nil {
		t.Fatalf("read the claim operation: %v", err)
	}
	// 曲目改动会让操作摘要变为不可撤销，并返回既有的撤销冲突响应。
	mustExec(t, application, `UPDATE tracks SET edit_revision=edit_revision+1 WHERE id=$1`, newTrack)
	requireAPIError(t, call(http.MethodPost, revertPath(claimOperation), nil, admin, key("0606")), http.StatusConflict, "revert_conflict")
	mustExec(t, application, `UPDATE tracks SET edit_revision=edit_revision-1 WHERE id=$1`, newTrack)
	samples.record("operations/reverted-claim", call(http.MethodPost, revertPath(claimOperation), nil, admin, key("0605")), http.StatusOK)
	samples.record("operations/list-claims-reverted", call(http.MethodGet, "/api/v1/operations?release_id="+sourceID+"&page_size=10", nil, admin), http.StatusOK)
}
