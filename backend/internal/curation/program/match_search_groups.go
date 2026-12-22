package program

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 发行组查询沿用触发截断的名字和艺人编号。按艺人编号单独查时仍核对本地标题。
func searchAlbumGroups(ctx context.Context, e catalog.CurationEvidence, names SearchNames, m MatchResult, finder curation.ReleaseGroupFinder, releases sources.ReleaseFinder) (MatchResult, error) {
	q := curation.ReleaseGroupSearch{Title: names.Title, Artist: names.Artist, ArtistID: names.ArtistID}
	groups, page, err := matchingReleaseGroups(ctx, e, q, finder)
	m.Snapshot.Pages = append(m.Snapshot.Pages, page)
	if err != nil {
		return groupSearchFailure(m, err, true)
	}
	if !page.Complete || len(groups) > 3 {
		return uncertain(m, "list_truncated"), nil
	}

	var candidates []Candidate
	shapedGroups := 0
	for _, id := range groups {
		group, err := finder.ReleaseGroupDetails(ctx, id)
		page := SearchPage{Kind: "release_group_editions", Query: id}
		page.Complete = err == nil && group.Complete
		for _, edition := range group.Editions {
			page.IDs = append(page.IDs, edition.ID)
		}
		page.Returned = len(page.IDs)
		m.Snapshot.Pages = append(m.Snapshot.Pages, page)
		if err != nil {
			return groupSearchFailure(m, err, true)
		}
		rows, err := groupEditionsByShape(e, group, id)
		if err != nil {
			return groupSearchFailure(m, err, false)
		}
		if len(groups) > 1 && len(rows) > 0 {
			found, err := confirmGroupShape(ctx, e, rows, releases)
			if err != nil {
				return groupSearchFailure(m, err, false)
			}
			if !found {
				continue
			}
		}
		if len(rows) > 0 {
			shapedGroups++
			candidates = append(candidates, rows...)
		}
	}

	m.Candidates = candidates
	if len(candidates) == 0 {
		return m, nil
	}
	if shapedGroups > 1 {
		return uncertain(m, "ambiguous_editions"), nil
	}

	checked, err := checkGroupCandidates(ctx, e, candidates, names.ArtistID, m.Snapshot, releases)
	if err != nil {
		return groupSearchFailure(m, err, false)
	}
	checked.Method = "search"
	m.Snapshot.CandidateSetComplete = checked.Snapshot.CandidateSetComplete
	checked.Snapshot = m.Snapshot
	return checked, nil
}

func groupSearchFailure(m MatchResult, err error, listing bool) (MatchResult, error) {
	switch {
	case errors.Is(err, errRequestLimit):
		if listing {
			return uncertain(m, "list_truncated", "request_limit"), nil
		}
		return uncertain(m, "request_limit"), nil
	case errors.Is(err, sources.ErrNotFound), errors.Is(err, sources.ErrIncompleteList), errors.Is(err, errIncompleteResult):
		return uncertain(m, "list_truncated"), nil
	default:
		return m, err
	}
}

