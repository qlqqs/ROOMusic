package governance

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

const (
	ClaimKindTrackCorrection = "track_correction"
	ClaimKindExternalLink    = "external_link"
	ClaimKindSuppression     = "suppression"
	ClaimKindMatchDismissal  = "match_dismissal"

	ClaimSkipNoMatchingTrack      = "no_matching_track"
	ClaimSkipTargetHasLink        = "target_has_link"
	ClaimSkipTargetHasSuppression = "target_has_suppression"
)

type claimTrackCorrection struct {
	Track       string          `json:"track_id"`
	Field       string          `json:"field"`
	Mode        string          `json:"mode"`
	Value       json.RawMessage `json:"value"`
	OperationID string          `json:"operation_id"`
}

type claimLink struct {
	ID          string `json:"id"`
	Object      string `json:"object_type"`
	ObjectID    string `json:"object_id"`
	Source      string `json:"source"`
	ExternalID  string `json:"external_id"`
	Method      string `json:"method"`
	Confidence  string `json:"confidence"`
	OperationID string `json:"operation_id,omitempty"`
	CreatedAt   string `json:"created_at"`
	Manual      bool   `json:"manual"`
}

type claimSuppression struct {
	ID          string          `json:"id"`
	Object      string          `json:"target_type"`
	ObjectID    string          `json:"target_id"`
	Subject     string          `json:"subject"`
	ValueHash   string          `json:"value_hash"`
	Value       json.RawMessage `json:"value"`
	OperationID string          `json:"operation_id,omitempty"`
	CreatedBy   string          `json:"created_by"`
	CreatedAt   string          `json:"created_at"`
}

type claimObjects struct {
	TrackCorrections []claimTrackCorrection `json:"track_corrections,omitempty"`
	Links            []claimLink            `json:"links,omitempty"`
	Suppressions     []claimSuppression     `json:"suppressions,omitempty"`
	Dismissals       []string               `json:"dismissals,omitempty"`
}

// 按数据库唯一键排序，同一份状态在预览与提交时生成相同的计划。
func loadClaimObjects(ctx context.Context, q operations.Queryer, side *claimSide) error {
	var data []byte
	err := q.QueryRowContext(ctx, `SELECT jsonb_build_object(
		'track_corrections',(SELECT jsonb_agg(c ORDER BY c.track_id,c.field)`+claimCorrectionsSQL+`),
		'links',(SELECT jsonb_agg(to_jsonb(l) || jsonb_build_object('manual',`+ManualLinkWriterSQL+`) ORDER BY l.object_type,l.object_id,l.source)`+claimLinksSQL+`),
		'suppressions',(SELECT jsonb_agg(s ORDER BY s.target_type,s.target_id,s.subject,s.value_hash)`+claimSuppressionsSQL+`),
		'dismissals',(SELECT jsonb_agg(source ORDER BY source) FROM curation_match_dismissals WHERE release_id=releases.id))
		FROM releases WHERE id=$1`, side.ReleaseID).Scan(&data)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &side.claimObjects)
}

type claimTrackInfo struct {
	Title          string
	Disc, Position int
	Revision       int64
}

// 同根同路径的普通来源互配；虚拟轨还要求 CUE、父文件和起始帧一致。
// 同一位置存在多个旧身份或多个新身份时，无法确定唯一的一对。
func claimTrackPairs(ctx context.Context, q operations.Queryer, source, target string) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, `WITH candidates AS (
		SELECT o.id AS old_id,n.id AS new_id,
			count(*) OVER (PARTITION BY o.id) AS targets,count(*) OVER (PARTITION BY n.id) AS sources
		FROM media om JOIN tracks o ON o.medium_id=om.id
		JOIN tracks n ON n.source_root_id=o.source_root_id AND n.relative_path=o.relative_path
			AND (n.source_kind='cue_virtual') IS NOT DISTINCT FROM (o.source_kind='cue_virtual')
			AND (o.source_kind<>'cue_virtual' OR (n.cue_sheet_path IS NOT DISTINCT FROM o.cue_sheet_path
				AND n.cue_parent_relative_path IS NOT DISTINCT FROM o.cue_parent_relative_path
				AND n.cue_index_frames IS NOT DISTINCT FROM o.cue_index_frames))
		JOIN media nm ON nm.id=n.medium_id
		WHERE om.release_id=$1 AND nm.release_id=$2 AND n.source_status='present')
		SELECT old_id,new_id FROM candidates WHERE targets=1 AND sources=1
		UNION ALL SELECT t.id,t.id FROM tracks t JOIN media m ON m.id=t.medium_id
			WHERE m.release_id=$2 AND t.source_status='present'
			AND EXISTS (SELECT FROM release_issue_reviews r WHERE r.release_id=$1 AND split_part(r.issue,':',2)=t.id::text)`, source, target)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pairs := map[string]string{}
	for rows.Next() {
		var oldID, newID string
		if err := rows.Scan(&oldID, &newID); err != nil {
			return nil, err
		}
		pairs[oldID] = newID
	}
	return pairs, rows.Err()
}

func loadClaimTrackInfo(ctx context.Context, q operations.Queryer, source, target string) (map[string]claimTrackInfo, error) {
	rows, err := q.QueryContext(ctx, `SELECT t.id,t.title,coalesce(t.disc_number,0),t.position,t.edit_revision
		FROM track_effective t JOIN media m ON m.id=t.medium_id WHERE m.release_id IN ($1,$2)`, source, target)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tracks := map[string]claimTrackInfo{}
	for rows.Next() {
		var id string
		var info claimTrackInfo
		if err := rows.Scan(&id, &info.Title, &info.Disc, &info.Position, &info.Revision); err != nil {
			return nil, err
		}
		tracks[id] = info
	}
	return tracks, rows.Err()
}

