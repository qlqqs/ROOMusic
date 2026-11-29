package catalog

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
)

func TestPostgreSQLLocalEditionIdentifierSQL(t *testing.T) {
	for _, tc := range []struct {
		name, barcode, catalogNumber, kind, value string
		externalBarcode, cue, want                bool
		lastPosition, lastEnd                     int
	}{
		{name: "扫描条码", barcode: "123456789012", want: true},
		{name: "扫描目录号", catalogNumber: "SYN-001", want: true},
		{name: "文件发行编号", kind: "mb_release", value: "30000000-0000-4000-8000-000000000001", want: true},
		{name: "文件光盘编号", kind: "mb_disc", value: "B7mA0bNAMWLyBCpHY.uH2KlSM3g-", want: true},
		{name: "完整 CUE", cue: true, lastPosition: 2, lastEnd: 15000, want: true},
		{name: "仅外部条码", externalBarcode: true},
		{name: "仅录音 ISRC", kind: "isrc", value: "USABC2600001"},
		{name: "仅发行组编号", kind: "mb_release_group", value: "20000000-0000-4000-8000-000000000001"},
		{name: "CUE 缺末帧", cue: true, lastPosition: 2},
		{name: "CUE 曲号断档", cue: true, lastPosition: 3, lastEnd: 15000},
		{name: "全零条码", barcode: "000000000000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPlacementFixture(t)
			release := f.release(tc.name)
			track := f.track(release, "合成首轨", "present", nil)
			if tc.barcode != "" || tc.catalogNumber != "" {
				f.exec(`UPDATE releases SET barcode=nullif($2,''),catalog_number=nullif($3,'') WHERE id=$1`,
					release.releaseID, tc.barcode, tc.catalogNumber)
				testsupport.RefreshFieldLayers(t, f.database, release.releaseID)
			}
			if tc.externalBarcode {
				f.exec(`INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
 VALUES($1,'barcode','external','musicbrainz',1,'"123456789012"',true,true)`, release.releaseID)
			}
			if tc.kind != "" {
				f.exec(`INSERT INTO track_identifiers(track_id,kind,value,ordinal) VALUES($1,$2,$3,1)`, track, tc.kind, tc.value)
			}
			if tc.cue {
				last := f.track(release, "合成末轨", "present", nil)
				f.exec(`UPDATE tracks SET source_kind='cue_virtual',cue_sheet_path='合成.cue',cue_parent_relative_path='合成.flac',
 position=$2,cue_index_frames=$3,cue_end_frames=$4 WHERE id=$1`, track, 1, 0, 7500)
				f.exec(`UPDATE tracks SET source_kind='cue_virtual',cue_sheet_path='合成.cue',cue_parent_relative_path='合成.flac',
 position=$2,cue_index_frames=$3,cue_end_frames=nullif($4::integer,0) WHERE id=$1`, last, tc.lastPosition, 7500, tc.lastEnd)
			}
			var got bool
			err := f.database.QueryRowContext(t.Context(), `SELECT coalesce(`+LocalEditionIdentifierSQL+`,false)
 FROM releases v WHERE v.id=$1`, release.releaseID).Scan(&got)
			if err != nil || got != tc.want {
				t.Fatalf("是否有本地版本标识 = %t，期望 %t，查询错误 %v", got, tc.want, err)
			}
		})
	}
}
