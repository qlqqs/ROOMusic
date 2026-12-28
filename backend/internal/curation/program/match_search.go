package program

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// matchRequestLimit 是一次文字查询转查发行组后最多发出的请求数。
const matchRequestLimit = 15

var errRequestLimit = errors.New("查询次数已用完")
var errIncompleteResult = errors.New("查询结果未列全")

type SearchNames struct{ Title, Artist, ArtistID string }
type MatchOptions struct {
	Artists sources.ArtistFinder
	retry   *matchRetry
}
type SearchPage struct {
	Query any `json:"query,omitempty"`
	curation.PageInfo
	Parts         []curation.PageInfo `json:"parts,omitempty"`
	Kind          string              `json:"kind"`
	ReleaseCounts map[string]int      `json:"release_counts,omitempty"`
	IDs           []string            `json:"ids,omitempty"`
	Canonical     bool                `json:"canonical,omitempty"`
	Relaxed       bool                `json:"relaxed,omitempty"`
}
type MatchSnapshot struct {
	GroupRequestsUsed    int                        `json:"group_requests_used,omitempty"`
	CountRelaxed         bool                       `json:"count_relaxed,omitempty"`
	NameOnlyArtist       bool                       `json:"name_only_artist,omitempty"`
	FormatRelaxed        bool                       `json:"format_relaxed,omitempty"`
	TagArtist            string                     `json:"tag_artist,omitempty"`
	TagReleaseID         string                     `json:"tag_release_id,omitempty"`
	Unverified           bool                       `json:"unverified,omitempty"`
	CandidateSetComplete bool                       `json:"candidate_set_complete,omitempty"`
	Blocked              []Candidate                `json:"blocked,omitempty"`
	Version              int                        `json:"version"`
	Method               string                     `json:"method"`
	Pages                []SearchPage               `json:"pages,omitempty"`
	ArtistID             string                     `json:"artist_id,omitempty"`
	Artists              map[string]sources.Artist  `json:"artists,omitempty"`
	RecordingIDs         map[string]map[string]bool `json:"recording_ids,omitempty"`
}

func (s MatchSnapshot) hasReleaseGroupSearch() bool {
	return slices.ContainsFunc(s.Pages, func(p SearchPage) bool { return p.Kind == "release_group" })
}

// 断点只记录进入步骤时已有的证据，步骤内的读取重新走来源响应缓存。
type matchRetry struct {
	Files  string       `json:"files"`
	Step   string       `json:"step"`
	Kind   string       `json:"kind"`
	Source string       `json:"source"`
	Reason string       `json:"reason"`
	Pages  []SearchPage `json:"pages,omitempty"`
	// 含义与 itemRetry 相同。
	FailedAt *time.Time `json:"failed_at,omitempty"`
	Since    *time.Time `json:"since,omitempty"`

	RequestsUsed   int          `json:"requests_used,omitempty"`
	Fingerprint    string       `json:"fingerprint,omitempty"`
	EditionUpgrade bool         `json:"edition_upgrade,omitempty"`
	Truncated      *MatchResult `json:"truncated,omitempty"`
	// 非空时断点属于组级对应的第二次识别，这里是带着现有对应做的第一次的结论。
	Linked *linkedConclusion `json:"linked,omitempty"`
	resume string
}

type linkedConclusion struct {
	Match     MatchResult  `json:"match"`
	Truncated *MatchResult `json:"truncated,omitempty"`
}

func (r *matchRetry) enter(step string) bool {
	if r == nil {
		return true
	}
	if r.resume != "" && r.resume != step {
		return false
	}
	r.resume = ""
	r.Step = step
	return true
}

