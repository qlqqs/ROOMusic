package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/identity"
	operationtools "github.com/qlqq/roomusic/backend/internal/operations/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/coverartarchive"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

type assistEvidence struct {
	Releases []struct {
		ID        string          `json:"release_id"`
		Reasons   []string        `json:"reasons"`
		Fields    []string        `json:"fields"`
		Credits   []assistCredit  `json:"credits"`
		Conflicts json.RawMessage `json:"conflicts"`
		Tracks    []assistTrack   `json:"tracks"`
	}
}

type assistCredit struct {
	Target    string `json:"target_id"`
	Role      string `json:"role"`
	Ref       string `json:"source_ref"`
	Raw       string `json:"raw"`
	Requested bool   `json:"requested"`
}

type assistTrack struct {
	catalog.LocalFile
	ID     string `json:"track_id"`
	FileID string `json:"file_id"`
	Path   string `json:"path"`
	Track  int    `json:"track"`
	Disc   int    `json:"disc"`
}

func loadAssistEvidence(t *testing.T, raw []byte) assistEvidence {
	t.Helper()
	var result assistEvidence
	requireCurationOK(t, json.Unmarshal(raw, &result))
	return result
}

func projectAssist(t *testing.T, app *integrationTestApplication, releases ...string) {
	t.Helper()
	tx, err := app.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	requireCurationOK(t, curation.ProjectLocalItems(t.Context(), tx, releases, nil))
	requireCurationOK(t, tx.Commit())
}

func assistItem(t *testing.T, app *integrationTestApplication, release string) curation.PendingItem {
	t.Helper()
	id := programString(t, app, `SELECT id FROM curation_pending_items
		WHERE kind='local_cleanup' AND evidence->'release_ids' ? $1 AND status<>'resolved'`, release)
	item, err := curation.NewWriter(app.database, app.dataDirectory, nil).PendingItem(t.Context(), id)
	requireCurationOK(t, err)
	return item
}

func assistClaim(t *testing.T, app *integrationTestApplication, admin *integrationTestUser, item curation.PendingItem) (*curation.Writer, context.Context, string) {
	t.Helper()
	writer := curation.NewWriter(app.database, app.dataDirectory, nil).WithArtists(governance.NewArtistGovernance(artistResolutionAdapter{}))
	conversation, err := runtime.NewStore(app.database).CreateCurationConversation(t.Context(), admin.id, "本地辅助合成会话", "assist-test")
	requireCurationOK(t, err)
	claims, err := writer.ClaimPreparedKind(t.Context(), conversation.ID, time.Now(), "local", []curation.PendingItem{item})
	requireCurationOK(t, err)
	if len(claims) != 1 || claims[0].ID != item.ID {
		t.Fatalf("领取 %s，实际 %+v", item.ID, claims)
	}
	batch, err := writer.OpenBatch(t.Context(), "model")
	requireCurationOK(t, err)
	ctx := curation.WithModelRun(t.Context(), &curation.ModelRun{
		ConversationID: conversation.ID, Model: "assist-test", ActorID: admin.id, PendingItemID: item.ID, TaskKind: "local",
		ClaimDigests: map[string]string{item.ID: claims[0].ModelClaimDigest()},
		Batch:        func(context.Context) (string, error) { return batch.ID, nil },
	})
	return writer, ctx, batch.ID
}

func assistReleaseAt(t *testing.T, app *integrationTestApplication, path string) string {
	t.Helper()
	return programString(t, app, `SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.relative_path=$1 AND t.source_status='present'`, path)
}

func assistSnapshot(t *testing.T, app *integrationTestApplication) string {
	t.Helper()
	return programString(t, app, `SELECT jsonb_agg(jsonb_build_array(t.relative_path,r.id,r.title,r.artist,r.album_artist,
		m.position,t.title,t.artist,t.disc_number,t.position) ORDER BY t.relative_path)::text
		FROM tracks t JOIN media m ON m.id=t.medium_id JOIN releases r ON r.id=m.release_id WHERE t.source_status='present'`)
}

