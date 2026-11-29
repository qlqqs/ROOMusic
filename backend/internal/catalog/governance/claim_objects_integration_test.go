package governance

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func newClaimObjectScenario(t *testing.T) (*claimScenario, string, string) {
	t.Helper()
	f := newCorrectionFixture(t)
	source, target := f.release("旧版本"), f.release("新版本")
	oldTrack := f.trackAt(source, "album/01.flac", "missing")
	newTrack := f.trackAt(target, "album/01.flac", "present")
	return &claimScenario{fixture: f, source: source, target: target}, oldTrack, newTrack
}

func (f *correctionFixture) claimTrackCorrection(track, field, mode string, value any, operation string) {
	f.t.Helper()
	f.exec(`INSERT INTO track_corrections(track_id,field,mode,value,operation_id) VALUES($1,$2,$3,$4::jsonb,$5)`,
		track, field, mode, value, operation)
}

func (f *correctionFixture) claimLink(object, id, source, method string, owner any) string {
	f.t.Helper()
	link := uuid.New()
	f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id)
		VALUES($1,$2,$3,$4,$5,$6,'high',$7)`, link, source, object, id, uuid.New(), method, owner)
	return link
}

func (f *correctionFixture) claimMarker(object, id, subject, value, owner string) string {
	f.t.Helper()
	marker := uuid.New()
	f.exec(`INSERT INTO curation_suppressions(id,target_type,target_id,subject,value_hash,value,operation_id,created_by)
		VALUES($1,$2,$3,$4,$5,to_jsonb($5::text),$6,$7)`, marker, object, id, subject, value, owner, f.actorID)
	return marker
}

func (f *correctionFixture) claimReview(release, issue, owner string) {
	f.t.Helper()
	f.exec(`INSERT INTO release_issue_reviews(release_id,issue,basis,operation_id) VALUES($1,$2,'{"test":"原依据"}',$3)`, release, issue, owner)
}

func (f *correctionFixture) claimDismissal(release, owner string) {
	f.t.Helper()
	f.exec(`INSERT INTO curation_match_dismissals(release_id,source,file_digest,snapshot_id,reason,operation_id)
		VALUES($1,'musicbrainz','旧文件',$2,'合成样本不对应',$3)`, release, uuid.New(), owner)
}

func (f *correctionFixture) claimJSON(query string, args ...any) string {
	f.t.Helper()
	var value string
	if err := f.database.QueryRow(query, args...).Scan(&value); err != nil {
		f.t.Fatal(err)
	}
	return value
}

func (f *correctionFixture) claimTrackRevision(track string) int64 {
	f.t.Helper()
	var revision int64
	if err := f.database.QueryRow(`SELECT edit_revision FROM tracks WHERE id=$1`, track).Scan(&revision); err != nil {
		f.t.Fatal(err)
	}
	return revision
}

func requireClaimError(t *testing.T, err error, wantCode string) {
	t.Helper()
	if status, code, _ := operations.Problem(err); status != 409 || code != wantCode {
		t.Fatalf("认领操作得到 HTTP %d %s，期望 409 %s，错误 %v", status, code, wantCode, err)
	}
}

func TestPostgreSQLClaimCoverageIndependentHolds(t *testing.T) {
	f := newCorrectionFixture(t)
	target := f.release("新版本")
	f.trackAt(target, "replacement/01.flac", "present")
	type testCase struct {
		name    string
		holds   ClaimHolds
		visible bool
		seed    func(placementRelease, string, string)
	}
	link := func(object, id, operation string) { f.claimLink(object, id, "musicbrainz", "exact", operation) }
	cases := []testCase{
		{name: "曲目修正", holds: ClaimHolds{TrackCorrections: 1}, seed: func(_ placementRelease, track, op string) {
			f.claimTrackCorrection(track, "title", "set", `"曲目修正"`, op)
		}},
		{name: "发行人工对应", holds: ClaimHolds{Links: 1}, seed: func(r placementRelease, _, op string) { link("release", r.releaseID, op) }},
		{name: "程序操作经确认", holds: ClaimHolds{Links: 1}, seed: func(r placementRelease, _, op string) {
			f.exec(`UPDATE operations SET origin=jsonb_build_object('source','curation','confirmed_by',$2::text) WHERE id=$1`, op, f.actorID)
			link("release", r.releaseID, op)
		}},
		{name: "人工判定的曲目对应", holds: ClaimHolds{Links: 1}, seed: func(_ placementRelease, track, op string) {
			f.exec(`UPDATE operations SET origin='{"source":"curation","review_decision":"human"}' WHERE id=$1`, op)
			link("track", track, op)
		}},
		{name: "发行不再提出", holds: ClaimHolds{Suppressions: 1}, seed: func(r placementRelease, _, op string) {
			f.claimMarker("release", r.releaseID, "genre", "值", op)
		}},
		{name: "曲目不再提出", holds: ClaimHolds{Suppressions: 1}, seed: func(_ placementRelease, track, op string) {
			f.claimMarker("track", track, "title", "值", op)
		}},
		{name: "字段核对", holds: ClaimHolds{FieldReviews: 1, Reviews: []string{"model_rejected:model_output"}}, seed: func(r placementRelease, _, op string) {
			f.claimReview(r.releaseID, "model_rejected:model_output", op)
		}},
		{name: "程序对应", seed: func(r placementRelease, _, op string) {
			f.exec(`UPDATE operations SET origin='{"source":"curation","review_decision":"program"}' WHERE id=$1`, op)
			link("release", r.releaseID, op)
		}},
		{name: "无操作号的对应", seed: func(r placementRelease, _, _ string) {
			f.claimLink("release", r.releaseID, "musicbrainz", "manual", nil)
		}},
		{name: "其他对象类型", seed: func(r placementRelease, _, op string) {
			link("release_group", r.groupID, op)
			link("artist", r.releaseID, op)
			f.claimMarker("artist", r.releaseID, "title", "值", op)
		}},
		{name: "仅确认不对应", seed: func(r placementRelease, _, op string) { f.claimDismissal(r.releaseID, op) }},
		{name: "并入来源", seed: func(r placementRelease, _, op string) {
			link("release", r.releaseID, op)
			f.exec(`INSERT INTO release_merges(source_release_id,target_release_id,operation_id) VALUES($1,$2,$3)`, r.releaseID, target.releaseID, op)
		}},
		{name: "可见发行", visible: true, seed: func(r placementRelease, _, op string) { link("release", r.releaseID, op) }},
	}
	expected := make(map[string]ClaimHolds)
	linkOnly := ""
	for _, tc := range cases {
		r := f.release(tc.name)
		f.exec(`UPDATE releases SET relative_directory=(SELECT relative_directory FROM releases WHERE id=$2) WHERE id=$1`, target.releaseID, r.releaseID)
		track := f.track(r, tc.name, "missing", 100)
		if tc.visible {
			f.exec(`UPDATE tracks SET source_status='present' WHERE id=$1`, track)
		}
		tc.seed(r, track, f.operation(r.releaseID))
		want := tc.holds
		if want.TrackCorrections+want.Links+want.Suppressions+want.FieldReviews > 0 {
			if want.Reviews == nil {
				want.Reviews = []string{}
			}
			want.Corrections = []string{}
			expected[r.releaseID] = want
		}
		if tc.name == "发行人工对应" {
			linkOnly = r.releaseID
		}
		hints, err := f.governance.LoadClaimHints(t.Context(), target.releaseID)
		if err != nil || (want.Corrections == nil && len(hints) != 0) ||
			(want.Corrections != nil && (len(hints) != 1 || hints[0].ID != r.releaseID)) {
			t.Errorf("%s 提示=%+v，错误 %v", tc.name, hints, err)
		}
		detail, err := f.governance.LoadClaim(t.Context(), r.releaseID)
		if want.Corrections == nil {
			if err == nil {
				t.Errorf("%s 得到了待认领详情", tc.name)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(detail.Holds, want) {
			t.Errorf("%s 详情计数=%+v，期望 %+v，错误 %v", tc.name, detail.Holds, want, err)
		}
		if want.FieldReviews > 0 && (len(detail.Reviews) != 1 || detail.Reviews[0].Issue != want.Reviews[0] ||
			!slices.Equal(detail.ReviewerIDs(), []string{f.actorID})) {
			t.Errorf("字段核对详情=%+v，核对人=%v", detail.Reviews, detail.ReviewerIDs())
		}
	}
	page := f.listClaims(1, 20)
	if page.Total != int64(len(expected)) || len(page.Items) != len(expected) {
		t.Fatalf("待认领列表=%+v，期望 %d 条", page, len(expected))
	}
	for _, entry := range page.Items {
		if want := expected[entry.Release.ID]; !reflect.DeepEqual(entry.Holds, want) {
			t.Errorf("%s 列表计数=%+v，期望 %+v", entry.Release.Title, entry.Holds, want)
		}
	}
	var linkID string
	if err := f.database.QueryRow(`SELECT id::text FROM external_links WHERE object_id=$1`, linkOnly).Scan(&linkID); err != nil {
		t.Fatal(err)
	}
	s := &claimScenario{fixture: f, source: placementRelease{releaseID: linkOnly}, target: target}
	got, _ := s.mustClaim(t)
	if got.Moved.Links != 1 || f.claimJSON(`SELECT object_id::text FROM external_links WHERE id=$1`, linkID) != target.releaseID ||
		s.claimable(linkOnly) {
		t.Fatalf("仅发行人工对应的认领结果=%+v", got)
	}
}

func TestPostgreSQLClaimCoverageSkipsReleaseMetadataReviews(t *testing.T) {
	for _, issue := range []string{IssueCategoryUnidentified, IssueCategoryCorrectionShelved} {
		t.Run(issue, func(t *testing.T) {
			s, _, _ := newClaimObjectScenario(t)
			f := s.fixture
			source, target := s.source.releaseID, s.target.releaseID
			owner := f.operation(source)
			f.claimReview(source, issue, owner)
			basis, _ := f.storedReview(source, issue)

			page := f.listClaims(1, 10)
			if page.Total != 1 || len(page.Items) != 1 || page.Items[0].Release.ID != source ||
				!slices.Equal(page.Items[0].Holds.Reviews, []string{issue}) {
				t.Fatalf("仅有 %s 核对时的待认领列表 = %+v", issue, page)
			}
			preview := s.preview(t)
			if len(preview.Items) != 1 {
				t.Fatalf("仅有 %s 核对时的预览 = %+v", issue, preview.Items)
			}
			item := preview.Items[0]
			if item.Kind != ClaimKindReview || item.Issue != issue || item.Action != ClaimActionSkip ||
				item.Reason != ClaimSkipNotTransferable || item.Effect != "" {
				t.Fatalf("预览的核对项 = %+v", item)
			}

			result, claim := s.mustClaim(t)
			if len(result.Moved.Reviews) != 0 || !slices.Equal(result.Skipped.Reviews, []string{issue}) {
				t.Fatalf("执行结果 = %+v", result)
			}
			if len(s.reviewIssues(source)) != 0 || len(s.reviewIssues(target)) != 0 || s.claimable(source) {
				t.Fatal("认领后应清除旧核对，目标不应收到核对，旧发行应离开待认领列表")
			}

			s.mustRevertClaim(t, claim.OperationID)
			if gotBasis, gotOwner := f.storedReview(source, issue); gotBasis != basis || gotOwner != owner {
				t.Fatalf("撤销后核对为 (%s, %s)，期望 (%s, %s)", gotBasis, gotOwner, basis, owner)
			}
			if len(s.reviewIssues(target)) != 0 || !s.claimable(source) {
				t.Fatal("撤销后只有旧发行应恢复核对与待认领状态")
			}
		})
	}
}

func TestPostgreSQLClaimCoverageTrackPairs(t *testing.T) {
	s, physicalOld, physicalNew := newClaimObjectScenario(t)
	f := s.fixture
	owner := f.operation(s.source.releaseID)
	addTracks := func(path string) (string, string) {
		return f.trackAt(s.source, path, "missing"), f.trackAt(s.target, path, "present")
	}
	cue := func(track, sheet, parent string, frame int) {
		f.exec(`UPDATE tracks SET source_kind='cue_virtual',cue_sheet_path=$2,cue_parent_relative_path=$3,
			cue_referenced_file=$3,cue_index_frames=$4,cue_end_frames=$4+7500 WHERE id=$1`, track, sheet, parent, frame)
	}
	cueOld, cueNew := addTracks("cue/01.cue#1")
	cue(cueOld, "cue/01.cue", "cue/01.flac", 150)
	cue(cueNew, "cue/01.cue", "cue/01.flac", 150)
	expected := map[string]string{physicalOld: physicalNew, cueOld: cueNew}
	for _, tc := range []struct {
		path, sheet, parent string
		frame               int
	}{
		{"wrong-sheet.cue#1", "other.cue", "disc.flac", 150},
		{"wrong-parent.cue#1", "disc.cue", "other.flac", 150},
		{"wrong-frame.cue#1", "disc.cue", "disc.flac", 300},
	} {
		oldTrack, newTrack := addTracks(tc.path)
		cue(oldTrack, "disc.cue", "disc.flac", 150)
		cue(newTrack, tc.sheet, tc.parent, tc.frame)
		expected[oldTrack] = ""
	}
	wrongKindOld, wrongKindNew := addTracks("wrong-kind.flac")
	cue(wrongKindNew, "disc.cue", "disc.flac", 150)
	expected[wrongKindOld] = ""
	wrongRootOld, wrongRootNew := addTracks("wrong-root.flac")
	otherRoot := uuid.New()
	f.exec(`INSERT INTO library_roots(id,path,status,revision) VALUES($1,'/other-library','active',1)`, otherRoot)
	f.exec(`UPDATE tracks SET source_root_id=$2 WHERE id=$1`, wrongRootNew, otherRoot)
	expected[wrongRootOld] = ""
	notPresentOld, notPresentNew := addTracks("not-present.flac")
	f.exec(`UPDATE tracks SET source_status='missing' WHERE id=$1`, notPresentNew)
	expected[notPresentOld] = ""
	ambiguousOld, _ := addTracks("two-old.flac")
	ambiguousOld2 := f.trackAt(s.source, "two-old.flac", "missing")
	expected[ambiguousOld], expected[ambiguousOld2] = "", ""
	multipleNewOld, _ := addTracks("two-new.flac")
	// 没有来源身份的曲目可复用路径，用来模拟无法唯一对应的候选。
	duplicateNew := f.track(s.target, "另一候选", "present", 100)
	f.exec(`UPDATE tracks SET relative_path='two-new.flac' WHERE id=$1`, duplicateNew)
	expected[multipleNewOld] = ""
	unmatched := f.trackAt(s.source, "removed.flac", "missing")
	expected[unmatched] = ""
	for track := range expected {
		f.claimTrackCorrection(track, "title", "set", `"旧修正"`, owner)
	}
	remounted := f.trackAt(s.target, "remounted.flac", "present")
	remountedKey := "uncertain:" + remounted + ":title"
	f.claimReview(s.source.releaseID, remountedKey, owner)
	testsupport.RefreshFieldLayers(t, f.database, s.source.releaseID, s.target.releaseID)
	preview := s.preview(t)
	if len(preview.Items) != len(expected)+1 {
		t.Fatalf("配对预览=%+v", preview.Items)
	}
	for _, item := range preview.Items {
		if item.Kind == ClaimKindReview {
			if item.Issue != remountedKey || item.ToIssue != remountedKey || item.Track != remounted ||
				item.ToTrack != remounted || item.Action != ClaimActionMove || item.Effect != ClaimEffectNoIssue {
				t.Errorf("原 ID 改挂的核对预览=%+v", item)
			}
			continue
		}
		want, exists := expected[item.Track]
		if !exists || item.ToTrack != want || item.TrackTitle == "" || item.Disc != 1 || item.Position < 1 ||
			(want == "" && (item.Action != ClaimActionSkip || item.Reason != ClaimSkipNoMatchingTrack)) ||
			(want != "" && item.Action != ClaimActionMove) {
			t.Errorf("曲目配对预览=%+v，期望去向 %q", item, want)
		}
	}

	result, claim := s.mustClaim(t)
	if result.Moved.TrackCorrections != 2 || result.Skipped.TrackCorrections != len(expected)-2 ||
		!slices.Equal(result.Moved.Reviews, []string{remountedKey}) {
		t.Fatalf("配对认领结果=%+v", result)
	}
	for oldTrack, newTrack := range expected {
		if got := f.claimJSON(`SELECT count(*)::text FROM track_corrections WHERE track_id=$1`, oldTrack); got != "0" {
			t.Errorf("旧曲目 %s 还留有 %s 项修正", oldTrack, got)
		}
		if newTrack != "" && f.claimJSON(`SELECT operation_id::text FROM track_corrections WHERE track_id=$1 AND field='title'`, newTrack) != claim.OperationID {
			t.Errorf("配上的新曲目 %s 没有收到修正", newTrack)
		}
	}
	if !slices.Equal(s.reviewIssues(s.target.releaseID), []string{remountedKey}) ||
		f.claimTrackRevision(remounted) != 2 {
		t.Fatal("原 ID 改挂的核对未迁移或曲目版本号错误")
	}
}

func TestPostgreSQLClaimCoverageTrackCorrectionOnly(t *testing.T) {
	s, oldTrack, newTrack := newClaimObjectScenario(t)
	f := s.fixture
	owner := f.operation(s.source.releaseID)
	f.claimTrackCorrection(oldTrack, "title", "set", `"更正曲名"`, owner)
	// 扫描字段尚未投影时，有效碟号为空，也应能预览并迁移。
	if preview := s.preview(t); len(preview.Items) != 1 || preview.Items[0].Disc != 0 || preview.Items[0].ToTrack != newTrack {
		t.Fatalf("有效碟号为空的预览=%+v", preview.Items)
	}
	result, claim := s.mustClaim(t)
	if result.Moved.TrackCorrections != 1 || s.claimable(s.source.releaseID) {
		t.Fatalf("仅曲目修正的认领结果=%+v", result)
	}
	const correctionOwner = `SELECT coalesce((SELECT operation_id::text FROM track_corrections WHERE track_id=$1 AND field='title'),'')`
	if got := f.claimJSON(correctionOwner, newTrack); got != claim.OperationID || f.claimJSON(correctionOwner, oldTrack) != "" {
		t.Fatalf("迁移修正的操作号=%s，期望 %s", got, claim.OperationID)
	}
	if got := f.claimJSON(`SELECT title FROM track_effective WHERE id=$1`, newTrack); got != "更正曲名" {
		t.Errorf("认领后的有效曲名=%q", got)
	}
	s.mustRevertClaim(t, claim.OperationID)
	if f.claimJSON(correctionOwner, oldTrack) != owner || f.claimJSON(correctionOwner, newTrack) != "" || !s.claimable(s.source.releaseID) {
		t.Fatal("撤销后仅曲目修正的旧版本应恢复待认领，新曲目的修正应清除")
	}
}

func TestPostgreSQLClaimCoverageMovesAndRestoresObjects(t *testing.T) {
	s, oldTrack, newTrack := newClaimObjectScenario(t)
	f := s.fixture
	owner := f.operation(s.source.releaseID)
	source, target := s.source.releaseID, s.target.releaseID
	unmatched := f.trackAt(s.source, "removed.flac", "missing")
	unrelated := f.trackAt(s.target, "unrelated.flac", "present")
	f.claimTrackCorrection(oldTrack, "lyrics", "null", nil, owner)
	f.claimTrackCorrection(oldTrack, "role_credits", "set", `[{"role":"composer","name":"合成作曲家"}]`, owner)
	releaseLink := f.claimLink("release", source, "musicbrainz", "exact", owner)
	trackLink := f.claimLink("track", oldTrack, "musicbrainz", "exact", owner)
	unmatchedLink := f.claimLink("track", unmatched, "musicbrainz", "exact", owner)
	releaseMarker := f.claimMarker("release", source, "genre", "发行值", owner)
	trackMarker := f.claimMarker("track", oldTrack, "title", "曲目值一", owner)
	otherTrackMarker := f.claimMarker("track", oldTrack, "title", "曲目值二", owner)
	unmatchedMarker := f.claimMarker("track", unmatched, "title", "未配对", owner)
	releaseReview := "model_rejected:model_output"
	oldReview, newReview := "uncertain:"+oldTrack+":title", "uncertain:"+newTrack+":title"
	unmatchedReview := "uncertain:" + unmatched + ":title"
	f.claimReview(source, releaseReview, owner)
	f.claimReview(source, oldReview, owner)
	f.claimReview(source, unmatchedReview, owner)
	f.claimDismissal(source, owner)

	const rows = `SELECT jsonb_build_object(
	  'corrections', (SELECT jsonb_agg(c ORDER BY track_id,field) FROM track_corrections c),
	  'links', (SELECT jsonb_agg(l ORDER BY id) FROM external_links l),
	  'markers', (SELECT jsonb_agg(s ORDER BY id) FROM curation_suppressions s),
	  'reviews', (SELECT jsonb_agg(r ORDER BY release_id,issue) FROM release_issue_reviews r),
	  'dismissals', (SELECT jsonb_agg(d ORDER BY release_id) FROM curation_match_dismissals d))::text`
	before := f.claimJSON(rows)
	f.exec(`INSERT INTO catalog_attention_items(release_id,track_id,field,kind,basis) VALUES($1,$2,'title','uncertain','{"test":"原依据"}')`,
		target, newTrack)
	preview := s.preview(t)
	moved, skipped := 0, 0
	for _, item := range preview.Items {
		switch {
		case item.Track == unmatched:
			skipped++
			if item.Action != ClaimActionSkip || item.Reason != ClaimSkipNoMatchingTrack || item.ToTrack != "" {
				t.Errorf("未配对条目=%+v", item)
			}
		case item.Kind == ClaimKindMatchDismissal:
			skipped++
			if item.Action != ClaimActionSkip || item.Reason != ClaimSkipNotTransferable || item.Object != "release" || item.Source != "musicbrainz" {
				t.Errorf("确认不对应条目=%+v", item)
			}
		default:
			moved++
			if item.Action != ClaimActionMove || (item.Track != "" && item.ToTrack != newTrack) ||
				(item.Issue == oldReview && (item.ToIssue != newReview || item.Effect != ClaimEffectValid)) {
				t.Errorf("可迁条目=%+v", item)
			}
		}
	}
	if moved != 9 || skipped != 4 {
		t.Fatalf("预览迁移 %d 项、跳过 %d 项，条目=%+v", moved, skipped, preview.Items)
	}
	f.exec(`UPDATE catalog_attention_items SET basis='{"test":"新依据"}' WHERE release_id=$1 AND track_id=$2`, target, newTrack)
	changed := s.preview(t)
	index := slices.IndexFunc(changed.Items, func(item ClaimItem) bool { return item.Issue == oldReview })
	if index < 0 || changed.Items[index].Effect != ClaimEffectStale || changed.Token != preview.Token {
		t.Fatalf("配对曲目的依据变化后预览=%+v", changed)
	}

	result, claim := s.mustClaim(t)
	wantMoved := claimObjectCounts{TrackCorrections: 2, Links: 2, Suppressions: 3}
	wantSkipped := claimObjectCounts{Links: 1, Suppressions: 1, MatchDismissals: 1}
	if result.Moved.claimObjectCounts != wantMoved || result.Skipped.claimObjectCounts != wantSkipped ||
		!slices.Equal(result.Moved.Reviews, []string{releaseReview, oldReview}) ||
		!slices.Equal(result.Skipped.Reviews, []string{unmatchedReview}) {
		t.Fatalf("执行的迁移和跳过计数=%+v", result)
	}
	for _, tc := range []struct {
		table, objectColumn, id, destination string
	}{
		{"external_links", "object_id", releaseLink, target},
		{"external_links", "object_id", trackLink, newTrack},
		{"external_links", "object_id", unmatchedLink, ""},
		{"curation_suppressions", "target_id", releaseMarker, target},
		{"curation_suppressions", "target_id", trackMarker, newTrack},
		{"curation_suppressions", "target_id", otherTrackMarker, newTrack},
		{"curation_suppressions", "target_id", unmatchedMarker, ""},
	} {
		query := fmt.Sprintf("SELECT coalesce((SELECT %s::text FROM %s WHERE id=$1 AND operation_id=$2),'')", tc.objectColumn, tc.table)
		if got := f.claimJSON(query, tc.id, owner); got != tc.destination {
			t.Errorf("%s 行 %s 的新归属=%q，期望 %q", tc.table, tc.id, got, tc.destination)
		}
	}
	for field, want := range map[string]string{"lyrics": "null", "role_credits": `[{"name": "合成作曲家", "role": "composer"}]`} {
		if got := f.claimJSON(`SELECT coalesce(value::text,mode) FROM track_corrections WHERE track_id=$1 AND field=$2 AND operation_id=$3`,
			newTrack, field, claim.OperationID); got != want {
			t.Errorf("迁移的 %s=%s，期望 %s", field, got, want)
		}
	}
	if got := f.claimJSON(`SELECT count(*)::text FROM track_corrections WHERE track_id=$1`, oldTrack); got != "0" {
		t.Errorf("旧曲目仍留有 %s 项修正", got)
	}
	for _, issue := range []string{releaseReview, newReview} {
		basis, op := f.storedReview(target, issue)
		if basis != `{"test": "原依据"}` || op != owner {
			t.Errorf("迁移核对 %s 依据=%s 操作=%s", issue, basis, op)
		}
	}
	if len(s.reviewIssues(source)) != 0 || f.claimJSON(`SELECT operation_id::text FROM curation_match_dismissals WHERE release_id=$1`, source) != owner ||
		s.claimable(source) {
		t.Fatal("来源核对应清除，确认不对应应保留，来源应离开待认领")
	}
	description := claimObjectDescription(t, s, claim.OperationID)
	changes := description.Changes.(claimChanges)
	if !description.Revertible || changes.Moved.claimObjectCounts != wantMoved || changes.Skipped.claimObjectCounts != wantSkipped ||
		!slices.Equal(result.Moved.Reviews, changes.Moved.Reviews) || !slices.Equal(result.Skipped.Reviews, changes.Skipped.Reviews) {
		t.Errorf("操作摘要=%+v，迁移=%+v，跳过=%+v", description, changes.Moved, changes.Skipped)
	}
	for _, track := range []string{oldTrack, newTrack, unmatched} {
		if f.claimTrackRevision(track) != 2 {
			t.Errorf("曲目 %s 在认领时应加一次版本号", track)
		}
	}
	s.mustRevertClaim(t, claim.OperationID)
	if got := f.claimJSON(rows); got != before {
		t.Fatalf("撤销后人工状态=%s\n期望 %s", got, before)
	}
	for _, track := range []string{oldTrack, newTrack, unmatched} {
		if f.claimTrackRevision(track) != 3 {
			t.Errorf("曲目 %s 在撤销时应再加一次版本号", track)
		}
	}
	if f.claimTrackRevision(unrelated) != 1 || f.revisionOf(source) != 3 || f.revisionOf(target) != 3 {
		t.Fatal("无关曲目的版本号应保持为 1，两侧发行应各加两次")
	}
}

func claimObjectDescription(t *testing.T, s *claimScenario, operationID string) operations.Description {
	t.Helper()
	record, err := operations.Load(t.Context(), s.fixture.database, operationID)
	if err != nil {
		t.Fatal(err)
	}
	descriptions, err := ClaimOperations().Describe(t.Context(), s.fixture.database, []operations.Record{record})
	if err != nil {
		t.Fatal(err)
	}
	return descriptions[operationID]
}

func TestPostgreSQLClaimCoverageSkipsOccupiedAndRestoresDependencies(t *testing.T) {
	s, oldTrack, newTrack := newClaimObjectScenario(t)
	f := s.fixture
	source, target := s.source.releaseID, s.target.releaseID
	oldOp, newOp := f.operation(source), f.operation(target)
	f.exec(`UPDATE operations SET origin='{"source":"curation"}' WHERE id=$1`, newOp)
	f.claimTrackCorrection(oldTrack, "title", "set", `"旧修正"`, oldOp)
	f.claimTrackCorrection(newTrack, "title", "set", `"新修正"`, newOp)
	basis := f.claimLink("release", source, "musicbrainz", "exact", oldOp)
	f.claimLink("release", target, "musicbrainz", "exact", newOp)
	artist := f.claimLink("artist", uuid.New(), "musicbrainz", "split_credit", oldOp)
	f.exec(`INSERT INTO release_match_credit_parts(release_id,role,position,local_text,name,artist_mbid,artist_link_id,basis_link_id,operation_id)
		VALUES($1,'release_artist',1,'艺术家','合成艺人',$2,$3,$4,$5)`, source, uuid.New(), artist, basis, oldOp)
	f.exec(`INSERT INTO curation_match_names(release_id,target_type,target_id,field,mb_value,external_id,basis_link_id,basis_operation_id)
		VALUES($1,'release',$1,'artist','合成艺人','合成外部编号',$2,$3)`, source, basis, oldOp)
	f.claimMarker("track", oldTrack, "title", "同值", oldOp)
	f.claimMarker("track", newTrack, "title", "同值", newOp)
	oldReview, newReview := "uncertain:"+oldTrack+":title", "uncertain:"+newTrack+":title"
	f.claimReview(source, oldReview, oldOp)
	f.claimReview(target, newReview, newOp)
	f.claimDismissal(source, oldOp)

	const snapshot = `SELECT jsonb_build_object(
	  'corrections',(SELECT jsonb_agg(c ORDER BY track_id,field) FROM track_corrections c WHERE $1::uuid IS NULL OR c.track_id=$1),
	  'links',(SELECT jsonb_agg(l ORDER BY id) FROM external_links l WHERE $2::uuid IS NULL OR l.object_id=$2),
	  'markers',(SELECT jsonb_agg(m ORDER BY id) FROM curation_suppressions m WHERE $1::uuid IS NULL OR m.target_id=$1),
	  'reviews',(SELECT jsonb_agg(r ORDER BY release_id,issue) FROM release_issue_reviews r WHERE $2::uuid IS NULL OR r.release_id=$2),
	  'names',(SELECT jsonb_agg(n ORDER BY release_id,field) FROM curation_match_names n WHERE $2::uuid IS NULL OR n.release_id=$2),
	  'parts',(SELECT jsonb_agg(p ORDER BY release_id,position) FROM release_match_credit_parts p WHERE $2::uuid IS NULL OR p.release_id=$2))::text`
	before, destination := f.claimJSON(snapshot, nil, nil), f.claimJSON(snapshot, newTrack, target)
	wantReasons := map[string]string{ClaimKindTrackCorrection: ClaimSkipTargetHasCorrection,
		ClaimKindExternalLink: ClaimSkipTargetHasLink, ClaimKindSuppression: ClaimSkipTargetHasSuppression,
		ClaimKindReview: ClaimSkipTargetHasReview, ClaimKindMatchDismissal: ClaimSkipNotTransferable}
	preview := s.preview(t)
	if len(preview.Items) != len(wantReasons) {
		t.Fatalf("同键跳过预览=%+v", preview.Items)
	}
	for _, item := range preview.Items {
		if item.Action != ClaimActionSkip || item.Reason != wantReasons[item.Kind] ||
			(item.Kind == ClaimKindReview && item.ToIssue != newReview) {
			t.Errorf("同键跳过项=%+v", item)
		}
	}
	result, claim := s.mustClaim(t)
	if result.Moved.claimObjectCounts != (claimObjectCounts{}) || len(result.Moved.Reviews) != 0 ||
		result.Skipped.claimObjectCounts != (claimObjectCounts{TrackCorrections: 1, Links: 1, Suppressions: 1, MatchDismissals: 1}) ||
		!slices.Equal(result.Skipped.Reviews, []string{oldReview}) {
		t.Fatalf("全部跳过的执行结果=%+v", result)
	}
	if got := f.claimJSON(snapshot, nil, nil); got != destination || s.claimable(source) ||
		f.claimJSON(`SELECT operation_id::text FROM curation_match_dismissals WHERE release_id=$1`, source) != oldOp {
		t.Fatalf("全部跳过后的状态=%s，期望目标状态 %s", got, destination)
	}
	s.mustRevertClaim(t, claim.OperationID)
	if got := f.claimJSON(snapshot, nil, nil); got != before {
		t.Fatalf("撤销未逐行恢复原值和级联删除的依赖，得到 %s，期望 %s", got, before)
	}
}

func TestPostgreSQLClaimCoverageRejectsStalePreview(t *testing.T) {
	for _, change := range []string{"扫描改变配对", "旧曲目版本号", "新曲目版本号", "同键替换标记", "同来源替换人工对应"} {
		t.Run(change, func(t *testing.T) {
			s, oldTrack, newTrack := newClaimObjectScenario(t)
			f := s.fixture
			op := f.operation(s.source.releaseID)
			f.claimTrackCorrection(oldTrack, "title", "set", `"旧修正"`, op)
			markerID := f.claimMarker("track", oldTrack, "title", "标记值", op)
			linkID := f.claimLink("track", oldTrack, "musicbrainz", "exact", op)
			f.trackAt(s.target, "another.flac", "present")
			preview := s.preview(t)
			switch change {
			case "扫描改变配对":
				f.exec(`UPDATE tracks SET source_status='missing',source_identity=NULL WHERE id=$1`, newTrack)
				f.trackAt(s.target, "album/01.flac", "present")
			case "旧曲目版本号":
				f.exec(`UPDATE tracks SET edit_revision=edit_revision+1 WHERE id=$1`, oldTrack)
			case "新曲目版本号":
				f.exec(`UPDATE tracks SET edit_revision=edit_revision+1 WHERE id=$1`, newTrack)
			case "同键替换标记":
				f.exec(`UPDATE curation_suppressions SET id=$2 WHERE id=$1`, markerID, uuid.New())
			case "同来源替换人工对应":
				f.exec(`UPDATE external_links SET id=$2 WHERE id=$1`, linkID, uuid.New())
			}
			if s.preview(t).Token == preview.Token {
				t.Fatal("变动后令牌仍相同")
			}
			before := f.operationCount()
			_, err := s.claimWith(s.request(preview))
			requireClaimError(t, err, "claim_changed")
			if f.operationCount() != before || f.revisionOf(s.source.releaseID) != preview.SourceRevision ||
				f.revisionOf(s.target.releaseID) != preview.Revision || !s.claimable(s.source.releaseID) {
				t.Fatal("拒绝过期令牌后留下了认领改动")
			}
		})
	}
}

func TestPostgreSQLClaimCoverageRevertRejectsChangedOrMissingTracks(t *testing.T) {
	for _, change := range []string{"旧曲目版本号", "新曲目版本号", "旧曲目消失", "新曲目消失"} {
		t.Run(change, func(t *testing.T) {
			s, oldTrack, newTrack := newClaimObjectScenario(t)
			f := s.fixture
			op := f.operation(s.source.releaseID)
			marker := f.claimMarker("track", oldTrack, "title", "标记值", op)
			link := f.claimLink("release", s.source.releaseID, "musicbrainz", "exact", op)
			_, claim := s.mustClaim(t)
			if !claimObjectDescription(t, s, claim.OperationID).Revertible {
				t.Fatal("认领完成后应可撤销")
			}
			track := oldTrack
			if strings.HasPrefix(change, "新") {
				track = newTrack
			}
			if strings.HasSuffix(change, "消失") {
				f.exec(`DELETE FROM tracks WHERE id=$1`, track)
			} else {
				f.exec(`UPDATE tracks SET edit_revision=edit_revision+1 WHERE id=$1`, track)
			}
			if claimObjectDescription(t, s, claim.OperationID).Revertible {
				t.Fatal("相关曲目变化后摘要仍为可撤销")
			}
			before := f.operationCount()
			_, err := s.revertClaim(claim.OperationID)
			requireClaimError(t, err, "revert_conflict")
			if before != f.operationCount() || f.revisionOf(s.source.releaseID) != 2 || f.revisionOf(s.target.releaseID) != 2 ||
				f.claimJSON(`SELECT target_id::text FROM curation_suppressions WHERE id=$1`, marker) != newTrack ||
				f.claimJSON(`SELECT object_id::text FROM external_links WHERE id=$1`, link) != s.target.releaseID {
				t.Fatal("撤销冲突留下了部分改动")
			}
		})
	}
}

func TestPostgreSQLClaimCoverageRevertLegacyState(t *testing.T) {
	s, oldTrack, newTrack := newClaimObjectScenario(t)
	f := s.fixture
	source, target := s.source.releaseID, s.target.releaseID
	f.correct(source, "title", "旧标题修正")
	f.claimReview(source, "grouping", f.operation(source))
	_, claim := s.mustClaim(t)
	// 重现旧版写出的记录形状，包括只记录旧核对键的前后态。
	f.exec(`UPDATE operations SET before_state=before_state-ARRAY['track_pairs','track_revisions','link_dependencies'],
		after_state=after_state-ARRAY['track_pairs','track_revisions','link_dependencies'] WHERE id=$1`, claim.OperationID)
	for _, side := range []string{"source", "target"} {
		f.exec(`UPDATE operations SET before_state=before_state#-ARRAY[$2::text,'track_corrections']#-ARRAY[$2,'links']#-ARRAY[$2,'suppressions']#-ARRAY[$2,'dismissals'],
			after_state=after_state#-ARRAY[$2,'track_corrections']#-ARRAY[$2,'links']#-ARRAY[$2,'suppressions']#-ARRAY[$2,'dismissals'] WHERE id=$1`, claim.OperationID, side)
	}
	for _, side := range []struct{ release, track string }{{source, oldTrack}, {target, newTrack}} {
		op := f.operation(side.release)
		f.claimTrackCorrection(side.track, "lyrics", "null", nil, op)
		f.claimLink("release", side.release, "musicbrainz", "exact", op)
		f.claimMarker("track", side.track, "title", "标记值", op)
		f.claimReview(side.release, "uncertain:"+side.track+":title", op)
		f.claimDismissal(side.release, op)
	}
	const currentState = `SELECT jsonb_build_object(
		'corrections',(SELECT jsonb_agg(c ORDER BY track_id,field) FROM track_corrections c),
		'links',(SELECT jsonb_agg(l ORDER BY id) FROM external_links l),
		'markers',(SELECT jsonb_agg(s ORDER BY id) FROM curation_suppressions s),
		'field_reviews',(SELECT jsonb_agg(r ORDER BY release_id,issue) FROM release_issue_reviews r WHERE strpos(issue,':')>0),
		'dismissals',(SELECT jsonb_agg(d ORDER BY release_id) FROM curation_match_dismissals d))::text`
	before := f.claimJSON(currentState)
	s.mustRevertClaim(t, claim.OperationID)
	if got := f.claimJSON(currentState); got != before {
		t.Fatalf("撤销旧记录改动了记录范围外的状态，得到 %s，期望 %s", got, before)
	}
	if !slices.Contains(s.reviewIssues(source), "grouping") || slices.Contains(s.reviewIssues(target), "grouping") ||
		!slices.Equal(s.correctionFields(source), []string{"title"}) || len(s.correctionFields(target)) != 0 {
		t.Fatal("旧记录中的发行修正或核对未恢复")
	}
}

