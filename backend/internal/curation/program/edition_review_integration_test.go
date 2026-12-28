package program

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

type editionReviewCase struct {
	trigger, identifier                                string
	viaHint, releaseLevel, fieldTakenOver, scanChanged bool
	correction, leaveUnprojected                       bool
	sharedBarcode                                      bool
}

type editionReviewFixture struct {
	shelvedPendingFixture
	edition                         sources.Release
	query                           *editionQueryFixture
	now, checkedAt                  time.Time
	oldOwner, oldFields, newerField string
	newerScanYear                   int
	localLabel, localCatalogNumber  string
}

func (f *editionReviewFixture) evidence(t *testing.T) catalog.CurationEvidence {
	t.Helper()
	rows, err := catalog.LoadCurationEvidence(t.Context(), f.db, []string{f.releaseID}, f.writer.ArtworkExists)
	requirePendingRefreshOK(t, err)
	return rows[f.releaseID]
}

// 内存来源返回完整发行时，同时提供本次详情的合成原文。
func (f *editionReviewFixture) saveSnapshot(t *testing.T) {
	t.Helper()
	r := f.edition
	body := map[string]any{
		"id": r.ID, "title": r.Title, "date": r.Date, "disambiguation": r.Disambiguation, "barcode": r.Barcode,
		"artist-credit": []any{map[string]any{"name": r.Artists[0].Name, "artist": map[string]string{"id": r.Artists[0].ArtistID, "name": r.Artists[0].Name}}},
		"label-info":    []any{map[string]any{"catalog-number": r.Labels[0].CatalogNumber, "label": map[string]string{"name": r.Labels[0].Name}}},
		"release-group": map[string]string{"id": r.Group.ID, "title": r.Group.Title, "primary-type": r.Group.PrimaryType},
	}
	f.exec(t, `INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at)
 VALUES('musicbrainz','release',$1,'/synthetic',$2,now()) ON CONFLICT(source,entity_type,entity_id,request)
 DO UPDATE SET body=excluded.body,fetched_at=excluded.fetched_at`, r.ID, jsonValue(body))
}

func (f *editionReviewFixture) count(t *testing.T, want int, query string, args ...any) {
	t.Helper()
	var got int
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), query, args...).Scan(&got))
	if got != want {
		t.Fatalf("%s 返回 %d，期望 %d", query, got, want)
	}
}

func newEditionReviewFixture(t *testing.T, tc editionReviewCase) *editionReviewFixture {
	t.Helper()
	ctx := t.Context()
	f := &editionReviewFixture{
		shelvedPendingFixture: newShelvedPendingFixture(t, "release_match"),
		checkedAt:             time.Date(2026, 1, 4, 12, 0, 0, 0, time.UTC),
	}
	f.now = f.checkedAt.Add(time.Hour)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	f.edition = f.remote
	f.edition.ID, f.edition.Complete = uuid.New(), true
	f.edition.Date, f.edition.Disambiguation = "2022-01-02", "合成日本版"
	f.edition.Group.Title, f.edition.Group.PrimaryType = f.edition.Title, "Album"
	for i := range f.edition.Media[0].Tracks {
		f.edition.Media[0].Tracks[i].Title = []string{"曲1", "曲2"}[i]
	}
	f.saveSnapshot(t)
	page := editionPage(f.edition)
	f.query = &editionQueryFixture{byBarcode: page, byCatalog: page}
	if tc.sharedBarcode {
		other := f.edition
		other.ID, other.Labels = uuid.New(), nil
		f.query.byBarcode = editionPage(other, f.edition)
	}
	gate := curation.NewSources(f.db, curation.SourceRegistration{
		Declaration: musicbrainz.Declaration(), Releases: f.query, Recordings: f.query,
	})
	f.worker = NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil,
		Options{Now: func() time.Time { return f.now }})

	f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, f.releaseID)
	f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.releaseID)
	if tc.correction {
		f.exec(t, `UPDATE releases SET label=$2 WHERE id=$1`, f.releaseID, f.edition.Labels[0].Name)
	} else if tc.identifier == "barcode" {
		f.exec(t, `UPDATE releases SET barcode=$2 WHERE id=$1`, f.releaseID, f.edition.Barcode)
	} else {
		f.exec(t, `UPDATE releases SET catalog_number=$2 WHERE id=$1`, f.releaseID, f.edition.Labels[0].CatalogNumber)
	}
	if tc.sharedBarcode {
		f.exec(t, `UPDATE releases SET barcode=$2 WHERE id=$1`, f.releaseID, f.edition.Barcode)
	}
	source := curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成组级旧对应"}
	method := "search"
	if tc.viaHint {
		method = "model"
		source = curation.Source{Kind: "model", Provider: "synthetic", Basis: "按合成线索查证旧对应"}
	}
	link := curation.LinkIntent{ObjectType: "release_group_match", ObjectID: f.releaseID, ExternalID: f.edition.Group.ID}
	result := curation.ReleaseMatchResult{Source: "musicbrainz", Status: "matched", CheckedAt: &f.checkedAt, MultipleEditions: true, FoundViaHint: tc.viaHint}
	if tc.releaseLevel {
		link = curation.LinkIntent{ObjectType: "release", ObjectID: f.releaseID, ExternalID: f.remote.ID, ExternalGroupID: f.edition.Group.ID}
		result.MultipleEditions = false
		result.AcceptedDifferences = []string{"barcode_mismatch"}
	}
	old, err := f.writer.ApplyLinks(ctx, curation.LinkRequest{
		ReleaseID: f.releaseID, ExternalSource: "musicbrainz", Method: method, Confidence: "certain", Key: uuid.New(), Source: source,
		Links: []curation.LinkIntent{link}, CheckEvidence: func(context.Context, *sql.Tx) error { return nil },
	})
	requirePendingRefreshOK(t, err)
	f.oldOwner = old.OperationID
	requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, f.releaseID, result))

	if tc.scanChanged {
		f.exec(t, `UPDATE releases SET year=1994 WHERE id=$1`, f.releaseID)
	}
	fields, err := f.writer.Apply(ctx, curation.Request{ReleaseID: f.releaseID, Key: uuid.New(),
		Source: curation.Source{Kind: "source", Provider: "musicbrainz", MatchOperationID: f.oldOwner},
		Fields: map[string]catalog.CorrectionIntent{"year": {Mode: "set", Value: 1998}, "album_artist": {Mode: "set", Value: "旧对应署名"}},
	})
	requirePendingRefreshOK(t, err)
	f.oldFields = fields.OperationID
	if tc.fieldTakenOver {
		newer, err := f.writer.Apply(ctx, curation.Request{ReleaseID: f.releaseID, Key: uuid.New(),
			Source: curation.Source{Kind: "source", Provider: "fixture"},
			Fields: map[string]catalog.CorrectionIntent{"album_artist": {Mode: "set", Value: "较新署名"}},
		})
		requirePendingRefreshOK(t, err)
		f.newerField = newer.OperationID
	}
	if tc.scanChanged {
		f.newerScanYear = 2012
		f.exec(t, `UPDATE releases SET year=$2 WHERE id=$1`, f.releaseID, f.newerScanYear)
		f.refreshLayers(t, f.releaseID)
		if e := f.evidence(t); e.Year != f.newerScanYear || len(e.StaleAuto) == 0 || e.Automatic["year"] {
			t.Fatalf("扫描更新应使旧自动年份失效：年份 %d，有效自动年份 %t，过期字段 %+v", e.Year, e.Automatic["year"], e.StaleAuto)
		}
	}
	next := f.checkedAt.Add(editionReviewInterval)
	// 换版夹具中的旧对应已完成独立的专辑类型回填。
	state := curation.WorkState{Subject: "release", TargetID: f.releaseID, Status: "matched", Generation: 7,
		RuleVersion: MatchRuleVersion, MatchRuleVersion: MatchRuleVersion, AlbumTypeVersion: AlbumTypeRuleVersion, NextAttemptAt: &next,
		Result: jsonValue(map[string]any{"method": method, "track_fields": "done"})}
	if tc.trigger == "规则升级" {
		state.RuleVersion, state.MatchRuleVersion = MatchRuleVersion-1, MatchRuleVersion-1
	}
	releaseInputs(f.evidence(t)).record(&state)
	requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
	if !tc.leaveUnprojected {
		requirePendingRefreshOK(t, f.worker.refreshReleaseQueue(ctx, f.releaseID))
	}
	return f
}

