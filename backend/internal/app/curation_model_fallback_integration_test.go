package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

type testLookupGate struct{ ready atomic.Bool }

func (g *testLookupGate) LookupTierReady(context.Context, string, time.Time) (bool, error) {
	return g.ready.Load(), nil
}
func (*testLookupGate) PreparationContext(ctx context.Context) context.Context { return ctx }

func modelRouteFixture(t *testing.T, f *schedulerFixture, item curation.PendingItem, route string) curation.PendingItem {
	t.Helper()
	app := f.application
	evidence, err := catalog.LoadCurationEvidence(t.Context(), app.database, []string{item.TargetID}, f.writer.ArtworkExists)
	requireCurationOK(t, err)
	digest := curation.ReleaseIdentityDigest(evidence[item.TargetID])
	requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, curation.WorkState{
		Subject: "release", TargetID: item.TargetID, Status: "conflict",
		RuleVersion: program.StoredRuleVersion, MatchRuleVersion: program.MatchRuleVersion, LocalRuleVersion: program.LocalRuleVersion,
		InputDigest: item.InputDigest, IdentityDigest: digest, FileDigest: evidence[item.TargetID].FileDigest,
		GapDigest: program.GapDigest(evidence[item.TargetID]), Result: []byte(`{}`),
	}))
	mustExec(t, app, `UPDATE curation_pending_items SET identity_digest=$2,route=NULLIF($3,''),status=CASE WHEN $3='' THEN 'waiting_model' ELSE 'waiting_route' END WHERE id=$1`, item.ID, digest, route)
	return f.item(t, item.ID)
}

func modelWaitResolution(t *testing.T, f *schedulerFixture, id, want string) {
	t.Helper()
	schedulerWait(t, "模型项结案", func() bool { return f.item(t, id).Status == "resolved" })
	got := f.item(t, id)
	if got.Resolution == nil || *got.Resolution != want {
		t.Fatalf("期望结论 %s，实际 %+v", want, got)
	}
}

