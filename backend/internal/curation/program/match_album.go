package program

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type TagTextEvidence struct {
	TitleMatch  bool `json:"title_match"`
	ArtistMatch bool `json:"artist_match"`
	Comparable  int  `json:"comparable"`
	Matches     int  `json:"matches"`
}

type comparison struct {
	tagText                                                        TagTextEvidence
	pairedTitles                                                   map[string]string
	pairs                                                          []TrackPair
	conflicts                                                      []string
	countEqual, durationsOK, titleMatch, artistMatch, labelMatch   bool
	isrcAgree, acoustidAgree                                       int
	recordingLookupCount, sampledRecordingAgree                    int
	sampledRecordingMethod                                         string
	comparable, within                                             int
	accepted                                                       []string
	classified, regional, exactEdition, catalogExact, videoDropped bool
	differences                                                    []DurationDifference
}

func (c *comparison) conflict(code string) {
	if code != "" && !slices.Contains(c.conflicts, code) {
		c.conflicts = append(c.conflicts, code)
	}
}

func (c comparison) passes(method string) bool {
	if len(c.pairs) == 0 || len(c.conflicts) > 0 {
		return false
	}
	switch method {
	case "search", "model":
		return c.countEqual && c.durationsOK
	case "tag_id":
		return c.countEqual || c.durationsOK
	case "barcode":
		return c.countEqual && (c.durationsOK || c.titleMatch || c.artistMatch)
	case "catalog_number":
		return c.countEqual && (c.labelMatch || c.durationsOK)
	case "isrc":
		return c.countEqual && c.isrcAgree > 0
	case "acoustid":
		return c.countEqual && c.durationsOK && c.acoustidAgree > 0
	case "disc_id":
		return c.countEqual && (c.titleMatch || c.artistMatch)
	}
	return false
}

func withinHardLength(local int, ms int64) bool {
	seconds := float64(ms) / 1000
	return math.Abs(float64(local)-seconds) <= math.Max(10, math.Min(30, seconds*.05))
}

func barcodeKey(s string) string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
	return strings.TrimLeft(digits, "0")
}

var catalogSeparators = strings.NewReplacer(".", "", "/", "")

func catalogNumberKey(s string) string {
	return catalogSeparators.Replace(textnorm.CatalogNumber(s))
}

func barcodeMismatch(local []string, barcode string) bool {
	remote := barcodeKey(barcode)
	if remote == "" {
		return false
	}
	known := false
	for _, value := range local {
		key := barcodeKey(value)
		if key == remote {
			return false
		}
		known = known || key != ""
	}
	return known
}

