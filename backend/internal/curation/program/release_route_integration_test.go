package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

// linkReviewFinder 的名字查询每次给出完整的一页 search，条码查询给出登记过的同条码版本。
// failure 用来模拟来源临时出错，failAt 只让第几次查询出错，linkedFailure 只让按编号读原对应出错。
// merged 登记已被合并的发行组：按旧编号读到的是现用组的内容，编号也是现用的。
type linkReviewFinder struct {
	b3MatchFinder
	failure, linkedFailure error
	failAt                 int
	queries                []curation.ReleaseSearch
	merged                 map[string]string
	groupReads             []string
}

func (f *linkReviewFinder) SearchReleasePage(_ context.Context, q curation.ReleaseSearch) (curation.ReleasePage, error) {
	f.searches++
	f.queries = append(f.queries, q)
	if f.failure != nil {
		return curation.ReleasePage{}, f.failure
	}
	if f.searches == f.failAt {
		return curation.ReleasePage{}, sources.ErrInvalidResponse
	}
	items := f.search
	if len(q.Barcodes) > 0 {
		items = nil
		for _, r := range f.releases {
			if slices.Contains(q.Barcodes, r.Barcode) {
				items = append(items, r)
			}
		}
	}
	return curation.ReleasePage{Items: items, PageInfo: curation.PageInfo{Complete: true}}, nil
}

func (f *linkReviewFinder) ReleaseByID(ctx context.Context, id string) (sources.Release, error) {
	r, err := f.b3MatchFinder.ReleaseByID(ctx, id)
	if f.linkedFailure != nil {
		return sources.Release{}, f.linkedFailure
	}
	return r, err
}

func (f *linkReviewFinder) ReleaseGroupDetails(ctx context.Context, id string) (curation.ReleaseGroupDetails, error) {
	f.groupReads = append(f.groupReads, id)
	if f.linkedFailure != nil {
		return curation.ReleaseGroupDetails{}, f.linkedFailure
	}
	if current := f.merged[id]; current != "" {
		id = current
	}
	return f.b3MatchFinder.ReleaseGroupDetails(ctx, id)
}

type linkReviewFixture struct {
	pendingRefreshFixture
	worker *Worker
	finder *linkReviewFinder
	id     string
	tracks []string
	now    time.Time
	prints testQueuePrints
	lookup b3FingerprintFinder
	seen   []string
}

// newLinkReviewFixture 建一张 count 首的专辑，曲名为“曲1”“曲2”……，每首 100 秒。
func newLinkReviewFixture(t *testing.T, count int) *linkReviewFixture {
	t.Helper()
	ctx := t.Context()
	f := &linkReviewFixture{pendingRefreshFixture: newPendingRefreshFixture(t), finder: &linkReviewFinder{}, now: time.Now().UTC().Truncate(time.Second)}
	f.finder.releases = map[string]sources.Release{}
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	f.addAlbum(t, count)
	return f
}

// next 在同一个库里换一张新专辑接着测，来源的登记和计数从头开始；前一张不再在库，它的工作状态、结论和对应都清掉。
func (f *linkReviewFixture) next(t *testing.T, count int) {
	t.Helper()
	f.exec(t, `UPDATE tracks SET source_status='missing'`)
	f.exec(t, `DELETE FROM curation_work_states`)
	f.exec(t, `DELETE FROM curation_release_match_results`)
	f.exec(t, `DELETE FROM external_links`)
	f.finder, f.seen = &linkReviewFinder{}, nil
	f.finder.releases = map[string]sources.Release{}
	f.addAlbum(t, count)
}

func (f *linkReviewFixture) addAlbum(t *testing.T, count int) {
	t.Helper()
	f.id, _ = f.release(t, "合成专辑", "乐队")
	f.addTracks(t, 3, count)
	f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, f.id)
	f.refreshLayers(t, f.id)
	f.loadTracks(t)
	f.newWorker()
}

func (f *linkReviewFixture) newWorker() {
	scan := func(context.Context) (bool, error) { return false, nil }
	registrations := []curation.SourceRegistration{{Declaration: musicbrainz.Declaration(), Releases: f.finder, Recordings: f.finder}}
	options := Options{Now: func() time.Time { return f.now }}
	if f.prints != nil {
		options.Fingerprints = f.prints
		registrations = append(registrations, curation.SourceRegistration{Declaration: sources.Declaration{ID: "acoustid", DefaultEnabled: true,
			Capabilities: []sources.Capability{sources.FingerprintLookup}}, Fingerprints: f.lookup})
	}
	f.worker = NewWorker(f.db, f.writer, curation.NewSources(f.db, registrations...).WithScanCheck(scan), scan, nil, options)
}