func TestPostgreSQL整理迁移旧待办为可采纳建议(t *testing.T) {
	f := newSchedulerFixture(t)
	ctx := t.Context()
	conversation := modelConversation(t, f.curationFixture)
	item := modelClaim(t, f.curationFixture, conversation, f.pending(t, f.a))
	input, err := json.Marshal(schedulerCorrection(f.a, 1, "edition", setChange("旧建议的版本")))
	requireCurationOK(t, err)
	id, err := f.writer.CreateException(ctx, curation.ModelException{
		PendingItemID: item.ID, PlanItemID: uuid.New(), ConversationID: &conversation, Tool: "correct_release", Provider: "test-main",
		Input: input, Preview: []byte(`{"changes":[{"field":"edition","before":null,"after":"旧建议的版本"}]}`),
		Review: curation.ExceptionReview{ID: uuid.New(), Model: "test-review", Source: "model", Decision: "needs_human_confirmation", Reasons: []string{"旧建议"}},
	})
	requireCurationOK(t, err)
	runMigration := func(file string) {
		t.Helper()
		raw, err := migrations.Files.ReadFile(file)
		requireCurationOK(t, err)
		mustExec(t, f.application, string(raw))
	}
	down, err := fs.Glob(migrations.Files, "*.down.sql")
	requireCurationOK(t, err)
	down = slices.DeleteFunc(down, func(file string) bool { return file[:4] < "0091" })
	for _, file := range slices.Backward(down) {
		runMigration(file)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='waiting_human'`, item.ID)
	// 0091 把旧待办转为可采纳的建议；0106 收起已经退出产品的未采纳建议。
	runMigration(strings.TrimSuffix(down[0], ".down.sql") + ".sql")
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items
		WHERE id=$1 AND status='resolved' AND resolution='suggestion_recorded'`, item.ID)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_model_exceptions
		WHERE id=$1 AND status='open' AND reason_code='review_uncertain'
		AND review_id IS NOT NULL AND review_decision='needs_human_confirmation' AND suggestion_key=plan_item_id`, id)
	for _, file := range down[1:] {
		runMigration(strings.TrimSuffix(file, ".down.sql") + ".sql")
	}
	modelWaitResolution(t, f, item.ID, "suggestion_recorded")
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_model_exceptions WHERE id=$1`, id)
	if p := f.progress(t); p.Items.WaitingHuman != 0 {
		t.Fatalf("迁移后仍有人工待办 %+v", p.Items)
	}
	requireAPIError(t, f.decide(t, &f.admin, id, "accept"), 404, "not_found")
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_effective WHERE id=$1 AND edition='旧建议的版本'`, f.a)
}

func queueModelVerification(t *testing.T, f *schedulerFixture, kind string, v curation.VerificationCandidate) string {
	t.Helper()
	ctx := t.Context()
	db := f.application.database
	e, err := catalog.LoadCurationEvidence(ctx, db, []string{v.ReleaseID}, f.writer.ArtworkExists)
	requireCurationOK(t, err)
	tx, err := db.BeginTx(ctx, nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	requireCurationOK(t, curation.QueueVerification(ctx, tx, kind, program.IdentityDigest(e[v.ReleaseID]), v))
	requireCurationOK(t, tx.Commit())
	return programString(t, f.application, `SELECT id FROM curation_pending_items WHERE kind=$1 AND target_id=$2 AND evidence->>'field'=$3 AND evidence->>'before'=$4`, kind, v.ReleaseID, v.Field, v.Before)
}

func (q schedulerRequest) answerItems(t *testing.T, rows ...any) {
	t.Helper()
	if len(q.Tools) != 0 {
		t.Fatalf("结构化判断请求附带工具 %+v", q.Tools)
	}
	raw, err := json.Marshal(map[string]any{"items": rows})
	requireCurationOK(t, err)
	q.reply <- q.frame(t, map[string]string{"content": string(raw)}, "stop")
}

func configureModelWeb(t *testing.T, f *schedulerFixture) {
	t.Helper()
	f.update(t, "PUT", stewardBase+"/settings", map[string]any{"search_source": "searxng", "searxng_url": f.endpoint + "/searxng"})
}

func TestPostgreSQL整理无佐证主张先联网再留建议(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	configureModelWeb(t, f)
	item := f.verification(t, f.a)
	f.enable(t)
	q := f.next(t, false)
	q.keepName(t, item.ID, "本地和候选资料均无佐证")
	modelWaitResolution(t, f, item.ID, "kept")
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM steward_tool_calls WHERE tool_name IN ('web_search','fetch_page')`)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_model_exceptions WHERE pending_item_id=$1`, item.ID)
	requireCurationRuleRequestCount(t, f, 1)
}

func TestPostgreSQL整理模型记忆的事实只留建议(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	configureModelWeb(t, f)
	item := f.verification(t, f.a)
	f.enable(t)
	f.next(t, false).answerItems(t, map[string]any{"item_id": item.ID, "verdict": "keep", "reason": "记忆中的厂牌无法在本地核实", "fact": map[string]string{"field": "label", "value": "合成厂牌"}})
	schedulerWait(t, "答复处理完成", func() bool { return f.item(t, item.ID).Status != "in_progress" })
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1`, f.a)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_model_exceptions WHERE pending_item_id=$1`, item.ID)
	requireCurationRuleRequestCount(t, f, 1)
}

func TestPostgreSQL整理联网额度与单项额度(t *testing.T) {
	f := newControlledArtistWebSearch(t, nil)
	artist := f.addArtist(t, "共享日额的艺人")
	item := f.startArtist(t, artist)
	q := f.next(t, false)
	f.enableWithSettings(t, map[string]any{"daily_token_limit": 20, "model_concurrency": 1})
	offline := f.verification(t, f.a)
	q.tool(t, "shelve_pending_item", map[string]string{"item_id": item.ID, "reason": "没有可靠身份候选"})
	f.waitArtistResolution(t, item.ID, "no_result")
	p := f.progress(t)
	if p.State != "limit_reached" || p.Today.InputTokens+p.Today.OutputTokens != 20 || f.item(t, offline.ID).Status != "waiting_model" {
		t.Fatalf("艺人已用额度后整理仍应留队：%+v", p)
	}
	status := f.status(t, artist, "none", 0)
	if status.Usage.TokenLimit != 50000 || status.Usage.ToolCallLimit != 10 {
		t.Fatalf("艺人单项额度 %+v", status.Usage)
	}
}

func TestPostgreSQL整理专辑名字只纠正有佐证的错字(t *testing.T) {
	for _, tc := range []struct {
		name, local, remote, verdict, corrected string
		legacy                                  bool
	}{
		{"错字", "合成正试专辑", "合成正式专辑", "typo", "合成正式专辑", false},
		{"只换日文错字", "沙雪―リムルル―", "紗雪 —リムルル—", "typo", "紗雪―リムルル―", false},
		{"补前缀保留本地大小写", "Samurai Spirits Arrange Sound Trax", "侍魂 SAMURAI SPIRITS ARRANGE SOUND TRAX", "typo", "侍魂 Samurai Spirits Arrange Sound Trax", false},
		{"合成校验失败用外部原文", "CoastXetters!", "COAST Letters?", "typo", "COAST Letters?", false},
		{"旧版未决项", "巌蛇羅―ガンダラ―", "巌陀羅 —ガンダラ—", "typo", "巌陀羅―ガンダラ―", true},
		{"繁简", "合成正式專輯", "合成正式专辑", "", "", false},
		{"大小写", "COAST LETTERS", "Coast Letters", "", "", false},
		{"标点", "海岸：来信", "海岸 来信", "", "", false},
		{"外部特殊写法", "海岸的来信", "海岸来信", "keep", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			artist := metricArtist{ID: uuid.New(), Name: "甲艺人"}
			sample := cMatchAlbum(tc.remote, artist.Name, 5, artist.ID)
			sample.External.Artists = []metricArtist{artist}
			remote := sample.External.Releases[0]
			f := newSchedulerFixtureWithSources(t, nil, liveGapsSource(t, sample))
			target, tracks := liveGapsLocal(t, f, sample, tc.local)
			refreshFixtureLayers(t, f.application, target)
			f.enable(t)
			links := []curation.LinkIntent{curationCLink("release", target, remote.ID)}
			for i, track := range tracks {
				links = append(links, curationCLink("track", track, remote.Tracks[i].ID))
			}
			link := curationCApplyLinks(t, f.curationFixture, curationCLinkRequest(target, "", links...))
			evidence, err := f.writer.LoadCurationEvidence(t.Context(), []string{target})
			requireCurationOK(t, err)
			tx, err := f.application.database.BeginTx(t.Context(), nil)
			requireCurationOK(t, err)
			defer tx.Rollback()
			requireCurationOK(t, curation.QueueVerification(t.Context(), tx, "verify_name", program.IdentityDigest(evidence[target]), curation.VerificationCandidate{ReleaseID: target, Field: "title", Before: tc.local, After: tc.remote, Structure: true, ExternalID: remote.ID, ExternalValue: tc.remote, OperationID: link.OperationID}))
			requireCurationOK(t, tx.Commit())
			if tc.verdict != "" {
				verify := programString(t, f.application, `SELECT id FROM curation_pending_items WHERE target_id=$1 AND kind='verify_name'`, target)
				if tc.corrected != "" {
					b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1
						AND rule_version=3 AND evidence->>'after'=$2 AND evidence->>'external_value'=$3`, verify, tc.corrected, tc.remote)
				}
				if tc.legacy {
					mustExec(t, f.application, `UPDATE curation_pending_items SET rule_version=2,
						evidence=evidence||jsonb_build_object('after',$2::text) WHERE id=$1`, verify, tc.remote)
				}
				f.configure(t, &f.admin)
				answer := curation.VerificationInput{ItemID: verify, Verdict: tc.verdict, Reason: "核对来源的标题和曲目"}
				reply := func(request schedulerRequest) {
					t.Helper()
					if tc.corrected != "" {
						items, found, err := metricsPendingItems(curationRulePrompt(t, request))
						requireCurationOK(t, err)
						if !found || len(items) != 1 || items[0].ID != verify {
							t.Fatalf("模型题面缺少核对项 %s：%+v", verify, items)
						}
						if got := items[0].Evidence.After; got != tc.corrected {
							t.Errorf("模型题面的改后值 = %q，期望 %q", got, tc.corrected)
						}
					}
					request.answerItems(t, answer)
				}
				first := f.next(t, false)
				conversation := f.item(t, verify).ConversationID
				reply(first)
				if tc.legacy {
					schedulerWait(t, "旧版核对项结案或重排", func() bool {
						item := f.item(t, verify)
						return item.Status == "resolved" || item.ConversationID != conversation
					})
					if f.item(t, verify).Status != "resolved" {
						reply(f.next(t, false))
					}
				}
				if tc.verdict == "typo" {
					modelWaitResolution(t, f, verify, "model_verified")
					b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items
						WHERE id=$1 AND evidence->>'after'=$2 AND evidence->>'external_value'=$3`, verify, tc.corrected, tc.remote)
					b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective e JOIN releases r ON r.id=e.id
						WHERE r.id=$1 AND r.title=$2 AND e.title=$3`, target, tc.local, tc.corrected)
					b3RequireCount(t, f.application, 1, `SELECT count(*) FROM catalog_automatic_values
						WHERE release_id=$1 AND track_id IS NULL AND field='title' AND model AND shown
						AND writer_level=$2 AND text_value=$3`, target, catalog.LevelModelReference, tc.corrected)
					var correction governance.CorrectionState
					getJSON(t, f.application, &f.admin, "/api/v1/releases/"+target+"/corrections", &correction)
					var op string
					for _, field := range correction.Fields {
						if field.Field == "title" && field.ScanValue == tc.local && field.EffectiveValue == tc.corrected && field.Auto != nil && field.Auto.Value == tc.corrected {
							op = field.Auto.OperationID
							break
						}
					}
					if op == "" {
						t.Fatalf("修正接口应保留扫描标题并显示可撤销的模型修正值：%+v", correction.Fields)
					}
					f.undo(t, op)
				} else {
					modelWaitResolution(t, f, verify, "kept")
					b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_model_exceptions WHERE pending_item_id=$1`, verify)
				}
			} else {
				b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_pending_items WHERE target_id=$1 AND kind='verify_name' AND evidence->>'field'='title'`, target)
			}
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title=$2`, target, tc.local)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND field='title'`, target)
		})
	}
}

