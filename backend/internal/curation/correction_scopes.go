package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
)

const correctionOwned = `v.field<>'group' AND v.withdrawn_by IS NULL AND EXISTS(SELECT FROM curation_correction_scopes s
 WHERE (s.directory_key,s.operation_id,s.source_digest)=(v.directory_key,v.operation_id,v.source_digest)
 AND v.release_id=ANY(s.release_ids))`

const correctionRedoPending = `status='done' AND redo_requested_at IS NOT NULL`
const correctionReady = `run_id IS NULL AND (status='waiting' OR (` + correctionRedoPending + `))`
const releaseCorrectionClaims = `UPDATE curation_correction_scopes
 SET status=CASE WHEN status='in_progress' THEN 'waiting' ELSE status END,run_id=NULL,claimed_at=NULL`

func fillMembers(item FillItem) []string {
	ids := make([]string, len(item.Releases))
	for i, r := range item.Releases {
		ids[i] = r.ID
	}
	return ids
}

func ProjectCorrectionScopes(ctx context.Context, tx *sql.Tx, ids []string, entries map[string]catalog.CurationEvidence) error {
	// 页投影传入同一可重复读快照中的证据。单独投影在目录写锁内重读，兼容读已提交事务。
	if entries == nil {
		if err := governance.LockCatalogWrites(ctx, tx); err != nil {
			return err
		}
	}
	items, err := loadFillScopes(ctx, tx, ids, entries, nil)
	if err != nil {
		return err
	}
	return projectCorrectionItems(ctx, tx, ids, entries, items)
}

func projectCorrectionItems(ctx context.Context, tx *sql.Tx, ids []string, entries map[string]catalog.CurationEvidence, items []FillItem) error {
	keys := make([]string, 0, len(items))
	type scopeState struct {
		Digest  string   `json:"digest"`
		Members []string `json:"members"`
	}
	current := make(map[string]scopeState, len(items))
	for _, item := range items {
		keys = append(keys, item.ID)
		current[item.ID] = scopeState{item.Digest, fillMembers(item)}
	}
	state, err := json.Marshal(current)
	if err != nil {
		return err
	}
	// 同时比较新目录和已移出的旧目录，未变化的范围不参与写入或加锁。
	rows, err := tx.QueryContext(ctx, `WITH stored AS (
 SELECT directory_key,source_digest,release_ids,operation_id FROM curation_correction_scopes
 WHERE directory_key=ANY($2::text[]) OR release_ids && $1::uuid[])
 SELECT coalesce(s.directory_key,w.key),coalesce(to_json(s.release_ids),'[]'),
 CASE WHEN EXISTS(SELECT FROM curation_correction_values v WHERE v.operation_id=s.operation_id AND v.withdrawn_by IS NULL)
      THEN s.operation_id::text ELSE '' END
 FROM stored s FULL JOIN jsonb_each($3::jsonb) w ON w.key=s.directory_key
 WHERE w.value IS DISTINCT FROM jsonb_build_object('digest',s.source_digest,'members',s.release_ids)
 ORDER BY coalesce(s.directory_key,w.key) COLLATE "C"`, ids, keys, state)
	if err != nil {
		return err
	}
	defer rows.Close()
	var changes, owners []string
	changed := map[string]bool{}
	for rows.Next() {
		var key, owner string
		var raw []byte
		if err := rows.Scan(&key, &raw, &owner); err != nil {
			return err
		}
		var members []string
		if err := json.Unmarshal(raw, &members); err != nil {
			return err
		}
		for _, id := range members {
			changed[id] = true
		}
		changes = append(changes, key)
		if owner != "" {
			owners = append(owners, owner)
		}
	}
	if err := rows.Err(); err != nil || len(changes) == 0 {
		return err
	}
	if err := governance.LockCatalogWrites(ctx, tx); err != nil {
		return err
	}
	var clueIDs []string
	var before map[string]catalog.CurationEvidence
	if len(owners) > 0 {
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT release_id::text FROM curation_correction_values
 WHERE operation_id=ANY($1::uuid[]) AND withdrawn_by IS NULL`, owners)
		if err != nil {
			return err
		}
		clueIDs, err = correctionIDs(rows)
		if err != nil {
			return err
		}
		var missing []string
		for _, id := range clueIDs {
			if _, ok := entries[id]; !ok {
				missing = append(missing, id)
			}
		}
		before, err = catalog.LoadCurationEvidence(ctx, tx, missing)
		if err != nil {
			return err
		}
	}
	if before != nil {
		maps.Copy(before, entries)
	}
	for _, key := range changes {
		item, exists := current[key]
		if !exists {
			if _, err := tx.ExecContext(ctx, `DELETE FROM curation_correction_scopes WHERE directory_key=$1`, key); err != nil {
				return err
			}
			continue
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,verify_version) VALUES($1,$2,$3,$4)
 ON CONFLICT(directory_key) DO UPDATE SET release_ids=excluded.release_ids,source_digest=excluded.source_digest,
 verify_version=excluded.verify_version,status='waiting',attempts=0,run_id=NULL,claimed_at=NULL,next_attempt_at=NULL,last_error=NULL,result='[]',finished_at=NULL,model=NULL,operation_id=NULL,redo_requested_at=NULL
 WHERE curation_correction_scopes.source_digest<>excluded.source_digest`, key, item.Members, item.Digest, FillVerifyVersion)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET release_ids=$2 WHERE directory_key=$1 AND release_ids<>$2`, key, item.Members)
		if err != nil {
			return err
		}
	}
	if err := refreshCorrectionFields(ctx, tx, owners, slices.Sorted(maps.Keys(changed))); err != nil {
		return err
	}
	if len(clueIDs) == 0 {
		return nil
	}
	after, err := catalog.LoadCurationEvidence(ctx, tx, clueIDs)
	if err != nil {
		return err
	}
	for id, fresh := range after {
		if _, ok := entries[id]; ok {
			entries[id] = fresh
		}
	}
	return requeueCorrectionChanges(ctx, tx, before, after)
}

// PruneCorrectionScopes 在最后一个成员也已不可见时撤下该范围和依赖它的操作。
func (w *Writer) PruneCorrectionScopes(ctx context.Context) error {
	const obsolete = `NOT EXISTS(SELECT FROM curation_eligible_releases WHERE id=ANY(release_ids))`
	var pending bool
	if err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_correction_scopes WHERE `+obsolete+`)`).Scan(&pending); err != nil || !pending {
		return err
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := governance.LockCatalogWrites(ctx, tx); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `DELETE FROM curation_correction_scopes WHERE `+obsolete+` RETURNING coalesce(operation_id::text,''),to_json(release_ids)`)
	if err != nil {
		return err
	}
	var owners, changed []string
	defer rows.Close()
	for rows.Next() {
		var owner string
		var raw []byte
		var members []string
		if err := rows.Scan(&owner, &raw); err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &members); err != nil {
			return err
		}
		owners = append(owners, owner)
		changed = append(changed, members...)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := refreshCorrectionFields(ctx, tx, owners, changed); err != nil {
		return err
	}
	return tx.Commit()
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

