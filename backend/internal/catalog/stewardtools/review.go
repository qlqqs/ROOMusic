package stewardtools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
)

// ReviewTarget 是独立审查允许读取的目标与安全摘要，所有文本均置于来源明确的数据字段。
type ReviewTarget struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Source   string `json:"source"`
	Data     any    `json:"data"`
}
type reviewField struct {
	Field          string `json:"field"`
	Source         string `json:"source"`
	Confidence     string `json:"confidence"`
	CandidateCount int    `json:"candidate_count"`
	Consistent     bool   `json:"consistent"`
}
type reviewRelease struct {
	Current    []reviewCurrentField `json:"current"`
	GroupID    string               `json:"group_id,omitempty"`
	TrackCount *int64               `json:"track_count,omitempty"`
	Fields     []reviewField        `json:"fields"`
	OpenIssues map[string]int64     `json:"open_issues"`
	Truncated  bool                 `json:"truncated"`
}
type reviewCurrentField struct {
	Field  string `json:"field"`
	Value  any    `json:"value"`
	Source string `json:"source"`
}
type reviewArtist struct {
	Name         map[string]string `json:"name"`
	NameSource   string            `json:"name_source"`
	Redirected   bool              `json:"redirected"`
	ReleaseCount int64             `json:"release_count"`
	TrackCount   int64             `json:"track_count"`
}

// SupportsReviewEvidence 只登记已有明确目标读取合同的工具。
func SupportsReviewEvidence(name string) bool {
	switch name {
	case "correct_track", "correct_release", "change_release_group", "set_default_release", "review_release_issue", "claim_release",
		"match_release_external", "api_set_release_artwork", "api_clear_release_artwork", "api_select_match", "api_dismiss_match_conflict", "api_add_artist_alias",
		"api_decide_verification", "api_adopt_musicbrainz_name", "resolve_artist_identity", "merge_releases", "merge_artists", "rename_artist", "ignore_artist_candidate":
		return true
	default:
		return ReviewGovernanceTool(name) != ""
	}
}