func (f *linkReviewFixture) addTracks(t *testing.T, from, to int) {
	t.Helper()
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity)
		SELECT x.id,m.id,x.n,'曲'||x.n,'乐队',1,$2,x.id::text||'.flac','present',now(),'physical',x.id::text
		FROM media m CROSS JOIN (SELECT gen_random_uuid() id,n FROM generate_series($3::integer,$4::integer) n) x WHERE m.release_id=$1`, f.id, f.rootID, from, to)
	f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.id)
	f.refreshLayers(t, f.id)
}

func (f *linkReviewFixture) loadTracks(t *testing.T) {
	t.Helper()
	f.tracks = nil
	for _, track := range f.evidence(t).SortedTracks() {
		f.tracks = append(f.tracks, track.ID)
	}
}

func (f *linkReviewFixture) evidence(t *testing.T) catalog.CurationEvidence {
	t.Helper()
	rows, err := f.writer.LoadCurationEvidence(t.Context(), []string{f.id})
	requirePendingRefreshOK(t, err)
	return rows[f.id]
}

// edition 登记一个 count 首的外部版本；各版本同位置的曲目是不同录音。
func (f *linkReviewFixture) edition(count int, group string) sources.Release {
	_, r := b3Album(count)
	r.ID, r.Complete, r.Barcode, r.Labels = uuid.New(), true, "", nil
	r.Group = sources.Group{ID: group, Title: r.Title, PrimaryType: "Album"}
	r.Artists = []sources.Credit{{Name: "乐队", ArtistID: "50000000-0000-4000-8000-000000000001"}}
	r.Media[0].TrackCount = count
	for i := range r.Media[0].Tracks {
		r.Media[0].Tracks[i].ID, r.Media[0].Tracks[i].RecordingID, r.Media[0].Tracks[i].Title = uuid.New(), uuid.New(), fmt.Sprintf("曲%d", i+1)
	}
	f.finder.releases[r.ID] = r
	return r
}

// link 直接写一条发行对应；provider 为 musicbrainz 且没有确认人时就是程序写的。
func (f *linkReviewFixture) link(t *testing.T, r sources.Release, provider, confirmedBy string) string {
	t.Helper()
	links := []curation.LinkIntent{{ObjectType: "release", ObjectID: f.id, ExternalID: r.ID, ExternalGroupID: r.Group.ID}}
	for i, id := range f.tracks {
		links = append(links, curation.LinkIntent{ObjectType: "track", ObjectID: id, ExternalID: r.Media[0].Tracks[i].RecordingID})
	}
	out, err := f.writer.ApplyLinks(t.Context(), curation.LinkRequest{ReleaseID: f.id, ExternalSource: "musicbrainz", Method: "search", Confidence: "certain",
		Key: uuid.New(), Source: curation.Source{Kind: "source", Provider: provider, Basis: "合成对应"}, ConfirmedBy: confirmedBy, Links: links})
	requirePendingRefreshOK(t, err)
	return out.OperationID
}

// linkGroup 直接写一条只到发行组的对应；viaHint 表示靠模型线索查到。
func (f *linkReviewFixture) linkGroup(t *testing.T, group, provider, confirmedBy string, viaHint bool) string {
	t.Helper()
	method, source := "search", curation.Source{Kind: "source", Provider: provider, Basis: "合成组级对应"}
	if viaHint {
		method, source = "model", curation.Source{Kind: "model", Provider: provider, Basis: "按合成线索查证"}
	}
	out, err := f.writer.ApplyLinks(t.Context(), curation.LinkRequest{ReleaseID: f.id, ExternalSource: "musicbrainz", Method: method, Confidence: "certain",
		Key: uuid.New(), Source: source, ConfirmedBy: confirmedBy, Links: []curation.LinkIntent{{ObjectType: "release_group_match", ObjectID: f.id, ExternalID: group}},
		RequireAll: provider == "steward", CheckEvidence: func(context.Context, *sql.Tx) error { return nil }})
	requirePendingRefreshOK(t, err)
	return out.OperationID
}

// merge 相当于 MusicBrainz 把发行组 from 并入 to：来源只给现用编号，本地登记的仍是 from。
func (f *linkReviewFixture) merge(from, to string) {
	f.finder.merged = map[string]string{from: to}
	for id, r := range f.finder.releases {
		if r.Group.ID == from {
			r.Group.ID = to
			f.finder.releases[id] = r
		}
	}
}

// watchStatuses 记下工作状态经过的每个取值，包括一轮之内的中间状态。
func (f *linkReviewFixture) watchStatuses(t *testing.T) func() []string {
	t.Helper()
	f.exec(t, `CREATE TABLE IF NOT EXISTS synthetic_status_log(id bigserial PRIMARY KEY,status text NOT NULL)`)
	f.exec(t, `TRUNCATE synthetic_status_log`)
	f.exec(t, `CREATE OR REPLACE FUNCTION synthetic_log_status() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO synthetic_status_log(status) VALUES(NEW.status); RETURN NULL; END $$`)
	f.exec(t, `CREATE OR REPLACE TRIGGER synthetic_log_status AFTER UPDATE ON curation_work_states FOR EACH ROW WHEN (NEW.subject='release') EXECUTE FUNCTION synthetic_log_status()`)
	return func() []string {
		t.Helper()
		var raw []byte
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT coalesce(jsonb_agg(status ORDER BY id),'[]') FROM synthetic_status_log`).Scan(&raw))
		var statuses []string
		requirePendingRefreshOK(t, json.Unmarshal(raw, &statuses))
		return statuses
	}
}

// settle 登记对应已处理完的工作状态和来源结论。
func (f *linkReviewFixture) settle(t *testing.T, status string, version int16, result curation.ReleaseMatchResult) {
	t.Helper()
	checked := f.now.Add(-24 * time.Hour)
	result.Source, result.Status, result.CheckedAt = "musicbrainz", status, &checked
	requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(t.Context(), f.db, f.id, result))
	state := curation.WorkState{Subject: "release", TargetID: f.id, Status: status, Generation: 3, RuleVersion: version, MatchRuleVersion: version, AlbumTypeVersion: AlbumTypeRuleVersion,
		Result: jsonValue(map[string]any{"mode": "album", "method": "search", "level": "release", "conflicts": result.Conflicts, "track_fields": "done", "artist_links": "done", "release_merge": "done"})}
	releaseInputs(f.evidence(t)).record(&state)
	requirePendingRefreshOK(t, curation.SaveWorkState(t.Context(), f.db, state))
}

// changeFiles 相当于文件被重写过一次，并过了确认期。
func (f *linkReviewFixture) changeFiles(t *testing.T) {
	t.Helper()
	f.exec(t, `UPDATE tracks SET source_modified_at=coalesce(source_modified_at,now())+interval '1 second' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.id)
	f.exec(t, `UPDATE releases SET curation_confirmed=true,curation_changed_at=NULL WHERE id=$1`, f.id)
	f.refreshLayers(t, f.id)
}

func (f *linkReviewFixture) round(t *testing.T) string {
	t.Helper()
	requirePendingRefreshOK(t, f.worker.refreshQueueProjection(t.Context()))
	requirePendingRefreshOK(t, f.worker.drainQueues(t.Context(), []string{"release", "fingerprint"}))
	status := testQueueWorkState(t, f.worker, "release", f.id).Status
	f.seen = append(f.seen, status)
	return status
}

// rounds 跑到状态稳定为止，每轮推进一小时。
func (f *linkReviewFixture) rounds(t *testing.T, n int) string {
	t.Helper()
	var status string
	for range n {
		status = f.round(t)
		f.now = f.now.Add(time.Hour)
	}
	return status
}

func (f *linkReviewFixture) count(t *testing.T, want int, query string, args ...any) {
	t.Helper()
	var got int
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), query, args...).Scan(&got))
	if got != want {
		t.Fatalf("%s 返回 %d，期望 %d", query, got, want)
	}
}

// requireLinked 要求专辑对应到 r，曲目按位置对应，冲突列表里没有它。
func (f *linkReviewFixture) requireLinked(t *testing.T, r sources.Release) {
	t.Helper()
	e := f.evidence(t)
	if e.ExternalID != r.ID {
		t.Fatalf("对应到 %q，期望 %q；经过的状态 %v", e.ExternalID, r.ID, f.seen)
	}
	for i, track := range e.SortedTracks() {
		if want := r.Media[0].Tracks[i].RecordingID; track.ExternalID != want {
			t.Fatalf("第 %d 首对应录音 %q，期望 %q", i+1, track.ExternalID, want)
		}
	}
	f.count(t, 1, `SELECT count(*) FROM curation_work_states s JOIN curation_release_match_results m ON m.release_id=s.target_id AND m.source='musicbrainz'
		WHERE s.subject='release' AND s.target_id=$1 AND s.status='matched' AND NOT s.needs_work AND s.match_rule_version=$2
		AND m.status='matched' AND m.conflicts='{}' AND m.candidates='[]'`, f.id, MatchRuleVersion)
	f.requireConflictList(t, 0)
}

// requireGroupLinked 要求专辑已匹配，只对应到发行组 group。
func (f *linkReviewFixture) requireGroupLinked(t *testing.T, group string) {
	t.Helper()
	if e := f.evidence(t); e.ExternalID != "" || e.ReleaseGroupMatchID != group {
		t.Fatalf("对应到发行 %q、发行组 %q，期望只对应到发行组 %q；经过的状态 %v", e.ExternalID, e.ReleaseGroupMatchID, group, f.seen)
	}
	f.count(t, 1, `SELECT count(*) FROM curation_work_states s JOIN curation_release_match_results m ON m.release_id=s.target_id AND m.source='musicbrainz'
		WHERE s.subject='release' AND s.target_id=$1 AND s.status='matched' AND NOT s.needs_work AND s.match_rule_version=$2
		AND m.status='matched' AND m.conflicts='{}'`, f.id, MatchRuleVersion)
	f.requireConflictList(t, 0)
}

func (f *linkReviewFixture) requireConflictList(t *testing.T, want int) {
	t.Helper()
	raw, err := f.writer.MatchConflicts(t.Context(), 1, 20)
	requirePendingRefreshOK(t, err)
	var list struct{ Pagination struct{ Total int } }
	requirePendingRefreshOK(t, json.Unmarshal(raw, &list))
	if list.Pagination.Total != want {
		t.Fatalf("冲突列表有 %d 张，期望 %d：%s", list.Pagination.Total, want, raw)
	}
}

// requireKept 要求保留旧对应并记冲突，旧操作没有被撤回。
func (f *linkReviewFixture) requireKept(t *testing.T, r sources.Release, owner string) {
	t.Helper()
	if got := f.evidence(t).ExternalID; got != r.ID {
		t.Fatalf("应保留旧对应 %q，实际 %q；经过的状态 %v", r.ID, got, f.seen)
	}
	f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, owner)
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND status='conflict' AND NOT needs_work`, f.id)
	f.requireConflictList(t, 1)
}