func (c *comparison) compareRelease(e catalog.CurationEvidence, method string, r sources.Release) {
	localTitle, title := looseKey(e.Title), looseKey(r.Title)
	localArtist, artist := artistKey(albumArtist(e)), artistKey(credits(r.Artists))
	compareTitle := !e.TitlePlaceholder && localTitle != "" && title != ""
	compareArtist := !e.ArtistPlaceholder && localArtist != "" && artist != ""
	c.titleMatch = compareTitle && localTitle == title
	c.artistMatch = compareArtist && localArtist == artist || creditID(r.Artists, e.ArtistMBID) || (e.Compilation && creditID(r.Artists, variousArtistsID))
	if (method == "barcode" || method == "catalog_number" || method == "isrc" || method == "acoustid") && compareTitle && compareArtist && !c.titleMatch && !c.artistMatch {
		c.conflict("title_artist_mismatch")
	}
	if barcodeMismatch(e.Barcodes, r.Barcode) {
		c.conflict("barcode_mismatch")
	}

	cat := catalogNumberKey(e.CatalogNumber)
	hasNumber, matchedNumber := false, false
	for _, l := range r.Labels {
		c.labelMatch = c.labelMatch || sameLabel(e.Label, l.Name)
		n := catalogNumberKey(l.CatalogNumber)
		hasNumber = hasNumber || n != ""
		matchedNumber = matchedNumber || cat == n
	}
	c.catalogExact = cat != "" && matchedNumber && e.Authenticity["catalog_number"] == metadata.Real
	c.exactEdition = c.catalogExact
	for i, b := range e.Barcodes {
		if i < len(e.BarcodeAuthenticity) && e.BarcodeAuthenticity[i] == metadata.Real && barcodeKey(b) != "" && barcodeKey(b) == barcodeKey(r.Barcode) {
			c.exactEdition = true
		}
	}
	if method == "catalog_number" && cat != "" && e.Label != "" && len(r.Labels) > 0 &&
		!slices.ContainsFunc(r.Labels, func(l sources.Label) bool {
			return catalogNumberKey(l.CatalogNumber) == cat && sameLabel(e.Label, l.Name)
		}) {
		c.conflict("catalog_mismatch")
	}
	if cat != "" && hasNumber && !matchedNumber {
		c.conflict("catalog_mismatch")
	}
	if ids := tags(e.Tracks, "mb_release"); len(ids) > 1 {
		c.conflict("mixed_release_tags")
	} else if len(ids) == 1 && ids[0] != r.ID {
		c.conflict("release_tag_mismatch")
	}
	if ids := tags(e.Tracks, "mb_release_group"); slices.ContainsFunc(ids, func(id string) bool { return id != r.Group.ID }) {
		c.conflict("group_tag_mismatch")
	}
	artists := tags(e.Tracks, "mb_album_artist")
	if len(artists) == 0 {
		artists = tags(e.Tracks, "mb_artist")
	}
	if slices.ContainsFunc(artists, func(id string) bool {
		return !slices.ContainsFunc(r.Artists, func(a sources.Credit) bool { return a.ArtistID == id })
	}) {
		c.conflict("artist_tag_mismatch")
	}
	for _, id := range tags(e.Tracks, "mb_disc") {
		if !slices.ContainsFunc(r.Media, func(m sources.Medium) bool { return slices.Contains(m.DiscIDs, id) }) {
			c.conflict("disc_tag_mismatch")
			break
		}
	}
	// 只有文件给出的 CD 才构成介质反证，模型介质只用于同组选版。
	scanMedium := e.MediaType
	if e.Automatic["media_type"] || e.Corrected["media_type"] {
		scanMedium = e.ScanMediaType
	}
	if strings.EqualFold(scanMedium, "CD") && !slices.ContainsFunc(r.Media, func(m sources.Medium) bool {
		return !videoMediumFormat(m.Format) && strings.Contains(strings.ToUpper(m.Format), "CD")
	}) {
		c.conflict("media_format_mismatch")
	}
	if strings.EqualFold(r.Status, "Pseudo-Release") {
		c.conflict("pseudo_release")
	}
	for _, code := range releaseBlocks(e, r.ID, r.Group.ID) {
		c.conflict(code)
	}
}

type trackPosition struct{ disc, position int }

func exactNumberMatch(e catalog.CurationEvidence, method string, r sources.Release) bool {
	var query curation.ReleaseSearch
	switch method {
	case "barcode":
		query.Barcodes = e.SearchBarcodes()
	case "catalog_number":
		query.CatalogNumber = e.Authenticity["catalog_number"].SearchValue(e.CatalogNumber)
		query.Label = e.Authenticity["label"].SearchValue(e.Label)
	default:
		return false
	}
	hits, _ := identifierHits(query, []sources.Release{r})
	return len(hits) != 0
}

func corroboratedISRCMismatch(numberMatch, strictLength bool, t catalog.CurationTrack, title string) bool {
	return numberMatch && strictLength && !t.TitlePlaceholder && sameText(t.Title, title)
}

