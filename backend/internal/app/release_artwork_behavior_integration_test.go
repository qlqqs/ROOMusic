package app

import (
	"bytes"
	"encoding/json"
	"image"
	"image/gif"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type releaseArtworkFixture struct {
	app      *integrationTestApplication
	admin    *integrationTestUser
	id, root string
}

func seedArtworkRelease(t *testing.T, app *integrationTestApplication, admin *integrationTestUser, root, title string) releaseArtworkFixture {
	t.Helper()
	id, _ := insertGroupedRelease(t, app, root, groupedRelease{title: title, artist: "合成四重奏", tracks: []string{"present"}})
	return releaseArtworkFixture{app, admin, id, root}
}

func (f releaseArtworkFixture) path(suffix string) string {
	return "/api/v1/releases/" + f.id + suffix
}

func (f releaseArtworkFixture) request(t *testing.T, method, suffix string, body any, key string) *httptest.ResponseRecorder {
	t.Helper()
	return f.app.request(t, method, f.path(suffix), body, f.admin, idempotencyHeader(key))
}

func (f releaseArtworkFixture) attachments(t *testing.T) curation.ReleaseAttachments {
	t.Helper()
	var value curation.ReleaseAttachments
	getJSON(t, f.app, f.admin, f.path("/attachments"), &value)
	return value
}

func (f releaseArtworkFixture) issues(t *testing.T) governance.ReleaseIssues {
	t.Helper()
	var value governance.ReleaseIssues
	getJSON(t, f.app, f.admin, f.path("/issues"), &value)
	return value
}

func (f releaseArtworkFixture) requireNoArtworkIssue(t *testing.T) {
	t.Helper()
	issues := f.issues(t)
	if issues.ArtworkMissing != nil || issues.ArtworkUnselected != nil {
		t.Fatalf("发行 %s 仍有封面问题，详情 %+v / %+v", f.id, issues.ArtworkMissing, issues.ArtworkUnselected)
	}
}

func (f releaseArtworkFixture) requireNoManualArtwork(t *testing.T, revision int64) {
	t.Helper()
	got := f.attachments(t)
	if got.ManualRef != nil || got.ManualPath != nil || got.Revision != revision {
		t.Fatalf("发行 %s 应保持无人工封面且版本为 %d，实际 %+v", f.id, revision, got)
	}
	b3RequireCount(t, f.app, 0, "SELECT count(*) FROM release_corrections WHERE release_id=$1 AND field='artwork'", f.id)
}

func (f releaseArtworkFixture) requireShownArtwork(t *testing.T, want *artwork.Stored) {
	t.Helper()
	var release catalog.ReleaseDetail
	getJSON(t, f.app, f.admin, f.path(""), &release)
	var expected *catalog.ReleaseArtwork
	if want != nil {
		expected = &catalog.ReleaseArtwork{ResourceID: want.Key, MIME: want.MIMEType, Width: want.Width, Height: want.Height}
	}
	if !reflect.DeepEqual(release.Artwork, expected) {
		t.Fatalf("发行 %s 显示封面 %+v，期望 %+v", f.id, release.Artwork, expected)
	}
}

func (f releaseArtworkFixture) receipt(t *testing.T, response *httptest.ResponseRecorder, revision int64) curation.ReleaseArtworkResult {
	t.Helper()
	requireStewardAPIStatus(t, response, http.StatusOK)
	var result curation.ReleaseArtworkResult
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &result))
	if result.ReleaseID != f.id || result.Revision != revision || !uuid.Valid(result.OperationID) {
		t.Fatalf("发行 %s 的封面回执应为版本 %d，实际 %s", f.id, revision, response.Body)
	}
	return result
}

func (f releaseArtworkFixture) undo(t *testing.T, operation string) {
	t.Helper()
	requireStewardAPIStatus(t, f.app.request(t, http.MethodPost, revertPath(operation), nil, f.admin, idempotencyHeader(uuid.New())), http.StatusOK)
}

func (f releaseArtworkFixture) seedAttachment(t *testing.T, path, format string, width, height int) {
	t.Helper()
	mustExec(t, f.app, `INSERT INTO release_attachments(release_id,relative_path,kind,image_format,width,height)
		VALUES($1,$2,'image',$3,$4,$5)`, f.id, path, format, width, height)
}

