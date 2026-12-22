package program

import (
	"context"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

const matchRequestLimit = 15

var errJudgeBudget = errors.New("识别线索已用完十五次查询")
var errIncompleteHint = errors.New("查询结果未列全")

// checkHintCandidate 读全组内候选后按本地证据核对，指定艺人时只认署名含该艺人的版本。
func checkHintCandidate(ctx context.Context, e catalog.CurationEvidence, c *Candidate, g curation.JudgeGroup, snap MatchSnapshot, f sources.ReleaseFinder) (MatchResult, error) {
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
	if g.ArtistID != "" && !creditID(r.Artists, g.ArtistID) {
		return MatchResult{}, nil
	}
	checked := checkAlbumCandidates(e, "search", []sources.Release{*r}, snap)
	c.Release = r
	return checked, nil
}
