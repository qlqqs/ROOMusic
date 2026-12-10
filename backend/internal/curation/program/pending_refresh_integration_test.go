package program

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

type pendingRefreshFixture struct {
	db              *sql.DB
	writer          *curation.Writer
	adminID, rootID string
}

func newPendingRefreshFixture(t *testing.T, tracers ...pgx.QueryTracer) pendingRefreshFixture {
	t.Helper()
	return newPendingRefreshFixtureAt(t, postgrestest.NewSchema(t, "roomusic_test_"), tracers...)
}

func newPendingRefreshFixtureAt(t *testing.T, scoped string, tracers ...pgx.QueryTracer) pendingRefreshFixture {
	t.Helper()
	db, err := postgres.Open(t.Context(), scoped)
	requirePendingRefreshOK(t, err)
	if len(tracers) > 0 {
		requirePendingRefreshOK(t, db.Close())
		cfg, err := pgx.ParseConfig(scoped)
		requirePendingRefreshOK(t, err)
		cfg.RuntimeParams["jit"] = "off"
		cfg.Tracer = tracers[0]
		db = stdlib.OpenDB(*cfg)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	dir := t.TempDir()
	f := pendingRefreshFixture{db: db, writer: curation.NewWriter(db, dir, nil), adminID: uuid.New(), rootID: uuid.New()}
	f.exec(t, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'curation-admin','test-only','admin')`, f.adminID)
	f.exec(t, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, f.rootID, dir)
	return f
}

func requirePendingRefreshOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f pendingRefreshFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	_, err := f.db.ExecContext(t.Context(), query, args...)
	requirePendingRefreshOK(t, err)
}

func (f pendingRefreshFixture) release(t *testing.T, title, artist string) (string, string) {
	t.Helper()
	release, group, medium, firstTrack := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.exec(t, `INSERT INTO release_groups(id) VALUES($1)`, group)
	f.exec(t, `INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
		VALUES($1,$2,$3,$4,$5,$1::uuid::text,$1::uuid::text,'ordinary_directory')`, release, group, title, artist, f.rootID)
	f.exec(t, `INSERT INTO media(id,release_id,position,title) VALUES($1,$2,1,'合成碟')`, medium, release)
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity)
		VALUES($1,$3,1,'曲1',$4,1,$5,$1::uuid::text || '.flac','present',now(),'physical',$1::uuid::text),
		      ($2,$3,2,'曲2',$4,1,$5,$2::uuid::text || '.flac','present',now(),'physical',$2::uuid::text)`,
		firstTrack, uuid.New(), medium, artist, f.rootID)
	f.refreshLayers(t, release)
	return release, firstTrack
}

func (f pendingRefreshFixture) refreshLayers(t *testing.T, release string) {
	t.Helper()
	tx, err := f.db.BeginTx(t.Context(), nil)
	requirePendingRefreshOK(t, err)
	defer tx.Rollback()
	requirePendingRefreshOK(t, governance.RefreshFieldLayers(t.Context(), tx, []string{release}))
	requirePendingRefreshOK(t, tx.Commit())
}

func (f pendingRefreshFixture) claim(t *testing.T, release, kind string) curation.PendingItem {
	t.Helper()
	ctx := t.Context()
	conversation, err := runtime.NewStore(f.db).CreateCurationConversation(ctx, f.adminID, "合成自动整理", "synthetic")
	requirePendingRefreshOK(t, err)
	if kind == "release_match" || kind == "recording_match" {
		// 还原规则 110 下已由模型会话领取的识别项。
		var id string
		requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `UPDATE curation_pending_items SET status='in_progress',
			conversation_id=$3,claimed_at=now(),updated_at=now(),next_attempt_at=NULL
			WHERE target_id=$1 AND kind=$2 AND status IN ('waiting_model','waiting_route') RETURNING id`, release, kind, conversation.ID).Scan(&id))
		item, err := f.writer.PendingItem(ctx, id)
		requirePendingRefreshOK(t, err)
		return item
	}
	items, err := f.writer.ClaimPendingItems(ctx, conversation.ID, time.Now(), 1)
	requirePendingRefreshOK(t, err)
	if len(items) != 1 || items[0].TargetID != release || items[0].Kind != kind ||
		items[0].Status != "in_progress" || items[0].ConversationID != conversation.ID || items[0].ClaimedAt == nil {
		t.Fatalf("会话 %s 应领取发行 %s 的 %s，得到 %+v", conversation.ID, release, kind, items)
	}
	return items[0]
}