func TestPostgreSQL整理无佐证不合并艺人与发行(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	seed := artistSamples{t: t, app: f.application}
	seed.identity(1, "甲艺人")
	seed.identity(2, "乙艺人")
	artist := queueModelVerification(t, f, "verify_artist_merge", curation.VerificationCandidate{
		ReleaseID: f.a, Field: "artist", Before: "甲艺人", After: "乙艺人", ArtistA: seed.id(1), ArtistB: seed.id(2),
	})
	f.enable(t)
	f.next(t, false).answerItems(t, curation.VerificationInput{ItemID: artist, Verdict: "same", Reason: "模型猜测是别名"})
	modelWaitResolution(t, f, artist, "kept")
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_model_exceptions WHERE pending_item_id=$1`, artist)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM operations WHERE operation_type='artist_merge'`)

	item := modelPending(t, f.curationFixture, f.a, "release_merge", "假定的发行对应")
	raw, err := json.Marshal([]curation.MergeCandidate{{ReleaseID: f.b, Title: "Album B", DiscCount: 1, TrackCount: 1}})
	requireCurationOK(t, err)
	mustExec(t, f.application, `UPDATE curation_pending_items SET candidates=$2 WHERE id=$1`, item.ID, raw)
	f.next(t, false).answerItems(t, map[string]string{"item_id": item.ID, "verdict": "merge", "reason": "模型猜测发行相同"})
	schedulerWait(t, "程序拒绝无佐证合并", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM steward_tool_calls WHERE tool_name='merge_releases' AND status='failed'`) > 0
	})
	f.pause(t)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM operations WHERE operation_type='release_auto_merge'`)
}

