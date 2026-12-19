package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const descriptionTitle = "潮线以北"
const descriptionItems = " FROM curation_pending_items WHERE kind IN ('release_description','artist_description')"

type descriptionFixture struct {
	*artistWebSearchFixture
	artist string
}

func newDescriptionFixture(t *testing.T) *descriptionFixture {
	t.Helper()
	return newDescriptionFixtureWithPages(t, descriptionPages)
}

func newDescriptionFixtureWithPages(t *testing.T, pages func(http.ResponseWriter, *http.Request) bool) *descriptionFixture {
	t.Helper()
	base := newControlledArtistWebSearch(t, pages)
	f := &descriptionFixture{artistWebSearchFixture: base}
	f.a, _ = insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: descriptionTitle, artist: webSearchArtistName, year: 2024, tracks: []string{"present"}})
	publishSearch(t, f.application)
	f.artist = f.artistID(t, webSearchArtistName)
	return f
}

func descriptionState(subject, id string) curation.WorkState {
	return curation.WorkState{Subject: subject, TargetID: id, RuleVersion: 1, InputDigest: "合成输入", Status: "done"}
}

func (f *schedulerFixture) enableDescriptions(t *testing.T) {
	t.Helper()
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{"description_enabled": true})
}

func (f *descriptionFixture) done(t *testing.T) {
	t.Helper()
	requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, descriptionState("album_description", f.a)))
	requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, descriptionState("artist_media", f.artist)))
}

func (f *descriptionFixture) start(t *testing.T) {
	t.Helper()
	f.enableDescriptions(t)
	f.done(t)
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1})
}

func (f *descriptionFixture) pending(t *testing.T, target string) string {
	t.Helper()
	return programString(t, f.application, `SELECT id FROM curation_pending_items WHERE kind=$1
 AND (target_id=$2 OR artist_id=$3) ORDER BY created_at DESC LIMIT 1`, target+"_description", f.a, f.artist)
}

func TestPostgreSQLDescriptionModelRegistration(t *testing.T) {
	f := newDescriptionFixture(t)
	f.enableDescriptions(t)
	app := f.application
	ctx := t.Context()
	tx, err := app.database.BeginTx(ctx, nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	releaseState, artistState := descriptionState("album_description", f.a), descriptionState("artist_media", f.artist)
	var n int
	for _, tc := range []struct {
		state  curation.WorkState
		status string
	}{
		{artistState, "try_later"},
		{artistState, "pending"},
		{releaseState, "try_later"},
	} {
		tc.state.Status = tc.status
		requireCurationOK(t, curation.SaveWorkState(ctx, tx, tc.state))
		requireCurationOK(t, tx.QueryRowContext(ctx, "SELECT count(*)"+descriptionItems).Scan(&n))
		if n != 0 {
			t.Fatalf("%s=%s 登记了 %d 项，期望 0 项", tc.state.Subject, tc.status, n)
		}
	}
	artistState.Status = "no_match"
	requireCurationOK(t, curation.SaveWorkState(ctx, tx, releaseState))
	requireCurationOK(t, curation.SaveWorkState(ctx, tx, artistState))
	requireCurationOK(t, tx.QueryRowContext(ctx, `SELECT count(*) FROM curation_pending_items WHERE status='waiting_model'
 AND ((kind='release_description' AND target_id=$1) OR (kind='artist_description' AND artist_id=$2))`, f.a, f.artist).Scan(&n))
	if n != 2 {
		t.Fatalf("album_description=done 和 artist_media=no_match 在事务内登记了 %d 项 waiting_model，期望 2 项", n)
	}
	requireCurationOK(t, tx.Rollback())
	b3RequireCount(t, app, 0, "SELECT count(*)"+descriptionItems)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_work_states WHERE status IN ('done','no_match') AND target_id IN ($1,$2)`, f.a, f.artist)
	requireCurationOK(t, curation.SaveWorkState(ctx, app.database, releaseState))
	requireCurationOK(t, curation.SaveWorkState(ctx, app.database, artistState))
	b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_pending_items p JOIN curation_work_states w
 ON w.target_id=coalesce(p.target_id,p.artist_id) AND w.subject=CASE p.kind WHEN 'artist_description' THEN 'artist_media' ELSE 'album_description' END
 WHERE p.kind IN ('release_description','artist_description') AND p.xmin=w.xmin AND p.status='waiting_model'
 AND p.artist_web_actor IS NULL AND p.artist_web_generation IS NULL AND p.artist_web_priority IS NULL AND NOT p.artist_web_suspended`)
	release, artist := f.pending(t, "release"), f.pending(t, "artist")
	before := f.item(t, release)
	mustExec(t, app, `UPDATE curation_pending_items SET status='shelved',shelved_reason='证据不足' WHERE id=$1`, release)
	f.done(t)
	if got := f.item(t, release); got.Status != "shelved" || got.InputDigest != before.InputDigest {
		t.Fatalf("相同摘要重开 %+v", got)
	}
	mustExec(t, app, "UPDATE releases SET title='更新后的专辑' WHERE id=$1", f.a)
	refreshFixtureLayers(t, app, f.a)
	f.done(t)
	if got := f.item(t, release); got.Status != "waiting_model" || got.InputDigest == before.InputDigest || got.ShelvedReason != nil {
		t.Fatalf("依据变化后未重开 %+v", got)
	}
	b3RequireCount(t, app, 2, "SELECT count(*)"+descriptionItems+` AND id IN ($1,$2) AND status='waiting_model' AND evidence::text LIKE '%更新后的专辑%'`, release, artist)
}