func (f releaseArtworkFixture) attachmentInput(path string, revision int64) map[string]any {
	return map[string]any{"source": "attachment", "root_id": f.root, "path": path, "expected_revision": revision}
}

func setArtworkWorkState(t *testing.T, f releaseArtworkFixture, status string, needsWork bool) {
	t.Helper()
	mustExec(t, f.app, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
		VALUES('artwork',$1,1,'fixture',$2,$3)
		ON CONFLICT(subject,target_id) DO UPDATE SET status=excluded.status,needs_work=excluded.needs_work`, f.id, status, needsWork)
}

func TestPostgreSQLReleaseArtworkReconciliation(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	root := b3Root(t, app)
	withImages := seedArtworkRelease(t, app, &admin, root, "Images")
	noImages := seedArtworkRelease(t, app, &admin, root, "No Images")
	processingWithImage := seedArtworkRelease(t, app, &admin, root, "Processing With Image")
	processingWithoutImage := seedArtworkRelease(t, app, &admin, root, "Processing Without Image")
	withImages.seedAttachment(t, "Images/z.png", "png", 20, 30)
	withImages.seedAttachment(t, "Images/a.png", "png", 7, 9)
	processingWithImage.seedAttachment(t, "Processing With Image/a.png", "png", 5, 6)
	setArtworkWorkState(t, withImages, "pending", true)
	setArtworkWorkState(t, noImages, "pending", true)
	setArtworkWorkState(t, processingWithImage, "done", false)
	setArtworkWorkState(t, processingWithoutImage, "done", false)
	testsupport.CompleteAttentionFixture(t, app.database, withImages.id, noImages.id)
	refreshFixtureLayers(t, app, processingWithImage.id, processingWithoutImage.id)
	processingWithImage.requireNoArtworkIssue(t)
	processingWithoutImage.requireNoArtworkIssue(t)

	issues := withImages.issues(t)
	item := issues.ArtworkUnselected
	if item == nil || item.Status != "open" || item.Basis == "" || item.Review != nil || issues.ArtworkMissing != nil {
		t.Fatalf("有附图的就绪发行应有且仅有待核对的未设封面项，实际 %+v / %+v", item, issues.ArtworkMissing)
	}
	type attachmentBasis struct {
		Path   string `json:"path"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	}
	var attachments []attachmentBasis
	requireCurationOK(t, json.Unmarshal(item.Attachments, &attachments))
	want := []attachmentBasis{{"Images/a.png", 7, 9}, {"Images/z.png", 20, 30}}
	if !reflect.DeepEqual(attachments, want) {
		t.Fatalf("待处理依据 %+v，期望 %+v", attachments, want)
	}

	noImages.requireNoArtworkIssue(t)
	// 保持 needs_work 为 false 时也要阻止 pending / try_later 产生待办。
	setArtworkWorkState(t, noImages, "pending", false)
	noImages.requireNoArtworkIssue(t)
	setArtworkWorkState(t, noImages, "try_later", false)
	noImages.requireNoArtworkIssue(t)
	setArtworkWorkState(t, noImages, "done", true)
	noImages.requireNoArtworkIssue(t)
	setArtworkWorkState(t, noImages, "done", false)
	issues = noImages.issues(t)
	missing := issues.ArtworkMissing
	if missing == nil || missing.Status != "open" || missing.Basis == "" || missing.Review != nil || issues.ArtworkUnselected != nil {
		t.Fatalf("补齐结束后应有且仅有待核对的缺封面项，实际 %+v / %+v", missing, issues.ArtworkUnselected)
	}
	requireExternalJSON(t, missing.Links, []any{})

	data := externalFixturePNG(t, 8, 10)
	stored, _ := externalArtworkFile(t, app, data)
	upload := imageUpload(t, app, &admin, noImages.path("/artwork/upload"), uuid.New(), issues.Revision, data)
	noImages.receipt(t, upload, issues.Revision+1)
	noImages.requireShownArtwork(t, &stored)
	noImages.requireNoArtworkIssue(t)
}

