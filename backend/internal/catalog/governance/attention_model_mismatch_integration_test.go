package governance

import "testing"

func TestPostgreSQLAttentionModelMismatchOnly(t *testing.T) {
	f := newCorrectionFixture(t)

	check := func(t *testing.T, releaseID, trackID, field, wantLayer string, wantEqual, wantMismatch bool) {
		t.Helper()
		var shownLayer string
		var equal, mismatch bool
		err := f.database.QueryRowContext(t.Context(), `
SELECT display.layer, ext.equals_shown, EXISTS (
    SELECT FROM catalog_attention_items a
    WHERE a.release_id=display.release_id AND a.track_id IS NOT DISTINCT FROM display.track_id
        AND a.field=display.field AND a.kind='model_external_mismatch'
)
FROM catalog_field_layers display
JOIN catalog_field_layers ext ON ext.release_id=display.release_id AND ext.track_id IS NOT DISTINCT FROM display.track_id
    AND ext.field=display.field AND ext.layer='external' AND ext.source='musicbrainz' AND ext.valid
WHERE display.release_id=$1 AND display.track_id IS NOT DISTINCT FROM nullif($2,'')::uuid
    AND display.field=$3 AND display.shown AND display.valid`, releaseID, trackID, field).Scan(&shownLayer, &equal, &mismatch)
		if err != nil {
			t.Fatalf("读取 %s 的显示行和有效外部行：%v", field, err)
		}
		if shownLayer != wantLayer || equal != wantEqual {
			t.Fatalf("%s 的显示层 = %s，外部值等于显示值 = %t，期望 %s、%t", field, shownLayer, equal, wantLayer, wantEqual)
		}
		if mismatch != wantMismatch {
			t.Errorf("%s 的 model_external_mismatch 条目存在 = %t，期望 %t", field, mismatch, wantMismatch)
		}
	}

	t.Run("scan_display_with_different_external_values", func(t *testing.T) {
		release := f.release("合成扫描曲目发行")
		id := release.releaseID
		track := f.track(release, "合成曲目", "present", 120)
		op := seedAttentionOperation(f, id, "release_auto_correction")
		f.exec(`INSERT INTO track_external_values(track_id,field,source,mode,value,operation_id,scan_basis,writer_level)
VALUES ($1,'duration_ms','musicbrainz','set','180000',$2,'120000',4),
       ($1,'artist','musicbrainz','set','"外部艺人"',$2,'"艺术家"',4)`, track, op)
		setAttentionWorkState(f, id, "unmatched")
		refreshAttentionFixture(t, f, id)
		check(t, id, track, "duration_ms", "scan", false, false)
		check(t, id, track, "artist", "scan", false, false)
	})

	id := f.visibleRelease("合成模型厂牌发行").releaseID
	f.exec(`UPDATE releases SET label='扫描厂牌' WHERE id=$1`, id)
	op := seedAttentionOperation(f, id, "release_auto_correction")
	f.exec(`INSERT INTO release_unscoped_model_values(release_id,field,source,mode,value,operation_id,writer_level,scan_basis)
VALUES ($1,'label','library_evidence','set','"模型厂牌"',$2,1,'"扫描厂牌"')`, id, op)
	// 识别已有结论，且外部同值核实不会掩盖比较规则。
	setAttentionWorkState(f, id, "unmatched")

	t.Run("model_display_with_different_external_value", func(t *testing.T) {
		setAttentionExternal(f, id, "label", `"外部厂牌"`, `"扫描厂牌"`)
		refreshAttentionFixture(t, f, id)
		check(t, id, "", "label", "model", false, true)
	})

	t.Run("model_display_with_equal_external_value", func(t *testing.T) {
		setAttentionExternal(f, id, "label", `"模型厂牌"`, `"扫描厂牌"`)
		refreshAttentionFixture(t, f, id)
		check(t, id, "", "label", "model", true, false)
	})
}
