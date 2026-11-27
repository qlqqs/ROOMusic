package program

import (
	"context"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type FillFinder interface {
	sources.ReleaseFinder
	sources.RecordingFinder
	ReleaseGroupDetails(context.Context, string) (curation.ReleaseGroupDetails, error)
}
type FillProbe struct {
	Found  bool   `json:"found"`
	Passed bool   `json:"passed"`
	Reason string `json:"reason,omitempty"`
}

// ProbeFillHint 的线索只决定查询键，结构比对只使用领取时的本地证据。
func ProbeFillHint(ctx context.Context, e catalog.CurationEvidence, h curation.FillHint, f FillFinder) (p FillProbe, err error) {
	mode := "album"
	if e.CandidateKind == "loose_unknown" {
		mode = "single"
		if len(e.Tracks) != 1 {
			p.Reason = "track_count"
			return
		}
	}
	var candidates []Candidate
	if h.MBID != "" {
		if !uuid.Valid(h.MBID) {
			p.Reason = "invalid_mbid"
			return
		}
		switch {
		case mode == "album" && h.Entity == "release-group":
			g, err := queryResult(f.ReleaseGroupDetails(ctx, h.MBID))
			if err != nil {
				return p, err
			}
			if g.ID == "" {
				p.Reason = "not_found"
				return p, nil
			}
			if g.ID != h.MBID {
				return p, errors.New("发行组编号不一致")
			}
			p.Found = true
			if !g.Complete {
				p.Reason = "incomplete_group"
				return p, nil
			}
			candidates = releaseCandidates("search", g.Editions)
		case mode == "album" && h.Entity == "release", mode == "single" && h.Entity == "recording":
			candidates = []Candidate{{ExternalID: h.MBID}}
		default:
			p.Reason = "incompatible_entity"
			return
		}
	} else {
		n := localNames(curation.LocalSearchEvidence(e), mode)
		if h.Title != "" {
			n.Title = h.Title
		}
		if h.Artist != "" {
			n.Artist = h.Artist
		}
		result, err := queryText(ctx, mode, e, n, 0, false, f, f)
		if err != nil {
			return p, err
		}
		candidates = result.Candidates
		p.Found = len(candidates) > 0
		for _, page := range result.Snapshot.Pages {
			if !page.Complete {
				p.Reason = "list_truncated"
				return p, nil
			}
		}
	}
	var albums []sources.Release
	var recordings []sources.Recording
	for _, c := range candidates {
		if mode == "album" {
			r, err := queryResult(f.ReleaseByID(ctx, c.ExternalID))
			if err != nil {
				return p, err
			}
			if r.ID == "" {
				continue
			}
			if r.ID != c.ExternalID {
				return p, errors.New("发行编号不一致")
			}
			albums = append(albums, r)
		} else {
			r, err := queryResult(f.RecordingByID(ctx, c.ExternalID))
			if err != nil {
				return p, err
			}
			if r.ID == "" {
				continue
			}
			if r.ID != c.ExternalID {
				return p, errors.New("录音编号不一致")
			}
			recordings = append(recordings, r)
		}
		p.Found = true
	}
	if mode == "album" {
		p.Passed = DecideAlbum(e, "search", albums).Status == "matched"
	} else if len(recordings) > 0 {
		p.Passed = DecideSingle(e, "search", recordings).Status == "matched"
	}
	if !p.Found {
		p.Reason = "not_found"
	} else if !p.Passed {
		p.Reason = "structure_rejected"
	}
	return
}
