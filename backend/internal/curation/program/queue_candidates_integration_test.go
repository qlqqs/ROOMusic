package program

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

// 随机排序键下 Go 的比较函数与领取查询的 ORDER BY 次序一致，含空值、并列和各档。
func TestPostgreSQLQueueCandidateOrderMatchesSQL(t *testing.T) {
	f := newPendingRefreshFixture(t)
	random := rand.New(rand.NewPCG(1, 2))
	base := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	type row struct {
		ID       string     `json:"target_id"`
		Rank     int        `json:"rank"`
		Gap      []int32    `json:"queue_gap"`
		Unlinked *bool      `json:"queue_artist_unlinked"`
		Added    *time.Time `json:"queue_added_at"`
	}
	for round := range 5 {
		var rows []row
		var items []queueCandidate
		for range 600 {
			r := row{ID: uuid.New(), Rank: random.IntN(6)}
			if random.IntN(5) > 0 {
				r.Gap = make([]int32, 3+random.IntN(2))
				for i := range r.Gap {
					r.Gap[i] = int32(random.IntN(3))
				}
			}
			if random.IntN(4) > 0 {
				unlinked := random.IntN(2) == 0
				r.Unlinked = &unlinked
			}
			if random.IntN(5) > 0 {
				added := base.Add(time.Duration(random.IntN(4)) * time.Microsecond)
				r.Added = &added
			}
			rows = append(rows, r)
			items = append(items, queueCandidate{id: r.ID, rank: r.Rank, gap: r.Gap, unlinked: r.Unlinked, added: r.Added})
		}
		want, err := queueIDs(f.db.QueryContext(t.Context(), `SELECT target_id FROM jsonb_to_recordset($1::jsonb)
 AS c(target_id uuid,rank integer,queue_gap integer[],queue_artist_unlinked boolean,queue_added_at timestamptz)`+candidateOrderSQL, jsonValue(rows)))
		requirePendingRefreshOK(t, err)
		slices.SortFunc(items, compareCandidates)
		for i := range items {
			if items[i].id != want[i] {
				t.Fatalf("第 %d 轮第 %d 项不同：Go 为 %+v，SQL 为 %s", round+1, i+1, items[i], want[i])
			}
		}
	}
}

// candidateFixture 是一批排序键随机的发行、曲目和艺人工作项，数量超过一页。
type candidateFixture struct {
	pendingRefreshFixture
	w        *Worker
	now      time.Time
	random   *rand.Rand
	releases []string
	subjects []string
}