func TestPostgreSQL整理同曲并列署名否决艺人合并(t *testing.T) {
	f := newArtistMergeFixture(t)
	f.seedEvidence(t)
	// 在一首曲目同一层保留两个不同位置，外部同一 MBID 也不能授权合并。
	mustExec(t, f.application, `INSERT INTO artist_credits(id,track_id,role,name_id,position,layer)
		SELECT gen_random_uuid(),$1,'track_artist',n.id,2,'scan' FROM artist_names n JOIN artist_name_keys k ON k.id=n.key_id
		WHERE k.initial_artist_id=$2 AND n.spelling='Artist A'`, f.track, f.primary)
	f.assertCount(t, 2, `SELECT count(DISTINCT c.position) FROM artist_credits c JOIN artist_names n ON n.id=c.name_id
		JOIN artist_name_keys k ON k.id=n.key_id WHERE c.track_id=$1 AND c.role='track_artist' AND c.layer='scan'
		AND k.initial_artist_id IN ($2,$3)`, f.track, f.primary, f.alias)
	_, err := f.writer.MergeArtists(t.Context(), f.mergeRequest(t, f.primary, f.alias))
	curationCRequireProblem(t, err, 409, "no_strong_evidence")
	if !strings.Contains(err.Error(), "并列署名") {
		t.Fatalf("合并拒绝原因 %v", err)
	}
	f.assertCount(t, 0, `SELECT count(*) FROM operations WHERE operation_type='artist_merge'`)
}

