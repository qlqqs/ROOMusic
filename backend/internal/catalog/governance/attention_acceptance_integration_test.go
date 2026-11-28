package governance

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/fieldlayers"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func refreshAttentionFixture(t *testing.T, f *correctionFixture, ids ...string) {
	t.Helper()
	tx, err := f.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := fieldlayers.RefreshReleases(t.Context(), tx, ids); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func setAttentionWorkState(f *correctionFixture, id, status string) {
	f.t.Helper()
	f.exec(`INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
		VALUES('release',$1,1,'synthetic-attention',$2)
		ON CONFLICT(subject,target_id) DO UPDATE SET status=excluded.status`, id, status)
}

func seedAttentionOperation(f *correctionFixture, id, kind string) string {
	f.t.Helper()
	op := uuid.New()
	f.exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id,origin)
		VALUES($1,$2,$3,'release',$4,$5,'attention-fixture',1,2,'{}','{}','{}','fixture','{"provider":"model_correction"}')`,
		op, f.actorID, kind, id, uuid.New())
	return op
}

func setAttentionScope(f *correctionFixture, id, key, status string) {
	f.t.Helper()
	f.exec(`INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,model)
		VALUES($1,ARRAY[$2::uuid],'synthetic-file-digest',$3,'synthetic-model')
		ON CONFLICT(directory_key) DO UPDATE SET status=excluded.status,
		finished_at=CASE WHEN excluded.status='done' THEN now() END`, key, id, status)
}

func setAttentionExternal(f *correctionFixture, id, field, value, scanBasis string) string {
	f.t.Helper()
	op := seedAttentionOperation(f, id, "release_auto_correction")
	f.exec(`INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		VALUES($1,$2,'musicbrainz','set',$3::jsonb,$4,$5::jsonb,4)
		ON CONFLICT(release_id,field,source) DO UPDATE SET value=excluded.value,operation_id=excluded.operation_id,scan_basis=excluded.scan_basis`,
		id, field, value, op, scanBasis)
	return op
}

func setAttentionRejection(f *correctionFixture, id, target, field, value string) {
	f.t.Helper()
	key := "rejection-" + id
	setAttentionScope(f, id, key, "done")
	f.exec(`UPDATE curation_correction_scopes SET result=jsonb_build_array(jsonb_build_object(
		'target',$2::text,'field',$3::text,'value',$4::text,'accepted',false,'reason','quote_not_found',
		'source',jsonb_build_object('tag','DATE','quote',$4::text))) WHERE directory_key=$1`,
		key, target, field, value)
}

func attentionYears(f *correctionFixture, id string, otherYear int) {
	f.t.Helper()
	f.exec(`INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates,reason,candidate_track_counts)
		VALUES($1,'year','"2026"','tag','medium','uncertain_apply','majority_v1',jsonb_build_array('2026'::text,$2::int::text),'inconsistent_candidates','[2,1]')
		ON CONFLICT(release_id,field_key) DO UPDATE SET candidates=excluded.candidates,observed_at=now()`, id, otherYear)
}

func recordAttentionMatch(f *correctionFixture, id string) string {
	f.t.Helper()
	op := seedAttentionOperation(f, id, "external_link")
	f.exec(`INSERT INTO curation_release_match_results(release_id,source,status,match_operation_id)
		VALUES($1,'musicbrainz','matched',$2)`, id, op)
	return op
}

func linkAttentionRelease(f *correctionFixture, id, op string) string {
	f.t.Helper()
	link := uuid.New()
	f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id)
		VALUES($1,'musicbrainz','release',$2,$3,'tag_id','certain',$4)`, link, id, uuid.New(), op)
	return link
}

func checkAttention(t *testing.T, f *correctionFixture, id string, want ...string) {
	t.Helper()
	detail := f.releaseIssues(id)
	var open []string
	for _, field := range detail.Fields {
		if field.Status == IssueStatusOpen {
			open = append(open, field.Issue)
		}
	}
	if detail.Grouping != nil && detail.Grouping.Status == IssueStatusOpen {
		open = append(open, IssueGrouping)
	}
	if detail.MissingTracks != nil {
		for _, track := range detail.MissingTracks.Tracks {
			if !track.Reviewed {
				open = append(open, "missing:"+track.ID)
			}
		}
	}
	slices.Sort(open)
	slices.Sort(want)
	if !slices.Equal(open, want) || detail.Release.AttentionCount != int64(len(want)) {
		t.Errorf("发行 %s 待办 = %v，attention_count = %d，期望 %v、%d", detail.Release.Title, open, detail.Release.AttentionCount, want, len(want))
	}
}

