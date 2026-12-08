package ingest

import (
	"maps"
	"testing"
)

func TestPostgreSQLScanProjectionVacatedHolder(t *testing.T) {
	f := newProjectionFixture(t)
	old := newProjectionAlbum("原目录", 1)
	f.scan(old)
	before := f.stamps()
	replacement := newProjectionAlbum("原目录", 1)
	replacement.observations[0].Title = "替代曲目"
	f.scan(replacement)
	after := f.stamps()
	oldTrack := old.tracks[0]
	if oldTrack == replacement.tracks[0] || old.id == replacement.id {
		t.Fatal("夹具未生成替代来源")
	}
	assertEvidenceRows(t, f.db, `SELECT (source_status='missing' AND source_identity IS NULL)::text FROM tracks WHERE id=$1`, "true", oldTrack)
	if s := after[oldTrack]; s.searchIDs != before[oldTrack].searchIDs || s.revision != before[oldTrack].revision+1 {
		t.Errorf("被腾位轨应只推进一次 revision 并沿用搜索行：%+v -> %+v", before[oldTrack], s)
	}
	// 旧持有者从另一路径重现，同一首曲目恢复可见。
	old.observations[0].RelativePath = "原目录/回来.flac"
	f.scan(old)
	assertEvidenceRows(t, f.db, `SELECT (source_status='present' AND source_identity IS NOT NULL)::text FROM tracks WHERE id=$1`, "true", oldTrack)
	if got := f.stamps()[oldTrack].revision; got != after[oldTrack].revision+1 {
		t.Errorf("复现后的 revision %d，期望 %d", got, after[oldTrack].revision+1)
	}
}

func TestPostgreSQLScanProjectionSwappedCandidates(t *testing.T) {
	f := newProjectionFixture(t)
	a, b := newProjectionAlbum("第一张", 2), newProjectionAlbum("第二张", 2)
	a.observations[0].Title, b.observations[0].Title = "First", "Second"
	f.scan(a, b)
	before := f.stamps()
	a.tracks[0], b.tracks[0] = b.tracks[0], a.tracks[0]
	a.observations[0].Title, b.observations[0].Title = b.observations[0].Title, a.observations[0].Title
	f.scan(a, b)
	after := f.stamps()
	for _, album := range []*projectionAlbum{a, b} {
		id, sibling := album.tracks[0], album.tracks[1]
		assertEvidenceRows(t, f.db, `SELECT (t.relative_path=$2 AND m.release_id=$3 AND t.source_status='present')::text
			FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=$1`, "true", id, album.observations[0].RelativePath, album.id)
		if after[id].revision != before[id].revision+1 || after[sibling].revision != before[sibling].revision || after[sibling].searchIDs != before[sibling].searchIDs {
			t.Errorf("跨候选互换的曲目发布范围错误，发行 %s", album.id)
		}
	}
}

func TestPostgreSQLScanProjectionMergedMedia(t *testing.T) {
	f := newProjectionFixture(t)
	target, source, other := newProjectionAlbum("合并目标", 1), newProjectionAlbum("合并来源", 1), newProjectionAlbum("其他发行", 1)
	f.scan(target, source, other)
	op := f.operation("release_merge", target.id)
	feedbackExec(t, f.db, `INSERT INTO release_merges(source_release_id,target_release_id,operation_id) VALUES($1,$2,$3)`, source.id, target.id, op)
	feedbackExec(t, f.db, `UPDATE media SET origin_release_id=release_id,origin_position=position,release_id=$2,position=2 WHERE release_id=$1`, source.id, target.id)
	f.publishSetup()
	before := f.stamps()
	f.scan(target, source)
	assertEvidenceRows(t, f.db, `SELECT position::text FROM media WHERE origin_release_id=$1`, "2", source.id)
	if !maps.Equal(before, f.stamps()) {
		t.Error("临时腾位后碟序恢复，仍改写了投影")
	}
	// 将另一发行的最后一轨移入合并来源，然后逐轨移出，覆盖原碟仍有成员和已经清空。
	move := other.observations[0]
	move.Directory, move.Album, move.RelativePath, move.TrackNumber = "合并来源", "合并来源", "合并来源/02.flac", 2
	source.observations = append(source.observations, move)
	source.tracks = append(source.tracks, other.tracks[0])
	f.scan(source)
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1 AND m.origin_release_id=$2`, "2", target.id, source.id)
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM catalog_field_layers WHERE track_id=$1 AND release_id<>$2`, "0", other.tracks[0], target.id)
	f.scan(other)
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.origin_release_id=$1`, "1", source.id)
	// 扫描规划的接收者继续沿用另一发行。
	other.observations = append(other.observations, other.observations[0])
	last := &other.observations[1]
	last.RelativePath, last.TrackNumber = "其他发行/02.flac", 2
	other.tracks = append(other.tracks, source.tracks[0])
	f.scan(other)
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.origin_release_id=$1`, "0", source.id)
	assertEvidenceRows(t, f.db, `SELECT count(*)::text FROM catalog_field_layers WHERE track_id=ANY($1::uuid[]) AND release_id<>$2`, "0", other.tracks, other.id)
}
