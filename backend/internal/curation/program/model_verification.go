package program

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type DurationDifference struct {
	Disc         int   `json:"disc"`
	Position     int   `json:"position"`
	DifferenceMS int64 `json:"difference_ms"`
}

type MatchVerification struct {
	Method                string               `json:"method"`
	Direct                bool                 `json:"direct"`
	Contradicted          bool                 `json:"contradicted"`
	LocalTracks           int                  `json:"local_tracks"`
	ExternalTracks        int                  `json:"external_tracks"`
	Comparable            int                  `json:"comparable"`
	Within                int                  `json:"within"`
	TitleMatch            bool                 `json:"title_match"`
	ArtistMatch           bool                 `json:"artist_match"`
	MatchedTrackTitles    int                  `json:"matched_track_titles"`
	ComparableTrackTitles int                  `json:"comparable_track_titles"`
	Differences           []DurationDifference `json:"differences,omitempty"`
	AcceptedDifferences   []string             `json:"accepted_differences,omitempty"`
	Conflicts             []string             `json:"conflicts,omitempty"`
}

func verifyModelRecording(e catalog.CurationEvidence, r sources.Recording) *MatchVerification {
	if _, within := compareLength(e.Tracks[0].DurationSeconds, r.LengthMS); within {
		e = curation.LocalSearchEvidence(e)
	}
	return verifyRecording(e, r)
}

func verifyRecording(e catalog.CurationEvidence, r sources.Recording) *MatchVerification {
	return recordingComparison(e, r, "model")
}

func provenRecordingNames(t catalog.CurationTrack, r sources.Recording, method string) bool {
	if r.ID == "" || t.TitlePlaceholder || t.ArtistPlaceholder {
		return false
	}
	switch method {
	case "isrc":
		agree, mismatch := compareISRCs(trackISRCs(t), r.ISRCs)
		if !agree || mismatch {
			return false
		}
	case "acoustid":
		// 单曲候选来自这首文件的声纹命中。
	default:
		return false
	}
	credit := matchingTrackCredit(t)
	return relatedRecordingTitle(t.Title, r.Title, r.Artists, nil, "") && relatedRecordingArtist(credit.artist, credit.external(r.Artists))
}

func recordingComparison(e catalog.CurationEvidence, r sources.Recording, method string) *MatchVerification {
	return compareRecording(e, r, method, matchingTrackCredit(e.Tracks[0]))
}

func compareRecording(e catalog.CurationEvidence, r sources.Recording, method string, credit trackMatchCredit) *MatchVerification {
	t := e.Tracks[0]
	artists := credit.external(r.Artists)
	artist := credits(artists)
	v := &MatchVerification{Method: "independent_review", LocalTracks: 1, ExternalTracks: 1, TitleMatch: !t.TitlePlaceholder && sameText(t.Title, r.Title), ArtistMatch: !t.ArtistPlaceholder && matchesSearchArtist(credit.artist, artist) || creditID(artists, e.ArtistMBID)}
	v.Conflicts = linkConflicts(e, "track", t.ID, t.ExternalID, r.ID)
	if _, bad := compareISRCs(trackISRCs(t), r.ISRCs); bad {
		v.Conflicts = append(v.Conflicts, "isrc_mismatch")
	}
	for _, id := range t.Identifiers["mb_recording"] {
		if id != r.ID {
			v.Conflicts = append(v.Conflicts, "recording_tag_mismatch")
			break
		}
	}
	known, within := compareLength(t.DurationSeconds, r.LengthMS)
	if !known {
		v.Conflicts = append(v.Conflicts, "duration_missing")
	} else {
		v.Comparable = 1
		if within && withinHardLength(t.DurationSeconds, *r.LengthMS) {
			v.Within = 1
		} else {
			v.Differences = []DurationDifference{{t.Disc, t.Position, int64(t.DurationSeconds)*1000 - *r.LengthMS}}
			v.Conflicts = append(v.Conflicts, "duration_mismatch")
		}
	}
	provenNames := len(v.Conflicts) == 0 && (!v.TitleMatch || !v.ArtistMatch) && provenRecordingNames(t, r, method)
	requireNames := method == "search" || method == "model"
	if !v.TitleMatch && (requireNames || !t.TitlePlaceholder && t.Title != "" && r.Title != "") {
		if provenNames || v.ArtistMatch && !t.TitlePlaceholder && (relaxedName(t.Title, r.Title) || crossScript(t.Title, r.Title)) {
			v.AcceptedDifferences = append(v.AcceptedDifferences, "title_mismatch")
		} else {
			v.Conflicts = append(v.Conflicts, "title_mismatch")
		}
	}
	if !v.ArtistMatch && (requireNames || !t.ArtistPlaceholder && credit.artist != "" && credits(r.Artists) != "") {
		if provenNames || v.TitleMatch && !t.ArtistPlaceholder && (relaxedName(credit.artist, artist) || crossScript(credit.artist, artist)) {
			v.AcceptedDifferences = append(v.AcceptedDifferences, "artist_mismatch")
		} else {
			v.Conflicts = append(v.Conflicts, "artist_mismatch")
		}
	}
	v.Contradicted = len(v.Conflicts) > 0
	v.Direct = !v.Contradicted
	if v.Direct {
		v.Method = "recording_duration_text"
	} else {
		v.AcceptedDifferences = nil
	}
	return v
}