func TestPostgreSQLAttentionFieldItemLifecycle(t *testing.T) {
	for _, kind := range []string{"uncertain", "model_external_mismatch", "model_rejected"} {
		t.Run(kind, func(t *testing.T) {
			f := newCorrectionFixture(t)
			id := f.visibleRelease("字段生命周期").releaseID
			f.exec(`UPDATE releases SET label='扫描厂牌' WHERE id=$1`, id)
			field := "year"
			var changeBasis func()
			switch kind {
			case "uncertain":
				attentionYears(f, id, 2025)
				changeBasis = func() { attentionYears(f, id, 2024) }
			case "model_external_mismatch":
				field = "label"
				op := seedAttentionOperation(f, id, "release_auto_correction")
				f.exec(`INSERT INTO release_unscoped_model_values(release_id,field,source,mode,value,operation_id,writer_level,scan_basis)
					VALUES($1,'label','library_evidence','set','"模型厂牌"',$2,1,'"扫描厂牌"')`, id, op)
				setAttentionExternal(f, id, field, `"外部厂牌"`, `"扫描厂牌"`)
				changeBasis = func() { setAttentionExternal(f, id, field, `"另一个外部厂牌"`, `"扫描厂牌"`) }
			case "model_rejected":
				setAttentionRejection(f, id, id, field, "2030")
				changeBasis = func() { setAttentionRejection(f, id, id, field, "2031") }
			}
			setAttentionWorkState(f, id, "unmatched")
			refreshAttentionFixture(t, f, id)
			issue := kind + ":" + field
			checkAttention(t, f, id, issue)
			if kind == "model_external_mismatch" {
				fields := f.releaseIssues(id).Fields
				if len(fields) != 1 || fields[0].Value == nil || *fields[0].Value != "模型厂牌" ||
					!slices.Equal(fields[0].Candidates, []string{"模型厂牌", "外部厂牌"}) {
					t.Errorf("模型与外部不一致的详情 = %+v，期望显示模型厂牌并保留外部候选", fields)
				}
			}

			// 人工修正经真实操作执行器写入，清除修正后再次显示问题。
			change := rawChange("set", "2024")
			if field == "label" {
				change = rawChange("set", `"人工厂牌"`)
			}
			changes, err := ParseCorrectionChanges(map[string]RawCorrectionChange{field: change})
			if err != nil {
				t.Fatal(err)
			}
			f.mustCorrect(id, f.revisionOf(id), changes)
			checkAttention(t, f, id)
			changes, err = ParseCorrectionChanges(map[string]RawCorrectionChange{field: rawChange("clear", "")})
			if err != nil {
				t.Fatal(err)
			}
			f.mustCorrect(id, f.revisionOf(id), changes)
			checkAttention(t, f, id, issue)

			f.mustReview(id, issue, IssueReview)
			checkAttention(t, f, id)
			changeBasis()
			refreshAttentionFixture(t, f, id)
			checkAttention(t, f, id, issue)

			// 外部确证的是当前显示值。不同的外部值会重新触发相应问题。
			value := `2026`
			otherValue := `2023`
			scanBasis := value
			if field == "label" {
				value, otherValue, scanBasis = `"模型厂牌"`, `"第三个外部厂牌"`, `"扫描厂牌"`
			}
			setAttentionWorkState(f, id, "matched")
			linkAttentionRelease(f, id, recordAttentionMatch(f, id))
			setAttentionExternal(f, id, field, value, scanBasis)
			refreshAttentionFixture(t, f, id)
			checkAttention(t, f, id)
			setAttentionExternal(f, id, field, otherValue, scanBasis)
			refreshAttentionFixture(t, f, id)
			if kind == "model_external_mismatch" {
				checkAttention(t, f, id, issue)
			} else {
				checkAttention(t, f, id, issue, "model_external_mismatch:"+field)
			}
		})
	}
}

