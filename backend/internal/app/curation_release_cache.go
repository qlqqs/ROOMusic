package app

import (
	"cmp"
	"encoding/json"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

// 升级只读 ReleaseByID 的 JSON 响应缓存。GET 键使用 Requester 的规范化地址，
// 投影发行组资料、署名及录音编号，沿用来源缓存的有效期。
func cachedReleaseCredits(directory, baseURL string, now func() time.Time) func(string) (*sources.Release, error) {
	if directory == "" {
		return nil
	}
	if now == nil {
		now = time.Now
	}
	return func(id string) (*sources.Release, error) {
		return musicbrainz.CachedRelease(directory, baseURL, id, now())
	}
}

// MusicBrainzTrackIDs 把核对产生的录音对应还原到发行曲目。同一录音可在一张发行中出现多次。
// 全碟核对的对应按已核实的曲序排列；标签命中的子集按已核实的碟号、曲位取曲目。
func MusicBrainzTrackIDs(e catalog.CurationEvidence, m program.MatchResult) map[string]string {
	ids := make(map[string]string, len(m.Pairs))
	if m.Release == nil || len(m.Pairs) == 0 {
		return ids
	}
	type position struct{ disc, track int }
	byPosition := map[position]sources.Track{}
	byRecording := map[string][]sources.Track{}
	var ordered []sources.Track
	media := slices.Clone(m.Release.Media)
	slices.SortStableFunc(media, func(a, b sources.Medium) int { return cmp.Compare(a.Position, b.Position) })
	for _, disc := range media {
		tracks := slices.Clone(disc.Tracks)
		slices.SortStableFunc(tracks, func(a, b sources.Track) int { return cmp.Compare(a.Position, b.Position) })
		for _, track := range tracks {
			byRecording[track.RecordingID] = append(byRecording[track.RecordingID], track)
			ordered = append(ordered, track)
			byPosition[position{disc.Position, track.Position}] = track
		}
	}
	positions := make(map[string]position, len(e.Tracks))
	for _, t := range e.Tracks {
		positions[t.ID] = position{t.Disc, t.Position}
	}
	for i, pair := range m.Pairs {
		t := byPosition[positions[pair.TrackID]]
		if variants := byRecording[pair.RecordingID]; len(variants) == 1 {
			t = variants[0]
		} else if len(m.Pairs) == len(ordered) {
			t = ordered[i]
		}
		if pair.RecordingID != "" && t.ID != "" && t.RecordingID == pair.RecordingID {
			ids[t.ID] = pair.TrackID
		}
	}
	return ids
}

// MusicBrainzReleaseFields 沿用目录的发行组类型规则，曲目映射的键为发行曲目 MBID。
func MusicBrainzReleaseFields(body json.RawMessage, trackIDs map[string]string) ([]musicbrainz.FieldValue, error) {
	return musicbrainz.ReleaseFieldValues(body, trackIDs, catalog.NormalizeAlbumTypes)
}