func assistScanFixture(t *testing.T, samples ...metricSample) (*integrationTestApplication, integrationTestUser) {
	t.Helper()
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	b3Root(t, app)
	for _, sample := range samples {
		writeMetricSample(t, app.allowedRoot, sample)
	}
	scanAndConfirmCuration(t, app, &admin)
	return app, admin
}

func assistAlbum(id, dir, album, artist string, tracks ...metricLocalTrack) metricSample {
	return metricSample{ID: id, Local: metricLocal{Directory: dir, Format: "flac", Album: album, Artist: artist, Tracks: tracks}}
}

func assistSong(file, title, position string) metricLocalTrack {
	tags := map[string]string{}
	if position != "" {
		tags["TRACKNUMBER"] = position
	}
	return metricLocalTrack{File: file, Title: title, Seconds: 100, Tags: tags}
}

func TestPostgreSQLLocalAssistStructuralReasons(t *testing.T) {
	fixed := fixedSamples(t, "filename-only,legacy-many,legacy-one,amp-comma,mixed-a,mixed-b,mixed-contiguous,named-bonus,unknown-disc-a,unknown-disc-b,missing-position,embedded-artist")
	var samples []metricSample
	for _, sample := range fixed {
		samples = append(samples, sample.metricSample)
	}
	// 根下相邻目录首曲均从 1 开始。非根父目录下另放同艺人的两张独立专辑，由脚本明确保留。
	samples = append(samples,
		assistAlbum("top-a", "Top Album A", "Top Album A", "Root Duo", assistSong("01.flac", "First", "1")),
		assistAlbum("top-b", "Top Album B", "Top Album B", "Root Duo", assistSong("01.flac", "Second", "1")),
		assistAlbum("peer-a", "Independent/One", "Dawn Album", "Harbor Band", assistSong("01.flac", "Morning", "1")),
		assistAlbum("peer-b", "Independent/Two", "Dusk Album", "Harbor Band", assistSong("01.flac", "Evening", "1")),
		assistAlbum("ordinary", "Ordinary", "Single Disc", "Solo Artist", assistSong("01.flac", "Song", "1")),
		assistAlbum("known-cd1", "Known/CD1", "Known Discs", "Known Quartet", assistSong("01.flac", "Song One", "1")),
		assistAlbum("known-cd2", "Known/CD2", "Known Discs", "Known Quartet", assistSong("01.flac", "Song Two", "1")),
	)
	multi := assistAlbum("no-disc", "Multi Without Disc", "Multi Without Disc", "Multi Ensemble", assistSong("01.flac", "Song One", "1"))
	multi.Local.Tags = map[string]string{"DISCTOTAL": "2"}
	samples = append(samples, multi)
	catalogDir := writeMetricCatalog(t, samples)
	for _, withModel := range []bool{false, true} {
		name := "未配置模型"
		if withModel {
			name = "脚本模型"
		}
		t.Run(name, func(t *testing.T) {
			mock, err := upstreammock.New(upstreammock.Options{DataDir: catalogDir, ScriptFile: filepath.Join(fixedData, "fixed-script.json")})
			requireCurationOK(t, err)
			server := httptest.NewServer(mock)
			t.Cleanup(server.Close)
			clock := newProgramClock()
			opts := clock.options()
			opts.FullPassInterval = time.Minute
			fast := func() *sources.Limiter { return sources.NewLimiter(0, nil, nil) }
			app := newConfiguredIntegrationTestApplication(t, slog.New(slog.NewTextHandler(io.Discard, nil)), config.Server{UpstreamMockURL: server.URL},
				withPausedScanTimers, WithCurationProgram(true, opts), WithCurationModel(true, model.Options{Now: opts.Now, PollInterval: 10 * time.Millisecond, BatchSize: 1}),
				WithCurationSources(sources.Options{Limiter: fast()}, coverartarchive.Options{Limiter: fast(), ManifestLimiter: fast()}, sources.Options{Limiter: fast()}))
			clock.wait(t)
			admin := app.createUser(t, "admin")
			fixedConfigure(t, app, &admin, server.URL, withModel, false)
			fixedSource(t, app, &admin, "web_search", false)
			for _, sample := range samples {
				writeMetricSample(t, app.allowedRoot, sample)
			}
			scanAndConfirmCuration(t, app, &admin)
			before := assistSnapshot(t, app)
			var releases []string
			metricReadRows(t, app, `SELECT id FROM curation_stable_releases`, func(rows *sql.Rows) {
				var id string
				requireCurationOK(t, rows.Scan(&id))
				releases = append(releases, id)
			})
			projectAssist(t, app, releases...)
			reasons := map[string]bool{}
			wantReasons := []string{"mixed_directory", "unknown_disc_directory", "missing_position", "missing_disc"}
			metricReadRows(t, app, `SELECT evidence FROM curation_pending_items WHERE kind='local_cleanup' AND status='waiting_model'`, func(rows *sql.Rows) {
				var raw []byte
				requireCurationOK(t, rows.Scan(&raw))
				for _, entry := range loadAssistEvidence(t, raw).Releases {
					for _, reason := range entry.Reasons {
						reasons[reason] = true
					}
				}
			})
			for _, reason := range wantReasons {
				if !reasons[reason] {
					t.Errorf("缺少入口 %s，实际 %v", reason, reasons)
				}
			}
			for reason := range reasons {
				if !slices.Contains(wantReasons, reason) {
					t.Errorf("本地辅助仍提供文字理由 %s", reason)
				}
			}
			for _, sample := range samples {
				if !slices.Contains([]string{"top-a", "top-b", "ordinary", "known-cd1", "known-cd2", "legacy-one", "mixed-contiguous"}, sample.ID) {
					continue
				}
				part := fixedScanPartition(t, app, fixedSample{metricSample: sample})
				for _, id := range part.ids {
					b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_pending_items WHERE kind='local_cleanup' AND evidence->'release_ids' ? $1`, id)
				}
			}
			b3Enable(t, app, admin)
			if withModel {
				// 目录项已全部投影；先让单并发模型逐目录结案，避免程序盘点和模型争用同一批发行。
				const pending = `SELECT count(*) FROM curation_pending_items WHERE kind='local_cleanup' AND status<>'resolved'`
				for remaining := countRows(t, app, pending); remaining > 0; {
					previous := remaining
					schedulerWait(t, "脚本模型完成下一个本地辅助目录", func() bool {
						remaining = countRows(t, app, pending)
						return remaining < previous
					})
				}
				for _, reason := range wantReasons {
					n := countRows(t, app, `SELECT count(*) FROM curation_pending_items p
						WHERE p.kind='local_cleanup' AND p.conversation_id IS NOT NULL AND p.resolution IN ('local_cleanup','undetermined')
						AND EXISTS(SELECT FROM jsonb_array_elements(p.evidence->'releases') r WHERE r->'reasons' ? $1)`, reason)
					if n == 0 {
						t.Errorf("入口 %s 缺少脚本完成的答复", reason)
					}
				}
				b3RequireCount(t, app, 1, `SELECT count(DISTINCT p.id) FROM curation_pending_items p WHERE p.kind='local_cleanup'
					AND p.resolution='undetermined' AND p.evidence->'directories' ?& ARRAY['Independent/One','Independent/Two']`)
				runScan(t, app, &admin)
				if assistReleaseAt(t, app, "Independent/One/01.flac") == assistReleaseAt(t, app, "Independent/Two/01.flac") {
					t.Error("同一艺人的两张独立专辑被合并")
				}
			} else {
				clock.tick <- time.Unix(0, clock.now.Add(int64(time.Minute)))
				// 确认本批每张稳定发行都已走完程序识别，再核对无模型时保留的扫描数据。
				for settled := 0; settled < len(releases); {
					previous := settled
					schedulerWait(t, "程序整理完成下一张稳定发行", func() bool {
						settled = countRows(t, app, `SELECT count(*) FROM curation_work_states
							WHERE subject='release' AND target_id=ANY($1::uuid[]) AND status<>'pending'`, releases)
						return settled > previous
					})
				}
				if got := assistSnapshot(t, app); got != before {
					t.Errorf("缺配模型改变了扫描字段、成员或位次：%s -> %s", before, got)
				}
				b3RequireCount(t, app, 0, `SELECT count(*) FROM steward_conversations WHERE kind='curation'`)
				b3RequireCount(t, app, 0, `SELECT count(*) FROM operations WHERE origin->>'mode'='local_cleanup'`)
				if len(metricCounters(t, mock)) == 0 {
					t.Error("无模型时程序没有执行合法的来源请求")
				}
			}
		})
	}
}

func TestPostgreSQLLocalAssistGroupingRevert(t *testing.T) {
	for _, scenario := range []string{"未消费按条撤销", "消费后按条撤销", "消费后按批次撤销", "消费后按来源撤销", "人工并组后扫描", "人工移出后扫描", "成员文件变化"} {
		t.Run(scenario, func(t *testing.T) {
			a := assistAlbum("first", "Box/First", "Box First", "Two Voices", assistSong("take.flac", "Solo", "1"))
			b := assistAlbum("second", "Box/Second", "Box Second", "Two Voices", assistSong("take.flac", "Duet", "1"))
			app := newIntegrationTestApplication(t)
			admin := app.createUser(t, "admin")
			b3Root(t, app)
			writeMetricSample(t, app.allowedRoot, a)
			writeMetricSample(t, app.allowedRoot, b)
			runScan(t, app, &admin)
			mustExec(t, app, `UPDATE releases SET curation_changed_at=now()-interval '60 seconds'`)
			// 先建立稳定发行与有效目录签名，后续归组写入和撤销均用增量扫描验证。
			full := app.request(t, http.MethodPost, "/api/v1/scans", map[string]string{"mode": "full"}, &admin, nil)
			requireStewardAPIStatus(t, full, http.StatusAccepted)
			if status := waitForScanToFinish(t, app, decodeJSONMap(t, full)["id"].(string)); status != "succeeded" {
				t.Fatalf("归组夹具的全量扫描终态 = %s", status)
			}
			const left, right = "Box/First/take.flac", "Box/Second/take.flac"
			const memberSignatures = `SELECT count(*) FROM library_directory_states WHERE directory IN ('Box/First','Box/Second') AND signature IS NOT NULL`
			const currentMemberSignatures = memberSignatures + ` AND scan_run_id=(SELECT id FROM scan_runs ORDER BY started_at DESC LIMIT 1)`
			b3RequireCount(t, app, 2, memberSignatures)
			l, r := assistReleaseAt(t, app, left), assistReleaseAt(t, app, right)
			if l == r {
				t.Fatal("普通兄弟目录在脚本归组前应独立")
			}
			if scenario == "人工移出后扫描" {
				mustExec(t, app, `UPDATE releases SET group_id=(SELECT group_id FROM releases WHERE id=$2) WHERE id=$1`, l, r)
			}
			before := assistSnapshot(t, app)
			projectAssist(t, app, l)
			item := assistItem(t, app, l)
			e := loadAssistEvidence(t, item.Evidence)
			if len(e.Releases) != 2 {
				t.Fatalf("应给出两个发行，实际 %+v", e.Releases)
			}
			b3Enable(t, app, admin)
			writer, ctx, batch := assistClaim(t, app, &admin, item)
			grouping := &curation.LocalGroup{}
			var files []curation.LocalGroupFile
			for _, release := range e.Releases {
				for _, track := range release.Tracks {
					disc := 1
					if track.Path == right {
						disc = 2
					}
					files = append(files, curation.LocalGroupFile{FileID: track.FileID, LocalPosition: curation.LocalPosition{Disc: disc, Track: 1}})
				}
			}
			grouping.Albums = append(grouping.Albums, struct {
				Files []curation.LocalGroupFile `json:"files"`
			}{Files: files})
			// 其余成员到重新扫描时才并入，那次扫描自己会触发更新。
			requireLocalModelWrite(t, app, writer, func() {
				requireCurationOK(t, writer.SubmitLocal(ctx, curation.LocalInput{ItemID: item.ID, Decision: "apply", Grouping: grouping}))
			}, item.TargetID)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM local_model_groupings WHERE jsonb_array_length(assignments)=2`)
			b3RequireCount(t, app, 0, `SELECT count(*) FROM library_directory_states WHERE directory IN ('Box/First','Box/Second')`)
			if got := assistSnapshot(t, app); got != before {
				t.Fatalf("提交时已改变成员：%s -> %s", before, got)
			}
			operation := programString(t, app, `SELECT operation_id FROM local_model_groupings`)
			registry := tool.NewRegistry()
			for _, def := range operationtools.RevertTools(app.database, curation.LocalGroupingOperations{}) {
				requireCurationOK(t, registry.Register(def))
			}
			caller := tool.Caller{User: identity.User{ID: admin.id, Role: "admin"}, Source: tool.SourceChat,
				ConversationID: uuid.New(), SharedExecution: true, Mode: "operator"}
			preview, err := registry.PreviewCall(t.Context(), caller, "revert_operation", modelToolInput(t, map[string]any{"operation_id": operation}))
			requireCurationOK(t, err)
			if len(preview.Changes) != 1 || preview.Changes[0].Field != "grouping" || preview.Changes[0].Before == nil {
				t.Fatalf("撤销预览应给出原有文件位次，实际 %+v", preview)
			}
			if scenario == "人工并组后扫描" || scenario == "人工移出后扫描" {
				rev := countRows(t, app, `SELECT edit_revision FROM releases WHERE id=$1`, l)
				body := map[string]any{"expected_revision": rev, "action": "detach"}
				if scenario == "人工并组后扫描" {
					body["action"] = "join"
					body["group_id"] = programString(t, app, `SELECT group_id FROM releases WHERE id=$1`, r)
				}
				resp := app.request(t, http.MethodPost, "/api/v1/releases/"+l+"/group", body,
					&admin, map[string]string{"Idempotency-Key": uuid.New()})
				if resp.Code != http.StatusOK {
					t.Fatalf("人工归组 HTTP %d %s", resp.Code, resp.Body)
				}
				runScan(t, app, &admin)
				if assistReleaseAt(t, app, left) == assistReleaseAt(t, app, right) {
					t.Error("模型计划覆盖了之后的手动归组")
				}
				return
			}
			if scenario == "成员文件变化" {
				writeSyntheticTrack(t, filepath.Join(app.allowedRoot, right), 91, "ALBUM=Box Second", "ARTIST=Two Voices", "TITLE=New Take", "TRACKNUMBER=1")
				runScan(t, app, &admin)
				if assistReleaseAt(t, app, left) == assistReleaseAt(t, app, right) {
					t.Error("源文件改变后仍执行旧归组")
				}
				return
			}
			if scenario != "未消费按条撤销" {
				runScan(t, app, &admin)
				b3RequireCount(t, app, 2, currentMemberSignatures)
				if assistReleaseAt(t, app, left) != assistReleaseAt(t, app, right) {
					t.Errorf("无文件变化的增量扫描未消费模型计划，实际 %s", assistSnapshot(t, app))
				}
				if got := programString(t, app, `SELECT jsonb_agg(jsonb_build_array(m.position,t.position) ORDER BY t.relative_path)::text
					FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.source_status='present'`); got != "[[1, 1], [2, 1]]" {
					t.Errorf("曲位应为首碟首曲和第二碟首曲，实际 %s", got)
				}
			}
			var scope curation.Scope
			switch scenario {
			case "消费后按批次撤销":
				scope = curation.Scope{Kind: "batch", ID: batch}
			case "消费后按来源撤销":
				scope = curation.Scope{Kind: "provider", Provider: "assist-test"}
			}
			if scope.Kind == "" {
				resp := app.request(t, http.MethodPost, revertPath(operation), nil, &admin, map[string]string{"Idempotency-Key": uuid.New()})
				if resp.Code != http.StatusOK {
					t.Fatalf("按条撤销 HTTP %d %s", resp.Code, resp.Body)
				}
			} else {
				reverter := curation.NewReverter(app.database, curation.LocalGroupingOperations{})
				got, err := reverter.RevertScope(t.Context(), admin.id, scope, "", uuid.New(), "local-test")
				requireCurationOK(t, err)
				if got.Reverted != 1 || len(got.Skipped) != 0 {
					t.Fatalf("按范围撤销应撤一条，实际 %+v", got)
				}
			}
			b3RequireCount(t, app, 0, `SELECT count(*) FROM local_model_groupings`)
			b3RequireCount(t, app, 0, `SELECT count(*) FROM library_directory_states WHERE directory IN ('Box/First','Box/Second')`)
			runScan(t, app, &admin)
			b3RequireCount(t, app, 2, currentMemberSignatures)
			if assistReleaseAt(t, app, left) == assistReleaseAt(t, app, right) {
				t.Error("撤销后的实际扫描仍按模型归组")
			}
		})
	}
}

func TestPostgreSQLLocalAssistDoesNotBlockRecognition(t *testing.T) {
	clock := newProgramClock()
	f := newSchedulerFixture(t, WithCurationProgram(true, clock.options()))
	clock.wait(t)
	f.configure(t, &f.admin)
	app := f.application
	mustExec(t, app, `UPDATE tracks SET source_status='missing'`)
	sample := assistAlbum("structural-lookup", "合成识别目录", "合成正式专辑", "合成正式艺人",
		assistSong("01.flac", "合成曲一", ""), assistSong("02.flac", "合成曲二", "2"))
	sample.Local.Tags = map[string]string{"MUSICBRAINZ_ALBUMID": f.remote.ID, "DISCTOTAL": "2"}
	sample.Local.Tracks[0].Seconds, sample.Local.Tracks[1].Seconds = 12, 16
	writeMetricSample(t, app.allowedRoot, sample)
	scanAndConfirmCuration(t, app, &f.admin)
	release := assistReleaseAt(t, app, "合成识别目录/01.flac")
	projectAssist(t, app, release)
	item := assistItem(t, app, release)
	f.enable(t)
	request := f.next(t, false)
	clock.advance(t, time.Minute)
	if len(request.Tools) != 1 || request.Tools[0].Function.Name != "submit_local_cleanup" {
		t.Fatalf("应先领取结构辅助项：%s", request.wire)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM steward_conversations WHERE id=(SELECT conversation_id FROM curation_pending_items WHERE id=$1)`, item.ID)
	if got := b3WorkState(t, app, "release", release); got.Status != "matched" {
		t.Fatalf("本地辅助未回包，发行应按编号完成识别，状态 %s，证据 %s", got.Status, got.Result)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND external_id=$2`, release, f.remote.ID)
	request.tool(t, "submit_local_cleanup", curation.LocalInput{ItemID: item.ID, Decision: "undetermined", Reason: "未提供碟片归组依据"})
}

func TestPostgreSQLLocalAssistModelContract(t *testing.T) {
	t.Run("完整目录证据与明确无法判断", func(t *testing.T) {
		fixture := newSchedulerFixture(t)
		app, admin := fixture.application, &fixture.admin
		cue := assistAlbum("cue", "Set/Left", "Shared Set", "Local Quartet", assistSong("first", "Opening", "1"), assistSong("last", "Closing", "2"))
		cue.Local.Cue = true
		cue.Local.Tracks[0].Seconds, cue.Local.Tracks[1].Seconds = 2, 3
		right := assistAlbum("right", "Set/Right", "Shared Set", "Local Quartet", assistSong("disc-image.flac", "Right Take", "1"))
		right.Local.Tags = map[string]string{"COMMENT": "合成便笺七号"}
		writeMetricSample(t, app.allowedRoot, cue)
		writeMetricSample(t, app.allowedRoot, right)
		scanAndConfirmCuration(t, app, admin)
		release := assistReleaseAt(t, app, "Set/Right/disc-image.flac")
		mustExec(t, app, `INSERT INTO release_field_decisions(release_id,field_key,selected_source,confidence,candidates,action,rule_id,reason)
			VALUES($1,'year','tag','low','["2001","2002"]','uncertain_apply','synthetic','tied_candidates')
			ON CONFLICT(release_id,field_key) DO UPDATE SET candidates=excluded.candidates,action=excluded.action,reason=excluded.reason`, release)
		// 每一页仅提供其中一个发行时，重算出的证据和领取键必须相同。
		var ids []string
		metricReadRows(t, app, `SELECT DISTINCT m.release_id FROM media m JOIN tracks t ON t.medium_id=m.id
			WHERE t.relative_path LIKE 'Set/%' AND t.source_status='present' ORDER BY m.release_id`, func(rows *sql.Rows) {
			var id string
			requireCurationOK(t, rows.Scan(&id))
			ids = append(ids, id)
		})
		if len(ids) != 2 {
			t.Fatalf("两套同名文件应扫描成两个候选，实际 %v", ids)
		}
		projectAssist(t, app, ids[0])
		first := assistItem(t, app, ids[0])
		projectAssist(t, app, ids[1])
		if second := assistItem(t, app, ids[1]); second.ID != first.ID || second.InputDigest != first.InputDigest {
			t.Fatalf("跨页投影改变目录项 %s/%s -> %s/%s", first.ID, first.InputDigest, second.ID, second.InputDigest)
		}
		fixture.configure(t, admin)
		fixture.enable(t)
		q := fixture.next(t, false)
		if len(q.Tools) != 1 || q.Tools[0].Type != "function" || q.Tools[0].Function.Name != "submit_local_cleanup" {
			t.Fatalf("本地模型工具仅应含 submit_local_cleanup，实际 %+v", q.Tools)
		}
		var user string
		for _, message := range q.Messages {
			if message.Role == "user" {
				requireCurationOK(t, json.Unmarshal(message.Content, &user))
			}
		}
		items, found, err := metricsPendingItems(user)
		requireCurationOK(t, err)
		if !found || len(items) != 1 || items[0].ID != first.ID {
			t.Fatalf("首条消息应给当前目录项，实际 %s", user)
		}
		for _, phrase := range []string{"Set/Left/disc-image.flac", "Set/Right/disc-image.flac"} {
			if !strings.Contains(user, phrase) {
				t.Errorf("模型消息缺少 %q，实际 %s", phrase, user)
			}
		}
		for _, forbidden := range []string{`"canonical_artist"`, `"external_id"`, `"musicbrainz_candidates"`} {
			if strings.Contains(user, forbidden) {
				t.Errorf("本地消息含外部证据键 %s", forbidden)
			}
		}
		e := loadAssistEvidence(t, items[0].RawEvidence)
		var cueTracks, physicalTracks []assistTrack
		for _, entry := range e.Releases {
			for _, track := range entry.Tracks {
				switch track.Path {
				case "Set/Left/disc-image.flac":
					cueTracks = append(cueTracks, track)
				case "Set/Right/disc-image.flac":
					physicalTracks = append(physicalTracks, track)
				}
			}
		}
		if len(cueTracks) != 2 || len(physicalTracks) != 1 ||
			cueTracks[0].FileID != cueTracks[1].FileID || cueTracks[0].SourcePath == cueTracks[1].SourcePath ||
			cueTracks[0].FileID == physicalTracks[0].FileID {
			t.Errorf("共享 CUE 文件应同文件引用、不同虚轨引用，其他目录同名文件应单独引用，实际 %+v", e.Releases)
		}
		const reason = "本地标签不能确定应否合组"
		q.tool(t, "submit_local_cleanup", curation.LocalInput{ItemID: first.ID, Decision: "undetermined", Reason: reason})
		schedulerWait(t, "带理由的明确保留结案", func() bool {
			return countRows(t, app, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution='undetermined' AND evidence->>'decision_reason'=$2 AND attempts=1 AND empty_count=0`, first.ID, reason) == 1
		})
		b3RequireCount(t, app, 0, `SELECT count(*) FROM local_model_groupings`)
	})
	t.Run("过长在建会话前搁置", func(t *testing.T) {
		f := newSchedulerFixture(t)
		app := f.application
		const relative = "Long/one.flac"
		note := strings.Repeat("完整本地备注", 160)
		writeSyntheticTrack(t, filepath.Join(app.allowedRoot, relative), 82, "COMMENT="+note, "DISCTOTAL=2")
		scanAndConfirmCuration(t, app, &f.admin)
		release := assistReleaseAt(t, app, relative)
		projectAssist(t, app, release)
		item := assistItem(t, app, release)
		f.configure(t, &f.admin)
		f.enableWithSettings(t, map[string]any{"max_request_tokens": 1})
		schedulerWait(t, "本地证据超限搁置", func() bool { return f.item(t, item.ID).Status == "shelved" })
		got := f.item(t, item.ID)
		if !strings.Contains(string(got.Evidence), note) || got.ShelvedReason == nil || *got.ShelvedReason != "内容超过单次发送上限（1 token）" || got.Attempts != 0 {
			t.Fatalf("超限后应保留完整备注并记录原因，实际 %+v", got)
		}
		b3RequireCount(t, app, 0, `SELECT count(*) FROM steward_conversations WHERE kind='curation'`)
		requireCurationRuleRequestCount(t, f, 0)
	})
	t.Run("三次空答搁置", func(t *testing.T) {
		f := newSchedulerFixture(t)
		app := f.application
		const relative = "Empty/take.flac"
		writeSyntheticTrack(t, filepath.Join(app.allowedRoot, relative), 83, "DISCTOTAL=2")
		scanAndConfirmCuration(t, app, &f.admin)
		release := assistReleaseAt(t, app, relative)
		projectAssist(t, app, release)
		item := assistItem(t, app, release)
		f.configure(t, &f.admin)
		f.enable(t)
		for count := 1; count <= 3; count++ {
			q := f.next(t, false)
			q.complete(t)
			schedulerWait(t, "本地项累计空答", func() bool { return f.item(t, item.ID).EmptyCount == count })
			got := f.item(t, item.ID)
			if got.Attempts != 0 {
				t.Fatalf("空答计入有效回答：%+v", got)
			}
			if count < 3 {
				if got.NextAttemptAt == nil {
					t.Fatalf("第 %d 次空答未安排重试：%+v", count, got)
				}
				f.clock.now.Store(got.NextAttemptAt.Add(time.Second).UnixNano())
			} else if got.Status != "shelved" || got.ShelvedReason == nil || *got.ShelvedReason != "模型没给出结果" {
				t.Fatalf("第三次空答应搁置：%+v", got)
			}
		}
		requireCurationRuleRequestCount(t, f, 3)
	})

	t.Run("上游额度暂停保留本地项", func(t *testing.T) {
		f := newSchedulerFixture(t)
		app := f.application
		const relative = "Quota/take.flac"
		writeSyntheticTrack(t, filepath.Join(app.allowedRoot, relative), 84, "DISCTOTAL=2")
		scanAndConfirmCuration(t, app, &f.admin)
		release := assistReleaseAt(t, app, relative)
		projectAssist(t, app, release)
		item := assistItem(t, app, release)
		f.configure(t, &f.admin)
		f.enable(t)
		q := f.next(t, false)
		q.fail <- schedulerHTTPFailure{status: http.StatusPaymentRequired, message: "quota exhausted"}
		schedulerWait(t, "额度用完后回收领取", func() bool {
			p := f.item(t, item.ID)
			return p.Status == "waiting_model" && p.ConversationID == ""
		})
		got := f.item(t, item.ID)
		if got.Attempts != 0 || got.EmptyCount != 0 || got.InputDigest != item.InputDigest {
			t.Fatalf("额度暂停应保留原输入且不计作回答，实际 %+v", got)
		}
		next := f.clock.options().Now().Add(time.Hour)
		requireCurationRulePause(t, f, "provider_quota", &next)
		requireCurationRuleRequestCount(t, f, 1)
	})

}
