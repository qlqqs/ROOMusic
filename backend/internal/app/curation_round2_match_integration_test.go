package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQL整理匹配地区版保留本地条码(t *testing.T) {
	const localBarcode = "4006381333931"
	const remoteBarcode = "5901234123457"
	requireEdition := func(t *testing.T, app *integrationTestApplication, target, remote, label string) {
		t.Helper()
		b3RequireCount(t, app, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND external_id=$2`, target, remote)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND barcode=$2 AND label=$3`, target, localBarcode, label)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source='musicbrainz' AND field='barcode' AND value=to_jsonb($2::text)`, target, remoteBarcode)
	}

	t.Run("程序按名字认组并保留本地条码", func(t *testing.T) {
		artist := metricArtist{ID: uuid.New(), Name: "合成地区版艺人"}
		s := cMatchAlbum("合成地区版专辑", artist.Name, 3, artist.ID)
		s.Local.Tags = map[string]string{"BARCODE": localBarcode}
		s.External.Artists = []metricArtist{artist}
		r := &s.External.Releases[0]
		r.Barcode = remoteBarcode
		clock := newProgramClock()
		app, mock, _ := newCurationMockApplication(t, writeMetricCatalog(t, []metricSample{s}), clock)
		admin := app.createUser(t, "admin")
		b3Root(t, app)
		writeMetricSample(t, app.allowedRoot, s)
		scanAndConfirmCuration(t, app, &admin)
		publishSearch(t, app)
		entry := metricScannedEntry(t, app, s)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM releases WHERE id=$1 AND barcode=$2`, entry.release, localBarcode)
		b3Enable(t, app, admin)
		clock.advance(t, time.Minute)

		b3RequireReleaseResult(t, app, entry.release, "matched", "search", "unavailable", "")
		b3RequireCount(t, app, 1, `SELECT count(*) FROM external_links WHERE object_type='release_group_match' AND object_id=$1 AND external_id=$2`, entry.release, r.Group)
		b3RequireCount(t, app, 0, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1`, entry.release)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND barcode=$2`, entry.release, localBarcode)
		b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND field IN ('barcode','catalog_number','label','edition')`, entry.release)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_release_match_results
            WHERE release_id=$1 AND source='musicbrainz' AND status='matched' AND accepted_differences=ARRAY['barcode_mismatch'] AND NOT found_via_hint`, entry.release)
		var barcodeLookup, titleLookup, detailRead bool
		for _, req := range cMatchRequests(t, mock) {
			switch {
			case req.Path == "/musicbrainz/ws/2/release" && strings.Contains(req.Query.Get("query"), "barcode:"+localBarcode):
				barcodeLookup = true
			case req.Path == "/musicbrainz/ws/2/release" && strings.Contains(req.Query.Get("query"), `release:"`+s.Local.Album+`"`):
				titleLookup = true
			case req.Path == "/musicbrainz/ws/2/release/"+r.ID:
				detailRead = true
			}
		}
		if !barcodeLookup || !titleLookup || !detailRead {
			t.Fatalf("期望条码查找、名字查询及详情核对，实际 %t/%t/%t", barcodeLookup, titleLookup, detailRead)
		}
	})

	t.Run("管理员从冲突候选点名", func(t *testing.T) {
		f := newProgramFixture(t)
		f.enable(t)
		app := f.application
		track, r := f.tagged(t)
		r.Barcode, r.Complete = remoteBarcode, true
		r.Media[0].Tracks[0].Title = "合成地区版曲目"
		r.Media[0].Tracks[0].ISRCs = []string{"USABC2300001"}
		f.source.releases[r.ID] = r
		mustExec(t, app, `UPDATE releases SET barcode=$2 WHERE id=$1`, f.a, localBarcode)
		mustExec(t, app, `UPDATE tracks SET title=$2,duration_seconds=100 WHERE id=$1`, track, r.Media[0].Tracks[0].Title)
		programTag(t, app, track, "isrc", r.Media[0].Tracks[0].ISRCs[0])
		refreshFixtureLayers(t, app, f.a)

		ctx := t.Context()
		local, err := f.writer.LoadCurationEvidence(ctx, []string{f.a})
		requireCurationOK(t, err)
		e := local[f.a]
		requireCurationOK(t, curation.SaveWorkState(ctx, app.database, curation.WorkState{
			Subject: "release", TargetID: f.a, Status: "conflict", InputDigest: program.ReleaseDigest(e), FileDigest: e.FileDigest,
			RuleVersion: program.StoredRuleVersion, MatchRuleVersion: program.MatchRuleVersion,
		}))
		choice := curation.MatchChoice{Source: "musicbrainz", SnapshotID: uuid.New(), ExternalID: r.ID}
		candidates, err := json.Marshal([]program.Candidate{{ExternalID: r.ID, Entity: "release", Method: "search", Title: r.Title}})
		requireCurationOK(t, err)
		checked := f.clock.options().Now()
		requireCurationOK(t, curation.SaveReleaseMatchResult(ctx, app.database, f.a, curation.ReleaseMatchResult{
			Source: choice.Source, SnapshotID: choice.SnapshotID, Status: "conflict", Reason: "ambiguous_editions", CheckedAt: &checked, Candidates: candidates,
		}))
		matcher := program.NewModelMatcher(app.database, f.writer, f.gate)
		got, err := matcher.SelectMatch(ctx, f.a, f.admin.id, uuid.New(), choice)
		requireCurationOK(t, err)
		if got.Status != "matched" || got.Selection == nil || got.Selection.ExternalID != r.ID {
			t.Fatalf("人工选择应写入指定版本，实际 %+v", got)
		}
		requireEdition(t, app, f.a, r.ID, r.Labels[0].Name)
	})

	t.Run("管家点名", func(t *testing.T) {
		s := liveGapsEditions(3)
		r := &s.External.Releases[0]
		r.Barcode = remoteBarcode
		r.Tracks[0].ISRC = "USABC2300001"
		f, clock := newJudgeProgramFixture(t, liveGapsSource(t, s))
		app := f.application
		target, tracks := liveGapsLocal(t, f, s, s.Local.Album)
		mustExec(t, app, `UPDATE releases SET barcode=$2 WHERE id=$1`, target, localBarcode)
		programTag(t, app, tracks[0], "isrc", r.Tracks[0].ISRC)
		refreshFixtureLayers(t, app, target)
		p := judgeFixtureItem(t, f, target, program.Candidate{Source: "musicbrainz", ExternalID: r.ID, Entity: "release", Method: "search"})
		judgeFixtureAnswer(t, f, p, curation.JudgeAnswer{SelectedID: r.ID})
		clock.advance(t, 0)
		requireEdition(t, app, target, r.ID, r.Label)
	})
}

