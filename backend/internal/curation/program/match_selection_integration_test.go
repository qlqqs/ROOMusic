package program

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func saveSelectedConflict(t *testing.T, f pendingRefreshFixture, release string, background MatchResult) curation.MatchChoice {
	t.Helper()
	e := selectedEvidence(t, f, release)
	checked := time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC)
	due := checked.AddDate(0, 3, 0)
	choice := curation.MatchChoice{Source: "musicbrainz", SnapshotID: uuid.New(), ExternalID: background.Candidates[0].ExternalID}
	requirePendingRefreshOK(t, curation.SaveWorkState(t.Context(), f.db, curation.WorkState{
		Subject: "release", TargetID: release, Status: "conflict", InputDigest: ReleaseDigest(e), FileDigest: e.FileDigest,
		RuleVersion: MatchRuleVersion, MatchRuleVersion: MatchRuleVersion, NextAttemptAt: &due, Result: jsonValue(background),
	}))
	requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(t.Context(), f.db, release, curation.ReleaseMatchResult{
		Source: choice.Source, SnapshotID: choice.SnapshotID, Status: "conflict", Reason: background.Conflicts[0],
		Conflicts: background.Conflicts, CheckedAt: &checked, Candidates: jsonValue(background.Candidates),
	}))
	return choice
}

func TestPostgreSQLSelectedCatalogNumberAlbumAndRestoreConflict(t *testing.T) {
	for _, entry := range []string{"冲突候选", "网页外部编号"} {
		t.Run(entry, func(t *testing.T) {
			ctx := t.Context()
			f := newPendingRefreshFixture(t)
			if entry == "冲突候选" {
				_, err := f.writer.SetSettings(ctx, f.adminID, true)
				requirePendingRefreshOK(t, err)
			}
			local, remote := selectedSubsetAlbum(25, 25)
			local.Title, local.Artist = "钢琴独奏全集第二十四辑", "合成钢琴家"
			remote.ID, remote.Title, remote.Artists[0].Name = uuid.New(), "钢琴与室内乐选集第二十四卷", "合成演奏者乙"
			local.CatalogNumber, local.Label = "CAT-24/25", "合成唱片社"
			remote.Labels = []sources.Label{{Name: local.Label, CatalogNumber: local.CatalogNumber}}
			remote.Group.Title = remote.Title
			albumOnDiscs(&local, &remote, 12, 13)
			release, _ := selectedAlbumInPostgres(t, f, local, &remote)
			e := selectedEvidence(t, f, release)
			if !slices.Equal(e.DiscPositions(), []int{1, 2}) || len(e.Tracks) != 25 {
				t.Fatalf("应加载两碟 25 首的扫描证据，实际碟号 %v，曲数 %d", e.DiscPositions(), len(e.Tracks))
			}

			finder := &programSearchProbe{
				b3MatchFinder: b3MatchFinder{releases: map[string]sources.Release{remote.ID: remote}},
				releasesFor: func(q curation.ReleaseSearch) []sources.Release {
					if q.CatalogNumber == local.CatalogNumber && q.Label == local.Label {
						return []sources.Release{remote}
					}
					return nil
				},
			}
			background, err := Match(ctx, e, finder, finder)
			requirePendingRefreshOK(t, err)
			wantMatch(t, background, "uncertain", "title_artist_mismatch")
			if background.Method != "catalog_number" || background.Level != "" || len(background.Candidates) != 1 {
				t.Fatalf("后台应保留目录号候选的名字冲突，实际 %+v", background)
			}
			hint := background.Candidates[0]
			checked, err := checkHintCandidate(ctx, e, "album", &hint, "catalog_number", curation.JudgeGroup{}, MatchSnapshot{}, finder, nil, false)
			requirePendingRefreshOK(t, err)
			wantMatch(t, checked, "uncertain", "title_artist_mismatch")

			choice := saveSelectedConflict(t, f, release, background)
			readConflict := func() string {
				t.Helper()
				var row string
				requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT to_jsonb(m)::text FROM curation_release_match_results m
 WHERE release_id=$1 AND source='musicbrainz'`, release).Scan(&row))
				return row
			}
			original, work := readConflict(), selectedWorkState(t, f, release)
			matcher := newSelectedAlbumPostgresMatcher(f, finder.releases)
			key := uuid.New()
			var owner, method, channel string
			switch entry {
			case "冲突候选":
				out, err := matcher.SelectMatch(ctx, release, f.adminID, key, choice)
				requirePendingRefreshOK(t, err)
				if out.Status != "matched" || out.Selection == nil || out.Selection.ExternalID != remote.ID || len(out.Selection.OperationIDs) == 0 {
					t.Fatalf("应返回所选候选及对应操作，实际 %+v", out)
				}
				owner, method, channel = out.Selection.OperationIDs[0], "catalog_number", "curation"
			case "网页外部编号":
				in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}
				preview, err := matcher.PreviewConflictExternal(ctx, in, f.adminID)
				requirePendingRefreshOK(t, err)
				if preview.Level != "release" || preview.MatchedMBID != remote.ID || preview.Edition.TrackCount != 25 || preview.Edition.DiscCount != 2 {
					t.Fatalf("应预览所选两碟发行，实际 %+v", preview)
				}
				out, err := matcher.SelectExternal(ctx, in, f.adminID, key, operations.Origin{Source: "web"}, uuid.New())
				requirePendingRefreshOK(t, err)
				if out.Level != "release" || out.MatchedMBID != remote.ID {
					t.Fatalf("应返回所选发行，实际 %+v", out)
				}
				owner, method, channel = out.OperationID, "model", "web"
			}
			pairs := testTrackPairs(e.Tracks[:12], remote.Media[0].Tracks)
			pairs = append(pairs, testTrackPairs(e.Tracks[12:], remote.Media[1].Tracks)...)
			requireStoredSelectedRelease(t, f, release, remote, method, owner, pairs)
			requireSelectedOrigin(t, f, owner, channel, "musicbrainz", "人工选定")

			_, err = operations.Run(ctx, f.db, operations.Spec{
				ActorID: f.adminID, Type: operations.TypeRevert, Key: uuid.New(),
				Fingerprint: operations.Fingerprint(map[string]any{"type": operations.TypeRevert, "operation_id": owner}),
			}, operations.RevertExecutor(curation.ExternalLinkOperations(f.writer), owner))
			requirePendingRefreshOK(t, err)
			var links int
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM external_links WHERE operation_id=$1`, owner).Scan(&links))
			if links != 0 || readConflict() != original {
				t.Fatalf("撤销后应删除所选对应并恢复原冲突，剩余链接 %d，结果 %s", links, readConflict())
			}
			restored := selectedWorkState(t, f, release)
			if restored.Status != "conflict" || restored.FileDigest != work.FileDigest || restored.InputDigest != work.InputDigest ||
				restored.NextAttemptAt == nil || !restored.NextAttemptAt.Equal(*work.NextAttemptAt) || !bytes.Equal(restored.Result, work.Result) {
				t.Fatalf("撤销后应恢复工作状态、原依据和重查时间，实际 %+v", restored)
			}
		})
	}
}