func TestPostgreSQLReleaseArtworkAttachmentUndoAndReplay(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	f := seedArtworkRelease(t, app, &admin, b3Root(t, app), "Sleeve")
	path := "Sleeve/booklet.png"
	data := externalFixturePNG(t, 7, 9)
	stored, _ := externalArtworkFile(t, app, data)
	requireCurationOK(t, os.Mkdir(filepath.Dir(filepath.Join(app.allowedRoot, path)), 0755))
	writeExternalFixture(t, filepath.Join(app.allowedRoot, path), data)
	f.seedAttachment(t, path, "png", 7, 9)
	testsupport.CompleteAttentionFixture(t, app.database, f.id)

	before := f.issues(t)
	if before.ArtworkUnselected == nil || before.ArtworkUnselected.Status != "open" {
		t.Fatalf("缺少初始待处理项，实际 %+v", before.ArtworkUnselected)
	}
	f.requireShownArtwork(t, nil)
	initial := f.attachments(t)
	if len(initial.Items) != 1 || initial.Items[0].Path != path || initial.Items[0].RootID != f.root ||
		initial.Items[0].Width != 7 || initial.Items[0].Height != 9 {
		t.Fatalf("附图列表不符，实际 %+v", initial.Items)
	}

	key := uuid.New()
	body := f.attachmentInput(path, initial.Revision)
	first := f.request(t, http.MethodPut, "/artwork", body, key)
	result := f.receipt(t, first, initial.Revision+1)
	if result.ManualRef == nil || *result.ManualRef != stored.Key || result.Artwork == nil || result.Artwork.ResourceID != stored.Key {
		t.Fatalf("附图设为封面的回执应指向 %s，实际 %s", stored.Key, first.Body)
	}
	f.requireShownArtwork(t, &stored)
	requireExternalArtworkHTTP(t, app, &admin, stored, data)
	f.requireNoArtworkIssue(t)

	replay := f.request(t, http.MethodPut, "/artwork", body, key)
	f.receipt(t, replay, initial.Revision+1)
	requireExternalJSON(t, replay.Body.Bytes(), result)
	requireAPIError(t, f.request(t, http.MethodDelete, "/artwork", map[string]int64{"expected_revision": initial.Revision}, uuid.New()),
		http.StatusConflict, "revision_conflict")
	b3RequireCount(t, app, 1, "SELECT count(*) FROM operations WHERE target_id=$1", f.id)
	state := f.attachments(t)
	if state.Revision != result.Revision || state.ManualRef == nil || *state.ManualRef != stored.Key ||
		state.ManualPath == nil || *state.ManualPath != path {
		t.Fatalf("重放和版本冲突后应保留写入状态，实际 %+v", state)
	}

	f.undo(t, result.OperationID)
	f.requireNoManualArtwork(t, result.Revision+1)
	f.requireShownArtwork(t, nil)
	after := f.issues(t).ArtworkUnselected
	if after == nil || after.Status != "open" || after.Basis != before.ArtworkUnselected.Basis || after.Review != nil {
		t.Fatalf("撤销后应恢复原来的待处理项，实际 %+v", after)
	}
}