func TestPostgreSQLClaimCoverageWaitsForScanBeforeRecheckingPair(t *testing.T) {
	s, oldTrack, newTrack := newClaimObjectScenario(t)
	f := s.fixture
	f.claimTrackCorrection(oldTrack, "title", "set", `"旧修正"`, f.operation(s.source.releaseID))
	f.trackAt(s.target, "still-present.flac", "present")
	preview := s.preview(t)
	scan, err := f.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer scan.Rollback()
	if err := writegate.Lock(t.Context(), scan); err != nil {
		t.Fatal(err)
	}
	if _, err := scan.ExecContext(t.Context(), `UPDATE tracks SET source_status='missing' WHERE id=$1`, newTrack); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { _, err := s.claimWith(s.request(preview)); result <- err }()
	waitForClaimWaiter(t, f, "pg_advisory_xact_lock")
	if err := scan.Commit(); err != nil {
		t.Fatal(err)
	}
	requireClaimError(t, <-result, "claim_changed")
	if got := s.preview(t).Items[0]; got.Action != ClaimActionSkip || got.Reason != ClaimSkipNoMatchingTrack {
		t.Fatalf("扫描提交后认领计划=%+v", got)
	}
}

func TestPostgreSQLClaimCoverageOriginalTrackCorrectionRevertLock(t *testing.T) {
	s, oldTrack, _ := newClaimObjectScenario(t)
	f := s.fixture
	f.exec(`UPDATE tracks SET source_status='present' WHERE id=$1`, oldTrack)
	request := TrackCorrectionRequest{TrackID: oldTrack, ExpectedRevision: 1,
		Changes: map[string]CorrectionChange{"title": {Mode: catalog.CorrectionSet, Text: "曲目修正"}}}
	original, err := operations.Run(t.Context(), f.database, operations.Spec{
		ActorID: f.actorID, Type: TypeTrackCorrection, Key: uuid.New(), Fingerprint: request.Fingerprint(), RequestID: "test",
	}, TrackCorrectionExecutor(request))
	if err != nil {
		t.Fatal(err)
	}
	s.hide()
	preview := s.preview(t)
	holder, err := f.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	if err := writegate.Lock(t.Context(), holder); err != nil {
		t.Fatal(err)
	}
	claimed, reverted := make(chan error, 1), make(chan error, 1)
	go func() { _, err := s.claimWith(s.request(preview)); claimed <- err }()
	waitForClaimWaiter(t, f, "pg_advisory_xact_lock")
	go func() { _, err := f.revertQuiet(TrackCorrectionOperations(), original.OperationID); reverted <- err }()
	waitForClaimWaiter(t, f, "FOR UPDATE")
	if err := holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-claimed; err != nil {
		t.Fatalf("认领与原修正撤销交错时失败：%v", err)
	}
	if status, code, _ := operations.Problem(<-reverted); status != 404 && status != 409 {
		t.Fatalf("撤销不可见来源的曲目修正返回 %d %s", status, code)
	}
}

