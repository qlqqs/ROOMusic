package program

import (
	"cmp"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type mediaFamily string

const (
	mediaDigital mediaFamily = "digital"
	mediaCD      mediaFamily = "cd"
	mediaVinyl   mediaFamily = "vinyl"
	mediaSACD    mediaFamily = "sacd"
)

func localMediaFamily(value string) mediaFamily {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "web", "web-dl", "webdl", "download", "digital", "digital media":
		return mediaDigital
	case "cd", "compact disc":
		return mediaCD
	case "vinyl", "lp":
		return mediaVinyl
	case "sacd", "hybrid sacd", "shm-sacd":
		return mediaSACD
	default:
		return ""
	}
}

func videoMediumFormat(format string) bool {
	format = strings.ToLower(strings.TrimSpace(format))
	switch format {
	case "dvd-video", "dvd", "blu-ray", "blu-ray-r", "hd-dvd", "vhs", "betamax", "laserdisc", "vhd", "vcd", "svcd", "cdv", "umd":
		return true
	}
	return strings.Contains(format, "(dvd-video side)")
}

func audioMedia(r sources.Release) ([]sources.Medium, bool) {
	if !slices.ContainsFunc(r.Media, func(m sources.Medium) bool { return videoMediumFormat(m.Format) }) {
		return r.Media, false
	}
	var audio []sources.Medium
	for _, m := range r.Media {
		if !videoMediumFormat(m.Format) {
			audio = append(audio, m)
		}
	}
	return audio, true
}

// 仅在音频碟数与本地相符时略过视频，保留外部碟号供标签和快照对位。
func matchMedia(r sources.Release, discs int) ([]sources.Medium, bool) {
	if len(r.Media) > discs {
		if audio, dropped := audioMedia(r); dropped && len(audio) == discs {
			return audio, true
		}
	}
	return r.Media, false
}

func orderedMatchMedia(r sources.Release, discs int) ([]sources.Medium, bool) {
	media, dropped := matchMedia(r, discs)
	media = slices.Clone(media)
	slices.SortStableFunc(media, func(a, b sources.Medium) int { return cmp.Compare(a.Position, b.Position) })
	return media, dropped
}

func mediaTrackCount(media []sources.Medium) int {
	total := 0
	for _, m := range media {
		total += max(m.TrackCount, len(m.Tracks))
	}
	return total
}

func externalMediaFamily(format string) mediaFamily {
	format = strings.ToLower(strings.TrimSpace(format))
	switch {
	case videoMediumFormat(format):
		return ""
	case format == "digital media":
		return mediaDigital
	case strings.Contains(format, "sacd"):
		return mediaSACD
	case strings.Contains(format, "cd"):
		return mediaCD
	case strings.Contains(format, "vinyl"):
		return mediaVinyl
	default:
		return ""
	}
}

func releaseHasMedia(e catalog.CurationEvidence, r sources.Release) bool {
	medium := e.LocalVersionClues().Medium
	family := localMediaFamily(medium)
	return slices.ContainsFunc(r.Media, func(m sources.Medium) bool {
		if family == "" {
			return sameText(medium, m.Format)
		}
		return externalMediaFamily(m.Format) == family
	})
}
