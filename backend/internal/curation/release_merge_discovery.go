package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// DiscoverReleaseMerges 与扫描、并入事务共用目录写锁，避免并发匹配把两个方向分别入队。
func (w *Writer) DiscoverReleaseMerges(ctx context.Context, external string, version int16) error {
	if scope := w.matchTransaction; scope != nil {
		return w.discoverReleaseMerges(ctx, scope.tx, external, version)
	}
	return w.refreshMergePairs(ctx, external, version, false)
}

type mergeInputs struct {
	revision int64
	items    string
}

// 项的行版本覆盖领取、解决、续排；目录版本覆盖成员、对应、结构和证据。
func readMergeInputs(ctx context.Context, tx *sql.Tx, external string) (mergeInputs, error) {
	var m mergeInputs
	err := tx.QueryRowContext(ctx, `SELECT catalog+indexes+merge_inputs,
 coalesce((SELECT string_agg(id::text || ':' || xmin::text,',' ORDER BY id)
 FROM curation_pending_items WHERE kind='release_merge' AND merge_external_id=$1),'')
 FROM catalog_read_versions WHERE id`, external).Scan(&m.revision, &m.items)
	return m, err
}

func (w *Writer) refreshMergePairs(ctx context.Context, external string, version int16, patrol bool) error {
	for {
		read, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			return err
		}
		before, err := readMergeInputs(ctx, read, external)
		var unchanged bool
		if err == nil && patrol {
			err = read.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_merge_patrol
 WHERE external_id=$1 AND revision=$2 AND item_versions=$3 AND rule_version=$4)`, external, before.revision, before.items, version).Scan(&unchanged)
		}
		if err != nil || unchanged {
			read.Rollback()
			return err
		}
		pairs, err := w.previewMergePairs(ctx, read, external)
		var plan string
		if err == nil {
			var configured bool
			configured, err = MatchModelConfigured(ctx, read)
			digests := []string{strconv.FormatBool(configured)}
			for _, p := range pairs {
				digests = append(digests, p.inputDigest())
			}
			plan = operations.Fingerprint(digests)
		}
		read.Rollback()
		if err != nil {
			return err
		}
		if len(pairs) == 0 && before.items == "" {
			return nil
		}
		// 其他组的写入可能推进目录版本，本组预览与待定项均未变化时只更新巡检标记。
		if patrol {
			result, err := w.db.ExecContext(ctx, `UPDATE curation_merge_patrol SET revision=$2
 WHERE external_id=$1 AND revision<=$2 AND item_versions=$3 AND rule_version=$4 AND plan_digest=$5`, external, before.revision, before.items, version, plan)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil || n != 0 {
				return err
			}
		}
		retry, err := w.commitMergePreview(ctx, external, version, before, pairs, plan)
		if err != nil || !retry {
			return err
		}
	}
}

func (w *Writer) commitMergePreview(ctx context.Context, external string, version int16, before mergeInputs, pairs []ReleaseMergeEvidence, plan string) (bool, error) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err = governance.LockCatalogWrites(ctx, tx); err != nil {
		return false, err
	}
	fresh, err := readMergeInputs(ctx, tx, external)
	if err != nil {
		return false, err
	}
	if fresh != before {
		return true, nil
	}
	if err = w.saveMergePairs(ctx, tx, external, version, pairs); err != nil {
		return false, err
	}
	after, err := readMergeInputs(ctx, tx, external)
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO curation_merge_patrol(external_id,revision,item_versions,rule_version,plan_digest)
 VALUES ($1,$2,$3,$4,$5) ON CONFLICT(external_id) DO UPDATE SET revision=excluded.revision,
 item_versions=excluded.item_versions,rule_version=excluded.rule_version,plan_digest=excluded.plan_digest`, external, before.revision, after.items, version, plan)
	if err != nil {
		return false, err
	}
	return false, tx.Commit()
}

func orderedMergeReleases(ctx context.Context, tx *sql.Tx, ids []string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id FROM releases r CROSS JOIN LATERAL (
 SELECT t.disc_number,t.position FROM tracks t JOIN media m ON m.id=t.medium_id
 WHERE m.release_id=r.id AND t.source_status='present' ORDER BY t.disc_number,t.position LIMIT 1) first
 WHERE r.id=ANY($1::uuid[]) AND NOT EXISTS(SELECT 1 FROM release_merges rm WHERE rm.source_release_id=r.id)
 ORDER BY first.disc_number,first.position,r.created_at,r.id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ordered []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ordered = append(ordered, id)
	}
	return ordered, rows.Err()
}

