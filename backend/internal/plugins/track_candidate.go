package plugins

import (
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/sources"
)

func (d *trackDecoder) externalID(obj trackObject) string {
	id := d.text(obj.take("external_id"))
	if len(id) > 128 {
		obj.fail("external_id")
	}
	return id
}

func (d *trackDecoder) candidate(obj trackObject) sources.TrackCandidate {
	v := sources.TrackCandidate{
		Source:             "plugin:" + d.source.Manifest.ID,
		ExternalID:         d.externalID(obj),
		Title:              d.name(obj.take("title")),
		Artists:            trackList(d, obj.take("artists"), d.name),
		SourceURL:          d.url(obj.take("source_url")),
		ArtistIDs:          trackList(d, obj.take("artist_ids"), d.id),
		Album:              d.text(obj.take("album")),
		AlbumID:            d.id(obj.take("album_id")),
		AlbumArtists:       trackList(d, obj.take("album_artists"), d.name),
		TrackNumber:        d.count(obj.take("track_number")),
		DiscNumber:         d.count(obj.take("disc_number")),
		TotalTracks:        d.count(obj.take("total_tracks")),
		DurationSeconds:    d.count(obj.take("duration_seconds")),
		Year:               d.count(obj.take("year")),
		ReleaseDate:        d.date(obj.take("release_date")),
		Genre:              d.text(obj.take("genre")),
		ISRC:               d.text(obj.take("isrc")),
		Aliases:            trackList(d, obj.take("aliases"), d.name),
		CoverURL:           d.imageURL(obj.take("cover_url")),
		Raw:                obj.take("raw"),
		TrackNumberText:    d.text(obj.take("track_number_text")),
		DurationMS:         d.count(obj.take("duration_ms")),
		Genres:             trackList(d, obj.take("genres"), d.name),
		ISRCs:              trackList(d, obj.take("isrcs"), d.name),
		LocalizedAliases:   trackObjects(d, obj.take("localized_aliases"), d.alias),
		ArtistCredits:      trackObjects(d, obj.take("artist_credits"), d.artist),
		AlbumArtistCredits: trackObjects(d, obj.take("album_artist_credits"), d.artist),
		RoleCredits:        trackObjects(d, obj.take("role_credits"), d.role),
		Identifiers:        trackObjects(d, obj.take("identifiers"), d.identifier),
		Recording:          trackOptional(d, obj.take("recording"), d.recording),
		Release:            trackOptional(d, obj.take("release"), d.release),
		Works:              trackObjects(d, obj.take("works"), d.work),
		Artwork:            trackObjects(d, obj.take("artwork"), d.artwork),
		LyricRefs:          trackObjects(d, obj.take("lyric_refs"), d.lyric),
		Evidence:           trackObjects(d, obj.take("evidence"), d.evidence),
	}
	switch {
	case strings.TrimSpace(v.ExternalID) == "":
		obj.fail("external_id")
	case len(v.Artists) == 0:
		obj.fail("artists")
	case v.SourceURL == "":
		obj.fail("source_url")
	case len(v.ArtistIDs) != 0 && len(v.ArtistIDs) != len(v.Artists):
		obj.fail("artist_ids")
	case v.Year > 9999:
		obj.fail("year")
	}
	if v.Raw != nil && (v.Raw[0] != '{' || len(v.Raw) > 8<<10) {
		obj.fail("raw")
	}
	return v
}

func (d *trackDecoder) identifier(obj trackObject) sources.TrackIdentifier {
	v := sources.TrackIdentifier{
		Scheme: d.text(obj.take("scheme")),
		Value:  d.id(obj.take("value")),
	}
	if !identifierScheme.MatchString(v.Scheme) {
		obj.fail("scheme")
	}
	if strings.TrimSpace(v.Value) == "" {
		obj.fail("value")
	}
	return v
}

func (d *trackDecoder) alias(obj trackObject) sources.TrackAlias {
	return sources.TrackAlias{
		Name:     d.name(obj.take("name")),
		Locale:   d.text(obj.take("locale")),
		SortName: d.text(obj.take("sort_name")),
		Primary:  d.boolean(obj.take("primary")),
	}
}