func (f *editionReviewFixture) queue(t *testing.T) queueItem {
	t.Helper()
	item := requireQueueItem(t, f.worker, "release")
	if item.TargetID != f.releaseID {
		t.Fatalf("重查领取了其他发行：%+v", item)
	}
	return item
}

// probe 领取等来源恢复的发行：窗口过了也只由试探逐项领取，普通取项不碰它。
func (f *editionReviewFixture) probe(t *testing.T, source string) queueItem {
	t.Helper()
	if item, found, err := f.worker.nextQueueItem(t.Context(), "release"); err != nil || found {
		t.Fatalf("来源恢复前普通取项不应领到等待的发行：%+v，找到=%t，错误 %v", item, found, err)
	}
	item, found, err := f.worker.probeItem(t.Context(), "release", source)
	requirePendingRefreshOK(t, err)
	if !found || item.TargetID != f.releaseID {
		t.Fatalf("窗口到期后应由试探领取等待的发行：%+v，找到=%t", item, found)
	}
	return item
}

// assertWriteBackedOff 核对结论写入失败只让这一张退避：旧对应不变，按内部错误计一次，5 秒后再试。
func (f *editionReviewFixture) assertWriteBackedOff(t *testing.T) {
	t.Helper()
	f.assertOldMatch(t)
	state := testQueueWorkState(t, f.worker, "release", f.releaseID)
	review, err := previousReview(state)
	requirePendingRefreshOK(t, err)
	if state.Status != "try_later" || state.RetryCount != 1 || state.Generation != 7 ||
		state.NextAttemptAt == nil || !state.NextAttemptAt.Equal(f.now.Add(5*time.Second)) ||
		review.Retry == nil || review.Retry.Kind != "album" || review.Retry.Reason != "internal_error" {
		t.Fatalf("写入失败应只让这一张按内部错误退避：%+v / %+v", state, review.Retry)
	}
}

// assertWaitsForMusicBrainz 核对工作行写明在等 MusicBrainz、为什么，并在它的暂停窗口结束时再试。
func (f *editionReviewFixture) assertWaitsForMusicBrainz(t *testing.T) (curation.WorkState, *matchRetry) {
	t.Helper()
	state := testQueueWorkState(t, f.worker, "release", f.releaseID)
	review, err := previousReview(state)
	requirePendingRefreshOK(t, err)
	pause := f.worker.policy.Pause("musicbrainz")
	if pause == nil || state.Status != "try_later" || state.RetryCount != 0 || state.NextAttemptAt == nil || !state.NextAttemptAt.Equal(pause.RetryAt) ||
		review.Retry == nil || review.Retry.Kind != "source" || review.Retry.Source != "musicbrainz" || review.Retry.Reason != "source_unavailable" {
		t.Fatalf("应等 MusicBrainz 恢复：暂停 %+v，状态 %+v，断点 %+v", pause, state, review.Retry)
	}
	return state, review.Retry
}