func TestPostgreSQLCurationPendingUpsert(t *testing.T) {
	for _, tc := range []struct {
		name, status, digest, wantStatus string
		refresh                          bool
	}{
		{"in_progress", "in_progress", "new", "in_progress", true},
		{"waiting_model", "waiting_model", "new", "waiting_model", true},
		{"shelved_changed", "shelved", "new", "waiting_model", true},
		{"shelved_same", "shelved", "old", "shelved", false},
		{"分流后识别输入变化", "waiting_route", "new", "waiting_model", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPendingRefreshFixture(t)
			ctx := t.Context()
			release, _ := f.release(t, tc.name, "合成乐队")
			item := curation.PendingItem{
				TargetID: release, Kind: "release_match", RuleVersion: StoredRuleVersion, InputDigest: "old",
				Evidence: json.RawMessage(`{"title":"旧资料"}`), Candidates: json.RawMessage(`[{"title":"旧候选"}]`),
				Conflicts: json.RawMessage(`["search_only"]`),
			}
			requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, item))
			var id string
			if tc.status == "in_progress" {
				id = f.claim(t, release, item.Kind).ID
			} else {
				err := f.db.QueryRowContext(ctx, `SELECT id FROM curation_pending_items WHERE target_id=$1`, release).Scan(&id)
				requirePendingRefreshOK(t, err)
			}
			// 写入非零的重试字段与原因，确保刷新时能区分保留和清空。
			f.exec(t, `UPDATE curation_pending_items SET status=$2,route=CASE WHEN $2='waiting_route' THEN 'lookup' END,attempts=2,review_retries=1,
				next_attempt_at=now()+interval '1 hour',shelved_reason='unhandled',updated_at=now()-interval '1 day' WHERE id=$1`,
				id, tc.status)
			before, err := f.writer.PendingItem(ctx, id)
			requirePendingRefreshOK(t, err)

			item.InputDigest, item.RuleVersion = tc.digest, StoredRuleVersion+1
			item.Evidence = json.RawMessage(`{"title":"新资料"}`)
			if tc.name != "shelved_same" {
				item.Candidates = json.RawMessage(`[{"title":"新候选"}]`)
				item.Conflicts = json.RawMessage(`["disc_fuzzy"]`)
			}
			requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, item))
			got, err := f.writer.PendingItem(ctx, id)
			requirePendingRefreshOK(t, err)
			if !tc.refresh {
				if !reflect.DeepEqual(got, before) {
					t.Fatalf("待定项应保持原样，更新前 %+v，更新后 %+v", before, got)
				}
				return
			}

			if !got.UpdatedAt.After(before.UpdatedAt) {
				t.Errorf("待定项更新时间未推进，更新前 %v，更新后 %v", before.UpdatedAt, got.UpdatedAt)
			}
			for _, field := range []struct {
				name      string
				got, want json.RawMessage
			}{
				{"evidence", got.Evidence, item.Evidence},
				{"candidates", got.Candidates, item.Candidates},
				{"conflicts", got.Conflicts, item.Conflicts},
			} {
				var compact bytes.Buffer
				requirePendingRefreshOK(t, json.Compact(&compact, field.got))
				if !bytes.Equal(compact.Bytes(), field.want) {
					t.Errorf("%s = %s，期望 %s", field.name, field.got, field.want)
				}
			}
			want := before
			want.Status, want.InputDigest, want.RuleVersion, want.UpdatedAt = tc.wantStatus, item.InputDigest, item.RuleVersion, got.UpdatedAt
			want.Evidence, want.Candidates, want.Conflicts = got.Evidence, got.Candidates, got.Conflicts
			if tc.status != "in_progress" {
				want.ConversationID, want.ClaimedAt, want.ReviewRetries, want.ShelvedReason = "", nil, 0, nil
			}
			if tc.status == "shelved" {
				want.Attempts, want.NextAttemptAt = 0, nil
			}
			if tc.status == "waiting_route" {
				want.Route, want.NextAttemptAt = "", nil
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("刷新后的待定项为 %+v，期望 %+v", got, want)
			}
		})
	}
}