func TestPostgreSQLDescriptionModelCandidates(t *testing.T) {
	f := newDescriptionFixture(t)
	f.enable(t)
	f.enableDescriptions(t)
	app := f.application
	// 写入 done 前来了新的查询请求，落库后仍需重新处理。
	for _, s := range []curation.WorkState{descriptionState("album_description", f.a), descriptionState("artist_media", f.artist)} {
		s.Status = "pending"
		requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, s))
	}
	mustExec(t, app, `UPDATE curation_work_states SET manual_requested_at=now() WHERE target_id IN ($1,$2)`, f.a, f.artist)
	f.done(t)
	b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_work_states WHERE status='done' AND needs_work AND target_id IN ($1,$2)`, f.a, f.artist)
	b3RequireCount(t, app, 0, "SELECT count(*)"+descriptionItems)
	mustExec(t, app, `UPDATE curation_work_states SET manual_requested_at=NULL WHERE target_id IN ($1,$2)`, f.a, f.artist)
	for _, names := range [][2]string{{"未知专辑", webSearchArtistName}, {descriptionTitle, "Unknown Artist"}, {descriptionTitle, "Various Artists"}} {
		mustExec(t, app, "UPDATE releases SET title=$2,artist=$3 WHERE id=$1", f.a, names[0], names[1])
		refreshFixtureLayers(t, app, f.a)
		requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, descriptionState("album_description", f.a)))
		b3RequireCount(t, app, 0, "SELECT count(*)"+descriptionItems)
	}
	mustExec(t, app, "UPDATE releases SET title=$2,artist=$3 WHERE id=$1", f.a, descriptionTitle, webSearchArtistName)
	refreshFixtureLayers(t, app, f.a)
	track, _ := externalTrack(t, app, f.a)
	mustExec(t, app, "UPDATE tracks SET source_status='missing' WHERE id=$1", track)
	f.done(t)
	b3RequireCount(t, app, 0, "SELECT count(*)"+descriptionItems)
	mustExec(t, app, "UPDATE tracks SET source_status='present' WHERE id=$1", track)
	rev := readReleaseDescription(t, f.curationFixture).Revision
	requireDescriptionEdit(t, putDescription(t, app, &f.admin, f.a, uuid.New(), rev, "人工介绍"), f.a, "manual", rev+1)
	rev = readArtistMedia(t, app, &f.admin, f.artist).Revision
	requireArtistMediaEdit(t, artistMediaCommand(t, app, &f.admin, "PUT", f.artist, "/bio", uuid.New(), map[string]any{"expected_revision": rev, "text": "人工简介", "lang": "zh"}), f.artist, "", rev+1)
	f.done(t)
	b3RequireCount(t, app, 0, "SELECT count(*)"+descriptionItems)
	mustExec(t, app, "UPDATE users SET locale='en' WHERE id=$1", f.admin.id)
	requireCurationOK(t, f.writer.BackfillDescriptions(t.Context()))
	b3RequireCount(t, app, 2, "SELECT count(*)"+descriptionItems+" AND status='waiting_model' AND evidence->>'lang'='en' AND evidence->'existing'->>'source'='manual'")
}

func TestPostgreSQLDescriptionModelLocalInputs(t *testing.T) {
	f := &descriptionFixture{artistWebSearchFixture: newControlledArtistWebSearch(t, nil)}
	app := f.application
	// 专辑有六条曲目记录，缺失的那条不算本地曲目。
	f.a, _ = insertGroupedRelease(t, app, f.rootID, groupedRelease{title: descriptionTitle, artist: webSearchArtistName,
		tracks: []string{"present", "present", "missing", "present", "present", "present"}})
	mustExec(t, app, `UPDATE releases SET album_artist='甲 / 乙' WHERE id=$1`, f.a)
	refreshFixtureLayers(t, app, f.a)
	const otherTitle = "合成六曲专辑"
	other, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: otherTitle, artist: webSearchArtistName,
		tracks: []string{"present", "present", "present", "present", "present", "present"}})
	publishSearch(t, app)
	f.artist = f.artistID(t, webSearchArtistName)
	const existingText = "An existing English introduction."
	rev := readReleaseDescription(t, f.curationFixture).Revision
	requireDescriptionEdit(t, putDescriptionInLanguage(t, app, &f.admin, f.a, uuid.New(), rev, existingText, "en"), f.a, "manual", rev+1)
	f.enable(t)
	linkArtistMedia(t, app, f.artist, artistMediaMBID)
	const existingURL = "https://en.wikipedia.org/wiki/Fixture"
	applied, err := f.writer.ApplyArtistBio(t.Context(), curation.ArtistBioRequest{ArtistID: f.artist, MBID: artistMediaMBID, Key: uuid.New(),
		Bio: sources.ArtistBio{ID: existingURL, Lang: "en", Text: existingText, Attribution: sources.Attribution{Source: "wikipedia", SourceURL: existingURL}}})
	requireExternalApply(t, applied, err)
	f.enableWithSettings(t, map[string]any{"description_enabled": true, "model_concurrency": 1})
	for _, tc := range []struct {
		id, title, artist string
		artists, tracks   []string
		count             int
	}{
		{f.a, descriptionTitle, "甲 / 乙", []string{"甲", "乙"}, []string{descriptionTitle + " track 1", descriptionTitle + " track 2", descriptionTitle + " track 4", descriptionTitle + " track 5", descriptionTitle + " track 6"}, 5},
		{other, otherTitle, webSearchArtistName, []string{webSearchArtistName}, []string{}, 6},
	} {
		t.Run(tc.title, func(t *testing.T) {
			requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, descriptionState("album_description", tc.id)))
			q := f.next(t, false)
			id := programString(t, app, `SELECT id FROM curation_pending_items WHERE kind='release_description' AND target_id=$1`, tc.id)
			row := descriptionQuestion(t, q, id)
			for key, want := range map[string]any{"title": tc.title, "artist": tc.artist, "artists": tc.artists, "local_track_count": tc.count, "local_tracks": tc.tracks, "lang": "zh"} {
				requireDescriptionField(t, row, key, want)
			}
			if _, ok := row["track_count"]; ok {
				t.Error("专辑题面仍含 track_count")
			}
			evidence := make(map[string]json.RawMessage)
			requireCurationOK(t, json.Unmarshal(f.item(t, id).Evidence, &evidence))
			requireDescriptionField(t, evidence, "track_count", tc.count)
			requireDescriptionField(t, evidence, "lang", "zh")
			if tc.id == f.a {
				want := map[string]string{"lang": "en", "source": "manual", "text": existingText}
				requireDescriptionExisting(t, evidence["existing"], want)
				requireDescriptionExisting(t, row["existing_description"], want)
			} else if _, exists := row["existing_description"]; exists {
				t.Fatalf("没有另一种语言的介绍却生成了题面证据：%s", row["existing_description"])
			}
			q.tool(t, "shelve_pending_item", map[string]string{"item_id": id, "reason": "没有合成资料"})
			schedulerWait(t, "搁置测试专辑", func() bool { return f.item(t, id).Status == "shelved" })
		})
	}
	requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, descriptionState("artist_media", f.artist)))
	q := f.next(t, false)
	id := f.pending(t, "artist")
	row := descriptionQuestion(t, q, id)
	if _, ok := row["languages"]; ok {
		t.Errorf("艺人题面仍含 languages：%s", row["languages"])
	}
	requireDescriptionField(t, row, "name", webSearchArtistName)
	requireDescriptionField(t, row, "lang", "zh")
	evidence := make(map[string]json.RawMessage)
	requireCurationOK(t, json.Unmarshal(f.item(t, id).Evidence, &evidence))
	requireDescriptionField(t, evidence, "lang", "zh")
	want := map[string]string{"lang": "en", "source": "wikipedia", "source_url": existingURL}
	requireDescriptionExisting(t, evidence["existing"], want)
	requireDescriptionExisting(t, row["existing_description"], want)
	for _, key := range []string{"aliases", "albums", "known_links"} {
		requireDescriptionField(t, row, key, evidence[key])
	}
	f.shelve(t, q, id)
}

func requireDescriptionExisting(t *testing.T, raw json.RawMessage, want map[string]string) {
	t.Helper()
	var fields map[string]json.RawMessage
	requireCurationOK(t, json.Unmarshal(raw, &fields))
	if len(fields) != len(want) {
		t.Fatalf("已有介绍证据=%s，期望 %+v", raw, want)
	}
	for key, value := range want {
		requireDescriptionField(t, fields, key, value)
	}
}

func descriptionQuestion(t *testing.T, q schedulerRequest, id string) map[string]json.RawMessage {
	t.Helper()
	prompt := curationRulePrompt(t, q)
	_, body, opened := strings.Cut(prompt, `<roomusic-source type="curation_pending" trust="untrusted">`)
	body, _, closed := strings.Cut(body, "</roomusic-source>")
	if !opened || !closed {
		t.Fatalf("首条消息缺少整理项资料 %s", prompt)
	}
	var rows []map[string]json.RawMessage
	requireCurationOK(t, json.Unmarshal([]byte(body), &rows))
	if len(rows) != 1 || string(rows[0]["item_id"]) != fmt.Sprintf("%q", id) {
		t.Fatalf("期望收到单项 %s，模型消息 %s", id, prompt)
	}
	return rows[0]
}

func requireDescriptionField(t *testing.T, row map[string]json.RawMessage, key string, want any) {
	t.Helper()
	expected, err := json.Marshal(want)
	requireCurationOK(t, err)
	if string(row[key]) != string(expected) {
		t.Errorf("%s = %s，期望 %s", key, row[key], expected)
	}
}

func TestPostgreSQLDescriptionModelArtistFamily(t *testing.T) {
	base := newArtistWebSearchFixture(t, "", false, false, nil)
	base.configureMock(t)
	f := &descriptionFixture{artistWebSearchFixture: base}
	f.enableDescriptions(t)
	app := f.application
	f.addNamedRelease(t, webSearchArtistName)
	track := f.addRelease(t, "并入纸屿")
	mustExec(t, app, `INSERT INTO track_credits(track_id,role,name,position) VALUES($1,'composer','只作曲的合作者',1)`, track)
	f.addRelease(t, "已关联维基数据")
	publishSearch(t, app)
	f.artist = f.artistID(t, webSearchArtistName)
	alias, composer, wd := f.artistID(t, "并入纸屿"), f.artistID(t, "只作曲的合作者"), f.artistID(t, "已关联维基数据")
	merge := &artistMergeFixture{programFixture: &programFixture{curationFixture: f.curationFixture}}
	merge.manualMerge(t, f.artist, alias)
	linkArtistMedia(t, app, f.artist, artistMediaMBID)
	mustExec(t, app, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
 VALUES(gen_random_uuid(),'wikidata','artist',$1,'Q900005','artist_credit','certain')`, wd)

	for _, id := range []string{alias, composer, wd, f.artist} {
		requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, descriptionState("artist_media", id)))
	}
	b3RequireCount(t, app, 2, "SELECT count(*)"+descriptionItems)
	b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_pending_items WHERE kind='artist_description' AND artist_id IN ($1,$2)
 AND jsonb_array_length(evidence->'known_links')=1`, wd, f.artist)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE artist_id=$1 AND evidence->'albums' ? '沿岸合成专辑'`, f.artist)
}