// 人工、管家、模型线索选定的对应和没有操作来源的历史对应都不再核对，文件怎么变都保持已匹配。
func TestPostgreSQLSelectedLinkSurvivesFileChange(t *testing.T) {
	for _, tc := range []struct {
		name, provider string
		confirmed      bool
		hint, noOrigin bool
	}{
		{name: "人工选定", provider: "musicbrainz", confirmed: true},
		{name: "管家选定", provider: "steward"},
		{name: "模型线索", provider: "musicbrainz", hint: true},
		{name: "没有操作来源", provider: "musicbrainz", noOrigin: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLinkReviewFixture(t, 6)
			selected := f.edition(6, uuid.New())
			// 名字查询只给另一张发行，重新识别的话一定会换掉或记冲突。
			f.finder.search = []sources.Release{f.edition(6, uuid.New())}
			confirmedBy := ""
			if tc.confirmed {
				confirmedBy = f.adminID
			}
			f.link(t, selected, tc.provider, confirmedBy)
			f.settle(t, "matched", MatchRuleVersion, curation.ReleaseMatchResult{FoundViaHint: tc.hint, AcceptedDifferences: []string{"track_count"}})
			f.exec(t, `UPDATE curation_release_match_results SET selection='{"external_id":"合成选择"}' WHERE release_id=$1`, f.id)
			if tc.noOrigin {
				f.exec(t, `UPDATE external_links SET operation_id=NULL WHERE object_type='release' AND object_id=$1`, f.id)
				f.exec(t, `UPDATE curation_release_match_results SET selection=NULL WHERE release_id=$1`, f.id)
			}
			row := func() (raw string) {
				requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT to_jsonb(m)::text FROM curation_release_match_results m WHERE release_id=$1`, f.id).Scan(&raw))
				return raw
			}
			before := row()
			// 时长也改了，按编号核对一定不吻合。
			f.exec(t, `UPDATE tracks SET duration_seconds=300 WHERE id=ANY($1::uuid[])`, f.tracks[:4])
			f.changeFiles(t)
			f.rounds(t, 3)
			f.requireLinked(t, selected)
			if slices.Contains(f.seen, "conflict") || f.finder.searches != 0 || len(f.finder.releaseReads) != 0 {
				t.Fatalf("选定的对应不应查询来源或记冲突：状态 %v，搜索 %d 次，读发行 %v", f.seen, f.finder.searches, f.finder.releaseReads)
			}
			if after := row(); after != before {
				t.Fatalf("已匹配的结论不应改动：\n之前 %s\n之后 %s", before, after)
			}
			f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id IS NOT NULL`)
		})
	}
}