func TestPostgreSQL整理同位库内署名经审查可合并(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	seed := artistSamples{t: t, app: f.application}
	seed.identity(1, "甲乐团")
	seed.identity(2, "旧称乐团")
	release, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{
		title: "合成专辑", artist: "甲乐团", tracks: []string{"present", "present"},
	})
	mustExec(t, f.application, `UPDATE tracks SET artist=CASE position WHEN 1 THEN '甲乐团' ELSE '旧称乐团' END
		WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release)
	publishSearch(t, f.application)
	external := uuid.New()
	f.enable(t)
	curationCApplyLinks(t, f.curationFixture, artistLinkRequest(release, seed.id(1), external))
	item := queueModelVerification(t, f, "verify_artist_merge", curation.VerificationCandidate{
		ExternalID: external, ReleaseID: release, Field: "artist_merge", Before: "甲乐团", After: "旧称乐团", ArtistA: seed.id(1), ArtistB: seed.id(2),
	})
	f.enable(t)
	f.next(t, false).answerItems(t, curation.VerificationInput{ItemID: item, Verdict: "same", Reason: "同一发行相邻曲目的同位署名"})
	modelWaitResolution(t, f, item, "model_verified")
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM operations WHERE operation_type='artist_merge' AND origin->>'review_id' IS NULL`)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM external_links WHERE object_type='artist' AND external_id=$1`, external)
}

func TestPostgreSQL整理同位外部署名经审查建立对应(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	id, artistID, externalArtist := queueSchedulerCreditVerification(t, f)
	f.next(t, false).answerItems(t, curation.VerificationInput{ItemID: id, Verdict: "same", Reason: "核对发行同位署名"})
	modelWaitResolution(t, f, id, "model_verified")
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM external_links WHERE object_type='artist'
		AND object_id=$1 AND external_id=$2 AND method='model_identity'`, artistID, externalArtist)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_artist_credit_proposals WHERE id=$1 AND status='accepted'`, id)
}

func queueSchedulerCreditVerification(t *testing.T, f *schedulerFixture) (id, artistID, externalArtist string) {
	t.Helper()
	publishSearch(t, f.application)
	ctx := t.Context()
	db := f.application.database
	credits, err := catalog.LoadCurationArtistCredits(ctx, db, f.a)
	requireCurationOK(t, err)
	if len(credits.ReleaseArtists) != 1 {
		t.Fatalf("发行署名夹具 %+v", credits.ReleaseArtists)
	}
	local := credits.ReleaseArtists[0]
	externalArtist, externalRelease := uuid.New(), uuid.New()
	f.enable(t)
	curationCApplyLinks(t, f.curationFixture, curationCLinkRequest(f.a, "", curationCLink("release", f.a, externalRelease)))
	evidence, err := catalog.LoadCurationEvidence(ctx, db, []string{f.a}, f.writer.ArtworkExists)
	requireCurationOK(t, err)
	digest := program.IdentityDigest(evidence[f.a])
	requireCurationOK(t, curation.SaveWorkState(ctx, db, curation.WorkState{
		Subject: "release", TargetID: f.a, Status: "matched", RuleVersion: program.StoredRuleVersion,
		InputDigest: program.ReleaseDigest(evidence[f.a]), IdentityDigest: digest,
	}))
	tx, err := db.BeginTx(ctx, nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	requireCurationOK(t, curation.SaveArtistCreditProposals(ctx, tx, f.a, digest, []curation.ArtistCreditProposal{{
		Local:    curation.ProposalLocalCredit{ArtistID: local.ArtistID, Role: "release_artist", Position: 1, Name: local.Name},
		External: curation.ProposalExternalCredit{Provider: "musicbrainz", ArtistID: externalArtist, CreditName: "曲库艺人的外部署名"},
		Basis:    curation.ProposalCreditBasis{Level: "release", ExternalID: externalRelease, Rule: "合成发行结构"},
	}}))
	requireCurationOK(t, tx.Commit())
	id = programString(t, f.application, `SELECT id FROM curation_artist_credit_proposals WHERE release_id=$1`, f.a)
	return id, local.ArtistID, externalArtist
}

// 管理员撤销过“同一艺人”后，这位艺人的下一张专辑不再按曲目建核对项，也不发模型请求。
func TestPostgreSQLUndoneArtistMatchCreatesNoVerification(t *testing.T) {
	const tracks = 10
	for _, undone := range []bool{false, true} {
		name := "没有撤销过时照常建项"
		if undone {
			name = "撤销过同一对应"
		}
		t.Run(name, func(t *testing.T) {
			f := newSchedulerFixture(t)
			ctx, app := t.Context(), f.application
			f.configure(t, &f.admin)
			artist := programString(t, app, `SELECT artist FROM releases WHERE id=$1`, f.a)
			second, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "第二张专辑", artist: artist, tracks: slices.Repeat([]string{"present"}, tracks)})
			item, artistID, external := queueSchedulerCreditVerification(t, f)
			f.next(t, false).answerItems(t, curation.VerificationInput{ItemID: item, Verdict: "same", Reason: "核对发行同位署名"})
			modelWaitResolution(t, f, item, "model_verified")
			f.pause(t)
			if undone {
				f.undo(t, programString(t, app, `SELECT decision_operation_id FROM curation_pending_items WHERE id=$1`, item))
				b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_suppressions WHERE target_type='artist' AND target_id=$1 AND subject='external_link'`, artistID)
			} else {
				mustExec(t, app, `DELETE FROM external_links WHERE object_type='artist' AND object_id=$1`, artistID)
			}

			// 第二张专辑已对应，每首曲目的同位署名都是同一个外部艺人。
			externalRelease := uuid.New()
			curationCApplyLinks(t, f.curationFixture, curationCLinkRequest(second, "", curationCLink("release", second, externalRelease)))
			evidence, err := catalog.LoadCurationEvidence(ctx, app.database, []string{second}, f.writer.ArtworkExists)
			requireCurationOK(t, err)
			digest := program.IdentityDigest(evidence[second])
			requireCurationOK(t, curation.SaveWorkState(ctx, app.database, curation.WorkState{
				Subject: "release", TargetID: second, Status: "matched", RuleVersion: program.StoredRuleVersion,
				InputDigest: program.ReleaseDigest(evidence[second]), IdentityDigest: digest,
			}))
			var proposals []curation.ArtistCreditProposal
			for _, track := range evidence[second].Tracks {
				proposals = append(proposals, curation.ArtistCreditProposal{
					Local:    curation.ProposalLocalCredit{ArtistID: artistID, Role: "track_artist", TrackID: track.ID, Position: 1, Name: artist},
					External: curation.ProposalExternalCredit{Provider: "musicbrainz", ArtistID: external, CreditName: "曲库艺人的外部署名"},
					Basis:    curation.ProposalCreditBasis{Level: "release", ExternalID: externalRelease, Rule: "合成发行结构"},
				})
			}
			tx, err := app.database.BeginTx(ctx, nil)
			requireCurationOK(t, err)
			defer tx.Rollback()
			requireCurationOK(t, curation.SaveArtistCreditProposals(ctx, tx, second, digest, proposals))
			requireCurationOK(t, tx.Commit())
			requireCurationOK(t, f.writer.MaterializeVerificationItems(ctx))
			want := tracks
			if undone {
				want = 0
			}
			b3RequireCount(t, app, want, `SELECT count(*) FROM curation_pending_items WHERE target_id=$1 AND kind='verify_artist_credit'`, second)
			if !undone {
				return
			}
			_, err = f.writer.SetPaused(ctx, f.admin.id, false)
			requireCurationOK(t, err)
			select {
			case q := <-f.requests:
				t.Fatalf("撤销过的对应又送给模型：%s", q.wire)
			case <-time.After(time.Second):
			}
			if p := f.progress(t); p.PauseKind != nil {
				t.Fatalf("模型被暂停为 %q", *p.PauseKind)
			}
		})
	}
}