func matchWithOptions(ctx context.Context, e catalog.CurationEvidence, f sources.ReleaseFinder, rf sources.RecordingFinder, fp *FingerprintStep, opts MatchOptions) (MatchResult, error) {
	if err := ctx.Err(); err != nil {
		return MatchResult{}, err
	}
	e.Compilation = curation.CompilationEvidence(e)
	mode := "album"
	if e.CandidateKind == "loose_unknown" {
		mode = "single"
		if len(e.Tracks) != 1 {
			return uncertain(newMatch(mode, ""), "track_count"), nil
		}
	}
	searchInput := curation.LocalSearchEvidence(e)
	names := localNames(searchInput, mode)
	hasID := searchIdentifier(searchInput, mode)
	completeNames := names.Title != "" && (names.Artist != "" || e.Compilation && mode == "album")
	emptyNames := names.Title == "" && names.Artist == ""
	var truncated *MatchResult
	var prior []SearchPage
	if opts.retry != nil {
		prior = opts.retry.Pages
		truncated = opts.retry.Truncated
	}
	enter := func(step string) bool {
		if !opts.retry.enter(step) {
			return false
		}
		if opts.retry != nil {
			opts.retry.Pages = slices.Clone(prior)
		}
		return true
	}
	if hasID {
		if mode == "single" {
			m, err := singleIdentifiers(ctx, e, rf, enter)
			if err == nil && m.Method == "isrc" && completeNames && canFallbackToName(m, "list_truncated") {
				truncated = &m
			} else if m.Status != "" || err != nil {
				return m, err
			}
			prior = append(prior, m.Snapshot.Pages...)
		} else {
			if enter("tag_id") {
				ids := tags(e.Tracks, "mb_release")
				if len(ids) > 1 {
					return DecideAlbum(e, "tag_id", nil), nil
				}
				if len(ids) == 1 {
					r, err := queryResult(f.ReleaseByID(ctx, ids[0]))
					if err != nil {
						return MatchResult{}, err
					}
					prior = append(prior, SearchPage{Kind: "tag_id", Query: ids[0], IDs: nonemptyID(r.ID)})
					if r.ID != "" {
						ev, artists, err := checkArtistNames(ctx, e, []sources.Release{r}, opts.Artists)
						if err != nil {
							return MatchResult{}, err
						}
						m := DecideAlbum(ev, "tag_id", []sources.Release{r})
						if slices.Contains(m.Candidates[0].Conflicts, "tag_text_mismatch") {
							if artists == nil {
								artists = map[string]sources.Artist{}
							}
							agree, err := tagArtistNamesAgree(ctx, r, albumArtist(e), "", opts.Artists, artists)
							if err != nil {
								return MatchResult{}, err
							}
							if agree {
								m = decideAlbum(ev, "tag_id", []sources.Release{r}, MatchSnapshot{TagArtist: albumArtist(e), TagReleaseID: r.ID})
							}
						}
						m.ArtistEvidence, m.Snapshot.Artists, m.Snapshot.ArtistID = artists, artists, ev.ArtistMBID
						return m, nil
					}
				}
			}
			if enter("disc_id") {
				discs, err := discCandidates(ctx, f, e)
				if err != nil {
					return MatchResult{}, err
				}
				if discs.hit {
					discs.pages = prior
					return checkCandidates(ctx, f, e, "disc_id", discs, opts)
				}
			}
			if pf, ok := f.(curation.ReleasePageFinder); ok {
				for _, q := range []curation.ReleaseSearch{
					{Barcodes: e.SearchBarcodes()},
					{CatalogNumber: e.Authenticity["catalog_number"].SearchValue(e.CatalogNumber), Label: e.Authenticity["label"].SearchValue(e.Label)},
				} {
					if len(q.Barcodes) == 0 && q.CatalogNumber == "" {
						continue
					}
					method := "catalog_number"
					if len(q.Barcodes) > 0 {
						method = "barcode"
					}
					if !enter(method) {
						continue
					}
					page, err := queryResult(pf.SearchReleasePage(ctx, q))
					if err != nil {
						return MatchResult{}, err
					}
					ev := albumPageResult(page, false).Snapshot.Pages[0]
					ev.Kind = method
					ev.Query = q
					prior = append(prior, ev)
					if len(page.Items) == 0 {
						continue
					}
					list := releaseList{items: uniqueReleases(page.Items), pages: prior, counts: page.Counts}
					if !page.Complete {
						list.codes = []string{"list_truncated"}
					}
					return checkCandidates(ctx, f, e, method, list, opts)
				}
			} else if m, err := legacyAlbumIDs(ctx, e, f, enter); err != nil || m.Status != "" {
				return m, err
			}
			if enter("isrc") {
				isrcs, err := isrcCandidates(ctx, rf, e)
				if err != nil {
					return MatchResult{}, err
				}
				prior = append(prior, isrcs.pages...)
				if isrcs.hit {
					isrcs.pages = prior
					m, err := checkCandidates(ctx, f, e, "isrc", isrcs, opts)
					if err != nil || !completeNames || !canSearchAfterAlbumISRC(m, names.Title, len(e.Tracks)) {
						return m, err
					}
					truncated = &m
				}
			}
		}
	}
	fingerprint := "unavailable"
	if truncated != nil {
		fingerprint = truncated.Fingerprint
	}
	if opts.retry != nil && opts.retry.resume == "name" && opts.retry.Fingerprint != "" {
		fingerprint = opts.retry.Fingerprint
	}
	var queriedPrint bool
	if truncated == nil && enter("acoustid") && fp != nil && (hasID || completeNames || emptyNames) {
		m, state, err := fp.match(ctx, mode, e, f, rf)
		fingerprint = state
		queriedPrint = state == "used" && !m.noFingerprintQuery
		if m.Status != "" || err != nil {
			m.Snapshot.Pages = append(prior, m.Snapshot.Pages...)
			m.Fingerprint = state
			if err != nil || !completeNames || !canFallbackToName(m, "list_truncated") {
				return m, err
			}
			truncated = &m
			prior = m.Snapshot.Pages
		}
	}
	if !completeNames {
		m := newMatch(mode, "")
		m.Fingerprint = fingerprint
		m.Snapshot.Pages = prior
		if !hasID && (!emptyNames || !queriedPrint) {
			m.Conflicts = []string{"insufficient_evidence"}
		}
		return m, nil
	}
	if !e.Compilation {
		names.ArtistID = ""
	}
	enter("name")
	if opts.retry != nil {
		opts.retry.Fingerprint = fingerprint
		opts.retry.Truncated = truncated
	}
	cursor := opts.retry
	if cursor == nil {
		cursor = &matchRetry{}
	}
	m, err := textSearch(ctx, searchInput, mode, names, f, rf, opts.Artists, cursor)
	if err == nil && truncated != nil {
		empty := m.Status == "no_match" && len(m.Candidates) == 0
		spread := canFallbackToName(*truncated, "isrc_spread")
		countMismatch := truncated.Method == "isrc" && slices.Contains(truncated.Conflicts, "track_count")
		switch {
		case empty && (spread || countMismatch) && differentAlbumTitles(truncated.Candidates, names.Title):
			// 发行层未匹配，仍保留这批文件查到的逐曲录音及两次查找的依据。
			pages := m.Snapshot.Pages
			m = newMatch("album", "isrc")
			m.Snapshot = truncated.Snapshot
			m.Snapshot.Pages = pages
		case countMismatch:
			return *truncated, nil
		case spread:
			if m.Status != "matched" && m.Status != "uncertain" {
				return *truncated, nil
			}
			if m.Status == "matched" && m.Level == "release" {
				if m.Release.Group.ID == "" {
					return *truncated, nil
				}
				// ISRC 没有共同版本，名字命中只支持认组，沿用组级版本存疑标记。
				m = groupMatch(m, []sources.Release{*m.Release}, m.Rule)
				m.Release, m.Pairs = nil, nil
				m.MultipleEditions = true
			}
		case empty:
			return *truncated, nil
		}
	}
	if m.Snapshot.hasReleaseGroupSearch() {
		m.Snapshot.GroupRequestsUsed = cursor.RequestsUsed
	}
	m.Snapshot.Pages = append(prior, m.Snapshot.Pages...)
	m.Fingerprint = fingerprint
	return m, err
}