func (w *Writer) discoverReleaseMerges(ctx context.Context, tx *sql.Tx, external string, version int16) error {
	pairs, err := w.previewMergePairs(ctx, tx, external)
	if err != nil {
		return err
	}
	return w.saveMergePairs(ctx, tx, external, version, pairs)
}

func (w *Writer) previewMergePairs(ctx context.Context, tx *sql.Tx, external string) ([]ReleaseMergeEvidence, error) {
	ids, err := ObjectsLinkedTo(ctx, tx, "musicbrainz", "release", external)
	if err != nil {
		return nil, err
	}
	var ordered []string
	if len(ids) > 1 {
		ordered, err = orderedMergeReleases(ctx, tx, ids)
	}
	if err != nil {
		return nil, err
	}
	entries, err := catalog.LoadCurationEvidence(ctx, tx, ordered, w.ArtworkExists)
	if err != nil {
		return nil, err
	}
	members, err := releaseMergeMembers(ctx, tx, ordered, entries)
	if err != nil {
		return nil, err
	}
	ordered = slices.DeleteFunc(ordered, func(id string) bool { return members[id].OperationID == "" || members[id].RecordingCount == 0 })
	var pairs []ReleaseMergeEvidence
	for i := 0; i+1 < len(ordered) && len(pairs) == 0; i++ {
		for _, id := range ordered[i+1:] {
			p := mergePair(members[ordered[i]], members[id])
			// 记下建议、答不并或拿不准的一对都已有结论，跳过它才能问下一对；程序换下的（superseded）不算。
			var finished bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_pending_items WHERE target_type='release'
    AND target_id=$1 AND kind='release_merge' AND resolution IN ('suggestion_recorded','kept','undetermined') AND input_digest=$2)`, p.Target.ReleaseID, p.inputDigest()).Scan(&finished)
			if err != nil {
				return nil, err
			}
			if finished {
				continue
			}
			err = p.check(ctx, tx)
			if err == nil {
				_, err = governance.NewStore(tx).PreviewReleaseMerge(ctx, p.Target.ReleaseID, id)
			}
			if skipMergePair(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			pairs = append(pairs, p)
		}
	}
	return pairs, nil
}

func (w *Writer) saveMergePairs(ctx context.Context, tx *sql.Tx, external string, version int16, pairs []ReleaseMergeEvidence) error {
	var err error
	// 已结束项留下续排标志，重启或人工并入后同样可以推进下一对。
	if _, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET evidence=evidence-'queued'
 WHERE kind='release_merge' AND status='resolved' AND merge_external_id=$1 AND merge_queued`, external); err != nil {
		return err
	}
	var target string
	if len(pairs) > 0 {
		target = pairs[0].Target.ReleaseID
	}
	if _, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution='superseded',resolved_at=now(),updated_at=now(),evidence=evidence-'queued'
 WHERE kind='release_merge' AND status<>'resolved' AND merge_external_id=$1 AND target_id::text<>$2`, external, target); err != nil {
		return err
	}
	if len(pairs) == 0 {
		return nil
	}
	configured, err := MatchModelConfigured(ctx, tx)
	if err != nil {
		return err
	}
	if !configured {
		return nil
	}
	item, err := scanPending(tx.QueryRowContext(ctx, `SELECT `+pendingColumns(ctx)+` FROM curation_pending_items WHERE kind='release_merge' AND target_id=$1 AND status<>'resolved' FOR UPDATE`, target))
	existing := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	next := pairs[0]
	if existing {
		candidate, err := ReleaseMergeCandidate(item)
		if err != nil {
			return err
		}
		for _, p := range pairs {
			if p.Source.ReleaseID == candidate.ReleaseID {
				next = p
				break
			}
		}
		if item.InputDigest == next.inputDigest() {
			if len(pairs) > 1 {
				_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET evidence=evidence || '{"queued":true}'::jsonb WHERE id=$1 AND NOT evidence ? 'queued'`, item.ID)
			}
			return err
		}
		// 保持已领取项及例外的候选不变，旧摘要的项结束后用新 ID 建项。
		if _, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved',resolution='superseded',resolved_at=now(),updated_at=now(),evidence=evidence-'queued' WHERE id=$1`, item.ID); err != nil {
			return err
		}
	}
	evidence := map[string]any{"external_id": external, "target": next.Target, "source": next.Source}
	if len(pairs) > 1 {
		evidence["queued"] = true
	}
	raw, err := json.Marshal(evidence)
	if err != nil {
		return err
	}
	candidates, err := json.Marshal([]MergeCandidate{next.Source.MergeCandidate})
	if err != nil {
		return err
	}
	return UpsertPendingItem(ctx, tx, PendingItem{TargetID: target, Kind: "release_merge", RuleVersion: version, InputDigest: next.inputDigest(), Evidence: raw, Candidates: candidates, Conflicts: json.RawMessage(`["same_external_release"]`)})
}

