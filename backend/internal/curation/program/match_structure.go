package program

import (
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 同一次判定依次核对发行、曲位、时长和反证；来源负责准备同一编号空间内的证据。
func compareEditionStructure(e catalog.CurationEvidence, method string, r sources.Release, snapshot MatchSnapshot, sampledTracks []catalog.CurationTrack, artistCreditVerified, reverse bool, candidate *Candidate) comparison {
	var c comparison
	if method == "model" && snapshot.hasRecordingLookups() {
		c = modelAlbumComparison(e, r, snapshot)
	} else {
		c.compareRelease(e, method, r)
		trackMethod := method
		if method == "file_id" {
			trackMethod = "search"
		}
		c.compareTracks(e, trackMethod, r)
		c.acoustidAgree = c.compareRecordingLookups(snapshot, method, sampledTracks)
	}
	c.artistMatch = artistCreditVerified || c.artistMatch
	if method == "tag_id" {
		c.artistMatch = c.artistMatch || snapshot.TagArtist != "" && albumArtist(e) == snapshot.TagArtist && r.ID == snapshot.TagReleaseID
		c.tagText.TitleMatch, c.tagText.ArtistMatch = c.titleMatch, c.artistMatch
		candidate.TextEvidence = &c.tagText
		if e.Authenticity["title"] == metadata.Real && e.SelectedArtistAuth() == metadata.Real && looseKey(r.Title) != "" && looseKey(credits(r.Artists)) != "" && !c.titleMatch && !c.artistMatch && c.tagText.Matches == 0 {
			if c.tagText.Comparable > 0 {
				c.conflict("tag_text_mismatch")
			} else {
				c.conflict("title_artist_mismatch")
			}
		}
	}
	if method == "search" || method == "model" {
		c.artistMatch = c.artistMatch || matchesSearchArtist(albumArtist(e), credits(r.Artists))
		if snapshot.FormatRelaxed {
			c.titleMatch = c.titleMatch || !e.TitlePlaceholder && sameText(relaxedTitle(e.Title, e.ScanVersionTerms...), r.Title)
		}
	}
	if (method == "catalog_number" && (e.Authenticity["label"] == metadata.Inferred || e.Authenticity["catalog_number"] == metadata.Inferred) || method == "barcode" && inferredBarcode(e, r.Barcode)) && !c.durationsOK {
		c.conflict("duration_missing")
	}
	if reverse && c.tagText.Matches >= 2 {
		c.titleMatch = c.titleMatch || e.TitlePlaceholder || e.Title == ""
		c.artistMatch = c.artistMatch || e.ArtistPlaceholder || albumArtist(e) == ""
	}
	c.classify(e, r, method)
	return c
}