func TestPostgreSQLSelectedExternalPartialTrackPairs(t *testing.T) {
	t.Run("三首对四十六首", func(t *testing.T) {
		f := newPendingRefreshFixture(t)
		local, remote := selectedSubsetAlbum(3, 46)
		local.Tracks[0].Title, local.Tracks[1].Title, local.Tracks[2].Title = "曲5", "曲39", "本地独有曲"
		remote.ID = uuid.New()
		release, ids := selectedAlbumInPostgres(t, f, local, &remote)
		matcher := newSelectedAlbumPostgresMatcher(f, map[string]sources.Release{remote.ID: remote})
		in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}
		out, err := matcher.SelectExternal(t.Context(), in, f.adminID, uuid.New(), operations.Origin{Source: "chat"}, uuid.New())
		requirePendingRefreshOK(t, err)
		if out.Level != "release" || out.MatchedMBID != remote.ID {
			t.Fatalf("应对应四十六首的发行，实际 %+v", out)
		}
		requireStoredSelectedRelease(t, f, release, remote, "model", out.OperationID, []TrackPair{
			{ids[0], remote.Media[0].Tracks[4].RecordingID}, {ids[1], remote.Media[0].Tracks[38].RecordingID},
		})
		requireSelectedOrigin(t, f, out.OperationID, "chat", "steward", "管家选定")
	})

	t.Run("单碟十三首对双碟十二首", func(t *testing.T) {
		f := newPendingRefreshFixture(t)
		local, remote := selectedSubsetAlbum(13, 13)
		local.Tracks[5].Title = "本地加曲"
		remote.Media[0].Tracks = slices.Delete(remote.Media[0].Tracks, 5, 6)
		remote.Media[0].TrackCount = 12
		remote.ID = uuid.New()
		discLayout := local
		discLayout.Tracks = slices.Delete(slices.Clone(local.Tracks), 5, 6)
		albumOnDiscs(&discLayout, &remote, 5, 7)
		release, _ := selectedAlbumInPostgres(t, f, local, &remote)
		matcher := newSelectedAlbumPostgresMatcher(f, map[string]sources.Release{remote.ID: remote})
		in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}
		out, err := matcher.SelectExternal(t.Context(), in, f.adminID, uuid.New(), operations.Origin{Source: "mcp", TokenID: uuid.New()}, uuid.New())
		requirePendingRefreshOK(t, err)
		if out.Level != "release" || out.MatchedMBID != remote.ID {
			t.Fatalf("应对应双碟发行，实际 %+v", out)
		}
		e := selectedEvidence(t, f, release)
		pairs := testTrackPairs(e.Tracks[:5], remote.Media[0].Tracks)
		pairs = append(pairs, testTrackPairs(e.Tracks[6:], remote.Media[1].Tracks)...)
		requireStoredSelectedRelease(t, f, release, remote, "model", out.OperationID, pairs)
		requireSelectedOrigin(t, f, out.OperationID, "mcp", "steward", "管家选定")
	})
}

