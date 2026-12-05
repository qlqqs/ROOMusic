package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// MatchCandidateEvidence 从当前冲突候选集读取，编号和正文来自同一次数据库读取。
func (w *Writer) MatchCandidateEvidence(ctx context.Context, releaseID string, choice MatchChoice, disc, page, size int) (CandidateEvidence, error) {
	var result CandidateEvidence
	if !uuid.Valid(releaseID) || !uuid.Valid(choice.ExternalID) || !uuid.Valid(choice.SnapshotID) || choice.Source != apicontract.MusicBrainz {
		return result, operations.Invalid("invalid_input", i18n.T("发行、来源或候选记录无效。", "The release, source, or candidate record is invalid."))
	}
	releaseID = strings.ToLower(releaseID)
	choice.ExternalID, choice.SnapshotID = strings.ToLower(choice.ExternalID), strings.ToLower(choice.SnapshotID)
	if disc < 0 || page < 1 || size < 1 || size > 100 || page-1 > math.MaxInt/size {
		return result, operations.Invalid("invalid_input", i18n.T("曲目分页或碟号无效。", "The track pagination parameters or disc number are invalid."))
	}
	var snapshot string
	var index, candidate []byte
	err := w.db.QueryRowContext(ctx, `WITH visible AS (`+catalog.VisibleReleaseIDsSQL+`)
 SELECT coalesce(m.snapshot_id::text,''),chosen.idx,chosen.evidence
 FROM curation_release_match_results m JOIN visible v ON v.id=m.release_id JOIN curation_eligible_releases e ON e.id=v.id
 LEFT JOIN LATERAL (SELECT `+candidateIndexFieldsSQL+` AS idx,
   jsonb_strip_nulls(jsonb_build_object('release',obj->'release','recording',nullif(obj->'recording','null'::jsonb)-'Releases',
     'verification',CASE WHEN c.entity='recording' THEN obj->'verification' ELSE nullif(obj->'verification','null'::jsonb)-'differences' END,
     'differences',obj#>'{verification,differences}',
     'tag_text',obj->'tag_text')) AS evidence
   FROM jsonb_array_elements(m.candidates) obj CROSS JOIN LATERAL `+candidateIndexRecordSQL+`
   WHERE m.snapshot_id=$3 AND lower(c.external_id)=$4 LIMIT 1) chosen ON true
 WHERE m.release_id=$1 AND m.source=$2 AND m.status='conflict'`, releaseID, choice.Source, choice.SnapshotID, choice.ExternalID).Scan(&snapshot, &index, &candidate)
	if errors.Is(err, sql.ErrNoRows) || err == nil && snapshot != choice.SnapshotID {
		return result, operations.Conflict("item_stale", i18n.T("冲突内容已变化。请重新加载冲突列表。", "The conflict has changed. Reload the list of conflicts."))
	}
	if err != nil {
		return result, err
	}
	if len(candidate) == 0 {
		return result, operations.NotFound("not_found", i18n.T("此候选不在当前结果中。", "This candidate is missing from the current results."))
	}

	var saved struct {
		Release      *sources.Release   `json:"release"`
		Recording    *sources.Recording `json:"recording"`
		Verification json.RawMessage    `json:"verification"`
		Differences  []trackDifference  `json:"differences"`
		TagText      json.RawMessage    `json:"tag_text"`
	}
	if err := json.Unmarshal(candidate, &saved); err != nil {
		return result, err
	}
	result.Candidate = index
	result.ReleaseID, result.Source, result.SnapshotID, result.ExternalID = releaseID, choice.Source, snapshot, choice.ExternalID
	result.Verification, result.TagText = saved.Verification, saved.TagText
	result.Recording = saved.Recording
	result.Items, result.Discs = []evidenceTrack{}, []evidenceDisc{}
	result.Pagination.Page, result.Pagination.Size = page, size
	result.TracklistStatus = "unavailable"
	if saved.Release == nil {
		return result, nil
	}
	result.setTrackPage(saved.Release, saved.Differences, disc)
	return result, nil
}

