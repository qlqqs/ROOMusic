package governance

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLAttentionDisplayedInferredValues(t *testing.T) {
	f := newCorrectionFixture(t)
	release := f.release("目录推断专辑名")
	id := release.releaseID
	track := f.track(release, "文件名推断曲名", "present", 120)
	tagged := f.track(release, "标签曲名", "present", 120)
	externalTrack := f.track(release, "Track 04", "present", 120)
	missing := f.track(release, "缺失的推断曲名", "missing", 120)
	f.uncertainField(id, "title", "目录推断专辑名", []string{"目录推断专辑名"})
	f.exec(`UPDATE release_field_decisions SET reason='inferred_value',selected_source='folder_fallback'
		WHERE release_id=$1 AND field_key='title'`, id)
	scan := uuid.New()
	f.exec(`INSERT INTO scan_runs(id,status,started_at) VALUES($1,'succeeded',now())`, scan)
	f.exec(`INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		SELECT t.id,$5,o.field,o.source,o.inferred,o.value
		FROM tracks t CROSS JOIN LATERAL (VALUES
			('title',CASE t.id WHEN $2 THEN 'tag' WHEN $4 THEN 'default_fallback' ELSE 'filename_fallback' END,t.id<>$2,t.title),
			('artist','filename_fallback',t.id=$1,t.artist),
			('disc_number','folder_structure',t.id=$1,'1'),
			('track_number','filename_fallback',t.id=$1,t.position::text)
		) o(field,source,inferred,value) WHERE t.id IN ($1,$2,$3,$4)`, track, tagged, missing, externalTrack, scan)
	setAttentionWorkState(f, id, "unmatched")
	refreshAttentionFixture(t, f, id)

	assertInferred := func(want ...string) {
		t.Helper()
		detail := f.releaseIssues(id)
		var keys []string
		for _, field := range detail.Fields {
			if field.Kind != "uncertain" || field.ReasonCode == nil || *field.ReasonCode != "inferred_value" ||
				field.Status != "open" || field.Basis == nil || *field.Basis == "" || !field.Reviewable {
				t.Fatalf("推断项缺少可核对的原因或依据：%+v", field)
			}
			keys = append(keys, field.Issue)
		}
		slices.Sort(keys)
		slices.Sort(want)
		if !slices.Equal(keys, want) || detail.MissingTracks == nil || detail.MissingTracks.Count != 1 ||
			detail.Release.AttentionCount != int64(len(want)+1) {
			t.Fatalf("推断项为 %v、待办计数 %d，期望 %v 与一首缺失曲目", keys, detail.Release.AttentionCount, want)
		}
	}
	prefix := "uncertain:" + track + ":"
	externalIssue := "uncertain:" + externalTrack + ":title"
	assertInferred("uncertain:title", prefix+"title", prefix+"artist", prefix+"disc_number", prefix+"track_number", externalIssue)

	f.exec(`UPDATE track_observations SET value='已失效的观察' WHERE track_id=$1 AND field_name='track_number'`, track)
	f.exec(`UPDATE release_field_decisions SET selected_value='"已失效的专辑名"' WHERE release_id=$1 AND field_key='title'`, id)
	refreshAttentionFixture(t, f, id)
	assertInferred(prefix+"title", prefix+"artist", prefix+"disc_number", externalIssue)
	f.exec(`UPDATE release_field_decisions SET selected_value=to_jsonb(title) FROM releases
		WHERE releases.id=$1 AND release_field_decisions.release_id=releases.id AND field_key='title'`, id)

	// 外部曲名与模型艺人实际成为显示值，人工修改发行与另一首曲目名称。
	f.correct(id, "title", "人工专辑名")
	manual := seedAttentionOperation(f, id, "track_correction")
	f.exec(`INSERT INTO track_corrections(track_id,field,mode,value,operation_id)
		VALUES($1,'title','set','"人工曲名"',$2)`, track, manual)
	external := seedAttentionOperation(f, id, "release_auto_correction")
	f.exec(`INSERT INTO track_external_values(track_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		VALUES($1,'title','musicbrainz','set','"外部曲名"',$2,'"Track 04"',4)`, externalTrack, external)
	model := seedAttentionOperation(f, id, "model_correction")
	f.exec(`INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,model,operation_id,finished_at)
		VALUES('inferred-scope',ARRAY[$1::uuid],'fixture','done','synthetic-model',$2,now())`, id, model)
	f.exec(`INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,display_field,before_value,value,sources,operation_id,scan_basis)
		VALUES('inferred-scope','fixture',$1,$2,'artist','artist','艺术家','模型艺人','[{"tag":"ARTIST","quote":"模型艺人"}]',$3,'"艺术家"')`, id, track, model)
	refreshAttentionFixture(t, f, id)
	assertInferred(prefix + "disc_number")
	for _, expected := range []struct{ id, field, layer, value string }{
		{track, "title", "manual", "人工曲名"},
		{track, "artist", "model", "模型艺人"},
		{externalTrack, "title", "external", "外部曲名"},
	} {
		var actualLayer, value string
		if err := f.database.QueryRowContext(t.Context(), `SELECT layer,value #>> '{}' FROM catalog_field_layers WHERE track_id=$1 AND field=$2 AND shown`,
			expected.id, expected.field).Scan(&actualLayer, &value); err != nil || actualLayer != expected.layer || value != expected.value {
			t.Fatalf("曲目 %s 显示 %s / %s，期望 %s / %s，查询错误 %v", expected.field, actualLayer, value, expected.layer, expected.value, err)
		}
	}
}