// 旧版本把核对不过的选定对应记成冲突；升级后恢复为已匹配，冲突和候选都清掉，最近一次查询的时刻不变。
func TestPostgreSQLUpgradeRestoresConflictedSelection(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	selected, other := f.edition(6, uuid.New()), f.edition(6, uuid.New())
	f.finder.search = []sources.Release{other}
	f.link(t, selected, "musicbrainz", f.adminID)
	f.settle(t, "conflict", MatchRuleVersion-1, curation.ReleaseMatchResult{Reason: "existing_link", Conflicts: []string{"existing_link"},
		Candidates: jsonValue([]Candidate{releaseCandidate("search", other)})})
	f.requireConflictList(t, 1)
	f.rounds(t, 2)
	f.requireLinked(t, selected)
	f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND coalesce(reason,'')='' AND checked_at=$2`, f.id, f.now.Add(-26*time.Hour))
	if f.finder.searches != 0 {
		t.Fatalf("选定的对应不需要查询来源，搜索了 %d 次", f.finder.searches)
	}
}

// 程序认到 11 首的版本后又补了一首：换到 12 首的版本，全程不进冲突列表。
func TestPostgreSQLAddedTrackMovesToLongerEdition(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		t.Run(map[bool]string{false: "一次认完", true: "中途来源出错"}[interrupted], func(t *testing.T) {
			f := newLinkReviewFixture(t, 11)
			group := uuid.New()
			short, long := f.edition(11, group), f.edition(12, group)
			f.finder.search = []sources.Release{short}
			f.rounds(t, 2)
			f.requireLinked(t, short)
			f.addTracks(t, 12, 12)
			f.changeFiles(t)
			f.finder.search = []sources.Release{short, long}
			if interrupted {
				f.finder.failure = sources.ErrInvalidResponse
				if status := f.round(t); status != "try_later" {
					t.Fatalf("来源出错应稍后重试，状态 %s", status)
				}
				if got := f.evidence(t).ExternalID; got != short.ID {
					t.Fatalf("没有结果前应保留旧对应，实际 %q", got)
				}
				f.finder.failure = nil
				f.now = f.now.Add(time.Hour)
			}
			f.rounds(t, 3)
			f.requireLinked(t, long)
			if slices.Contains(f.seen, "conflict") {
				t.Fatalf("换版途中不应记冲突：%v", f.seen)
			}
			f.count(t, 0, `SELECT count(*) FROM curation_suppressions`)
		})
	}
}

// 靠声纹证实、写法有差异的专辑，文件重写后重新识别仍认回同一张：保持已匹配，对应没有撤回重写。
func TestPostgreSQLFingerprintMatchSurvivesFileChange(t *testing.T) {
	f := newLinkReviewFixture(t, 4)
	r := f.edition(4, uuid.New())
	// 曲目少的专辑要求专辑名一致，只按发行编号核对通不过；逐首录音证实后才接受这种写法差异。
	r.Title += " 巡演现场录音"
	f.finder.releases[r.ID] = r
	var printed int
	f.prints = func(_ context.Context, id string) (TrackFingerprint, FingerprintStatus, error) {
		printed++
		return TrackFingerprint{Value: id, DurationSeconds: 100}, FingerprintOK, nil
	}
	f.lookup = func(id string) ([]sources.FingerprintMatch, error) {
		n := slices.Index(f.tracks, id)
		return []sources.FingerprintMatch{{Score: 1, Recordings: []sources.FingerprintRecording{{ID: r.Media[0].Tracks[n].RecordingID,
			Releases: []sources.FingerprintRelease{{ID: r.ID, Title: r.Title, TrackCount: 4, MediumCount: 1}}}}}}, nil
	}
	f.newWorker()
	f.rounds(t, 2)
	f.requireLinked(t, r)
	owner, err := requeryOwner(t.Context(), f.db, f.evidence(t))
	requirePendingRefreshOK(t, err)
	if owner == "" {
		t.Fatal("声纹写入的对应应属于程序")
	}
	printed = 0
	f.changeFiles(t)
	f.rounds(t, 3)
	f.requireLinked(t, r)
	f.count(t, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND operation_id=$2`, f.id, owner)
	f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, owner)
	if printed == 0 {
		t.Fatal("没有重新用声纹识别，用例没有测到")
	}
	if slices.Contains(f.seen, "conflict") {
		t.Fatalf("重新核对途中不应记冲突：%v", f.seen)
	}
}

// 核对不吻合又没有确定结果时，旧对应留着并记冲突；人工撤销过的编号即使是唯一合适的版本也不会换上。
func TestPostgreSQLUnconfirmedLinkIsKept(t *testing.T) {
	for _, tc := range []string{"查不到别的版本", "唯一合适的版本被撤销过", "两个组都合适"} {
		t.Run(tc, func(t *testing.T) {
			f := newLinkReviewFixture(t, 6)
			old := f.edition(5, uuid.New())
			f.tracks = f.tracks[:5]
			owner := f.link(t, old, "musicbrainz", "")
			f.loadTracks(t)
			f.settle(t, "matched", MatchRuleVersion, curation.ReleaseMatchResult{})
			fits := f.edition(6, uuid.New())
			switch tc {
			case "唯一合适的版本被撤销过":
				f.finder.search = []sources.Release{fits}
				f.exec(t, `INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,operation_id,created_by)
					VALUES('release',$1,'external_link',encode(sha256(convert_to('musicbrainz','UTF8')||decode('00','hex')||convert_to($2::text,'UTF8')),'hex'),to_jsonb($2::text),$3,$4)`,
					f.id, fits.ID, owner, f.adminID)
				suppressed, err := curation.LinkSuppressed(t.Context(), f.db, "release", f.id, "musicbrainz", fits.ID)
				requirePendingRefreshOK(t, err)
				if !suppressed {
					t.Fatal("撤销标记没有生效，用例没有测到")
				}
			case "两个组都合适":
				f.finder.search = []sources.Release{fits, f.edition(6, uuid.New())}
			}
			f.changeFiles(t)
			f.rounds(t, 3)
			f.requireKept(t, old, owner)
		})
	}
}

// 认回同一张发行，但两首歌的曲序改了：登记的录音对着另一个位置，曲目对应要改正。
func TestPostgreSQLReorderedTracksAreRelinked(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	r := f.edition(6, uuid.New())
	f.finder.search = []sources.Release{r}
	f.rounds(t, 2)
	f.requireLinked(t, r)
	f.exec(t, `UPDATE tracks SET position=CASE position WHEN 1 THEN 2 ELSE 1 END,title=CASE position WHEN 1 THEN '曲2' ELSE '曲1' END WHERE id=ANY($1::uuid[])`, f.tracks[:2])
	f.changeFiles(t)
	f.rounds(t, 3)
	f.requireLinked(t, r)
	if got := f.evidence(t).SortedTracks()[0].ID; got != f.tracks[1] {
		t.Fatalf("曲序没有对调，用例没有测到：第一首 %s", got)
	}
}