func differentAlbumTitles(candidates []Candidate, title string) bool {
	return len(candidates) > 0 && !slices.ContainsFunc(candidates, func(c Candidate) bool {
		return c.Title == "" || equivalentName(title, c.Title)
	})
}

func canSearchAfterAlbumISRC(m MatchResult, title string, count int) bool {
	if canFallbackToName(m, "list_truncated", "isrc_spread") {
		return true
	}
	return m.Status == "uncertain" && slices.Contains(m.Conflicts, "track_count") && differentAlbumTitles(m.Candidates, title) &&
		!slices.ContainsFunc(m.Candidates, func(c Candidate) bool { return c.TrackCount == 0 || c.TrackCount == count })
}

func canFallbackToName(m MatchResult, codes ...string) bool {
	return m.Status == "uncertain" && len(m.Conflicts) == 1 && slices.Contains(codes, m.Conflicts[0])
}

func releaseAdmission(e catalog.CurationEvidence, fingerprints bool) (allowed, hasID bool) {
	e.Compilation = curation.CompilationEvidence(e)
	e = curation.LocalSearchEvidence(e)
	mode := "album"
	if e.CandidateKind == "loose_unknown" {
		if len(e.Tracks) != 1 {
			return false, false
		}
		mode = "single"
	}
	n := localNames(e, mode)
	hasID = searchIdentifier(e, mode)
	return e.CanMatch(n.Title, n.Artist, hasID, fingerprints), hasID
}