func TestPostgreSQLClaimCoverageLargePlanAndPredicate(t *testing.T) {
	s, _, _ := newClaimObjectScenario(t)
	f := s.fixture
	owner := f.operation(s.source.releaseID)
	// 构造 600 张发行，每张 12 首曲目；保留可见发行、无人工状态的旧发行和少量旧对应。
	f.exec(`WITH groups AS (
		INSERT INTO release_groups(id) SELECT gen_random_uuid() FROM generate_series(1,600) RETURNING id
	), albums AS (
		INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory)
		SELECT gen_random_uuid(),id,'批量合成发行','合成艺人',$1,id::text FROM groups RETURNING id
	), discs AS (
		INSERT INTO media(id,release_id,position) SELECT gen_random_uuid(),id,1 FROM albums RETURNING id
	)
	INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at)
	SELECT gen_random_uuid(),discs.id,n,'合成曲目','合成艺人',$1,discs.id||'/'||n,
	       CASE WHEN substr(discs.id::text,1,1)<'8' THEN 'missing' ELSE 'present' END,now()
	FROM discs CROSS JOIN generate_series(1,12) n`, f.rootID)
	f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
		SELECT gen_random_uuid(),'musicbrainz','track',id,id::text,'exact','high' FROM tracks WHERE position=1`)
	for i := range 17 {
		path := fmt.Sprintf("large/%02d.flac", i)
		oldTrack := f.trackAt(s.source, path, "missing")
		f.trackAt(s.target, path, "present")
		f.claimTrackCorrection(oldTrack, "title", "set", `"人工标题"`, owner)
		f.claimMarker("track", oldTrack, "title", "忽略值", owner)
	}
	f.exec(`ANALYZE releases,media,tracks,track_corrections,external_links,operations,curation_suppressions`)
	if page := f.listClaims(1, 20); page.Total != 1 || len(page.Items) != 1 || page.Items[0].Release.ID != s.source.releaseID ||
		page.Items[0].Holds.TrackCorrections != 17 || page.Items[0].Holds.Suppressions != 17 {
		t.Fatalf("多曲库的待认领结果=%+v", page)
	}
	logPlan := func(t *testing.T, q operations.Queryer) {
		var planJSON string
		if err := q.QueryRowContext(t.Context(), `EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) SELECT releases.id FROM `+releasesql.ReleaseSource+
			` WHERE `+releaseClaimablePredicate).Scan(&planJSON); err != nil {
			t.Fatal(err)
		}
		type planNode struct {
			NodeType   string     `json:"Node Type"`
			Table      string     `json:"Relation Name"`
			Index      string     `json:"Index Name"`
			IndexCond  string     `json:"Index Cond"`
			ActualRows float64    `json:"Actual Rows"`
			Loops      float64    `json:"Actual Loops"`
			SharedHits int        `json:"Shared Hit Blocks"`
			Plans      []planNode `json:"Plans"`
		}
		var explain []struct {
			Plan         planNode
			Milliseconds float64 `json:"Execution Time"`
		}
		if err := json.Unmarshal([]byte(planJSON), &explain); err != nil || len(explain) != 1 || explain[0].Plan.ActualRows != 1 {
			t.Fatalf("多曲库执行计划根节点行数不符：%+v，错误 %v", explain, err)
		}
		t.Logf("602 张发行的认领谓词耗时 %.2f ms，命中共享缓冲区 %d 块", explain[0].Milliseconds, explain[0].Plan.SharedHits)
		nodes := []planNode{explain[0].Plan}
		for len(nodes) > 0 {
			node := nodes[len(nodes)-1]
			nodes = append(nodes[:len(nodes)-1], node.Plans...)
			if slices.Contains([]string{"external_links", "track_corrections", "curation_suppressions"}, node.Table) ||
				strings.HasPrefix(node.Index, "external_links_") || strings.HasPrefix(node.Index, "curation_suppressions_") {
				table := node.Table
				if table == "" {
					table = node.Index
				}
				t.Logf("%s 使用 %s，循环 %.0f 次，共享缓冲区命中 %d 块，索引 %q，条件 %q",
					table, node.NodeType, node.Loops, node.SharedHits, node.Index, node.IndexCond)
			}
		}
	}
	logPlan(t, f.database)
	t.Run("more_suppressions", func(t *testing.T) {
		// 只在执行计划诊断时补充可见发行的标记。
		tx, err := f.database.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		result, err := tx.ExecContext(t.Context(), `INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,operation_id,created_by)
			SELECT 'track',id,'title','claim-perf-value','null'::jsonb,$1,$2 FROM tracks WHERE source_status='present' AND position>1`, owner, f.actorID)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := result.RowsAffected()
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("补充 %d 条可见曲目标记", rows)
		if _, err := tx.ExecContext(t.Context(), `ANALYZE curation_suppressions`); err != nil {
			t.Fatal(err)
		}
		logPlan(t, tx)
	})
	if preview := s.preview(t); len(preview.Items) != 34 {
		t.Fatalf("计划共 %d 项，期望 34", len(preview.Items))
	}
	if result, _ := s.mustClaim(t); result.Moved.TrackCorrections != 17 || result.Moved.Suppressions != 17 {
		t.Fatalf("长计划执行结果=%+v", result)
	}
}

func waitForClaimWaiter(t *testing.T, f *correctionFixture, queryPart string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var waiting bool
		if err := f.database.QueryRowContext(t.Context(), `SELECT EXISTS (
			SELECT FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock'
				AND pid<>pg_backend_pid() AND query ILIKE '%'||$1||'%')`, queryPart).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("没有观测到等锁的 %q 查询", queryPart)
}