// 旧对应里有一条已被别的操作改过，撤不回来：保留旧对应、记冲突，排在后面的专辑照常识别。
func TestPostgreSQLUnrevertableLinkDoesNotStopQueue(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	group := uuid.New()
	old := f.edition(5, group)
	f.tracks = f.tracks[:5]
	owner := f.link(t, old, "musicbrainz", "")
	f.loadTracks(t)
	f.settle(t, "matched", MatchRuleVersion, curation.ReleaseMatchResult{})
	fits := f.edition(6, uuid.New())
	f.finder.search = []sources.Release{fits}
	f.exec(t, `DELETE FROM external_links WHERE object_type='track' AND object_id=$1`, f.tracks[0])
	_, err := f.writer.ApplyLinks(t.Context(), curation.LinkRequest{ReleaseID: f.id, ExternalSource: "musicbrainz", Method: "search", Confidence: "certain", Key: uuid.New(),
		Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成另一次对应"},
		Links:  []curation.LinkIntent{{ObjectType: "track", ObjectID: f.tracks[0], ExternalID: old.Media[0].Tracks[0].RecordingID}}})
	requirePendingRefreshOK(t, err)
	f.changeFiles(t)
	next, _ := f.release(t, "合成专辑", "乐队")
	f.exec(t, `UPDATE releases SET curation_confirmed=true,created_at=created_at-interval '1 day' WHERE id=$1`, next)
	f.refreshLayers(t, next)
	f.rounds(t, 3)
	f.requireKept(t, old, owner)
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND attempts>0 AND NOT needs_work`, next)
}

// 散曲的录音对应走同一套规则：程序写的重新识别，人工选定的不核对。
func TestPostgreSQLLooseRecordingLinkReview(t *testing.T) {
	for _, confirmed := range []bool{false, true} {
		t.Run(map[bool]string{false: "程序对应换到合适的录音", true: "人工选定保持不变"}[confirmed], func(t *testing.T) {
			f := newLinkReviewFixture(t, 2)
			f.exec(t, `UPDATE tracks SET source_status='missing' WHERE id=$1`, f.tracks[1])
			f.exec(t, `UPDATE releases SET candidate_kind='loose_unknown' WHERE id=$1`, f.id)
			f.refreshLayers(t, f.id)
			f.loadTracks(t)
			recording := func(title string) sources.Recording {
				ms := int64(100000)
				return sources.Recording{ID: uuid.New(), Title: title, LengthMS: &ms, Artists: []sources.Credit{{Name: "乐队", ArtistID: uuid.New()}}}
			}
			old, fits := recording("另一首歌"), recording("曲1")
			f.finder.recordings = map[string]sources.Recording{old.ID: old, fits.ID: fits}
			f.exec(t, `INSERT INTO track_identifiers(track_id,kind,value,ordinal) VALUES($1,'mb_recording',$2,1)`, f.tracks[0], fits.ID)
			confirmedBy, want := "", fits.ID
			if confirmed {
				confirmedBy, want = f.adminID, old.ID
			}
			_, err := f.writer.ApplyLinks(t.Context(), curation.LinkRequest{ReleaseID: f.id, ExternalSource: "musicbrainz", Method: "search", Confidence: "certain", Key: uuid.New(),
				Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成对应"}, ConfirmedBy: confirmedBy,
				Links: []curation.LinkIntent{{ObjectType: "track", ObjectID: f.tracks[0], ExternalID: old.ID}}})
			requirePendingRefreshOK(t, err)
			f.settle(t, "matched", MatchRuleVersion, curation.ReleaseMatchResult{})
			f.changeFiles(t)
			f.rounds(t, 3)
			if got := f.evidence(t).Tracks[0].ExternalID; got != want {
				t.Fatalf("录音对应 %q，期望 %q；经过的状态 %v", got, want, f.seen)
			}
			f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND status='matched' AND NOT needs_work`, f.id)
			f.requireConflictList(t, 0)
		})
	}
}

// 规则升到 122：未匹配、冲突、查询出错的各重新排队一次，已匹配的不动。
func TestPostgreSQLRule122RequeuesUnsettledOnce(t *testing.T) {
	if MatchRuleVersion < 122 {
		t.Fatalf("识别规则版本 %d", MatchRuleVersion)
	}
	for status, requeued := range map[string]bool{"unmatched": true, "conflict": true, "query_error": true, "matched": false} {
		t.Run(status, func(t *testing.T) {
			f := newLinkReviewFixture(t, 6)
			r := f.edition(6, uuid.New())
			f.finder.search = []sources.Release{r}
			if status == "matched" {
				f.link(t, r, "musicbrainz", "")
			}
			state := status
			if status == "query_error" {
				state = "unmatched"
			}
			f.settle(t, state, MatchRuleVersion-1, curation.ReleaseMatchResult{})
			f.exec(t, `UPDATE curation_work_states SET status=$2 WHERE subject='release' AND target_id=$1`, f.id, status)
			f.rounds(t, 3)
			f.requireLinked(t, r)
			if requeued != (f.finder.searches == 1) || !requeued && (f.finder.searches != 0 || len(f.finder.releaseReads) != 0) {
				t.Fatalf("重新排队=%t，搜索 %d 次，读发行 %v", requeued, f.finder.searches, f.finder.releaseReads)
			}
		})
	}
}

// 一首歌解不了码，其余曲目照常靠声纹认出整张；不会因此反复重试。
func TestPostgreSQLUndecodableTrackDoesNotBlockAlbum(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	r := f.edition(6, uuid.New())
	bad := f.tracks[0]
	computed := map[string]int{}
	f.prints = func(_ context.Context, id string) (TrackFingerprint, FingerprintStatus, error) {
		computed[id]++
		if id == bad {
			return TrackFingerprint{}, FingerprintPermanent, nil
		}
		return TrackFingerprint{Value: id, DurationSeconds: 100}, FingerprintOK, nil
	}
	f.lookup = func(id string) ([]sources.FingerprintMatch, error) {
		return []sources.FingerprintMatch{{Score: 1, Recordings: []sources.FingerprintRecording{{ID: r.Media[0].Tracks[slices.Index(f.tracks, id)].RecordingID,
			Releases: []sources.FingerprintRelease{{ID: r.ID, Title: r.Title, TrackCount: 6, MediumCount: 1}}}}}}, nil
	}
	f.newWorker()
	f.rounds(t, 3)
	f.requireLinked(t, r)
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND result->>'method'='acoustid'`, f.id)
	if computed[bad] != 1 || f.finder.searches != 0 {
		t.Fatalf("解不了码的一首应只算一次且不改用名字查询：%v，搜索 %d 次", computed, f.finder.searches)
	}
}

// 读文件一直临时失败时最多拖两次，第三次改按名字查询，不停在查询出错。
func TestPostgreSQLFingerprintFailuresFallBackToName(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	r := f.edition(6, uuid.New())
	f.finder.search = []sources.Release{r}
	f.prints = func(context.Context, string) (TrackFingerprint, FingerprintStatus, error) {
		return TrackFingerprint{}, FingerprintTransient, nil
	}
	f.lookup = func(string) ([]sources.FingerprintMatch, error) {
		t.Error("没有声纹就不应查询 AcoustID")
		return nil, nil
	}
	f.newWorker()
	for f.finder.searches == 0 && len(f.seen) < 6 {
		f.round(t)
		if f.finder.searches == 0 {
			f.now = f.now.Add(24 * time.Hour)
		}
	}
	f.rounds(t, 2)
	f.requireLinked(t, r)
	if slices.Contains(f.seen, "query_error") || f.finder.searches != 1 {
		t.Fatalf("经过的状态 %v，名字查询 %d 次", f.seen, f.finder.searches)
	}
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND result->>'fingerprint'='unavailable'`, f.id)
}