func orderedClaimReviews[T any](reviews map[string]T) []string {
	keys := slices.Clone(claimReviewOrder)
	for _, key := range slices.Sorted(maps.Keys(reviews)) {
		if strings.Contains(key, ":") {
			keys = append(keys, key)
		}
	}
	return keys
}

func (s claimSnapshot) trackItem(item ClaimItem, track string) ClaimItem {
	if track == "" {
		return item
	}
	item.Track = track
	item.ToTrack = s.Pairs[track]
	if info, ok := s.Tracks[track]; ok {
		item.TrackTitle = info.Title
		item.Disc = info.Disc
		item.Position = info.Position
	}
	if item.ToTrack == "" {
		item.Action, item.Reason = ClaimActionSkip, ClaimSkipNoMatchingTrack
	}
	return item
}

func (s claimSnapshot) objectItem(item ClaimItem, id string) (ClaimItem, string) {
	if item.Object == "track" {
		item = s.trackItem(item, id)
		return item, item.ToTrack
	}
	return item, s.Target.ReleaseID
}

func (s claimSnapshot) objectItems() []ClaimItem {
	var items []ClaimItem
	corrections := map[[2]string]claimTrackCorrection{}
	for _, c := range s.Target.TrackCorrections {
		corrections[[2]string{c.Track, c.Field}] = c
	}
	for i, c := range s.Source.TrackCorrections {
		item := s.trackItem(ClaimItem{Kind: ClaimKindTrackCorrection, Field: c.Field, Action: ClaimActionMove, From: c.intent(), row: i}, c.Track)
		if existing, ok := corrections[[2]string{item.ToTrack, c.Field}]; ok {
			item.Action, item.Reason, item.To = ClaimActionSkip, ClaimSkipTargetHasCorrection, existing.intent()
		}
		items = append(items, item)
	}
	links := map[[3]string]bool{}
	for _, l := range s.Target.Links {
		links[[3]string{l.Object, l.ObjectID, l.Source}] = true
	}
	for i, l := range s.Source.Links {
		if !l.Manual {
			continue
		}
		item, id := s.objectItem(ClaimItem{Kind: ClaimKindExternalLink, Object: l.Object, Source: l.Source, Action: ClaimActionMove, row: i, identity: l.ID + "/" + l.OperationID + "/" + l.ExternalID}, l.ObjectID)
		if links[[3]string{l.Object, id, l.Source}] {
			item.Action, item.Reason = ClaimActionSkip, ClaimSkipTargetHasLink
		}
		items = append(items, item)
	}
	markers := map[[4]string]string{}
	for _, m := range s.Target.Suppressions {
		markers[[4]string{m.Object, m.ObjectID, m.Subject, m.ValueHash}] = m.ID
	}
	for i, m := range s.Source.Suppressions {
		item, id := s.objectItem(ClaimItem{Kind: ClaimKindSuppression, Object: m.Object, Subject: m.Subject, ValueHash: m.ValueHash, Action: ClaimActionMove, row: i, identity: m.ID}, m.ObjectID)
		if existing := markers[[4]string{m.Object, id, m.Subject, m.ValueHash}]; existing != "" {
			item.conflictID = existing
			item.Action, item.Reason = ClaimActionSkip, ClaimSkipTargetHasSuppression
		}
		items = append(items, item)
	}
	for _, source := range s.Source.Dismissals {
		items = append(items, ClaimItem{Kind: ClaimKindMatchDismissal, Object: "release", Source: source, Action: ClaimActionSkip, Reason: ClaimSkipNotTransferable})
	}
	return items
}

func (c claimTrackCorrection) intent() catalog.CorrectionIntent {
	intent := catalog.CorrectionIntent{Mode: c.Mode}
	if c.Mode == catalog.CorrectionSet {
		intent.Value = c.Value
	}
	return intent
}

func (s claimSnapshot) reviewItems() []ClaimItem {
	var items []ClaimItem
	occupied := map[string]bool{}
	for issue := range s.Target.Reviews {
		occupied[issue] = true
	}
	for _, issue := range orderedClaimReviews(s.Source.Reviews) {
		if !hasReview(s.Source.Reviews, issue) {
			continue
		}
		item := ClaimItem{Kind: ClaimKindReview, Issue: issue, Action: ClaimActionMove}
		if parts := strings.Split(issue, ":"); len(parts) == 3 {
			item = s.trackItem(item, parts[1])
			if item.ToTrack != "" {
				item.ToIssue = parts[0] + ":" + item.ToTrack + ":" + parts[2]
			}
		}
		switch {
		case issue == IssueCategoryArtworkUnselected || issue == IssueCategoryArtworkMissing || issue == IssueMissingTracks || issue == IssueCategoryUnidentified || issue == IssueCategoryCorrectionShelved:
			item.Action, item.Reason = ClaimActionSkip, ClaimSkipNotTransferable
		case item.Action == ClaimActionSkip:
		case occupied[item.targetIssue()]:
			item.Action, item.Reason = ClaimActionSkip, ClaimSkipTargetHasReview
		default:
			occupied[item.targetIssue()] = true
		}
		items = append(items, item)
	}
	return items
}

func (item ClaimItem) targetIssue() string {
	if item.ToIssue != "" {
		return item.ToIssue
	}
	return item.Issue
}
