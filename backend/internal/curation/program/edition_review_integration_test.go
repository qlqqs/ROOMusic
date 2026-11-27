package program

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

type editionReviewCase struct {
	trigger, identifier                                            string
	viaHint, releaseLevel, fieldTakenOver, scanChanged, correction bool
}

type editionReviewFixture struct {
	shelvedPendingFixture
	edition                         sources.Release
	query                           *editionQueryFixture
	now, checkedAt                  time.Time
	oldOwner, oldFields, newerField string
	newerScanYear                   int
}

func (f *editionReviewFixture) evidence(t *testing.T) catalog.CurationEvidence {
	t.Helper()
	rows, err := catalog.LoadCurationEvidence(t.Context(), f.db, []string{f.releaseID}, f.writer.ArtworkExists)
	requirePendingRefreshOK(t, err)
	return rows[f.releaseID]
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
	page := editionPage(f.edition)
	f.query = &editionQueryFixture{byBarcode: page, byCatalog: page}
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
		if e := f.evidence(t); e.Year != f.newerScanYear || len(e.StaleAuto) == 0 || e.Automatic["year"] {
			t.Fatalf("扫描更新应使旧自动年份失效：年份 %d，有效自动年份 %t，过期字段 %+v", e.Year, e.Automatic["year"], e.StaleAuto)
		}
	}
	next := f.checkedAt.Add(editionReviewInterval)
	state := curation.WorkState{Subject: "release", TargetID: f.releaseID, Status: "matched", Generation: 7,
		RuleVersion: MatchRuleVersion, MatchRuleVersion: MatchRuleVersion, NextAttemptAt: &next,
		Result: jsonValue(map[string]any{"method": method, "track_fields": "done"})}
	if tc.trigger == "规则升级" {
		state.RuleVersion, state.MatchRuleVersion = MatchRuleVersion-1, MatchRuleVersion-1
	}
	releaseInputs(f.evidence(t)).record(&state)
	requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
	requirePendingRefreshOK(t, f.worker.refreshReleaseQueue(ctx, f.releaseID))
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

func (f *editionReviewFixture) assertReplaced(t *testing.T, by string) {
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
	f.count(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND year=$2 AND edition=$3 AND label=$4 AND barcode=$5 AND catalog_number=$6`,
		f.releaseID, wantYear, f.edition.Disambiguation, f.edition.Labels[0].Name, f.edition.Barcode, f.edition.Labels[0].CatalogNumber)
	f.count(t, 2, `SELECT count(*) FROM operations_match_writes d JOIN operations o ON o.id=d.operation_id WHERE d.match_operation_id=$1 AND o.operation_type='release_auto_correction'`, owner)
	f.count(t, 2, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)`, f.oldOwner, f.oldFields)
	f.count(t, 0, `SELECT count(*) FROM curation_suppressions`)
	if f.newerField != "" {
		f.count(t, 1, `SELECT count(*) FROM release_auto_values WHERE release_id=$1 AND field='album_artist' AND operation_id=$2 AND text_value='较新署名'`, f.releaseID, f.newerField)
	}
	if f.newerScanYear != 0 {
		f.count(t, 0, `SELECT count(*) FROM release_auto_values WHERE release_id=$1 AND field='year'`, f.releaseID)
	}
	state := testQueueWorkState(t, f.worker, "release", f.releaseID)
	if state.Status != "matched" || state.Generation != 8 || state.MatchRuleVersion != MatchRuleVersion ||
		state.RequeryMatchVersion != 0 || state.ManualRequestedAt != nil || state.NextAttemptAt != nil {
		t.Fatalf("成功换版未提交相应的工作状态：%+v", state)
	}
}

func (f *editionReviewFixture) assertOldMatch(t *testing.T) {
	t.Helper()
	f.count(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND operation_id=$2`, f.releaseID, f.oldOwner)
	f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND checked_at=$2 AND match_operation_id=$3`, f.releaseID, f.checkedAt, f.oldOwner)
	f.count(t, 2, `SELECT count(*) FROM release_auto_values WHERE release_id=$1 AND operation_id=$2`, f.releaseID, f.oldFields)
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
				var dbErr interface{ SQLState() string }
				if !errors.As(err, &dbErr) || dbErr.SQLState() != "23514" {
					t.Fatalf("预期结论写入失败引发事务回滚，得到 %v", err)
				}
			case "来源失败后重试":
				var pause *sources.QueuePause
				if !errors.As(err, &pause) || pause.Source != "musicbrainz" || pause.Reason != "source_unavailable" ||
					state.Status != "try_later" || state.NextAttemptAt == nil || !state.NextAttemptAt.Equal(pause.RetryAt) ||
					state.RetrySource != "musicbrainz" || state.Generation != 7 {
					t.Fatalf("失败后应进入 MusicBrainz 重试：错误 %v，状态 %+v", err, state)
				}
				f.query.queryError = nil
				f.now = state.NextAttemptAt.Add(time.Second)
				if err = f.worker.processQueueItem(ctx, f.queue(t)); !errors.Is(err, errReleaseChanged) {
					t.Fatalf("来源恢复后应完成换版：%v", err)
				}
				f.assertReplaced(t, "barcode")
			}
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
