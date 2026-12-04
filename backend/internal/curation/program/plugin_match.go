package program

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type pluginEvidence struct {
	Route   string                   `json:"route"`
	Relaxed bool                     `json:"relaxed,omitempty"`
	Albums  []sources.Release        `json:"albums,omitempty"`
	Tracks  []sources.TrackCandidate `json:"tracks,omitempty"`
}

func pluginLocalEvidence(e catalog.CurationEvidence) catalog.CurationEvidence {
	e.Compilation = curation.CompilationEvidence(e)
	e = curation.LocalSearchEvidence(e)
	// MB 标签、已有 MB 对应和撤销标记都不能与插件的编号比较。
	e.ExternalID, e.ExternalGroupID, e.ReleaseGroupMatchID, e.ArtistMBID, e.GroupExternalID = "", "", "", "", ""
	e.Suppressions = slices.DeleteFunc(slices.Clone(e.Suppressions), func(s catalog.CurationSuppression) bool { return s.Subject == "external_link" })
	e.Tracks = slices.Clone(e.Tracks)
	for i := range e.Tracks {
		t := &e.Tracks[i]
		t.ExternalID = ""
		t.Identifiers = maps.Clone(t.Identifiers)
		maps.DeleteFunc(t.Identifiers, func(k string, _ []string) bool { return strings.HasPrefix(k, "mb_") })
	}
	return e
}

func pluginCredits(names []string, structured []sources.TrackArtistCredit) []sources.Credit {
	var out []sources.Credit
	for _, a := range structured {
		out = append(out, sources.Credit{Name: a.Name, ArtistID: a.ID, JoinPhrase: a.JoinPhrase})
	}
	if len(out) == 0 {
		for i, name := range names {
			join := ""
			if i < len(names)-1 {
				join = ", "
			}
			out = append(out, sources.Credit{Name: name, JoinPhrase: join})
		}
	}
	return out
}

func albumHeader(c sources.AlbumCandidate) sources.Release {
	r := sources.Release{ID: c.ExternalID, Title: c.Title, Artists: pluginCredits(c.Artists, c.ArtistCredits), Date: c.ReleaseDate, TotalTracks: c.TotalTracks, Artwork: c.Artwork, CoverURL: c.CoverURL, SourceURL: c.SourceURL}
	if r.Date == "" && c.Year > 0 {
		r.Date = strconv.Itoa(c.Year)
	}
	if h := c.Release; h != nil {
		r.Disambiguation, r.Country, r.Status, r.Genres = h.Edition, h.Country, h.Status, h.Genres
		if len(h.Barcodes) > 0 {
			r.Barcode = h.Barcodes[0]
		}
		for _, l := range h.Labels {
			r.Labels = append(r.Labels, sources.Label{Name: l.Name, CatalogNumber: l.CatalogNumber})
		}
		if g := h.Group; g != nil {
			r.Group = sources.Group{ID: g.ID, Title: g.Title, FirstReleaseDate: g.FirstReleaseDate, PrimaryType: g.PrimaryType, SecondaryTypes: g.SecondaryTypes}
			if len(r.Genres) == 0 {
				r.Genres = g.Genres
			}
		}
		if r.Group.PrimaryType == "" && len(h.AlbumTypes) > 0 {
			r.Group.PrimaryType = h.AlbumTypes[0]
			r.Group.SecondaryTypes = h.AlbumTypes[1:]
		}
		for _, m := range h.Media {
			r.Media = append(r.Media, sources.Medium{Position: m.Position, Format: m.Format, Title: m.Title, TrackCount: m.TrackCount})
		}
	}
	return r
}

func reverseTracks(e catalog.CurationEvidence) []catalog.CurationTrack {
	var tracks []catalog.CurationTrack
	for _, t := range e.SortedTracks() {
		if t.Authenticity["title"] == metadata.Real && !t.TitlePlaceholder && t.DurationSeconds > 0 {
			tracks = append(tracks, t)
			if len(tracks) == 2 {
				break
			}
		}
	}
	return tracks
}

func pluginTrackQuery(t catalog.CurationTrack) sources.TrackSearchQuery {
	q := sources.TrackSearchQuery{Title: t.Title, DurationSeconds: t.DurationSeconds}
	if !t.ArtistPlaceholder {
		q.Artist = matchingTrackCredit(t).artist
	}
	return q
}