func TestPostgreSQLDescriptionModelBackfill(t *testing.T) {
	f := newControlledArtistWebSearch(t, nil)
	app := f.application
	const count = 201
	for i := range count {
		f.addNamedRelease(t, fmt.Sprintf("补登艺人%03d", i))
	}
	publishSearch(t, app)
	noMatchArtist := f.artistID(t, "补登艺人000")
	mustExec(t, app, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
 SELECT 'artist_media',id,1,'存量',CASE WHEN id=$1 THEN 'no_match' ELSE 'done' END,false FROM artists WHERE initial_name LIKE '补登艺人%'
 UNION ALL SELECT 'album_description',id,1,'存量','done',false FROM releases WHERE title LIKE '合成专辑 补登艺人%'
 ON CONFLICT(subject,target_id) DO UPDATE SET status=EXCLUDED.status,needs_work=false`, noMatchArtist)
	b3RequireCount(t, app, 2*count-1, `SELECT count(*) FROM curation_work_states WHERE subject IN ('album_description','artist_media') AND status='done' AND NOT needs_work`)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_work_states WHERE subject='artist_media' AND target_id=$1 AND status='no_match' AND NOT needs_work`, noMatchArtist)
	b3RequireCount(t, app, 0, "SELECT count(*)"+descriptionItems)
	f.update(t, http.MethodPut, curationBase+"/sources/web_search", map[string]bool{"enabled": false})
	f.enableWithSettings(t, map[string]any{"description_enabled": true})
	schedulerWait(t, "启动时补登两类存量，包括 artist_media=no_match", func() bool { return countRows(t, app, "SELECT count(*)"+descriptionItems) == 2*count })
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE kind='artist_description' AND artist_id=$1 AND status='waiting_model'`, noMatchArtist)
	mustExec(t, app, `UPDATE curation_pending_items SET status='shelved',shelved_reason='无结果' WHERE id=(SELECT id FROM curation_pending_items WHERE kind='release_description' LIMIT 1)`)
	requireCurationOK(t, f.writer.BackfillDescriptions(t.Context()))
	b3RequireCount(t, app, count, `SELECT count(DISTINCT artist_id) FROM curation_pending_items WHERE kind='artist_description' AND status='waiting_model'`)
	b3RequireCount(t, app, count-1, `SELECT count(DISTINCT target_id) FROM curation_pending_items WHERE kind='release_description' AND status='waiting_model'`)
	b3RequireCount(t, app, 1, "SELECT count(*)"+descriptionItems+" AND status='shelved'")
	b3RequireCount(t, app, 2*count, "SELECT count(*)"+descriptionItems)
}

func TestPostgreSQLDescriptionModelBackfillReopensChangedShelvedItem(t *testing.T) {
	f := newDescriptionFixture(t)
	app := f.application
	f.enableDescriptions(t)
	f.done(t)
	release, artist := f.pending(t, "release"), f.pending(t, "artist")
	beforeRelease, beforeArtist := f.item(t, release), f.item(t, artist)
	const reason = "证据不足"
	mustExec(t, app, `UPDATE curation_pending_items SET status='shelved',shelved_reason=$3 WHERE id IN ($1,$2)`, release, artist, reason)
	ctx := t.Context()
	requireCurationOK(t, f.writer.BackfillDescriptions(ctx))
	b3RequireCount(t, app, 2, "SELECT count(*)"+descriptionItems+" AND status='shelved' AND shelved_reason=$1", reason)

	// 厂牌进入专辑摘要，艺人题面的专辑名保持不变。
	mustExec(t, app, `UPDATE releases SET label='合成新厂牌' WHERE id=$1`, f.a)
	refreshFixtureLayers(t, app, f.a)
	requireCurationOK(t, f.writer.BackfillDescriptions(ctx))
	if got := f.item(t, release); got.Status != "waiting_model" || got.InputDigest == beforeRelease.InputDigest || got.ShelvedReason != nil {
		t.Errorf("专辑摘要变化应原项重开，实际 %+v", got)
	}
	if got := f.item(t, artist); got.Status != "shelved" || got.InputDigest != beforeArtist.InputDigest || got.ShelvedReason == nil || *got.ShelvedReason != reason {
		t.Errorf("艺人摘要未变应保持搁置，实际 %+v", got)
	}
	b3RequireCount(t, app, 2, "SELECT count(*)"+descriptionItems)
}

func TestPostgreSQLDescriptionModelBackfillResetsUsageOnClaim(t *testing.T) {
	f := newDescriptionFixture(t)
	app, ctx := f.application, t.Context()
	f.enableDescriptions(t)
	requireCurationOK(t, curation.SaveWorkState(ctx, app.database, descriptionState("album_description", f.a)))
	id := f.pending(t, "release")
	before := f.item(t, id)
	type usage struct {
		toolCalls     int
		tokens        int64
		sourceRetries int
	}
	wantUsage := usage{toolCalls: 4, tokens: 750, sourceRetries: 2}
	mustExec(t, app, `UPDATE curation_pending_items SET status='shelved',shelved_reason='证据不足',
 item_tool_calls=$2,item_tokens=$3,source_retry_count=$4 WHERE id=$1`, id, wantUsage.toolCalls, wantUsage.tokens, wantUsage.sourceRetries)
	assertUsage := func(stage string, item curation.PendingItem, want usage) {
		t.Helper()
		got := usage{toolCalls: item.ItemToolCalls, tokens: item.ItemTokens, sourceRetries: item.SourceRetryCount}
		if got != want {
			t.Errorf("%s的计数为 %+v，期望 %+v", stage, got, want)
		}
	}

	requireCurationOK(t, f.writer.BackfillDescriptions(ctx))
	shelved := f.item(t, id)
	if shelved.Status != "shelved" || shelved.InputDigest != before.InputDigest {
		t.Fatalf("输入未变时应保持搁置与原摘要，实际状态 %s、摘要 %s", shelved.Status, shelved.InputDigest)
	}
	assertUsage("输入未变补登后", shelved, wantUsage)

	mustExec(t, app, `UPDATE releases SET label='合成新厂牌' WHERE id=$1`, f.a)
	refreshFixtureLayers(t, app, f.a)
	requireCurationOK(t, f.writer.BackfillDescriptions(ctx))
	reopened := f.item(t, id)
	if reopened.Status != "waiting_model" || reopened.InputDigest == before.InputDigest {
		t.Fatalf("输入变化时应以新摘要重开原项，实际状态 %s、摘要 %s", reopened.Status, reopened.InputDigest)
	}
	assertUsage("重开待领取时", reopened, wantUsage)

	conversation := modelConversation(t, f.curationFixture)
	claimed, err := f.writer.ClaimPreparedKind(ctx, conversation, f.clock.options().Now(), "description_model", []curation.PendingItem{reopened})
	requireCurationOK(t, err)
	if len(claimed) != 1 || claimed[0].ID != id || claimed[0].Status != "in_progress" {
		t.Fatalf("期望领取重开的待定项 %s，实际 %+v", id, claimed)
	}
	assertUsage("领取后返回项", claimed[0], usage{})
	assertUsage("领取后存库项", f.item(t, id), usage{})
}

const descriptionText = "纸屿在专辑《潮线以北》中用木吉他和潮汐的声音记录沿岸生活。"

func descriptionPages(w http.ResponseWriter, r *http.Request) bool {
	var body string
	switch r.URL.Path {
	case "/description/title":
		body = "这里仅介绍专辑《潮线以北》。"
	case "/description/both":
		body = descriptionText
	default:
		return false
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, "<html><body><p>"+body+"</p></body></html>")
	return true
}

func submitDescription(t *testing.T, q schedulerRequest, id string, urls ...string) []catalog.Citation {
	t.Helper()
	var refs []catalog.Citation
	for _, url := range urls {
		refs = append(refs, catalog.Citation{URL: url, Title: "合成名录"})
	}
	q.tool(t, "submit_description", map[string]any{"item_id": id, "text": descriptionText, "lang": "zh", "citations": refs})
	return refs
}

func (f *descriptionFixture) retry(t *testing.T, id, code string) schedulerRequest {
	t.Helper()
	q := f.next(t, false)
	p := f.item(t, id)
	got := programString(t, f.application, `SELECT coalesce(c.error_code,'') FROM steward_tool_calls c JOIN steward_messages m ON m.id=c.message_id
 WHERE m.conversation_id=$1 ORDER BY m.sequence DESC,c.position DESC LIMIT 1`, p.ConversationID)
	if p.Status != "in_progress" || got != code {
		t.Fatalf("核对失败应保留本项并返回 %s，状态 %s，工具记录 %s", code, p.Status, f.modelToolResults(t))
	}
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM operations o JOIN curation_pending_items p ON o.target_id=coalesce(p.target_id,p.artist_id) WHERE p.id=$1 AND o.operation_type IN ('artist_external_bio','release_external_description')`, id)
	return q
}

