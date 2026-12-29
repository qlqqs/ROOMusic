package program

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/lrclib"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

type incrementalResolution struct{}

func (incrementalResolution) RefreshArtistResolution(ctx context.Context, tx *sql.Tx, mapping map[string]string) error {
	return personal.RefreshArtistResolution(ctx, tx, mapping)
}

// incrementalFixture 让全部科目都有工作项，并记下每次投影执行的语句和日志。
type incrementalFixture struct {
	pendingRefreshFixture
	w     *Worker
	calls []*scaleSQL
	logs  bytes.Buffer
	kinds map[string]operations.Kind
	gov   *governance.ArtistGovernance
}

func newIncrementalFixture(t *testing.T) *incrementalFixture {
	t.Helper()
	f := &incrementalFixture{pendingRefreshFixture: enabledRefreshFixture(t), gov: governance.NewArtistGovernance(incrementalResolution{})}
	f.exec(t, `UPDATE catalog_projection_state SET status='ready',manifest_sealed=true,published_generation=target_generation WHERE capability='artists'`)
	f.exec(t, `INSERT INTO source_plugins(id,manifest,capabilities,sha256,wasm_hash,manifest_hash)
 VALUES('synthetic','{"name":"synthetic"}','["album_search","artist_bio"]','synthetic','synthetic','synthetic')`)
	gate := curation.NewSources(f.db,
		curation.SourceRegistration{Declaration: musicbrainz.Declaration()},
		curation.SourceRegistration{Declaration: lrclib.Declaration()},
		curation.SourceRegistration{Declaration: sources.Declaration{ID: "coverartarchive", DefaultEnabled: true, Capabilities: []sources.Capability{sources.CoverArt}}},
		curation.SourceRegistration{Declaration: sources.Declaration{ID: "acoustid", DefaultEnabled: true, Capabilities: []sources.Capability{sources.FingerprintLookup}},
			Fingerprints: b3FingerprintFinder(func(string) ([]sources.FingerprintMatch, error) { return nil, nil })},
	)
	gate.ReplacePlugins([]curation.SourceRegistration{{Declaration: sources.Declaration{ID: "plugin:synthetic", DefaultEnabled: true,
		Capabilities: []sources.Capability{sources.AlbumSearch, sources.ArtistBioLookup}}}})
	now := time.Now().UTC().Truncate(time.Microsecond)
	f.w = NewWorker(traceQueueDatabase(t, f.db), f.writer, gate, notScanning, slog.New(slog.NewTextHandler(&f.logs, nil)), Options{
		Now: func() time.Time { return now }, Fingerprints: b3Prints(func(string) FingerprintStatus { return FingerprintOK }),
	})
	f.kinds = map[string]operations.Kind{}
	for _, kind := range append(governance.ArtistOperations(f.gov, f.writer),
		curation.CorrectionOperations{Writer: f.writer}, curation.LocalGroupingOperations{Writer: f.writer}, curation.ArtistLinkOperations(f.writer),
		curation.WithFieldArtistLinks(governance.TrackAutoCorrectionOperations(f.writer)),
		curation.ExternalLinkOperations(f.writer), governance.GroupChangeOperations(f.writer), governance.GroupDefaultOperations(),
		governance.IssueReviewOperations(), curation.MatchDismissalOperations{}, f.writer.ReleaseCorrectionOperations(),
		curation.WithFieldArtistLinks(governance.AutoCorrectionOperations(f.writer)),
		governance.ReleaseMergeOperations(operations.TypeReleaseMerge, f.writer)) {
		f.kinds[kind.Type()] = kind
	}
	return f
}

