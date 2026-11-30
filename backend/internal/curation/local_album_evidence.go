package curation

import (
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

type albumTrackPosition struct{ disc, track int }

type localRecording struct {
	title, artist, linkedRecording string
	isrcs, recordingIDs            []string
	seconds                        int
	positionInferred               bool
}

type albumTracklist map[albumTrackPosition]localRecording

func indexAlbumTracks(tracks []catalog.CurationTrack) albumTracklist {
	out := make(albumTracklist, len(tracks))
	for _, t := range tracks {
		pos := albumTrackPosition{t.Disc, t.Position}
		if _, duplicate := out[pos]; duplicate || pos.disc <= 0 || pos.track <= 0 {
			return nil
		}
		r := localRecording{linkedRecording: t.ExternalID, seconds: t.DurationSeconds, positionInferred: t.PositionInferred}
		if t.Authenticity["title"] == metadata.Real {
			r.title = textnorm.Text(t.Title)
		}
		if t.Authenticity["artist"] == metadata.Real {
			r.artist = textnorm.Text(t.Artist)
		}
		var ids []metadata.Identifier
		for _, kind := range []string{metadata.IdentifierISRC, metadata.IdentifierMBRecording} {
			for _, raw := range t.Identifiers[kind] {
				ids = metadata.AppendIdentifierValues(ids, kind, raw)
			}
		}
		ids = metadata.AppendIdentifierValues(ids, metadata.IdentifierISRC, t.CueISRC)
		for _, id := range ids {
			if id.Kind == metadata.IdentifierISRC {
				r.isrcs = append(r.isrcs, id.Value)
			} else {
				r.recordingIDs = append(r.recordingIDs, id.Value)
			}
		}
		if conflictsWithRecording(r.linkedRecording, r.recordingIDs) {
			return nil
		}
		out[pos] = r
	}
	return out
}

func conflictsWithRecording(link string, tagged []string) bool {
	return link != "" && len(tagged) > 0 && !slices.Contains(tagged, link)
}

func commonRecordingID(a, b []string) (shared, conflict bool) {
	for _, id := range a {
		if slices.Contains(b, id) {
			return true, false
		}
	}
	return false, len(a) > 0 && len(b) > 0
}

func recordingAgreement(a, b localRecording) (identified, described bool) {
	if a.title != "" && b.title != "" && a.title != b.title || a.artist != "" && b.artist != "" && a.artist != b.artist {
		return false, false
	}
	timed := a.seconds > 0 && b.seconds > 0
	// 读取的是四舍五入到秒的本地时长。留两秒给取整和编码边界。
	if timed && max(a.seconds, b.seconds)-min(a.seconds, b.seconds) > 2 {
		return false, false
	}
	if a.linkedRecording != "" && b.linkedRecording != "" && a.linkedRecording != b.linkedRecording ||
		conflictsWithRecording(a.linkedRecording, b.recordingIDs) || conflictsWithRecording(b.linkedRecording, a.recordingIDs) {
		return false, false
	}
	isrc, conflict := commonRecordingID(a.isrcs, b.isrcs)
	if conflict {
		return false, false
	}
	recording, conflict := commonRecordingID(a.recordingIDs, b.recordingIDs)
	if conflict {
		return false, false
	}
	return recording || isrc, timed && a.title != "" && a.title == b.title && a.artist != "" && a.artist == b.artist && !a.positionInferred && !b.positionInferred
}

// 两个标签来源可能分别用 MBID、ISRC 指向同一段录音。每个位置提供的全部别名视为同一身份。
type recordingAliases map[string]string

func (a recordingAliases) root(id string) string {
	for a[id] != "" && a[id] != id {
		id = a[id]
	}
	return id
}

func (a recordingAliases) add(ids []string) {
	if len(ids) == 0 {
		return
	}
	root := a.root(ids[0])
	a[root] = root
	for _, id := range ids {
		other := a.root(id)
		a[other] = root
		a[id] = root
	}
}

func (a recordingAliases) distinct(keys map[string]bool) int {
	roots := map[string]bool{}
	for key := range keys {
		roots[a.root(key)] = true
	}
	return len(roots)
}

// 短曲表的每一首都须在相同碟、相同位置得到佐证，重复录音或重复曲名只计一次。
func compareAlbumTracks(a, b albumTracklist) (governance.LocalAlbumGroupEvidence, bool) {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(a) < 2 {
		return governance.LocalAlbumGroupEvidence{}, false
	}
	aliases := recordingAliases{}
	identified := map[string]bool{}
	var descriptions []struct{ name, recording string }
	for pos, t := range a {
		other, ok := b[pos]
		if !ok {
			return governance.LocalAlbumGroupEvidence{}, false
		}
		byID, details := recordingAgreement(t, other)
		if !byID && !details {
			return governance.LocalAlbumGroupEvidence{}, false
		}
		ids := slices.Concat(t.recordingIDs, other.recordingIDs, t.isrcs, other.isrcs)
		for _, linked := range []string{t.linkedRecording, other.linkedRecording} {
			if linked != "" {
				ids = append(ids, linked)
			}
		}
		var recording string
		if len(ids) > 0 {
			aliases.add(ids)
			recording = ids[0]
		}
		if byID {
			identified[recording] = true
		}
		if details {
			descriptions = append(descriptions, struct{ name, recording string }{t.title + "\x00" + t.artist, recording})
		}
	}
	recordings := aliases.distinct(identified)
	// 文字也按已知录音去重。同一录音在不同位置换了曲名，仍只是一首；同名的独立编号可以单独佐证。
	names := map[string]bool{}
	for _, d := range descriptions {
		names[d.name] = true
		if d.recording != "" {
			aliases.add([]string{d.name, d.recording})
		}
	}
	return governance.LocalAlbumGroupEvidence{MatchedTracks: len(a), IdentifiedTracks: recordings}, recordings >= 2 || aliases.distinct(names) >= 3
}
