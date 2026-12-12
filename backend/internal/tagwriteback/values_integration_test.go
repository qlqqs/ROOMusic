package tagwriteback

import (
	"bytes"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/third_party/taglib"
)

func TestPostgreSQLTagWritebackPartialTrust(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, true))
	name := filepath.Join(fixture.dir, "01.flac")
	writeTone(t, name, 1, "-metadata", "composer=Original composer")
	fixture.scan(t, library.ScanModeFull)
	batch := fixture.correct(t)
	fixture.exec(t, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,operation_id,finished_at)
	 SELECT 'synthetic',ARRAY[target_id],'synthetic','done',id,now() FROM operations WHERE operation_type='release_correction';
	 INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,before_value,value,sources,operation_id,unverified)
	 SELECT 'synthetic','synthetic',target_id,CASE WHEN v.field='composer' THEN t.id END,v.field,'',v.value,'[]',o.id,v.unverified
	 FROM operations o CROSS JOIN tracks t CROSS JOIN (VALUES
	 ('genre','Jazz',false),('genre','Soul',true),('composer','Unverified composer',true)) v(field,value,unverified)
	 WHERE o.operation_type='release_correction';
	 UPDATE catalog_field_layers SET shown=false WHERE field IN ('genre','role_credits');
	 INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown,operation_id)
	 SELECT o.target_id,CASE WHEN v.field='role_credits' THEN t.id END,v.field,'model','model',1,v.value::jsonb,true,true,o.id
	 FROM operations o CROSS JOIN tracks t CROSS JOIN (VALUES
	 ('genre','["Jazz","Soul"]'),('role_credits','[{"role":"composer","name":"Unverified composer"}]')) v(field,value)
	 WHERE o.operation_type='release_correction'`)
	preview, err := fixture.service.PreviewRelease(ctx, batch.ReleaseIDs[0])
	checkWriteback(t, err)
	if len(preview.Files) != 1 || !slices.Contains(preview.Files[0].Kept, KeptField{Field: "GENRE", Reason: "unverified_partial"}) ||
		!slices.Contains(preview.Files[0].Kept, KeptField{Field: "COMPOSER", Reason: "unverified"}) ||
		!slices.ContainsFunc(preview.Files[0].Changes, func(change Change) bool {
			return change.Field == "GENRE" && slices.Equal(change.After, []string{"Jazz"})
		}) {
		t.Fatalf("预览未区分部分可信流派和待核实署名 %+v", preview)
	}
	result, err := fixture.service.writeBatch(ctx, batch)
	checkWriteback(t, err)
	actual := readTags(t, name)
	if !reflect.DeepEqual(result.Summary, preview.Summary) || !slices.Equal(actual["GENRE"], []string{"Jazz"}) || !slices.Equal(actual["COMPOSER"], []string{"Original composer"}) {
		t.Fatalf("执行与可信子集不符 %+v %v", result, actual)
	}
}

func TestPostgreSQLTagWritebackUnverifiedValues(t *testing.T) {
	fixture := newWritebackFixture(t)
	ctx := t.Context()
	checkWriteback(t, fixture.lib.SaveTagWriteback(ctx, fixture.root, true))
	name := filepath.Join(fixture.dir, "01.flac")
	writeTone(t, name, 1, "-metadata", "lyrics=Embedded")
	originalImage := writebackPNG(t, 90)
	checkWriteback(t, taglib.WriteImage(name, originalImage))
	before := readTags(t, name)
	fixture.scan(t, library.ScanModeFull)
	batch := fixture.correct(t)
	release := batch.ReleaseIDs[0]
	track := fixture.scalar(t, `SELECT id FROM tracks`)
	fixture.exec(t, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,operation_id,finished_at)
	 SELECT 'synthetic',ARRAY[target_id],'synthetic','done',id,now() FROM operations WHERE operation_type='release_correction';
	 INSERT INTO curation_correction_values(directory_key,source_digest,release_id,track_id,field,before_value,value,sources,operation_id,unverified)
	 SELECT 'synthetic','synthetic',target_id,t.id,'title',t.title,'Unverified','[]',o.id,true FROM operations o CROSS JOIN tracks t WHERE o.operation_type='release_correction';
	 INSERT INTO release_external_artworks(release_id,content_hash,mime_type,width,height,storage_key,source,external_id,operation_id,unverified_plugin_version)
	 SELECT target_id,'synthetic','image/png',64,64,'plugin-image','plugin','one',id,'1' FROM operations WHERE operation_type='release_correction';
	 INSERT INTO track_external_lyrics(track_id,lyrics,content_hash,source,external_id,operation_id,unverified_plugin_version)
	 SELECT t.id,'Plugin lyric','synthetic','plugin','one',o.id,'1' FROM operations o CROSS JOIN tracks t WHERE o.operation_type='release_correction';
	 UPDATE catalog_field_layers SET shown=false WHERE field='artwork' OR (track_id IS NOT NULL AND field IN ('title','lyrics'));
	 INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown,operation_id)
	 SELECT o.target_id,CASE WHEN v.field='artwork' THEN NULL ELSE t.id END,v.field,v.layer,v.source,1,v.value::jsonb,true,true,o.id
	 FROM operations o CROSS JOIN tracks t CROSS JOIN (VALUES
	 ('title','model','model','"Unverified"'),('artwork','external','plugin','{"ref":"plugin-image"}'),('lyrics','external','plugin','"Plugin lyric"')) v(field,layer,source,value)
	 WHERE o.operation_type='release_correction'`)
	if fixture.scalar(t, `SELECT count(*) FROM curation_review_values WHERE unverified`) != "1" {
		t.Fatal("模型待核实夹具未生效")
	}
	preview, err := fixture.service.PreviewRelease(ctx, release)
	checkWriteback(t, err)
	summary, err := fixture.service.Summary(ctx, Scope{Type: "releases", ReleaseIDs: batch.ReleaseIDs})
	checkWriteback(t, err)
	if !reflect.DeepEqual(preview.Summary, summary) || !maps.Equal(summary.Fields, map[string]int{"ALBUM": 1, "GENRE": 1}) {
		t.Fatalf("待核实值进入写入计划 %+v %+v", preview, summary)
	}
	result, err := fixture.service.writeBatch(ctx, batch)
	checkWriteback(t, err)
	want := maps.Clone(before)
	want["ALBUM"] = []string{"Corrected"}
	want["GENRE"] = []string{"Jazz", "Soul"}
	if got := readTags(t, name); result.Summary.ChangedFiles != 1 || !reflect.DeepEqual(got, want) {
		t.Fatalf("写入结果 %+v，读回 %v，期望 %v", result, got, want)
	}
	image, err := taglib.ReadImage(name)
	checkWriteback(t, err)
	if !bytes.Equal(image, originalImage) {
		t.Error("待核实封面覆盖原图")
	}
	fixture.exec(t, `UPDATE curation_correction_values SET unverified=false;
	 UPDATE track_external_lyrics SET unverified_plugin_version=NULL;
	 UPDATE release_external_artworks SET unverified_plugin_version=NULL`)
	values, _, err := effectiveTags(ctx, fixture.db, []string{release})
	checkWriteback(t, err)
	if !slices.Equal(values[track]["TITLE"], []string{"Unverified"}) || !slices.Equal(values[track]["LYRICS"], []string{"Plugin lyric"}) || !slices.Equal(values[release]["ARTWORK"], []string{"plugin-image"}) {
		t.Fatalf("核实后有效值未进入计划 %v", values)
	}
	fixture.exec(t, `UPDATE catalog_field_layers SET value='{"fallback":true,"ref":"fallback-image"}' WHERE field='artwork' AND shown`)
	values, _, err = effectiveTags(ctx, fixture.db, []string{release})
	checkWriteback(t, err)
	if _, ok := values[release]["ARTWORK"]; ok {
		t.Errorf("兜底封面进入写入计划 %v", values)
	}
}