func (c *comparison) compareTracks(e catalog.CurationEvidence, method string, release sources.Release) {
	local := e.SortedTracks()
	discs := e.DiscPositions()
	media, dropped := orderedMatchMedia(release, len(discs))
	c.videoDropped = dropped
	singleDiscLayout := len(discs) == 1 && len(media) > 1
	flatten := singleDiscLayout && (method == "search" || method == "acoustid" || method == "model")
	if !flatten && (len(discs) > 1 || method == "acoustid" || method == "search") && len(discs) != len(media) {
		c.conflict("media_count_mismatch")
	}
	localCounts := map[int]int{}
	inferred := false
	for i, t := range local {
		if i > 0 && t.Disc == local[i-1].Disc && t.Position == local[i-1].Position {
			c.conflict("position_conflict")
			return
		}
		inferred = inferred || t.PositionInferred
		localCounts[t.Disc]++
	}
	var remote []trackPosition
	at := map[trackPosition]sources.Track{}
	shape := len(discs) <= 1 || len(discs) == len(media)
	for i, m := range media {
		tracks := slices.Clone(m.Tracks)
		slices.SortFunc(tracks, func(a, b sources.Track) int { return cmp.Compare(a.Position, b.Position) })
		if m.TrackCount > 0 && m.TrackCount != len(tracks) {
			shape = false
		}
		if !flatten && (len(discs) > 1 || method == "search") && (i >= len(discs) || localCounts[discs[i]] != len(tracks)) {
			shape = false
		}
		for _, t := range tracks {
			key := trackPosition{m.Position, t.Position}
			if _, exists := at[key]; exists {
				c.conflict("position_conflict")
				return
			}
			at[key] = t
			remote = append(remote, key)
		}
	}
	c.countEqual = shape && len(local) == len(remote)
	subset := method == "tag_id" && !inferred && (!singleDiscLayout || !c.countEqual)
	if !subset && !c.countEqual {
		if flatten {
			c.conflict("media_count_mismatch")
		}
		c.conflict("track_count")
		return
	}

	// 地区版例外须逐个位置核实，不能只按两张曲表的顺序凑齐。
	regional := slices.Equal(c.conflicts, []string{"barcode_mismatch"}) && c.countEqual && len(discs) == len(media)
	if regional && !e.ArtistPlaceholder && !matchesSearchArtist(albumArtist(e), credits(release.Artists)) {
		regional = false
	}
	strict := strictAlbum(e, release)
	numberMatch := exactNumberMatch(e, method, release)
	softISRC := false
	comparable, within, hard, soft := 0, 0, 0, 0
	for i, t := range local {
		position := trackPosition{t.Disc, t.Position}
		if dropped {
			disc, _ := slices.BinarySearch(discs, t.Disc)
			position.disc = media[disc].Position
		}
		var other sources.Track
		if subset {
			var found bool
			if !c.countEqual {
				// 标签子集的碟号指向原介质；整张音频核对才使用音频顺序。
				position.disc = t.Disc
			}
			other, found = at[position]
			if !found {
				c.conflict("position_conflict")
				continue
			}
		} else {
			other = at[remote[i]]
			if method == "model" && !flatten && !t.PositionInferred {
				positioned, ok := at[position]
				if !ok || positioned.RecordingID != other.RecordingID {
					c.conflict("position_conflict")
				}
			}
		}
		regional = regional && i < len(remote) && other.RecordingID != "" && remote[i] == position
		c.pairs = append(c.pairs, TrackPair{t.ID, other.RecordingID})
		title := other.Title
		if title == "" {
			title = other.RecordingTitle
		}
		if t.Authenticity["title"] == metadata.Real && looseKey(t.Title) != "" && looseKey(title) != "" {
			c.tagText.Comparable++
			if sameText(t.Title, title) {
				c.tagText.Matches++
			}
		}
		if (t.TitlePlaceholder || t.TitleInferred) && title != "" {
			if c.pairedTitles == nil {
				c.pairedTitles = map[string]string{}
			}
			c.pairedTitles[t.ID] = title
		}
		for _, code := range linkConflicts(e, "track", t.ID, t.ExternalID, other.RecordingID) {
			c.conflict(code)
		}
		knownLength, strictMatch := compareLength(t.DurationSeconds, other.LengthMS)
		if knownLength {
			comparable++
			if strictMatch {
				within++
			}
			hardMatch := withinHardLength(t.DurationSeconds, *other.LengthMS)
			if !hardMatch {
				hard++
			} else if !strictMatch {
				soft++
			}
			if method == "model" && (!strictMatch || !hardMatch) {
				c.differences = append(c.differences, DurationDifference{t.Disc, t.Position, int64(t.DurationSeconds)*1000 - *other.LengthMS})
			}
		}
		for _, id := range t.Identifiers["mb_recording"] {
			if id != other.RecordingID {
				c.conflict("recording_tag_mismatch")
			}
		}
		for _, id := range t.Identifiers["mb_track"] {
			if id != other.ID {
				c.conflict("track_tag_mismatch")
			}
		}
		ids := trackISRCs(t)
		if len(ids) > 0 {
			agree, mismatch := compareISRCs(ids, other.ISRCs)
			softMismatch := mismatch && corroboratedISRCMismatch(numberMatch, strictMatch, t, title)
			regional = regional && (agree && !mismatch || softMismatch)
			if agree {
				c.isrcAgree++
			}
			if softMismatch {
				softISRC = true
			} else if mismatch {
				c.conflict("isrc_mismatch")
			}
		}
	}
	if softISRC && !slices.Contains(c.conflicts, "isrc_mismatch") {
		c.accepted = append(c.accepted, "isrc_mismatch")
	}
	c.comparable, c.within = comparable, within
	if inferred && within != len(local) {
		c.conflict("inferred_positions")
	}
	if flatten {
		if c.countEqual && !inferred && within == len(local) && hard == 0 {
			c.conflict("flattened_discs")
		} else {
			c.conflict("media_count_mismatch")
			c.conflict("track_count")
		}
	}
	if hard == 1 && !strict && comparable == len(local) && soft == 0 {
		c.conflict("duration_outlier")
	} else if hard > 0 {
		c.conflict("duration_mismatch")
	}
	if soft > 0 {
		if strict {
			c.conflict("duration_mismatch")
		} else {
			c.conflict("duration_soft")
		}
	}
	if strict && comparable < len(local) || comparable*2 < len(local) {
		c.conflict("duration_missing")
	}
	c.durationsOK = comparable > 0 && comparable*2 >= len(local) && !slices.Contains(c.conflicts, "duration_mismatch") && (!strict || within == len(local))
	c.regional = regional && c.durationsOK && c.isrcAgree > 0 && c.tagText.Matches == len(local) && slices.Equal(c.conflicts, []string{"barcode_mismatch"})
}