func TestPostgreSQL整理匹配使用扫描版本词(t *testing.T) {
	artist := metricArtist{ID: uuid.New(), Name: "合成版本词艺人"}
	s := cMatchAlbum("合成扫描版本词", artist.Name, 3, artist.ID)
	s.Local.Album += " (纸带限量版)"
	s.External.Artists = []metricArtist{artist}
	r := s.External.Releases[0]
	clock := newProgramClock()
	app, mock, _ := newCurationMockApplication(t, writeMetricCatalog(t, []metricSample{s}), clock)
	admin := app.createUser(t, "admin")
	b3Root(t, app)
	writeMetricSample(t, app.allowedRoot, s)
	scanAndConfirmCuration(t, app, &admin)
	publishSearch(t, app)
	entry := metricScannedEntry(t, app, s)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM releases WHERE id=$1 AND '纸带限量版'=ANY(scan_version_terms)`, entry.release)
	b3Enable(t, app, admin)
	clock.advance(t, time.Minute)

	b3RequireReleaseResult(t, app, entry.release, "matched", "search", "unavailable", "")
	b3RequireCount(t, app, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND external_id=$2`, entry.release, r.ID)
	var strict, relaxed bool
	for _, req := range cMatchRequests(t, mock) {
		if req.Path != "/musicbrainz/ws/2/release" {
			continue
		}
		query := req.Query.Get("query")
		strict = strict || strings.Contains(query, "纸带限量版") && strings.Contains(query, "tracks:3")
		relaxed = relaxed || strings.Contains(query, `release:"`+r.Title+`"`)
	}
	if !strict || !relaxed {
		t.Fatalf("期望先查扫描标题，再用去掉版本后缀的标题查询，实际 %t/%t", strict, relaxed)
	}
}