func localNames(e catalog.CurationEvidence, mode string) SearchNames {
	n := SearchNames{ArtistID: e.ArtistMBID}
	if mode == "single" {
		t := e.Tracks[0]
		if !t.TitlePlaceholder {
			n.Title = t.Title
		}
		if !t.ArtistPlaceholder {
			n.Artist = matchingTrackCredit(t).artist
		}
	} else {
		if !e.TitlePlaceholder {
			n.Title = e.Title
		}
		if !e.ArtistPlaceholder {
			n.Artist = albumArtist(e)
		}
		if e.Compilation {
			n.ArtistID = variousArtistsID
		}
	}
	return n
}
func searchIdentifier(e catalog.CurationEvidence, mode string) bool {
	if len(sampleISRCTracks(e)) > 0 {
		return true
	}
	if mode == "single" {
		return len(tags(e.Tracks, "mb_recording")) > 0
	}
	return len(tags(e.Tracks, "mb_release")) > 0 || len(e.DiscTOCs()) > 0 ||
		len(e.SearchBarcodes()) > 0 || e.Authenticity["catalog_number"].SearchValue(e.CatalogNumber) != ""
}

func identifierHits(q curation.ReleaseSearch, rows []sources.Release) ([]sources.Release, string) {
	number := catalogNumberKey(q.CatalogNumber)
	var barcode, catalog []sources.Release
	for _, r := range rows {
		if k := barcodeKey(r.Barcode); k != "" && slices.ContainsFunc(q.Barcodes, func(s string) bool { return k == barcodeKey(s) }) {
			barcode = append(barcode, r)
		}
		if number != "" && slices.ContainsFunc(r.Labels, func(l sources.Label) bool {
			return catalogNumberKey(l.CatalogNumber) == number && (q.Label == "" || sameLabel(q.Label, l.Name))
		}) {
			catalog = append(catalog, r)
		}
	}
	if len(barcode) > 0 {
		return barcode, "barcode"
	}
	return catalog, "catalog_number"
}
func albumPageResult(page curation.ReleasePage, relaxed bool) MatchResult {
	m := newMatch("album", "search")
	m.Candidates = releaseCandidates("search", uniqueReleases(page.Items))
	p := SearchPage{PageInfo: page.PageInfo, Kind: "release", Relaxed: relaxed}
	for _, r := range page.Items {
		p.IDs = append(p.IDs, r.ID)
	}
	for i := range m.Candidates {
		c := &m.Candidates[i]
		if n, ok := page.Counts[c.ExternalID]; ok {
			c.Counts = &n
			if n.Total != nil {
				c.TrackCount = *n.Total
			}
		}
	}
	m.Snapshot = MatchSnapshot{Version: 1, Method: "search", Pages: []SearchPage{p}}
	return m
}
func recordingPageResult(page curation.RecordingPage, relaxed bool) MatchResult {
	m := newMatch("single", "search")
	m.Candidates = recordingCandidates("search", page.Items)
	p := recordingSearchEvidence(page, "recording", relaxed)
	m.Snapshot = MatchSnapshot{Version: 1, Method: "search", Pages: []SearchPage{p}}
	return m
}