func modelAlbumComparison(e catalog.CurationEvidence, r sources.Release, snapshot MatchSnapshot) comparison {
	method := "model"
	if snapshot.hasRecordingLookups() {
		method = snapshot.Method
	}
	var c comparison
	c.compareRelease(e, method, r)
	c.compareTracks(e, "model", r)
	if method != "model" {
		c.compareRecordingLookups(snapshot, method, snapshot.sampledRecordingTracks(e, method))
	}
	return c
}

func verifyAlbum(e catalog.CurationEvidence, r sources.Release, c comparison) *MatchVerification {
	if !c.classified {
		if e.Authenticity["title"] == metadata.Real && e.SelectedArtistAuth() == metadata.Real && !c.titleMatch && !c.artistMatch && c.tagText.Comparable > 0 && c.tagText.Matches == 0 {
			c.conflict("tag_text_mismatch")
		}
		c.classify(e, r, "model")
	}
	v := &MatchVerification{Method: "independent_review", LocalTracks: len(e.Tracks), ExternalTracks: len(c.pairs), Comparable: c.comparable, Within: c.within, TitleMatch: c.titleMatch, ArtistMatch: c.artistMatch, MatchedTrackTitles: c.tagText.Matches, ComparableTrackTitles: c.tagText.Comparable, Differences: c.differences, Conflicts: slices.Clone(c.conflicts), AcceptedDifferences: c.accepted}
	v.Contradicted = len(v.Conflicts) > 0
	v.Direct = c.passes("model")
	if v.Direct {
		v.Method = "album_structure"
	}
	return v
}

// 只有文字会成为反证时才读取艺人条目。合署名按外部位置核对，每个名字都要能对应。
func tagArtistNamesAgree(ctx context.Context, r sources.Release, local, canonical string, finder sources.ArtistFinder, known map[string]sources.Artist) (bool, error) {
	for _, name := range []string{local, canonical} {
		if sameArtist(name, credits(r.Artists)) {
			return true, nil
		}
	}
	for _, name := range []string{local, canonical} {
		names := artistNameKeys(name)
		if len(r.Artists) == 1 && name != "" {
			names = []string{artistKey(name)}
		}
		if len(names) == 0 || len(names) != len(r.Artists) {
			continue
		}
		match := true
		for i, credit := range r.Artists {
			if artistKey(credit.Name) == names[i] {
				continue
			}
			a, ok := known[credit.ArtistID]
			if !ok && finder != nil && credit.ArtistID != "" {
				var err error
				a, err = found(finder.ArtistByID(ctx, credit.ArtistID))
				if err != nil {
					return false, err
				}
				known[credit.ArtistID] = a
			}
			if a.ID == "" || a.ID != credit.ArtistID || !registeredArtistKey(a, names[i]) {
				match = false
				break
			}
		}
		if match {
			return true, nil
		}
	}
	return false, nil
}

func registeredArtistKey(a sources.Artist, key string) bool {
	if key == "" {
		return false
	}
	return artistKey(a.Name) == key || slices.ContainsFunc(a.Aliases, func(alias sources.Alias) bool {
		return artistKey(alias.Name) == key
	})
}

func (m *ModelMatcher) verifyAlbum(ctx context.Context, e catalog.CurationEvidence, r sources.Release, c comparison) (*MatchVerification, error) {
	v := verifyAlbum(e, r, c)
	if !slices.Contains(v.Conflicts, "tag_text_mismatch") {
		return v, nil
	}
	return m.verifyArtistText(ctx, e, r, c, "", map[string]sources.Artist{})
}