func TestPostgreSQLAttentionGroupingManualJoin(t *testing.T) {
	f := newCorrectionFixture(t)
	left, right := f.visibleRelease("同目录版本甲"), f.visibleRelease("同目录版本乙")
	f.exec(`UPDATE releases SET relative_directory='synthetic' WHERE id=ANY($1::uuid[])`, []string{left.releaseID, right.releaseID})
	f.exec(`UPDATE tracks t SET relative_path='synthetic/'||t.relative_path
		FROM media m WHERE t.medium_id=m.id AND m.release_id=ANY($1::uuid[])`, []string{left.releaseID, right.releaseID})
	for _, release := range []placementRelease{left, right} {
		f.groupingConflict(release.releaseID, `["synthetic/track-2.flac","synthetic/track-4.flac"]`)
		setAttentionWorkState(f, release.releaseID, "unmatched")
		checkAttention(t, f, release.releaseID, IssueGrouping)
	}
	f.mustChangeGroup(left.releaseID, f.revisionOf(left.releaseID), GroupJoin, right.groupID)
	if f.groupOf(left.releaseID) != right.groupID {
		t.Fatal("夹具中的人工归组没有把两个版本归入同一专辑")
	}
	checkAttention(t, f, left.releaseID)
	checkAttention(t, f, right.releaseID)
}

func TestPostgreSQLAttentionTrackRejectionLifecycle(t *testing.T) {
	f := newCorrectionFixture(t)
	release := f.release("曲目拒绝")
	id := release.releaseID
	track := f.track(release, "扫描曲名", "present", 120)
	var path string
	if err := f.database.QueryRowContext(t.Context(), `SELECT relative_path FROM tracks WHERE id=$1`, track).Scan(&path); err != nil {
		t.Fatal(err)
	}
	fileID := operations.Fingerprint([]string{f.rootID, path})
	setAttentionRejection(f, id, fileID, "title", "模型曲名")
	setAttentionWorkState(f, id, "unmatched")
	refreshAttentionFixture(t, f, id)
	issue := "model_rejected:" + track + ":title"
	checkAttention(t, f, id, issue)
	detail := f.releaseIssues(id)
	if len(detail.Fields) != 1 || detail.Fields[0].TrackID == nil || *detail.Fields[0].TrackID != track ||
		detail.Fields[0].Kind != "model_rejected" || !slices.Equal(detail.Fields[0].Candidates, []string{"模型曲名"}) {
		t.Errorf("曲目问题详情 = %+v，期望曲目 %s 的被拒标题候选", detail.Fields, track)
	}
	var rejectionEvidence bool
	err := f.database.QueryRowContext(t.Context(), `SELECT basis @> jsonb_build_object('field','title','checks',
			jsonb_build_array(jsonb_build_object('directory_key',$3::text,'source_digest','synthetic-file-digest','model','synthetic-model',
				'result',jsonb_build_object('target',$4::text,'value','模型曲名','accepted',false,'reason','quote_not_found',
					'source',jsonb_build_object('tag','DATE','quote','模型曲名')))))
		FROM catalog_attention_items WHERE release_id=$1 AND track_id=$2 AND kind='model_rejected'`,
		id, track, "rejection-"+id, fileID).Scan(&rejectionEvidence)
	if err != nil || !rejectionEvidence {
		t.Errorf("模型被拒的依据包含拒绝结果、引文和范围 = %v，期望 true，错误 %v", rejectionEvidence, err)
	}
	f.mustReview(id, issue, IssueReview)
	checkAttention(t, f, id)
	setAttentionRejection(f, id, fileID, "title", "另一个被拒曲名")
	checkAttention(t, f, id, issue)
}