// album 建一张带时长的发行，歌词和声纹才会排队，并像扫描那样登记署名艺人。
func (f *incrementalFixture) album(t *testing.T, title, artist string) (string, string) {
	t.Helper()
	id, track := f.release(t, title, artist)
	f.exec(t, `UPDATE tracks SET duration_seconds=180 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, id)
	f.recredit(t, id)
	return id, track
}

func (f *incrementalFixture) recredit(t *testing.T, id string) {
	t.Helper()
	f.refreshLayers(t, id)
	tx, err := f.db.BeginTx(t.Context(), nil)
	requirePendingRefreshOK(t, err)
	defer tx.Rollback()
	requirePendingRefreshOK(t, catalog.RefreshMatchCredits(t.Context(), tx, id))
	requirePendingRefreshOK(t, tx.Commit())
}

func (f *incrementalFixture) run(t *testing.T, kind, fingerprint string, origin *operations.Origin, execute operations.Executor) operations.Result {
	t.Helper()
	result, err := operations.Run(t.Context(), f.db, operations.Spec{ActorID: f.adminID, Type: kind, Key: uuid.New(), Fingerprint: fingerprint, Origin: origin}, execute)
	requirePendingRefreshOK(t, err)
	return result
}

func (f *incrementalFixture) revert(t *testing.T, kind, id string) {
	t.Helper()
	f.run(t, operations.TypeRevert, id, nil, operations.RevertExecutor(f.kinds[kind], id))
}

func (f *incrementalFixture) correct(t *testing.T, release, field, value string) operations.Result {
	t.Helper()
	state, err := governance.NewStore(f.db).LoadCorrectionState(t.Context(), release)
	requirePendingRefreshOK(t, err)
	request := governance.CorrectionRequest{ReleaseID: release, ExpectedRevision: state.Revision,
		Changes: map[string]governance.CorrectionChange{field: {Mode: catalog.CorrectionSet, Text: value}}}
	return f.run(t, operations.TypeReleaseCorrection, request.Fingerprint(), nil, governance.CorrectionExecutor(request))
}

func (f *incrementalFixture) scan(t *testing.T, query string, args ...any) string {
	t.Helper()
	var value string
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), query, args...).Scan(&value))
	return value
}

func (f *incrementalFixture) artist(t *testing.T, name string) string {
	t.Helper()
	return f.scan(t, `SELECT id::text FROM artists WHERE initial_name=$1`, name)
}

func (f *incrementalFixture) revision(t *testing.T, table, id string) int64 {
	t.Helper()
	var revision int64
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT edit_revision FROM `+table+` WHERE id=$1`, id).Scan(&revision))
	return revision
}

func (f *incrementalFixture) refresh(t *testing.T) {
	t.Helper()
	f.calls = nil
	requirePendingRefreshOK(t, f.w.refreshChanged(context.WithValue(t.Context(), scaleTraceKey{}, &f.calls)))
}

// full 照改前的做法整轮投影一次。
func (f *incrementalFixture) full(t *testing.T) {
	t.Helper()
	f.w.marker = nil
	f.refresh(t)
	if countQueueSQL(f.calls, "ORDER BY releases.created_at DESC,releases.id DESC LIMIT") == 0 {
		t.Fatal("清掉标记后没有整轮投影")
	}
}

// states 读出全部工作状态的全部列。updated_at 是写入时刻；queue_class_revision 是投影时全库的目录版本号，
// 任何写入都会推进它，整轮投影把没变的行也记成新号。两列都不参与领取。
func (f *incrementalFixture) states(t *testing.T) map[string]string {
	t.Helper()
	rows, err := f.db.QueryContext(t.Context(), `SELECT s.subject||'/'||s.target_id,(to_jsonb(s)-'updated_at'-'queue_class_revision')::text FROM curation_work_states s`)
	requirePendingRefreshOK(t, err)
	defer rows.Close()
	states := map[string]string{}
	for rows.Next() {
		var key, row string
		requirePendingRefreshOK(t, rows.Scan(&key, &row))
		states[key] = row
	}
	requirePendingRefreshOK(t, rows.Err())
	return states
}

func changedStates(before, after map[string]string) []string {
	var changed []string
	for key := range after {
		if before[key] != after[key] {
			changed = append(changed, key)
		}
	}
	for key := range before {
		if _, ok := after[key]; !ok {
			changed = append(changed, key)
		}
	}
	slices.Sort(changed)
	return changed
}

// settle 把识别、歌词和艺人资料记成按当前输入已处理完，之后的写入改了输入才会重新排队。
func (f *incrementalFixture) settle(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	ids, err := queueIDs(f.db.QueryContext(ctx, `SELECT id FROM curation_eligible_releases`))
	requirePendingRefreshOK(t, err)
	entries, err := f.writer.LoadCurationEvidence(ctx, ids)
	requirePendingRefreshOK(t, err)
	for id, e := range entries {
		state := curation.WorkState{Subject: "release", TargetID: id, Status: "unmatched", Generation: 1, RuleVersion: MatchRuleVersion, MatchRuleVersion: MatchRuleVersion}
		releaseInputs(e).record(&state)
		requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
		for _, track := range e.Tracks {
			requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, curation.WorkState{Subject: "lyrics", TargetID: track.ID,
				Status: "no_match", Generation: 1, RuleVersion: LyricsRuleVersion, InputDigest: LyricsDigest(e, track)}))
		}
	}
	// 发行都有结论后艺人资料才排队。
	f.full(t)
	artists, err := queueIDs(f.db.QueryContext(ctx, `SELECT target_id FROM curation_work_states WHERE subject='artist_media'`))
	requirePendingRefreshOK(t, err)
	providers, err := f.w.artistProviders(ctx)
	requirePendingRefreshOK(t, err)
	page, err := artistMediaPage(ctx, f.db, `SELECT unnest($1::uuid[])`, artists)
	requirePendingRefreshOK(t, err)
	for _, e := range page {
		requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, curation.WorkState{Subject: "artist_media", TargetID: e.ID,
			Status: "no_match", Generation: 1, RuleVersion: resourceRuleVersion, InputDigest: digest([]any{e, providers.digest})}))
	}
	f.full(t)
}

