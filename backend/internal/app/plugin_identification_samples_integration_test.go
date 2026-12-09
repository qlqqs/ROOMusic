package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/maintenance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestPostgreSQLPluginIdentificationMusicBrainzFirst(t *testing.T) {
	f := newIdentificationFixture(t, "group-a")
	app := f.integrationTestApplication
	f.mock.mu.Lock()
	f.mock.matchMusicBrainz = true
	f.mock.mu.Unlock()
	f.enable(t, identFirst, false)
	f.enable(t, "musicbrainz", true)
	id := seedFileIDRelease(t, f, fileIDMBAlbum, fileIDMBArtist, "", fileIDMBTracks, true)
	mustExec(t, app, `UPDATE releases SET label='原有厂牌' WHERE id=$1`, id)
	refreshFixtureLayers(t, app, id)
	f.run(t)
	f.result(t, id, "musicbrainz", "matched")
	f.count(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND year=2021 AND catalog_number='FOLD-001' AND cardinality(genres)=0`, id)
	f.enable(t, identFirst, true)
	f.run(t)
	f.result(t, id, identFirst, "matched")
	f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='plugin_release' AND target_id=$1 AND result->'plugins'->$2->>'route'='album'`, id, identFirst)
	f.count(t, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND source=$2 AND external_id='album-1'`, id, identFirst)
	f.count(t, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2 AND field IN ('title','album_artist','label')`, id, identFirst)
	f.count(t, 1, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2 AND field='genre' AND value @> '["Folk"]'`, id, identFirst)
	const display = `SELECT count(*) FROM release_effective WHERE id=$1 AND year=$2 AND label='原有厂牌' AND catalog_number=$3 AND cardinality(genres)=0`
	f.count(t, 1, display, id, 2021, "FOLD-001")

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		maintenance.RunExternalOrderRefresh(ctx, app.database, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	t.Cleanup(func() { cancel(); <-done })
	for _, change := range []struct {
		ids      []string
		priority int
		year     int
		catalog  string
	}{
		{[]string{identFirst, "musicbrainz"}, 1, 2024, "SYN-24"},
		{[]string{"musicbrainz", identFirst}, 0, 2021, "FOLD-001"},
	} {
		order := readSourceOrder(t, f.call(t, "GET", sourceOrderAPI, nil, 200), sources.Identification)
		f.call(t, "PUT", sourceOrderAPI+"/identification", sourceOrderWrite{order.Version, change.ids}, 200)
		f.count(t, 1, `SELECT count(*) FROM curation_identification_order WHERE source='musicbrainz' AND priority=$1`, change.priority)
		for deadline := time.Now().Add(10 * time.Second); countRows(t, app, display, id, change.year, change.catalog) != 1; {
			if time.Now().After(deadline) {
				t.Fatalf("调整至 %v 后展示值为 %s，期望年份 %d、目录号 %s、本地厂牌和空流派", change.ids,
					programString(t, app, `SELECT jsonb_build_array(year,label,catalog_number,genres)::text FROM release_effective WHERE id=$1`, id), change.year, change.catalog)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	f.run(t)
	f.wantCalls(t, identFirst+"/by-name", identFirst+"/tracks")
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
		requireProgressUpdate(t, func() error {
			r := progress.call(t, "GET", curationBase+"/progress", nil, 200)
			var p curation.Progress
			requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &p))
			for _, q := range p.Queues {
				if q.ID != "plugin_release" {
					continue
				}
				if q.State != state || (state == "paused" && (q.RetryAt == nil || q.Source == nil || *q.Source != identFirst)) {
					return fmt.Errorf("插件队列 %+v，期望状态 %s", q, state)
				}
				samples.record(identSamples+"/"+name, r, 200)
				return nil
			}
			return fmt.Errorf("进度缺少插件识别队列")
		})
	}
	progress.run(t)
	recordQueue("progress", "idle")
	progress.release(t, identTitle, false)
	progress.mock.status[identFirst] = 503
	progress.run(t)
	recordQueue("retry", "paused")
	samples.finish()
}
