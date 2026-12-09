package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 完整刷新先删除该发行的字段行。只记含发行字段的 DELETE，排除按曲目清理旧归属的语句。
func installReleaseRefreshCounter(t *testing.T, app *integrationTestApplication) {
	t.Helper()
	mustExec(t, app, `CREATE TABLE test_release_refreshes(release_id uuid NOT NULL);
		CREATE FUNCTION test_count_release_refresh() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO test_release_refreshes SELECT DISTINCT release_id FROM removed_fields WHERE track_id IS NULL;
			RETURN NULL;
		END $$;
		CREATE TRIGGER test_count_release_refresh AFTER DELETE ON catalog_field_layers
		REFERENCING OLD TABLE AS removed_fields FOR EACH STATEMENT EXECUTE FUNCTION test_count_release_refresh();`)
}

func seedBatchRefreshRelease(t *testing.T, f *curationFixture, count int) (string, []string) {
	t.Helper()
	ids, status := make([]string, count), make([]string, count)
	for i := range ids {
		ids[i], status[i] = uuid.New(), "present"
	}
	id, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{
		title: "合成批量发行", artist: "合成艺人", tracks: status, trackIDs: ids,
	})
	return id, ids
}

func seedBatchCorrectionConflict(t *testing.T, app *integrationTestApplication, release string) {
	t.Helper()
	mustExec(t, app, `INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates,reason)
		VALUES($1,'label',NULL,'tag','low','uncertain_apply','majority_v1','["合成甲厂牌","合成乙厂牌"]','tied_candidates')`, release)
}

func TestPostgreSQLBatchCorrectionRefresh(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	f.enable(t)
	release, tracks := seedBatchRefreshRelease(t, f, 15)
	scan := uuid.New()
	mustExec(t, app, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, scan)
	mustExec(t, app, `UPDATE tracks SET title='合成曲目 '||position||' (Live) [FLAC]',
		relative_path='合成批量发行/'||position||'.flac' WHERE id=ANY($1::uuid[])`, tracks)
	mustExec(t, app, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		SELECT id,$2,'title','tag',false,title FROM tracks WHERE id=ANY($1::uuid[])`, tracks, scan)
	refreshFixtureLayers(t, app, release)
	seedBatchCorrectionConflict(t, app, release)
	projectCorrections(t, app, release)
	run, item := claimCorrection(t, f.writer)
	if len(item.Releases) != 1 || len(item.Releases[0].Files) != len(tracks) {
		t.Fatalf("应领取同一发行的 15 首曲目：%+v", item.Releases)
	}
	fields := make([]curation.FillField, 0, len(tracks))
	for _, file := range item.Releases[0].Files {
		quote := file.Scan["title"]
		fields = append(fields, curation.FillField{Target: file.ID, Field: "title", Value: strings.TrimSuffix(quote, " [FLAC]"),
			Source: curation.FillCitation{File: file.ID, Tag: "title", Quote: quote}})
	}
	installReleaseRefreshCounter(t, app)
	batch := f.batch(t, "model")
	completeCorrection(t, f, run, batch, item, fields...)
	b3RequireCount(t, app, 15, `SELECT count(*) FROM catalog_field_layers
		WHERE release_id=$1 AND track_id=ANY($2::uuid[]) AND field='title' AND layer='model' AND shown`, release, tracks)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM test_release_refreshes WHERE release_id=$1`, release)

	const fieldVersions = `SELECT jsonb_agg(jsonb_build_array(ctid::text,xmin::text) ORDER BY ctid)::text
		FROM catalog_field_layers WHERE release_id=$1`
	before := programString(t, app, fieldVersions, release)
	owner := correctionScopeOperation(t, f, item)
	mustExec(t, app, `UPDATE curation_correction_scopes SET verify_version=1 WHERE directory_key=$1`, item.ID)
	requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE directory_key=$1 AND operation_id=$2 AND verify_version=$3`, item.ID, owner, curation.FillVerifyVersion)
	if after := programString(t, app, fieldVersions, release); before != after {
		t.Error("复核结论相同，但字段行的物理版本已变化")
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM test_release_refreshes WHERE release_id=$1`, release)
}

