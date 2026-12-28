package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

// DeclineArtistSuggestion 是拒绝艺人对应建议的真实入口，由 queue_suppressions_decline_test.go 接上。
var DeclineArtistSuggestion func(ctx context.Context, db *sql.DB, writer *curation.Writer, id, actor string) error

// suppressionArtists 是只认得编号的合成艺人来源。
type suppressionArtists struct{}

func (suppressionArtists) ArtistByID(_ context.Context, id string) (sources.Artist, error) {
	return sources.Artist{ID: id, Name: "合成外部艺人"}, nil
}
func (suppressionArtists) SearchArtists(context.Context, string) ([]sources.Artist, error) {
	return nil, nil
}
func (suppressionArtists) ArtistLinks(_ context.Context, links sources.ArtistLinks) (sources.ArtistLinks, error) {
	return links, nil
}

func (f *incrementalFixture) conversation(t *testing.T) string {
	t.Helper()
	conversation, err := runtime.NewStore(f.db).CreateCurationConversation(t.Context(), f.adminID, "合成自动整理", "synthetic")
	requirePendingRefreshOK(t, err)
	return conversation.ID
}

// moveTo 把发行的文件放进同一个目录，本地归组和模型修正都按目录划范围。
func (f *incrementalFixture) moveTo(t *testing.T, directory string, releases ...string) {
	t.Helper()
	f.exec(t, `UPDATE releases SET relative_directory=$2 WHERE id=ANY($1::uuid[])`, releases, directory)
	f.exec(t, `UPDATE tracks t SET relative_path=$2||'/'||t.id||'.flac' FROM media m WHERE m.id=t.medium_id AND m.release_id=ANY($1::uuid[])`, releases, directory)
}