// 每页留下原始查询、编号和上游计数，只有连续读到稳定总数才交出筛选结果。
func matchingReleaseGroups(ctx context.Context, e catalog.CurationEvidence, q curation.ReleaseGroupSearch, finder curation.ReleaseGroupFinder) ([]string, SearchPage, error) {
	proof := SearchPage{Kind: "release_group", Query: q}
	var groups []string
	seen := map[string]bool{}
	title := relaxedTitle(e.Title, e.ScanVersionTerms...)
	for {
		page, err := finder.SearchReleaseGroupPage(ctx, q)
		if q.Offset == 0 {
			proof.PageInfo = page.PageInfo
			proof.Complete = false
		}
		proof.Parts = append(proof.Parts, page.PageInfo)
		for _, group := range page.Items {
			id := strings.ToLower(group.ID)
			proof.IDs = append(proof.IDs, id)
			artist := credits(group.Artists)
			same := matchesSearchArtist(q.Artist, artist) || relaxedName(q.Artist, artist)
			if q.ArtistID != "" {
				same = creditID(group.Artists, q.ArtistID)
			}
			if same && relaxedName(title, group.Title) {
				groups = append(groups, id)
			}
			seen[id] = true
		}
		proof.Returned = len(proof.IDs)
		if err != nil || seen[""] || len(seen) != proof.Returned {
			return nil, proof, err
		}
		if q.Offset == 0 && page.Complete {
			proof.Complete = true
			return groups, proof, nil
		}
		if proof.Count == nil || page.Count == nil || *page.Count != *proof.Count || page.Offset == nil || *page.Offset != q.Offset ||
			page.Limit <= 0 || page.Limit != proof.Limit || page.Returned != len(page.Items) || page.Returned <= 0 || page.Returned > page.Limit || proof.Returned > *proof.Count {
			return nil, proof, nil
		}
		if proof.Returned == *proof.Count {
			// 单页是否读全由来源判定，多页还须核对跨页编号。
			proof.Complete = q.Offset > 0
			return groups, proof, nil
		}
		if page.Returned < page.Limit {
			return nil, proof, nil
		}
		q.Offset = proof.Returned
	}
}

// 程序在同名组间比较时只保留完整形态相符的版本。
func groupEditionsByShape(e catalog.CurationEvidence, group curation.ReleaseGroupDetails, id string) ([]Candidate, error) {
	if !group.Complete {
		return nil, errIncompleteResult
	}
	if !strings.EqualFold(group.ID, id) {
		return nil, sources.ErrInvalidResponse
	}
	counts := localDiscCounts(e)
	var rows []Candidate
	for _, r := range group.Editions {
		c := releaseCandidate("search", r)
		c.ReleaseGroupID = group.ID
		wrong, _ := groupEditionShape(counts, len(e.Tracks), c)
		if wrong {
			continue
		}
		rows = append(rows, c)
	}
	return prioritizeGroupCandidates(e, rows), nil
}

func prioritizeGroupCandidates(e catalog.CurationEvidence, rows []Candidate) []Candidate {
	q := curation.ReleaseSearch{
		Barcodes:      e.SearchBarcodes(),
		CatalogNumber: e.Authenticity["catalog_number"].SearchValue(e.CatalogNumber),
		Label:         e.Authenticity["label"].SearchValue(e.Label),
	}
	if len(q.Barcodes) == 0 && q.CatalogNumber == "" {
		return rows
	}
	var preferred, other []Candidate
	for _, c := range rows {
		if c.Release != nil {
			if hits, _ := identifierHits(q, []sources.Release{*c.Release}); len(hits) > 0 {
				preferred = append(preferred, c)
				continue
			}
		}
		other = append(other, c)
	}
	return append(preferred, other...)
}

func groupEditionShape(counts []int, total int, c Candidate) (wrong, known bool) {
	wrong, known = searchShape(counts, total, c)
	media, _ := matchMedia(*c.Release, len(counts))
	if len(counts) == 1 && len(media) > 1 && !incompleteMediaSummary(c) {
		// 打平的碟片以总曲数筛形态，时长和位置由后续候选核对。
		for _, m := range media {
			if max(m.TrackCount, len(m.Tracks)) == 0 && !c.Release.Complete {
				return false, false
			}
		}
		known = true
	}
	return wrong, known
}

// 多个同名组先各自证实是否存在相符版，只为摘要尚未说明的形态补读详情。
func confirmGroupShape(ctx context.Context, e catalog.CurationEvidence, rows []Candidate, f sources.ReleaseFinder) (bool, error) {
	counts := localDiscCounts(e)
	for _, c := range rows {
		if wrong, known := groupEditionShape(counts, len(e.Tracks), c); known && !wrong {
			return true, nil
		}
	}
	for i, c := range rows {
		r, err := readGroupEdition(ctx, c, c.ReleaseGroupID, f)
		if err != nil {
			return false, err
		}
		rows[i] = releaseCandidate("search", *r)
		if wrong, _ := groupEditionShape(counts, len(e.Tracks), rows[i]); !wrong {
			return true, nil
		}
	}
	return false, nil
}

