package model

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestModelLayerAllows(t *testing.T) {
	all := []TaskKind{LocalCleanup, SelectCandidate, VerifyEvidence, Correction, DescriptionModel, Rejudge, ArtistWeb}
	for _, tc := range []struct {
		name     string
		settings curation.Settings
		sources  []string
		want     []TaskKind
	}{
		{"off", curation.Settings{}, []string{"musicbrainz", "web_search"}, []TaskKind{LocalCleanup, ArtistWeb}},
		{"paused", curation.Settings{CorrectionEnabled: true, CorrectionPaused: true, JudgementEnabled: true, JudgementPaused: true, DescriptionEnabled: true, DescriptionPaused: true}, []string{"musicbrainz", "web_search"}, []TaskKind{LocalCleanup, ArtistWeb}},
		{"correction", curation.Settings{CorrectionEnabled: true}, []string{"musicbrainz"}, []TaskKind{LocalCleanup, Correction}},
		{"correction-with-search", curation.Settings{CorrectionEnabled: true}, []string{"web_search"}, []TaskKind{LocalCleanup, Correction, ArtistWeb}},
		{"description", curation.Settings{DescriptionEnabled: true}, []string{"web_search"}, []TaskKind{LocalCleanup, DescriptionModel, ArtistWeb}},
		{"description-without-search", curation.Settings{DescriptionEnabled: true}, []string{"musicbrainz"}, []TaskKind{LocalCleanup}},
		{"description-paused", curation.Settings{CorrectionEnabled: true, DescriptionEnabled: true, DescriptionPaused: true}, []string{"web_search"}, []TaskKind{LocalCleanup, Correction, ArtistWeb}},
		{"judgement", curation.Settings{JudgementEnabled: true}, []string{"musicbrainz"}, []TaskKind{LocalCleanup, SelectCandidate, VerifyEvidence, Rejudge}},
		{"without-sources", curation.Settings{CorrectionEnabled: true, JudgementEnabled: true, DescriptionEnabled: true}, nil, []TaskKind{LocalCleanup, VerifyEvidence, Correction, Rejudge}},
		{"all", curation.Settings{CorrectionEnabled: true, JudgementEnabled: true, DescriptionEnabled: true}, []string{"musicbrainz", "web_search"}, all},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conditions := schedulingConditions{settings: tc.settings, sources: tc.sources}
			for _, kind := range all {
				if got, want := conditions.allows(kind), slices.Contains(tc.want, kind); got != want {
					t.Errorf("allows(%q) = %t，期望 %t", kind, got, want)
				}
			}
		})
	}
}