// 标签里写着“没有”的条码、目录号、厂牌：读进来就当作空，查询不带它们；外部的占位厂牌和目录号也不写进专辑。
func TestPostgreSQLPlaceholderIdentifiersAreIgnored(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	r := f.edition(6, uuid.New())
	r.Labels = []sources.Label{{Name: "[no label]", CatalogNumber: "[none]"}}
	f.finder.releases[r.ID] = r
	f.finder.search = []sources.Release{r}
	f.exec(t, `INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at) VALUES('musicbrainz','release',$1,'/synthetic',$2,now())`, r.ID, jsonValue(map[string]any{
		"id": r.ID, "title": r.Title, "packaging": "Jewel Case", "label-info": []any{map[string]any{"catalog-number": "[none]", "label": map[string]string{"name": "[no label]"}}},
	}))
	for i, tc := range []struct{ barcode, number, label string }{
		{"None", "none", "none"}, {"N/A", "[none]", "[none]"}, {"无", "n/a", "n/a"}, {"-", "[no label]", "[no label]"}, {"0000000000000", "None", "No Label"},
	} {
		f.exec(t, `UPDATE releases SET barcode=$2,catalog_number=$3,label=$4 WHERE id=$1`, f.id, tc.barcode, tc.number, tc.label)
		f.refreshLayers(t, f.id)
		e := f.evidence(t)
		if len(e.Barcodes)+len(e.SearchBarcodes()) != 0 || e.CatalogNumber != "" || e.Label != "" {
			t.Errorf("%+v 应当作空值：条码 %q，目录号 %q，厂牌 %q", tc, e.Barcodes, e.CatalogNumber, e.Label)
		}
		if i == 0 {
			f.rounds(t, 2)
			f.requireLinked(t, r)
		}
	}
	for _, q := range f.finder.queries {
		if len(q.Barcodes) != 0 || q.CatalogNumber != "" || q.Label != "" {
			t.Errorf("查询带上了占位写法：%+v", q)
		}
	}
	f.count(t, 1, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND field='packaging'`, f.id)
	f.count(t, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND field IN ('label','catalog_number')`, f.id)
	f.count(t, 0, `SELECT count(*) FROM catalog_automatic_values WHERE release_id=$1 AND field IN ('label','catalog_number')`, f.id)
	// 真实的编号照常读取。
	f.exec(t, `UPDATE releases SET barcode='4006381333931',catalog_number='NONE-001',label='None Records' WHERE id=$1`, f.id)
	f.refreshLayers(t, f.id)
	if e := f.evidence(t); !slices.Equal(e.Barcodes, []string{"4006381333931"}) || e.CatalogNumber != "NONE-001" || e.Label != "None Records" {
		t.Errorf("真实编号不应被当作占位写法：条码 %q，目录号 %q，厂牌 %q", e.Barcodes, e.CatalogNumber, e.Label)
	}
}

// 换版夹具的四种触发方式；补上条码的一种在旧对应登记之后才写条码。
const (
	triggerRequery = "全部重新查询"
	triggerRecheck = "手动复核"
	triggerDue     = "到期复核"
	triggerClues   = "版本线索变化"
)

// mergedEdition 换一张登记着发行组 linked 的专辑（版本存疑的发行对应，或只到发行组），
// 来源里另有一个组内的确切版本 edition，它的现用组是 found。返回后已按 trigger 排好队。
func (f *linkReviewFixture) mergedEdition(t *testing.T, trigger string, releaseLevel bool, linked, found string) (old, edition sources.Release, owner string) {
	t.Helper()
	const barcode = "4006381333931"
	f.next(t, 6)
	old, edition = f.edition(6, linked), f.edition(6, found)
	edition.Barcode = barcode
	f.finder.releases[edition.ID] = edition
	setBarcode := func() {
		f.exec(t, `UPDATE releases SET barcode=$2 WHERE id=$1`, f.id, barcode)
		f.refreshLayers(t, f.id)
	}
	if trigger != triggerClues {
		setBarcode()
	}
	result := curation.ReleaseMatchResult{AcceptedDifferences: []string{"barcode_mismatch"}}
	if releaseLevel {
		owner = f.link(t, old, "musicbrainz", "")
	} else {
		owner = f.linkGroup(t, linked, "musicbrainz", "", false)
		result = curation.ReleaseMatchResult{MultipleEditions: true}
	}
	f.settle(t, "matched", MatchRuleVersion, result)
	f.count(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND operation_id=$2 AND (level='release_group' OR version_uncertain)`, f.id, owner)
	switch trigger {
	case triggerRequery:
		queueRequeryForTest(t, f.pendingRefreshFixture, apicontract.RequeryAll, f.now, 1)
	case triggerRecheck:
		requirePendingRefreshOK(t, f.writer.RecheckUnlisted(t.Context(), f.id))
	case triggerDue:
		f.exec(t, `UPDATE curation_work_states SET next_attempt_at=$2 WHERE subject='release' AND target_id=$1`, f.id, f.now.Add(-time.Minute))
	case triggerClues:
		setBarcode()
		tx, err := f.db.BeginTx(t.Context(), nil)
		requirePendingRefreshOK(t, err)
		defer tx.Rollback()
		requirePendingRefreshOK(t, governance.RequeueCorrectionEvidence(t.Context(), tx, f.id, true))
		requirePendingRefreshOK(t, tx.Commit())
	}
	// 排队时刻取自数据库，程序时钟要走到它之后。
	f.now = f.now.Add(time.Minute)
	return old, edition, owner
}

// linkedReads 是为了判断同组读了几次原对应。
func (f *linkReviewFixture) linkedReads(old sources.Release, linked string) int {
	reads := 0
	for _, id := range slices.Concat(f.finder.releaseReads, f.finder.groupReads) {
		if id == old.ID || id == linked {
			reads++
		}
	}
	return reads
}

// 登记的组被 MusicBrainz 合并后，认到现用组里的确切版本照样换过去；候选真在另一个组时不换。原对应最多多读一次，编号相同时不读。
func TestPostgreSQLEditionReviewFollowsMergedGroup(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	for _, tc := range []struct {
		trigger      string
		releaseLevel bool
	}{
		{triggerRequery, true}, {triggerRequery, false},
		{triggerRecheck, true}, {triggerRecheck, false},
		{triggerDue, false},
		{triggerClues, false},
	} {
		level := map[bool]string{true: "版本存疑", false: "只到发行组"}[tc.releaseLevel]
		for _, group := range []string{"组已合并", "没有合并", "另一个组"} {
			t.Run(tc.trigger+"/"+level+"/"+group, func(t *testing.T) {
				linked, found, wantReads := uuid.New(), uuid.New(), 1
				if group == "没有合并" {
					found, wantReads = linked, 0
				}
				old, edition, owner := f.mergedEdition(t, tc.trigger, tc.releaseLevel, linked, found)
				switch group {
				case "组已合并":
					f.merge(linked, found)
				case "另一个组":
					// 原来的组也合并过，但并入的不是候选所在的组。
					f.merge(linked, uuid.New())
				}
				f.round(t)
				if reads := f.linkedReads(old, linked); reads != wantReads {
					t.Errorf("读了 %d 次原对应，期望 %d：发行 %v，发行组 %v", reads, wantReads, f.finder.releaseReads, f.finder.groupReads)
				}
				if group != "另一个组" {
					f.requireLinked(t, edition)
					f.count(t, 1, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, owner)
					f.count(t, 0, `SELECT count(*) FROM external_links WHERE operation_id=$1`, owner)
					return
				}
				e := f.evidence(t)
				if tc.releaseLevel && e.ExternalID != old.ID || !tc.releaseLevel && (e.ExternalID != "" || e.ReleaseGroupMatchID != linked) {
					t.Fatalf("应保留旧对应，实际发行 %q、发行组 %q", e.ExternalID, e.ReleaseGroupMatchID)
				}
				f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, owner)
				f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND status='matched' AND NOT needs_work`, f.id)
				disagrees := 0
				if tc.trigger == triggerRequery {
					disagrees = 1
				}
				f.count(t, disagrees, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND reason='requery_disagrees'`, f.id)
				f.requireConflictList(t, disagrees)
			})
		}
	}
}

// 没有条码时版本线索变化按名字重新识别，认到现用组里的唯一版本也要换过去。
func TestPostgreSQLVersionCluesByNameFollowMergedGroup(t *testing.T) {
	linked, found := uuid.New(), uuid.New()
	f := newLinkReviewFixture(t, 6)
	old, edition, owner := f.mergedEdition(t, triggerClues, false, linked, found)
	f.exec(t, `UPDATE releases SET barcode=NULL WHERE id=$1`, f.id)
	f.refreshLayers(t, f.id)
	f.merge(linked, found)
	f.finder.search = []sources.Release{edition}
	f.round(t)
	f.requireLinked(t, edition)
	f.count(t, 1, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, owner)
	if reads := f.linkedReads(old, linked); reads != 1 {
		t.Errorf("读了 %d 次原对应，期望一次", reads)
	}
}

// 读现用的组时来源出错：不落结论，旧对应留着，来源恢复后换过去。
func TestPostgreSQLMergedGroupReadFailureRetries(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	for _, tc := range []struct {
		trigger      string
		releaseLevel bool
	}{{triggerRequery, true}, {triggerRequery, false}, {triggerRecheck, true}, {triggerRecheck, false}, {triggerClues, false}} {
		t.Run(fmt.Sprintf("%s/发行对应=%t", tc.trigger, tc.releaseLevel), func(t *testing.T) {
			linked, found := uuid.New(), uuid.New()
			old, edition, owner := f.mergedEdition(t, tc.trigger, tc.releaseLevel, linked, found)
			f.merge(linked, found)
			f.finder.linkedFailure = sources.ErrInvalidResponse
			if status := f.round(t); status != "try_later" {
				t.Fatalf("来源出错应稍后重试，状态 %s", status)
			}
			if e := f.evidence(t); tc.releaseLevel && e.ExternalID != old.ID || !tc.releaseLevel && e.ReleaseGroupMatchID != linked {
				t.Fatalf("没有结果前应保留旧对应，实际发行 %q、发行组 %q", e.ExternalID, e.ReleaseGroupMatchID)
			}
			f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, owner)
			f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND status='matched' AND coalesce(reason,'')='' AND match_operation_id=$2 AND checked_at<$3`,
				f.id, owner, f.now.Add(-time.Hour))
			f.requireConflictList(t, 0)
			f.finder.linkedFailure = nil
			f.now = f.now.Add(time.Hour)
			f.round(t)
			f.requireLinked(t, edition)
		})
	}
}

