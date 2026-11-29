package catalog

import (
	"cmp"
	"math"
	"slices"
)

func (e CurationEvidence) SortedTracks() []CurationTrack {
	rows := slices.Clone(e.Tracks)
	slices.SortFunc(rows, func(a, b CurationTrack) int {
		return cmp.Or(cmp.Compare(a.Disc, b.Disc), cmp.Compare(a.Position, b.Position), cmp.Compare(a.ID, b.ID))
	})
	return rows
}

func (e CurationEvidence) DiscPositions() []int {
	discs := slices.Clone(e.Media)
	for _, t := range e.Tracks {
		discs = append(discs, t.Disc)
	}
	slices.Sort(discs)
	return slices.Compact(discs)
}

// DiscTOC 以 CD 帧记录每首曲目的起点和整碟的结束位置。
type DiscTOC struct {
	Offsets []int
	Leadout int
}

// DiscTOCs 只有所有介质都能从同一镜像的连续 CUE 索引重建时才返回目录。
func (e CurationEvidence) DiscTOCs() []DiscTOC {
	byDisc := map[int][]CurationTrack{}
	for _, t := range e.SortedTracks() {
		byDisc[t.Disc] = append(byDisc[t.Disc], t)
	}
	var out []DiscTOC
	for _, d := range e.DiscPositions() {
		rows := byDisc[d]
		if len(rows) == 0 || len(rows) > 99 {
			return nil
		}
		first, last := rows[0], rows[len(rows)-1]
		if first.ParentFile == "" || first.CueSheetPath == "" || last.CueEndFrames == nil {
			return nil
		}
		var toc DiscTOC
		prev := -1
		for i, t := range rows {
			if t.SourceKind != "cue_virtual" || t.SourceRootID != first.SourceRootID || t.CueSheetPath != first.CueSheetPath || t.ParentFile != first.ParentFile || t.Position != i+1 || t.CueIndexFrames == nil || *t.CueIndexFrames <= prev {
				return nil
			}
			prev = *t.CueIndexFrames
			toc.Offsets = append(toc.Offsets, 150+prev)
		}
		if *last.CueEndFrames <= prev || int64(*last.CueEndFrames) > math.MaxUint32-150 {
			return nil
		}
		toc.Leadout = 150 + *last.CueEndFrames
		out = append(out, toc)
	}
	return out
}

// LocalEditionIdentifierSQL 判断可见发行 v.id 是否有本地版本标识，供整理列表和计数共用。
// CUE 使用扫描的介质、曲序和帧边界；每碟都须能从同一镜像重建完整 TOC。
const LocalEditionIdentifierSQL = `(EXISTS (
 SELECT FROM catalog_field_layers f WHERE f.release_id=v.id AND f.track_id IS NULL
 AND f.field IN ('barcode','catalog_number') AND f.valid
 AND (f.layer='scan' OR f.shown AND f.layer IN ('manual','model'))
 AND (f.value #>> '{}') ~ '[^[:space:]0]'
) OR EXISTS (
 SELECT FROM media m JOIN tracks t ON t.medium_id=m.id JOIN track_identifiers i ON i.track_id=t.id
 WHERE m.release_id=v.id AND t.source_status='present' AND i.kind IN ('mb_disc','mb_release') AND i.value<>''
) OR (SELECT bool_and(disc.complete) FROM (
 SELECT count(*) BETWEEN 1 AND 99
   AND bool_and((source_kind='cue_virtual' AND cue_sheet_path<>'' AND cue_parent_relative_path<>''
     AND position=seq AND cue_index_frames>previous_frame) IS TRUE)
   AND count(DISTINCT (source_root_id,cue_sheet_path,cue_parent_relative_path))=1
   AND ((array_agg(cue_end_frames ORDER BY seq DESC))[1]>max(cue_index_frames)) IS TRUE AS complete
 FROM (
   SELECT m.id AS medium_id,t.position,t.source_kind,t.source_root_id,t.cue_sheet_path,t.cue_parent_relative_path,
     t.cue_index_frames,t.cue_end_frames,row_number() OVER disc AS seq,lag(t.cue_index_frames,1,-1) OVER disc AS previous_frame
   FROM media m LEFT JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
   WHERE m.release_id=v.id WINDOW disc AS (PARTITION BY m.id ORDER BY t.position,t.id)
 ) cue GROUP BY medium_id
) disc))`
