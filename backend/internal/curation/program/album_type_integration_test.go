package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

// 此来源记录每次查询，不在夹具内缓存，避免掩盖整理程序重复查询。
type albumTypeSourceFixture struct {
	*editionQueryFixture
	groups     map[string]sources.Group
	groupReads []string
}

func (f *albumTypeSourceFixture) GroupMetadata(_ context.Context, id string) (sources.Group, error) {
	f.groupReads = append(f.groupReads, id)
	group, ok := f.groups[id]
	if !ok {
		return sources.Group{}, sources.ErrNotFound
	}
	return group, nil
}

func newAlbumTypeWorker(t *testing.T, f pendingRefreshFixture, finder *albumTypeSourceFixture, opts Options) *Worker {
	t.Helper()
	gate := curation.NewSources(f.db, curation.SourceRegistration{
		Declaration: musicbrainz.Declaration(), Releases: finder, Recordings: finder,
	})
	return NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, opts)
}

func TestPostgreSQLAlbumTypeGroupMatch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		inSearch bool
	}{
		{name: "候选含类型和首发日期", inSearch: true},
		{name: "一次查询同时补类型和首发日期"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const title, artist = "合成同组多版本专辑", "合成乐队"
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			f := newPendingRefreshFixture(t)
			requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
			_, err := f.writer.SetSettings(ctx, f.adminID, true)
			requirePendingRefreshOK(t, err)
			release, _ := f.release(t, title, artist)
			f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, release)
			f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity)
				SELECT gen_random_uuid(),m.id,n,'曲'||n,$3,1,$2,$1::text||'/'||n||'.flac','present',now(),'physical',$1::text||'/'||n
				FROM media m CROSS JOIN generate_series(3,5) AS n WHERE m.release_id=$1::uuid`, release, f.rootID, artist)
			f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release)
			f.refreshLayers(t, release)

			group := sources.Group{ID: uuid.New(), Title: title, PrimaryType: "Album", SecondaryTypes: []string{"Live"}, FirstReleaseDate: "1987-05-06"}
			_, first := b3Album(5)
			first.ID, first.Title, first.Complete, first.Barcode, first.Labels = uuid.New(), title, true, "", nil
			first.Date = "2004-01-02"
			first.Artists = []sources.Credit{{Name: artist, ArtistID: uuid.New()}}
			first.Group = group
			if !tc.inSearch {
				first.Group = sources.Group{ID: group.ID, Title: group.Title}
			}
			first.Media[0].TrackCount = len(first.Media[0].Tracks)
			for i := range first.Media[0].Tracks {
				track := &first.Media[0].Tracks[i]
				track.ID, track.RecordingID, track.Title = uuid.New(), uuid.New(), fmt.Sprintf("曲%d", i+1)
			}
			second := first
			second.ID = uuid.New()
			finder := &albumTypeSourceFixture{
				editionQueryFixture: &editionQueryFixture{byName: func(query curation.ReleaseSearch) curation.ReleasePage {
					if query.Title == title {
						return editionPage(first, second)
					}
					return editionPage()
				}},
				groups: map[string]sources.Group{group.ID: group},
			}
			w := newAlbumTypeWorker(t, f, finder, Options{})
			requirePendingRefreshOK(t, w.refreshQueueProjection(ctx))
			requirePendingRefreshOK(t, w.drainQueues(ctx, []string{"release"}))

			entries, err := f.writer.LoadCurationEvidence(ctx, []string{release})
			requirePendingRefreshOK(t, err)
			e := entries[release]
			if e.ReleaseGroupMatchID != group.ID || e.ExternalID != "" {
				t.Fatalf("应匹配发行组 %s，实际组级对应 %q、版本对应 %q", group.ID, e.ReleaseGroupMatchID, e.ExternalID)
			}
			requireEffectiveAlbumTypes(t, f.db, release, []string{"Album", "Live"})
			var displayYear int
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT year FROM release_effective WHERE id=$1`, release).Scan(&displayYear))
			if displayYear != 1987 {
				t.Errorf("发行年份为 %d，期望使用组首发年份 1987", displayYear)
			}
			var wantReads []string
			if !tc.inSearch {
				wantReads = []string{group.ID}
			}
			if !slices.Equal(finder.groupReads, wantReads) {
				t.Errorf("发行组查询 %q，期望 %q", finder.groupReads, wantReads)
			}
		})
	}
}

func requireEffectiveAlbumTypes(t *testing.T, db *sql.DB, id string, want []string) {
	t.Helper()
	var raw []byte
	requirePendingRefreshOK(t, db.QueryRowContext(t.Context(), `SELECT to_jsonb(album_types) FROM release_effective WHERE id=$1`, id).Scan(&raw))
	var got []string
	requirePendingRefreshOK(t, json.Unmarshal(raw, &got))
	if !slices.Equal(got, want) {
		t.Errorf("发行 %s 的有效类型 %q，期望 %q", id, got, want)
	}
}