// ReadReviewTargets 只调用现有公开读取方法；不返回原始标签候选、路径、歌词或核对人。
func ReadReviewTargets(ctx context.Context, store *catalog.Store, issues *governance.Store, raw json.RawMessage) ([]ReviewTarget, error) {
	var p struct {
		nameAdoptionInput
		PendingItemID        string                     `json:"pending_item_id"`
		Issue                string                     `json:"issue"`
		Changes              map[string]json.RawMessage `json:"changes"`
		TrackID              string                     `json:"track_id"`
		ReleaseID            string                     `json:"release_id"`
		SourceReleaseID      string                     `json:"source_release_id"`
		MergeSourceReleaseID string                     `json:"merge_source_release_id"`
		GroupID              string                     `json:"group_id"`
		ArtistID             string                     `json:"artist_id"`
		SourceArtistID       string                     `json:"source_artist_id"`
		OtherArtistID        string                     `json:"other_artist_id"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if p.PendingItemID != "" {
		release, revision, evidence, err := issues.ReadVerificationIdentity(ctx, p.PendingItemID)
		if err != nil {
			return nil, err
		}
		return []ReviewTarget{{Type: "release", ID: release, Revision: revision, Source: "catalog_verification_evidence_untrusted", Data: evidence}}, nil
	}
	if p.TargetID != "" {
		return catalog.ReadSnapshot(ctx, store, func(q catalog.Queryer) ([]ReviewTarget, error) {
			return readNameAdoptionTargets(ctx, q, p.nameAdoptionInput)
		})
	}
	if p.Issue != "" || p.Changes != nil || p.TrackID != "" {
		return catalog.ReadSnapshot(ctx, store, func(q catalog.Queryer) ([]ReviewTarget, error) {
			fields := make(map[string]bool, len(p.Changes))
			for field := range p.Changes {
				fields[governance.SuppressionField(field)] = true
			}
			return readFieldReviewTargets(ctx, q, strings.ToLower(p.ReleaseID), strings.ToLower(p.TrackID), p.Issue, fields, reviewFieldData{})
		})
	}
	targets := []ReviewTarget{}
	seen := map[string]bool{}
	for _, id := range []string{p.ReleaseID, p.SourceReleaseID, p.MergeSourceReleaseID} {
		id = strings.ToLower(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if id == strings.ToLower(p.SourceReleaseID) {
			claim, err := issues.LoadClaim(ctx, id)
			if err != nil {
				return nil, err
			}
			fields := []reviewCurrentField{{Field: "title", Value: claim.Release.Title, Source: "catalog_effective_untrusted"}}
			for _, correction := range claim.Corrections {
				fields = append(fields, reviewCurrentField{Field: correction.Field, Value: correction.Correction, Source: "catalog_correction_untrusted"})
			}
			groupID := ""
			if claim.Album != nil {
				groupID = claim.Album.ID
			}
			data := reviewRelease{Current: fields, GroupID: groupID, Fields: []reviewField{}, OpenIssues: map[string]int64{"unavailable": 1}}
			targets = append(targets, ReviewTarget{Type: "release", ID: id, Revision: claim.Revision, Source: "catalog_read_summary", Data: data})
			continue
		}
		state, err := issues.LoadCorrectionState(ctx, id)
		if err != nil {
			return nil, err
		}
		evidence, err := store.LoadReleaseEvidence(ctx, id)
		if err != nil {
			return nil, err
		}
		data := reviewRelease{Current: []reviewCurrentField{}, Fields: []reviewField{}, OpenIssues: map[string]int64{}, Truncated: evidence.Truncated}
		for _, field := range state.Fields {
			data.Current = append(data.Current, reviewCurrentField{field.Field, field.EffectiveValue, "catalog_effective_untrusted"})
		}
		for _, field := range evidence.Fields {
			if field.TrackID != "" || field.Layer != "scan" {
				continue
			}
			if err := appendReviewScan(&data.Fields, field); err != nil {
				return nil, err
			}
		}
		current, err := issues.LoadReleaseIssues(ctx, id)
		if err != nil {
			return nil, err
		}
		data.GroupID = current.GroupID
		data.TrackCount = &current.Release.TrackCount
		for _, field := range current.Fields {
			if field.Status == governance.IssueStatusOpen {
				data.OpenIssues["fields"]++
			}
		}
		if current.ArtworkUnselected != nil && current.ArtworkUnselected.Status == governance.IssueStatusOpen {
			data.OpenIssues[governance.IssueCategoryArtworkUnselected]++
		}
		if current.ArtworkMissing != nil && current.ArtworkMissing.Status == governance.IssueStatusOpen {
			data.OpenIssues[governance.IssueCategoryArtworkMissing]++
		}
		if current.Unidentified != nil && current.Unidentified.Status == governance.IssueStatusOpen {
			data.OpenIssues[governance.IssueCategoryUnidentified]++
		}
		if current.CorrectionShelved != nil && current.CorrectionShelved.Status == governance.IssueStatusOpen {
			data.OpenIssues[governance.IssueCategoryCorrectionShelved]++
		}
		if current.Grouping != nil && current.Grouping.Status == governance.IssueStatusOpen {
			data.OpenIssues["grouping"]++
		}
		if current.MissingTracks != nil && current.MissingTracks.Status == governance.IssueStatusOpen {
			data.OpenIssues["missing_tracks"] = current.MissingTracks.Count
		}
		targets = append(targets, ReviewTarget{Type: "release", ID: id, Revision: state.Revision, Source: "catalog_read_summary", Data: data})
	}
	if p.GroupID != "" {
		group, err := store.LoadReleaseGroup(ctx, strings.ToLower(p.GroupID))
		if err != nil {
			return nil, err
		}
		ids := make([]string, 0, len(group.Releases))
		for _, release := range group.Releases {
			ids = append(ids, release.ID)
		}
		targets = append(targets, ReviewTarget{Type: "release_group", ID: group.ID, Revision: group.Revision, Source: "catalog_read_summary", Data: struct {
			DefaultReleaseID *string  `json:"default_release_id"`
			ReleaseIDs       []string `json:"release_ids"`
			ReleaseCount     int64    `json:"release_count"`
			AttentionCount   int64    `json:"attention_count"`
		}{group.DefaultReleaseID, ids, group.ReleaseCount, group.AttentionCount}})
	}
	seenArtists := map[string]bool{}
	for _, id := range []string{p.ArtistID, p.SourceArtistID, p.OtherArtistID} {
		id = strings.ToLower(id)
		if id == "" || seenArtists[id] {
			continue
		}
		seenArtists[id] = true
		detail, err := store.LoadArtist(ctx, id)
		if err != nil {
			return nil, err
		}
		data := reviewArtist{
			Name:         map[string]string{"value": detail.Artist.Name, "source": "catalog_effective_untrusted"},
			NameSource:   detail.NameSource,
			Redirected:   detail.RedirectArtistID != nil,
			ReleaseCount: detail.Artist.AlbumCount,
			TrackCount:   detail.Artist.TrackCount,
		}
		targets = append(targets, ReviewTarget{Type: "artist", ID: detail.Artist.ID, Revision: detail.Revision, Source: "catalog_read_summary", Data: data})
	}
	return targets, nil
}

func appendReviewScan(fields *[]reviewField, field catalog.ReleaseFieldEvidence) error {
	var scan struct {
		Source     string `json:"source_kind"`
		Confidence string
		Candidates []json.RawMessage
	}
	if err := json.Unmarshal(field.Evidence, &scan); err != nil {
		return err
	}
	if scan.Confidence == "" {
		return nil
	}
	candidates := map[string]bool{}
	for _, value := range scan.Candidates {
		candidates[string(value)] = true
	}
	*fields = append(*fields, reviewField{field.Field, scan.Source, scan.Confidence, len(candidates), len(candidates) == 1})
	return nil
}
