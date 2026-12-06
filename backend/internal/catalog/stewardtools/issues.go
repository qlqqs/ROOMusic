package stewardtools

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func issueReader(store *governance.Store) func(context.Context, input) (any, error) {
	return func(ctx context.Context, p input) (any, error) {
		issues, err := store.LoadReleaseIssues(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		fields := make([]any, 0, len(issues.Fields))
		for _, field := range issues.Fields {
			if field.Field == "lyrics" && field.Kind != governance.IssueCategoryPluginUnverified {
				fields = append(fields, "[redacted]")
				continue
			}
			evidence, err := issueData(field.Evidence, "**.directory_key", "**.directory_id", "**.directory", "**.path", "**.cue")
			if err != nil {
				return nil, err
			}
			fields = append(fields, map[string]any{
				"evidence": evidence, "shown_value": field.ShownValue, "candidate_track_counts": field.CandidateTrackCounts,
				"field": field.Field, "kind": field.Kind, "track_id": field.TrackID, "track_title": field.TrackTitle, "disc": field.Disc, "position": field.Position,
				"issue": field.Issue, "value": field.Value, "reason_code": field.ReasonCode,
				"candidates": field.Candidates, "reviewable": field.Reviewable,
				"basis": field.Basis, "status": field.Status, "review": presentReview(field.Review),
			})
		}
		var artworkUnselected any
		if issue := issues.ArtworkUnselected; issue != nil {
			artworkUnselected = map[string]any{"basis": issue.Basis, "status": issue.Status, "review": presentReview(issue.Review), "reason": issue.Reason, "attachments": issue.Attachments}
		}
		var artworkMissing any
		if issue := issues.ArtworkMissing; issue != nil {
			artworkMissing = map[string]any{"basis": issue.Basis, "status": issue.Status, "review": presentReview(issue.Review), "reason": issue.Reason, "links": issue.Links}
		}
		var grouping, missing, unidentified, shelved any
		if u := issues.Unidentified; u != nil {
			unidentified = map[string]any{"mode": u.Mode, "method": u.Method, "basis": u.Basis, "status": u.Status, "review": presentReview(u.Review)}
		}
		if c := issues.CorrectionShelved; c != nil {
			for i := range c.Scopes {
				c.Scopes[i].DirectoryKey = "[redacted]"
			}
			shelved = map[string]any{"scopes": c.Scopes, "basis": c.Basis, "status": c.Status, "review": presentReview(c.Review)}
		}
		if g := issues.Grouping; g != nil {
			grouping = map[string]any{
				"reason_codes": g.ReasonCodes, "source_refs": g.SourceRefs, "truncated": g.Truncated,
				"basis": g.Basis, "siblings": g.Siblings, "status": g.Status, "review": presentReview(g.Review),
			}
		}
		if m := issues.MissingTracks; m != nil {
			start, end := pageBounds(p, len(m.Tracks))
			missing = map[string]any{
				"basis": m.Basis, "count": m.Count, "tracks": m.Tracks[start:end], "truncated": m.Truncated,
				"status": m.Status, "review": presentReview(m.Review), "pagination": pagination(p, int64(len(m.Tracks))),
			}
		}
		// 核对所需的依据令牌进入工具结果，核对人的身份仍不外发。
		return map[string]any{
			"release_id": issues.ReleaseID, "group_id": issues.GroupID, "revision": issues.Revision,
			"release": issues.Release, "edition": issues.Edition, "fields": fields,
			"artwork_unselected": artworkUnselected, "artwork_missing": artworkMissing, "grouping": grouping, "missing_tracks": missing, "unidentified": unidentified, "correction_shelved": shelved,
		}, nil
	}
}

func presentReview(review *governance.IssueReviewInfo) any {
	if review == nil {
		return nil
	}
	return map[string]any{"operation_id": review.OperationID, "reviewed_at": review.ReviewedAt}
}

// 与元数据接口工具一样，提供核对依据时遮住来源目录与文件定位信息。
func issueData(raw json.RawMessage, privatePaths ...string) (json.RawMessage, error) {
	var evidence any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&evidence); err != nil {
		return nil, err
	}
	tool.RedactPaths(evidence, privatePaths...)
	return json.Marshal(evidence)
}