// checkGroupCandidate 读全组内候选后按本地证据核对，指定艺人时只认署名含该艺人的版本。
func checkGroupCandidate(ctx context.Context, e catalog.CurationEvidence, c *Candidate, artistID string, snap MatchSnapshot, f sources.ReleaseFinder) (MatchResult, error) {
	r := c.Release
	if !completeRelease(r, c.ExternalID) || !r.Complete {
		detail, err := queryResult(f.ReleaseByID(ctx, c.ExternalID))
		if err != nil {
			return MatchResult{}, err
		}
		if detail.ID != c.ExternalID {
			c.Release = &detail
			return uncertain(MatchResult{}, "external_id_mismatch"), nil
		}
		r = &detail
	}
	if artistID != "" && !creditID(r.Artists, artistID) {
		return MatchResult{}, nil
	}
	checked := checkAlbumCandidates(e, "search", []sources.Release{*r}, snap)
	c.Release = r
	return checked, nil
}

// 组内读到两个通过的版本即可认组，只有穷尽候选后才可能认到确切版本。
func checkGroupCandidates(ctx context.Context, e catalog.CurationEvidence, rows []Candidate, artistID string, snap MatchSnapshot, f sources.ReleaseFinder) (MatchResult, error) {
	result := newMatch("album", "search")
	counts := localDiscCounts(e)
	var passed []sources.Release
	var accepted []string
	for i, c := range rows {
		r, err := readGroupEdition(ctx, c, c.ReleaseGroupID, f)
		if errors.Is(err, errRequestLimit) && len(passed) > 0 {
			return uncertainGroupEdition(result, passed), nil
		}
		if err != nil {
			return result, err
		}
		if wrong, _ := groupEditionShape(counts, len(e.Tracks), releaseCandidate("search", *r)); wrong {
			continue
		}
		c.Release = r
		checked, err := checkGroupCandidate(ctx, e, &c, artistID, snap, f)
		if err != nil {
			return result, err
		}
		if checked.Status != "matched" {
			continue
		}
		result = checked
		for _, code := range checked.AcceptedDifferences {
			if !slices.Contains(accepted, code) {
				accepted = append(accepted, code)
			}
		}
		passed = append(passed, *r)
		if len(passed) == 2 {
			result = checkAlbumCandidates(e, "search", passed, snap)
			if result.Level != "release_group" {
				result = uncertainGroupEdition(result, passed)
			}
			result.AcceptedDifferences = accepted
			result.MultipleEditions = true
			result.Snapshot.CandidateSetComplete = i+1 == len(rows)
			return result, nil
		}
	}
	return result, nil
}

func uncertainGroupEdition(m MatchResult, passed []sources.Release) MatchResult {
	m = groupMatch(m, passed, m.Rule)
	m.Release, m.Pairs, m.RepresentativeID, m.TrackTitles = nil, nil, "", nil
	m.MultipleEditions = true
	m.Snapshot.CandidateSetComplete = false
	return m
}

func readGroupEdition(ctx context.Context, c Candidate, groupID string, finder sources.ReleaseFinder) (*sources.Release, error) {
	r := c.Release
	if !completeRelease(r, c.ExternalID) || !r.Complete {
		detail, err := finder.ReleaseByID(ctx, c.ExternalID)
		if errors.Is(err, sources.ErrNotFound) || err == nil && detail.ID == "" {
			return nil, errIncompleteResult
		}
		if err != nil {
			return nil, err
		}
		r = &detail
	}
	if !r.Complete || !completeRelease(r, c.ExternalID) || !strings.EqualFold(r.Group.ID, groupID) {
		return nil, sources.ErrInvalidResponse
	}
	return r, nil
}