func recordingSearchEvidence(page curation.RecordingPage, kind string, relaxed bool) SearchPage {
	p := SearchPage{PageInfo: page.PageInfo, Kind: kind, Relaxed: relaxed, ReleaseCounts: page.ReleaseCounts}
	for _, r := range page.Items {
		p.IDs = append(p.IDs, r.ID)
	}
	return p
}

// 首查超页时先用本地曲数、年份收窄。收窄后的页单独证明覆盖范围。
func queryAlbumPages(ctx context.Context, f curation.ReleasePageFinder, q curation.ReleaseSearch, e catalog.CurationEvidence, relaxed bool) (MatchResult, error) {
	page, err := queryResult(f.SearchReleasePage(ctx, q))
	if err != nil {
		return MatchResult{}, err
	}
	var broad []SearchPage
	if page.Count != nil && page.Limit > 0 && *page.Count > page.Limit && (q.TrackCount != len(e.Tracks) || e.Year > 0) {
		wide, wideQuery := page, q
		original := albumPageResult(page, relaxed).Snapshot.Pages[0]
		original.Kind, original.Query = "release_broad", q
		broad = append(broad, original)
		q.TrackCount, q.Year = len(e.Tracks), e.Year
		page, err = queryResult(f.SearchReleasePage(ctx, q))
		if err != nil {
			return MatchResult{}, err
		}
		if len(page.Items) == 0 {
			// 本地年份可能没有对应版本。收窄后没有结果时，收窄前的那一页留作最后一页，发行组兜底照常判断。
			narrowed := albumPageResult(page, relaxed).Snapshot.Pages[0]
			narrowed.Kind, narrowed.Query = "release_narrowed", q
			m := albumPageResult(wide, relaxed)
			m.Snapshot.Pages[0].Query = wideQuery
			m.Snapshot.Pages = append([]SearchPage{narrowed}, m.Snapshot.Pages...)
			return m, nil
		}
	}
	combined := page
	var parts []curation.PageInfo
	if !page.Complete && page.Offset != nil && *page.Offset == 0 && page.Count != nil && page.Limit > 0 && *page.Count > page.Limit {
		parts = append(parts, page.PageInfo)
		combined.Items = slices.Clone(page.Items)
		combined.Counts = make(map[string]curation.ReleaseCounts)
		maps.Copy(combined.Counts, page.Counts)
		for len(parts) < 3 && len(combined.Items) < *combined.Count && page.Returned == len(page.Items) && page.Returned == combined.Limit {
			q.Offset = len(combined.Items)
			page, err = queryResult(f.SearchReleasePage(ctx, q))
			if err != nil {
				return MatchResult{}, err
			}
			parts = append(parts, page.PageInfo)
			if page.Offset == nil || *page.Offset != q.Offset || page.Count == nil || *page.Count != *combined.Count || page.Returned != len(page.Items) || page.Returned > combined.Limit {
				break
			}
			combined.Items = append(combined.Items, page.Items...)
			maps.Copy(combined.Counts, page.Counts)
			combined.Returned = len(combined.Items)
			combined.Complete = combined.Returned == *combined.Count && len(uniqueReleases(combined.Items)) == combined.Returned
		}
	}
	m := albumPageResult(combined, relaxed)
	q.Offset = 0
	m.Snapshot.Pages[0].Query, m.Snapshot.Pages[0].Parts = q, parts
	m.Snapshot.Pages = append(broad, m.Snapshot.Pages...)
	return m, nil
}