func (f *incrementalFixture) requireSameAsFull(t *testing.T) {
	t.Helper()
	incremental := f.states(t)
	f.full(t)
	full := f.states(t)
	for _, key := range changedStates(incremental, full) {
		t.Errorf("%s 与整轮投影不同\n增量 %s\n整轮 %s", key, incremental[key], full[key])
	}
}

// suppressions 按目标类型列出全部忽略记录的编号。
func (f *incrementalFixture) suppressions(t *testing.T) map[string][]string {
	t.Helper()
	rows, err := f.db.QueryContext(t.Context(), `SELECT target_type,id::text FROM curation_suppressions`)
	requirePendingRefreshOK(t, err)
	defer rows.Close()
	ids := map[string][]string{}
	for rows.Next() {
		var kind, id string
		requirePendingRefreshOK(t, rows.Scan(&kind, &id))
		ids[kind] = append(ids[kind], id)
	}
	requirePendingRefreshOK(t, rows.Err())
	return ids
}

// requireSuppressed 核对写入方新增了哪些目标类型的忽略记录，以及只凭这些记录能找到的发行。
// 撤销操作自己也会带上发行，不单独核对就看不出忽略记录的映射是否正确。
func (f *incrementalFixture) requireSuppressed(t *testing.T, before map[string][]string, want map[string][]string) {
	t.Helper()
	got := map[string][]string{}
	for kind, ids := range f.suppressions(t) {
		added := slices.DeleteFunc(ids, func(id string) bool { return slices.Contains(before[kind], id) })
		if len(added) == 0 {
			continue
		}
		projection, err := curation.LoadOperationProjection(t.Context(), f.db, nil, added)
		requirePendingRefreshOK(t, err)
		if projection.Unmapped != "" {
			t.Errorf("%s 类忽略记录没有映射", projection.Unmapped)
		}
		slices.Sort(projection.Releases)
		got[kind] = slices.Compact(projection.Releases)
	}
	for _, releases := range want {
		slices.Sort(releases)
	}
	if !maps.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Errorf("新增忽略记录找到的发行 %v，期望 %v", got, want)
	}
}