func TestPostgreSQLAttentionGroupingAndMissingLifecycle(t *testing.T) {
	f := newCorrectionFixture(t)
	release := f.visibleRelease("归组与缺失")
	id := release.releaseID
	missing := f.track(release, "离线曲目", "missing", 12)
	f.groupingConflict(id, `["synthetic/a.flac","synthetic/b.flac"]`)
	setAttentionWorkState(f, id, "conflict")
	refreshAttentionFixture(t, f, id)
	checkAttention(t, f, id, IssueGrouping, "missing:"+missing)
	var groupingBasis, missingBasis bool
	err := f.database.QueryRowContext(t.Context(), `SELECT
		(SELECT basis @> '{"reason":"same_directory_conflict","source_refs":["synthetic/a.flac","synthetic/b.flac"]}'
		 FROM catalog_attention_items WHERE release_id=$1 AND kind='grouping'),
		(SELECT a.basis @> jsonb_build_object('source_root_id',t.source_root_id,'relative_path',t.relative_path,
		 'seen_at',(extract(epoch FROM t.observed_at)*1000000)::bigint)
		 FROM catalog_attention_items a JOIN tracks t ON t.id=a.track_id WHERE a.release_id=$1 AND a.kind='missing' AND t.id=$2)`,
		id, missing).Scan(&groupingBasis, &missingBasis)
	if err != nil || !groupingBasis || !missingBasis {
		t.Errorf("归组依据与缺失来源记录 = %v / %v，期望均保留来源事实，错误 %v", groupingBasis, missingBasis, err)
	}

	f.mustReview(id, IssueGrouping, IssueReview)
	checkAttention(t, f, id, "missing:"+missing)
	f.mustReview(id, IssueMissingTracks, IssueReview)
	checkAttention(t, f, id)

	// 同一曲目在恢复后再次缺失，最后看到的时间推进。
	f.exec(`UPDATE release_grouping_evidence SET reason='' WHERE release_id=$1`, id)
	f.exec(`UPDATE tracks SET source_status='present',observed_at=observed_at+interval '1 minute' WHERE id=$1`, missing)
	refreshAttentionFixture(t, f, id)
	detail := f.releaseIssues(id)
	if detail.Grouping != nil || detail.MissingTracks != nil {
		t.Errorf("归组纠正、文件恢复后详情仍有归组或缺失记录：%+v / %+v", detail.Grouping, detail.MissingTracks)
	}
	f.groupingConflict(id, `["synthetic/a.flac","synthetic/c.flac"]`)
	f.exec(`UPDATE tracks SET source_status='missing' WHERE id=$1`, missing)
	refreshAttentionFixture(t, f, id)
	checkAttention(t, f, id, IssueGrouping, "missing:"+missing)
}

func TestPostgreSQLAttentionModelAndFallbackExclusions(t *testing.T) {
	f := newCorrectionFixture(t)
	release := f.release("扫描专辑")
	id := release.releaseID
	track := f.track(release, "扫描曲目", "present", 120)
	otherTrack := f.track(release, "文件名推断曲目", "present", 120)
	f.uncertainField(id, "title", "扫描专辑", []string{"扫描专辑", "第二专辑名"})
	f.uncertainField(id, "album_artist", "专辑艺术家", []string{"专辑艺术家"})
	f.exec(`UPDATE release_field_decisions SET reason='inferred_value',selected_source='display_fallback'
		WHERE release_id=$1 AND field_key='album_artist'`, id)
	scan := uuid.New()
	f.exec(`INSERT INTO scan_runs(id,status,started_at) VALUES($1,'succeeded',now())`, scan)
	f.exec(`INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES($1,$3,'title','default_fallback',true,'扫描曲目'),
		      ($1,$3,'track_number','model_inferred',true,'1'),
		      ($1,$3,'disc_number','folder_structure',true,'1'),
		      ($2,$3,'disc_number','album_title',true,'1'),
		      ($2,$3,'title','filename_fallback',true,'文件名推断曲目')`, track, otherTrack, scan)

	// 模型改写了无冲突的标签艺人，同时照抄有冲突的专辑名。
	op := seedAttentionOperation(f, id, "model_correction")
	f.exec(`INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,model,operation_id,finished_at)
		VALUES('synthetic',ARRAY[$1::uuid],'fixture','done','synthetic-model',$2,now())`, id, op)
	f.exec(`INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,display_field,before_value,value,sources,operation_id,scan_basis)
		VALUES('synthetic','fixture',$1,NULL,'album','title','扫描专辑','扫描专辑','[{"tag":"ALBUM","quote":"扫描专辑"}]',$3,'"扫描专辑"'),
		      ('synthetic','fixture',$1,$2,'artist','artist','艺术家','模型修正艺人','[{"tag":"ARTIST","quote":"模型修正艺人"}]',$3,'"艺术家"')`, id, track, op)
	f.exec(`INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES($1,$2,'artist','tag',false,'艺术家')`, track, scan)

	setAttentionWorkState(f, id, "unmatched")
	refreshAttentionFixture(t, f, id)
	checkAttention(t, f, id, "uncertain:title")
	var actualModelRows int
	if err := f.database.QueryRowContext(t.Context(), `SELECT count(*) FROM catalog_field_layers
		WHERE release_id=$1 AND operation_id=$2 AND layer='model' AND valid
		  AND ((track_id IS NULL AND field='title' AND value='"扫描专辑"') OR
		       (track_id=$3 AND field='artist' AND value='"模型修正艺人"' AND shown))`, id, op, track).Scan(&actualModelRows); err != nil || actualModelRows != 2 {
		t.Fatalf("夹具中实际有效的照抄与改标签模型值 = %d，期望 2，错误 %v", actualModelRows, err)
	}
}

