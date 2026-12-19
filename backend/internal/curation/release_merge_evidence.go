package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// ReleaseDigest 与发行匹配工作状态共用同一份目录证据。
func ReleaseDigest(e catalog.CurationEvidence) string {
	// 类型是显示字段；补齐或修正它不改变匹配输入。
	if e.Automatic["album_type"] {
		e.Automatic = maps.Clone(e.Automatic)
		delete(e.Automatic, "album_type")
	}
	if e.Corrected["album_type"] {
		e.Corrected = maps.Clone(e.Corrected)
		delete(e.Corrected, "album_type")
	}
	e.LocalArtwork, e.ExternalArtwork, e.ArtworkFile = false, false, false
	e.Tracks = slices.Clone(e.Tracks)
	for i := range e.Tracks {
		e.Tracks[i].LocalLyrics, e.Tracks[i].ExternalLyrics = false, false
	}
	var markers []catalog.CurationSuppression
	for _, marker := range e.Suppressions {
		switch marker.Subject {
		case "album_description", "artwork", "artwork_source", "lyrics", "lyrics_source":
		default:
			markers = append(markers, marker)
		}
	}
	e.Suppressions = markers
	return operations.Fingerprint(e)
}

type MergeCandidate struct {
	ReleaseID  string `json:"release_id"`
	Title      string `json:"title"`
	DiscCount  int    `json:"disc_count"`
	TrackCount int    `json:"track_count"`
}

func ReleaseMergeCandidate(item PendingItem) (MergeCandidate, error) {
	var candidates []MergeCandidate
	if item.Kind != "release_merge" || json.Unmarshal(item.Candidates, &candidates) != nil || len(candidates) != 1 || !uuid.Valid(candidates[0].ReleaseID) || candidates[0].ReleaseID == item.TargetID {
		return MergeCandidate{}, operations.Conflict("item_stale", i18n.T("无法确定待定项的唯一来源发行。", "A unique source release could not be identified for the pending item."))
	}
	return candidates[0], nil
}

type MergeReleaseEvidence struct {
	MergeCandidate
	ExternalID         string `json:"external_id"`
	OperationID        string `json:"operation_id,omitempty"`
	ExternalDiscCount  any    `json:"external_disc_count"`
	ExternalTrackCount any    `json:"external_track_count"`
	RecordingCount     int    `json:"recording_count"`
	recordings         map[string]bool
	digest, group      string
}

const mergeLayoutTrackLimit = 300

type mergeLayoutTrack struct {
	TitleAuthenticity metadata.Authenticity `json:"title_authenticity"`
	Position          int                   `json:"position"`
	Title             string                `json:"title"`
	ExternalID        string                `json:"external_id"`
}

type mergeLayoutMedium struct {
	Position       int                `json:"position"`
	From           string             `json:"from"`
	FromReleaseID  string             `json:"from_release_id"`
	OriginPosition int                `json:"origin_position"`
	Title          string             `json:"title"`
	TrackCount     int                `json:"track_count"`
	Tracks         []mergeLayoutTrack `json:"tracks,omitzero"`
}

type mergeLayoutEvidence struct {
	Layout           []mergeLayoutMedium `json:"layout"`
	LayoutTrackTotal int                 `json:"layout_track_total"`
	TracksOmitted    bool                `json:"tracks_omitted,omitempty"`
}

type ReleaseMergeEvidence struct {
	*mergeLayoutEvidence
	Target            MergeReleaseEvidence `json:"target"`
	Source            MergeReleaseEvidence `json:"source"`
	RecordingsOverlap bool                 `json:"recordings_overlap"`
}