func TestPostgreSQLBatchCorrectionYearSkipsArtistProjection(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	f.enable(t)
	release, track := seedCorrectionRelease(t, app, f.rootID, "合成年份目录", "合成曲目")
	mustExec(t, app, `UPDATE tracks SET scan_tags='{"comments":[{"key":"COMMENT","value":"2024"}]}' WHERE id=$1`, track)
	refreshCorrectionArtists(t, f, release)
	const artistProjectionVersion = `SELECT xmin::text FROM artist_projection_releases WHERE release_id=$1`
	before := programString(t, app, artistProjectionVersion, release)
	seedBatchCorrectionConflict(t, app, release)
	projectCorrections(t, app, release)
	run, item := claimCorrection(t, f.writer)
	file := item.Releases[0].Files[0].ID
	completeCorrection(t, f, run, f.batch(t, "model"), item, curation.FillField{
		Target: release, Field: "year", Value: "2024", Source: curation.FillCitation{File: file, Tag: "COMMENT", Quote: "2024"},
	})
	b3RequireCount(t, app, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND year=2024`, release)
	if after := programString(t, app, artistProjectionVersion, release); before != after {
		t.Errorf("只改年份却重建了艺人投影，事务版本 %s → %s", before, after)
	}
}

func TestPostgreSQLBatchRevertExternalMatchRefresh(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	f.enable(t)
	release, tracks := seedBatchRefreshRelease(t, f, 15)
	external := uuid.New()
	links := []curation.LinkIntent{curationCLink("release", release, external)}
	for _, track := range tracks {
		links = append(links, curationCLink("track", track, uuid.New()))
	}
	linkOp := curationCApplyLinks(t, f, curationCLinkRequest(release, "", links...)).OperationID

	// 预置分别由发行和录音快照派生的字段，撤销会同时经过两种对象的清理路径。
	snapshot := insertMusicBrainzSnapshot(t, app, "musicbrainz", "release", external, "/ws/2/release/"+external, time.Now())
	mustExec(t, app, `INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id,writer_level,snapshot_id)
		VALUES($1,'label','musicbrainz','set','"合成厂牌"',$2,3,$3)`, release, linkOp, snapshot)
	mustExec(t, app, `WITH snapshots AS (
		INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at)
		SELECT 'musicbrainz','recording',external_id,'/ws/2/recording/'||external_id,
			jsonb_build_object('id',external_id),now()
		FROM external_links WHERE operation_id=$1 AND object_type='track'
		RETURNING id,entity_id
	)
	INSERT INTO track_external_values(track_id,field,source,mode,value,operation_id,writer_level,snapshot_id)
	SELECT l.object_id,'title','musicbrainz','set','"合成外部曲名"',$1,3,s.id
	FROM snapshots s JOIN external_links l ON l.external_id=s.entity_id
	WHERE l.operation_id=$1 AND l.object_type='track'`, linkOp)
	refreshFixtureLayers(t, app, release)
	b3RequireCount(t, app, 16, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND layer='external' AND source='musicbrainz'`, release)
	installReleaseRefreshCounter(t, app)
	f.undo(t, linkOp)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM test_release_refreshes WHERE release_id=$1`, release)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM external_links WHERE operation_id=$1`, linkOp)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND layer='external' AND source='musicbrainz'`, release)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM release_external_values WHERE operation_id=$1`, linkOp)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM track_external_values WHERE operation_id=$1`, linkOp)
}

func TestPostgreSQLBatchCorrectionRevertPagination(t *testing.T) {
	var results [2]string
	for i, scope := range []string{"all", "release"} {
		t.Run(scope, func(t *testing.T) {
			f := newCurationFixture(t)
			app := f.application
			release, tracks := seedBatchRefreshRelease(t, f, 120)
			const shownTitles = `SELECT jsonb_agg(te.title ORDER BY te.position)::text
				FROM track_effective te JOIN media m ON m.id=te.medium_id WHERE m.release_id=$1`
			scanned := programString(t, app, shownTitles, release)
			seedBatchCorrectionHistory(t, f, release, tracks)
			b3RequireCount(t, app, 120, `SELECT count(*) FROM catalog_field_layers
				WHERE release_id=$1 AND field='title' AND layer='model' AND shown`, release)
			installReleaseRefreshCounter(t, app)

			key := uuid.New()
			request := func(cursor string) json.RawMessage {
				t.Helper()
				body := map[string]string{"scope": scope}
				if cursor != "" {
					body["cursor"] = cursor
				}
				if scope == "release" {
					body["release_id"] = release
				}
				response := app.request(t, http.MethodPost, curationBase+"/corrections/revert", body, &f.admin, idempotencyHeader(key))
				if response.Code != http.StatusOK {
					t.Fatalf("游标 %q：HTTP %d %s", cursor, response.Code, response.Body)
				}
				return response.Body.Bytes()
			}

			pages := []int{50, 50, 20}
			if scope == "release" {
				pages = []int{120}
			}
			cursor, total := "", 0
			for page, want := range pages {
				result := request(cursor)
				total += want
				var next *string
				if page+1 < len(pages) {
					value := fmt.Sprint(total)
					next = &value
				}
				wantResult := curation.RevertResult{Reverted: want, Skipped: []curation.SkippedRevert{}, NextCursor: next}
				requireExternalJSON(t, result, wantResult)
				var received curation.RevertResult
				requireCurationOK(t, json.Unmarshal(result, &received))
				b3RequireCount(t, app, total, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND withdrawn_by IS NOT NULL`, release)
				b3RequireCount(t, app, page+1, `SELECT count(*) FROM test_release_refreshes WHERE release_id=$1`, release)

				requireExternalJSON(t, request(cursor), result)
				b3RequireCount(t, app, total, `SELECT count(*) FROM operations WHERE target_id=$1 AND operation_type='revert'`, release)
				b3RequireCount(t, app, page+1, `SELECT count(*) FROM test_release_refreshes WHERE release_id=$1`, release)
				if received.NextCursor != nil {
					cursor = *received.NextCursor
				}
			}
			b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND layer='model' AND (valid OR shown)`, release)
			if got := programString(t, app, shownTitles, release); got != scanned {
				t.Error("撤销后未恢复全部曲目的扫描标题")
			}
			b3RequireCount(t, app, 120, `SELECT count(*) FROM curation_suppressions WHERE target_id=ANY($1::uuid[]) AND subject='title'`, tracks)
			results[i] = programString(t, app, `SELECT jsonb_agg(jsonb_build_array(t.position,s.subject,s.value,undo.operation_type)
				ORDER BY t.position)::text FROM curation_correction_values v JOIN tracks t ON t.id=v.track_id
				JOIN operations undo ON undo.id=v.withdrawn_by
				JOIN curation_suppressions s ON s.target_id=t.id AND s.operation_id=undo.id WHERE v.release_id=$1`, release)
		})
	}
	if results[0] != results[1] {
		t.Error("分页和单次撤销产生的撤销归属或抑制值不一致")
	}
}

func seedBatchCorrectionHistory(t *testing.T, f *curationFixture, release string, tracks []string) {
	t.Helper()
	app := f.application
	// 每个操作持有一个独立的曲名槽位，并绑定同摘要的已完成范围。
	mustExec(t, app, `WITH input AS MATERIALIZED (
		SELECT id, position, title, '合成目录/'||position AS directory_key, gen_random_uuid() AS owner
		FROM tracks WHERE id=ANY($3::uuid[])
	), ops AS (
		INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
			expected_revision,result_revision,before_state,after_state,response,request_id,created_at)
		SELECT owner,$2,'model_correction','release',$1,gen_random_uuid(),'synthetic',1,2,'{}','{}','{}','synthetic',
			'2026-01-01T00:00:00Z'::timestamptz + position*interval '1 second' FROM input
	), scopes AS (
		INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,operation_id)
		SELECT directory_key,ARRAY[$1::uuid],'synthetic','done',owner FROM input
	)
	INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,before_value,value,sources,display_field,operation_id)
	SELECT directory_key,'synthetic',$1,id,'title',title,'合成修正曲目 '||position,'[]','title',owner FROM input`, release, f.admin.id, tracks)
	refreshFixtureLayers(t, app, release)
}
