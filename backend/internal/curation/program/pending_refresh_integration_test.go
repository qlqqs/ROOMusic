package program

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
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

func newPendingRefreshFixture(t *testing.T) pendingRefreshFixture {
	t.Helper()
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "roomusic_test_"))
	requirePendingRefreshOK(t, err)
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
	return release, firstTrack
}

func (f pendingRefreshFixture) claim(t *testing.T, release, kind string) curation.PendingItem {
	t.Helper()
	ctx := t.Context()
	conversation, err := runtime.NewStore(f.db).CreateCurationConversation(ctx, f.adminID, "合成自动整理", "synthetic")
	requirePendingRefreshOK(t, err)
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
	claimed := f.claim(t, release, "release_match")
	before, err := curation.LoadWorkStates(ctx, f.db, "release", []string{release})
	requirePendingRefreshOK(t, err)
	if state := before[release]; state.Status != "unmatched" || state.InputDigest != claimed.InputDigest {
		t.Fatalf("初次判定状态为 %+v，领取的待定项为 %+v", state, claimed)
	}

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
	if state := after[release]; state.Status != "unmatched" || state.InputDigest == claimed.InputDigest ||
		state.GapDigest == before[release].GapDigest || state.IdentityDigest != before[release].IdentityDigest ||
		state.Generation != before[release].Generation+1 || state.Attempts != before[release].Attempts+1 || finder.searches != 2 {
		t.Errorf("完整证据变化应重新匹配，刷新前 %+v，刷新后 %+v，搜索 %d 次", before[release], state, finder.searches)
	}
	items, err := f.writer.ClaimedItems(ctx, claimed.ConversationID)
	requirePendingRefreshOK(t, err)
	if len(items) != 0 {
		t.Fatalf("旧会话仍持有已重判项：%+v", items)
	}
	fresh := f.claim(t, release, "release_match")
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
	for _, tc := range []struct {
		name           string
		withCandidates bool
	}{
		{"有保存候选时离线重判", true},
		{"零候选只登记和消费一次补查", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newShelvedPendingFixture(t, "release_match")
			f.exec(t, `UPDATE curation_settings SET model='synthetic' WHERE id=1`)
			ctx := t.Context()
			f.finder.search = []sources.Release{f.remote}
			requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
			pending := f.pending(t)
			requirePendingCandidates(t, pending, f.remote.ID)
			if !tc.withCandidates {
				// 101 曾把零候选交给模型。构造该历史行以验证离线升级与补查。
				f.exec(t, "UPDATE curation_pending_items SET candidates='[]',conflicts='[]',evidence=evidence-'match_snapshot',route=NULL WHERE id=$1", pending.ID)
				pending = f.pending(t)
				f.finder.search = nil
			}
			read := func() curation.WorkState {
				t.Helper()
				states, err := curation.LoadWorkStates(ctx, f.db, "release", []string{f.releaseID})
				requirePendingRefreshOK(t, err)
				return states[f.releaseID]
			}
			before := read()
			old := MatchRuleVersion - 1
			f.exec(t, "UPDATE curation_work_states SET match_rule_version=$2 WHERE subject='release' AND target_id=$1", f.releaseID, old)
			f.exec(t, "UPDATE curation_pending_items SET match_rule_version=$2 WHERE id=$1", pending.ID, old)
			// 离线维护先登记补查，完整工作队列会在同一轮排空中消费。
			evidence, err := catalog.LoadCurationEvidence(ctx, f.db, []string{f.releaseID})
			requirePendingRefreshOK(t, err)
			e := evidence[f.releaseID]
			state := read()
			deferred, offlineMatch, err := f.worker.prepareRelease(ctx, e, releaseInputs(e), &state)
			requirePendingRefreshOK(t, err)
			if !deferred || offlineMatch != nil {
				t.Fatalf("尚未定版的项应登记普通补查，得到 deferred=%t，离线结果 %+v", deferred, offlineMatch)
			}
			upgrade := read()
			if f.finder.searches != 1 || len(f.finder.releaseReads) != 0 || upgrade.MatchRuleVersion != MatchRuleVersion ||
				upgrade.Generation != before.Generation || upgrade.Attempts != before.Attempts || upgrade.Status != before.Status {
				t.Fatalf("外部规则升级轮应离线复核并保留原结论，之前 %+v，之后 %+v，搜索 %d 次，读取 %v",
					before, upgrade, f.finder.searches, f.finder.releaseReads)
			}
			got := f.pending(t)
			if got.ID != pending.ID || got.MatchRuleVersion != MatchRuleVersion || got.IdentityDigest != pending.IdentityDigest ||
				got.Status != pending.Status || !bytes.Equal(got.Candidates, pending.Candidates) {
				t.Errorf("升级应更新原待定项版本并保留证据，之前 %+v，之后 %+v", pending, got)
			}
			expectedSearches := 2
			if !tc.withCandidates {
				expectedSearches = 3
			}
			if upgrade.RequeryMatchVersion != MatchRuleVersion {
				t.Errorf("登记补查版本 %d，期望 %d", upgrade.RequeryMatchVersion, MatchRuleVersion)
			}
			requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
			after := read()
			if !tc.withCandidates {
				resolved := f.load(t, pending.ID)
				if after.Status != "unmatched" || resolved.Status != "waiting_model" || resolved.Route != "select" {
					t.Fatalf("历史零候选补查后应记为未匹配并交识别判断：状态 %+v，待定项 %+v", after, resolved)
				}
			}
			requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
			if f.finder.searches != expectedSearches || len(f.finder.releaseReads) != 0 {
				t.Errorf("后续轮累计搜索 %d 次，期望 %d 次，读取 %v", f.finder.searches, expectedSearches, f.finder.releaseReads)
			}
			if after.RequeryMatchVersion != 0 || after.Generation != before.Generation+1 ||
				after.Attempts != before.Attempts+1 || !reflect.DeepEqual(read(), after) {
				t.Errorf("补查后的状态应稳定，补查版本 %d，代次 %d -> %d，尝试 %d -> %d",
					after.RequeryMatchVersion, before.Generation, after.Generation, before.Attempts, after.Attempts)
			}
		})
	}
	t.Run("完整旧快照也按新规则查询", func(t *testing.T) {
		f := newShelvedPendingFixture(t, "release_match")
		f.exec(t, `UPDATE curation_settings SET model='synthetic' WHERE id=1`)
		ctx := t.Context()
		requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
		f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.releaseID)
		f.finder.search = []sources.Release{f.remote}
		requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
		pending := f.pending(t)
		f.remote.Complete = true
		count, offset := 1, 0
		snapshot := MatchSnapshot{Version: 1, Method: "search", Pages: []SearchPage{{
			PageInfo: curation.PageInfo{Count: &count, Offset: &offset, Limit: 100, Returned: 1, Complete: true},
			Kind:     "release", IDs: []string{f.remote.ID},
		}}}
		candidates := releaseCandidates("search", []sources.Release{f.remote})
		old := MatchRuleVersion - 1
		f.exec(t, `UPDATE curation_pending_items SET match_rule_version=$2,candidates=$3,conflicts='[]',
 evidence=jsonb_set(evidence,'{match_snapshot}',$4::jsonb) WHERE id=$1`, pending.ID, old, jsonValue(candidates), jsonValue(snapshot))
		f.exec(t, `UPDATE curation_work_states SET match_rule_version=$2 WHERE subject='release' AND target_id=$1`, f.releaseID, old)
		f.finder.completePage = true
		f.finder.search = []sources.Release{f.remote}
		requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
		requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
		states, err := curation.LoadWorkStates(ctx, f.db, "release", []string{f.releaseID})
		requirePendingRefreshOK(t, err)
		state := states[f.releaseID]
		if state.Status != "matched" || state.MatchRuleVersion != MatchRuleVersion || f.finder.searches != 2 ||
			len(f.finder.releaseReads) != 0 || f.finder.recordingSearches != 0 || len(f.finder.recordingReads) != 0 {
			t.Fatalf("按新规则补查应使用本次取得的完整版本：状态 %+v，调用 %+v", state, f.finder)
		}
		got := f.load(t, pending.ID)
		if got.Status != "resolved" || got.Resolution == nil || *got.Resolution != "program_matched" {
			t.Fatalf("离线定版后原待定项没有结清：%+v", got)
		}
		var linked string
		requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT external_id FROM external_links WHERE object_type='release' AND object_id=$1`, f.releaseID).Scan(&linked))
		if linked != f.remote.ID {
			t.Fatalf("离线写入版本 %s，期望 %s", linked, f.remote.ID)
		}
	})
}

func TestPostgreSQLCurationNoResultRuleUpgradeRound2(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	old, current := MatchRuleVersion-1, MatchRuleVersion
	for _, tc := range []struct {
		name, code, route, want string
		version                 int16
	}{
		{"旧版空答识别", "no_result", "select", "waiting_model", old},
		{"旧版空答资料查询", "no_result", "lookup", "waiting_route", old},
		{"相同版本", "no_result", "select", "shelved", current},
		{"用量上限", "item_limit", "select", "shelved", old},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release, _ := f.release(t, tc.name, "合成乐队")
			f.exec(t, `INSERT INTO curation_work_states(subject,target_id,rule_version,match_rule_version,input_digest,status,needs_work)
				VALUES('release',$1,$2,$2,'合成摘要','conflict',false)`, release, tc.version)
			requirePendingRefreshOK(t, curation.UpsertPendingItem(ctx, f.db, curation.PendingItem{
				TargetID: release, Kind: "release_match", RuleVersion: tc.version, MatchRuleVersion: tc.version,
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
			if got.Status != tc.want || got.Route != tc.route || got.MatchRuleVersion != current || got.RuleVersion != current ||
				got.InputDigest != before.InputDigest || got.EmptyCount != 0 || got.Attempts != 0 ||
				got.ReviewRetries != 0 || got.NextAttemptAt != nil || got.ShelvedReason != nil {
				t.Fatalf("新版本应重开空答项并清除计数和退避，实际 %+v", got)
			}
			states, err := curation.LoadWorkStates(ctx, f.db, "release", []string{release})
			requirePendingRefreshOK(t, err)
			if state := states[release]; state.RequeryMatchVersion != current {
				t.Errorf("重开的识别项应触发程序重查，实际 %+v", state)
			}
			f.exec(t, `UPDATE curation_pending_items SET status='shelved',empty_count=3,model_stop_code='no_result' WHERE id=$1`, id)
			if again := reopen(); again.Status != "shelved" || again.EmptyCount != 3 {
				t.Errorf("同版本再次搁置后应保持搁置，实际 %+v", again)
			}
		})
	}
}