func TestPostgreSQLAttentionAlbumArtistRosterSources(t *testing.T) {
	f := newCorrectionFixture(t)
	scan := f.visibleRelease("扫描名单").releaseID
	model := f.visibleRelease("模型名单").releaseID
	both := f.visibleRelease("两路名单").releaseID
	peer := f.visibleRelease("同范围其他发行").releaseID
	for _, id := range []string{scan, model, both, peer} {
		setAttentionWorkState(f, id, "unmatched")
	}
	for _, id := range []string{scan, both} {
		f.exec(`UPDATE releases SET album_artist='Various Artists' WHERE id=$1`, id)
		f.exec(`INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates,reason)
			SELECT $1,field,'"Various Artists"','artist_distribution','high','auto_apply','album_artist_roster_v1',
				'["扫描甲 / 扫描乙"]',NULL FROM unnest(ARRAY['artist','album_artist']) field`, id)
	}
	f.exec(`INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,model,result,finished_at)
		VALUES('roster',ARRAY[$1::uuid,$2::uuid,$3::uuid],'fixture','done','synthetic-model',
		jsonb_build_array(
			jsonb_build_object('target',$1::text,'field','album_artist','value','模型甲 / 模型乙','accepted',true,'reason','album_artist_track_roster'),
			jsonb_build_object('target',$2::text,'field','album_artist','value','模型甲 / 模型乙','accepted',true,'reason','album_artist_track_roster')),now())`, model, both, peer)
	refreshAttentionFixture(t, f, scan, model, both, peer)
	checkAttention(t, f, peer)

	for _, tc := range []struct {
		id          string
		candidates  []string
		scan, model int
	}{
		{scan, []string{"扫描甲 / 扫描乙"}, 2, 0},
		{model, []string{"模型甲 / 模型乙"}, 0, 1},
		{both, []string{"扫描甲 / 扫描乙", "模型甲 / 模型乙"}, 2, 1},
	} {
		const issue = "uncertain:album_artist"
		detail := f.releaseIssues(tc.id)
		if len(detail.Fields) != 1 || detail.Release.AttentionCount != 1 {
			t.Fatalf("发行 %s 应只有一条名单问题：%+v", tc.id, detail)
		}
		field := detail.Fields[0]
		if field.Issue != issue || field.ReasonCode == nil || *field.ReasonCode != "album_artist_track_roster" ||
			!slices.Equal(field.Candidates, tc.candidates) || field.TrackID != nil {
			t.Fatalf("发行 %s 的名单字段或候选有误：%+v", tc.id, field)
		}
		var raw []byte
		if err := f.database.QueryRowContext(t.Context(), `SELECT basis FROM catalog_attention_items
			WHERE release_id=$1 AND kind='uncertain' AND field='album_artist'`, tc.id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var basis struct{ Decisions, Checks []json.RawMessage }
		if err := json.Unmarshal(raw, &basis); err != nil || len(basis.Decisions) != tc.scan || len(basis.Checks) != tc.model {
			t.Fatalf("名单依据未保留来源：%s，解析错误 %v", raw, err)
		}
		review := f.mustReview(tc.id, issue, IssueReview)
		refreshAttentionFixture(t, f, tc.id)
		after := f.releaseIssues(tc.id)
		if len(after.Fields) != 1 || after.Fields[0].Status != "reviewed" || after.Fields[0].Review == nil ||
			after.Fields[0].Review.OperationID != review.OperationID || after.Release.AttentionCount != 0 {
			t.Fatalf("名单同依据重算后应保持核对：%+v", after)
		}
	}
}

func TestPostgreSQLAttentionShelvedBasisUpdates(t *testing.T) {
	f := newCorrectionFixture(t)
	id := f.visibleRelease("搁置依据变化").releaseID
	peer := f.visibleRelease("其他发行").releaseID
	setAttentionWorkState(f, id, "unmatched")
	setAttentionWorkState(f, peer, "unmatched")
	setAttentionScope(f, id, "secondary", "shelved")
	setAttentionScope(f, id, "primary", "shelved")
	for _, tc := range []struct{ name, update string }{
		{"错误", "UPDATE curation_correction_scopes SET last_error='missing_row' WHERE directory_key='secondary'"},
		{"次数", "UPDATE curation_correction_scopes SET attempts=attempts+1 WHERE directory_key='secondary'"},
		{"模型", "UPDATE curation_correction_scopes SET model='replacement-model' WHERE directory_key='secondary'"},
		{"范围成员", "UPDATE curation_correction_scopes SET release_ids=ARRAY[$1::uuid] WHERE directory_key='secondary'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const issue = "correction_shelved"
			f.mustReview(id, issue, IssueReview)
			before := f.issueBasis(id, issue)
			if tc.name == "范围成员" {
				f.exec(tc.update, peer)
			} else {
				f.exec(tc.update)
			}
			after := f.releaseIssues(id)
			if after.CorrectionShelved == nil || after.CorrectionShelved.Basis == before || after.CorrectionShelved.Status != "open" ||
				after.Release.AttentionCount != 1 {
				t.Fatalf("搁置原因变化后应重新提醒：%+v", after)
			}
			if tc.name == "范围成员" {
				other := f.releaseIssues(peer)
				if len(after.CorrectionShelved.Scopes) != 1 || after.CorrectionShelved.Scopes[0].DirectoryKey != "primary" ||
					other.CorrectionShelved == nil || len(other.CorrectionShelved.Scopes) != 1 || other.CorrectionShelved.Scopes[0].DirectoryKey != "secondary" {
					t.Fatalf("范围成员替换应更新两个发行：%+v / %+v", after, other)
				}
			}
		})
	}
}