func (f *descriptionFixture) applied(t *testing.T, target, id string, refs []catalog.Citation) string {
	t.Helper()
	schedulerWait(t, "介绍写入并结清", func() bool {
		p := f.item(t, id)
		if p.Status == "shelved" {
			t.Fatalf("提交被搁置，工具记录 %s", f.modelToolResults(t))
		}
		return p.Status == "resolved"
	})
	table, field, kind, object := "release_external_descriptions", "description", "release_external_description", f.a
	detail := func() *catalog.ArtistBio { return readReleaseDescription(t, f.curationFixture).Description }
	if target == "artist" {
		table, field, kind, object = "artist_external_bios", "bio", "artist_external_bio", f.artist
		detail = func() *catalog.ArtistBio { return readArtistMedia(t, f.application, &f.admin, f.artist).Bio }
	} else {
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_external_descriptions WHERE release_id=$1 AND external_id='release'`, f.a)
	}
	got := detail()
	if got == nil || got.Source != "web_search" || catalog.MediaRank(got.Source) != 1 || got.SourceURL == nil || *got.SourceURL != refs[0].URL || got.Lang != "zh" || got.Text != descriptionText || !slices.Equal(got.Citations, refs) {
		t.Fatalf("介绍来源或引用错误 %+v", got)
	}
	// PostgreSQL 的 xmin 标识写入行版本的事务，用它核对资料、操作和结清同一次提交。
	return programString(t, f.application, `SELECT o.id FROM `+table+` m JOIN operations o ON o.id=m.operation_id
 JOIN curation_pending_items p ON p.id=$1 WHERE p.status='resolved' AND p.resolution='applied'
 AND p.xmin=m.xmin AND o.xmin=m.xmin AND o.target_id=$2 AND o.operation_type=$3 AND o.actor_id=$4
 AND o.after_state->$5::text->>'external_id'=$6 AND o.after_state->>'model'='test-main'
 AND m.source='web_search' AND `+catalog.MediaRankSQL+`=1`, id, object, kind, f.admin.id, field, target)
}

func TestPostgreSQLDescriptionModelCitationsAndUndo(t *testing.T) {
	f := newDescriptionFixture(t)
	both, title, coast := f.endpoint+"/description/both", f.endpoint+"/description/title", f.endpoint+"/searxng/artists/coast"
	f.start(t)
	release := f.pending(t, "release")
	q := f.next(t, false)
	requireDescriptionItem(t, q, release)
	var names []string
	for _, tool := range q.Tools {
		names = append(names, tool.Function.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"fetch_page", "shelve_pending_item", "submit_description", "web_search"}) {
		t.Fatalf("模型工具 %v", names)
	}
	q.tool(t, "web_search", map[string]string{"q": webSearchArtistName})
	f.next(t, false).tool(t, "fetch_page", map[string]string{"url": title})
	submitDescription(t, f.next(t, false), release, title, coast)
	q = f.retry(t, release, "no_evidence")
	q.tool(t, "fetch_page", map[string]string{"url": both})
	submitDescription(t, f.next(t, false), release, both, f.endpoint+"/description/unknown")
	q = f.retry(t, release, "invalid_citation")
	refs := submitDescription(t, q, release, both, coast)
	opRelease := f.applied(t, "release", release, refs)
	artist := f.pending(t, "artist")
	// 上一项的成功读取不能为下一项作证。
	submitDescription(t, f.next(t, false), artist, both)
	q = f.retry(t, artist, "invalid_citation")
	q.tool(t, "fetch_page", map[string]string{"url": "http://127.0.0.1/private"})
	q = f.retry(t, artist, "fetch_blocked_address")
	q.tool(t, "fetch_page", map[string]string{"url": title})
	submitDescription(t, f.next(t, false), artist, title)
	q = f.retry(t, artist, "no_evidence")
	q.tool(t, "web_search", map[string]string{"q": webSearchArtistName})
	refs = submitDescription(t, f.next(t, false), artist, coast)
	opArtist := f.applied(t, "artist", artist, refs)
	for _, row := range []struct{ target, id, subject, op string }{
		{"artist", f.artist, "artist_bio", opArtist}, {"release", f.a, "album_description", opRelease},
	} {
		undo := f.undo(t, row.op)["operation_id"].(string)
		curationCRequireMarker(t, f.curationFixture, row.target, row.id, row.subject, "web_search\x00"+row.target, undo, map[string]any{"source": "web_search", "external_id": row.target})
	}
	if readArtistMedia(t, f.application, &f.admin, f.artist).Bio != nil || readReleaseDescription(t, f.curationFixture).Description != nil {
		t.Fatal("撤销后仍显示模型介绍")
	}
	f.done(t)
	b3RequireCount(t, f.application, 2, "SELECT count(*)"+descriptionItems+" AND status='resolved'")
	b3RequireCount(t, f.application, 0, "SELECT count(*)"+descriptionItems+" AND status<>'resolved'")
}

func TestPostgreSQLDescriptionModelFetchPageCitation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prefix   int
		truncate bool
		reads    int32
	}{
		{"未截断", 0, false, 1},
		{"截断后重新抓取", 75_000, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const path = "/description/citation"
			var reads atomic.Int32
			f := newDescriptionFixtureWithPages(t, func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != path {
					return false
				}
				reads.Add(1)
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				io.WriteString(w, "<html><body><p>")
				io.WriteString(w, strings.Repeat("0", tc.prefix))
				io.WriteString(w, descriptionText+"</p></body></html>")
				return true
			})
			f.enableWithSettings(t, map[string]any{"description_enabled": true, "model_concurrency": 1})
			requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, descriptionState("album_description", f.a)))
			id, address := f.pending(t, "release"), f.endpoint+path
			q := f.next(t, false)
			requireDescriptionItem(t, q, id)
			conversation := f.item(t, id).ConversationID
			q.tool(t, "fetch_page", map[string]string{"url": address})
			q = f.retry(t, id, "")
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM steward_tool_calls c JOIN steward_messages m ON m.id=c.message_id
 WHERE m.conversation_id=$1 AND c.tool_name='fetch_page' AND c.status='succeeded' AND c.truncated=$2`, conversation, tc.truncate)
			if got := reads.Load(); got != 1 {
				t.Fatalf("提交前读页次数 = %d，期望 1", got)
			}
			refs := submitDescription(t, q, id, address)
			schedulerWait(t, "引用提交收到结果", func() bool {
				return countRows(t, f.application, `SELECT count(*) FROM steward_tool_calls c JOIN steward_messages m ON m.id=c.message_id
 WHERE m.conversation_id=$1 AND c.tool_name='submit_description' AND c.status<>'running'`, conversation) == 1
			})
			if got := f.item(t, id); got.Status != "resolved" || got.Resolution == nil || *got.Resolution != "applied" {
				code := programString(t, f.application, `SELECT coalesce(c.error_code,'') FROM steward_tool_calls c JOIN steward_messages m ON m.id=c.message_id
 WHERE m.conversation_id=$1 AND c.tool_name='submit_description'`, conversation)
				t.Fatalf("已读地址应可提交，状态 %s，错误码 %s，读页 %d 次", got.Status, code, reads.Load())
			}
			f.applied(t, "release", id, refs)
			if got := reads.Load(); got != tc.reads {
				t.Errorf("读页次数 = %d，期望 %d", got, tc.reads)
			}
		})
	}
}