func (d *trackDecoder) artist(obj trackObject) sources.TrackArtistCredit {
	return sources.TrackArtistCredit{
		Name:            d.name(obj.take("name")),
		ID:              d.id(obj.take("id")),
		CanonicalName:   d.text(obj.take("canonical_name")),
		SortName:        d.text(obj.take("sort_name")),
		JoinPhrase:      d.text(obj.take("join_phrase")),
		Aliases:         trackObjects(d, obj.take("aliases"), d.alias),
		Type:            d.text(obj.take("type")),
		Country:         d.text(obj.take("country")),
		Disambiguation:  d.text(obj.take("disambiguation")),
		Description:     d.text(obj.take("description")),
		Classifications: trackObjects(d, obj.take("classifications"), d.identifier),
		Links:           trackObjects(d, obj.take("links"), d.link),
		Identifiers:     trackObjects(d, obj.take("identifiers"), d.identifier),
	}
}

func (d *trackDecoder) link(obj trackObject) sources.TrackArtistLink {
	v := sources.TrackArtistLink{
		Kind: d.name(obj.take("kind")),
		URL:  d.url(obj.take("url")),
		Lang: d.text(obj.take("lang")),
	}
	if v.URL == "" {
		obj.fail("url")
	}
	return v
}

func (d *trackDecoder) role(obj trackObject) sources.TrackRoleCredit {
	return sources.TrackRoleCredit{
		TrackArtistCredit: d.artist(obj),
		Role:              d.name(obj.take("role")),
		Detail:            d.text(obj.take("detail")),
	}
}

func (d *trackDecoder) recording(obj trackObject) sources.TrackRecording {
	return sources.TrackRecording{
		ID:               d.id(obj.take("id")),
		Title:            d.text(obj.take("title")),
		Version:          d.text(obj.take("version")),
		Live:             d.boolean(obj.take("live")),
		Language:         d.text(obj.take("language")),
		DurationMS:       d.count(obj.take("duration_ms")),
		RecordingDate:    d.date(obj.take("recording_date")),
		StartDate:        d.date(obj.take("start_date")),
		EndDate:          d.date(obj.take("end_date")),
		FirstReleaseDate: d.date(obj.take("first_release_date")),
		ArtistCredits:    trackObjects(d, obj.take("artist_credits"), d.artist),
		RoleCredits:      trackObjects(d, obj.take("role_credits"), d.role),
		Aliases:          trackObjects(d, obj.take("aliases"), d.alias),
		Identifiers:      trackObjects(d, obj.take("identifiers"), d.identifier),
	}
}

func (d *trackDecoder) work(obj trackObject) sources.TrackWork {
	return sources.TrackWork{
		Title:          d.name(obj.take("title")),
		ID:             d.id(obj.take("id")),
		ParentID:       d.id(obj.take("parent_id")),
		MovementTitle:  d.text(obj.take("movement_title")),
		MovementNumber: d.count(obj.take("movement_number")),
		MovementTotal:  d.count(obj.take("movement_total")),
		Catalogs:       trackObjects(d, obj.take("catalogs"), d.catalog),
		RoleCredits:    trackObjects(d, obj.take("role_credits"), d.role),
		Identifiers:    trackObjects(d, obj.take("identifiers"), d.identifier),
	}
}

func (d *trackDecoder) catalog(obj trackObject) sources.TrackCatalogNumber {
	return sources.TrackCatalogNumber{
		System: d.text(obj.take("system")),
		Number: d.name(obj.take("number")),
	}
}

func (d *trackDecoder) release(obj trackObject) sources.TrackRelease {
	return sources.TrackRelease{
		Edition:       d.text(obj.take("edition")),
		Country:       d.text(obj.take("country")),
		Events:        trackObjects(d, obj.take("events"), d.event),
		Status:        d.text(obj.take("status")),
		Packaging:     d.text(obj.take("packaging")),
		Language:      d.text(obj.take("language")),
		Script:        d.text(obj.take("script")),
		SourceType:    d.text(obj.take("source_type")),
		MediaType:     d.text(obj.take("media_type")),
		AlbumTypes:    trackList(d, obj.take("album_types"), d.name),
		Compilation:   d.boolean(obj.take("compilation")),
		Genres:        trackList(d, obj.take("genres"), d.name),
		Barcodes:      trackList(d, obj.take("barcodes"), d.name),
		Labels:        trackObjects(d, obj.take("labels"), d.label),
		TotalDiscs:    d.count(obj.take("total_discs")),
		Media:         trackObjects(d, obj.take("media"), d.medium),
		MediaComplete: d.boolean(obj.take("media_complete")),
		Group:         trackOptional(d, obj.take("group"), d.group),
		Aliases:       trackObjects(d, obj.take("aliases"), d.alias),
		RoleCredits:   trackObjects(d, obj.take("role_credits"), d.role),
		Identifiers:   trackObjects(d, obj.take("identifiers"), d.identifier),
	}
}