func (f *editionReviewFixture) assertReplaced(t *testing.T, by string) {
	t.Helper()
	f.assertReplacedWithBasis(t, by, "本地编号精确命中同组版本")
}

func (f *editionReviewFixture) assertReplacedWithBasis(t *testing.T, by, basis string) string {
	t.Helper()
	e := f.evidence(t)
	if e.ExternalID != f.edition.ID || e.ReleaseGroupMatchID != "" || e.ExternalGroupID != f.edition.Group.ID {
		t.Fatalf("未切换为同组的具体版本：发行 %s，组 %s，组级对应 %s", e.ExternalID, e.ExternalGroupID, e.ReleaseGroupMatchID)
	}
	ctx := t.Context()
	var owner string
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT operation_id FROM external_links WHERE object_type='release' AND object_id=$1 AND method=$2`, f.releaseID, by).Scan(&owner))
	f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND status='matched' AND checked_at=$2
AND match_operation_id=$3 AND NOT multiple_editions AND NOT found_via_hint AND accepted_differences='{}'`, f.releaseID, f.now, owner)
	wantYear := 2022
	if f.newerScanYear != 0 {
		wantYear = f.newerScanYear
	}
	wantLabel, wantCatalogNumber := f.edition.Labels[0].Name, f.edition.Labels[0].CatalogNumber
	if f.localLabel != "" {
		wantLabel, wantCatalogNumber = f.localLabel, f.localCatalogNumber
	}
	f.count(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND year=$2 AND edition IS NULL AND label=$3 AND barcode=$4 AND catalog_number=$5`,
		f.releaseID, wantYear, wantLabel, f.edition.Barcode, wantCatalogNumber)
	f.count(t, 1, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NULL AND field='edition'
		AND layer='external' AND source='musicbrainz' AND value=to_jsonb($2::text) AND valid AND NOT shown`, f.releaseID, f.edition.Disambiguation)
	f.count(t, 1, `SELECT count(*) FROM operations_match_writes d JOIN operations o ON o.id=d.operation_id WHERE d.match_operation_id=$1 AND o.operation_type='release_auto_correction'`, owner)
	f.count(t, 1, `SELECT count(*) FROM operations_match_writes d JOIN operations o ON o.id=d.operation_id
		JOIN release_external_values a ON a.operation_id=o.id JOIN external_snapshots snap ON snap.id=a.snapshot_id
		WHERE d.match_operation_id=$1 AND a.release_id=$2 AND a.field='album_types' AND snap.entity_id=$3`, owner, f.releaseID, f.edition.ID)
	requireEffectiveAlbumTypes(t, f.db, f.releaseID, []string{"Album"})
	f.count(t, 2, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)`, f.oldOwner, f.oldFields)
	f.count(t, 2, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)
		AND origin->>'basis'=$3`, f.oldOwner, f.oldFields, basis)
	f.count(t, 0, `SELECT count(*) FROM curation_suppressions`)
	if f.newerField != "" {
		f.count(t, 1, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND field='album_artist' AND operation_id=$2 AND text_value='较新署名'`, f.releaseID, f.newerField)
	}
	if f.newerScanYear != 0 {
		f.count(t, 1, `SELECT count(*) FROM catalog_field_layers WHERE track_id IS NULL AND release_id=$1 AND field='year'
 AND layer='external' AND valid AND NOT shown AND value='2022'::jsonb`, f.releaseID)
	}
	state := testQueueWorkState(t, f.worker, "release", f.releaseID)
	if state.Status != "matched" || state.Generation != 8 || state.RuleVersion != MatchRuleVersion || state.MatchRuleVersion != MatchRuleVersion ||
		state.RequeryMatchVersion != 0 || state.ManualRequestedAt != nil || state.NextAttemptAt != nil {
		t.Fatalf("成功换版未提交相应的工作状态：%+v", state)
	}
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
		AND result->>'snapshot_fields'=$2 AND result->'snapshot_fields_version'=to_jsonb($3::integer)`,
		f.releaseID, f.edition.ID, curation.SnapshotFieldsVersion)
	return owner
}