func TestPostgreSQLDescriptionModelRejectsWrongLanguage(t *testing.T) {
	f := newDescriptionFixture(t)
	f.start(t)
	id, q := f.pending(t, "release"), f.next(t, false)
	requireDescriptionField(t, descriptionQuestion(t, q, id), "lang", "zh")
	url := f.endpoint + "/description/both"
	q.tool(t, "fetch_page", map[string]string{"url": url})
	q = f.next(t, false)
	q.tool(t, "submit_description", map[string]any{"item_id": id, "text": descriptionText, "lang": "en",
		"citations": []catalog.Citation{{URL: url, Title: "合成名录"}}})
	f.retry(t, id, string(tool.CodeInvalidInput))
	message := programString(t, f.application, `SELECT c.output->>'message' FROM steward_tool_calls c JOIN steward_messages m ON m.id=c.message_id
 WHERE m.conversation_id=$1 AND c.tool_name='submit_description' ORDER BY m.sequence DESC,c.position DESC LIMIT 1`, f.item(t, id).ConversationID)
	const want = "介绍语言必须与本项指定的 lang 一致"
	if message != want {
		t.Fatalf("语言不符的工具消息 = %q，期望 %q", message, want)
	}
}

func TestPostgreSQLDescriptionModelExistingCitation(t *testing.T) {
	const path = "/searxng/artists/coast"
	f := newDescriptionFixtureWithPages(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != path {
			return false
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, "<html><body><p>一段未提到专辑或艺人名字的合成网页正文。</p></body></html>")
		return true
	})
	app := f.application
	url := f.endpoint + path
	f.enable(t)
	f.enableDescriptions(t)
	linkDescriptionGroup(t, f.curationFixture, descriptionMBID)
	other := wikiDescriptionRequest(f.a)
	other.Description.Lang, other.Description.Text = "en", "English album notes."
	other.Description.ID, other.Description.SourceURL = url, url
	applied, err := f.writer.ApplyReleaseDescription(t.Context(), other)
	requireExternalApply(t, applied, err)
	requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, descriptionState("album_description", f.a)))
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1})
	id, q := f.pending(t, "release"), f.next(t, false)
	requireDescriptionExisting(t, descriptionQuestion(t, q, id)["existing_description"],
		map[string]string{"lang": "en", "source": "wikipedia", "source_url": url})
	q.tool(t, "web_search", map[string]string{"q": webSearchArtistName})
	submitDescription(t, f.next(t, false), id, url)
	q = f.next(t, false)
	conversation := f.item(t, id).ConversationID
	b3RequireCount(t, app, 1, `SELECT count(*) FROM steward_tool_calls c JOIN steward_messages m ON m.id=c.message_id
 WHERE m.conversation_id=$1 AND c.tool_name='submit_description' AND c.error_code='no_evidence'`, conversation)
	b3RequireCount(t, app, 0, "SELECT count(*) FROM release_external_descriptions WHERE release_id=$1 AND lang='zh'", f.a)
	q.tool(t, "fetch_page", map[string]string{"url": url})
	submitDescription(t, f.next(t, false), id, url)
	schedulerWait(t, "成功读取既有介绍的出处后通过名字核对", func() bool { return f.item(t, id).Status == "resolved" })
	requireMediaText(t, readReleaseDescription(t, f.curationFixture).Description, "zh", "web_search", descriptionText)
	requireMediaText(t, readReleaseDescriptionInLanguage(t, f.curationFixture, "en").Description, "en", "wikipedia", other.Description.Text)
	b3RequireCount(t, app, 1, "SELECT count(*) FROM curation_pending_items WHERE id=$1 AND resolution='applied'", id)
}

