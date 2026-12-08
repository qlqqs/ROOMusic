package ingest

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestPostgreSQLScanProjectionMaskedSearchChunks(t *testing.T) {
	f := newProjectionFixture(t)
	const n = 132
	albums := make([]*projectionAlbum, n)
	for i := range albums {
		albums[i] = newProjectionAlbum(fmt.Sprintf("Collection %03d", i), 1)
	}
	f.scan(albums...)
	slices.SortFunc(albums, func(a, b *projectionAlbum) int { return cmp.Compare(a.id, b.id) })
	// 让待比较集的首尾均有被遮盖对象，同时让实际发布集还需要第二组。
	manual := []*projectionAlbum{albums[0], albums[n-1]}
	for _, a := range manual {
		op := f.operation("release_correction", a.id)
		feedbackExec(t, f.db, `INSERT INTO release_corrections(release_id,field,mode,value,operation_id) VALUES ($1,'title','set','"人工专辑"',$2)`, a.id, op)
		feedbackExec(t, f.db, `INSERT INTO track_corrections(track_id,field,mode,value,operation_id) VALUES ($1,'title','set','"人工曲名"',$2)`, a.tracks[0], op)
	}
	model := albums[1]
	o := &model.observations[0]
	op := f.operation("release_auto_correction", model.id)
	feedbackExec(t, f.db, `INSERT INTO release_unscoped_model_values(release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		VALUES($1,'title','library_evidence','set','"模型专辑"',$2,to_jsonb($3::text),1)`, model.id, op, o.Album)
	feedbackExec(t, f.db, `INSERT INTO track_unscoped_model_values(track_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		VALUES($1,'title','library_evidence','set','"模型曲名"',$2,to_jsonb($3::text),1)`, model.tracks[0], op, o.Title)
	feedbackExec(t, f.db, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
		VALUES('release',$1,1,'fixture','unmatched')`, model.id)
	f.publishSetup()
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM catalog_search_values WHERE original_value IN ('人工曲名','人工专辑','模型曲名','模型专辑')`, "6")
	feedbackExec(t, f.db, `CREATE TABLE release_search_writes(n int);
		CREATE FUNCTION count_release_search_writes() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
			INSERT INTO release_search_writes SELECT count(DISTINCT release_id) FROM inserted HAVING count(release_id)>0;
			RETURN NULL; END $$;
		CREATE TRIGGER release_search_writes AFTER INSERT ON catalog_search_values REFERENCING NEW TABLE AS inserted
			FOR EACH STATEMENT EXECUTE FUNCTION count_release_search_writes()`)
	before := f.stamps()
	live := searchFeedbackState(t, f.db).LiveUpdated
	for _, a := range albums {
		// 大小写改变保持规范化文本相同，必须比较搜索原文。
		a.observations[0].Album = strings.ToUpper(a.observations[0].Album)
		a.observations[0].Title = strings.ToUpper(a.observations[0].Title)
	}
	// 模型值仍有效，只改变标题观察和发行决定的来源。
	o.Album, o.Title = o.Directory, "Song 01"
	o.FieldSources = map[string]string{"title": "id3v2"}
	model.decide = func(c *OrganizedCandidate) {
		for i := range c.Decisions {
			if c.Decisions[i].Field == "title" {
				c.Decisions[i].Source = "id3v2"
			}
		}
	}
	f.scan(albums...)
	after := f.stamps()
	for i, a := range albums {
		masked := i == 0 || i == 1 || i == n-1
		for _, id := range []string{a.id, a.tracks[0]} {
			delta := 1
			if masked {
				delta = 0
			}
			if got := after[id]; got.revision != before[id].revision+delta || (got.searchIDs == before[id].searchIDs) != masked {
				t.Errorf("第 %d 个候选 %s，revision 增量 %d，搜索行保留 %t", i, id, got.revision-before[id].revision, got.searchIDs == before[id].searchIDs)
			}
		}
	}
	assertEvidenceRows(t, f.db, `SELECT array_agg(n ORDER BY n)::text FROM release_search_writes`, "{1,128}")
	if got := searchFeedbackState(t, f.db).LiveUpdated - live; got != 2*(n-3) {
		t.Errorf("封闭清单外 live_updated 增量 %d，期望 %d", got, 2*(n-3))
	}
	// 模型依据随扫描原文失效，再由同批扫描发布扫描值。
	o.Album, o.Title = "解除模型遮盖", "解除曲名遮盖"
	f.scan(model)
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM catalog_search_values WHERE original_value IN ('解除模型遮盖','解除曲名遮盖')`, "2")
	for _, id := range []string{model.id, model.tracks[0]} {
		if got := f.stamps()[id]; got.revision != after[id].revision+1 || got.searchIDs == after[id].searchIDs {
			t.Errorf("模型失效未发布 %s", id)
		}
	}
	// 人工治理清除覆盖并发布当前扫描标题。下一批只改变其中一个字段。
	unmasked := manual[0]
	feedbackExec(t, f.db, `DELETE FROM release_corrections WHERE release_id=$1`, unmasked.id)
	feedbackExec(t, f.db, `DELETE FROM track_corrections WHERE track_id=$1`, unmasked.tracks[0])
	f.publishSetup()
	prior := f.stamps()
	unmasked.observations[0].Title = "After manual clear"
	f.scan(unmasked)
	current := f.stamps()
	assertEvidenceRows(t, f.db, `SELECT original_value FROM catalog_search_values WHERE track_id=$1 AND field='track_title'`, "After manual clear", unmasked.tracks[0])
	assertEvidenceRows(t, f.db, `SELECT original_value FROM catalog_search_values WHERE release_id=$1 AND field='release_title'`, unmasked.observations[0].Album, unmasked.id)
	if current[unmasked.id].searchIDs != prior[unmasked.id].searchIDs || current[unmasked.id].revision != prior[unmasked.id].revision ||
		current[unmasked.tracks[0]].revision != prior[unmasked.tracks[0]].revision+1 {
		t.Error("人工去遮盖后，单轨变化应只推进曲目搜索")
	}

}

func TestPostgreSQLScanProjectionSearchGeneration(t *testing.T) {
	f := newProjectionFixture(t)
	a, b := newProjectionAlbum("代次甲", 1), newProjectionAlbum("代次乙", 1)
	f.scan(a, b)
	before := f.stamps()
	feedbackExec(t, f.db, `UPDATE catalog_projection_state SET target_generation=target_generation+1,status='building',
		build_id=gen_random_uuid(),manifest_sealed=false,live_updated=0 WHERE capability='search'`)
	// 目标代次切换，即使扫描无变化也要补齐旧代完成标记。
	f.scan(a, b)
	repaired := f.stamps()
	for id, s := range before {
		if got := repaired[id]; got.revision != s.revision+1 || got.searchIDs == s.searchIDs {
			t.Errorf("旧代对象 %s 未重新发布", id)
		}
	}
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM catalog_projection_subject_state p JOIN catalog_projection_state s
		ON s.capability='search' WHERE p.search_applied_generation=s.target_generation AND p.search_applied_input_revision=p.input_revision`, "4")
	if searchFeedbackState(t, f.db).LiveUpdated != 0 {
		t.Error("清单封闭之前不应计入 live_updated")
	}
	feedbackExec(t, f.db, `INSERT INTO catalog_projection_phases(build_id,phase,subject_kind,total)
		SELECT build_id,phase,kind,1 FROM catalog_projection_state CROSS JOIN (VALUES ('releases','release'),('tracks','track')) v(phase,kind) WHERE capability='search'`)
	feedbackExec(t, f.db, `INSERT INTO catalog_projection_work(build_id,phase,subject_kind,subject_id)
		SELECT build_id,phase,subject_kind,CASE subject_kind WHEN 'release' THEN $1::uuid ELSE $2::uuid END FROM catalog_projection_phases`, a.id, b.tracks[0])
	feedbackExec(t, f.db, `UPDATE catalog_projection_state SET manifest_sealed=true WHERE capability='search'`)
	for _, album := range []*projectionAlbum{a, b} {
		album.observations[0].Album += "重扫"
		album.observations[0].Title += "重扫"
	}
	f.scan(a, b)
	for id, s := range f.stamps() {
		if s.revision != repaired[id].revision+1 {
			t.Errorf("封闭清单中的对象和清单外对象均应发布，%s 未推进", id)
		}
	}
	if got := searchFeedbackState(t, f.db).LiveUpdated; got != 2 {
		t.Errorf("清单外发行和曲目各一个，live_updated=%d", got)
	}
}