// 每种写入方留下忽略记录后只投影牵涉的发行，工作状态与随后整轮投影的逐列相同。
// 发行、专辑组的忽略记录和发行并入由 TestPostgreSQLQueueIncrementalMatchesFull 覆盖。
func TestPostgreSQLQueueSuppressionWriters(t *testing.T) {
	f := newIncrementalFixture(t)
	ctx := t.Context()
	a1, trackA := f.album(t, "甲的第一张", "合成甲")
	a2, _ := f.album(t, "甲的第二张", "合成甲")
	b1, _ := f.album(t, "乙的专辑", "合成乙")
	c1, _ := f.album(t, "丙的专辑", "合成丙")
	d1, _ := f.album(t, "丁的专辑", "合成丁")
	e1, _ := f.album(t, "戊的专辑", "合成戊")
	f.album(t, "无关专辑", "合成己")
	f.moveTo(t, "归组目录", c1, d1)
	f.moveTo(t, "修正目录", e1)
	artistA, artistB := f.artist(t, "合成甲"), f.artist(t, "合成乙")
	seedQueueTiedCandidates(t, f.pendingRefreshFixture, a1, a2, b1, c1, d1, e1)

	var operation, suggestion string // 由 prepare 写下，供随后的撤销或拒绝
	undo := func(kind string) func(*testing.T) {
		return func(t *testing.T) { f.revert(t, kind, operation) }
	}
	for _, step := range []struct {
		name           string
		prepare, write func(*testing.T)
		want           []string
		// suppressed 按目标类型写明只凭忽略记录能找到的发行。
		suppressed map[string][]string
	}{
		{"撤销曲目自动修正", func(t *testing.T) {
			applied, err := f.writer.ApplyTrack(ctx, curation.TrackRequest{ReleaseID: a1, TrackID: trackA, Key: uuid.New(),
				Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成资料"},
				Fields: map[string]catalog.CorrectionIntent{"title": {Mode: catalog.CorrectionSet, Value: "修正后的曲名"}}})
			requirePendingRefreshOK(t, err)
			operation = applied.OperationID
		}, undo(governance.TypeTrackAutoCorrection), []string{a1}, map[string][]string{"track": {a1}}},
		{"撤销组级对应", func(t *testing.T) {
			applied, err := f.writer.ApplyLinks(ctx, curation.LinkRequest{ReleaseID: b1, ExternalSource: "musicbrainz", Method: "tag_id", Confidence: "certain", Key: uuid.New(),
				Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成对应"}, Links: []curation.LinkIntent{{ObjectType: "release_group_match", ObjectID: b1, ExternalID: uuid.New()}},
				CheckEvidence: func(context.Context, *sql.Tx) error { return nil }})
			requirePendingRefreshOK(t, err)
			operation = applied.OperationID
		}, undo(operations.TypeExternalLink), []string{b1}, map[string][]string{"release_group_match": {b1}}},
		{"撤销艺人对应", func(t *testing.T) {
			batch, err := f.writer.OpenBatch(ctx, "model")
			requirePendingRefreshOK(t, err)
			gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Artists: suppressionArtists{}, ArtistLinks: suppressionArtists{}})
			applied, err := f.writer.ApplyArtistLink(ctx, gate, curation.ArtistLinkRequest{ArtistID: artistA, ExternalSource: "musicbrainz", ExternalID: uuid.New(),
				ExpectedRevision: f.revision(t, "artists", artistA), Key: uuid.New(), BatchID: batch.ID, ConversationID: f.conversation(t),
				Source: curation.Source{Kind: "model", Provider: "synthetic", Basis: "合成依据"}})
			requirePendingRefreshOK(t, err)
			operation = applied.OperationID
		}, undo(operations.TypeArtistLink), []string{a1, a2}, map[string][]string{"artist": {a1, a2}}},
		{"撤销模型修正", func(t *testing.T) {
			completeVersionClueCorrection(t, f.pendingRefreshFixture, e1, versionClueCitation{"edition", "Deluxe Edition", "戊的专辑 (Deluxe Edition)"})
			operation = f.scan(t, `SELECT id::text FROM operations WHERE operation_type='model_correction'`)
		}, undo("model_correction"), []string{e1}, map[string][]string{"release": {e1}}},
		{"撤销本地归组", func(t *testing.T) {
			// 两张并成一张，各占一碟，曲号照旧。
			var album curation.StewardGroupAlbum
			for disc, release := range []string{c1, d1} {
				paths, err := queueIDs(f.db.QueryContext(ctx, `SELECT t.relative_path FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1 ORDER BY t.position`, release))
				requirePendingRefreshOK(t, err)
				for i, path := range paths {
					album.Files = append(album.Files, curation.StewardGroupFile{Path: path, Disc: disc + 1, Track: i + 1})
				}
			}
			result, err := f.writer.SubmitStewardGrouping(ctx, curation.StewardGrouping{RootID: f.rootID, Directory: "归组目录", Albums: []curation.StewardGroupAlbum{album}},
				f.adminID, uuid.New(), "synthetic", operations.Origin{Source: "chat", Mode: "operator"})
			requirePendingRefreshOK(t, err)
			operation = result.OperationID
		}, undo("local_model_grouping"), []string{c1, d1}, map[string][]string{"library_root": {min(c1, d1)}}},
		{"拒绝模型的艺人对应建议", func(t *testing.T) {
			requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, curation.PendingItem{ArtistID: artistA, TargetType: "artist", Kind: "artist_identity",
				RuleVersion: StoredRuleVersion, InputDigest: "合成艺人证据", Evidence: json.RawMessage(`{"names":["合成甲"],"albums":[],"tracks":[]}`)}))
			conversation := f.conversation(t)
			item := f.scan(t, `UPDATE curation_pending_items SET status='in_progress',conversation_id=$2,claimed_at=now() WHERE artist_id=$1 RETURNING id::text`, artistA, conversation)
			input, err := json.Marshal(map[string]any{"item_id": item, "source": "musicbrainz", "external_id": uuid.New(), "basis": map[string]string{"note": "合成依据"}})
			requirePendingRefreshOK(t, err)
			suggestion, err = f.writer.RecordSuggestion(ctx, curation.ModelException{PendingItemID: item, ConversationID: &conversation, Tool: "resolve_artist_identity",
				Provider: "synthetic", Input: input, Preview: json.RawMessage(`{"changes":[]}`)})
			requirePendingRefreshOK(t, err)
		}, func(t *testing.T) {
			// 拒绝不写操作记录，投影只能靠忽略记录带上。
			operations := f.scan(t, `SELECT count(*)::text FROM operations`)
			requirePendingRefreshOK(t, DeclineArtistSuggestion(ctx, f.db, f.writer, suggestion, f.adminID))
			if after := f.scan(t, `SELECT count(*)::text FROM operations`); after != operations {
				t.Fatalf("拒绝建议多写了操作记录：%s → %s", operations, after)
			}
		}, []string{a1, a2}, map[string][]string{"artist": {a1, a2}}},
		{"收件箱忽略同一外部艺人", func(t *testing.T) {
			shared := uuid.New()
			for release, artist := range map[string]string{a1: artistA, b1: artistB} {
				_, err := f.writer.ApplyLinks(ctx, curation.LinkRequest{ReleaseID: release, ExternalSource: "musicbrainz", Method: "tag_id", Confidence: "certain", Key: uuid.New(),
					Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成对应"}, Links: []curation.LinkIntent{{ObjectType: "artist", ObjectID: artist, ExternalID: shared}},
					CheckEvidence: func(context.Context, *sql.Tx) error { return nil }})
				requirePendingRefreshOK(t, err)
			}
		}, func(t *testing.T) {
			ignored := true
			request := governance.ArtistCandidateIgnoreRequest{ArtistID: artistA, OtherArtistID: artistB, Ignored: &ignored,
				ExternalID:       f.scan(t, `SELECT external_id FROM external_links WHERE object_type='artist' AND object_id=$1`, artistB),
				ExpectedRevision: f.revision(t, "artists", artistA), OtherExpectedRevision: f.revision(t, "artists", artistB)}
			f.run(t, operations.TypeArtistCandidateIgnore, "ignore", nil, f.gov.CandidateIgnoreExecutor(request))
		}, []string{a1, a2, b1}, map[string][]string{"artist": map[bool][]string{true: {a1, a2}, false: {b1}}[artistA < artistB]}},
	} {
		if !t.Run(step.name, func(t *testing.T) {
			step.prepare(t)
			f.settle(t)
			// 有的写入不改识别输入。先把牵涉的发行记成过期，漏投影一张就会与整轮不同。
			f.exec(t, `UPDATE curation_work_states SET identity_digest='过期摘要' WHERE subject='release' AND target_id=ANY($1::uuid[])`, step.want)
			before, existing := f.states(t), f.suppressions(t)
			step.write(t)
			f.refresh(t)
			requireQueueProjection(t, f.calls, false, step.want...)
			f.requireSuppressed(t, existing, step.suppressed)
			changed := changedStates(before, f.states(t))
			for _, id := range step.want {
				if !slices.Contains(changed, "release/"+id) {
					t.Errorf("发行 %s 应重新投影，实际变化 %v", id, changed)
				}
			}
			f.refresh(t)
			requireQueueProjection(t, f.calls, false)
			f.requireSameAsFull(t)
		}) {
			t.FailNow()
		}
	}
	if logs := f.logs.String(); strings.Contains(logs, "curation.program.full_projection") {
		t.Errorf("现有写入方都能映射到发行，不应改为整轮投影：%s", logs)
	}
}