func TestPostgreSQLDescriptionModelReplacement(t *testing.T) {
	f := newDescriptionFixture(t)
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1, "description_enabled": false})
	linkDescriptionGroup(t, f.curationFixture, descriptionMBID)
	linkArtistMedia(t, f.application, f.artist, artistMediaMBID)
	f.done(t)
	url := f.endpoint + "/description/both"
	f.enableDescriptions(t)
	for _, target := range []string{"release", "artist"} {
		q := f.next(t, false)
		id := f.pending(t, target)
		requireDescriptionItem(t, q, id)
		q.tool(t, "fetch_page", map[string]string{"url": url})
		refs := submitDescription(t, f.next(t, false), id, url)
		f.applied(t, target, id, refs)
	}
	applyWikiDescription(t, f.curationFixture)
	_, err := f.writer.ApplyArtistBio(t.Context(), curation.ArtistBioRequest{ArtistID: f.artist, MBID: artistMediaMBID, Key: uuid.New(), Bio: sources.ArtistBio{ID: "artist-page", Lang: "zh", Text: "开放来源的艺人简介。", Attribution: sources.Attribution{Source: "theaudiodb", SourceURL: "https://www.theaudiodb.com/artist/12"}}})
	requireCurationOK(t, err)
	if d := readReleaseDescription(t, f.curationFixture).Description; d == nil || d.Source != "wikipedia" || d.Text != wikiDescriptionRequest(f.a).Description.Text {
		t.Fatalf("开放来源未替换发行介绍 %+v", d)
	}
	if d := readArtistMedia(t, f.application, &f.admin, f.artist).Bio; d == nil || d.Source != "theaudiodb" || d.Text != "开放来源的艺人简介。" {
		t.Fatalf("开放来源未替换艺人介绍 %+v", d)
	}
	f.done(t)
	b3RequireCount(t, f.application, 0, "SELECT count(*)"+descriptionItems+" AND status<>'resolved'")
}

func requireDescriptionItem(t *testing.T, q schedulerRequest, id string) {
	t.Helper()
	prompt := curationRulePrompt(t, q)
	if strings.Contains(prompt, `"remaining"`) || strings.Count(prompt, `"item_id"`) != 1 || !strings.Contains(prompt, id) || !strings.Contains(prompt, webSearchArtistName) || !strings.Contains(prompt, descriptionTitle) {
		t.Fatalf("介绍首条消息应仅含本项 %s 与艺人、专辑资料且不带额度 %s", id, prompt)
	}
}