func queryText(ctx context.Context, mode string, e catalog.CurationEvidence, n SearchNames, count int, relaxed bool, f sources.ReleaseFinder, rf sources.RecordingFinder) (MatchResult, error) {
	if mode == "album" {
		q := curation.ReleaseSearch{Title: n.Title, Artist: n.Artist, ArtistID: n.ArtistID, TrackCount: count}
		if q.Title == "" && q.ArtistID == "" {
			return newMatch(mode, ""), nil
		}
		if pf, ok := f.(curation.ReleasePageFinder); ok {
			return queryAlbumPages(ctx, pf, q, e, relaxed)
		}
		rows, err := queryResult(f.SearchReleases(ctx, sources.ReleaseQuery{Title: q.Title, Artist: q.Artist, TrackCount: q.TrackCount}))
		return albumPageResult(curation.ReleasePage{Items: rows}, relaxed), err
	}
	if n.ArtistID == "" && (n.Title == "" || n.Artist == "") {
		return newMatch(mode, ""), nil
	}
	q := curation.RecordingSearch{Title: n.Title, Artist: n.Artist, ArtistID: n.ArtistID}
	if e.Tracks[0].DurationSeconds > 0 {
		ms := int64(e.Tracks[0].DurationSeconds) * 1000
		q.LengthMS = &ms
	}
	if pf, ok := rf.(curation.RecordingPageFinder); ok {
		p, err := queryResult(pf.SearchRecordingPage(ctx, q))
		m := recordingPageResult(p, relaxed)
		m.Snapshot.Pages[0].Query = q
		return m, err
	}
	rows, err := queryResult(rf.SearchRecordings(ctx, sources.RecordingQuery{Title: q.Title, Artist: q.Artist, LengthMS: q.LengthMS}))
	return recordingPageResult(curation.RecordingPage{Items: rows}, relaxed), err
}

const editionLabel = `(?:special\s+edition|anniversary\s+edition|アニメver\.?|instrumental\s+edition|clean\s+version|豪华版|豪華版|deluxe(?:\s+edition)?|single|ep|(?:[0-9]{4}\s+)?remaster(?:ed)?(?:\s+edition)?)`

var editionSuffix = regexp.MustCompile(`(?i)(?:\s*[（(\[]\s*` + editionLabel + `\s*[)）\]]|\s+(?:[-–—]\s*)?` + editionLabel + `)\s*$`)

const audioFormat = `(?i:flac|mp3|alac|wav|ape|web(?:-dl)?|cd[- ]rip|[0-9]+\s*k(?:bps)?|[0-9]+\s*bit(?:[ -]+[0-9]+(?:\.[0-9]+)?\s*khz)?|[0-9]+(?:\.[0-9]+)?\s*khz)`

var bracketFormat = regexp.MustCompile(`\[\s*` + audioFormat + `(?:[ /,_-]+` + audioFormat + `)*\s*\]`)
var plainFormat = regexp.MustCompile(`(?:^|\s+)(?:-\s+)?` + audioFormat + `(?:$|\s+)`)

// 零候选放宽只清理独立格式标记，保留标题内部文字。
func cleanSearchFormat(value string) string {
	value = bracketFormat.ReplaceAllString(value, " ")
	for plainFormat.MatchString(value) {
		value = plainFormat.ReplaceAllString(value, " ")
	}
	return metadata.NormalizeValue(strings.TrimSuffix(strings.TrimSpace(value), " -"))
}

var scanTermSuffix = regexp.MustCompile(`(?:\(([^()]*)\)|（([^（）]*)）|\[([^\[\]]*)\]|［([^［］]*)］)\s*$`)

func relaxedTitle(title string, scanTerms ...string) string {
	title = cleanSearchFormat(title)
	for {
		shorter := strings.TrimSpace(editionSuffix.ReplaceAllString(title, ""))
		if shorter != title {
			title = shorter
			continue
		}
		indices := scanTermSuffix.FindStringSubmatchIndex(title)
		if indices == nil {
			return title
		}
		var term string
		for i := 2; i < len(indices); i += 2 {
			if indices[i] >= 0 {
				term = title[indices[i]:indices[i+1]]
				break
			}
		}
		key := textnorm.MergeKey(term)
		if utf8.RuneCountInString(key) <= 2 || strings.IndexFunc(key, unicode.IsLetter) < 0 || cleanSearchFormat(term) != metadata.NormalizeValue(term) ||
			!slices.ContainsFunc(scanTerms, func(s string) bool { return key == textnorm.MergeKey(s) }) {
			return title
		}
		title = strings.TrimSpace(title[:indices[0]])
	}
}