func (a *pluginAttempt) collect(ctx context.Context, e catalog.CurationEvidence) (pluginEvidence, error) {
	var proof pluginEvidence
	caps := a.source.Capabilities
	if e.CandidateKind == "loose_unknown" {
		if len(e.Tracks) != 1 || !slices.Contains(caps, sources.TrackSearch) {
			return proof, nil
		}
		t := e.Tracks[0]
		if t.TitlePlaceholder || t.ArtistPlaceholder || t.DurationSeconds <= 0 || t.Title == "" || t.Artist == "" {
			return proof, nil
		}
		proof.Route = "single"
		a.cursor.Route = proof.Route
		rows, err := a.searchTracks(ctx, pluginTrackQuery(t))
		proof.Tracks = rows.Items
		return proof, err
	}
	if a.finder == nil || !slices.Contains(caps, sources.AlbumTracks) {
		return proof, nil
	}
	var candidates []sources.AlbumCandidate
	names := localNames(e, "album")
	if names.Title != "" && names.Artist != "" {
		if !slices.Contains(caps, sources.AlbumSearch) {
			return proof, nil
		}
		proof.Route = "album"
		a.cursor.Route = proof.Route
		q := sources.AlbumQuery{Title: names.Title, Artist: names.Artist, TrackCount: len(e.Tracks)}
		rows, err := a.SearchAlbums(ctx, q)
		if err != nil {
			return proof, err
		}
		if title := relaxedTitle(q.Title, e.ScanVersionTerms...); len(rows.Items) == 0 && title != "" && title != q.Title {
			q.Title = title
			proof.Relaxed = true
			rows, err = a.SearchAlbums(ctx, q)
			if err != nil {
				return proof, err
			}
		}
		candidates = rows.Items
	} else {
		tracks := reverseTracks(e)
		if len(tracks) < 2 || !slices.Contains(caps, sources.TrackSearch) {
			return proof, nil
		}
		proof.Route = "reverse"
		a.cursor.Route = proof.Route
		first, err := a.searchTracks(ctx, pluginTrackQuery(tracks[0]))
		if err != nil {
			return proof, err
		}
		if len(first.Items) == 0 {
			return proof, nil
		}
		second, err := a.searchTracks(ctx, pluginTrackQuery(tracks[1]))
		if err != nil {
			return proof, err
		}
		common := map[string]bool{}
		for _, c := range second.Items {
			common[c.AlbumID] = true
		}
		for _, c := range first.Items {
			if c.AlbumID == "" || !common[c.AlbumID] {
				continue
			}
			delete(common, c.AlbumID)
			candidates = append(candidates, sources.AlbumCandidate{ExternalID: c.AlbumID, Title: c.Album, Artists: c.AlbumArtists, ArtistCredits: c.AlbumArtistCredits, TotalTracks: c.TotalTracks, Release: c.Release, Year: c.Year, ReleaseDate: c.ReleaseDate, CoverURL: c.CoverURL, Artwork: c.Artwork, SourceURL: c.SourceURL})
		}
	}
	seen := map[string]bool{}
	for _, c := range candidates {
		if seen[c.ExternalID] {
			continue
		}
		seen[c.ExternalID] = true
		r := albumHeader(c)
		wrong, _ := searchShape(localDiscCounts(e), len(e.Tracks), releaseCandidate("search", r))
		if len(r.Media) == 0 && c.TotalTracks > 0 {
			wrong = c.TotalTracks != len(e.Tracks)
		}
		if c.Release != nil && c.Release.TotalDiscs > 0 && len(e.DiscPositions()) > 1 && len(r.Media) == 0 && c.Release.TotalDiscs != len(e.DiscPositions()) {
			wrong = true
		}
		if wrong {
			// 摘要里的曲数可能包含已下架曲目，同名候选须读曲表才能判断覆盖范围。
			same, relaxed := partialAlbumNames(e, r, c.TotalTracks)
			if !same && !relaxed {
				continue
			}
		}
		r, err := a.readPluginAlbum(ctx, r)
		if err != nil {
			return proof, err
		}
		proof.Albums = append(proof.Albums, r)
		if len(proof.Albums) == 3 {
			break
		}
	}
	return proof, nil
}

func (a *pluginAttempt) readPluginAlbum(ctx context.Context, r sources.Release) (sources.Release, error) {
	body, err := sources.ReadAlbum(ctx, a, r.ID, 4)
	if err != nil {
		return r, err
	}
	r.Media, r.TotalTracks, r.Complete = body.Media, body.TotalTracks, body.Complete
	r.SourceURL = cmp.Or(body.SourceURL, r.SourceURL)
	if len(body.Artwork) > 0 {
		r.Artwork = body.Artwork
	}
	return r, nil
}