// 用户与管家的每种写入只投影牵涉的发行，工作状态与随后整轮投影的逐列相同。
func TestPostgreSQLQueueIncrementalMatchesFull(t *testing.T) {
	f := newIncrementalFixture(t)
	ctx := t.Context()
	a1, trackA := f.album(t, "甲的第一张", "合成甲")
	a2, _ := f.album(t, "甲的第二张", "合成甲")
	b1, _ := f.album(t, "乙的专辑", "合成乙")
	c1, _ := f.album(t, "丙的专辑", "合成丙")
	f.album(t, "无关专辑", "合成丁")
	artistA, artistB := f.artist(t, "合成甲"), f.artist(t, "合成乙")
	seedQueueTiedCandidates(t, f.pendingRefreshFixture, a1, a2, b1, c1)
	f.full(t)
	subjects := map[string]bool{}
	collect := func() {
		for key := range f.states(t) {
			subjects[strings.Split(key, "/")[0]] = true
		}
	}
	collect() // 声纹只在发行还没识别时登记
	f.settle(t)
	collect()
	for _, subject := range []string{"release", "plugin_release", "lyrics", "fingerprint", "artist_media"} {
		if !subjects[subject] {
			t.Fatalf("夹具缺少 %s 工作项，实际科目 %v", subject, slices.Sorted(maps.Keys(subjects)))
		}
	}

	last := map[string]string{} // 各类型最近一次操作，供撤销
	edition, recording, artistMBID := uuid.New(), uuid.New(), uuid.New()
	link := func(t *testing.T, links ...curation.LinkIntent) {
		t.Helper()
		applied, err := f.writer.ApplyLinks(ctx, curation.LinkRequest{ReleaseID: a1, ExternalSource: "musicbrainz", Method: "tag_id", Confidence: "certain", Key: uuid.New(),
			Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成对应"}, Links: links,
			CheckEvidence: func(context.Context, *sql.Tx) error { return nil }})
		requirePendingRefreshOK(t, err)
		if len(applied.Written) != len(links) {
			t.Fatalf("对应没有全部写入：%+v", applied)
		}
		last[operations.TypeExternalLink] = applied.OperationID
	}
	autoCorrect := func(t *testing.T) {
		t.Helper()
		applied, err := f.writer.Apply(ctx, curation.Request{ReleaseID: a1, Key: uuid.New(), Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成资料"},
			ArtistCredit: &curation.ReleaseArtistCredit{ReleaseID: edition, Artists: []sources.Credit{{Name: "合成甲", ArtistID: artistMBID}}},
			Fields:       map[string]catalog.CorrectionIntent{"album_artist": {Mode: catalog.CorrectionSet, Value: "合成甲"}, "label": {Mode: catalog.CorrectionSet, Value: "合成厂牌"}}})
		requirePendingRefreshOK(t, err)
		last[operations.TypeReleaseAutoCorrection] = applied.OperationID
		if n := f.scan(t, `SELECT count(*)::text FROM external_links WHERE object_type='artist' AND object_id=$1`, artistA); n != "1" {
			t.Fatalf("署名依据应建立艺人对应，实际 %s 条", n)
		}
	}
	undo := func(kind string) func(*testing.T) {
		return func(t *testing.T) { f.revert(t, kind, last[kind]) }
	}
	forget := func(t *testing.T) {
		t.Helper()
		ids, err := queueIDs(f.db.QueryContext(ctx, `SELECT id::text FROM curation_suppressions WHERE subject<>'external_link'`))
		requirePendingRefreshOK(t, err)
		for _, id := range ids {
			requirePendingRefreshOK(t, f.writer.ClearSuppression(ctx, id))
		}
	}
	groupOf := func(t *testing.T, release string) string {
		return f.scan(t, `SELECT group_id::text FROM releases WHERE id=$1`, release)
	}

	// 各步留下的忽略记录，按目标类型写明只凭记录能找到的发行；没列出的步骤不应写忽略记录。
	suppressed := map[string]map[string][]string{
		"撤销外部对应": {"release": {a1}, "track": {a1}, "release_group": {a1, c1}, "artist": {a1, a2}},
		"撤销自动修正": {"release": {a1}},
		"撤销对应连带移除署名依据里的艺人": {"release": {a1}},
		"撤销发行并入": {"release": {min(b1, c1)}},
	}
	for _, step := range []struct {
		name    string
		write   func(*testing.T)
		want    []string
		changes string // 必须有变化的工作项前缀，为空表示这种写入不改工作状态
	}{
		{"用户改发行标题", func(t *testing.T) { f.correct(t, a1, "title", "改过的标题") }, []string{a1}, "release/" + a1},
		{"管家关闭缺封面", func(t *testing.T) {
			basis, err := governance.NewStore(f.db).LoadIssueBasisToken(ctx, b1, governance.IssueCategoryArtworkMissing)
			requirePendingRefreshOK(t, err)
			request := governance.IssueReviewRequest{ReleaseID: b1, ExpectedRevision: f.revision(t, "releases", b1), Issue: governance.IssueCategoryArtworkMissing,
				Action: governance.IssueReview, Basis: basis, Reason: "合成理由"}
			f.run(t, operations.TypeReleaseIssueReview, request.Fingerprint(), &operations.Origin{Source: "steward", Mode: "operator"}, governance.IssueReviewExecutor(request))
		}, []string{b1}, ""},
		{"管家确认都不匹配", func(t *testing.T) {
			now := time.Now().UTC()
			requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, c1, curation.ReleaseMatchResult{Source: "musicbrainz", Status: "unmatched", CheckedAt: &now}))
			f.exec(t, `UPDATE curation_work_states SET needs_work=true,identity_digest='过期摘要' WHERE subject='release' AND target_id=$1`, c1)
			_, err := f.writer.DismissMatchConflict(ctx, c1, f.adminID, uuid.New(), curation.MatchDismissal{Scope: "release", Reason: "合成理由"}, "")
			requirePendingRefreshOK(t, err)
			last[operations.TypeMatchDismissal] = f.scan(t, `SELECT id::text FROM operations WHERE operation_type='curation_match_dismissal' ORDER BY created_at DESC LIMIT 1`)
		}, []string{c1}, "release/" + c1},
		{"撤销确认都不匹配", func(t *testing.T) {
			// 确认期间输入变过，撤销后应重新排队。
			f.exec(t, `UPDATE curation_work_states SET identity_digest='过期摘要' WHERE subject='release' AND target_id=$1`, c1)
			undo(operations.TypeMatchDismissal)(t)
		}, []string{c1}, "release/" + c1},
		{"艺人改名", func(t *testing.T) {
			name := "改名后的甲"
			request := governance.ArtistRenameRequest{ArtistID: artistA, ExpectedRevision: f.revision(t, "artists", artistA), Mode: "set", Name: &name}
			f.run(t, operations.TypeArtistRename, request.Fingerprint(), nil, f.gov.RenameExecutor(request))
		}, []string{a1, a2}, ""},
		{"艺人合并", func(t *testing.T) {
			request := governance.ArtistMergeRequest{ArtistID: artistA, ExpectedRevision: f.revision(t, "artists", artistA),
				SourceArtistID: artistB, SourceExpectedRevision: f.revision(t, "artists", artistB)}
			last[operations.TypeArtistMerge] = f.run(t, operations.TypeArtistMerge, request.Fingerprint(), nil, f.gov.MergeExecutor(request)).OperationID
		}, []string{a1, a2, b1}, "artist_media/" + artistB},
		{"撤销艺人合并", undo(operations.TypeArtistMerge), []string{a1, a2, b1}, "artist_media/" + artistB},
		{"发行归入另一张专辑", func(t *testing.T) {
			request := governance.GroupChangeRequest{ReleaseID: c1, ExpectedRevision: f.revision(t, "releases", c1), Action: governance.GroupJoin, GroupID: groupOf(t, a1)}
			last[operations.TypeReleaseGroupChange] = f.run(t, operations.TypeReleaseGroupChange, request.Fingerprint(), nil, governance.GroupChangeExecutor(request)).OperationID
		}, []string{c1}, ""},
		{"设默认版本", func(t *testing.T) {
			group := groupOf(t, a1)
			request := governance.GroupDefaultRequest{GroupID: group, ReleaseID: c1, ExpectedRevision: f.revision(t, "release_groups", group)}
			last[operations.TypeReleaseGroupDefault] = f.run(t, operations.TypeReleaseGroupDefault, request.Fingerprint(), nil, governance.GroupDefaultExecutor(request)).OperationID
		}, []string{a1, c1}, ""},
		{"撤销默认版本", undo(operations.TypeReleaseGroupDefault), []string{a1, c1}, ""},
		{"发行、曲目、专辑与艺人的外部对应", func(t *testing.T) {
			link(t, curation.LinkIntent{ObjectType: "release", ObjectID: a1, ExternalID: edition}, curation.LinkIntent{ObjectType: "track", ObjectID: trackA, ExternalID: recording},
				curation.LinkIntent{ObjectType: "release_group", ObjectID: groupOf(t, a1), ExternalID: uuid.New()}, curation.LinkIntent{ObjectType: "artist", ObjectID: artistA, ExternalID: artistMBID})
		}, []string{a1, a2, c1}, "release/" + a2},
		{"撤销外部对应", undo(operations.TypeExternalLink), []string{a1, a2, c1}, "release/" + a2},
		{"撤销归入另一张专辑", undo(operations.TypeReleaseGroupChange), []string{c1}, ""},
		{"只对应发行", func(t *testing.T) {
			// 上一步撤销留下了忽略记录，换一个编号。
			edition, artistMBID = uuid.New(), uuid.New()
			link(t, curation.LinkIntent{ObjectType: "release", ObjectID: a1, ExternalID: edition})
		}, []string{a1}, "artwork/" + a1},
		{"自动修正带署名依据", autoCorrect, []string{a1, a2}, "release/" + a2},
		{"撤销自动修正", undo(operations.TypeReleaseAutoCorrection), []string{a1, a2}, "release/" + a2},
		{"再次自动修正", autoCorrect, []string{a1, a2}, "release/" + a2},
		{"撤销对应连带移除署名依据里的艺人", undo(operations.TypeExternalLink), []string{a1, a2}, "release/" + a2},
		{"发行并入另一张发行", func(t *testing.T) {
			preview, err := governance.NewStore(f.db).PreviewReleaseMerge(ctx, c1, b1)
			requirePendingRefreshOK(t, err)
			request := governance.ReleaseMergeRequest{TargetID: c1, SourceID: b1, Token: preview.Token}
			last[operations.TypeReleaseMerge] = f.run(t, operations.TypeReleaseMerge, request.Fingerprint(), nil, governance.ReleaseMergeExecutor(request)).OperationID
		}, []string{c1}, "release/" + c1},
		{"撤销发行并入", undo(operations.TypeReleaseMerge), []string{b1, c1}, "release/" + c1},
	} {
		if !t.Run(step.name, func(t *testing.T) {
			if step.name == "再次自动修正" {
				forget(t) // 上一步撤销留下的忽略记录会挡住同样的值
			}
			f.settle(t)
			before, existing := f.states(t), f.suppressions(t)
			step.write(t)
			f.refresh(t)
			requireQueueProjection(t, f.calls, false, step.want...)
			f.requireSuppressed(t, existing, suppressed[step.name])
			changed := changedStates(before, f.states(t))
			if hit := slices.Contains(changed, step.changes); step.changes != "" && !hit {
				t.Errorf("写入后 %s 应有变化，实际变化 %v", step.changes, changed)
			}
			t.Logf("增量投影改了 %d 行", len(changed))
			f.requireSameAsFull(t)
		}) {
			t.FailNow()
		}
	}
	t.Run("撤销留下忽略记录时只投影牵涉的发行", func(t *testing.T) {
		edition = uuid.New()
		link(t, curation.LinkIntent{ObjectType: "release", ObjectID: a1, ExternalID: edition})
		f.refresh(t)
		requireQueueProjection(t, f.calls, false, a1, a2) // 甲在这张上有署名依据
		undo(operations.TypeExternalLink)(t)
		f.refresh(t)
		requireQueueProjection(t, f.calls, false, a1, a2)
		f.requireSameAsFull(t)
	})
	if strings.Contains(f.logs.String(), "curation.program.full_projection") {
		t.Errorf("现有写入都能映射到发行，不应改为整轮投影：%s", f.logs.String())
	}
}