type trackDifference struct {
	Disc         int   `json:"disc"`
	Position     int   `json:"position"`
	DifferenceMS int64 `json:"difference_ms"`
}

func (result *CandidateEvidence) setTrackPage(r *sources.Release, differences []trackDifference, disc int) {
	result.Group, result.Labels, result.Disambiguation = &r.Group, r.Labels, r.Disambiguation
	available := 0
	complete := r.Complete
	size := result.Pagination.Size
	first := (result.Pagination.Page - 1) * size
	for _, m := range r.Media {
		available += len(m.Tracks)
		if m.TrackCount > 0 && len(m.Tracks) != m.TrackCount {
			complete = false
		}
		result.Discs = append(result.Discs, evidenceDisc{m.Position, m.Format, m.Title, m.TrackCount, len(m.Tracks), m.DiscIDs})
		if disc != 0 && m.Position != disc {
			continue
		}
		for _, t := range m.Tracks {
			if result.Pagination.Total >= first && len(result.Items) < size {
				result.Items = append(result.Items, evidenceTrack{Disc: m.Position, Position: t.Position, Number: t.Number,
					ID: t.ID, Title: t.Title, LengthMS: t.LengthMS, Artists: t.Artists, RecordingID: t.RecordingID,
					RecordingTitle: t.RecordingTitle, ISRCs: t.ISRCs})
			}
			result.Pagination.Total++
		}
	}
	if available > 0 {
		result.TracklistStatus = "partial"
		if complete && (r.TotalTracks == 0 || available == r.TotalTracks) {
			result.TracklistStatus = "complete"
		}
	}
	// 时长差跟随对应曲目分页，复核某一首时可以直接看到当时的比较。
	for _, diff := range differences {
		for i, track := range result.Items {
			if track.Disc == diff.Disc && track.Position == diff.Position {
				result.Items[i].DifferenceMS = &diff.DifferenceMS
			}
		}
	}
}

type CandidateEvidence struct {
	ReleaseID       string             `json:"release_id"`
	Source          string             `json:"source"`
	SnapshotID      string             `json:"snapshot_id"`
	ExternalID      string             `json:"external_id"`
	Candidate       json.RawMessage    `json:"candidate"`
	TagText         json.RawMessage    `json:"tag_text,omitempty"`
	Verification    json.RawMessage    `json:"verification,omitempty"`
	Group           *sources.Group     `json:"group,omitempty"`
	Labels          []sources.Label    `json:"labels,omitempty"`
	Disambiguation  string             `json:"disambiguation,omitempty"`
	Recording       *sources.Recording `json:"recording,omitempty"`
	TracklistStatus string             `json:"tracklist_status"`
	Discs           []evidenceDisc     `json:"discs"`
	Items           []evidenceTrack    `json:"items"`
	Pagination      struct {
		Page  int `json:"page"`
		Size  int `json:"page_size"`
		Total int `json:"total"`
	} `json:"pagination"`
}

type evidenceDisc struct {
	Position    int      `json:"position"`
	Format      string   `json:"format"`
	Title       string   `json:"title,omitempty"`
	TrackCount  int      `json:"track_count"`
	SavedTracks int      `json:"saved_tracks"`
	DiscIDs     []string `json:"disc_ids,omitempty"`
}

type evidenceTrack struct {
	DifferenceMS   *int64           `json:"difference_ms,omitempty"`
	Disc           int              `json:"disc"`
	Position       int              `json:"position"`
	Number         string           `json:"number,omitempty"`
	ID             string           `json:"id,omitempty"`
	Title          string           `json:"title"`
	LengthMS       *int64           `json:"length_ms"`
	Artists        []sources.Credit `json:"artist_credits,omitempty"`
	RecordingID    string           `json:"recording_id,omitempty"`
	RecordingTitle string           `json:"recording_title,omitempty"`
	ISRCs          []string         `json:"isrcs,omitempty"`
}
