package program

import (
	"cmp"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 同时保留发行曲目编号，同一录音在不同曲位出现时，字段快照取实际配上的那一轨。
func selectedPairs(e catalog.CurationEvidence, r sources.Release) ([]TrackPair, map[string]string) {
	discs := e.DiscPositions()
	media, _ := orderedMatchMedia(r, len(discs))
	media = slices.DeleteFunc(media, func(m sources.Medium) bool { return videoMediumFormat(m.Format) })
	local := e.SortedTracks()
	byDisc := make(map[int][]catalog.CurationTrack, len(discs))
	for _, t := range local {
		byDisc[t.Disc] = append(byDisc[t.Disc], t)
	}
	var pairs []TrackPair
	trackIDs := make(map[string]string)
	add := func(t catalog.CurationTrack, remote sources.Track) {
		if remote.RecordingID != "" {
			pairs = append(pairs, TrackPair{TrackID: t.ID, RecordingID: remote.RecordingID})
			if remote.ID != "" {
				trackIDs[remote.ID] = t.ID
			}
		}
	}
	var flattened []sources.Track
	for i, disc := range media {
		tracks := slices.Clone(disc.Tracks)
		slices.SortStableFunc(tracks, func(a, b sources.Track) int { return cmp.Compare(a.Position, b.Position) })
		if len(media) != len(discs) {
			flattened = append(flattened, tracks...)
			continue
		}
		rows := byDisc[discs[i]]
		if len(rows) == len(tracks) {
			for j, t := range rows {
				add(t, tracks[j])
			}
		} else {
			pairSelectedTitles(rows, tracks, add)
		}
	}
	if len(media) != len(discs) {
		pairSelectedTitles(local, flattened, add)
	}
	return pairs, trackIDs
}

func pairSelectedTitles(local []catalog.CurationTrack, remote []sources.Track, add func(catalog.CurationTrack, sources.Track)) {
	if len(local) == 0 || len(remote) == 0 {
		return
	}
	titles := make([]string, len(remote))
	for j, t := range remote {
		if t.RecordingID != "" {
			titles[j] = partialTitleKey(cmp.Or(t.Title, t.RecordingTitle))
		}
	}

	// 从末尾计算公共子序列长度，记录走向，随后从开头按曲序取回配对。
	const (
		pair = iota
		skipLocal
		skipRemote
	)
	steps := make([][]byte, len(local))
	lengths := make([]int, len(remote)+1)
	for i := len(local) - 1; i >= 0; i-- {
		steps[i] = make([]byte, len(remote))
		var title string
		if !local[i].TitlePlaceholder {
			title = partialTitleKey(cmp.Or(local[i].LocalTitle, local[i].Title))
		}
		diagonal := 0
		for j := len(remote) - 1; j >= 0; j-- {
			below := lengths[j]
			switch {
			case title != "" && title == titles[j]:
				steps[i][j], lengths[j] = pair, diagonal+1
			case below > lengths[j+1]:
				steps[i][j] = skipLocal
			default:
				steps[i][j], lengths[j] = skipRemote, lengths[j+1]
			}
			diagonal = below
		}
	}
	for i, j := 0, 0; i < len(local) && j < len(remote); {
		switch steps[i][j] {
		case pair:
			add(local[i], remote[j])
			i++
			j++
		case skipLocal:
			i++
		case skipRemote:
			j++
		}
	}
}