// 结构对位输出插件曲目编号。快照保留插件同时给出的独立录音编号。
func pluginTrackIDs(r sources.Release) sources.Release {
	r.Media = slices.Clone(r.Media)
	for i := range r.Media {
		m := &r.Media[i]
		m.Tracks = slices.Clone(m.Tracks)
		for j := range m.Tracks {
			m.Tracks[j].RecordingID = m.Tracks[j].ID
		}
	}
	return r
}

func decidePlugin(e catalog.CurationEvidence, source string, p pluginEvidence) MatchResult {
	m := newMatch("album", "search")
	m.Source = source
	if p.Route == "single" {
		m.Mode = "single"
		var passing []sources.Recording
		for _, t := range p.Tracks {
			ms := int64(t.DurationMS)
			if ms == 0 {
				ms = int64(t.DurationSeconds) * 1000
			}
			r := sources.Recording{ID: t.ExternalID, Title: t.Title, Artists: pluginCredits(t.Artists, t.ArtistCredits), LengthMS: &ms, ISRCs: t.ISRCs}
			c := recordingCandidates("search", []sources.Recording{r})[0]
			c.Source, c.Entity = source, "recording"
			c.Verification = recordingComparison(e, r, "search")
			c.Conflicts = c.Verification.Conflicts
			if _, within := compareLength(e.Tracks[0].DurationSeconds, &ms); !within && !slices.Contains(c.Conflicts, "duration_mismatch") {
				c.Conflicts = append(c.Conflicts, "duration_mismatch")
			}
			if len(c.Conflicts) == 0 {
				passing = append(passing, r)
			}
			m.Candidates = append(m.Candidates, c)
		}
		if len(passing) == 1 {
			m.Status, m.Level, m.Rule, m.Recording = "matched", "recording", "recording_text", &passing[0]
			m.Pairs = []TrackPair{{e.Tracks[0].ID, passing[0].ID}}
		} else if len(passing) > 1 {
			return uncertain(m, "ambiguous")
		} else if len(m.Candidates) > 0 {
			return uncertain(m, candidateConflicts(m.Candidates)...)
		}
		return m
	}
	var passed []verifiedEdition
	method := "search"
	if p.Route == "file_id" {
		method = p.Route
	}
	for _, album := range p.Albums {
		r := pluginTrackIDs(album)
		candidate := releaseCandidate(method, album)
		candidate.Source, candidate.Entity = source, "release"
		c := compareEditionStructure(e, method, r, MatchSnapshot{FormatRelaxed: p.Relaxed}, nil, false, p.Route == "reverse", &candidate)
		if c.tagText.Comparable >= 2 && c.tagText.Matches == 0 {
			c.conflict("track_title_mismatch")
		}
		if p.Route == "reverse" && c.tagText.Matches < 2 {
			c.conflict("track_title_mismatch")
		}
		candidate.Conflicts = c.conflicts
		candidate.Verification = verifyAlbum(e, r, c)
		if r.Complete && c.passes("search") {
			passed = append(passed, verifiedEdition{&r, c})
		} else if rule, _ := partialStructureRule(e, r, MatchSnapshot{Method: method}, !r.Complete); rule != "" {
			c.accepted = append(c.accepted, rule)
			passed = append(passed, verifiedEdition{&r, c})
		}
		m.Candidates = append(m.Candidates, candidate)
	}
	if len(passed) == 0 {
		if len(m.Candidates) > 0 {
			return uncertain(m, candidateConflicts(m.Candidates)...)
		}
		return m
	}
	v := passed[0]
	if len(passed) > 1 && (v.release.Group.ID == "" || slices.ContainsFunc(passed[1:], func(other verifiedEdition) bool { return other.release.Group.ID != v.release.Group.ID })) {
		return uncertain(m, "different_release_groups")
	}
	m.Status, m.Level, m.Rule = "matched", "release", "structure"
	m.Release, m.Pairs, m.AcceptedDifferences = v.release, v.comparison.pairs, v.comparison.accepted
	m.MultipleEditions = len(passed) > 1 || v.comparison.groupOnly() || slices.ContainsFunc(m.AcceptedDifferences, func(s string) bool { return strings.HasPrefix(s, "partial_") })
	if m.MultipleEditions {
		m.Pairs = nil
	}
	return m
}