func TestPostgreSQLReleaseArtworkManualRescanAndRetention(t *testing.T) {
	const album = "Artwork Fixture"
	env := newClaimRescanEnvironment(t, album)
	app, admin := env.application, &env.admin
	id, _ := env.releaseIDs(t, album)
	f := releaseArtworkFixture{app: app, admin: admin, id: id}
	requireCurationOK(t, app.database.QueryRowContext(t.Context(), "SELECT source_root_id::text FROM releases WHERE id=$1", id).Scan(&f.root))
	folder := filepath.Join(env.library, album)
	sleeve := filepath.Join(folder, "sleeve.png")
	replacementPath := filepath.Join(folder, "notes.png")
	manual := externalFixturePNG(t, 7, 9)
	replacement := externalFixturePNG(t, 10, 12)
	writeExternalFixture(t, sleeve, manual)
	writeExternalFixture(t, replacementPath, replacement)
	runScan(t, app, admin)
	testsupport.CompleteAttentionFixture(t, app.database, id)
	f.requireShownArtwork(t, nil)

	manualFile, storedPath := externalArtworkFile(t, app, manual)
	start := f.attachments(t).Revision
	f.receipt(t, f.request(t, http.MethodPut, "/artwork", f.attachmentInput(album+"/sleeve.png", start), uuid.New()), start+1)

	var auto bytes.Buffer
	requireCurationOK(t, jpeg.Encode(&auto, image.NewRGBA(image.Rect(0, 0, 13, 15)), nil))
	autoFile, _ := externalArtworkFile(t, app, auto.Bytes())
	coverJPEG := filepath.Join(folder, "cover.jpg")
	writeExternalFixture(t, coverJPEG, auto.Bytes())
	runScan(t, app, admin)
	b3RequireCount(t, app, 1, "SELECT count(*) FROM release_artworks WHERE release_id=$1 AND storage_key=$2", id, autoFile.Key)
	f.requireShownArtwork(t, &manualFile)

	clear := f.receipt(t, f.request(t, http.MethodDelete, "/artwork", map[string]int64{"expected_revision": start + 1}, uuid.New()), start+2)
	if clear.ManualRef != nil || clear.Artwork == nil || clear.Artwork.ResourceID != autoFile.Key {
		t.Fatalf("恢复自动的回执应显示扫描封面 %s，实际 %+v", autoFile.Key, clear)
	}
	f.requireNoManualArtwork(t, clear.Revision)
	f.requireShownArtwork(t, &autoFile)
	f.undo(t, clear.OperationID)
	f.requireShownArtwork(t, &manualFile)
	if got := f.attachments(t).ManualPath; got == nil || *got != album+"/sleeve.png" {
		t.Fatalf("撤销清除后丢失原附图路径，实际 %v", got)
	}

	// 让扫描层与人工层引用同一存储键，再由真实重扫移除扫描引用。
	removeExternalFixture(t, coverJPEG)
	coverPNG := filepath.Join(folder, "cover.png")
	writeExternalFixture(t, coverPNG, manual)
	runScan(t, app, admin)
	b3RequireCount(t, app, 1, "SELECT count(*) FROM release_artworks WHERE release_id=$1 AND storage_key=$2", id, manualFile.Key)
	removeExternalFixture(t, coverPNG)
	runScan(t, app, admin)
	b3RequireCount(t, app, 0, "SELECT count(*) FROM release_artworks WHERE release_id=$1", id)
	f.requireShownArtwork(t, &manualFile)
	requireExternalFile(t, storedPath, manual)
	requireExternalArtworkHTTP(t, app, admin, manualFile, manual)

	replacementFile, _ := externalArtworkFile(t, app, replacement)
	replace := f.receipt(t, f.request(t, http.MethodPut, "/artwork", f.attachmentInput(album+"/notes.png", clear.Revision+1), uuid.New()), clear.Revision+2)
	f.requireShownArtwork(t, &replacementFile)
	b3RequireCount(t, app, 1, "SELECT count(*) FROM artwork_retained WHERE storage_key=$1 AND operation_id=$2", manualFile.Key, replace.OperationID)
	requireCurationOK(t, artwork.NewStore(app.dataDirectory).Discard(t.Context(), app.database, manualFile.Key))
	requireExternalFile(t, storedPath, manual)
	f.undo(t, replace.OperationID)
	f.requireShownArtwork(t, &manualFile)
	requireExternalArtworkHTTP(t, app, admin, manualFile, manual)
}

