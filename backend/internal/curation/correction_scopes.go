package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
)

func fillMembers(item FillItem) []string {
	ids := make([]string, len(item.Releases))
	for i, r := range item.Releases {
		ids[i] = r.ID
	}
	return ids
}

func ProjectCorrectionScopes(ctx context.Context, tx *sql.Tx, ids []string, entries map[string]catalog.CurationEvidence) error {
	items, err := loadFillScopes(ctx, tx, ids, entries, nil)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(items))
	var digests []string
	for _, item := range items {
		keys = append(keys, item.ID)
		digests = append(digests, item.Digest)
	}
	// 范围删除或重领前记下实际拥有角色拆分的操作，同一事务撤下旧投影。
	rows, err := tx.QueryContext(ctx, `SELECT s.operation_id::text FROM curation_correction_scopes s
 WHERE (s.directory_key=ANY($2::text[]) OR s.release_ids && $1::uuid[])
 AND NOT EXISTS(SELECT FROM unnest($2::text[],$3::text[]) i(key,digest) WHERE (i.key,i.digest)=(s.directory_key,s.source_digest))
 AND EXISTS(SELECT FROM local_credit_parts p WHERE p.operation_id=s.operation_id AND p.role NOT IN ('release_artist','album_artist','track_artist'))`, ids, keys, digests)
	if err != nil {
		return err
	}
	owners, err := correctionIDs(rows)
	if err != nil {
		return err
	}
	if len(owners) > 0 {
		if err = governance.LockCatalogWrites(ctx, tx); err != nil {
			return err
		}
	}
	for _, item := range items {
		_, err = tx.ExecContext(ctx, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest) VALUES($1,$2,$3)
 ON CONFLICT(directory_key) DO UPDATE SET release_ids=excluded.release_ids,source_digest=excluded.source_digest,
 status='waiting',attempts=0,run_id=NULL,claimed_at=NULL,next_attempt_at=NULL,last_error=NULL,result='[]',finished_at=NULL,model=NULL,operation_id=NULL
 WHERE curation_correction_scopes.source_digest<>excluded.source_digest`, item.ID, fillMembers(item), item.Digest)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET release_ids=$2 WHERE directory_key=$1 AND release_ids<>$2`, item.ID, fillMembers(item))
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM curation_correction_scopes WHERE release_ids && $1::uuid[] AND NOT(directory_key=ANY($2::text[]))`, ids, keys)
	if err != nil {
		return err
	}
	return refreshCorrectionRoleOwners(ctx, tx, owners, "")
}

func correctionIDs(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func refreshCorrectionRoleOwners(ctx context.Context, tx *sql.Tx, owners []string, release string) error {
	owners = slices.DeleteFunc(owners, func(s string) bool { return s == "" })
	if len(owners) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT m.release_id::text FROM local_credit_parts p JOIN tracks t ON t.id=p.target_id
 JOIN media m ON m.id=t.medium_id JOIN curation_correction_values v ON (v.operation_id,v.track_id,v.field)=(p.operation_id,p.target_id,p.role)
 WHERE p.operation_id=ANY($1::uuid[]) AND p.role NOT IN ('release_artist','album_artist','track_artist')
 AND ($2='' OR v.release_id=nullif($2,'')::uuid) ORDER BY 1`, owners, release)
	if err != nil {
		return err
	}
	ids, err := correctionIDs(rows)
	if err != nil {
		return err
	}
	return catalog.RefreshRoleCredits(ctx, tx, ids)
}

type CorrectionClaim struct {
	Key, Digest string
	Releases    []string
}

func (w *Writer) ReadyCorrections(ctx context.Context, now time.Time, occupied []string) ([]CorrectionClaim, error) {
	rows, err := w.db.QueryContext(ctx, `SELECT directory_key,source_digest,to_json(release_ids) FROM curation_correction_scopes
 WHERE status='waiting' AND (SELECT correction_pause IS NULL FROM curation_model_state WHERE id) AND (next_attempt_at IS NULL OR next_attempt_at<=$1) AND NOT EXISTS(
 SELECT FROM unnest(release_ids) member(id) WHERE 'release/'||id::text=ANY($2::text[]) OR NOT EXISTS(SELECT FROM curation_stable_releases s WHERE s.id=member.id))
 ORDER BY next_attempt_at NULLS FIRST,directory_key LIMIT 8`, now, occupied)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CorrectionClaim
	for rows.Next() {
		var c CorrectionClaim
		var raw []byte
		if err = rows.Scan(&c.Key, &c.Digest, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &c.Releases); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (w *Writer) ClaimCorrections(ctx context.Context, run string, claims []CorrectionClaim) ([]FillItem, error) {
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var out []FillItem
	for _, c := range claims {
		items, err := loadFillScopes(ctx, tx, c.Releases, nil, nil)
		if err != nil {
			return nil, err
		}
		idx := slices.IndexFunc(items, func(i FillItem) bool { return i.ID == c.Key && i.Digest == c.Digest })
		if idx < 0 {
			if err = ProjectCorrectionScopes(ctx, tx, c.Releases, nil); err != nil {
				return nil, err
			}
			continue
		}
		var key string
		err = tx.QueryRowContext(ctx, `UPDATE curation_correction_scopes SET status='in_progress',run_id=$3,claimed_at=now() WHERE directory_key=$1 AND source_digest=$2 AND status='waiting' RETURNING directory_key`, c.Key, c.Digest, run).Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, items[idx])
	}
	return out, tx.Commit()
}

func (w *Writer) ReleaseCorrections(ctx context.Context, run string) error {
	_, err := w.db.ExecContext(ctx, `UPDATE curation_correction_scopes SET status='waiting',run_id=NULL,claimed_at=NULL WHERE run_id=$1`, run)
	return err
}

func (w *Writer) FailCorrection(ctx context.Context, run, key, reason string, now time.Time) error {
	_, err := w.db.ExecContext(ctx, `UPDATE curation_correction_scopes SET run_id=NULL,claimed_at=NULL,last_error=$3,attempts=attempts+1,
 status=CASE WHEN attempts>=2 OR $3='request_budget' THEN 'shelved' ELSE 'waiting' END,
 next_attempt_at=CASE WHEN attempts<2 AND $3<>'request_budget' THEN $4::timestamptz+(attempts+1)*interval '5 seconds' END
 WHERE directory_key=$1 AND run_id=$2`, key, run, reason, now)
	return err
}