func (w *Writer) AdvanceReleaseMergeQueues(ctx context.Context, version int16) error {
	rows, err := w.db.QueryContext(ctx, `WITH groups AS (
 SELECT merge_external_id AS external_id,string_agg(id::text || ':' || xmin::text,',' ORDER BY id) AS items
 FROM curation_pending_items WHERE kind='release_merge' AND merge_external_id IS NOT NULL GROUP BY merge_external_id
 HAVING bool_or(status<>'resolved' OR merge_queued))
 SELECT g.external_id FROM groups g CROSS JOIN catalog_read_versions v WHERE NOT EXISTS(
 SELECT FROM curation_merge_patrol p WHERE p.external_id=g.external_id AND p.rule_version=$1 AND
 p.revision=v.catalog+v.indexes+v.merge_inputs AND p.item_versions=g.items) ORDER BY 1`, version)
	if err != nil {
		return err
	}
	var ids []string
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := w.refreshMergePairs(ctx, id, version, true); err != nil {
			return err
		}
	}
	return nil
}

type EditionAction struct {
	Merge                  *governance.ReleaseMergePreview
	JoinRelease, JoinGroup string
}

// ProgramMergePreview 取两个仍生效的版本对应，先核对目录预览，再交写入事务复核。
func (w *Writer) ProgramMergePreview(ctx context.Context, release sources.Release) (*EditionAction, error) {
	if scope := w.matchTransaction; scope != nil {
		return w.programMergePreview(ctx, scope.tx, release)
	}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	action, err := w.programMergePreview(ctx, tx, release)
	if err != nil {
		return nil, err
	}
	return action, tx.Commit()
}

func (w *Writer) programMergePreview(ctx context.Context, tx *sql.Tx, release sources.Release) (*EditionAction, error) {
	ids, err := ObjectsLinkedTo(ctx, tx, "musicbrainz", "release", release.ID)
	if err != nil || len(ids) < 2 {
		return nil, err
	}
	ids, err = orderedMergeReleases(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	entries, err := catalog.LoadCurationEvidence(ctx, tx, ids, w.ArtworkExists)
	if err != nil {
		return nil, err
	}
	members, err := releaseMergeMembers(ctx, tx, ids, entries)
	if err != nil {
		return nil, err
	}
	for i, a := range ids {
		for _, b := range ids[i+1:] {
			pair := mergePair(members[a], members[b])
			if pair.RecordingsOverlap && pair.Target.OperationID != "" && pair.Source.OperationID != "" && entries[a].GroupID != entries[b].GroupID {
				if err := pair.checkStructure(ctx, tx); err != nil {
					if skipMergePair(err) {
						continue
					}
					return nil, err
				}
				for _, sides := range [][2]string{{a, b}, {b, a}} {
					to, from := entries[sides[0]], entries[sides[1]]
					if release.Group.ID != "" && to.GroupExternalID == release.Group.ID && from.ExternalGroupID == release.Group.ID {
						return &EditionAction{JoinRelease: from.ID, JoinGroup: to.GroupID}, nil
					}
				}
				continue
			}
			if err := pair.check(ctx, tx); err != nil {
				if skipMergePair(err) {
					continue
				}
				return nil, err
			}
			preview, err := governance.NewStore(tx).PreviewReleaseMerge(ctx, a, b)
			if skipMergePair(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if coversEdition(release, preview, entries) {
				return &EditionAction{Merge: &preview}, nil
			}
		}
	}
	return nil, nil
}
