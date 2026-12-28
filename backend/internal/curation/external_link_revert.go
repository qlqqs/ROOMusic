package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type externalLinkKind struct{}

type externalLinkChanges struct {
	Kind string `json:"kind"`
	linkState
	SkippedArtistLinks int `json:"skipped_artist_links,omitempty"`
}

func ExternalLinkOperations(_ *Writer) operations.Kind { return externalLinkKind{} }
func (externalLinkKind) Type() string                  { return operations.TypeExternalLink }

func readLinkState(raw json.RawMessage) (linkState, error) {
	var s linkState
	if err := json.Unmarshal(raw, &s); err != nil {
		return linkState{}, err
	}
	if len(s.Links) == 0 || s.Source == "" {
		return linkState{}, errors.New("外部对应记录缺少对应项。")
	}
	return s, nil
}

var linkRemovedMessage = i18n.T("外部对应已移除。", "The external match has been removed.")

// 扫描清掉曲目和专辑组时一并删除它们的对应，这类对象已没有可撤销的内容。o 是对应的对象。
const linkObjectExistsSQL = `CASE o.object_type WHEN 'track' THEN EXISTS(SELECT FROM tracks WHERE id=o.object_id)
 WHEN 'release_group' THEN EXISTS(SELECT FROM release_groups WHERE id=o.object_id) ELSE true END`

// presentLinks 按原次序返回对象仍在曲库里的对应。
func presentLinks(ctx context.Context, q operations.Queryer, links []LinkIntent) ([]LinkIntent, error) {
	raw, err := json.Marshal(links)
	if err != nil {
		return nil, err
	}
	err = q.QueryRowContext(ctx, `SELECT COALESCE(jsonb_agg(o.link ORDER BY o.position),'[]') FROM (
		SELECT link,position,link->>'object_type' AS object_type,(link->>'object_id')::uuid AS object_id
		FROM jsonb_array_elements($1::jsonb) WITH ORDINALITY AS a(link,position)
	) o WHERE `+linkObjectExistsSQL, raw).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var present []LinkIntent
	err = json.Unmarshal(raw, &present)
	return present, err
}

// 强制撤销只删除原对应或人工换上的对应，实际删除的人工行随幂等响应保存。
func revertLink(ctx context.Context, tx *sql.Tx, r operations.Record, source, objectType, objectID string, details *operations.ForcedRevertDetails, changes *governance.FieldChanges) (bool, error) {
	link := operations.RemovedLink{Source: source, ObjectType: objectType, ObjectID: objectID}
	var manual bool
	var writerType string
	err := tx.QueryRowContext(ctx, `SELECT l.id::text,l.external_id,coalesce(l.operation_id::text,''),coalesce(w.operation_type,''),
		l.method='artist_manual' OR `+governance.ManualLinkWriterSQL+`
		FROM external_links l LEFT JOIN operations w ON w.id=l.operation_id
		WHERE l.source=$1 AND l.object_type=$2 AND l.object_id=$3 FOR UPDATE OF l`, source, objectType, objectID).Scan(&link.ID, &link.ExternalID, &link.OperationID, &writerType, &manual)
	if errors.Is(err, sql.ErrNoRows) {
		if operations.FreshRedoID(ctx) != "" || operations.ForcedRevert(ctx) {
			return false, nil
		}
		return false, operations.Conflict("revert_conflict", linkRemovedMessage)
	}
	if err != nil {
		return false, err
	}
	if link.OperationID != r.ID && operations.FreshRedoID(ctx) == "" {
		if !operations.ForcedRevert(ctx) {
			if objectType == "artist" && writerType == operations.TypeArtistLink {
				return false, nil
			}
			message := i18n.T("外部对应已修改。", "The external match has changed.")
			if link.OperationID != "" {
				message = i18n.Tf("外部对应已修改。 修改操作：%s", "The external match has changed (action ID %s)", link.OperationID)
			}
			return false, operations.Conflict("revert_conflict", message)
		}
		if !manual {
			return false, nil
		}
		details.Forced = true
		details.RemovedLinks = append(details.RemovedLinks, link)
	}
	_, err = removeLink(ctx, tx, source, objectType, objectID, changes, false)
	return err == nil, err
}

