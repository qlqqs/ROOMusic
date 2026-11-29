package program

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

type ruleUpgradeSearchProbe struct {
	pendingSearchFinder
	titles []string
}

func (f *ruleUpgradeSearchProbe) SearchReleasePage(ctx context.Context, q curation.ReleaseSearch) (curation.ReleasePage, error) {
	f.titles = append(f.titles, q.Title)
	return f.pendingSearchFinder.SearchReleasePage(ctx, q)
}

func TestPostgreSQLProgramUpgrade110DrainsReleaseQueue(t *testing.T) {
	assertLegacyReleaseUpgradeDrainsQueue(t, 109)
}

func TestPostgreSQLProgramRule116DrainsReleaseQueue(t *testing.T) {
	assertLegacyReleaseUpgradeDrainsQueue(t, 115)
}

func assertLegacyReleaseUpgradeDrainsQueue(t *testing.T, oldVersion int16) {
	t.Helper()
	ctx := t.Context()
	f := newPendingRefreshFixture(t)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	finder := &ruleUpgradeSearchProbe{pendingSearchFinder: pendingSearchFinder{completePage: true}}
	gate := curation.NewSources(f.db, curation.SourceRegistration{
		Declaration: musicbrainz.Declaration(), Releases: finder, Recordings: finder,
	})
	w := NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, Options{})
	const generation = 7
	oldChecked := time.Now().Add(-time.Hour)
	var releases []string
	statuses := []string{"unmatched", "conflict", "query_error", "matched"}
	var externalID string
	for _, status := range statuses {
		title := "合成升级 " + status
		id, _ := f.release(t, title, "合成艺人")
		f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, id)
		if status == "matched" {
			externalID = uuid.New()
			f.exec(t, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
				VALUES(gen_random_uuid(),'musicbrainz','release',$1,$2,'search','certain')`, id, externalID)
		}
		e, err := f.writer.LoadCurationEvidence(ctx, []string{id})
		requirePendingRefreshOK(t, err)
		state := curation.WorkState{Subject: "release", TargetID: id, Status: status, RuleVersion: oldVersion,
			MatchRuleVersion: oldVersion, Generation: generation, Result: jsonValue(map[string]string{"method": "search", "track_fields": "done"})}
		releaseInputs(e[id]).record(&state)
		requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
		if status != "query_error" {
			requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, id, curation.ReleaseMatchResult{
				Source: "musicbrainz", Status: status, CheckedAt: &oldChecked,
			}))
		}
		releases = append(releases, id)
	}

	drainCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	requirePendingRefreshOK(t, w.drainQueues(drainCtx, []string{"release"}))
	states, err := curation.LoadWorkStates(ctx, f.db, "release", releases)
	requirePendingRefreshOK(t, err)
	for i, status := range statuses {
		t.Run(status, func(t *testing.T) {
			id := releases[i]
			state := states[id]
			if state.MatchRuleVersion != MatchRuleVersion || state.RequeryMatchVersion != 0 {
				t.Fatalf("从规则 %d 升级的待办未完成，状态 %s，规则 %d，待重查版本 %d", oldVersion, state.Status, state.MatchRuleVersion, state.RequeryMatchVersion)
			}
			if status != "matched" {
				if state.Status != "unmatched" || state.RuleVersion != MatchRuleVersion || state.Generation != generation+1 || matchMethod(state) != "search" {
					t.Fatalf("旧的 %s 应重新识别一次，得到 %+v", status, state)
				}
				return
			}
			e, err := f.writer.LoadCurationEvidence(ctx, []string{id})
			requirePendingRefreshOK(t, err)
			if state.Status != "matched" || state.RuleVersion != oldVersion || state.Generation != generation || e[id].ExternalID != externalID {
				t.Fatalf("普通版本级匹配应保留原结论和对应，状态 %+v，对应 %s", state, e[id].ExternalID)
			}
		})
	}
	t.Run("队列依次处理且不重复出站", func(t *testing.T) {
		// 每张进入普通名字查询的发行只走严格和放宽两次，处理完即切换。
		var titles []string
		for chunk := range slices.Chunk(finder.titles, 2) {
			if len(chunk) != 2 || chunk[0] != chunk[1] || slices.Contains(titles, chunk[0]) {
				t.Fatalf("第 %d 张发行应各做一次严格和放宽查询，实际顺序 %v", len(titles)+1, finder.titles)
			}
			titles = append(titles, chunk[0])
		}
		slices.Sort(titles)
		want := []string{"合成升级 conflict", "合成升级 query_error", "合成升级 unmatched"}
		if !slices.Equal(titles, want) || len(finder.releaseReads) != 0 {
			t.Fatalf("队列应继续处理下一张待重查发行，实际名字查询 %v，编号详情 %v", finder.titles, finder.releaseReads)
		}
		if next, found, err := w.nextQueueItem(ctx, "release"); err != nil || found {
			t.Fatalf("队列处理完应无待领发行，得到 %+v/%t/%v", next, found, err)
		}
	})
}

func TestPostgreSQLProgramUpgrade110ReviewsCatalogMismatch(t *testing.T) {
	for _, level := range []string{"release_group", "release"} {
		t.Run(level, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			f := newEditionReviewFixture(t, editionReviewCase{trigger: "规则升级", identifier: "catalog_number", releaseLevel: level == "release"})
			f.exec(t, `UPDATE releases SET catalog_number='H.0/11',label='雨林' WHERE id=$1`, f.releaseID)
			f.refreshLayers(t, f.releaseID)
			f.edition.Labels = []sources.Label{{Name: "雨林音乐制作有限公司", CatalogNumber: "H-011"}}
			f.query.byCatalog = editionPage(f.edition)
			f.exec(t, `UPDATE curation_release_match_results SET accepted_differences=ARRAY['catalog_mismatch'],multiple_editions=false
				WHERE release_id=$1`, f.releaseID)
			// 旧结论与新识别使用完全相同的本地输入，只有规则版本改变。
			state := testQueueWorkState(t, f.worker, "release", f.releaseID)
			state.RuleVersion, state.MatchRuleVersion = 109, 109
			e := f.evidence(t)
			if e.CatalogNumber != "H.0/11" || e.Label != "雨林" {
				t.Fatalf("合成样本的本地标签不符，得到 %s/%s", e.CatalogNumber, e.Label)
			}
			f.count(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND level=$2 AND version_uncertain`, f.releaseID, level)
			releaseInputs(e).record(&state)
			requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
			requirePendingRefreshOK(t, f.worker.refreshReleaseQueue(ctx, f.releaseID))
			requirePendingRefreshOK(t, f.worker.processQueueItem(ctx, f.queue(t)))
			projected := testQueueWorkState(t, f.worker, "release", f.releaseID)
			if projected.RequeryMatchVersion != MatchRuleVersion || len(f.query.lookups) != 0 {
				t.Fatalf("旧版 %s 对应应登记规则 %d 的换版复核，得到 %+v/%v", level, MatchRuleVersion, projected, f.query.lookups)
			}
			if err := f.worker.processQueueItem(ctx, f.queue(t)); !errors.Is(err, errReleaseChanged) {
				t.Fatalf("组内应按本地目录号提交确切版本，得到 %v", err)
			}
			got := f.evidence(t)
			if got.ExternalID != f.edition.ID || got.ExternalGroupID != f.edition.Group.ID || got.ReleaseGroupMatchID != "" ||
				!slices.Equal(f.query.lookups, []string{"catalog_number"}) {
				t.Fatalf("应换成唯一的同组版本，得到版本 %s、组 %s、组级对应 %s，查询 %v",
					got.ExternalID, got.ExternalGroupID, got.ReleaseGroupMatchID, f.query.lookups)
			}
			f.count(t, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND checked_at=$2
				AND status='matched' AND accepted_differences='{}' AND NOT multiple_editions AND NOT found_via_hint`, f.releaseID, f.now)
			f.count(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND level='release' AND NOT version_uncertain`, f.releaseID)
		})
	}
}
