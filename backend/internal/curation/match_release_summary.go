package curation

import (
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

// MatchedReleaseSummary 仅展示已保存的外部发行对应和核对时的本地碟曲数。
type MatchedReleaseSummary struct {
	ExternalID      *string `json:"external_id"`
	Title           *string `json:"title"`
	Artist          *string `json:"artist"`
	Label           *string `json:"label"`
	Date            *string `json:"date"`
	Country         *string `json:"country"`
	DiscCount       *int    `json:"disc_count"`
	TrackCount      *int    `json:"track_count"`
	LocalDiscCount  *int    `json:"local_disc_count"`
	LocalTrackCount *int    `json:"local_track_count"`
	Method          *string `json:"method"`
}

type releaseMatchRead struct {
	ReleaseMatchResult
	SourceRemoved bool                     `json:"source_removed"`
	LinkKind      string                   `json:"summary_link_kind"`
	ExternalID    string                   `json:"summary_external_id"`
	Method        string                   `json:"summary_method"`
	External      ExternalSummary          `json:"summary_external"`
	Snapshot      musicBrainzMatchSnapshot `json:"summary_snapshot"`
}

// 只解码对应摘要使用的 MusicBrainz 快照字段。
type musicBrainzMatchSnapshot struct {
	Title        string `json:"title"`
	Date         string `json:"date"`
	Country      string `json:"country"`
	TrackCount   int    `json:"track-count"`
	ArtistCredit []struct {
		Name       string `json:"name"`
		JoinPhrase string `json:"joinphrase"`
		Artist     struct {
			Name string `json:"name"`
		} `json:"artist"`
	} `json:"artist-credit"`
	LabelInfo []struct {
		Label struct {
			Name string `json:"name"`
		} `json:"label"`
	} `json:"label-info"`
	Media []struct {
		TrackCount int        `json:"track-count"`
		Tracks     []struct{} `json:"tracks"`
	} `json:"media"`
}

func (r releaseMatchRead) summary() *MatchedReleaseSummary {
	s := &MatchedReleaseSummary{
		ExternalID: summaryString(r.ExternalID), Method: summaryString(r.Method),
		LocalDiscCount: summaryCount(r.External.LocalDiscCount), LocalTrackCount: summaryCount(r.External.LocalTrackCount),
	}
	if r.LinkKind == "release_group_match" {
		s.Title, s.Artist = summaryString(r.External.Title), summaryString(r.External.Artist)
		return s
	}
	if s.ExternalID == nil {
		return s
	}
	s.Title = summaryString(r.External.Title, r.Snapshot.Title)
	s.Artist = summaryString(r.External.Artist, r.Snapshot.artist())
	s.Label = summaryString(r.External.Label, r.Snapshot.label())
	s.Date = summaryString(r.External.Date, r.Snapshot.Date)
	s.Country = summaryString(r.External.Country, r.Snapshot.Country)
	s.DiscCount = summaryCount(r.External.DiscCount, len(r.Snapshot.Media))
	s.TrackCount = summaryCount(r.External.TrackCount, r.Snapshot.trackCount())
	return s
}

func (s musicBrainzMatchSnapshot) artist() string {
	var credit strings.Builder
	for _, artist := range s.ArtistCredit {
		name := artist.Name
		if name == "" {
			name = artist.Artist.Name
		}
		credit.WriteString(name)
		credit.WriteString(artist.JoinPhrase)
	}
	return credit.String()
}

func (s musicBrainzMatchSnapshot) label() string {
	var label string
	for _, info := range s.LabelInfo {
		name := strings.TrimSpace(info.Label.Name)
		if name == "" {
			continue
		}
		if label != "" && label != name {
			return ""
		}
		label = name
	}
	if metadata.MissingLabelValue(label) {
		return ""
	}
	return label
}

func (s musicBrainzMatchSnapshot) trackCount() int {
	if s.TrackCount > 0 {
		return s.TrackCount
	}
	var count int
	for _, disc := range s.Media {
		tracks := max(disc.TrackCount, len(disc.Tracks))
		if tracks == 0 {
			return 0
		}
		count += tracks
	}
	return count
}

func summaryString(values ...string) *string {
	for _, value := range values {
		if value != "" {
			return &value
		}
	}
	return nil
}

func summaryCount(values ...int) *int {
	for _, value := range values {
		if value > 0 {
			return &value
		}
	}
	return nil
}