var artistAliasSuffix = regexp.MustCompile(`^([^()（）]+)(?:\(([^()（）]+)\)|（([^()（）]+)）)$`)

func searchArtistNames(name string) []string {
	names := []string{name}
	appendName := func(part string) {
		part = strings.TrimSpace(part)
		if part != "" && !slices.Contains(names, part) {
			names = append(names, part)
		}
	}
	if parts := artistAliasSuffix.FindStringSubmatch(strings.TrimSpace(name)); parts != nil {
		appendName(parts[1])
		appendName(parts[2] + parts[3])
	} else if parts := strings.Split(name, ","); len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
		appendName(strings.TrimSpace(parts[1]) + " " + strings.TrimSpace(parts[0]))
	}
	return names
}

func matchesSearchArtist(local, remote string) bool {
	return slices.ContainsFunc(searchArtistNames(local), func(name string) bool { return sameArtist(name, remote) })
}

func textSearchEvidence(e catalog.CurationEvidence, mode string, snapshot MatchSnapshot) catalog.CurationEvidence {
	if snapshot.NameOnlyArtist {
		e.ArtistMBID = ""
	}
	if !snapshot.FormatRelaxed {
		return e
	}
	if mode == "single" {
		e.Tracks = slices.Clone(e.Tracks)
		e.Tracks[0].Title = relaxedTitle(e.Tracks[0].Title, e.ScanVersionTerms...)
		e.Tracks[0].Artist = cleanSearchFormat(e.Tracks[0].Artist)
	}
	// 专辑查找可放宽 query，组和部分结构仍用原专辑名、艺人名核对。
	return e
}