// 有意接受的差异（CQ-A3）：改掉署名后，操作记录里没有旧艺人编号，旧艺人还有别的发行、没有外部对应时，
// 它的资料项等整轮投影才按剩下的发行重算。新艺人和受影响的发行当场就更新。
func TestPostgreSQLQueueIncrementalLeavesFormerArtist(t *testing.T) {
	f := newIncrementalFixture(t)
	f.album(t, "新人自己的专辑", "合成新人")
	changed, _ := f.album(t, "换署名的专辑", "合成曲目艺人") // 曲目署名另有其人，专辑艺人改掉后旧艺人与这张无关
	f.exec(t, `UPDATE releases SET artist='合成旧人',album_artist='合成旧人' WHERE id=$1`, changed)
	f.recredit(t, changed)
	kept, _ := f.album(t, "旧人的另一张", "合成旧人")
	seedQueueTiedCandidates(t, f.pendingRefreshFixture, changed, kept)
	former, current := f.artist(t, "合成旧人"), f.artist(t, "合成新人")
	f.full(t)
	f.settle(t)
	before := f.states(t)
	formerRow := "artist_media/" + former
	if !strings.Contains(before[formerRow], `"queue_release_id": "`+kept) {
		t.Fatalf("旧艺人的资料项应排在另一张发行下，否则会随这张一起更新：%s", before[formerRow])
	}
	f.correct(t, changed, "album_artist", "合成新人")
	f.refresh(t)
	requireQueueProjection(t, f.calls, false, changed)
	incremental := f.states(t)
	if incremental[formerRow] != before[formerRow] {
		t.Errorf("增量投影后旧艺人的资料项应没变\n之前 %s\n之后 %s", before[formerRow], incremental[formerRow])
	}
	if row := "artist_media/" + current; incremental[row] == before[row] {
		t.Errorf("增量投影应更新新艺人的资料项：%s", incremental[row])
	}
	f.full(t)
	if diff := changedStates(incremental, f.states(t)); !slices.Equal(diff, []string{formerRow}) {
		t.Errorf("整轮投影应只补上旧艺人的资料项 %s，实际改了 %v", formerRow, diff)
	}
}

