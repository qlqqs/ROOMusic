package plugins

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/sources"
)

func (d *trackDecoder) externalID(obj trackObject) string {
	id := d.text(obj["external_id"])
	if len(id) > 128 {
		d.invalid = true
	}
	return id
}

func (d *trackDecoder) candidate(raw json.RawMessage) sources.TrackCandidate {
	obj := d.object(raw)
	v := sources.TrackCandidate{
		Source:             "plugin:" + d.source.Manifest.ID,
		ExternalID:         d.externalID(obj),
		Title:              d.name(obj["title"]),
		Artists:            trackList(d, obj["artists"], d.name),
		SourceURL:          d.url(obj["source_url"]),
		ArtistIDs:          trackList(d, obj["artist_ids"], d.id),
		Album:              d.text(obj["album"]),
		AlbumID:            d.id(obj["album_id"]),
		AlbumArtists:       trackList(d, obj["album_artists"], d.name),
		TrackNumber:        d.count(obj["track_number"]),
		DiscNumber:         d.count(obj["disc_number"]),
		TotalTracks:        d.count(obj["total_tracks"]),
		DurationSeconds:    d.count(obj["duration_seconds"]),
		Year:               d.count(obj["year"]),
		ReleaseDate:        d.date(obj["release_date"]),
		Genre:              d.text(obj["genre"]),
		ISRC:               d.text(obj["isrc"]),
		Aliases:            trackList(d, obj["aliases"], d.name),
		CoverURL:           d.imageURL(obj["cover_url"]),
		Raw:                obj["raw"],
		TrackNumberText:    d.text(obj["track_number_text"]),
		DurationMS:         d.count(obj["duration_ms"]),
		Genres:             trackList(d, obj["genres"], d.name),
		ISRCs:              trackList(d, obj["isrcs"], d.name),
		LocalizedAliases:   trackList(d, obj["localized_aliases"], d.alias),
		ArtistCredits:      trackList(d, obj["artist_credits"], d.artist),
		AlbumArtistCredits: trackList(d, obj["album_artist_credits"], d.artist),
		RoleCredits:        trackList(d, obj["role_credits"], d.role),
		Identifiers:        trackList(d, obj["identifiers"], d.identifier),
		Recording:          trackOptional(obj["recording"], d.recording),
		Release:            trackOptional(obj["release"], d.release),
		Works:              trackList(d, obj["works"], d.work),
		Artwork:            trackList(d, obj["artwork"], d.artwork),
		LyricRefs:          trackList(d, obj["lyric_refs"], d.lyric),
		Evidence:           trackList(d, obj["evidence"], d.evidence),
	}
	if strings.TrimSpace(v.ExternalID) == "" || len(v.Artists) == 0 || v.SourceURL == "" ||
		len(v.ArtistIDs) != 0 && len(v.ArtistIDs) != len(v.Artists) || v.Year > 9999 {
		d.invalid = true
	}
	if v.Raw != nil && (v.Raw[0] != '{' || len(v.Raw) > 8<<10) {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) identifier(raw json.RawMessage) sources.TrackIdentifier {
	obj := d.object(raw)
	v := sources.TrackIdentifier{
		Scheme: d.text(obj["scheme"]),
		Value:  d.id(obj["value"]),
	}
	if !identifierScheme.MatchString(v.Scheme) || strings.TrimSpace(v.Value) == "" {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) alias(raw json.RawMessage) sources.TrackAlias {
	obj := d.object(raw)
	return sources.TrackAlias{
		Name:     d.name(obj["name"]),
		Locale:   d.text(obj["locale"]),
		SortName: d.text(obj["sort_name"]),
		Primary:  d.boolean(obj["primary"]),
	}
}

func (d *trackDecoder) artist(raw json.RawMessage) sources.TrackArtistCredit {
	return d.artistFields(d.object(raw))
}

func (d *trackDecoder) artistFields(obj trackObject) sources.TrackArtistCredit {
	return sources.TrackArtistCredit{
		Name:            d.name(obj["name"]),
		ID:              d.id(obj["id"]),
		CanonicalName:   d.text(obj["canonical_name"]),
		SortName:        d.text(obj["sort_name"]),
		JoinPhrase:      d.text(obj["join_phrase"]),
		Aliases:         trackList(d, obj["aliases"], d.alias),
		Type:            d.text(obj["type"]),
		Country:         d.text(obj["country"]),
		Disambiguation:  d.text(obj["disambiguation"]),
		Description:     d.text(obj["description"]),
		Classifications: trackList(d, obj["classifications"], d.identifier),
		Links:           trackList(d, obj["links"], d.link),
		Identifiers:     trackList(d, obj["identifiers"], d.identifier),
	}
}

func (d *trackDecoder) link(raw json.RawMessage) sources.TrackArtistLink {
	obj := d.object(raw)
	v := sources.TrackArtistLink{
		Kind: d.name(obj["kind"]),
		URL:  d.url(obj["url"]),
		Lang: d.text(obj["lang"]),
	}
	if v.URL == "" {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) role(raw json.RawMessage) sources.TrackRoleCredit {
	obj := d.object(raw)
	return sources.TrackRoleCredit{
		TrackArtistCredit: d.artistFields(obj),
		Role:              d.name(obj["role"]),
		Detail:            d.text(obj["detail"]),
	}
}

func (d *trackDecoder) recording(raw json.RawMessage) sources.TrackRecording {
	obj := d.object(raw)
	return sources.TrackRecording{
		ID:               d.id(obj["id"]),
		Title:            d.text(obj["title"]),
		Version:          d.text(obj["version"]),
		Live:             d.boolean(obj["live"]),
		Language:         d.text(obj["language"]),
		DurationMS:       d.count(obj["duration_ms"]),
		RecordingDate:    d.date(obj["recording_date"]),
		StartDate:        d.date(obj["start_date"]),
		EndDate:          d.date(obj["end_date"]),
		FirstReleaseDate: d.date(obj["first_release_date"]),
		ArtistCredits:    trackList(d, obj["artist_credits"], d.artist),
		RoleCredits:      trackList(d, obj["role_credits"], d.role),
		Aliases:          trackList(d, obj["aliases"], d.alias),
		Identifiers:      trackList(d, obj["identifiers"], d.identifier),
	}
}

func (d *trackDecoder) work(raw json.RawMessage) sources.TrackWork {
	obj := d.object(raw)
	return sources.TrackWork{
		Title:          d.name(obj["title"]),
		ID:             d.id(obj["id"]),
		ParentID:       d.id(obj["parent_id"]),
		MovementTitle:  d.text(obj["movement_title"]),
		MovementNumber: d.count(obj["movement_number"]),
		MovementTotal:  d.count(obj["movement_total"]),
		Catalogs:       trackList(d, obj["catalogs"], d.catalog),
		RoleCredits:    trackList(d, obj["role_credits"], d.role),
		Identifiers:    trackList(d, obj["identifiers"], d.identifier),
	}
}

func (d *trackDecoder) catalog(raw json.RawMessage) sources.TrackCatalogNumber {
	obj := d.object(raw)
	return sources.TrackCatalogNumber{
		System: d.text(obj["system"]),
		Number: d.name(obj["number"]),
	}
}

func (d *trackDecoder) release(raw json.RawMessage) sources.TrackRelease {
	obj := d.object(raw)
	return sources.TrackRelease{
		Edition:       d.text(obj["edition"]),
		Country:       d.text(obj["country"]),
		Events:        trackList(d, obj["events"], d.event),
		Status:        d.text(obj["status"]),
		Packaging:     d.text(obj["packaging"]),
		Language:      d.text(obj["language"]),
		Script:        d.text(obj["script"]),
		SourceType:    d.text(obj["source_type"]),
		MediaType:     d.text(obj["media_type"]),
		AlbumTypes:    trackList(d, obj["album_types"], d.name),
		Compilation:   d.boolean(obj["compilation"]),
		Genres:        trackList(d, obj["genres"], d.name),
		Barcodes:      trackList(d, obj["barcodes"], d.name),
		Labels:        trackList(d, obj["labels"], d.label),
		TotalDiscs:    d.count(obj["total_discs"]),
		Media:         trackList(d, obj["media"], d.medium),
		MediaComplete: d.boolean(obj["media_complete"]),
		Group:         trackOptional(obj["group"], d.group),
		Aliases:       trackList(d, obj["aliases"], d.alias),
		RoleCredits:   trackList(d, obj["role_credits"], d.role),
		Identifiers:   trackList(d, obj["identifiers"], d.identifier),
	}
}

func (d *trackDecoder) event(raw json.RawMessage) sources.TrackReleaseEvent {
	obj := d.object(raw)
	v := sources.TrackReleaseEvent{
		Country: d.text(obj["country"]),
		Date:    d.date(obj["date"]),
	}
	if strings.TrimSpace(v.Country) == "" && v.Date == "" {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) label(raw json.RawMessage) sources.TrackLabel {
	obj := d.object(raw)
	v := sources.TrackLabel{
		ID:            d.id(obj["id"]),
		Name:          d.text(obj["name"]),
		CatalogNumber: d.text(obj["catalog_number"]),
		Identifiers:   trackList(d, obj["identifiers"], d.identifier),
	}
	if strings.TrimSpace(v.Name) == "" && strings.TrimSpace(v.CatalogNumber) == "" {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) medium(raw json.RawMessage) sources.TrackMedium {
	obj := d.object(raw)
	v := sources.TrackMedium{
		Position:    d.count(obj["position"]),
		Title:       d.text(obj["title"]),
		Format:      d.text(obj["format"]),
		TrackCount:  d.count(obj["track_count"]),
		DiscIDs:     trackList(d, obj["disc_ids"], d.name),
		Identifiers: trackList(d, obj["identifiers"], d.identifier),
	}
	if v.Position < 1 {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) group(raw json.RawMessage) sources.TrackReleaseGroup {
	obj := d.object(raw)
	return sources.TrackReleaseGroup{
		ID:               d.id(obj["id"]),
		Title:            d.text(obj["title"]),
		PrimaryType:      d.text(obj["primary_type"]),
		SecondaryTypes:   trackList(d, obj["secondary_types"], d.name),
		FirstReleaseDate: d.date(obj["first_release_date"]),
		Genres:           trackList(d, obj["genres"], d.name),
		Aliases:          trackList(d, obj["aliases"], d.alias),
		Identifiers:      trackList(d, obj["identifiers"], d.identifier),
	}
}

func (d *trackDecoder) attribution(obj trackObject) sources.TrackAttribution {
	return sources.TrackAttribution{
		ExternalID: d.externalID(obj),
		SourceURL:  d.url(obj["source_url"]),
		Author:     d.text(obj["author"]),
		License:    d.text(obj["license"]),
		LicenseURL: d.url(obj["license_url"]),
	}
}

func (d *trackDecoder) artwork(raw json.RawMessage) sources.TrackArtwork {
	obj := d.object(raw)
	v := sources.TrackArtwork{
		TrackAttribution: d.attribution(obj),
		Scope:            d.text(obj["scope"]),
		Kind:             d.name(obj["kind"]),
		URL:              d.imageURL(obj["url"]),
		MIME:             d.text(obj["mime"]),
		Width:            d.count(obj["width"]),
		Height:           d.count(obj["height"]),
	}
	if !slices.Contains([]string{"track", "recording", "release", "release_group"}, v.Scope) || v.URL == "" {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) lyric(raw json.RawMessage) sources.TrackLyricRef {
	obj := d.object(raw)
	v := sources.TrackLyricRef{
		TrackAttribution: d.attribution(obj),
		Kind:             d.text(obj["kind"]),
		Lang:             d.text(obj["lang"]),
	}
	if strings.TrimSpace(v.ExternalID) == "" || v.SourceURL == "" {
		d.invalid = true
	}
	if obj["kind"] != nil && !slices.Contains([]string{"plain", "synced", "instrumental"}, v.Kind) {
		d.invalid = true
	}
	return v
}

func (d *trackDecoder) evidence(raw json.RawMessage) sources.TrackEvidence {
	obj := d.object(raw)
	v := sources.TrackEvidence{
		TrackAttribution: d.attribution(obj),
		Paths:            trackList(d, obj["paths"], d.name),
	}
	if len(v.Paths) == 0 || v.SourceURL == "" {
		d.invalid = true
	}
	for _, path := range v.Paths {
		if !strings.HasPrefix(path, "/") {
			d.invalid = true
		}
	}
	return v
}