func textSearch(ctx context.Context, e catalog.CurationEvidence, mode string, names SearchNames, f sources.ReleaseFinder, rf sources.RecordingFinder, af sources.ArtistFinder, cursor *matchRetry) (MatchResult, error) {
	count := len(e.Tracks)
	if mode == "single" {
		count = 0
	}
	var pages []SearchPage
	query := func(n SearchNames, num int, relaxed bool) (MatchResult, error) {
		m, err := queryText(ctx, mode, e, n, num, relaxed, f, rf)
		if err != nil {
			m.Snapshot.Pages = pages
			return m, err
		}
		groupFallback := false
		if mode == "album" && len(m.Snapshot.Pages) > 0 {
			page := m.Snapshot.Pages[len(m.Snapshot.Pages)-1]
			groupFallback = !page.Complete && (len(m.Candidates) > 0 || page.Count != nil && *page.Count > 0)
		}
		pages = append(pages, m.Snapshot.Pages...)
		m.Snapshot.Pages = slices.Clone(pages)
		m.Snapshot.ArtistID = e.ArtistMBID
		m.Snapshot.FormatRelaxed = relaxed
		if groups, ok := f.(curation.ReleaseGroupFinder); ok && groupFallback {
			groupCtx := sources.RequestPermit(func(context.Context) error {
				if cursor.RequestsUsed >= matchRequestLimit {
					return errRequestLimit
				}
				cursor.RequestsUsed++
				return nil
			}).WithContext(ctx)
			m.Snapshot.Pages[len(pages)-1].Kind = "release_truncated"
			m, err = searchAlbumGroups(groupCtx, e, n, m, groups, f)
			pages = m.Snapshot.Pages
			return m, err
		}
		if len(m.Candidates) == 0 {
			return m, nil
		}
		input := textSearchEvidence(e, mode, m.Snapshot)
		if mode == "single" {
			return decideSearchSingle(input, m), nil
		}
		return decideSearchAlbum(ctx, input, m, &searchDetails{finder: f, attempted: map[string]bool{}})
	}
	var m MatchResult
	var err error
	variants := searchArtistNames(names.Artist)
	if names.ArtistID != "" {
		variants = variants[:1]
	}
	for _, relaxed := range []bool{false, true} {
		for _, artist := range variants {
			n, num := names, count
			n.Artist = artist
			if relaxed {
				// 艺人名本身是格式词（APE、Web）时，去掉后为空，仍按原名查。
				n.Title, n.Artist, num = relaxedTitle(n.Title, e.ScanVersionTerms...), cmp.Or(cleanSearchFormat(artist), artist), 0
				if n.Title == "" || count == 0 && n.Title == names.Title && n.Artist == artist {
					continue
				}
			}
			m, err = query(n, num, relaxed)
			if err != nil || len(m.Candidates) > 0 || m.Status == "uncertain" {
				return m, err
			}
		}
	}
	_, albumPages := f.(curation.ReleasePageFinder)
	_, singlePages := rf.(curation.RecordingPageFinder)
	if af != nil && names.Artist != "" && (mode == "album" && albumPages || mode == "single" && singlePages) {
		for _, artist := range variants {
			artists, page, unknown, err := lookupArtist(ctx, af, artist)
			if err != nil {
				return m, err
			}
			pages = append(pages, page)
			m.Snapshot.Pages = pages
			m.Snapshot.Artists = artists
			if len(artists) == 1 && !unknown {
				for id := range artists {
					e.ArtistMBID = id
				}
				m, err = query(SearchNames{ArtistID: e.ArtistMBID}, count, false)
				m.ArtistEvidence, m.Snapshot.Artists = artists, artists
				if err != nil || len(m.Candidates) > 0 || m.Status == "uncertain" {
					return m, err
				}
			}
		}
	}
	alias := e.LocalAliases[e.ID]
	if mode == "single" {
		if e.Tracks[0].ArtistCorrected {
			alias = ""
		} else if a := e.LocalAliases[e.Tracks[0].ID]; a != "" {
			alias = a
		}
	}
	if alias != "" && names.ArtistID == "" && !slices.Contains(variants, alias) {
		m, err = query(SearchNames{Title: names.Title, Artist: alias}, count, false)
		if err != nil || len(m.Candidates) > 0 {
			return m, err
		}
	}
	return m, nil
}
func lookupArtist(ctx context.Context, f sources.ArtistFinder, name string) (map[string]sources.Artist, SearchPage, bool, error) {
	var rows []sources.Artist
	var err error
	p := SearchPage{Kind: "artist", Query: name}
	if pf, ok := f.(curation.ArtistPageFinder); ok {
		page, ferr := queryResult(pf.SearchArtistPage(ctx, name))
		rows, err, p.PageInfo = page.Items, ferr, page.PageInfo
	} else {
		rows, err = queryResult(f.SearchArtists(ctx, name))
	}
	hits := map[string]sources.Artist{}
	for _, a := range rows {
		p.IDs = append(p.IDs, a.ID)
		if artistNamed(a, name) {
			hits[a.ID] = a
		}
	}
	return hits, p, !p.Complete && (len(rows) > 0 || p.Count != nil && *p.Count > 0), err
}
func artistNamed(a sources.Artist, name string) bool {
	return sameArtist(a.Name, name) || slices.ContainsFunc(a.Aliases, func(alias sources.Alias) bool { return sameArtist(alias.Name, name) })
}
func checkArtistNames(ctx context.Context, e catalog.CurationEvidence, rows []sources.Release, f sources.ArtistFinder) (catalog.CurationEvidence, map[string]sources.Artist, error) {
	if f == nil || e.Compilation || e.ArtistMBID != "" || e.ArtistPlaceholder {
		return e, nil, nil
	}
	name := albumArtist(e)
	known := map[string]sources.Artist{}
	matches := map[string]bool{}
	for _, r := range rows {
		if len(r.Artists) != 1 {
			continue
		}
		credit := r.Artists[0]
		if credit.ArtistID == "" {
			continue
		}
		if sameArtist(name, credit.Name) {
			matches[credit.ArtistID] = true
			continue
		}
		a, ok := known[credit.ArtistID]
		if !ok {
			var err error
			a, err = queryResult(f.ArtistByID(ctx, credit.ArtistID))
			if err != nil {
				return e, nil, err
			}
			known[credit.ArtistID] = a
		}
		if artistNamed(a, name) {
			matches[credit.ArtistID] = true
		}
	}
	if len(matches) == 1 {
		for id := range matches {
			e.ArtistMBID = id
		}
	}
	return e, known, nil
}

func nonemptyID(id string) []string {
	if id == "" {
		return nil
	}
	return []string{id}
}