func (f *editionReviewFixture) assertOldMatch(t *testing.T) {
	t.Helper()
	f.count(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND operation_id=$2`, f.releaseID, f.oldOwner)
	f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND checked_at=$2 AND match_operation_id=$3`, f.releaseID, f.checkedAt, f.oldOwner)
	f.count(t, 2, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND operation_id=$2`, f.releaseID, f.oldFields)
	f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)`, f.oldOwner, f.oldFields)
	f.count(t, 0, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND external_id=$2`, f.releaseID, f.edition.ID)
}

func TestPostgreSQLProgramEditionReviewTriggers(t *testing.T) {
	for _, tc := range []editionReviewCase{
		{trigger: "手动重查", identifier: "barcode", fieldTakenOver: true},
		{trigger: "90 天重查", identifier: "catalog_number"},
		{trigger: "规则升级", identifier: "barcode", viaHint: true},
		{trigger: "版本存疑可换版", identifier: "barcode", releaseLevel: true},
		{trigger: "扫描更新使旧字段失效", identifier: "barcode", scanChanged: true},
		{trigger: "共用条码按真实目录号换版", identifier: "catalog_number", sharedBarcode: true},
	} {
		t.Run(tc.trigger, func(t *testing.T) {
			f := newEditionReviewFixture(t, tc)
			ctx := t.Context()
			switch tc.trigger {
			case "规则升级":
				requirePendingRefreshOK(t, f.worker.processQueueItem(ctx, f.queue(t)))
				state := testQueueWorkState(t, f.worker, "release", f.releaseID)
				if state.RequeryMatchVersion != MatchRuleVersion || len(f.query.lookups) != 0 {
					t.Fatalf("升级没有先登记待核对的旧对应：%+v / %v", state, f.query.lookups)
				}
			case "90 天重查":
				_, found, err := f.worker.nextQueueItem(ctx, "release")
				requirePendingRefreshOK(t, err)
				if found {
					t.Fatal("90 天到期前已领取版本重查")
				}
				f.now = f.checkedAt.Add(editionReviewInterval)
			default:
				_, recheckable, err := f.writer.MatchResultsWithEligibility(ctx, f.releaseID)
				requirePendingRefreshOK(t, err)
				if !recheckable {
					t.Fatal("详情未允许精确重查")
				}
				requirePendingRefreshOK(t, f.writer.RecheckUnlisted(ctx, f.releaseID))
			}
			if err := f.worker.processQueueItem(ctx, f.queue(t)); !errors.Is(err, errReleaseChanged) {
				t.Fatalf("换版应提交完整对应与工作状态：%v", err)
			}
			f.assertReplaced(t, tc.identifier)
			if tc.sharedBarcode {
				if !slices.Equal(f.query.lookups, []string{"barcode", "catalog_number"}) {
					t.Fatalf("共用条码后应查询真实目录号，实际 %v", f.query.lookups)
				}
				f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
AND rule_version=$2 AND match_rule_version=$2`, f.releaseID, MatchRuleVersion)
			}
		})
	}
}

func TestPostgreSQLProgramEditionReviewPreservesExistingMatch(t *testing.T) {
	for _, name := range []string{"结构不通过", "具体版本已抑制", "结论写入失败", "来源失败后重试"} {
		t.Run(name, func(t *testing.T) {
			f := newEditionReviewFixture(t, editionReviewCase{trigger: "手动重查", identifier: "barcode"})
			ctx := t.Context()
			switch name {
			case "结构不通过":
				bad := f.edition
				bad.Media = []sources.Medium{f.edition.Media[0]}
				bad.Media[0].Tracks = bad.Media[0].Tracks[:1]
				f.query.byBarcode = editionPage(bad)
			case "具体版本已抑制":
				tx, err := f.db.BeginTx(ctx, nil)
				requirePendingRefreshOK(t, err)
				defer tx.Rollback()
				requirePendingRefreshOK(t, curation.SuppressExternalLink(ctx, tx, "release", f.releaseID, "musicbrainz", f.edition.ID, "", f.adminID))
				requirePendingRefreshOK(t, tx.Commit())
			case "结论写入失败":
				f.exec(t, `ALTER TABLE curation_release_match_results ADD CHECK (cardinality(accepted_differences)>0 OR multiple_editions)`)
			case "来源失败后重试":
				f.query.queryError = sources.ErrUnavailable
			}

			requirePendingRefreshOK(t, f.writer.RecheckUnlisted(ctx, f.releaseID))
			err := f.worker.processQueueItem(ctx, f.queue(t))
			f.assertOldMatch(t)
			state := testQueueWorkState(t, f.worker, "release", f.releaseID)
			switch name {
			case "结构不通过", "具体版本已抑制":
				if !errors.Is(err, errReleaseChanged) || state.Status != "matched" || state.NextAttemptAt == nil ||
					!state.NextAttemptAt.Equal(f.now.Add(editionReviewInterval)) || state.ManualRequestedAt != nil {
					t.Fatalf("保留旧对应后应重新安排 90 天检查：错误 %v，状态 %+v", err, state)
				}
			case "结论写入失败":
				if !errors.Is(err, errAlbumWaiting) {
					t.Fatalf("结论写入失败应只让这一张等待重试，得到 %v", err)
				}
				f.assertWriteBackedOff(t)
			case "来源失败后重试":
				if !errors.Is(err, errAlbumWaiting) || state.Generation != 7 {
					t.Fatalf("失败后应只让这一张等待：错误 %v，状态 %+v", err, state)
				}
				f.assertWaitsForMusicBrainz(t)
				f.query.queryError = nil
				f.now = state.NextAttemptAt.Add(time.Second)
				if err = f.worker.processQueueItem(ctx, f.probe(t, "musicbrainz")); !errors.Is(err, errReleaseChanged) {
					t.Fatalf("来源恢复后应完成换版：%v", err)
				}
				f.assertReplaced(t, "barcode")
			}
		})
	}
}