func TestPostgreSQLCurationModelPlanAfterClaimRefresh(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	_, remote := b3Album(2)
	remote.ID, remote.Group.ID, remote.Artists[0].ArtistID = uuid.New(), uuid.New(), uuid.New()
	for i := range remote.Media[0].Tracks {
		remote.Media[0].Tracks[i].ID, remote.Media[0].Tracks[i].RecordingID = uuid.New(), uuid.New()
	}
	finder := &b3MatchFinder{releases: map[string]sources.Release{remote.ID: remote}, search: []sources.Release{remote}}
	gate := curation.NewSources(f.db, curation.SourceRegistration{
		Declaration: musicbrainz.Declaration(), Releases: finder, Recordings: finder,
	})
	worker := NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, Options{})
	release, track := f.release(t, remote.Title, remote.Artists[0].Name)
	f.exec(t, `UPDATE curation_settings SET model='synthetic' WHERE id=1`)

	requirePendingRefreshOK(t, worker.walk(ctx, false, nil, false))
	before, err := curation.LoadWorkStates(ctx, f.db, "release", []string{release})
	requirePendingRefreshOK(t, err)
	if state := before[release]; state.Status != "unmatched" {
		t.Fatalf("初次判定状态为 %+v", state)
	}
	seed := func(state curation.WorkState) curation.PendingItem {
		t.Helper()
		requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, curation.PendingItem{
			TargetID: release, Kind: "release_match", RuleVersion: StoredRuleVersion,
			MatchRuleVersion: MatchRuleVersion, InputDigest: state.InputDigest, IdentityDigest: state.IdentityDigest,
			Evidence: jsonValue(map[string]string{"method": "search"}), Candidates: jsonValue(releaseCandidates("search", []sources.Release{remote})),
		}))
		return f.claim(t, release, "release_match")
	}
	claimed := seed(before[release])

	lyrics, err := f.writer.ApplyLyrics(ctx, curation.LyricsRequest{
		TrackID: track, Text: "合成的外部歌词", Source: curation.Source{Kind: "source", Provider: "lrclib"},
		ExternalID: "42", Key: uuid.New(), RequestID: "pending-refresh-lyrics",
	})
	requirePendingRefreshOK(t, err)
	if lyrics.OperationID == "" || lyrics.Skipped != "" {
		t.Fatalf("外部歌词写入结果为 %+v", lyrics)
	}
	requirePendingRefreshOK(t, worker.walk(ctx, false, nil, false))
	after, err := curation.LoadWorkStates(ctx, f.db, "release", []string{release})
	requirePendingRefreshOK(t, err)
	if prior, current := before[release], after[release]; current.Status != "unmatched" || current.InputDigest != prior.InputDigest ||
		current.IdentityDigest != prior.IdentityDigest || current.GapDigest != prior.GapDigest || current.FileDigest != prior.FileDigest ||
		current.Generation != prior.Generation || current.Attempts != prior.Attempts || finder.searches != 1 {
		t.Errorf("逐曲歌词写入后应保留原摘要和匹配次数，刷新前 %+v，刷新后 %+v，搜索 %d 次", prior, current, finder.searches)
	}
	resolved, err := f.writer.PendingItem(ctx, claimed.ID)
	requirePendingRefreshOK(t, err)
	if resolved.Status != "resolved" || resolved.Resolution == nil || *resolved.Resolution != "superseded" {
		t.Fatalf("页投影应以 superseded 结清旧识别项，实际 %+v", resolved)
	}
	items, err := f.writer.ClaimedItems(ctx, claimed.ConversationID)
	requirePendingRefreshOK(t, err)
	if len(items) != 0 {
		t.Fatalf("旧会话仍持有已结清项：%+v", items)
	}
	var open int
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM curation_pending_items
		WHERE target_id=$1 AND kind='release_match' AND status<>'resolved'`, release).Scan(&open))
	if open != 0 {
		t.Fatalf("页投影后仍有 %d 个未结清的识别项", open)
	}
	fresh := seed(after[release])
	if fresh.ID == claimed.ID || fresh.InputDigest != after[release].InputDigest || fresh.IdentityDigest != claimed.IdentityDigest {
		t.Fatalf("新领取项应与当前发行依据一致：%+v", fresh)
	}
	plan, err := NewModelMatcher(f.db, f.writer, gate).Plan(ctx, fresh, remote.ID)
	requirePendingRefreshOK(t, err)
	if plan.Target != remote.Title || len(plan.Changes) == 0 {
		t.Fatalf("新会话未生成发行 %q 的匹配预览，得到 %+v", remote.Title, plan)
	}
}

func TestPostgreSQLCurationExternalRuleUpgradePending(t *testing.T) {
	for _, scenario := range []string{"历史候选", "历史零候选", "可匹配的完整候选"} {
		t.Run(scenario, func(t *testing.T) {
			f := newShelvedPendingFixture(t, "release_match")
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
			f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.releaseID)
			f.refreshLayers(t, f.releaseID)
			f.finder.search = []sources.Release{f.remote}
			requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
			before := testQueueWorkState(t, f.worker, "release", f.releaseID)
			candidates := []Candidate{}
			if scenario != "历史零候选" {
				candidates = releaseCandidates("search", []sources.Release{f.remote})
			}
			old := MatchRuleVersion - 1
			requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, curation.PendingItem{
				TargetID: f.releaseID, Kind: "release_match", RuleVersion: StoredRuleVersion, MatchRuleVersion: old,
				InputDigest: before.InputDigest, IdentityDigest: before.IdentityDigest, Route: "select",
				Evidence:   jsonValue(map[string]any{"match_snapshot": MatchSnapshot{Version: 1, Method: "search", CandidateSetComplete: true}}),
				Candidates: jsonValue(candidates),
			}))
			pending := f.pending(t)
			f.exec(t, `UPDATE curation_work_states SET match_rule_version=$2 WHERE subject='release' AND target_id=$1`, f.releaseID, old)
			want := "unmatched"
			switch scenario {
			case "历史零候选":
				f.finder.search = nil
			case "可匹配的完整候选":
				f.remote.Complete = true
				f.finder.completePage = true
				f.finder.search = []sources.Release{f.remote}
				want = "matched"
			}
			requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
			after := testQueueWorkState(t, f.worker, "release", f.releaseID)
			if after.Status != want || after.MatchRuleVersion != MatchRuleVersion || after.RequeryMatchVersion != 0 ||
				after.Generation != before.Generation+1 || after.Attempts != before.Attempts+1 {
				t.Fatalf("补查应按新规则处理一次：之前 %+v，之后 %+v", before, after)
			}
			got := f.load(t, pending.ID)
			if got.Status != "resolved" || got.Resolution == nil || *got.Resolution != "superseded" ||
				!bytes.Equal(got.Candidates, pending.Candidates) {
				t.Fatalf("投影应结清原识别项并保留历史候选：%+v", got)
			}
			var count int
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM curation_pending_items
				WHERE target_id=$1 AND kind='release_match'`, f.releaseID).Scan(&count))
			if count != 1 {
				t.Fatalf("已有历史项之外生成了识别项：总数 %d", count)
			}
			searches := f.finder.searches
			if searches < 2 || len(f.finder.releaseReads) != 0 {
				t.Fatalf("应使用新查到的候选：搜索 %d，详情 %v", searches, f.finder.releaseReads)
			}
			requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
			if f.finder.searches != searches {
				t.Fatalf("后续重复补查：%d → %d", searches, f.finder.searches)
			}
		})
	}
}