// suppressionFixture 是三张互不相干的发行，忽略记录直接写表，用来控制写入时间。
type suppressionFixture struct {
	*incrementalFixture
	releases []string
}

func newSuppressionFixture(t *testing.T) *suppressionFixture {
	t.Helper()
	f := &suppressionFixture{incrementalFixture: newIncrementalFixture(t)}
	for _, name := range []string{"甲", "乙", "丙"} {
		id, _ := f.album(t, "专辑"+name, "合成艺人"+name)
		f.releases = append(f.releases, id)
	}
	seedQueueTiedCandidates(t, f.pendingRefreshFixture, f.releases...)
	f.add(t, "release", f.releases[0], "")
	f.full(t)
	f.settle(t)
	return f
}

func (f *suppressionFixture) add(t *testing.T, kind, target, operation string) string {
	t.Helper()
	return f.scan(t, `INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,operation_id,created_by)
 VALUES($1,$2,'label',gen_random_uuid()::text,'{}',nullif($3,'')::uuid,$4) RETURNING id::text`, kind, target, operation, f.adminID)
}

// addLate 补一条比上次标记早 age 的记录，相当于那时已开始的事务现在才提交。
func (f *suppressionFixture) addLate(t *testing.T, target string, age time.Duration) string {
	t.Helper()
	id := f.add(t, "release", target, "")
	f.exec(t, `UPDATE curation_suppressions SET created_at=$2 WHERE id=$1`, id, f.w.marker.Suppression.Time.Add(-age))
	return id
}

// incremental 投影一轮，核对只投影 want，紧接着的一轮不再投影。
func (f *suppressionFixture) incremental(t *testing.T, want ...string) {
	t.Helper()
	f.refresh(t)
	requireQueueProjection(t, f.calls, false, want...)
	f.refresh(t)
	requireQueueProjection(t, f.calls, false)
}

// fallback 投影一轮，核对整轮投影、只记一次日志且写明原因，紧接着的一轮不再投影。
func (f *suppressionFixture) fallback(t *testing.T, attributes ...string) {
	t.Helper()
	f.logs.Reset()
	f.refresh(t)
	requireQueueProjection(t, f.calls, true, f.releases...)
	f.refresh(t)
	requireQueueProjection(t, f.calls, false)
	logs := f.logs.String()
	if n := strings.Count(logs, "event=curation.program.full_projection"); n != 1 {
		t.Errorf("整轮投影的原因应记一次，实际 %d 次：%s", n, logs)
	}
	for _, attribute := range attributes {
		if !strings.Contains(logs, attribute) {
			t.Errorf("日志缺少 %s：%s", attribute, logs)
		}
	}
	f.requireSameAsFull(t)
}

