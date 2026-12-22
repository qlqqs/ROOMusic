package program

import (
	"context"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// replayMatch 只用存下的候选与快照离线重算结论，核对存下的证据足够重现原结论。
func replayMatch(e catalog.CurationEvidence, candidates []Candidate, conflicts []string, snapshot MatchSnapshot) MatchResult {
	e.Compilation = curation.CompilationEvidence(e)
	if len(snapshot.Blocked) > 0 {
		candidates = append(slices.Clone(candidates), snapshot.Blocked...)
		snapshot.Blocked = nil
	}
	if len(candidates) == 0 {
		return MatchResult{}
	}
	mode := "album"
	if e.CandidateKind == "loose_unknown" {
		mode = "single"
		if len(e.Tracks) != 1 {
			return MatchResult{}
		}
	}
	method := snapshot.Method
	if method == "" {
		method = candidates[0].Method
	}
	base := newMatch(mode, method)
	base.Candidates, base.Snapshot, base.Offline, base.ArtistEvidence = slices.Clone(candidates), snapshot, true, snapshot.Artists
	if e.ArtistMBID == "" {
		e.ArtistMBID = snapshot.ArtistID
	}
	blocked := markBlocked(e, mode, base.Candidates)
	base.Conflicts = slices.DeleteFunc(slices.Clone(conflicts), blockingCode)
	for _, code := range candidateConflicts(base.Candidates) {
		if !slices.Contains(base.Conflicts, code) {
			base.Conflicts = append(base.Conflicts, code)
		}
	}
	pending := uncertain(base)
	for _, c := range base.Candidates {
		if c.Source != "musicbrainz" || c.ExternalID == "" {
			return pending
		}
	}
	// 旧的十条摘要无法证明文字页完整。唯一标签则直接限定了目标。
	complete := snapshot.CandidateSetComplete
	if snapshot.Version == 0 {
		complete = method != "search" && len(candidates) < 10
	}
	if method == "search" {
		complete = completeSearchSnapshot(mode, snapshot)
	}
	if blocked == len(candidates) && (method == "tag_id" || complete && !slices.Contains(conflicts, "list_truncated")) {
		base.Status, base.Conflicts = "no_usable_candidates", candidateConflicts(base.Candidates)
		return base
	}
	if snapshot.Version != 1 || snapshot.Unverified || method == "acoustid" && !complete {
		return pending
	}
	var m MatchResult
	base.Conflicts = nil
	base.Candidates = slices.Clone(pending.Candidates)
	if method == "search" {
		e = textSearchEvidence(curation.LocalSearchEvidence(e), mode, snapshot)
		if mode == "single" {
			for _, c := range candidates {
				if c.Recording == nil {
					return pending
				}
			}
			m = decideSearchSingle(e, base)
		} else {
			m, _ = decideSearchAlbum(context.Background(), e, base, nil)
		}
	} else {
		// 只有标识候选来源完整、没有列表级反证时才离线重算。
		for _, code := range []string{"list_truncated", "isrc_spread", "disc_fuzzy", "acoustid_spread", "acoustid_sparse", "too_many"} {
			if slices.Contains(conflicts, code) {
				return pending
			}
		}
		if mode == "single" {
			var rows []sources.Recording
			for _, c := range candidates {
				if c.Recording == nil {
					return pending
				}
				rows = append(rows, *c.Recording)
			}
			m = DecideSingle(e, method, rows)
		} else {
			var rows []sources.Release
			for _, c := range candidates {
				if c.Release == nil || !c.Release.Complete {
					return pending
				}
				rows = append(rows, *c.Release)
			}
			m = decideAlbum(e, method, rows, snapshot)
			if m.Status == "uncertain" {
				m = partialAlbumMatch(e, m)
			}
		}
	}
	if m.Status == "uncertain" && slices.Contains(m.Conflicts, "insufficient_evidence") {
		return uncertain(pending, "insufficient_evidence")
	}
	if m.Status == "uncertain" {
		for _, code := range pending.Conflicts {
			if !slices.Contains(m.Conflicts, code) {
				m.Conflicts = append(m.Conflicts, code)
			}
		}
	}
	m.Offline, m.ArtistEvidence, m.Snapshot = true, snapshot.Artists, snapshot
	return m
}

func completeSearchSnapshot(mode string, s MatchSnapshot) bool {
	kind := "release"
	if mode == "single" {
		kind = "recording"
	}
	ok, _ := pageCoverage(s.Pages, kind)
	return ok
}