func TestPostgreSQLProgramEditionUpgradeProjection(t *testing.T) {
	const previous = MatchRuleVersion - 1
	f := newEditionReviewFixture(t, editionReviewCase{
		trigger: "规则升级", identifier: "catalog_number", leaveUnprojected: true,
	})
	ctx := t.Context()

	f.edition.Labels = []sources.Label{{Name: "合成雨林音乐制作有限公司", CatalogNumber: "H 011"}}
	f.query.byCatalog = editionPage(f.edition)
	f.saveSnapshot(t)
	f.localLabel, f.localCatalogNumber = "合成雨林", "H-011"
	f.exec(t, `UPDATE releases SET label=$2,catalog_number=$3 WHERE id=$1`, f.releaseID, f.localLabel, f.localCatalogNumber)
	f.refreshLayers(t, f.releaseID)
	group := testQueueWorkState(t, f.worker, "release", f.releaseID)
	releaseInputs(f.evidence(t)).record(&group)
	requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, group))

	seedVersion := func(title string, differences []string) (string, string, sources.Release) {
		t.Helper()
		id, _ := f.release(t, title, "合成乐队")
		f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, id)
		f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, id)
		f.refreshLayers(t, id)
		remote := f.edition
		remote.ID, remote.Title = uuid.New(), title
		remote.Group.ID, remote.Group.Title = uuid.New(), title
		remote.Artists = []sources.Credit{{Name: "合成乐队"}}
		link, err := f.writer.ApplyLinks(ctx, curation.LinkRequest{
			ReleaseID: id, ExternalSource: "musicbrainz", Method: "search", Confidence: "certain", Key: uuid.New(),
			Source:        curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成旧版对应"},
			Links:         []curation.LinkIntent{{ObjectType: "release", ObjectID: id, ExternalID: remote.ID, ExternalGroupID: remote.Group.ID}},
			CheckEvidence: func(context.Context, *sql.Tx) error { return nil },
		})
		requirePendingRefreshOK(t, err)
		requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, id, curation.ReleaseMatchResult{
			Source: "musicbrainz", Status: "matched", CheckedAt: &f.checkedAt, AcceptedDifferences: differences,
		}))
		rows, err := f.writer.LoadCurationEvidence(ctx, []string{id})
		requirePendingRefreshOK(t, err)
		state := curation.WorkState{
			Subject: "release", TargetID: id, Status: "matched", RuleVersion: previous, MatchRuleVersion: previous,
			AlbumTypeVersion: AlbumTypeRuleVersion, Generation: 7, NextAttemptAt: group.NextAttemptAt,
			Result: jsonValue(map[string]any{"method": "search", "level": "release", "track_fields": "done", "artist_links": "done", "release_merge": "done"}),
		}
		releaseInputs(rows[id]).record(&state)
		requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
		return id, link.OperationID, remote
	}
	uncertain, uncertainOwner, remote := seedVersion("合成存疑版", []string{"barcode_mismatch"})
	exact, exactOwner, _ := seedVersion("合成确切版", nil)
	f.query.byName = func(q curation.ReleaseSearch) curation.ReleasePage {
		if q.Title != remote.Title {
			t.Errorf("意外的名字查询：%+v", q)
			return editionPage()
		}
		return editionPage(remote)
	}
	ids := []string{f.releaseID, uncertain, exact}
	f.count(t, 3, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=ANY($1::uuid[])
		AND match_rule_version=$2 AND requery_match_version IS NULL AND next_attempt_at=$3`, ids, previous, group.NextAttemptAt)

	queueCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	requirePendingRefreshOK(t, f.worker.refreshQueueProjection(queueCtx))
	f.count(t, 2, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=ANY($1::uuid[])
		AND match_rule_version=$2 AND requery_match_version=$3 AND needs_work`, ids[:2], previous, MatchRuleVersion)
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
		AND requery_match_version IS NULL AND next_attempt_at=$2`, exact, group.NextAttemptAt)
	if len(f.query.lookups) != 0 {
		t.Fatalf("投影应只登记重查，查源记录 %v", f.query.lookups)
	}

	requirePendingRefreshOK(t, f.worker.drainQueues(queueCtx, []string{"release"}))
	f.assertReplaced(t, "catalog_number")
	f.count(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND operation_id=$2 AND checked_at=$3`, uncertain, uncertainOwner, f.now)
	f.count(t, 1, `SELECT count(*) FROM curation_work_states
		WHERE subject='release' AND target_id=$1 AND match_rule_version=$2 AND requery_match_version IS NULL
		AND status='matched' AND next_attempt_at=$3`, exact, MatchRuleVersion, group.NextAttemptAt)
	f.count(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND operation_id=$2 AND checked_at=$3`, exact, exactOwner, f.checkedAt)
	if len(f.query.lookups) != 2 || !slices.Contains(f.query.lookups, "catalog_number") || !slices.Contains(f.query.lookups, "name:"+remote.Title) {
		t.Fatalf("应只查询组级与版本存疑对应，实际查询 %v", f.query.lookups)
	}
}

func TestPostgreSQLProgramEditionUpgradeToExactEdition(t *testing.T) {
	const basis = "规则升级后认到确切版本"
	for _, name := range []string{"组级换版", "版本级不换", "换版后稳定", "来源故障后恢复", "结论写入失败回滚"} {
		t.Run(name, func(t *testing.T) {
			f := newEditionReviewFixture(t, editionReviewCase{
				trigger: "规则升级", identifier: "catalog_number", leaveUnprojected: true,
				releaseLevel: name == "版本级不换",
			})
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()

			// 两版均真实命中同组目录号。普通识别核对曲数时只留下两首的版本。
			other := f.edition
			other.ID = uuid.New()
			other.Media = slices.Clone(f.edition.Media)
			other.Media[0].Tracks = other.Media[0].Tracks[:1]
			f.query.byCatalog = editionPage(other, f.edition)
			wantLookups := []string{"catalog_number", "catalog_number"}
			if name == "来源故障后恢复" {
				f.query.queryError = sources.ErrUnavailable
				f.query.queryErrorAt = 2
			}
			if name == "结论写入失败回滚" {
				f.exec(t, `ALTER TABLE curation_release_match_results ADD CHECK (cardinality(accepted_differences)>0 OR multiple_editions)`)
			}

			f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
				AND rule_version=$2 AND match_rule_version=$2 AND generation=7 AND requery_match_version IS NULL`,
				f.releaseID, MatchRuleVersion-1)
			requirePendingRefreshOK(t, f.worker.refreshQueueProjection(ctx))
			f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
				AND requery_match_version=$2 AND needs_work`, f.releaseID, MatchRuleVersion)

			requirePendingRefreshOK(t, f.worker.drainQueues(ctx, []string{"release"}))
			if name == "结论写入失败回滚" {
				f.assertWriteBackedOff(t)
				f.count(t, 0, `SELECT count(*) FROM operations WHERE origin->>'basis'=$1`, basis)
				return
			}
			if name == "来源故障后恢复" {
				f.assertOldMatch(t)
				if !slices.Equal(f.query.lookups, wantLookups) {
					t.Fatalf("应在普通目录号识别时等待来源，查询 %v", f.query.lookups)
				}
				retry := testQueueWorkState(t, f.worker, "release", f.releaseID)
				review, err := previousReview(retry)
				requirePendingRefreshOK(t, err)
				if retry.Status != "try_later" || retry.Generation != 7 || retry.NextAttemptAt == nil ||
					retry.RetrySource != "musicbrainz" || review.Retry == nil || !review.Retry.EditionUpgrade ||
					review.Retry.Step != "catalog_number" {
					t.Fatalf("未保存普通升级识别的断点：%+v / %+v", retry, review.Retry)
				}
				f.now = retry.NextAttemptAt.Add(time.Second)
				requirePendingRefreshOK(t, f.worker.refreshQueueProjection(ctx))
				requirePendingRefreshOK(t, f.worker.drainQueues(ctx, []string{"release"}))
				wantLookups = append(wantLookups, "catalog_number")
			}
			if !slices.Equal(f.query.lookups, wantLookups) {
				t.Errorf("应先排除精确编号换版，再完成普通升级识别，查询 %v，预期 %v", f.query.lookups, wantLookups)
			}
			if name == "版本级不换" {
				if e := f.evidence(t); e.ExternalID != f.remote.ID {
					state := testQueueWorkState(t, f.worker, "release", f.releaseID)
					t.Errorf("应保留旧版 %s，实际对应 %s（新候选 %s），代次 %d，查询 %v",
						f.remote.ID, e.ExternalID, f.edition.ID, state.Generation, f.query.lookups)
				}
				f.count(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1
					AND operation_id=$2 AND level='release' AND checked_at=$3`, f.releaseID, f.oldOwner, f.now)
				f.count(t, 2, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND operation_id=$2`, f.releaseID, f.oldFields)
				f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)`, f.oldOwner, f.oldFields)
				f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
					AND status='matched' AND rule_version=$2 AND match_rule_version=$2 AND generation=7
					AND requery_match_version IS NULL AND NOT needs_work`, f.releaseID, MatchRuleVersion)
				return
			}

			owner := f.assertReplacedWithBasis(t, "catalog_number", basis)
			f.count(t, 0, `SELECT count(*) FROM external_links WHERE operation_id=$1`, f.oldOwner)
			f.count(t, 0, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND operation_id=$1`, f.oldFields)
			f.count(t, 1, `SELECT count(*) FROM operations WHERE id=$1 AND origin->>'basis'=$2`, owner, basis)
			for i, track := range f.edition.Media[0].Tracks {
				f.count(t, 1, `SELECT count(*) FROM external_links l JOIN tracks t ON t.id=l.object_id
					JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1 AND m.position=1 AND t.position=$2
					AND l.source='musicbrainz' AND l.object_type='track' AND l.external_id=$3 AND l.operation_id=$4`,
					f.releaseID, i+1, track.RecordingID, owner)
			}
			f.count(t, 1, `SELECT count(*) FROM (
				SELECT o.id FROM operations_match_writes d JOIN operations o ON o.id=d.operation_id
				JOIN release_external_values a ON a.operation_id=o.id
				WHERE d.match_operation_id=$1 AND o.operation_type='release_auto_correction' AND o.origin->>'basis'=$2
				GROUP BY o.id HAVING array_agg(a.field ORDER BY a.field) @> $3::text[]
			) writes`, owner, basis, []string{"album_artist", "year", "barcode", "edition", "label"})

			if name == "换版后稳定" {
				var operationCount int
				requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM operations`).Scan(&operationCount))
				requirePendingRefreshOK(t, f.worker.refreshQueueProjection(ctx))
				requirePendingRefreshOK(t, f.worker.drainQueues(ctx, []string{"release"}))
				if !slices.Equal(f.query.lookups, wantLookups) || len(f.query.releaseReads) != 0 {
					t.Fatalf("二次投影或排队重复查源：查询 %v，详情 %v", f.query.lookups, f.query.releaseReads)
				}
				f.count(t, operationCount, `SELECT count(*) FROM operations`)
				f.count(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND operation_id=$2`, f.releaseID, owner)
				f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
					AND status='matched' AND rule_version=$2 AND match_rule_version=$2 AND generation=8
					AND requery_match_version IS NULL AND next_attempt_at IS NULL AND NOT needs_work`, f.releaseID, MatchRuleVersion)
			}
		})
	}
}

// 详情通过来源请求器读取，使真实的首发请求许可控制预算。
type editionUpgradeBudgetFinder struct {
	*groupSearchProbe
	requester *sources.Requester
	address   string
}

func (f *editionUpgradeBudgetFinder) ReleaseByID(ctx context.Context, id string) (sources.Release, error) {
	if err := f.requester.GetJSON(ctx, f.address+"/"+id, func([]byte) (bool, bool) { return false, true }); err != nil {
		return sources.Release{}, err
	}
	return f.groupSearchProbe.ReleaseByID(ctx, id)
}

func TestPostgreSQLProgramEditionUpgradeRecheck(t *testing.T) {
	for _, name := range []string{"仍通过", "确定冲突", "列表不完整", "预算耗尽", "分不出版本", "来源失败后恢复"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			f := newEditionReviewFixture(t, editionReviewCase{
				trigger: "规则升级", identifier: "barcode", leaveUnprojected: true,
				fieldTakenOver: name == "确定冲突",
			})
			f.query.byName = func(curation.ReleaseSearch) curation.ReleasePage { return editionPage() }
			wantLookups := []string{"barcode", "barcode"}
			bad := f.edition
			bad.Media = slices.Clone(f.edition.Media)
			bad.Media[0].Tracks = slices.Clone(f.edition.Media[0].Tracks)
			length := int64(200000)
			for i := range bad.Media[0].Tracks {
				bad.Media[0].Tracks[i].LengthMS = &length
			}
			switch name {
			case "仍通过", "来源失败后恢复":
				other := f.edition
				other.ID = uuid.New()
				f.query.byBarcode = editionPage(f.edition, other)
			case "确定冲突":
				f.query.byBarcode = editionPage(bad)
			case "列表不完整":
				f.query.byBarcode.Complete = false
			case "预算耗尽", "分不出版本":
				probe := newGroupSearchProbe()
				id := f.edition.Group.ID
				var releases sources.ReleaseFinder = probe
				if name == "预算耗尽" {
					probe.addGroup(id, f.edition.Title, bad, matchRequestLimit+1, 2)
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, `{}`)
					}))
					t.Cleanup(server.Close)
					releases = &editionUpgradeBudgetFinder{groupSearchProbe: probe, address: server.URL, requester: sources.NewRequester(musicbrainz.Declaration(), sources.Options{
						NewClient: func(egress.Options) (*http.Client, error) { return server.Client(), nil },
						Limiter:   sources.NewLimiter(0, nil, nil),
					})}
				} else {
					probe.addGroup(id, f.edition.Title, f.edition, 1, 2)
					probe.addGroup(uuid.New(), f.edition.Title, f.edition, 1, 2)
				}
				gate := curation.NewSources(f.db, curation.SourceRegistration{
					Declaration: musicbrainz.Declaration(), Releases: releases, Recordings: probe,
				})
				f.worker = NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil,
					Options{Now: func() time.Time { return f.now }})
				t.Cleanup(func() {
					if name == "预算耗尽" && (len(probe.calls) != matchRequestLimit || len(probe.groupReads) != 1) {
						t.Errorf("应在首发预算耗尽时停止，实际读了 %d 版、%d 组", len(probe.calls), len(probe.groupReads))
					}
					if name == "分不出版本" && (len(probe.calls) != 0 || len(probe.groupReads) != 2) {
						t.Errorf("双组结构相符应直接保留旧对应，实际读了 %d 版、%d 组", len(probe.calls), len(probe.groupReads))
					}
				})
			}
			requirePendingRefreshOK(t, f.worker.refreshQueueProjection(ctx))
			f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE target_id=$1 AND requery_match_version=$2`, f.releaseID, MatchRuleVersion)
			requirePendingRefreshOK(t, f.worker.processQueueItem(ctx, f.queue(t)))
			f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
				AND match_rule_version=$2 AND requery_match_version=$2 AND needs_work`, f.releaseID, MatchRuleVersion)
			if name == "来源失败后恢复" {
				f.query.queryError = sources.ErrUnavailable
				err := f.worker.processQueueItem(ctx, f.queue(t))
				if !errors.Is(err, errAlbumWaiting) {
					t.Fatalf("来源失败后应只让这一张等待：%v", err)
				}
				f.assertOldMatch(t)
				retry, saved := f.assertWaitsForMusicBrainz(t)
				if !saved.EditionUpgrade || saved.Step != "edition_review" {
					t.Fatalf("来源失败应保存升级换版断点：%+v / %+v", retry, saved)
				}
				f.query.queryError = nil
				f.now = retry.NextAttemptAt.Add(time.Second)
				wantLookups = []string{"barcode", "barcode", "barcode"}
			}
			claim := f.queue
			if name == "来源失败后恢复" {
				claim = func(t *testing.T) queueItem { return f.probe(t, "musicbrainz") }
			}
			if err := f.worker.processQueueItem(ctx, claim(t)); !errors.Is(err, errReleaseChanged) {
				t.Fatalf("应在提交本轮结论后刷新发行队列：%v", err)
			}
			if name != "预算耗尽" && name != "分不出版本" && !slices.Equal(f.query.lookups, wantLookups) {
				t.Fatalf("应先换版复核再按当前规则核对，查询为 %v，预期 %v", f.query.lookups, wantLookups)
			}
			state := testQueueWorkState(t, f.worker, "release", f.releaseID)
			if name == "确定冲突" {
				f.count(t, 0, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1`, f.releaseID)
				f.count(t, 0, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1`, f.releaseID)
				f.count(t, 0, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND operation_id=$2`, f.releaseID, f.oldFields)
				f.count(t, 1, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND operation_id=$2 AND field='album_artist'`, f.releaseID, f.newerField)
				f.count(t, 2, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)`, f.oldOwner, f.oldFields)
				f.count(t, 2, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)
					AND origin->>'basis'='规则升级后重新核对不通过'`, f.oldOwner, f.oldFields)
				if state.Status != "pending" || state.Generation != 8 || state.RequeryMatchVersion != 0 {
					t.Fatalf("撤回后应以新代次重新排队：%+v", state)
				}
				f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND needs_work`, f.releaseID)
				requirePendingRefreshOK(t, f.worker.refreshReleaseQueue(ctx, f.releaseID))
				f.queue(t)
				return
			}
			f.count(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND operation_id=$2 AND checked_at=$3`, f.releaseID, f.oldOwner, f.now)
			f.count(t, 2, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND operation_id=$2`, f.releaseID, f.oldFields)
			f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)`, f.oldOwner, f.oldFields)
			if state.Status != "matched" || state.MatchRuleVersion != MatchRuleVersion || state.Generation != 7 ||
				state.RequeryMatchVersion != 0 || state.NextAttemptAt == nil || !state.NextAttemptAt.Equal(f.now.Add(editionReviewInterval)) {
				t.Fatalf("保留旧对应后应完成规则 %d 的重查并安排 90 天复核：%+v", MatchRuleVersion, state)
			}
			f.count(t, 0, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND needs_work`, f.releaseID)
		})
	}
}