func (d *trackDecoder) event(obj trackObject) sources.TrackReleaseEvent {
	v := sources.TrackReleaseEvent{
		Country: d.text(obj.take("country")),
		Date:    d.date(obj.take("date")),
	}
	if strings.TrimSpace(v.Country) == "" && v.Date == "" {
		obj.fail("date")
	}
	return v
}

func (d *trackDecoder) label(obj trackObject) sources.TrackLabel {
	v := sources.TrackLabel{
		ID:            d.id(obj.take("id")),
		Name:          d.text(obj.take("name")),
		CatalogNumber: d.text(obj.take("catalog_number")),
		Identifiers:   trackObjects(d, obj.take("identifiers"), d.identifier),
	}
	if strings.TrimSpace(v.Name) == "" && strings.TrimSpace(v.CatalogNumber) == "" {
		obj.fail("name")
	}
	return v
}

func (d *trackDecoder) medium(obj trackObject) sources.TrackMedium {
	v := d.mediumFields(obj)
	v.Identifiers = trackObjects(d, obj.take("identifiers"), d.identifier)
	return v
}

func (d *trackDecoder) mediumFields(obj trackObject) sources.TrackMedium {
	v := sources.TrackMedium{
		Position:   d.count(obj.take("position")),
		Title:      d.text(obj.take("title")),
		Format:     d.text(obj.take("format")),
		TrackCount: d.count(obj.take("track_count")),
		DiscIDs:    trackList(d, obj.take("disc_ids"), d.name),
	}
	if v.Position < 1 {
		obj.fail("position")
	}
	return v
}

func (d *trackDecoder) group(obj trackObject) sources.TrackReleaseGroup {
	return sources.TrackReleaseGroup{
		ID:               d.id(obj.take("id")),
		Title:            d.text(obj.take("title")),
		PrimaryType:      d.text(obj.take("primary_type")),
		SecondaryTypes:   trackList(d, obj.take("secondary_types"), d.name),
		FirstReleaseDate: d.date(obj.take("first_release_date")),
		Genres:           trackList(d, obj.take("genres"), d.name),
		Aliases:          trackObjects(d, obj.take("aliases"), d.alias),
		Identifiers:      trackObjects(d, obj.take("identifiers"), d.identifier),
	}
}

func (d *trackDecoder) attribution(obj trackObject) sources.TrackAttribution {
	return sources.TrackAttribution{
		ExternalID: d.externalID(obj),
		SourceURL:  d.url(obj.take("source_url")),
		Author:     d.text(obj.take("author")),
		License:    d.text(obj.take("license")),
		LicenseURL: d.url(obj.take("license_url")),
	}
}

func (d *trackDecoder) artwork(obj trackObject) sources.TrackArtwork {
	v := sources.TrackArtwork{
		TrackAttribution: d.attribution(obj),
		Scope:            d.text(obj.take("scope")),
		Kind:             d.name(obj.take("kind")),
		URL:              d.imageURL(obj.take("url")),
		MIME:             d.text(obj.take("mime")),
		Width:            d.count(obj.take("width")),
		Height:           d.count(obj.take("height")),
	}
	if !slices.Contains([]string{"track", "recording", "release", "release_group"}, v.Scope) {
		obj.fail("scope")
	}
	if v.URL == "" {
		obj.fail("url")
	}
	return v
}

func (d *trackDecoder) lyric(obj trackObject) sources.TrackLyricRef {
	kind := obj.take("kind")
	v := sources.TrackLyricRef{
		TrackAttribution: d.attribution(obj),
		Kind:             d.text(kind),
		Lang:             d.text(obj.take("lang")),
	}
	if strings.TrimSpace(v.ExternalID) == "" {
		obj.fail("external_id")
	}
	if v.SourceURL == "" {
		obj.fail("source_url")
	}
	if kind != nil && !slices.Contains([]string{"plain", "synced", "instrumental"}, v.Kind) {
		obj.fail("kind")
	}
	return v
}

func (d *trackDecoder) evidence(obj trackObject) sources.TrackEvidence {
	v := sources.TrackEvidence{
		TrackAttribution: d.attribution(obj),
		Paths:            trackList(d, obj.take("paths"), d.name),
	}
	if len(v.Paths) == 0 {
		obj.fail("paths")
	}
	if v.SourceURL == "" {
		obj.fail("source_url")
	}
	for _, path := range v.Paths {
		if !strings.HasPrefix(path, "/") {
			obj.fail("paths")
		}
	}
	return v
}