func TestPostgreSQLArtistWebSearchNoResultDoesNotRestart(t *testing.T) {
	f := newArtistWebSearchFixture(t, "", true, false, nil)
	f.configureMock(t)
	artist := f.addArtist(t, "合成无外部对应艺人")
	f.enable(t)
	f.clock.advance(t, time.Minute)
	item := f.startArtist(t, artist)
	conversation := modelConversation(t, f.curationFixture)
	claims, err := f.writer.ClaimModelKind(curation.WithArtistWebActor(t.Context(), f.admin.id), conversation, f.clock.options().Now(), 1, []string{"artist"}, "artist_web", "")
	requireCurationOK(t, err)
	if len(claims) != 1 || claims[0].ID != item.ID {
		t.Fatalf("艺人项未领取：%+v", claims)
	}
	requireCurationOK(t, f.writer.FinishModelItem(t.Context(), claims[0], conversation, "no_result"))
	f.waitArtistResolution(t, item.ID, "no_result")
	// 经过完整盘点窗口，保证重新检查该艺人的队列资格。
	f.clock.advance(t, 6*time.Hour)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE artist_id=$1`, artist)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_work_states WHERE subject='artist_media' AND target_id=$1 AND needs_work`, artist)
}

func TestPostgreSQL整理网页明确区分艺人时不能合并(t *testing.T) {
	const sentence = "甲乐团和乙乐团是两个不同的艺人，分别在两座城市活动。"
	f := newControlledArtistWebSearch(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/searxng/search":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"results": []map[string]string{{
				"title": "合成艺人目录", "url": "http://" + r.Host + "/fixture/artists", "content": sentence,
			}}})
		case "/fixture/artists":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, "<!doctype html><html><body><p>%s</p></body></html>", sentence)
		default:
			return false
		}
		return true
	})
	f.addRelease(t, "甲乐团")
	f.addRelease(t, "乙乐团")
	mustExec(t, f.application, `UPDATE releases SET title='乙乐团的不同专辑' WHERE artist='乙乐团'`)
	publishSearch(t, f.application)
	first, second := f.artistID(t, "甲乐团"), f.artistID(t, "乙乐团")
	release := programString(t, f.application, `SELECT id FROM releases WHERE artist='甲乐团'`)
	item := queueModelVerification(t, f.schedulerFixture, "verify_artist_merge", curation.VerificationCandidate{
		ReleaseID: release, Field: "artist_merge", Before: "甲乐团", After: "乙乐团", ArtistA: first, ArtistB: second,
	})
	f.enable(t)
	f.next(t, false).answerItems(t, curation.VerificationInput{ItemID: item, Verdict: "different", Reason: sentence})
	modelWaitResolution(t, f.schedulerFixture, item, "different")
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_artist_negative_pairs WHERE reason=$1`, sentence)
	if count := countRows(t, f.application, `SELECT count(*) FROM operations WHERE operation_type='artist_merge'`); count != 0 {
		t.Fatalf("网页明确区分两个艺人，仍写入了 %d 笔合并", count)
	}
}

func TestPostgreSQL整理观察建议的改动字段保持数组(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	mustExec(t, f.application, `UPDATE releases SET title='海岸：来信' WHERE id=$1`, f.a)
	refreshFixtureLayers(t, f.application, f.a)
	tx, err := f.application.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	requireCurationOK(t, curation.QueueVerification(t.Context(), tx, "verify_name", modelDigestForTarget(t, f, f.a), curation.VerificationCandidate{ReleaseID: f.a, Field: "title", Before: "海岸：来信", After: "海岸 来信", Structure: true}))
	requireCurationOK(t, tx.Commit())
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_pending_items WHERE target_id=$1 AND kind='verify_name'`, f.a)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_model_exceptions`)
}

func TestPostgreSQL整理领取不含旧识别项(t *testing.T) {
	f := newSchedulerFixture(t)
	releaseIDs := []string{f.a}
	for _, spec := range []groupedRelease{
		{title: "同艺人另一张", artist: "Artist A", tracks: []string{"present"}},
		{title: "另一艺人的发行", artist: "Artist B", tracks: []string{"present"}},
	} {
		release, _ := insertGroupedRelease(t, f.application, f.rootID, spec)
		releaseIDs = append(releaseIDs, release)
	}
	publishSearch(t, f.application)
	for _, id := range releaseIDs {
		modelRouteFixture(t, f, f.pending(t, id), "")
	}
	conversation := modelConversation(t, f.curationFixture)
	items, err := f.writer.ClaimModelKind(t.Context(), conversation, f.clock.options().Now(), 5, []string{"release"}, "", "")
	requireCurationOK(t, err)
	if len(items) != 0 {
		t.Fatalf("规则 111 不再领取历史识别批次：%+v", items)
	}
	b3RequireCount(t, f.application, len(releaseIDs), `SELECT count(*) FROM curation_pending_items
		WHERE target_id=ANY($1::uuid[]) AND kind='release_match' AND conversation_id IS NULL`, releaseIDs)
}