func TestPostgreSQLAlbumTypeBackfill(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	f := newPendingRefreshFixture(t)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	now := time.Date(2026, 1, 4, 13, 0, 0, 0, time.UTC)
	checkedAt := now.Add(-time.Hour)
	cachedEdition, sharedGroup, emptyGroup := uuid.New(), uuid.New(), uuid.New()
	finder := &albumTypeSourceFixture{
		editionQueryFixture: &editionQueryFixture{b3MatchFinder: b3MatchFinder{releases: map[string]sources.Release{cachedEdition: {ID: cachedEdition, Complete: true}}}},
		groups: map[string]sources.Group{
			sharedGroup: {ID: sharedGroup, PrimaryType: "Album", SecondaryTypes: []string{"Live"}},
			emptyGroup:  {ID: emptyGroup},
		},
	}
	opts := Options{Now: func() time.Time { return now }}
	matchSnapshot := func(id string) string {
		t.Helper()
		var snapshot string
		requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT jsonb_build_array(to_jsonb(l),to_jsonb(r),to_jsonb(m))::text
			FROM external_links l JOIN curation_release_match_results r ON r.release_id=l.object_id AND r.source=l.source
			JOIN curation_edition_matches m ON m.release_id=l.object_id AND m.operation_id=l.operation_id
			WHERE l.object_type IN ('release_group_match','release') AND l.source='musicbrainz' AND l.object_id=$1`, id).Scan(&snapshot))
		return snapshot
	}
	type legacyRelease struct {
		name, id, groupID, before string
		want                      []string
	}
	releases := []legacyRelease{
		{name: "已有具体发行快照", want: []string{"EP"}},
		{name: "共享发行组第一版", groupID: sharedGroup, want: []string{"Album", "Live"}},
		{name: "共享发行组第二版", groupID: sharedGroup, want: []string{"Album", "Live"}},
		{name: "上游无类型", groupID: emptyGroup},
	}
	const generation = 7
	for i := range releases {
		legacy := &releases[i]
		legacy.id, _ = f.release(t, legacy.name, "合成升级乐队")
		f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, legacy.id)
		link := curation.LinkIntent{ObjectType: "release_group_match", ObjectID: legacy.id, ExternalID: legacy.groupID}
		level := "release_group"
		if legacy.groupID == "" {
			level = "release"
			link.ObjectType, link.ExternalID = level, cachedEdition
			f.exec(t, `INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at)
                VALUES('musicbrainz','release',$1,'/synthetic',jsonb_build_object('id',$1::text,'release-group',jsonb_build_object('primary-type','EP')),now())`, cachedEdition)
		}
		_, err := f.writer.ApplyLinks(ctx, curation.LinkRequest{
			ReleaseID: legacy.id, ExternalSource: "musicbrainz", Method: "tag_id", Confidence: "certain", Key: uuid.New(),
			Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成既有发行组对应"},
			Links:  []curation.LinkIntent{link}, CheckEvidence: func(context.Context, *sql.Tx) error { return nil },
		})
		requirePendingRefreshOK(t, err)
		requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, legacy.id,
			curation.ReleaseMatchResult{Source: "musicbrainz", Status: "matched", CheckedAt: &checkedAt}))
		entries, err := f.writer.LoadCurationEvidence(ctx, []string{legacy.id})
		requirePendingRefreshOK(t, err)
		state := curation.WorkState{
			Subject: "release", TargetID: legacy.id, Status: "matched", Generation: generation,
			RuleVersion: MatchRuleVersion, MatchRuleVersion: MatchRuleVersion,
			Result: jsonValue(map[string]string{"method": "tag_id", "level": level, "track_fields": "done", "artist_links": "done", "release_merge": "done"}),
		}
		releaseInputs(entries[legacy.id]).record(&state)
		requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
		legacy.before = matchSnapshot(legacy.id)
	}

	_, err = f.writer.RetryCuration(ctx, f.adminID, uuid.New(), "musicbrainz_fields")
	requirePendingRefreshOK(t, err)

	// 重启工作者后再发布队列，验证完成版本能阻止重复补齐无类型的发行。
	for pass := 1; pass <= 2; pass++ {
		w := newAlbumTypeWorker(t, f, finder, opts)
		requirePendingRefreshOK(t, w.refreshQueueProjection(ctx))
		requirePendingRefreshOK(t, w.drainQueues(ctx, []string{"release"}))
		if pass == 1 {
			slices.Sort(finder.groupReads)
			wantReads := []string{sharedGroup, emptyGroup}
			slices.Sort(wantReads)
			if !slices.Equal(finder.groupReads, wantReads) {
				t.Errorf("补齐发行组查询 %q，期望只查 %q", finder.groupReads, wantReads)
			}
		} else if len(finder.groupReads) != 2 {
			t.Errorf("重启后重复查询发行组，累计 %q", finder.groupReads)
		}
		for _, legacy := range releases {
			state := testQueueWorkState(t, w, "release", legacy.id)
			if legacy.groupID != "" && state.AlbumTypeVersion != AlbumTypeRuleVersion || state.Generation != generation || state.Status != "matched" {
				t.Errorf("第 %d 轮 %s 的补齐版本 %d、代次 %d、状态 %s", pass, legacy.name, state.AlbumTypeVersion, state.Generation, state.Status)
			}
			if after := matchSnapshot(legacy.id); after != legacy.before {
				t.Errorf("第 %d 轮补齐改变了 %s 的匹配记录：%s → %s", pass, legacy.name, legacy.before, after)
			}
		}
	}
	if !slices.Equal(finder.releaseReads, []string{cachedEdition}) || len(finder.recordingReads)+len(finder.lookups)+finder.searches != 0 {
		t.Errorf("补齐不应重新匹配，版本查询 %q、录音查询 %q、搜索 %q/%d",
			finder.releaseReads, finder.recordingReads, finder.lookups, finder.searches)
	}
	for _, legacy := range releases {
		requireEffectiveAlbumTypes(t, f.db, legacy.id, legacy.want)
	}
}