func TestPostgreSQLSelectedExternalLooseRecording(t *testing.T) {
	f := newPendingRefreshFixture(t)
	local, remote := selectedSubsetAlbum(1, 1)
	release, ids := selectedAlbumInPostgres(t, f, local, &remote)
	f.exec(t, `UPDATE releases SET candidate_kind='loose_unknown' WHERE id=$1`, release)
	f.refreshLayers(t, release)
	length := int64(145000)
	recording := sources.Recording{ID: uuid.New(), Title: "另一首录音", Artists: []sources.Credit{{Name: "另一位表演者"}}, LengthMS: &length}
	e := selectedEvidence(t, f, release)
	if e.CandidateKind != "loose_unknown" || len(e.Tracks) != 1 || e.Tracks[0].Title == recording.Title || e.Tracks[0].DurationSeconds == int(length/1000) {
		t.Fatalf("应加载名称和时长有差异的单轨散曲，实际 %+v", e)
	}
	finder := &b3MatchFinder{recordings: map[string]sources.Recording{recording.ID: recording}}
	gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Recordings: finder})
	matcher := NewModelMatcher(f.db, f.writer, gate)
	in := ExternalMatchInput{ReleaseID: release, Entity: "recording", MBID: recording.ID}
	out, err := matcher.SelectExternal(t.Context(), in, f.adminID, uuid.New(), operations.Origin{Source: "chat"}, uuid.New())
	requirePendingRefreshOK(t, err)
	if out.Level != "recording" || out.MatchedMBID != recording.ID {
		t.Fatalf("应对应所选录音，实际 %+v", out)
	}
	requireStoredSelectedMatch(t, f, release, "recording", "model", out.OperationID, map[string]string{"track/" + ids[0]: recording.ID})
}

func TestPostgreSQLSelectedConflictPreconditions(t *testing.T) {
	for _, name := range []string{"快照已替换", "文件摘要已变化", "已确认不对应"} {
		t.Run(name, func(t *testing.T) {
			f := newPendingRefreshFixture(t)
			local, remote := selectedSubsetAlbum(2, 2)
			remote.ID = uuid.New()
			release, tracks := selectedAlbumInPostgres(t, f, local, &remote)
			conflict := uncertain(newMatch("album", "search"), "title_artist_mismatch")
			conflict.Candidates = []Candidate{releaseCandidate("search", remote)}
			choice := saveSelectedConflict(t, f, release, conflict)
			switch name {
			case "快照已替换":
				f.exec(t, `UPDATE curation_release_match_results SET snapshot_id=$2 WHERE release_id=$1`, release, uuid.New())
			case "文件摘要已变化":
				f.exec(t, `UPDATE tracks SET relative_path='retagged.flac',observed_at=now() WHERE id=$1`, tracks[0])
				if selectedEvidence(t, f, release).FileDigest == selectedWorkState(t, f, release).FileDigest {
					t.Fatal("合成文件变更应使当前文件摘要不同")
				}
			case "已确认不对应":
				testRequeryDismiss(t, f, release, choice.SnapshotID)
			}

			matcher := newSelectedAlbumPostgresMatcher(f, map[string]sources.Release{remote.ID: remote})
			before := selectedAlbumStoredMatch(t, f)
			out, err := matcher.SelectMatch(t.Context(), release, f.adminID, uuid.New(), choice)
			requireSelectedRejection(t, err, "item_stale")
			if out.Selection != nil || selectedAlbumStoredMatch(t, f) != before {
				t.Fatalf("拒绝选定后应保留整理数据，实际响应 %+v", out)
			}
			if name == "已确认不对应" {
				in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}
				requireSelectedAlbumPostgresRejection(t, f, matcher, in, "item_stale")
			}
		})
	}
}