func TestPostgreSQLCorrectionTriggersEditionReview(t *testing.T) {
	for _, tc := range []editionReviewCase{
		{identifier: "catalog_number", correction: true},
		{identifier: "barcode", releaseLevel: true, correction: true},
	} {
		t.Run(tc.identifier, func(t *testing.T) {
			f := newEditionReviewFixture(t, tc)
			ctx := t.Context()
			_, ready, err := f.worker.nextQueueItem(ctx, "release")
			requirePendingRefreshOK(t, err)
			if ready && !tc.releaseLevel {
				t.Fatal("组级对应在修正到达之前不应领取换版")
			}
			value := f.edition.Labels[0].CatalogNumber
			if tc.identifier == "barcode" {
				value = f.edition.Barcode
			}
			f.exec(t, `UPDATE tracks SET relative_path='合成路径 ['||$2||']/'||relative_path
				WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.releaseID, value)
			tx, err := f.db.BeginTx(ctx, nil)
			requirePendingRefreshOK(t, err)
			defer tx.Rollback()
			requirePendingRefreshOK(t, curation.ProjectCorrectionScopes(ctx, tx, []string{f.releaseID}, nil))
			requirePendingRefreshOK(t, tx.Commit())
			claims, err := f.writer.ReadyCorrections(ctx, f.now, nil)
			requirePendingRefreshOK(t, err)
			run := uuid.New()
			items, err := f.writer.ClaimCorrections(ctx, run, claims)
			requirePendingRefreshOK(t, err)
			if len(items) != 1 {
				t.Fatalf("模型应领取一个范围：%+v", items)
			}
			b, err := f.writer.OpenBatch(ctx, "model")
			requirePendingRefreshOK(t, err)
			segment := 0
			checks := curation.CheckFillFields(items[0], []curation.FillField{{
				Target: f.releaseID, Field: tc.identifier, Value: value,
				Source: curation.FillCitation{File: items[0].Releases[0].Files[0].ID, Segment: &segment, Quote: "[" + value + "]"},
			}})
			if len(checks) != 1 || !checks[0].Accepted || !checks[0].Different {
				t.Fatalf("编号应通过修正核对：%+v", checks)
			}
			requirePendingRefreshOK(t, f.writer.CompleteCorrection(ctx, run, b.ID, f.adminID, "synthetic", items[0], checks))
			after := testQueueWorkState(t, f.worker, "release", f.releaseID)
			f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE target_id=$1 AND subject='release' AND needs_work`, f.releaseID)
			if after.NextAttemptAt == nil {
				t.Fatalf("修正到达后应立即排队复核：%+v", after)
			}
			f.now = after.NextAttemptAt.Add(time.Second)
			requirePendingRefreshOK(t, f.worker.refreshReleaseQueue(ctx, f.releaseID))
			if err := f.worker.processQueueItem(ctx, f.queue(t)); !errors.Is(err, errReleaseChanged) {
				t.Fatalf("修正编号应命中同组版本：%v", err)
			}
			if got := f.evidence(t); got.ExternalID != f.edition.ID || got.ReleaseGroupMatchID != "" {
				t.Fatalf("应选中同组具体版本：%+v", got)
			}
			if len(f.query.lookups) != 1 || f.query.lookups[0] != tc.identifier {
				t.Fatalf("复核应只查对应编号：%v", f.query.lookups)
			}
			requirePendingRefreshOK(t, f.worker.refreshReleaseQueue(ctx, f.releaseID))
			for range 2 {
				next, ready, err := f.worker.nextQueueItem(ctx, "release")
				requirePendingRefreshOK(t, err)
				if !ready {
					break
				}
				err = f.worker.processQueueItem(ctx, next)
				if err != nil && !errors.Is(err, errReleaseChanged) {
					t.Fatal(err)
				}
			}
			_, ready, err = f.worker.nextQueueItem(ctx, "release")
			requirePendingRefreshOK(t, err)
			if ready || len(f.query.lookups) != 1 {
				t.Fatalf("换版之后的队列未排空或再次查编号，ready=%v，查询=%v", ready, f.query.lookups)
			}
		})
	}
}
