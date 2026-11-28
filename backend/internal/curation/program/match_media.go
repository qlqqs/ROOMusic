package program

import (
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

func externalMediaFamily(format string) mediaFamily {
	format = strings.ToLower(strings.TrimSpace(format))
	switch {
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