func TestPostgreSQLReleaseArtworkRejectsUnsafeInputs(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	library := createLibraryDirectory(t, app, "library")
	root := uuid.New()
	mustExec(t, app, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, root, library)
	f := seedArtworkRelease(t, app, &admin, root, "Target")
	other := seedArtworkRelease(t, app, &admin, root, "Other")
	png := externalFixturePNG(t, 1, 1)
	folder := filepath.Join(library, "Target")
	requireCurationOK(t, os.Mkdir(folder, 0755))
	requireCurationOK(t, os.Mkdir(filepath.Join(library, "Other"), 0755))
	writeExternalFixture(t, filepath.Join(library, "Other", "image.png"), png)
	other.seedAttachment(t, "Other/image.png", "png", 1, 1)
	outside := filepath.Join(app.allowedRoot, "outside.png")
	writeExternalFixture(t, outside, png)
	// 保留与扫描记录相符的附件行，以便检验打开文件时本身也会拒绝越界或被换成符号链接的路径。
	f.seedAttachment(t, "../outside.png", "png", 1, 1)
	inside := filepath.Join(folder, "regular.png")
	writeExternalFixture(t, inside, png)
	requireCurationOK(t, os.Symlink(inside, filepath.Join(folder, "link.png")))
	f.seedAttachment(t, "Target/link.png", "png", 1, 1)
	var unsupported bytes.Buffer
	requireCurationOK(t, gif.Encode(&unsupported, image.NewRGBA(image.Rect(0, 0, 1, 1)), nil))
	writeExternalFixture(t, filepath.Join(folder, "image.gif"), unsupported.Bytes())
	f.seedAttachment(t, "Target/image.gif", "gif", 1, 1)
	oversize := make([]byte, (16<<20)+1)
	copy(oversize, png)
	writeExternalFixture(t, filepath.Join(folder, "large.png"), oversize)
	f.seedAttachment(t, "Target/large.png", "png", 1, 1)

	before := f.receipt(t, imageUpload(t, app, &admin, f.path("/artwork/upload"), uuid.New(), 1, png), 2)
	if before.ManualRef == nil {
		t.Fatal("缺少用于检测非法操作是否改写人工层的封面")
	}
	requireUnchanged := func(t *testing.T) {
		t.Helper()
		state := f.attachments(t)
		if state.Revision != before.Revision || state.ManualRef == nil || *state.ManualRef != *before.ManualRef || state.ManualPath != nil {
			t.Fatalf("非法请求改变了人工封面或版本，原键 %s、版本 %d，实际 %+v", *before.ManualRef, before.Revision, state)
		}
	}
	for _, tc := range []struct{ name, path string }{
		{"another_release", "Other/image.png"},
		{"outside_root", "../outside.png"},
		{"symlink", "Target/link.png"},
		{"unsupported_format", "Target/image.gif"},
		{"oversize", "Target/large.png"},
	} {
		t.Run("attachment/"+tc.name, func(t *testing.T) {
			response := f.request(t, http.MethodPut, "/artwork", f.attachmentInput(tc.path, before.Revision), uuid.New())
			requireAPIError(t, response, http.StatusBadRequest, "invalid_input")
			requireUnchanged(t)
		})
	}
	// 目录图片在锁外先核对归属并解码：不属于该发行时，即使版本已过期也先报输入无效；属于该发行时才报版本冲突。
	f.seedAttachment(t, "Target/regular.png", "png", 1, 1)
	for _, tc := range []struct {
		name, path, code string
		status           int
	}{
		{"stale_revision/another_release", "Other/image.png", "invalid_input", http.StatusBadRequest},
		{"stale_revision/own_image", "Target/regular.png", "revision_conflict", http.StatusConflict},
	} {
		t.Run("attachment/"+tc.name, func(t *testing.T) {
			response := f.request(t, http.MethodPut, "/artwork", f.attachmentInput(tc.path, before.Revision-1), uuid.New())
			requireAPIError(t, response, tc.status, tc.code)
			requireUnchanged(t)
		})
	}
	for _, tc := range []struct {
		name   string
		data   []byte
		status int
	}{
		{"unsupported_format", unsupported.Bytes(), http.StatusBadRequest},
		{"oversize", oversize, http.StatusRequestEntityTooLarge},
	} {
		t.Run("upload/"+tc.name, func(t *testing.T) {
			response := imageUpload(t, app, &admin, f.path("/artwork/upload"), uuid.New(), before.Revision, tc.data)
			requireAPIError(t, response, tc.status, "invalid_input")
			requireUnchanged(t)
		})
	}
	b3RequireCount(t, app, 1, "SELECT count(*) FROM operations WHERE target_id=$1", f.id)
	b3RequireCount(t, app, 1, "SELECT count(*) FROM release_corrections WHERE release_id=$1 AND field='artwork' AND operation_id=$2", f.id, before.OperationID)
}