func releaseMergeMembers(ctx context.Context, q operations.Queryer, ids []string, entries map[string]catalog.CurationEvidence) (map[string]MergeReleaseEvidence, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	members := make(map[string]MergeReleaseEvidence, len(entries))
	for id, e := range entries {
		m := MergeReleaseEvidence{MergeCandidate: MergeCandidate{id, e.Title, len(e.Media), len(e.Tracks)}, ExternalID: e.ExternalID, ExternalDiscCount: "不可用", ExternalTrackCount: "不可用", digest: ReleaseDigest(e), group: e.GroupID, recordings: map[string]bool{}}
		for _, t := range e.Tracks {
			if t.ExternalID != "" {
				m.recordings[t.ExternalID] = true
			}
		}
		m.RecordingCount = len(m.recordings)
		members[id] = m
	}
	rows, err := q.QueryContext(ctx, `SELECT l.object_id,o.id,o.after_state->'external'->>'disc_count',o.after_state->'external'->>'track_count'
 FROM external_links l JOIN operations o ON o.id=l.operation_id AND o.operation_type='external_link'
 AND o.target_type='release' AND o.target_id=l.object_id AND o.after_state->>'source'='musicbrainz'
 WHERE l.source='musicbrainz' AND l.object_type='release' AND l.object_id=ANY($1::uuid[])
 AND o.after_state->'links' @> jsonb_build_array(jsonb_build_object('object_id',l.object_id,'object_type','release','external_id',l.external_id))
 AND NOT EXISTS(SELECT 1 FROM operations r WHERE r.reverts_operation_id=o.id)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, op string
		var discs, tracks *int
		if err := rows.Scan(&id, &op, &discs, &tracks); err != nil {
			return nil, err
		}
		m, visible := members[id]
		if !visible {
			continue
		}
		m.OperationID = op
		if discs != nil {
			m.ExternalDiscCount = *discs
		}
		if tracks != nil {
			m.ExternalTrackCount = *tracks
		}
		members[id] = m
	}
	return members, rows.Err()
}

func mergePair(a, b MergeReleaseEvidence) ReleaseMergeEvidence {
	p := ReleaseMergeEvidence{Target: a, Source: b}
	for id := range a.recordings {
		if b.recordings[id] {
			p.RecordingsOverlap = true
			break
		}
	}
	return p
}

func (p ReleaseMergeEvidence) inputDigest() string {
	return operations.Fingerprint([]string{p.Target.digest, p.Source.digest, p.Target.OperationID, p.Source.OperationID})
}

func (p ReleaseMergeEvidence) check(ctx context.Context, q operations.Queryer) error {
	a, b := p.Target, p.Source
	if a.ExternalID == "" || a.ExternalID != b.ExternalID || a.OperationID == "" || b.OperationID == "" || a.RecordingCount == 0 || b.RecordingCount == 0 {
		return operations.Conflict("no_strong_evidence", i18n.T("两项发行须有对应同一外部发行的依据，且已对应的录音不得重复。", "Both releases must have evidence that they match the same external release, and each matched recording must be unique."))
	}
	if p.RecordingsOverlap {
		return operations.Conflict("no_strong_evidence", i18n.T("录音重复的发行须分别保留。", "Releases with duplicate recordings must be kept separate."))
	}
	return p.checkStructure(ctx, q)
}

func (p ReleaseMergeEvidence) checkStructure(ctx context.Context, q operations.Queryer) error {
	a, b := p.Target, p.Source
	var blocked bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM curation_suppressions WHERE target_type='release' AND target_id=$1 AND subject='release_merge' AND value_hash=$2)`, min(a.ReleaseID, b.ReleaseID), hashExternalValue(max(a.ReleaseID, b.ReleaseID))).Scan(&blocked)
	if err != nil {
		return err
	}
	if blocked {
		return operations.Conflict("nothing_to_apply", i18n.T("两项发行之间的并入建议已忽略。", "The suggestion to merge these releases is ignored."))
	}
	if a.group != b.group {
		var manual bool
		err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM (
			SELECT DISTINCT ON (target_id) origin FROM operations o
			WHERE operation_type='release_group_change' AND target_type='release' AND target_id IN ($1,$2)
			AND NOT EXISTS(SELECT 1 FROM operations undo WHERE undo.reverts_operation_id=o.id)
			ORDER BY target_id,created_at DESC,id DESC) latest
			WHERE (origin->>'source') IS DISTINCT FROM 'curation' OR origin->>'review_decision'='human')`, a.ReleaseID, b.ReleaseID).Scan(&manual)
		if err != nil {
			return err
		}
		if manual {
			return operations.Conflict("manual_structure", i18n.T("两项发行已在最近一次手动归组中分开。", "The two releases were separated in the latest manual grouping."))
		}
	}
	return nil
}

func skipMergePair(err error) bool {
	var f *operations.Failure
	if errors.As(err, &f) {
		switch f.Code {
		case "nothing_to_apply", "manual_structure", "no_strong_evidence", "release_merged", "merge_chain", "release_too_large":
			return true
		}
	}
	return false
}

func ReadReleaseMergeEvidence(ctx context.Context, q operations.Queryer, target, source string, exists func(string) bool, includeLayout bool) (ReleaseMergeEvidence, error) {
	if db, ok := q.(catalog.ReadTransactionBeginner); ok {
		return catalog.ReadWithLocalJITOff(ctx, db, func(tx *sql.Tx) (ReleaseMergeEvidence, error) {
			return ReadReleaseMergeEvidence(ctx, tx, target, source, exists, includeLayout)
		})
	}
	ids := []string{target, source}
	entries, err := catalog.LoadCurationEvidence(ctx, q, ids, exists)
	if err != nil {
		return ReleaseMergeEvidence{}, err
	}
	m, err := releaseMergeMembers(ctx, q, ids, entries)
	if err != nil {
		return ReleaseMergeEvidence{}, err
	}
	if _, ok := m[target]; !ok {
		return ReleaseMergeEvidence{}, operations.NotFound("not_found", i18n.T("目标发行当前不可见。", "The target release is currently hidden."))
	}
	if _, ok := m[source]; !ok {
		return ReleaseMergeEvidence{}, operations.NotFound("not_found", i18n.T("来源发行当前不可见。", "The source release is currently hidden."))
	}
	pair := mergePair(m[target], m[source])
	if includeLayout {
		plan, err := governance.NewStore(q).PreviewReleaseMerge(ctx, target, source)
		if err != nil {
			return ReleaseMergeEvidence{}, err
		}
		pair.mergeLayoutEvidence = buildMergeLayout(plan, entries)
	}
	return pair, nil
}

func buildMergeLayout(plan governance.ReleaseMergePreview, entries map[string]catalog.CurationEvidence) *mergeLayoutEvidence {
	total := len(entries[plan.Target.ID].Tracks) + len(entries[plan.Source.ID].Tracks)
	layout := &mergeLayoutEvidence{Layout: make([]mergeLayoutMedium, 0, len(plan.Media)), LayoutTrackTotal: total, TracksOmitted: total > mergeLayoutTrackLimit}
	type discKey struct {
		releaseID string
		position  int
	}
	tracks := make(map[discKey][]mergeLayoutTrack)
	if !layout.TracksOmitted {
		// 目录查询已按显示碟号、碟内曲序、曲目 ID 排序。
		for id, entry := range entries {
			for _, t := range entry.Tracks {
				key := discKey{id, t.Disc}
				tracks[key] = append(tracks[key], mergeLayoutTrack{t.EffectiveTitleAuth, t.Position, t.EffectiveTitle, t.ExternalID})
			}
		}
	}
	for _, m := range plan.Media {
		owner, from := plan.Target.ID, "target"
		if m.FromRelease == plan.Source.ID {
			owner, from = plan.Source.ID, "source"
		}
		disc := mergeLayoutMedium{Position: m.PositionAfter, From: from, FromReleaseID: m.FromRelease,
			OriginPosition: m.OriginPosition, Title: m.Title, TrackCount: m.TrackCount}
		if !layout.TracksOmitted {
			disc.Tracks = tracks[discKey{owner, m.PositionBefore}]
			if disc.Tracks == nil {
				disc.Tracks = []mergeLayoutTrack{}
			}
		}
		layout.Layout = append(layout.Layout, disc)
	}
	return layout
}

func coversEdition(r sources.Release, preview governance.ReleaseMergePreview, entries map[string]catalog.CurationEvidence) bool {
	if !r.Complete || r.ID == "" || len(r.Media) != len(preview.Media) {
		return false
	}
	type slot struct{ disc, track int }
	recordings := make(map[slot]string)
	seen := make(map[string]bool)
	counts := make(map[int]int)
	for _, disc := range r.Media {
		if len(disc.Tracks) == 0 || disc.TrackCount > 0 && disc.TrackCount != len(disc.Tracks) || counts[disc.Position] != 0 {
			return false
		}
		counts[disc.Position] = len(disc.Tracks)
		for _, t := range disc.Tracks {
			k := slot{disc.Position, t.Position}
			if t.RecordingID == "" || seen[t.RecordingID] || recordings[k] != "" {
				return false
			}
			seen[t.RecordingID] = true
			recordings[k] = t.RecordingID
		}
	}
	for _, m := range preview.Media {
		if m.TrackCount != counts[m.PositionAfter] || m.TrackCount == 0 {
			return false
		}
		owner := preview.Target.ID
		if m.FromRelease == preview.Source.ID {
			owner = preview.Source.ID
		}
		for _, t := range entries[owner].Tracks {
			if t.Disc != m.PositionBefore {
				continue
			}
			k := slot{m.PositionAfter, t.Position}
			if t.ExternalID == "" || recordings[k] != t.ExternalID {
				return false
			}
			delete(recordings, k)
		}
	}
	return len(recordings) == 0
}

// ReadMergedReleaseEvidence 依据原操作和碟的来源归属，重建没有保存模型题面的并入判断。
func (w *Writer) ReadMergedReleaseEvidence(ctx context.Context, operationID string) (ReleaseMergeEvidence, error) {
	return catalog.ReadWithLocalJITOff(ctx, w.db, func(tx *sql.Tx) (ReleaseMergeEvidence, error) {
		return w.readMergedReleaseEvidence(ctx, tx, operationID)
	})
}

func (w *Writer) readMergedReleaseEvidence(ctx context.Context, tx *sql.Tx, operationID string) (ReleaseMergeEvidence, error) {
	var empty ReleaseMergeEvidence
	var plan governance.ReleaseMergePreview
	var chain bool
	err := tx.QueryRowContext(ctx, `SELECT o.target_id,o.before_state#>>'{source,id}',o.before_state#>>'{source,title}',o.before_state#>>'{source,group_id}',
 EXISTS(SELECT FROM release_merges next WHERE next.source_release_id=o.target_id OR next.target_release_id=(o.before_state#>>'{source,id}')::uuid)
 OR EXISTS(SELECT FROM jsonb_array_elements(o.before_state->'media') original
 JOIN media m ON m.id=(original->>'medium_id')::uuid WHERE m.origin_release_id IS DISTINCT FROM (o.before_state#>>'{source,id}')::uuid OR m.release_id<>o.target_id)
 FROM operations o WHERE o.id=$1 AND o.operation_type='release_auto_merge'`, operationID).Scan(&plan.Target.ID, &plan.Source.ID, &plan.Source.Title, &plan.Source.GroupID, &chain)
	if err != nil {
		return empty, err
	}
	if chain {
		return empty, operations.Conflict("merge_chain", i18n.T("无法恢复原核对项。后续并入已修改碟的来源。", "The original verification item could not be restored. A later merge changed the disc sources."))
	}
	entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{plan.Target.ID}, w.ArtworkExists)
	if err != nil {
		return empty, err
	}
	target, ok := entries[plan.Target.ID]
	if !ok {
		return empty, operations.NotFound("not_found", i18n.T("并入目标不可见。", "The merge target is hidden."))
	}
	source := catalog.CurationEvidence{ID: plan.Source.ID, Title: plan.Source.Title, GroupID: plan.Source.GroupID}
	if err = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT external_id FROM external_links WHERE source='musicbrainz' AND object_type='release' AND object_id=$1),'')`, source.ID).Scan(&source.ExternalID); err != nil {
		return empty, err
	}

	rows, err := tx.QueryContext(ctx, `SELECT m.id,m.position,coalesce(m.origin_position,m.position),m.title,
 CASE WHEN m.origin_release_id=$2 THEN $2::uuid ELSE m.release_id END,
 to_json(ARRAY(SELECT t.id FROM tracks t WHERE t.medium_id=m.id AND t.source_status='present' ORDER BY coalesce(t.sort_position,t.position),t.id))
 FROM media m WHERE m.release_id=$1 ORDER BY m.position,m.id`, target.ID, source.ID)
	if err != nil {
		return empty, err
	}
	defer rows.Close()
	tracks := make(map[string]catalog.CurationTrack, len(target.Tracks))
	for _, t := range target.Tracks {
		tracks[t.ID] = t
	}
	target.Media = nil
	target.Tracks = nil
	for rows.Next() {
		var m governance.MergePreviewMedium
		var raw []byte
		if err := rows.Scan(&m.MediumID, &m.PositionAfter, &m.OriginPosition, &m.Title, &m.FromRelease, &raw); err != nil {
			return empty, err
		}
		member := &target
		m.PositionBefore = m.PositionAfter
		if m.FromRelease == source.ID {
			member = &source
			m.PositionBefore = m.OriginPosition
		}
		member.Media = append(member.Media, m.PositionBefore)
		var ids []string
		if err := json.Unmarshal(raw, &ids); err != nil {
			return empty, err
		}
		for _, id := range ids {
			t, ok := tracks[id]
			if !ok {
				return empty, operations.Conflict("merge_changed", i18n.T("并入后的曲目已变化。", "The tracks have changed since the merge."))
			}
			t.Disc = m.PositionBefore
			member.Tracks = append(member.Tracks, t)
			m.TrackCount++
		}
		plan.Media = append(plan.Media, m)
	}
	if err := rows.Err(); err != nil {
		return empty, err
	}
	rows.Close()
	if len(source.Media) == 0 {
		return empty, operations.Conflict("merge_changed", i18n.T("原并入来源的碟已不存在。", "The discs from the original source release no longer exist."))
	}
	entries[target.ID], entries[source.ID] = target, source
	members, err := releaseMergeMembers(ctx, tx, []string{target.ID, source.ID}, entries)
	if err != nil {
		return empty, err
	}
	pair := mergePair(members[target.ID], members[source.ID])
	pair.mergeLayoutEvidence = buildMergeLayout(plan, entries)
	return pair, nil
}