// 范围换轮或撤销后，旧操作涉及的发行和曲目也需要重算。
func correctionFieldOwners(ctx context.Context, tx *sql.Tx, owners []string) (governance.FieldChanges, error) {
	var changes governance.FieldChanges
	owners = slices.DeleteFunc(owners, func(id string) bool { return id == "" })
	if len(owners) == 0 {
		return changes, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT release_id,coalesce(track_id::text,''),field
    FROM curation_correction_values WHERE operation_id=ANY($1::uuid[]) AND withdrawn_by IS NULL`, owners)
	if err != nil {
		return changes, err
	}
	defer rows.Close()
	for rows.Next() {
		var release, track, field string
		if err := rows.Scan(&release, &track, &field); err != nil {
			return changes, err
		}
		if IsRoleCreditField(field) {
			field = "role_credits"
		}
		changes.Add(release, track, field)
	}
	return changes, rows.Err()
}

func refreshCorrectionFields(ctx context.Context, tx *sql.Tx, owners, releases []string) error {
	changes, err := correctionFieldOwners(ctx, tx, owners)
	if err != nil {
		return err
	}
	changes.Releases = append(changes.Releases, releases...)
	return publishCorrectionFields(ctx, tx, changes)
}

func publishCorrectionFields(ctx context.Context, tx *sql.Tx, changes governance.FieldChanges) error {
	if err := changes.Refresh(ctx, tx); err != nil {
		return err
	}
	if len(changes.ArtistReleases) == 0 {
		return nil
	}
	return refreshFieldArtistLinks(ctx, tx, changes.ArtistReleases, "", nil)
}

type CorrectionClaim struct {
	Key, Digest string
	Releases    []string
}

func (w *Writer) ReadyCorrections(ctx context.Context, now time.Time, occupied []string) ([]CorrectionClaim, error) {
	rows, err := w.db.QueryContext(ctx, `SELECT directory_key,source_digest,to_json(release_ids) FROM curation_correction_scopes
 WHERE `+correctionReady+` AND (SELECT correction_pause IS NULL FROM curation_model_state WHERE id) AND (next_attempt_at IS NULL OR next_attempt_at<=$1) AND NOT EXISTS(
 SELECT FROM unnest(release_ids) member(id) WHERE 'release/'||id::text=ANY($2::text[]) OR NOT EXISTS(SELECT FROM curation_stable_releases s WHERE s.id=member.id))
 ORDER BY (status='done'),next_attempt_at NULLS FIRST,directory_key LIMIT 8`, now, occupied)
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
	var out []FillItem
	for _, claim := range claims {
		item, err := w.claimCorrection(ctx, run, claim)
		if err != nil {
			if len(out) > 0 || item != nil {
				err = errors.Join(err, w.ReleaseCorrections(context.WithoutCancel(ctx), run))
			}
			return nil, err
		}
		if item != nil {
			out = append(out, *item)
		}
	}
	return out, nil
}

func (w *Writer) claimCorrection(ctx context.Context, run string, c CorrectionClaim) (*FillItem, error) {
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// 先等目录写入提交，再取证和领取，避免用等待前的旧快照更新范围。
	if err := governance.LockCatalogWrites(ctx, tx); err != nil {
		return nil, err
	}
	items, err := loadFillScopes(ctx, tx, c.Releases, nil, nil)
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(items, func(i FillItem) bool { return i.ID == c.Key && i.Digest == c.Digest })
	if idx < 0 {
		if err = projectCorrectionItems(ctx, tx, c.Releases, nil, items); err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}
	var key string
	err = tx.QueryRowContext(ctx, `WITH claimed_waiting AS (
 UPDATE curation_correction_scopes SET status='in_progress',run_id=$3,claimed_at=now()
 WHERE directory_key=$1 AND source_digest=$2 AND status='waiting' RETURNING directory_key
), claimed_redo AS (
 UPDATE curation_correction_scopes SET run_id=$3,claimed_at=now()
 WHERE directory_key=$1 AND source_digest=$2 AND run_id IS NULL AND `+correctionRedoPending+` RETURNING directory_key
)
 SELECT directory_key FROM claimed_waiting UNION ALL SELECT directory_key FROM claimed_redo`, c.Key, c.Digest, run).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	items[idx].Previous, err = previousCorrection(ctx, tx, items[idx])
	if err != nil {
		return nil, err
	}
	return &items[idx], tx.Commit()
}

func previousCorrection(ctx context.Context, tx *sql.Tx, item FillItem) (map[FillSlot][]FillCheck, error) {
	var raw []byte
	var owner string
	err := tx.QueryRowContext(ctx, `SELECT result,coalesce(operation_id::text,'') FROM curation_correction_scopes WHERE directory_key=$1`, item.ID).Scan(&raw, &owner)
	if err != nil || owner == "" {
		return nil, err
	}
	var checks []FillCheck
	if err := json.Unmarshal(raw, &checks); err != nil {
		return nil, err
	}
	values, err := readCorrectionSlots(ctx, tx, item, owner, false)
	if err != nil {
		return nil, err
	}
	out := map[FillSlot][]FillCheck{}
	for _, c := range checks {
		if !c.Accepted && !c.Unverified {
			continue
		}
		if fillFormatError(c.Reason) && !c.Source.Valid() {
			c.Source.DecodeError = c.Reason
		}
		key := item.Slot(c.FillField)
		for _, v := range values[key] {
			if c.Field != v.field || c.Field == "genre" && c.Value != v.value {
				continue
			}
			if c.Unverified {
				for i := range v.reviewBasis {
					b := &v.reviewBasis[i]
					if b.Value == c.Value {
						c.reviewBasis = b
						break
					}
				}
			}
			if fillArtist(c.Field) && v.split != nil && len(out[key]) == 0 {
				c.Parts, c.Joins = v.split.Parts, v.split.Joins
			}
			out[key] = append(out[key], c)
			break
		}
	}
	return out, nil
}

func (w *Writer) ReleaseCorrections(ctx context.Context, run string) error {
	return w.releaseCorrectionRuns(ctx, "run_id=$1", run)
}

func (w *Writer) RecoverCorrections(ctx context.Context) error {
	return w.releaseCorrectionRuns(ctx, "run_id IS NOT NULL")
}

func (w *Writer) releaseCorrectionRuns(ctx context.Context, predicate string, args ...any) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := governance.LockCatalogWrites(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, releaseCorrectionClaims+" WHERE "+predicate, args...); err != nil {
		return err
	}
	return tx.Commit()
}

func (w *Writer) FailCorrection(ctx context.Context, run, key, reason string, now time.Time) error {
	_, err := w.db.ExecContext(ctx, `UPDATE curation_correction_scopes SET run_id=NULL,claimed_at=NULL,last_error=$3,attempts=attempts+1,
 status=CASE WHEN status='done' THEN 'done' WHEN attempts>=2 OR $3='request_budget' THEN 'shelved' ELSE 'waiting' END,
 redo_requested_at=CASE WHEN attempts<2 THEN redo_requested_at END,
 next_attempt_at=CASE WHEN attempts<2 AND (status='done' OR $3<>'request_budget') THEN $4::timestamptz+(attempts+1)*interval '5 seconds' END
 WHERE directory_key=$1 AND run_id=$2`, key, run, reason, now)
	return err
}