// 忽略记录不只是新增、或目标找不到发行时整轮投影，日志写明原因；之后的新增恢复增量。
func TestPostgreSQLQueueSuppressionFullProjection(t *testing.T) {
	f := newSuppressionFixture(t)
	first, second, third := f.releases[0], f.releases[1], f.releases[2]
	resume := func(t *testing.T) {
		t.Helper()
		f.add(t, "release", third, "")
		f.incremental(t, third)
	}
	t.Run("用户移除一条", func(t *testing.T) {
		id := f.add(t, "release", second, "")
		f.incremental(t, second)
		requirePendingRefreshOK(t, f.writer.ClearSuppression(t.Context(), id))
		f.fallback(t, "reason=suppression_removed")
		resume(t)
	})
	t.Run("删一条加一条", func(t *testing.T) {
		id := f.add(t, "release", second, "")
		f.incremental(t, second)
		f.exec(t, `DELETE FROM curation_suppressions WHERE id=$1`, id)
		f.add(t, "release", first, "")
		f.fallback(t, "reason=suppression_removed")
		resume(t)
	})
	t.Run("早于回看范围", func(t *testing.T) {
		f.addLate(t, second, 11*time.Minute)
		f.fallback(t, "reason=suppression_unseen")
		resume(t)
	})
	t.Run("未知目标类型", func(t *testing.T) {
		f.add(t, "playlist", uuid.New(), "")
		f.fallback(t, "reason=unmapped_target", "target_type=playlist")
		resume(t)
	})
	t.Run("删掉最新一条", func(t *testing.T) {
		// 其余记录都在最新一条的回看范围之外，删掉它之后要从更早的时间读起。
		f.exec(t, `UPDATE curation_suppressions SET created_at=created_at-interval '1 hour'`)
		id := f.add(t, "release", second, "")
		f.full(t)
		f.exec(t, `DELETE FROM curation_suppressions WHERE id=$1`, id)
		f.logs.Reset()
		f.refresh(t)
		requireQueueProjection(t, f.calls, true, f.releases...)
		resume(t) // 不能把更早的旧记录当成新增，再多整轮一次
		if logs := f.logs.String(); strings.Count(logs, "full_projection") != 1 || !strings.Contains(logs, "reason=suppression_removed") {
			t.Errorf("只有删除那一轮应整轮投影：%s", logs)
		}
	})
	t.Run("全部删除", func(t *testing.T) {
		f.exec(t, `DELETE FROM curation_suppressions`)
		f.fallback(t, "reason=suppression_removed")
		resume(t)
	})
}

// interposer 在读忽略记录的窗口语句发出前执行一次 before，模拟标记读取之后才提交的写入。
type interposer struct {
	scaleTracer
	before func()
}

func (i *interposer) TraceQueryStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if before := i.before; before != nil && strings.Contains(d.SQL, "LEFT JOIN curation_suppressions recent") {
		i.before = nil
		before()
	}
	return i.scaleTracer.TraceQueryStart(ctx, conn, d)
}

// 写入时间早、提交晚的忽略记录在 10 分钟回看内当轮读到，投影过的不重复投影。
func TestPostgreSQLQueueSuppressionLateWrites(t *testing.T) {
	f := newSuppressionFixture(t)
	first, second, third := f.releases[0], f.releases[1], f.releases[2]
	t.Run("晚五分钟仍读到", func(t *testing.T) {
		f.add(t, "release", first, "")
		f.incremental(t, first)
		f.addLate(t, second, 5*time.Minute)
		f.incremental(t, second)
		f.requireSameAsFull(t)
	})
	t.Run("同一段窗口不重复投影", func(t *testing.T) {
		for range 2 {
			f.add(t, "release", third, "")
			f.incremental(t, third)
		}
	})
	t.Run("同一事务的操作晚提交", func(t *testing.T) {
		// 操作改的是第三张、时间早于标记，忽略记录挂在第二张上；两张都要投影。
		f.correct(t, first, "title", "先提交的标题")
		f.incremental(t, first)
		operation := f.correct(t, third, "title", "晚提交的标题").OperationID
		f.exec(t, `UPDATE operations SET created_at=$2 WHERE id=$1`, operation, f.w.marker.OtherOperation.Time.Add(-time.Minute))
		f.refresh(t)
		requireQueueProjection(t, f.calls, false) // 只有操作时标记没变
		f.add(t, "release", second, operation)
		f.incremental(t, second, third)
		f.requireSameAsFull(t)
	})
	t.Run("读标记之后又提交一条", func(t *testing.T) {
		tracer := &interposer{}
		original := f.w.db
		f.w.db = tracedDatabase(t, f.db, tracer)
		defer func() { f.w.db = original }()
		f.logs.Reset()
		f.add(t, "release", first, "")
		tracer.before = func() { f.add(t, "release", second, "") }
		f.incremental(t, first, second)
		if tracer.before != nil {
			t.Fatal("没有拦到读忽略记录的语句")
		}
		f.add(t, "release", third, "")
		f.incremental(t, third)
		if logs := f.logs.String(); strings.Contains(logs, "full_projection") {
			t.Errorf("两次读取之间的新增不应整轮投影：%s", logs)
		}
	})
}