func (s MatchSnapshot) sampledRecordingTracks(e catalog.CurationEvidence, method string) []catalog.CurationTrack {
	if len(s.RecordingIDs) == 0 || s.Method != "" && s.Method != method {
		return nil
	}
	switch method {
	case "acoustid":
		return sampleFour(e.SortedTracks())
	case "isrc":
		return sampleISRCTracks(e)
	}
	return nil
}

func (c *comparison) compareRecordingLookups(snapshot MatchSnapshot, method string, sampledTracks []catalog.CurationTrack) (acoustidAgree int) {
	if len(snapshot.RecordingIDs) == 0 {
		return 0
	}
	if len(sampledTracks) > 0 {
		c.sampledRecordingMethod = method
	}
	for _, pair := range c.pairs {
		ids := snapshot.RecordingIDs[pair.TrackID]
		if ids == nil {
			continue
		}
		if len(ids) > 0 {
			c.recordingLookupCount++
		}
		if pair.RecordingID != "" && ids[pair.RecordingID] {
			if snapshot.Method == "acoustid" || method == "acoustid" {
				acoustidAgree++
			}
			if slices.ContainsFunc(sampledTracks, func(t catalog.CurationTrack) bool { return t.ID == pair.TrackID }) {
				c.sampledRecordingAgree++
			}
		} else if snapshot.Method == "isrc" || method == "isrc" {
			c.conflict("isrc_mismatch")
		} else {
			c.conflict("acoustid_mismatch")
		}
	}
	return acoustidAgree
}

func compareISRCs(local, remote []string) (agree, mismatch bool) {
	remoteIDs := map[string]bool{}
	for _, raw := range remote {
		if key := isrcKey(raw); key != "" {
			remoteIDs[key] = true
		}
	}
	if len(remoteIDs) == 0 {
		return false, false
	}
	for _, id := range local {
		if remoteIDs[id] {
			agree = true
		} else {
			mismatch = true
		}
	}
	return agree, mismatch
}

// DecideAlbum 核对已读出的完整发行集合。
func DecideAlbum(e catalog.CurationEvidence, method string, releases []sources.Release) MatchResult {
	return checkAlbumCandidates(e, method, releases, MatchSnapshot{})
}

func checkAlbumCandidates(e catalog.CurationEvidence, method string, releases []sources.Release, snapshot MatchSnapshot) MatchResult {
	result := decideAlbum(e, method, releases, snapshot)
	if result.Status == "uncertain" {
		return partialAlbumMatch(e, result)
	}
	return result
}

func decideAlbum(e catalog.CurationEvidence, method string, releases []sources.Release, snapshot MatchSnapshot) MatchResult {
	return compareAlbumEditions(e, method, releases, snapshot, false)
}

