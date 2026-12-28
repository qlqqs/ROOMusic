package program

import (
	"cmp"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type mediaFamily string

const (
	mediaDigital mediaFamily = "web"
	mediaCD      mediaFamily = "cd"
	mediaVinyl   mediaFamily = "vinyl"
	mediaSACD    mediaFamily = "sacd"
)

func localMediaFamily(value string) mediaFamily {
	return mediaFamily(metadata.MediaFamily(value))
}

func videoMediumFormat(format string) bool {
	format = strings.ToLower(strings.TrimSpace(format))
	switch format {
	case "dvd-video", "dvd", "blu-ray", "blu-ray-r", "hd-dvd", "vhs", "betamax", "laserdisc", "vhd", "vcd", "svcd", "cdv", "umd":
		return true
	}
	return strings.Contains(format, "(dvd-video side)")
}

// 视频碟和按编号读到的空介质（下载卡等，声明 0 首）不参与音频碟核对。
// 摘要里的 0 首可能只是缺曲数，不按空介质处理。
func nonAudioMedium(r sources.Release, m sources.Medium) bool {
	return videoMediumFormat(m.Format) || r.Complete && m.TrackCount == 0 && len(m.Tracks) == 0
}

// 摘要里去掉 0 首的介质后碟数与本地相符：它们可能是空介质，读到详情才能判断，不能先按碟数排除。
func unreadEmptyMedia(r sources.Release, media []sources.Medium, discs int) bool {
	if r.Complete || len(media) <= discs {
		return false
	}
	listed := 0
	for _, m := range media {
		if max(m.TrackCount, len(m.Tracks)) > 0 {
			listed++
		}
	}
	return listed == discs
}

func audioMedia(r sources.Release) ([]sources.Medium, bool) {
	if !slices.ContainsFunc(r.Media, func(m sources.Medium) bool { return nonAudioMedium(r, m) }) {
		return r.Media, false
	}
	var audio []sources.Medium
	for _, m := range r.Media {
		if !nonAudioMedium(r, m) {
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
	family := localMediaFamily(format)
	// VCD 等视频格式也含有 CD 字样，只有实际的 DVD 和蓝光介质可按对应家族选版。
	if videoMediumFormat(format) && family != "dvd" && family != "bluray" {
		return ""
	}
	return family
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