func (externalLinkKind) Revert(ctx context.Context, tx *sql.Tx, operationID string, original operations.Record) (operations.Outcome, error) {
	release, err := governance.LockAutoReleaseForRevert(ctx, tx, original.TargetID)
	if err != nil {
		var failure *operations.Failure
		if errors.As(err, &failure) && failure.Class == operations.ClassNotFound {
			return operations.Outcome{}, operations.Conflict("revert_conflict", i18n.T("外部对应所属的发行已移除。", "The release for this external match has been removed."))
		}
		return operations.Outcome{}, err
	}
	s, err := readLinkState(original.After)
	if err != nil {
		return operations.Outcome{}, err
	}
	if s.Split != nil {
		r, err := tx.ExecContext(ctx, `DELETE FROM release_match_credit_parts WHERE operation_id=$1`, original.ID)
		if err != nil {
			return operations.Outcome{}, err
		}
		if n, err := r.RowsAffected(); err != nil || (n == 0 && operations.FreshRedoID(ctx) == "") {
			if err == nil {
				err = operations.Conflict("revert_conflict", i18n.T("拆分依据已失效。", "The evidence for the split is no longer valid."))
			}
			return operations.Outcome{}, err
		}
		if err := catalog.RefreshMatchCredits(ctx, tx, original.TargetID); err != nil {
			return operations.Outcome{}, err
		}
		if err := insertSuppression(ctx, tx, "release", original.TargetID, "split_credit", operations.Fingerprint(*s.Split), s.Split, operationID, operations.ActorID(ctx)); err != nil {
			return operations.Outcome{}, err
		}
		return externalOutcome(ctx, release, original.After, map[string]any{})
	}
	links, err := presentLinks(ctx, tx, s.Links)
	if err != nil {
		return operations.Outcome{}, err
	}
	if len(links) == 0 && !operations.ForcedRevert(ctx) && operations.FreshRedoID(ctx) == "" {
		return operations.Outcome{}, operations.Conflict("revert_conflict", linkRemovedMessage)
	}
	var derived bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM release_match_credit_parts WHERE release_id=$1)`, original.TargetID).Scan(&derived); err != nil {
		return operations.Outcome{}, err
	}
	restoredDecision, err := restoreVerificationDecision(ctx, tx, original.ID)
	if err != nil {
		return operations.Outcome{}, err
	}
	var details operations.ForcedRevertDetails
	removedCount := 0
	skipped := 0
	var changes governance.FieldChanges
	var unlinkedArtists []string
	for _, l := range links {
		removed, err := revertLink(ctx, tx, original, s.Source, l.ObjectType, l.ObjectID, &details, &changes)
		if err != nil {
			return operations.Outcome{}, err
		}
		if restoredDecision && !removed && operations.FreshRedoID(ctx) == "" {
			return operations.Outcome{}, operations.Conflict("revert_conflict", i18n.T("此次核对建立的艺人对应已变化。", "The artist match created by this verification has changed."))
		}
		if removed {
			removedCount++
		} else if !operations.ForcedRevert(ctx) {
			skipped++
			continue
		}
		if removed && l.ObjectType == "artist" {
			unlinkedArtists = append(unlinkedArtists, l.ObjectID)
		}
		if !restoredDecision {
			if err := SuppressExternalLink(ctx, tx, l.ObjectType, l.ObjectID, s.Source, l.ExternalID, operationID, operations.ActorID(ctx)); err != nil {
				return operations.Outcome{}, err
			}
		}
	}
	if err := changes.Refresh(ctx, tx); err != nil {
		return operations.Outcome{}, err
	}
	if err := restorePreviousMatchResult(ctx, tx, original); err != nil {
		return operations.Outcome{}, err
	}
	if derived {
		if err := catalog.RefreshMatchCredits(ctx, tx, original.TargetID); err != nil {
			return operations.Outcome{}, err
		}
	}
	if err := refreshFieldArtistLinks(ctx, tx, []string{original.TargetID}, "", nil); err != nil {
		return operations.Outcome{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE curation_artist_credit_proposals SET status='stale' WHERE operation_id=$1 AND status='open'`, original.ID); err != nil {
		return operations.Outcome{}, err
	}
	if err := catalog.RefreshMergedArtistProfiles(ctx, tx, unlinkedArtists); err != nil {
		return operations.Outcome{}, err
	}
	out, err := externalOutcome(ctx, release, original.After, map[string]any{})
	if operations.ForcedRevert(ctx) {
		details.Superseded = removedCount == 0
		out.RevertDetails = details
		out.After = details
	}
	if skipped > 0 {
		out.After = map[string]int{"skipped_artist_links": skipped}
	}
	out.ResponseRevision = release.EditRevision()
	return out, err
}