func TestPostgreSQLCurationNoResultRuleUpgradeRound2(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	old, current := MatchRuleVersion-1, MatchRuleVersion
	for _, tc := range []struct {
		name, kind, code, route, want string
		version                       int16
	}{
		{"旧版空答识别", "release_match", "no_result", "select", "resolved", old},
		{"旧版空答资料查询", "recording_match", "no_result", "lookup", "resolved", old},
		{"旧版空答核对", "verify_name", "no_result", "", "waiting_model", old},
		{"相同版本", "verify_name", "no_result", "", "shelved", current},
		{"用量上限", "verify_name", "item_limit", "", "shelved", old},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release, _ := f.release(t, tc.name, "合成乐队")
			f.exec(t, `INSERT INTO curation_work_states(subject,target_id,rule_version,match_rule_version,input_digest,status,needs_work)
				VALUES('release',$1,$2,$2,'合成摘要','conflict',false)`, release, tc.version)
			requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, curation.PendingItem{
				TargetID: release, Kind: tc.kind, RuleVersion: tc.version, MatchRuleVersion: tc.version,
				InputDigest: "合成摘要", IdentityDigest: "合成身份", Evidence: json.RawMessage(`{}`), Route: tc.route,
			}))
			f.exec(t, `UPDATE curation_pending_items SET status='shelved',empty_count=3,attempts=2,review_retries=1,
				model_stop_code=$2,shelved_reason='合成原因',next_attempt_at=now()+interval '1 hour' WHERE target_id=$1`, release, tc.code)
			var id string
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT id FROM curation_pending_items WHERE target_id=$1`, release).Scan(&id))
			before, err := f.writer.PendingItem(ctx, id)
			requirePendingRefreshOK(t, err)
			f.exec(t, `UPDATE curation_model_state SET pause_kind='empty_replies',reason_code='empty_reply',
				streak_key='empty_reply',streak_items=ARRAY[$1::uuid] WHERE id`, id)
			reopen := func() curation.PendingItem {
				t.Helper()
				tx, err := f.db.BeginTx(ctx, nil)
				requirePendingRefreshOK(t, err)
				defer tx.Rollback()
				requirePendingRefreshOK(t, curation.ReopenNoResultItems(ctx, tx, []string{release}, current))
				requirePendingRefreshOK(t, tx.Commit())
				got, err := f.writer.PendingItem(ctx, id)
				requirePendingRefreshOK(t, err)
				return got
			}
			got := reopen()
			state, err := f.writer.ModelState(ctx)
			requirePendingRefreshOK(t, err)
			if tc.want == "shelved" {
				if state.Pause == nil || *state.Pause != "empty_replies" {
					t.Errorf("未重开搁置项时应保留空答暂停，实际 %+v", state)
				}
				if !reflect.DeepEqual(got, before) {
					t.Fatalf("搁置项应保持原样，之前 %+v，之后 %+v", before, got)
				}
				return
			}
			var streak int
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT cardinality(streak_items) FROM curation_model_state WHERE id`).Scan(&streak))
			if state.Pause != nil || streak != 0 {
				t.Errorf("重开引起暂停的项后应清除空答暂停与计数，实际 %+v，连续项数 %d", state, streak)
			}
			if tc.want == "resolved" {
				if got.Status != "resolved" || got.Resolution == nil || *got.Resolution != "superseded" || got.NextAttemptAt != nil {
					t.Fatalf("应结清旧识别项：%+v", got)
				}
				return
			}
			if got.Status != tc.want || got.Route != tc.route || got.MatchRuleVersion != current || got.RuleVersion != before.RuleVersion ||
				got.InputDigest != before.InputDigest || got.EmptyCount != 0 || got.Attempts != 0 ||
				got.ReviewRetries != 0 || got.NextAttemptAt != nil || got.ShelvedReason != nil {
				t.Fatalf("新版本应重开空答项并清除计数和退避，实际 %+v", got)
			}
			states, err := curation.LoadWorkStates(ctx, f.db, "release", []string{release})
			requirePendingRefreshOK(t, err)
			if state := states[release]; state.RequeryMatchVersion != 0 {
				t.Errorf("重开收尾项后发行仍无需重查，实际 %+v", state)
			}
			f.exec(t, `UPDATE curation_pending_items SET status='shelved',empty_count=3,model_stop_code='no_result' WHERE id=$1`, id)
			if again := reopen(); again.Status != "shelved" || again.EmptyCount != 3 {
				t.Errorf("同版本再次搁置后应保持搁置，实际 %+v", again)
			}
		})
	}
}