func TestPostgreSQLReleaseArtworkUploadAndUndo(t *testing.T) {
	const album = "Upload"
	env := newClaimRescanEnvironment(t, album)
	app, admin := env.application, &env.admin
	id, _ := env.releaseIDs(t, album)
	f := releaseArtworkFixture{app: app, admin: admin, id: id}
	testsupport.CompleteAttentionFixture(t, app.database, id)
	f.requireShownArtwork(t, nil)
	folder := filepath.Join(env.library, album)
	files := func() []string {
		t.Helper()
		var names []string
		requireCurationOK(t, filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
			if err == nil {
				names = append(names, path)
			}
			return err
		}))
		return names
	}
	beforeFiles := files()
	data := externalFixturePNG(t, 11, 13)
	stored, _ := externalArtworkFile(t, app, data)
	revision := f.attachments(t).Revision
	response := imageUpload(t, app, admin, f.path("/artwork/upload"), uuid.New(), revision, data)
	upload := f.receipt(t, response, revision+1)
	state := f.attachments(t)
	if state.ManualPath != nil || state.ManualRef == nil || *state.ManualRef != stored.Key {
		t.Fatalf("上传后的手动封面状态错误，实际 %+v", state)
	}
	f.requireShownArtwork(t, &stored)
	requireExternalArtworkHTTP(t, app, admin, stored, data)
	if got := files(); !reflect.DeepEqual(got, beforeFiles) {
		t.Fatalf("上传修改了音乐目录的文件清单，原有 %v，实际 %v", beforeFiles, got)
	}
	f.undo(t, upload.OperationID)
	f.requireNoManualArtwork(t, upload.Revision+1)
	f.requireShownArtwork(t, nil)
	if item := f.issues(t).ArtworkMissing; item == nil || item.Status != "open" {
		t.Fatalf("撤销上传后应恢复缺封面项，实际 %+v", item)
	}
}

func TestPostgreSQLReleaseArtworkReviewReopensOnEvidenceChange(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	root := b3Root(t, app)
	withImage := seedArtworkRelease(t, app, &admin, root, "With Image")
	noImage := seedArtworkRelease(t, app, &admin, root, "Without Image")
	withImage.seedAttachment(t, "With Image/booklet.png", "png", 7, 9)
	setArtworkWorkState(t, noImage, "done", false)
	testsupport.CompleteAttentionFixture(t, app.database, withImage.id, noImage.id)

	const reason = "已检查，保持没有封面"
	for _, tc := range []struct {
		name   string
		f      releaseArtworkFixture
		read   func(governance.ReleaseIssues) (*governance.ReleaseIssueReview, *string)
		change []func(*testing.T)
	}{
		{"artwork_unselected", withImage, func(issues governance.ReleaseIssues) (*governance.ReleaseIssueReview, *string) {
			if item := issues.ArtworkUnselected; item != nil {
				return &item.ReleaseIssueReview, item.Reason
			}
			return nil, nil
		}, []func(*testing.T){
			func(t *testing.T) {
				withImage.seedAttachment(t, "With Image/notes.png", "png", 10, 12)
				refreshFixtureLayers(t, app, withImage.id)
			},
			func(t *testing.T) {
				mustExec(t, app, "DELETE FROM release_attachments WHERE release_id=$1 AND relative_path=$2", withImage.id, "With Image/notes.png")
				refreshFixtureLayers(t, app, withImage.id)
			},
		}},
		{"artwork_missing", noImage, func(issues governance.ReleaseIssues) (*governance.ReleaseIssueReview, *string) {
			if item := issues.ArtworkMissing; item != nil {
				return &item.ReleaseIssueReview, item.Reason
			}
			return nil, nil
		}, []func(*testing.T){
			func(t *testing.T) {
				mustExec(t, app, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
					VALUES($1,'musicbrainz','release',$2,$3,'manual','high')`, uuid.New(), noImage.id, uuid.New())
			},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, change := range tc.change {
				issues := tc.f.issues(t)
				before, _ := tc.read(issues)
				if before == nil || before.Status != "open" || before.Basis == "" {
					t.Fatalf("应有未核对项，实际 %+v", before)
				}
				body := reviewBody(issues.Revision, tc.name, before.Basis)
				body["reason"] = reason
				response := tc.f.request(t, http.MethodPost, "/issue-review", body, uuid.New())
				requireStewardAPIStatus(t, response, http.StatusOK)
				reviewed, gotReason := tc.read(tc.f.issues(t))
				if reviewed == nil || reviewed.Status != "reviewed" || reviewed.Basis != before.Basis || reviewed.Review == nil ||
					reviewed.Review.Reviewer.ID != admin.id || gotReason == nil || *gotReason != reason {
					t.Fatalf("核对记录或理由不符，实际 %+v / %v", reviewed, gotReason)
				}
				change(t)
				reopened, _ := tc.read(tc.f.issues(t))
				if reopened == nil || reopened.Status != "open" || strings.TrimSpace(reopened.Basis) == "" || reopened.Basis == reviewed.Basis {
					t.Fatalf("依据变化后应重新打开待处理项，旧依据 %s，实际 %+v", reviewed.Basis, reopened)
				}
			}
		})
	}
}
