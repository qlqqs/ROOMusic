package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
)

// 同一份证据在一次清扫后可重新产生决定，清扫事务提交前仍沿用上一次的命名空间。
type freshSweepNamespace string

func loadFreshSweepNamespace(ctx context.Context, tx *sql.Tx) (freshSweepNamespace, error) {
	var ns freshSweepNamespace
	err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT id::text FROM curation_redo_runs
 WHERE reset ? 'swept_through' ORDER BY started_at DESC,id DESC LIMIT 1),'')`).Scan(&ns)
	return ns, err
}

func (ns freshSweepNamespace) key(id string) string {
	if ns == "" {
		return id
	}
	return DerivedKey(string(ns), id)
}

// 扫描本身可能把多个版本放在同一组。只有发生过归组或认领的发行需要从最早的前态找回原组。
const initialRedoGroups = `CREATE TEMP TABLE redo_initial_groups ON COMMIT DROP AS
 WITH history AS (
 SELECT o.target_id release_id,(o.before_state->>'group_id')::uuid group_id,o.created_at,o.id
 FROM operations o WHERE o.operation_type='release_group_change' AND o.created_at<=$1
 UNION ALL
 SELECT (side->>'release_id')::uuid,(side->>'group_id')::uuid,o.created_at,o.id
 FROM operations o CROSS JOIN LATERAL (VALUES (o.before_state->'source'),(o.before_state->'target')) sides(side)
 WHERE o.operation_type='release_claim' AND o.created_at<=$1)
 SELECT DISTINCT ON (h.release_id) h.release_id,h.group_id FROM history h JOIN releases r ON r.id=h.release_id
 WHERE h.group_id IS NOT NULL ORDER BY h.release_id,h.created_at,h.id`

func (r *RedoRunner) sweepFreshRedo(ctx context.Context, tx *sql.Tx, row *redoRow) error {
	if err := governance.LockCatalogWrites(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, initialRedoGroups, row.stamp); err != nil {
		return err
	}
	// 清扫会删除归组与合并关系，清理前先取出涉及的根。
	var raw []byte
	if err := tx.QueryRowContext(ctx, `WITH roots(id) AS (
		SELECT root_id FROM local_model_groupings UNION
		SELECT r.source_root_id FROM releases r JOIN release_merges x ON r.id IN (x.source_release_id,x.target_release_id) UNION
		SELECT t.source_root_id FROM release_merges x JOIN media m ON m.release_id=x.target_release_id JOIN tracks t ON t.medium_id=m.id UNION
		SELECT r.source_root_id FROM redo_initial_groups g JOIN releases r ON r.id=g.release_id)
		SELECT to_json(ARRAY(SELECT id FROM roots WHERE id IS NOT NULL))`).Scan(&raw); err != nil {
		return err
	}
	var roots []string
	if err := json.Unmarshal(raw, &roots); err != nil {
		return err
	}
	if err := ingest.InvalidateDirectoryStates(ctx, tx, ingest.DirectoryStateScope{WholeRoots: roots}); err != nil {
		return err
	}
	for _, stmt := range []string{
		`UPDATE release_groups SET default_release_id=NULL WHERE default_release_id IS NOT NULL`,
		`INSERT INTO release_groups(id) SELECT DISTINCT group_id FROM redo_initial_groups ON CONFLICT DO NOTHING`,
		`UPDATE releases r SET group_id=g.group_id FROM redo_initial_groups g WHERE g.release_id=r.id AND r.group_id<>g.group_id`,
		`UPDATE media SET release_id=origin_release_id,position=origin_position,origin_release_id=NULL,origin_position=NULL WHERE origin_release_id IS NOT NULL`,
		`UPDATE curation_description_model_queue SET state='idle',actor_id=NULL,started_at=NULL,stopped_at=NULL,stop_reason=NULL,run_tool_calls=0,run_tokens=0 WHERE id`,
		`UPDATE curation_artist_web_queue SET state='idle',actor_id=NULL,started_at=NULL,stopped_at=NULL WHERE id`,
		// 声纹任务按当前抽样曲目和发行代次投影，自身不产生操作回执。
		`DELETE FROM curation_work_states WHERE subject='fingerprint'`,
		// 程序按目标和代次派生操作键。保留行以越过清扫前已提交的步骤，再由投影登记当前缺口。
		`UPDATE curation_work_states SET status='pending',generation=generation+1,attempts=0,
 result='{}',input_digest='',identity_digest=NULL,gap_digest=NULL,file_digest=NULL,
 local_rule_version=NULL,match_rule_version=NULL,requery_match_version=NULL,album_type_version=0,
 retry_count=0,next_attempt_at=NULL,manual_requested_at=NULL,redo_requested_at=NULL,patrol_revision=0,
 queue_release_id=NULL,queue_class=NULL,queue_has_id=false,queue_gap=NULL,queue_artist_unlinked=false,
 queue_added_at=NULL,queue_identity=NULL,needs_work=true,updated_at=now()`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}

	// 先清理依赖操作记录的业务表，再删除旧操作。
	for _, table := range []string{
		"curation_verification_decisions", "curation_model_exceptions", "curation_artist_credit_proposals",
		"curation_match_names", "curation_pending_items", "curation_artist_negative_pairs",
		"curation_match_dismissals", "curation_release_match_results", "curation_suppressions", "artist_candidate_ignores",
		"release_match_credit_parts", "local_credit_parts", "external_links",
		"curation_correction_values", "curation_correction_scopes", "release_unscoped_model_values", "track_unscoped_model_values",
		"release_external_values", "track_external_values", "release_corrections", "track_corrections",
		"artist_assignment_overrides", "artist_name_bindings", "artist_manual_aliases", "artist_overrides",
		"release_external_descriptions", "release_manual_descriptions",
		"release_external_artworks", "track_external_lyrics", "artist_external_artworks", "artist_external_bios",
		"artist_manual_artworks", "artist_manual_bios", "artwork_retained", "release_issue_reviews",
		"local_model_groupings", "release_merges", "curation_album_type_groups", "curation_patrol_inputs", "curation_patrol_names",
	} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return fmt.Errorf("清理 %s: %w", table, err)
		}
	}
	if _, err := tx.ExecContext(ctx, "SELECT curation_prune_swept_operations($1)", row.stamp); err != nil {
		return fmt.Errorf("删除全库重做前的操作记录: %w", err)
	}
	return governance.RefreshFreshRedoCatalog(ctx, tx)
}