func newCandidateFixture(t *testing.T, releases int) *candidateFixture {
	t.Helper()
	f := &candidateFixture{pendingRefreshFixture: enabledRefreshFixture(t), now: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		random: rand.New(rand.NewPCG(3, 4)), subjects: []string{"release", "fingerprint", "lyrics", "artwork", "artist_media"}}
	for range releases {
		f.releases = append(f.releases, uuid.New())
	}
	f.exec(t, `INSERT INTO release_groups(id) SELECT unnest($1::uuid[])`, f.releases)
	f.exec(t, `INSERT INTO releases(id,group_id,title,artist,album_artist,source_root_id,relative_directory,candidate_anchor,candidate_kind,curation_confirmed)
 SELECT id,id,'合成专辑'||n,'合成艺人'||n%120,'合成艺人'||n%120,$2,id::text,id::text,'ordinary_directory',true FROM unnest($1::uuid[]) WITH ORDINALITY r(id,n)`, f.releases, f.rootID)
	f.exec(t, `INSERT INTO media(id,release_id,position,title) SELECT id,id,1,'合成碟' FROM releases`)
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity)
 SELECT gen_random_uuid(),r.id,n,'曲'||n,r.artist,1,$1,r.id::text||'/'||n||'.flac','present',now(),'physical',r.id::text||n FROM releases r CROSS JOIN generate_series(1,2) n`, f.rootID)
	tx, err := f.db.BeginTx(t.Context(), nil)
	requirePendingRefreshOK(t, err)
	defer tx.Rollback()
	requirePendingRefreshOK(t, governance.RefreshFieldLayers(t.Context(), tx, f.releases))
	for _, id := range f.releases {
		requirePendingRefreshOK(t, catalog.RefreshMatchCredits(t.Context(), tx, id))
	}
	requirePendingRefreshOK(t, tx.Commit())
	f.exec(t, `UPDATE curation_settings SET queue_baseline_at=$1 WHERE id=1`, f.now)
	f.exec(t, `INSERT INTO curation_work_states(subject,target_id,queue_release_id,rule_version,input_digest,status,queue_identity)
 SELECT 'release',id,id,1,'合成依据','pending','合成身份' FROM releases
 UNION ALL SELECT 'artwork',id,id,1,'合成依据','pending',NULL FROM releases
 UNION ALL SELECT kind,t.id,m.release_id,1,'合成身份','pending',NULL FROM tracks t JOIN media m ON m.id=t.medium_id CROSS JOIN (VALUES ('lyrics'),('fingerprint')) s(kind)
 UNION ALL SELECT DISTINCT ON (c.artist_id) 'artist_media',c.artist_id,c.release_id,1,'合成依据','pending',NULL FROM artist_effective_credits c
 WHERE c.release_id IS NOT NULL AND c.role='album_artist'`)
	f.w = NewWorker(f.db, f.writer, curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration()}), notScanning, nil,
		Options{Now: func() time.Time { return f.now }})
	f.shuffle(t, f.releases)
	f.exec(t, `ANALYZE curation_work_states, releases, media, tracks, artist_effective_credits`)
	return f
}

func (f *candidateFixture) pick(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = f.releases[f.random.IntN(len(f.releases))]
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// shuffle 随机改写这些发行的排序键、可见性和各科目工作项的状态，并返回资料项换了所属发行的艺人。
func (f *candidateFixture) shuffle(t *testing.T, ids []string) []string {
	t.Helper()
	f.exec(t, fmt.Sprintf(`SELECT setseed(%f)`, f.random.Float64()))
	f.exec(t, `UPDATE releases SET curation_confirmed=random()<0.9 WHERE id=ANY($1::uuid[])`, ids)
	f.exec(t, `UPDATE tracks t SET source_status=CASE WHEN random()<0.9 THEN 'present' ELSE 'missing' END FROM media m
 WHERE m.id=t.medium_id AND m.release_id=ANY($1::uuid[])`, ids)
	// 发行的到期未匹配项领取时要重新投影，这里不造，以免真实投影盖掉随机键。
	f.exec(t, `UPDATE curation_work_states SET queue_class=(ARRAY['local_complete','has_gaps','insufficient'])[1+floor(random()*3)::int],
 queue_has_id=random()<0.2,queue_gap=CASE WHEN random()<0.9 THEN ARRAY[floor(random()*2)::int,floor(random()*3)::int,1,1] END,
 queue_artist_unlinked=random()<0.5,queue_added_at=CASE WHEN random()<0.95 THEN $2::timestamptz+(floor(random()*40)::int-36)*interval '1 minute' END,
 generation=floor(random()*2)::int WHERE subject='release' AND target_id=ANY($1::uuid[])`, ids, f.now)
	f.exec(t, `WITH dice AS MATERIALIZED (SELECT subject,target_id,random() a,random() b,random() c FROM curation_work_states WHERE queue_release_id=ANY($1::uuid[]))
 UPDATE curation_work_states s SET status=CASE WHEN a<0.7 THEN 'pending' ELSE 'try_later' END,needs_work=a<0.7,
 attempts=floor(b*2)::int,manual_requested_at=CASE WHEN c<0.02 THEN $2::timestamptz END,redo_requested_at=CASE WHEN c<0.01 THEN $2::timestamptz END,
 next_attempt_at=CASE WHEN a>=0.7 THEN $2::timestamptz+(b-0.6)*interval '1 hour' END,
 result=CASE WHEN a>0.9 THEN '{"retry":{"kind":"source","source":"musicbrainz"}}'::jsonb ELSE '{}' END,
 generation=CASE WHEN s.subject='fingerprint' THEN floor(b*2)::int ELSE s.generation END
 FROM dice WHERE dice.subject=s.subject AND dice.target_id=s.target_id`, ids, f.now)
	artists, err := queueIDs(f.db.QueryContext(t.Context(), `UPDATE curation_work_states s SET queue_release_id=c.release_id
 FROM (SELECT DISTINCT ON (artist_id) artist_id,release_id FROM artist_effective_credits WHERE role='album_artist' AND release_id=ANY($1::uuid[])
 ORDER BY artist_id,random()) c WHERE s.subject='artist_media' AND s.target_id=c.artist_id AND random()<0.5 RETURNING s.target_id`, ids))
	requirePendingRefreshOK(t, err)
	return artists
}

// fresh 照改前的做法整科目重查一页。
func (f *candidateFixture) fresh(t *testing.T, subject string) []string {
	t.Helper()
	items, err := f.w.queryCandidates(t.Context(), subject, nil)
	requirePendingRefreshOK(t, err)
	return candidateIDs(items)
}

func candidateIDs(items []queueCandidate) []string {
	ids := make([]string, len(items))
	for i, c := range items {
		ids[i] = c.id
	}
	return ids
}

// requireMerged 并入登记的变化，结果应是整科目重查的前段。返回并入后还剩几项。
func (f *candidateFixture) requireMerged(t *testing.T, step int, subject string) int {
	t.Helper()
	q := f.w.candidates[subject]
	if q == nil {
		return 0
	}
	if q.merge {
		requirePendingRefreshOK(t, f.w.mergeCandidates(t.Context(), subject, q))
	}
	got, want := candidateIDs(q.items), f.fresh(t, subject)
	if len(got) > len(want) || !slices.Equal(got, want[:len(got)]) {
		for i, id := range got {
			if i >= len(want) || id != want[i] {
				t.Fatalf("第 %d 步 %s 第 %d 项（共 %d 项）与整科目重查不同：%s", step, subject, i+1, len(got), id)
			}
		}
	}
	return len(got)
}

// finish 把领取的项记成已处理，并像 drainQueues 那样登记它的发行。声纹完成会让等它的发行变得可领取。
func (f *candidateFixture) finish(t *testing.T, item queueItem) {
	t.Helper()
	f.exec(t, `UPDATE curation_work_states SET needs_work=false,status='done',manual_requested_at=NULL,redo_requested_at=NULL,next_attempt_at=NULL,result='{}'
 WHERE subject=$1 AND target_id=$2`, item.Subject, item.TargetID)
	f.w.touchCandidates(item.ReleaseID, item.TargetID)
}

// 多个科目随机变化、领取交替进行，并入后的候选与领取到的每一项都和每次清空重查相同。
func TestPostgreSQLQueueMergedCandidatesMatchRequery(t *testing.T) {
	f := newCandidateFixture(t, 240)
	ctx := t.Context()
	merged, claimed, entered := map[string]int{}, map[string]int{}, map[string]int{}
	for step := range 30 {
		if step == 20 {
			// 来源断开后等它的行不再到期，涉及整个科目。
			f.w.policy.RestorePause(sources.QueuePause{Source: "musicbrainz", Reason: "source_unavailable", RetryAt: f.now.Add(time.Hour)})
			f.w.requeueCandidates()
		}
		if step%2 == 1 {
			ids := f.pick(1 + f.random.IntN(12))
			before := map[string][]string{}
			for subject, q := range f.w.candidates {
				if q != nil {
					before[subject] = candidateIDs(q.items)
				}
			}
			artists := f.shuffle(t, ids)
			f.w.touchCandidates(ids...)
			f.w.touchCandidates(artists...)
			f.w.requeueCandidates()
			for _, subject := range f.subjects {
				if f.requireMerged(t, step, subject) > 0 {
					merged[subject]++
					for _, c := range f.w.candidates[subject].items {
						if !slices.Contains(before[subject], c.id) {
							entered[subject]++
						}
					}
				}
			}
		}
		for _, subject := range f.subjects {
			for range 1 + f.random.IntN(5) {
				want := f.fresh(t, subject)
				item, found, err := f.w.nextQueueItem(ctx, subject)
				requirePendingRefreshOK(t, err)
				if found != (len(want) > 0) || found && item.TargetID != want[0] {
					t.Fatalf("第 %d 步 %s 领取 %s（找到=%t），清空重查应领取 %v", step, subject, item.TargetID, found, want[:min(1, len(want))])
				}
				if !found {
					break
				}
				claimed[subject]++
				f.finish(t, item)
				f.w.requeueCandidates()
			}
		}
	}
	t.Logf("并入 %v 次，新并入 %v 项，领取 %v 项", merged, entered, claimed)
	for _, subject := range f.subjects {
		if merged[subject] < 5 || entered[subject] < 5 || claimed[subject] < 50 {
			t.Errorf("%s 覆盖不足：并入 %d 次、新并入 %d 项、领取 %d 项", subject, merged[subject], entered[subject], claimed[subject])
		}
	}
}

// 手动请求排在缓存之外也马上插队，之后的次序与清空重查相同。
func TestPostgreSQLQueueManualRequestJumpsCachedPage(t *testing.T) {
	f := newCandidateFixture(t, 160)
	ctx := t.Context()
	f.exec(t, `UPDATE tracks SET source_status='present'`)
	f.exec(t, `UPDATE releases SET curation_confirmed=true`)
	f.exec(t, `UPDATE curation_work_states SET status='pending',needs_work=true,manual_requested_at=NULL,redo_requested_at=NULL,next_attempt_at=NULL,result='{}',
 generation=CASE WHEN subject='fingerprint' THEN 7 ELSE 1 END,queue_added_at=CASE WHEN subject='release' THEN $1::timestamptz END`, f.now.Add(-time.Hour))
	requirePendingRefreshOK(t, f.w.refreshPendingArtists(ctx))
	marker, err := f.w.projectionMarker(ctx, f.now)
	requirePendingRefreshOK(t, err)
	f.w.marker, f.w.lastFullProjection = &marker, f.now

	// 两张要手动重查的：一张可以直接识别，一张先要算声纹。它们都已处理完，不在候选里。
	direct, printed := f.releases[10], f.releases[20]
	f.exec(t, `UPDATE curation_work_states SET status='unmatched',needs_work=false,attempts=1,queue_added_at=$2 WHERE subject='release' AND target_id=ANY($1::uuid[])`,
		[]string{direct, printed}, f.now.Add(-48*time.Hour))
	f.exec(t, `UPDATE curation_work_states SET generation=1,needs_work=queue_release_id=$1 WHERE subject='fingerprint' AND queue_release_id=ANY($2::uuid[])`, printed, []string{direct, printed})
	f.exec(t, `UPDATE curation_work_states SET generation=1 WHERE subject='fingerprint' AND queue_release_id=ANY($1::uuid[])`, f.releases[30:150])
	f.exec(t, `UPDATE curation_work_states SET queue_class='has_gaps',queue_gap='{1,0,0,0}' WHERE subject='release' AND target_id=ANY($1::uuid[])`, f.releases[30:150])

	for _, subject := range []string{"release", "fingerprint"} {
		f.finish(t, requireQueueItem(t, f.w, subject))
		if n := len(f.w.candidates[subject].items); n < 5 {
			t.Fatalf("%s 应有缓存的候选，实际 %d 项", subject, n)
		}
	}
	for _, id := range []string{direct, printed} {
		requirePendingRefreshOK(t, f.writer.RecheckUnlisted(ctx, id))
	}
	requirePendingRefreshOK(t, f.w.refreshChanged(ctx))
	if f.w.lastFullProjection != f.now || f.w.projected != (time.Time{}) {
		t.Fatal("手动请求不应触发投影")
	}
	tracks, err := queueIDs(f.db.QueryContext(ctx, `SELECT target_id FROM curation_work_states WHERE subject='fingerprint' AND queue_release_id=$1`, printed))
	requirePendingRefreshOK(t, err)
	for _, tc := range []struct {
		subject string
		first   []string
	}{{"release", []string{direct}}, {"fingerprint", tracks}} {
		want := f.fresh(t, tc.subject)
		if !slices.Contains(tc.first, want[0]) {
			t.Fatalf("%s 清空重查的首项应是手动请求，实际 %s", tc.subject, want[0])
		}
		for i := range 20 {
			if item := requireQueueItem(t, f.w, tc.subject); item.TargetID != want[i] || i < len(tc.first) && item.Rank != 0 {
				t.Fatalf("%s 第 %d 项领取 %+v，清空重查为 %s", tc.subject, i+1, item, want[i])
			}
		}
	}
}

// 长时间没领取的科目积压过多时丢掉缓存，之后重查的结果仍正确。
func TestPostgreSQLQueueOverflowRequeries(t *testing.T) {
	f := newCandidateFixture(t, 150)
	requireQueueItem(t, f.w, "lyrics")
	artists := f.shuffle(t, f.releases)
	f.w.touchCandidates(artists...)
	f.w.touchCandidates(f.releases...)
	for range maxTouched {
		f.w.touchCandidates(uuid.New())
	}
	if _, ok := f.w.candidates["lyrics"]; ok {
		t.Fatal("积压超过上限时应丢掉缓存")
	}
	f.w.requeueCandidates()
	want := f.fresh(t, "lyrics")
	for i := range 10 {
		if item := requireQueueItem(t, f.w, "lyrics"); item.TargetID != want[i] {
			t.Fatalf("重查后第 %d 项为 %s，期望 %s", i+1, item.TargetID, want[i])
		}
	}
}

type coverLookup func(context.Context, sources.CoverTarget) error

func (f coverLookup) Covers(ctx context.Context, target sources.CoverTarget) ([]sources.CoverImage, error) {
	return nil, f(ctx, target)
}

func (coverLookup) FrontCover(context.Context, sources.CoverTarget) (sources.CoverFile, error) {
	return sources.CoverFile{}, sources.ErrNotFound
}

// 识别完成会让这张专辑的封面变得可取。它要随下一次并入排进已缓存的封面候选，与改前清空重查时的次序相同。
func TestPostgreSQLQueueProcessedReleaseJoinsCachedPages(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	f := enabledRefreshFixture(t)
	const title, artist = "刚识别的专辑", "合成乐队"
	linked := make([]string, 3)
	names := map[string]string{}
	for i := range linked {
		linked[i], _ = f.release(t, fmt.Sprintf("已有对应%d", i), "其他艺人")
		edition := uuid.New()
		names[edition] = fmt.Sprintf("已有对应%d", i)
		f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence) VALUES(gen_random_uuid(),'musicbrainz','release',$1,$2,'tag_id','certain')`, linked[i], edition)
	}
	bystander, _ := f.release(t, "用户改的专辑", "另一位艺人")
	f.exec(t, `UPDATE curation_settings SET queue_baseline_at=now() WHERE id=1`)
	recognized, _ := f.release(t, title, artist) // 晚于基线，封面排在已有的几张之前
	f.exec(t, `UPDATE tracks SET duration_seconds=100`)
	f.exec(t, `UPDATE releases SET curation_confirmed=true`)
	for _, id := range append(slices.Clone(linked), bystander, recognized) {
		f.refreshLayers(t, id)
	}

	_, edition := b3Album(2)
	edition.ID, edition.Title, edition.Complete, edition.Barcode, edition.Labels = uuid.New(), title, true, "", nil
	edition.Artists = []sources.Credit{{Name: artist, ArtistID: uuid.New()}}
	edition.Group = sources.Group{ID: uuid.New(), Title: title, PrimaryType: "Album", FirstReleaseDate: "2001-02-03"}
	edition.Media[0].TrackCount = 2
	for i := range edition.Media[0].Tracks {
		track := &edition.Media[0].Tracks[i]
		track.ID, track.RecordingID, track.Title = uuid.New(), uuid.New(), fmt.Sprintf("曲%d", i+1)
	}
	names[edition.ID], names[edition.Group.ID] = title, title
	finder := &albumTypeSourceFixture{groups: map[string]sources.Group{edition.Group.ID: edition.Group}, editionQueryFixture: &editionQueryFixture{
		b3MatchFinder: b3MatchFinder{releases: map[string]sources.Release{edition.ID: edition}},
		byName: func(q curation.ReleaseSearch) curation.ReleasePage {
			if q.Title == title {
				return editionPage(edition)
			}
			return editionPage()
		}}}

	var mu sync.Mutex
	var order []string
	covers := coverLookup(func(ctx context.Context, target sources.CoverTarget) error {
		mu.Lock()
		name := names[target.ID]
		first := len(order) == 0
		if len(order) == 0 || order[len(order)-1] != name {
			order = append(order, name)
		}
		mu.Unlock()
		if !first {
			return sources.ErrNotFound
		}
		// 第一张封面取到一半时，识别完成并登记了封面，随后用户改了另一张专辑，触发一次并入。
		for queued := false; !queued; {
			if err := f.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_work_states WHERE subject='artwork' AND target_id=$1 AND needs_work)`, recognized).Scan(&queued); err != nil {
				return err
			}
			time.Sleep(10 * time.Millisecond)
		}
		state, err := governance.NewStore(f.db).LoadCorrectionState(ctx, bystander)
		if err != nil {
			return err
		}
		request := governance.CorrectionRequest{ReleaseID: bystander, ExpectedRevision: state.Revision,
			Changes: map[string]governance.CorrectionChange{"edition": {Mode: catalog.CorrectionSet, Text: "用户填写的版本"}}}
		if _, err := operations.Run(ctx, f.db, operations.Spec{ActorID: f.adminID, Type: operations.TypeReleaseCorrection, Key: uuid.New(), Fingerprint: request.Fingerprint()},
			governance.CorrectionExecutor(request)); err != nil {
			return err
		}
		return sources.ErrNotFound
	})
	gate := curation.NewSources(f.db,
		curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: finder, Recordings: finder},
		curation.SourceRegistration{Declaration: sources.Declaration{ID: "coverartarchive", DefaultEnabled: true, Capabilities: []sources.Capability{sources.CoverArt}}, Covers: covers})
	w := NewWorker(f.db, f.writer, gate, notScanning, nil, Options{})
	requirePendingRefreshOK(t, w.refreshChanged(ctx))
	f.exec(t, `UPDATE curation_work_states SET needs_work=false,status='matched' WHERE subject='release' AND target_id=ANY($1::uuid[])`, append(slices.Clone(linked), bystander))
	requirePendingRefreshOK(t, w.drainQueues(ctx, []string{"release", "artwork"}))
	if want := []string{"已有对应2", title, "已有对应1", "已有对应0"}; !slices.Equal(order, want) {
		t.Errorf("取封面的次序 %s，期望 %s", jsonString(order), jsonString(want))
	}
}

func jsonString(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}