func (m *ModelMatcher) verifyArtistText(ctx context.Context, e catalog.CurationEvidence, r sources.Release, c comparison, canonical string, known map[string]sources.Artist) (*MatchVerification, error) {
	finder, _ := m.sources.ArtistFinder("musicbrainz")
	matches, err := tagArtistNamesAgree(ctx, r, albumArtist(e), canonical, finder, known)
	if err != nil {
		return nil, err
	}
	c.artistMatch = matches
	return verifyAlbum(e, r, c), nil
}

func (s MatchSnapshot) hasRecordingLookups() bool {
	return (s.Method == "acoustid" || s.Method == "isrc") && len(s.RecordingIDs) > 0
}

// 调用方已将待定项的输入摘要与当前发行比对。
func (m *ModelMatcher) modelRecordingSnapshot(ctx context.Context, e catalog.CurationEvidence, item curation.PendingItem) (MatchSnapshot, error) {
	if item.Kind != "release_match" {
		return MatchSnapshot{}, nil
	}
	var saved struct {
		Snapshot *MatchSnapshot `json:"match_snapshot"`
	}
	if len(item.Evidence) > 0 {
		if err := json.Unmarshal(item.Evidence, &saved); err != nil {
			return MatchSnapshot{}, err
		}
	}
	if saved.Snapshot == nil {
		states, err := curation.LoadWorkStates(ctx, m.db, "release", []string{e.ID})
		if err != nil {
			return MatchSnapshot{}, err
		}
		state := states[e.ID]
		if state.InputDigest == item.InputDigest && state.FileDigest == e.FileDigest && len(state.Result) > 0 {
			if err := json.Unmarshal(state.Result, &saved); err != nil {
				return MatchSnapshot{}, err
			}
		}
	}
	if saved.Snapshot != nil && saved.Snapshot.hasRecordingLookups() {
		return *saved.Snapshot, nil
	}
	return MatchSnapshot{}, nil
}

func (m *ModelMatcher) selectionEvidence(ctx context.Context, item *curation.PendingItem, candidates []Candidate) error {
	if len(candidates) == 0 {
		return nil
	}
	e, err := m.evidence(ctx, m.db, item.TargetID)
	if err != nil || ReleaseDigest(e) != item.InputDigest {
		return err
	}
	snapshot, err := m.modelRecordingSnapshot(ctx, e, *item)
	if err != nil {
		return err
	}
	e.Compilation = curation.CompilationEvidence(e)
	artists := map[string]sources.Artist{}
	for i := range candidates {
		row := &candidates[i]
		if row.Recording != nil && len(e.Tracks) == 1 {
			row.Verification = verifyModelRecording(e, *row.Recording)
		}
		if row.Release == nil {
			continue
		}
		c := modelAlbumComparison(e, *row.Release, snapshot)
		if !c.countEqual {
			continue
		}
		row.Verification = verifyAlbum(e, *row.Release, c)
		if slices.Contains(row.Verification.Conflicts, "tag_text_mismatch") {
			row.Verification, err = m.verifyArtistText(ctx, e, *row.Release, c, item.CanonicalArtist, artists)
			if err != nil {
				return err
			}
		}
	}
	slices.SortStableFunc(candidates, func(a, b Candidate) int {
		aConflict := a.Verification != nil && a.Verification.Contradicted
		bConflict := b.Verification != nil && b.Verification.Contradicted
		if aConflict == bConflict {
			return 0
		}
		if aConflict {
			return 1
		}
		return -1
	})
	if len(artists) != 0 {
		var evidence map[string]json.RawMessage
		if err := json.Unmarshal(item.Evidence, &evidence); err != nil {
			return err
		}
		evidence["artist_details"] = jsonValue(artists)
		item.Evidence = jsonValue(evidence)
	}
	return nil
}

func completeRelease(r *sources.Release, id string) bool {
	if r == nil || r.ID != id || len(r.Media) == 0 {
		return false
	}
	media, _ := audioMedia(*r)
	if len(media) == 0 {
		media = r.Media
	}
	return completeMedia(media)
}

func completeMedia(media []sources.Medium) bool {
	if len(media) == 0 {
		return false
	}
	for _, disc := range media {
		if len(disc.Tracks) == 0 || disc.TrackCount > 0 && len(disc.Tracks) != disc.TrackCount {
			return false
		}
	}
	return true
}