// 只对应到发行组的专辑，文件重写后先带着原对应识别：程序写的跟着组合并走或换到新的专辑，别人选定的不再查询。
func TestPostgreSQLGroupLinkSurvivesFileChange(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	const (
		same, exact, other, nothing = "只认到同组", "认到组内确切版本", "认到另一个组", "没认到"
		program, hint               = "程序", "模型线索"
	)
	for _, tc := range []struct {
		owner, found string
		merged       bool
	}{
		{program, same, true},
		{program, exact, true},
		{program, same, false},
		{program, other, true},
		{program, other, false},
		{program, nothing, true},
		{hint, nothing, true},
		{hint, other, false},
		{"人工", nothing, true},
		{"管家", nothing, true},
	} {
		t.Run(fmt.Sprintf("%s/%s/合并=%t", tc.owner, tc.found, tc.merged), func(t *testing.T) {
			f.next(t, 6)
			linked := uuid.New()
			current := linked
			first, second := f.edition(6, linked), f.edition(6, linked)
			var operation string
			switch tc.owner {
			case program:
				operation = f.linkGroup(t, linked, "musicbrainz", "", false)
			case hint:
				operation = f.linkGroup(t, linked, "synthetic", "", true)
			case "人工":
				operation = f.linkGroup(t, linked, "musicbrainz", f.adminID, false)
			case "管家":
				operation = f.linkGroup(t, linked, "steward", f.adminID, false)
			}
			f.settle(t, "matched", MatchRuleVersion, curation.ReleaseMatchResult{MultipleEditions: true, FoundViaHint: tc.owner == hint})
			if tc.merged {
				current = uuid.New()
				f.merge(linked, current)
				first, second = f.finder.releases[first.ID], f.finder.releases[second.ID]
			}
			switch tc.found {
			case same:
				f.finder.search = []sources.Release{first, second}
			case exact:
				f.finder.search = []sources.Release{first}
			case other:
				first = f.edition(6, uuid.New())
				f.finder.search = []sources.Release{first}
			}
			statuses := f.watchStatuses(t)
			f.changeFiles(t)
			f.rounds(t, 3)
			if tc.owner != program {
				f.requireGroupLinked(t, linked)
				if f.finder.searches != 0 || len(f.finder.releaseReads)+len(f.finder.groupReads) != 0 {
					t.Fatalf("选定的对应不应查询来源：搜索 %d 次，读发行 %v，读发行组 %v", f.finder.searches, f.finder.releaseReads, f.finder.groupReads)
				}
				f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND found_via_hint=$2 AND match_operation_id=$3`, f.id, tc.owner == hint, operation)
				f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, operation)
			} else if tc.found == nothing {
				if got := f.evidence(t).ReleaseGroupMatchID; got != linked {
					t.Fatalf("什么都没认到时应保留对应，实际 %q", got)
				}
				f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND status='unmatched' AND NOT needs_work`, f.id)
				f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, operation)
				f.requireConflictList(t, 0)
				return
			} else if tc.found == same {
				f.requireGroupLinked(t, current)
			} else {
				f.requireLinked(t, first)
			}
			if seen := statuses(); slices.Contains(seen, "unmatched") || slices.Contains(seen, "conflict") {
				t.Fatalf("途中不应变成未匹配或冲突：%v", seen)
			}
		})
	}
}