// 目标类型找不到所属发行时整轮投影并记一次日志。现有约束写不出这种记录，这里在自己的库里去掉约束模拟以后新增的类型。
func TestPostgreSQLQueueUnmappedTargetProjectsAll(t *testing.T) {
	f := newIncrementalFixture(t)
	first, _ := f.album(t, "第一张", "合成甲")
	second, _ := f.album(t, "第二张", "合成乙")
	seedQueueTiedCandidates(t, f.pendingRefreshFixture, first, second)
	f.full(t)
	f.exec(t, `ALTER TABLE operations DROP CONSTRAINT operations_target_type_ck`)
	insert := func(kind, target, after string) string {
		t.Helper()
		id := uuid.New()
		f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
 VALUES($1,$2,$3,$4,$5,gen_random_uuid(),'fixture',1,2,'{}',$6::jsonb,'{}','fixture')`, id, f.adminID, kind, target, first, after)
		return id
	}
	for _, tc := range []struct{ name, kind, target, after, unmapped string }{
		{"未知的操作目标", operations.TypeReleaseCorrection, "playlist", `{}`, "playlist"},
		{"外部对应里的未知对象", operations.TypeExternalLink, operations.TargetRelease,
			`{"links":[{"object_type":"label","object_id":"` + second + `","external_id":"x"}]}`, "label"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.logs.Reset()
			id := insert(tc.kind, tc.target, tc.after)
			projection, err := curation.LoadOperationProjection(t.Context(), f.db, []string{id}, nil)
			if err != nil || projection.Unmapped != tc.unmapped {
				t.Errorf("无法映射的类型应为 %q，实际 %+v，错误 %v", tc.unmapped, projection, err)
			}
			f.refresh(t)
			requireQueueProjection(t, f.calls, true, first, second)
			f.refresh(t)
			requireQueueProjection(t, f.calls, false)
			logs := f.logs.String()
			if n := strings.Count(logs, "event=curation.program.full_projection"); n != 1 ||
				!strings.Contains(logs, "reason=unmapped_target") || !strings.Contains(logs, "target_type="+tc.unmapped) {
				t.Errorf("应记一次整轮投影的原因，实际 %d 次：%s", n, logs)
			}
		})
	}
}

// 写入时间早、提交晚的写入在 10 分钟回看内由下一次增量读到，更晚的由整轮投影补上；已投影过的不重复投影。
func TestPostgreSQLQueueIncrementalReadsLateWrites(t *testing.T) {
	f := newIncrementalFixture(t)
	ids := make([]string, 5)
	for i := range ids {
		ids[i], _ = f.album(t, "晚提交"+string(rune('甲'+i)), "合成艺人"+string(rune('甲'+i)))
	}
	seedQueueTiedCandidates(t, f.pendingRefreshFixture, ids...)
	f.full(t)
	f.settle(t)
	// late 在已投影到的标记之前补一条写入，相当于那时已写下记录、现在才提交。
	late := func(t *testing.T, release, title string, age time.Duration) {
		t.Helper()
		op := f.correct(t, release, "title", title).OperationID
		f.exec(t, `UPDATE operations SET created_at=$2 WHERE id=$1`, op, f.w.marker.OtherOperation.Time.Add(-age))
	}

	f.correct(t, ids[0], "title", "先提交的标题")
	f.refresh(t)
	requireQueueProjection(t, f.calls, false, ids[0])

	late(t, ids[1], "晚五分钟的标题", 5*time.Minute)
	f.refresh(t)
	requireQueueProjection(t, f.calls, false) // 时间较早，标记没变，要等下一次写入
	f.correct(t, ids[2], "title", "第三张的标题")
	f.refresh(t)
	requireQueueProjection(t, f.calls, false, ids[1], ids[2])

	// 同一段窗口再读两次，前面三张都不再投影。
	for _, title := range []string{"第四张的标题", "第四张再改"} {
		f.correct(t, ids[3], "title", title)
		f.refresh(t)
		requireQueueProjection(t, f.calls, false, ids[3])
	}

	late(t, ids[4], "晚十一分钟的标题", 11*time.Minute)
	f.correct(t, ids[0], "title", "再改的标题")
	f.refresh(t)
	requireQueueProjection(t, f.calls, false, ids[0])
	missed := f.states(t)
	f.full(t)
	full := f.states(t)
	diff := changedStates(missed, full)
	if !slices.Contains(diff, "release/"+ids[4]) {
		t.Errorf("晚到超过十分钟的写入应由整轮投影补上，实际改了 %v", diff)
	}
	for _, id := range ids[:4] {
		if slices.Contains(diff, "release/"+id) {
			t.Errorf("已增量投影过的发行 %s 与整轮不同", id)
		}
	}
	f.requireSameAsFull(t)

	// 整轮也记下已计入的写入，之后的增量不重复投影它们。
	f.correct(t, ids[1], "title", "整轮之后的标题")
	f.refresh(t)
	requireQueueProjection(t, f.calls, false, ids[1])
}

// artistRefreshes 返回每次按编号刷新的艺人，以及改写“缺艺人对应”标记的语句次数。
func artistRefreshes(calls []*scaleSQL) (pages [][]string, updates int) {
	for _, call := range calls {
		if strings.HasPrefix(call.query, "WITH page(canonical_id) AS MATERIALIZED (SELECT id FROM artists WHERE id=ANY($1::uuid[]))") {
			ids, _ := call.args[len(call.args)-1].([]string)
			pages = append(pages, ids)
		}
	}
	return pages, countQueueSQL(calls, "UPDATE curation_work_states SET queue_artist_unlinked=")
}

// 多张发行牵涉同一艺人时只刷新一次，标记没变的行不写。
func TestPostgreSQLQueueArtistRefreshOnce(t *testing.T) {
	f := newIncrementalFixture(t)
	ids := make([]string, pageSize+1)
	for i := range ids {
		ids[i], _ = f.album(t, "多产艺人的专辑", "合成多产艺人")
	}
	artist := f.artist(t, "合成多产艺人")
	f.full(t)
	f.settle(t)
	require := func(t *testing.T) {
		t.Helper()
		if pages, updates := artistRefreshes(f.calls); len(pages) != 1 || !slices.Equal(pages[0], []string{artist}) || updates != 1 {
			t.Errorf("艺人刷新 %v、标记更新 %d 次，期望各一次、只含 %s", pages, updates, artist)
		}
	}
	traced := func(t *testing.T) context.Context {
		f.calls = nil
		return context.WithValue(t.Context(), scaleTraceKey{}, &f.calls)
	}

	t.Run("同一轮完成多张发行", func(t *testing.T) {
		ctx := traced(t)
		for _, id := range ids[:3] {
			requirePendingRefreshOK(t, f.w.refreshItem(ctx, queueItem{Subject: "release", TargetID: id, ReleaseID: id}))
		}
		if pages, updates := artistRefreshes(f.calls); len(pages) != 0 || updates != 0 {
			t.Errorf("用到结果之前不应刷新，实际 %v、%d 次", pages, updates)
		}
		_, _, err := f.w.nextQueueItem(ctx, "artist_media")
		requirePendingRefreshOK(t, err)
		require(t)
		requirePendingRefreshOK(t, f.w.refreshPendingArtists(ctx))
		require(t) // 刷新过的不再刷新
	})
	t.Run("增量投影跨页", func(t *testing.T) {
		name := "改名的多产艺人"
		request := governance.ArtistRenameRequest{ArtistID: artist, ExpectedRevision: f.revision(t, "artists", artist), Mode: "set", Name: &name}
		f.run(t, operations.TypeArtistRename, request.Fingerprint(), nil, f.gov.RenameExecutor(request))
		f.refresh(t)
		requireQueueProjection(t, f.calls, false, ids...)
		if n := countQueueSQL(f.calls, "FROM jsonb_to_recordset($1::jsonb) AS p(subject text"); n < 2 {
			t.Fatalf("应分页投影，实际写入 %d 次", n)
		}
		require(t)
	})
	t.Run("值没变不写", func(t *testing.T) {
		f.settle(t)
		written := func() map[string]string {
			rows, err := f.db.QueryContext(t.Context(), `SELECT subject||'/'||target_id,xmin::text FROM curation_work_states`)
			requirePendingRefreshOK(t, err)
			defer rows.Close()
			result := map[string]string{}
			for rows.Next() {
				var key, version string
				requirePendingRefreshOK(t, rows.Scan(&key, &version))
				result[key] = version
			}
			requirePendingRefreshOK(t, rows.Err())
			return result
		}
		before := written()
		f.w.touchArtists([]string{artist})
		requirePendingRefreshOK(t, f.w.refreshPendingArtists(traced(t)))
		require(t)
		if changed := changedStates(before, written()); len(changed) != 0 {
			t.Errorf("结果没变时写了 %d 行：%v", len(changed), changed)
		}
		f.exec(t, `UPDATE curation_work_states SET queue_artist_unlinked=false WHERE subject='release' AND target_id=$1`, ids[0])
		before = written()
		f.w.touchArtists([]string{artist})
		requirePendingRefreshOK(t, f.w.refreshPendingArtists(traced(t)))
		if changed := changedStates(before, written()); !slices.Equal(changed, []string{"release/" + ids[0]}) {
			t.Errorf("只有标记不对的那张要写，实际写了 %v", changed)
		}
	})
}