func TestPostgreSQLAttentionLegacyCases(t *testing.T) {
	f := newCorrectionFixture(t)
	scan := uuid.New()
	f.exec(`INSERT INTO scan_runs(id,status,started_at) VALUES($1,'succeeded',now())`, scan)
	for _, status := range []string{"unmatched", "conflict", "query_error"} {
		t.Run("two_years_"+status, func(t *testing.T) {
			release := f.release("合成年份冲突")
			id := release.releaseID
			first := f.track(release, "甲", "present", 120)
			second := f.track(release, "乙", "present", 120)
			third := f.track(release, "丙", "present", 120)
			f.exec(`INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
				VALUES($1,$4,'year','tag',false,'2026'),($2,$4,'year','tag',false,'2026'),($3,$4,'year','tag',false,'2025')`,
				first, second, third, scan)
			attentionYears(f, id, 2025)
			refreshAttentionFixture(t, f, id)
			setAttentionWorkState(f, id, status)
			checkAttention(t, f, id, "uncertain:year")
		})
	}

	artistRelease := f.release("合成推断艺人")
	track := f.track(artistRelease, "合成曲名", "present", 120)
	f.exec(`UPDATE tracks SET artist='合成甲 & 合成乙' WHERE id=$1`, track)
	artist := artistRelease.releaseID
	f.uncertainField(artist, "artist", "艺术家", []string{"艺术家"})
	f.uncertainField(artist, "album_artist", "专辑艺术家", []string{"专辑艺术家"})
	f.exec(`UPDATE release_field_decisions SET selected_source='filename_fallback',reason='inferred_value' WHERE release_id=$1`, artist)
	f.exec(`INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES($1,$2,'artist','filename_fallback',true,'合成甲 & 合成乙')`, track, scan)

	titleRelease := f.release("合成双专辑名")
	title := titleRelease.releaseID
	first := f.track(titleRelease, "甲", "present", 120)
	second := f.track(titleRelease, "乙", "present", 120)
	f.exec(`INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES($1,$3,'album','tag',false,'合成双专辑名'),($2,$3,'album','tag',false,'另一个专辑名')`, first, second, scan)
	f.uncertainField(title, "title", "合成双专辑名", []string{"合成双专辑名", "另一个专辑名"})
	for _, tc := range []struct {
		name, id, softDifference string
		want                     []string
	}{
		{"inferred_artists", artist, "artist_mismatch", nil},
		{"two_album_titles", title, "title_mismatch", []string{"uncertain:title"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refreshAttentionFixture(t, f, tc.id)
			setAttentionWorkState(f, tc.id, "matched")
			op := recordAttentionMatch(f, tc.id)
			checkAttention(t, f, tc.id, tc.want...)
			linkAttentionRelease(f, tc.id, op)
			if tc.id == artist {
				link := uuid.New()
				f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id)
					VALUES($1,'musicbrainz','track',$2,$3,'tag_id','certain',$4)`, link, track, uuid.New(), op)
				f.exec(`INSERT INTO release_match_credit_parts(release_id,track_id,role,position,local_text,name,artist_mbid,basis_link_id,operation_id)
					VALUES($1,$2,'track_artist',1,'合成甲 & 合成乙','合成甲',$3,$5,$6),
					      ($1,$2,'track_artist',2,'合成甲 & 合成乙','合成乙',$4,$5,$6)`,
					tc.id, track, uuid.New(), uuid.New(), link, op)
			}

			// 非名字软差异不影响名字核实，并触发本次匹配的重新判定。
			f.exec(`UPDATE curation_release_match_results SET accepted_differences=ARRAY['barcode_mismatch'] WHERE release_id=$1`, tc.id)
			checkAttention(t, f, tc.id)
			f.exec(`UPDATE curation_release_match_results SET accepted_differences=ARRAY[$2::text] WHERE release_id=$1`, tc.id, tc.softDifference)
			checkAttention(t, f, tc.id, tc.want...)
			f.exec(`UPDATE curation_release_match_results SET accepted_differences='{}' WHERE release_id=$1`, tc.id)
			checkAttention(t, f, tc.id)
		})
	}
}

func TestPostgreSQLAttentionExternalVerificationRequiresCurrentMatch(t *testing.T) {
	f := newCorrectionFixture(t)
	id := f.visibleRelease("历史外部年份").releaseID
	attentionYears(f, id, 2025)
	op := recordAttentionMatch(f, id)
	link := linkAttentionRelease(f, id, op)
	setAttentionExternal(f, id, "year", "2026", "2026")
	setAttentionWorkState(f, id, "matched")
	refreshAttentionFixture(t, f, id)
	checkAttention(t, f, id)

	t.Run("retained_value_after_match_conflict", func(t *testing.T) {
		setAttentionWorkState(f, id, "conflict")
		f.exec(`UPDATE curation_release_match_results SET status='conflict',conflicts=ARRAY['tag_text_mismatch'] WHERE release_id=$1`, id)
		checkAttention(t, f, id, "uncertain:year")
	})
	t.Run("retained_value_without_link", func(t *testing.T) {
		f.exec(`UPDATE curation_release_match_results SET status='matched',conflicts='{}' WHERE release_id=$1`, id)
		setAttentionWorkState(f, id, "matched")
		f.exec(`DELETE FROM external_links WHERE id=$1`, link)
		checkAttention(t, f, id, "uncertain:year")
	})
}

func TestPostgreSQLAttentionTrackArtistWithMatchedNameEvidence(t *testing.T) {
	f := newCorrectionFixture(t)
	release := f.release("合成单艺人曲目")
	id := release.releaseID
	track := f.track(release, "合成曲名", "present", 120)
	scan := uuid.New()
	f.exec(`INSERT INTO scan_runs(id,status,started_at) VALUES($1,'succeeded',now())`, scan)
	f.exec(`INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES($1,$2,'artist','filename_fallback',true,'艺术家')`, track, scan)
	setAttentionWorkState(f, id, "unmatched")
	refreshAttentionFixture(t, f, id)
	checkAttention(t, f, id)

	// 单艺人匹配有录音对应和逐字段的名字核对记录，无需拆分署名。
	op := recordAttentionMatch(f, id)
	linkAttentionRelease(f, id, op)
	link, recording := uuid.New(), uuid.New()
	f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id)
		VALUES($1,'musicbrainz','track',$2,$3,'tag_id','certain',$4)`, link, track, recording, op)
	f.exec(`INSERT INTO curation_match_names(release_id,target_type,target_id,field,mb_value,external_id,basis_link_id,basis_operation_id)
		VALUES($1,'track',$2,'artist','艺术家',$3,$4,$5)`, id, track, recording, link, op)
	setAttentionWorkState(f, id, "matched")
	refreshAttentionFixture(t, f, id)
	checkAttention(t, f, id)
}

func TestPostgreSQLAttentionProcessingGate(t *testing.T) {
	f := newCorrectionFixture(t)
	id := f.visibleRelease("合成整理过程").releaseID
	attentionYears(f, id, 2025)
	f.exec(`UPDATE curation_settings SET model='synthetic-model' WHERE id=1`)
	refreshAttentionFixture(t, f, id)

	check := func(step string, processing, open int64) {
		t.Helper()
		page := f.listIssues(IssueStatusOpen, IssueCategoryFields, 1, 10)
		detail := f.releaseIssues(id)
		if page.Summary.Processing != processing || page.Total != open || int64(len(page.Items)) != open ||
			page.Summary.Open.All != open || detail.Release.AttentionCount != open || int64(len(detail.Fields)) != open {
			t.Errorf("%s：整理中 = %d，列表 = %d/%d，全部待办版本 = %d，attention_count = %d，字段条目 = %d，期望整理中 %d、待办 %d",
				step, page.Summary.Processing, page.Total, len(page.Items), page.Summary.Open.All, detail.Release.AttentionCount, len(detail.Fields), processing, open)
		}
	}
	check("无修正范围及识别状态", 1, 0)
	setAttentionWorkState(f, id, "unmatched")
	check("识别结束但尚无修正范围", 1, 0)
	setAttentionScope(f, id, "first", "done")
	setAttentionScope(f, id, "second", "waiting")
	check("部分修正范围仍等待", 1, 0)
	setAttentionScope(f, id, "second", "done")
	check("所有修正范围与识别均结束", 0, 1)
	setAttentionWorkState(f, id, "try_later")
	check("修正完但识别等待重试", 1, 0)
	setAttentionWorkState(f, id, "query_error")
	check("识别以查询出错结束", 0, 1)

	setAttentionScope(f, id, "second", "waiting")
	check("修正范围重新等待", 1, 0)
	f.exec(`UPDATE curation_settings SET model='' WHERE id=1`)
	check("没有模型且识别已有结论", 0, 1)
	setAttentionWorkState(f, id, "pending")
	check("没有模型但识别待运行", 1, 0)
	setAttentionWorkState(f, id, "conflict")
	check("没有模型且识别以冲突结束", 0, 1)

	f.exec(`DELETE FROM curation_work_states WHERE subject='release' AND target_id=$1`, id)
	check("历史发行没有任何识别结论", 1, 0)
	f.exec(`INSERT INTO curation_release_match_results(release_id,source,status) VALUES($1,'musicbrainz','unmatched')`, id)
	check("历史发行保留了识别结论", 0, 1)
}

func TestPostgreSQLAttentionStructuredBasisAndTimestamp(t *testing.T) {
	f := newCorrectionFixture(t)
	id := f.visibleRelease("结构化依据").releaseID
	attentionYears(f, id, 2025)
	setAttentionWorkState(f, id, "conflict")
	externalOp := setAttentionExternal(f, id, "year", `2024`, `2026`)
	snapshot := uuid.New()
	f.exec(`INSERT INTO external_snapshots(id,source,entity_type,entity_id,request,body,fetched_at)
		VALUES($1,'musicbrainz','release',$2,'/synthetic','{"date":"2024"}',now())`, snapshot, uuid.New())
	f.exec(`UPDATE release_external_values SET snapshot_id=$2 WHERE operation_id=$1`, externalOp, snapshot)
	modelOp := seedAttentionOperation(f, id, "model_correction")
	f.exec(`INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,model,operation_id,finished_at)
		VALUES('synthetic-basis',ARRAY[$1::uuid],'fixture','done','synthetic-model',$2,now())`, id, modelOp)
	f.exec(`INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,before_value,value,sources,operation_id,scan_basis)
		VALUES('synthetic-basis','fixture',$1,'year','2026','2026','[{"tag":"DATE","quote":"2026"}]',$2,'2026')`, id, modelOp)
	refreshAttentionFixture(t, f, id)

	read := func() (json.RawMessage, time.Time) {
		t.Helper()
		var basis json.RawMessage
		var detected time.Time
		err := f.database.QueryRowContext(t.Context(), `SELECT basis,detected_at FROM catalog_attention_items
			WHERE release_id=$1 AND track_id IS NULL AND kind='uncertain' AND field='year'`, id).Scan(&basis, &detected)
		if err != nil {
			t.Fatal(err)
		}
		return basis, detected
	}
	f.exec(`UPDATE catalog_attention_items SET detected_at='2026-01-02T03:04:05Z'
		WHERE release_id=$1 AND kind='uncertain' AND field='year'`, id)
	before, firstSeen := read()
	var basis struct {
		Field, Reason string
		Candidates    []string
		TrackCounts   []int `json:"candidate_track_counts"`
		Shown         int
		Layers        []struct {
			Field, Layer, Source string
			Value, Rank          int
			Shown, Valid         bool
			Evidence             json.RawMessage
			OperationID          *string `json:"operation_id"`
		}
		Decisions []struct {
			Field  string `json:"field_key"`
			Source string `json:"selected_source"`
		}
	}
	if err := json.Unmarshal(before, &basis); err != nil {
		t.Fatal(err)
	}
	if basis.Field != "year" || basis.Shown != 2026 || basis.Reason != "inconsistent_candidates" ||
		!slices.Equal(basis.Candidates, []string{"2026", "2025"}) || !slices.Equal(basis.TrackCounts, []int{2, 1}) ||
		len(basis.Decisions) != 1 || basis.Decisions[0].Field != "year" || basis.Decisions[0].Source != "tag" {
		t.Errorf("年份条目缺少结构化扫描依据：%s", before)
	}
	if len(basis.Layers) != 3 {
		t.Fatalf("年份依据包含 %d 层，期望模型、扫描和外部三层：%s", len(basis.Layers), before)
	}
	model, scanned, external := basis.Layers[0], basis.Layers[1], basis.Layers[2]
	var citations []struct{ Tag, Quote string }
	if err := json.Unmarshal(model.Evidence, &citations); err != nil || len(citations) != 1 || citations[0].Tag != "DATE" || citations[0].Quote != "2026" ||
		model.Field != "year" || model.Layer != "model" || model.Source != "model_correction" || model.Value != 2026 ||
		!model.Valid || !model.Shown || model.OperationID == nil || *model.OperationID != modelOp || model.Rank >= scanned.Rank {
		t.Errorf("模型层未保留原值、显示状态或标签出处：%s，错误 %v", before, err)
	}
	var evidence struct {
		SnapshotID string `json:"snapshot_id"`
	}
	if err := json.Unmarshal(external.Evidence, &evidence); err != nil || evidence.SnapshotID != snapshot {
		t.Errorf("外部层快照出处 = %s，期望快照 %s，错误 %v", external.Evidence, snapshot, err)
	}
	if scanned.Field != "year" || scanned.Layer != "scan" || scanned.Source != "tag" || scanned.Value != 2026 || !scanned.Valid ||
		scanned.Shown || scanned.OperationID != nil || len(scanned.Evidence) == 0 || string(scanned.Evidence) == "null" ||
		external.Field != "year" || external.Layer != "external" || external.Source != "musicbrainz" || external.Value != 2024 ||
		!external.Valid || external.Shown || external.OperationID == nil || *external.OperationID != externalOp || scanned.Rank >= external.Rank {
		t.Errorf("扫描与外部层未保留原值、显示状态或出处：%s", before)
	}
	basisToken := f.issueBasis(id, "uncertain:year")
	attentionYears(f, id, 2025)
	refreshAttentionFixture(t, f, id)
	unchanged, stillFirstSeen := read()
	if string(unchanged) != string(before) || !stillFirstSeen.Equal(firstSeen) || f.issueBasis(id, "uncertain:year") != basisToken {
		t.Errorf("重复刷新同一依据后记录改变：%s / %v → %s / %v", before, firstSeen, unchanged, stillFirstSeen)
	}
	attentionYears(f, id, 2023)
	refreshAttentionFixture(t, f, id)
	changed, newSeen := read()
	if string(changed) == string(before) || !newSeen.After(firstSeen) || f.issueBasis(id, "uncertain:year") == basisToken {
		t.Errorf("候选变化后依据、时间与核对令牌应一起变化：%s / %v → %s / %v", before, firstSeen, changed, newSeen)
	}
}