func compareAlbumEditions(e catalog.CurationEvidence, method string, releases []sources.Release, snapshot MatchSnapshot, artistCreditVerified bool) MatchResult {
	result := newMatch("album", method)
	result.Candidates = releaseCandidates(method, releases)
	result.Snapshot = snapshot
	result.Snapshot.Version = 1
	modelRecordingProof := method == "model" && snapshot.hasRecordingLookups()
	if !modelRecordingProof {
		result.Snapshot.Method = method
	}
	if method == "tag_id" && len(tags(e.Tracks, "mb_release")) > 1 {
		return uncertain(result, "mixed_release_tags")
	}
	if len(releases) == 0 {
		return result
	}
	if method != "search" && len(releases) > 100 {
		markBlocked(e, result.Mode, result.Candidates)
		return uncertain(result, "list_truncated")
	}
	result.Snapshot.CandidateSetComplete = true
	sampledTracks := snapshot.sampledRecordingTracks(e, method)
	var passed []verifiedEdition
	freq := map[string]int{}
	blocked := 0
	for i := range result.Candidates {
		candidate := &result.Candidates[i]
		r := candidate.Release
		var c comparison
		if modelRecordingProof {
			c = modelAlbumComparison(e, *r, snapshot)
		} else {
			c.compareRelease(e, method, *r)
			c.compareTracks(e, method, *r)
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
		c.classify(e, *r, method)
		if c.passes(method) {
			passed = append(passed, verifiedEdition{r, c})
		}
		candidate.Verification = verifyAlbum(e, *r, c)
		candidate.Verification.Method = method
		candidate.Verification.Direct = c.passes(method)
		candidate.Conflicts = c.conflicts
		if blockedCodes(c.conflicts) {
			blocked++
		}
		for _, code := range c.conflicts {
			freq[code]++
		}
	}
	switch len(passed) {
	case 0:
		result = uncertain(result, commonConflicts(freq)...)
		if blocked == len(releases) {
			result.Status = "no_usable_candidates"
			result.Route = ""
		}
	default:
		if len(passed) > 1 {
			rows := make([]sources.Release, 0, len(passed))
			for _, v := range passed {
				rows = append(rows, *v.release)
			}
			if sharedGroup(rows) == "" {
				return uncertain(result, "different_release_groups")
			}
			if v, ok := preferredEdition(e, passed); ok {
				passed = []verifiedEdition{v}
				for i := range result.Candidates {
					if result.Candidates[i].ExternalID == v.release.ID {
						result.Candidates[i].Verification.AcceptedDifferences = v.comparison.accepted
						break
					}
				}
			}
		}
		if len(passed) > 1 {
			return matchedEditions(result, passed)
		}
		v := passed[0]
		result.AcceptedDifferences = v.comparison.accepted
		if v.comparison.groupOnly() {
			if v.release.Group.ID == "" {
				result.AcceptedDifferences = nil
				return uncertain(result, v.comparison.accepted...)
			}
			return groupMatch(result, []sources.Release{*v.release}, "structure")
		}
		result.Status, result.Level, result.Rule = "matched", "release", "identifier"
		if method == "search" || method == "model" {
			result.Rule = "structure"
		}
		result.Release, result.Pairs = v.release, v.comparison.pairs
	}

	return result
}

type verifiedEdition struct {
	release    *sources.Release
	comparison comparison
}

// 同组候选优先按真实编号选版。多个编号命中时，只在能认到版本的精确候选里比较线索。
func preferredEdition(e catalog.CurationEvidence, passed []verifiedEdition) (verifiedEdition, bool) {
	var exact []verifiedEdition
	hasExact := false
	for _, v := range passed {
		if v.comparison.exactEdition {
			hasExact = true
			if !v.comparison.groupOnly() {
				exact = append(exact, v)
			}
		}
	}
	if hasExact {
		switch len(exact) {
		case 0:
			return verifiedEdition{}, false
		case 1:
			return exact[0], true
		}
		var numbered []verifiedEdition
		for _, v := range exact {
			if v.comparison.catalogExact {
				numbered = append(numbered, v)
			}
		}
		if len(numbered) == 1 {
			return numbered[0], true
		}
		passed = exact
	}
	rows := make([]sources.Release, 0, len(passed))
	for _, v := range passed {
		rows = append(rows, *v.release)
	}
	indices := versionCandidates(e, rows)
	if len(indices) != 1 {
		return verifiedEdition{}, false
	}
	v := passed[indices[0]]
	// 无精确编号时，修正介质可解除唯一命中版的扫描介质差异。
	if !hasExact && e.ModelVersionClues.Medium != "" && slices.Contains(v.comparison.accepted, "media_format_mismatch") && releaseHasMedia(e, *v.release) {
		v.comparison.accepted = slices.DeleteFunc(slices.Clone(v.comparison.accepted), func(code string) bool { return code == "media_format_mismatch" })
	}
	return v, !v.comparison.groupOnly()
}

func matchedEditions(result MatchResult, passed []verifiedEdition) MatchResult {
	rows := make([]sources.Release, 0, len(passed))
	representative := passed[0]
	for _, v := range passed {
		for _, code := range v.comparison.accepted {
			if !slices.Contains(result.AcceptedDifferences, code) {
				result.AcceptedDifferences = append(result.AcceptedDifferences, code)
			}
		}
		rows = append(rows, *v.release)
		if earlierEdition(*v.release, *representative.release) {
			representative = v
		}
	}
	if sharedGroup(rows) == "" {
		return uncertain(result, "different_release_groups")
	}
	result = groupMatch(result, rows, "structure")
	result.Release, result.Pairs = nil, nil
	if slices.ContainsFunc(result.AcceptedDifferences, editionDifference) {
		return result
	}
	result.TrackTitles = representative.comparison.pairedTitles
	result.RepresentativeID = representative.release.ID
	return result
}

func inferredBarcode(e catalog.CurationEvidence, barcode string) bool {
	key := barcodeKey(barcode)
	if key == "" {
		return false
	}
	inferred := false
	for i, raw := range e.Barcodes {
		if barcodeKey(raw) != key {
			continue
		}
		if i >= len(e.BarcodeAuthenticity) || e.BarcodeAuthenticity[i] == metadata.Real {
			return false
		}
		inferred = inferred || e.BarcodeAuthenticity[i] == metadata.Inferred
	}
	return inferred
}

func commonConflicts(frequencies map[string]int) []string {
	top := 0
	for _, n := range frequencies {
		top = max(top, n)
	}
	var codes []string
	for _, code := range slices.Sorted(maps.Keys(frequencies)) {
		if frequencies[code] == top {
			codes = append(codes, code)
		}
	}
	return codes
}

func blockingCode(code string) bool { return code == "existing_link" || code == "suppressed" }

func blockedCodes(codes []string) bool { return slices.ContainsFunc(codes, blockingCode) }

func releaseBlocks(e catalog.CurationEvidence, id, group string) []string {
	codes := linkConflicts(e, "release", e.ID, e.ExternalID, id)
	if group != "" {
		for _, c := range linkConflicts(e, "release_group_match", e.ID, e.ReleaseGroupMatchID, group) {
			if !slices.Contains(codes, c) {
				codes = append(codes, c)
			}
		}
		if e.ExternalGroupID != "" && group != e.ExternalGroupID && !slices.Contains(codes, "existing_link") {
			codes = append(codes, "existing_link")
		}
	}
	return codes
}

func sharedGroup(rows []sources.Release) string {
	if len(rows) == 0 {
		return ""
	}
	id := rows[0].Group.ID
	for _, r := range rows[1:] {
		if r.Group.ID != id {
			return ""
		}
	}
	return id
}

func sameCredits(a, b []sources.Credit) bool {
	return len(a) > 0 && slices.EqualFunc(a, b, func(x, y sources.Credit) bool { return x.ArtistID != "" && x.ArtistID == y.ArtistID })
}

func groupMatch(result MatchResult, rows []sources.Release, rule string) MatchResult {
	result.Status, result.Level, result.Rule, result.GroupID = "matched", "release_group", rule, rows[0].Group.ID
	result.MultipleEditions = len(rows) > 1
	result.GroupTitle = rows[0].Group.Title
	result.GroupPrimaryType, result.GroupSecondaryTypes = rows[0].Group.PrimaryType, rows[0].Group.SecondaryTypes
	for _, r := range rows {
		if r.Group.FirstReleaseDate != "" {
			result.GroupFirstReleaseDate = r.Group.FirstReleaseDate
			break
		}
	}
	result.Credits = rows[0].Artists
	for _, r := range rows {
		if !sameCredits(result.Credits, r.Artists) || credits(result.Credits) != credits(r.Artists) {
			result.Credits = nil
			break
		}
	}
	return result
}

func earlierEdition(a, b sources.Release) bool {
	if a.Date == b.Date {
		return a.ID < b.ID
	}
	return a.Date != "" && (b.Date == "" || a.Date < b.Date)
}

const variousArtistsID = "89ad4ac3-39f7-470e-963a-56509c546377"

func creditID(cs []sources.Credit, id string) bool {
	return id != "" && len(cs) == 1 && cs[0].ArtistID == id
}

func sameAlbumNames(e catalog.CurationEvidence, r sources.Release) bool {
	return !e.TitlePlaceholder && !e.ArtistPlaceholder && equivalentName(e.Title, r.Title) && equivalentName(albumArtist(e), credits(r.Artists))
}