// 旧版本把组已合并的专辑停在未匹配；规则升级重新排队后自己恢复。
func TestPostgreSQLUpgradeRestoresRevokedGroupLink(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	for _, viaHint := range []bool{false, true} {
		for _, exact := range []bool{false, true} {
			t.Run(fmt.Sprintf("模型线索=%t/认到确切版本=%t", viaHint, exact), func(t *testing.T) {
				f.next(t, 6)
				linked, current := uuid.New(), uuid.New()
				first, second := f.edition(6, current), f.edition(6, current)
				f.merge(linked, current)
				f.finder.search = []sources.Release{first, second}
				if exact {
					f.finder.search = f.finder.search[:1]
				}
				provider := "musicbrainz"
				if viaHint {
					provider = "synthetic"
				}
				f.linkGroup(t, linked, provider, "", viaHint)
				// 停在未匹配时，来源结论里“靠线索找到”的标记已被覆盖。
				f.settle(t, "unmatched", MatchRuleVersion-1, curation.ReleaseMatchResult{Reason: "candidates_revoked", Conflicts: []string{"existing_link"},
					Candidates: jsonValue([]Candidate{releaseCandidate("search", first)})})
				f.rounds(t, 2)
				if exact {
					f.requireLinked(t, first)
				} else {
					f.requireGroupLinked(t, current)
				}
			})
		}
	}
}

// 放开原对应再认一次时来源出错：下次从第二次识别接着做，结论与一次走完相同，之后不再查询。
func TestPostgreSQLGroupLinkSecondPassResumes(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	for _, found := range []string{"只认到同组", "认到组内确切版本", "两个组分不出"} {
		t.Run(found, func(t *testing.T) {
			run := func(failAt int) (string, []curation.ReleaseSearch) {
				f.next(t, 6)
				linked, current := uuid.New(), uuid.New()
				first, second := f.edition(6, current), f.edition(6, current)
				if found == "两个组分不出" {
					second = f.edition(6, uuid.New())
				}
				f.linkGroup(t, linked, "musicbrainz", "", false)
				f.settle(t, "matched", MatchRuleVersion, curation.ReleaseMatchResult{MultipleEditions: true})
				f.merge(linked, current)
				f.finder.search = []sources.Release{first, second}
				if found == "认到组内确切版本" {
					f.finder.search = f.finder.search[:1]
				}
				f.finder.failAt = failAt
				f.changeFiles(t)
				if status := f.round(t); failAt > 0 {
					if status != "try_later" {
						t.Fatalf("来源出错应稍后重试，状态 %s", status)
					}
					f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1 AND result->'retry' ? 'linked'`, f.id)
				}
				f.now = f.now.Add(time.Hour)
				f.rounds(t, 3)
				var raw string
				requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT jsonb_build_object('status',s.status,'needs_work',s.needs_work,'method',s.result->'method','level',s.result->'level','retry',s.result->'retry',
					'result',m.status,'reason',m.reason,'conflicts',m.conflicts,'multiple',m.multiple_editions,
					'candidates',(SELECT jsonb_agg(jsonb_build_array(c->'external_id',c->'conflicts') ORDER BY n) FROM jsonb_array_elements(m.candidates) WITH ORDINALITY x(c,n)),
					'links',(SELECT jsonb_agg(jsonb_build_array(object_type,external_id) ORDER BY object_type) FROM external_links WHERE object_id=s.target_id))::text
					FROM curation_work_states s JOIN curation_release_match_results m ON m.release_id=s.target_id AND m.source='musicbrainz'
					WHERE s.subject='release' AND s.target_id=$1`, f.id).Scan(&raw))
				// 编号每次新建，换成固定的名字再比。
				return strings.NewReplacer(linked, "登记的组", current, "现用的组", first.ID, "版本一", second.ID, "版本二").Replace(raw), f.finder.queries
			}
			want, queries := run(0)
			key := func(q curation.ReleaseSearch) string { return string(jsonValue(q)) }
			second := 1 + slices.IndexFunc(queries[1:], func(q curation.ReleaseSearch) bool { return key(q) == key(queries[0]) })
			if second < 1 {
				t.Fatalf("没有放开原对应再认一次，用例没有测到：%+v", queries)
			}
			got, resumed := run(second + 1)
			if got != want {
				t.Fatalf("中途出错后的结论不同：\n一次走完 %s\n接着做   %s", want, got)
			}
			if len(resumed) != len(queries)+1 {
				t.Fatalf("应只多出失败的那一次查询：一次走完 %d 次，接着做 %d 次", len(queries), len(resumed))
			}
		})
	}
}

// 规则升级时复核靠模型线索建立的组级对应：组里还有合适的版本就原样保留，没有才撤回重新识别，与组有没有合并无关。
func TestPostgreSQLModelRecheckFollowsMergedGroup(t *testing.T) {
	f := newLinkReviewFixture(t, 6)
	for _, merged := range []bool{true, false} {
		for _, fits := range []bool{true, false} {
			t.Run(fmt.Sprintf("合并=%t/还有合适的版本=%t", merged, fits), func(t *testing.T) {
				f.next(t, 6)
				linked := uuid.New()
				r := f.edition(6, linked)
				if !fits {
					length := int64(300000)
					for i := range r.Media[0].Tracks {
						r.Media[0].Tracks[i].LengthMS = &length
					}
				}
				owner := f.linkGroup(t, linked, "synthetic", "", true)
				f.settle(t, "matched", MatchRuleVersion-1, curation.ReleaseMatchResult{FoundViaHint: true})
				f.exec(t, `UPDATE curation_work_states SET result=result||'{"method":"model","level":"release_group"}' WHERE subject='release' AND target_id=$1`, f.id)
				if merged {
					f.merge(linked, uuid.New())
				}
				before := testQueueWorkState(t, f.worker, "release", f.id)
				f.rounds(t, 2)
				after := testQueueWorkState(t, f.worker, "release", f.id)
				if len(f.finder.groupReads) != 1 || f.finder.groupReads[0] != linked {
					t.Fatalf("应按登记的编号复核一次，实际读发行组 %v", f.finder.groupReads)
				}
				if fits {
					f.requireGroupLinked(t, linked)
					f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND found_via_hint AND match_operation_id=$2`, f.id, owner)
					f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, owner)
					if after.Generation != before.Generation || matchMethod(after) != "model" || f.finder.searches != 0 {
						t.Fatalf("复核通过不应重新排队：代次 %d → %d，方法 %q，搜索 %d 次", before.Generation, after.Generation, matchMethod(after), f.finder.searches)
					}
					return
				}
				if got := f.evidence(t); got.ReleaseGroupMatchID != "" || got.ExternalID != "" {
					t.Fatalf("应撤回对应，实际发行 %q、发行组 %q", got.ExternalID, got.ReleaseGroupMatchID)
				}
				f.count(t, 1, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, owner)
				if after.Generation <= before.Generation || after.Status != "unmatched" || f.finder.searches == 0 {
					t.Fatalf("撤回后应重新识别：代次 %d → %d，状态 %s，搜索 %d 次", before.Generation, after.Generation, after.Status, f.finder.searches)
				}
			})
		}
	}
}
