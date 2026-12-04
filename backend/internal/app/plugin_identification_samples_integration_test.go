package app

import (
	"encoding/json"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
)

func TestPostgreSQLPluginIdentificationMusicBrainzFirst(t *testing.T) {
	f := newIdentificationFixture(t, "group-a")
	f.enable(t, "musicbrainz", true)
	id, _ := insertGroupedRelease(t, f.integrationTestApplication, f.root, groupedRelease{title: "潮线以北", artist: "纸屿", tracks: []string{"present", "present"}})
	for i, song := range []struct {
		title   string
		seconds int
	}{{"潮汐信箱", 180}, {"细雨码头", 192}} {
		mustExec(t, f.integrationTestApplication, `UPDATE tracks SET title=$3,duration_seconds=$4 WHERE medium_id IN(SELECT id FROM media WHERE release_id=$1) AND position=$2`, id, i+1, song.title, song.seconds)
	}
	track, _ := externalTrack(t, f.integrationTestApplication, id)
	programTag(t, f.integrationTestApplication, track, "mb_release", "30000000-0000-4000-8000-000000000001")
	refreshFixtureLayers(t, f.integrationTestApplication, id)
	f.run(t)
	f.result(t, id, "musicbrainz", "matched")
	f.wantCalls(t)
	f.count(t, 0, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND source=$2`, id, identFirst)
}

func TestPostgreSQLPluginIdentificationLists(t *testing.T) {
	for _, status := range []string{"unmatched", "conflict"} {
		t.Run(status, func(t *testing.T) {
			f := newIdentificationFixture(t, "group-a")
			id, _ := f.release(t, identTitle, false)
			now := f.clock.options().Now()
			// 同一 MB 行在插件认出前可见，认出后仍留在详情。
			seedMatchListResult(t, f.integrationTestApplication, id, curation.ReleaseMatchResult{Source: "musicbrainz", Status: status, CheckedAt: &now},
				curation.WorkState{RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion, Status: status})
			path := unmatchedPath
			if status == "conflict" {
				path = curationBase + "/conflicts"
			}
			read := func(want int) {
				t.Helper()
				var page unmatchedTestPage
				getJSON(t, f.integrationTestApplication, &f.admin, path, &page)
				if len(page.Items) != want || page.Pagination.Total != want || (want > 0 && page.Items[0].ReleaseID != id) {
					t.Fatalf("%s 列表返回 %+v，期望 %d 行", status, page, want)
				}
			}
			read(1)
			f.run(t)
			f.result(t, id, identFirst, "matched")
			// 再启用 MusicBrainz，确认之前的结论仍然保存并可读。
			f.enable(t, "musicbrainz", true)
			f.result(t, id, "musicbrainz", status)
			read(0)
		})
	}
}

func TestPostgreSQLPluginIdentificationSamples(t *testing.T) {
	f := newIdentificationFixture(t, "group-a", "group-a")
	samples := newAPISampleRecorder(t, f.integrationTestApplication)
	samples.scope = identSamples
	samples.forbid(f.admin.token)
	record := func(name, path string) {
		t.Helper()
		samples.record(identSamples+"/"+name, f.call(t, "GET", path, nil, 200), 200)
	}
	matched, _ := f.release(t, identTitle, false)
	missing, _ := f.release(t, "未收录手记", false)
	f.run(t)
	row := f.result(t, matched, identFirst, "matched")
	if !row.VersionUncertain || row.SourceName == "" {
		t.Fatalf("样本应包含版本存疑与插件名 %+v", row)
	}
	f.result(t, missing, identFirst, "unmatched")
	record("matched", curationBase+"/releases/"+matched+"/match-results")
	record("unmatched", curationBase+"/releases/"+missing+"/match-results")
	var page unmatchedTestPage
	getJSON(t, f.integrationTestApplication, &f.admin, unmatchedPath, &page)
	if len(page.Items) != 1 || page.Items[0].ReleaseID != missing || page.Items[0].Source != identFirst {
		t.Fatalf("未匹配列表缺少插件行 %+v", page)
	}
	record("list", unmatchedPath)

	// 两份进度使用未处理过成功请求的独立实例，速率不受机器速度影响。
	progress := newIdentificationFixture(t, "group-a")
	samples.forbid(progress.admin.token)
	recordQueue := func(name, state string) {
		t.Helper()
		r := progress.call(t, "GET", curationBase+"/progress", nil, 200)
		var p curation.Progress
		requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &p))
		for _, q := range p.Queues {
			if q.ID != "plugin_release" {
				continue
			}
			if q.State != state || (state == "paused" && (q.RetryAt == nil || q.Source == nil || *q.Source != identFirst)) {
				t.Fatalf("插件队列 %+v", q)
			}
			samples.record(identSamples+"/"+name, r, 200)
			return
		}
		t.Fatal("进度缺少插件识别队列")
	}
	progress.run(t)
	recordQueue("progress", "idle")
	progress.release(t, identTitle, false)
	progress.mock.status[identFirst] = 503
	progress.run(t)
	recordQueue("retry", "paused")
	samples.finish()
}