func (externalLinkKind) Describe(ctx context.Context, q operations.Queryer, records []operations.Record) (map[string]operations.Description, error) {
	releaseIDs := make([]string, 0, len(records))
	for _, r := range records {
		releaseIDs = append(releaseIDs, r.TargetID)
	}
	infos, err := governance.LoadOperationReleases(ctx, q, releaseIDs)
	if err != nil {
		return nil, err
	}
	descriptions := make(map[string]operations.Description, len(records))
	// 一次读取整页仍在曲库里的对象，以对象的唯一键核对当前写入者。
	type object struct {
		Source string `json:"source"`
		LinkIntent
		Owner string `json:"owner"`
	}
	var objects []object
	for _, r := range records {
		var d operations.Description
		if info, ok := infos[r.TargetID]; ok {
			d.Release = &info
		}
		raw := r.After
		if r.Type == operations.TypeRevert {
			raw = r.Before
		}
		if s, err := readLinkState(raw); err == nil {
			// 历史记录的现有摘要格式只展示外部基本信息。
			s.External.Label, s.External.LocalDiscCount, s.External.LocalTrackCount = "", 0, 0
			change := externalLinkChanges{Kind: operations.TypeExternalLink, linkState: s}
			if r.Type == operations.TypeRevert {
				var result struct {
					Skipped int `json:"skipped_artist_links"`
				}
				if err := json.Unmarshal(r.After, &result); err == nil {
					change.SkippedArtistLinks = result.Skipped
				}
			}
			d.Changes = change
			if r.Type != operations.TypeRevert && r.RevertedByID == "" {
				if s.Split != nil {
					if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM release_match_credit_parts WHERE operation_id=$1)`, r.ID).Scan(&d.Revertible); err != nil {
						return nil, err
					}
					descriptions[r.ID] = d
					continue
				}
				for _, l := range s.Links {
					objects = append(objects, object{s.Source, l, r.ID})
				}
			}
		}
		descriptions[r.ID] = d
	}
	if len(objects) == 0 {
		return descriptions, nil
	}
	raw, err := json.Marshal(objects)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT o.owner::text,
		count(*) FILTER (WHERE o.object_type='artist' AND writer.operation_type='artist_link'),
		bool_and(COALESCE(l.operation_id=o.owner OR o.object_type='artist' AND writer.operation_type='artist_link',false))
 FROM jsonb_to_recordset($1::jsonb) AS o(source text,object_type text,object_id uuid,owner uuid)
 LEFT JOIN external_links l USING(source,object_type,object_id)
 LEFT JOIN operations writer ON writer.id=l.operation_id
 WHERE `+linkObjectExistsSQL+` GROUP BY o.owner`, raw)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var skipped int
		var revertible bool
		if err := rows.Scan(&id, &skipped, &revertible); err != nil {
			return nil, err
		}
		d := descriptions[id]
		d.Revertible = revertible
		change := d.Changes.(externalLinkChanges)
		change.SkippedArtistLinks = skipped
		d.Changes = change
		descriptions[id] = d
	}
	return descriptions, rows.Err()
}

func (externalLinkKind) PreviewRevert(ctx context.Context, q operations.Queryer, record operations.Record) ([]operations.PreviewChange, error) {
	s, err := readLinkState(record.After)
	if err != nil {
		return nil, err
	}
	if s.Split != nil {
		return []operations.PreviewChange{{Field: s.Split.Role, Before: s.Split.Credits, After: s.Split.LocalText}}, nil
	}
	links, err := presentLinks(ctx, q, s.Links)
	if err != nil {
		return nil, err
	}
	var artistIDs []string
	for _, l := range links {
		if l.ObjectType == "artist" {
			artistIDs = append(artistIDs, l.ObjectID)
		}
	}
	skipped := map[string]bool{}
	if len(artistIDs) > 0 {
		rows, err := q.QueryContext(ctx, `SELECT l.object_id::text FROM external_links l JOIN operations o ON o.id=l.operation_id
			WHERE l.object_type='artist' AND l.source=$1 AND l.object_id=ANY($2::uuid[]) AND o.operation_type='artist_link'`, s.Source, artistIDs)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			skipped[id] = true
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	changes := make([]operations.PreviewChange, 0, len(links))
	for _, l := range links {
		if l.ObjectType == "artist" && skipped[l.ObjectID] {
			continue
		}
		changes = append(changes, operations.PreviewChange{Field: l.key(), Before: externalIdentity{s.Source, l.ExternalID}, After: nil})
	}
	return changes, nil
}

// 仅恢复仍由本操作持有的来源结论，工作代次继续递增，让在途识别重新取证。
func restorePreviousMatchResult(ctx context.Context, tx *sql.Tx, original operations.Record) error {
	var before struct {
		Conflict   json.RawMessage `json:"previous_conflict"`
		Plugin     json.RawMessage `json:"previous_plugin_result"`
		FileDigest string          `json:"file_digest"`
	}
	if err := json.Unmarshal(original.Before, &before); err != nil {
		return err
	}
	if len(before.Plugin) > 0 {
		_, err := tx.ExecContext(ctx, `INSERT INTO curation_release_match_results
  SELECT p.* FROM jsonb_populate_record(NULL::curation_release_match_results,$1) p
  WHERE p.release_id=$2 AND curation_release_file_digest(p.release_id)=$3 AND NOT EXISTS
  (SELECT FROM external_links l WHERE l.object_type='release' AND l.object_id=p.release_id AND l.source=p.source)
  ON CONFLICT(release_id,source) DO NOTHING`, before.Plugin, original.TargetID, before.FileDigest)
		return err
	}
	if len(before.Conflict) == 0 {
		// 建立对应前没有结论，撤销后也不能留下“已匹配”。
		_, err := tx.ExecContext(ctx, `DELETE FROM curation_release_match_results
  WHERE release_id=$1 AND source='musicbrainz' AND match_operation_id=$2`, original.TargetID, original.ID)
		return err
	}
	_, err := tx.ExecContext(ctx, `WITH prior AS (SELECT * FROM jsonb_populate_record(NULL::curation_release_match_results,$3::jsonb->'match')),
 restored AS (
 UPDATE curation_release_match_results m SET status=p.status,checked_at=p.checked_at,reason=p.reason,conflicts=p.conflicts,
 snapshot_id=p.snapshot_id,candidates=p.candidates,selection=NULL,accepted_differences=p.accepted_differences,
 found_via_hint=p.found_via_hint,multiple_editions=p.multiple_editions,match_operation_id=NULL
 FROM prior p WHERE m.release_id=$1 AND m.source=p.source AND m.match_operation_id=$2 RETURNING m.release_id,m.status
 ) UPDATE curation_work_states s SET status=restored.status,generation=s.generation+1,result=p.result,
 input_digest=p.input_digest,file_digest=p.file_digest,identity_digest=p.identity_digest,gap_digest=p.gap_digest,
 local_rule_version=p.local_rule_version,match_rule_version=p.match_rule_version,requery_match_version=NULL,
 needs_work=true,retry_count=0,next_attempt_at=p.next_attempt_at,updated_at=now()
 FROM restored, jsonb_populate_record(NULL::curation_work_states,$3::jsonb->'work') p
 WHERE s.subject='release' AND s.target_id=restored.release_id`, original.TargetID, original.ID, before.Conflict)
	return err
}
