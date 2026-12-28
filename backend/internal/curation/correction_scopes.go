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

// verify_version=0 只表示文字变了、旧答案还没复核，复核完才能领取：否则重做的结果与旧值相同时只沿用旧操作，值的摘要不更新，一直不显示。
const correctionReady = `run_id IS NULL AND verify_version>0 AND (status='waiting' OR (` + correctionRedoPending + `))`

// 还欠不欠一次提问由状态和 redo_requested_at 表示，文字变化不改变它：做完的仍是做完，没做完的回到等待、从零计次，请求时间照旧。
// 原地换摘要和换编号都用这两段，asked 是决定状态的那一行。
const correctionStatusAfterChange = `CASE WHEN asked.status='done' THEN 'done' ELSE 'waiting' END`
const correctionAttemptsAfterChange = `CASE WHEN asked.status='done' THEN asked.attempts ELSE 0 END`

const releaseCorrectionClaims = `UPDATE curation_correction_scopes
 SET status=CASE WHEN status='in_progress' THEN 'waiting' ELSE status END,run_id=NULL,claimed_at=NULL`

func fillMembers(item FillItem) []string {
	ids := make([]string, len(item.Releases))
	for i, r := range item.Releases {
		ids[i] = r.ID
	}
	return ids
}

// ProjectReleaseScopes 在发行页的同一快照中复用目录事实，按各自的规则生成修正和本地整理项。
func ProjectReleaseScopes(ctx context.Context, tx *sql.Tx, ids []string, entries map[string]catalog.CurationEvidence, version int16) error {
	ctx = governance.CatalogWriteBatchContext(tx)(ctx)
	var data *localScopeData
	members, items, err := expandCorrectionItems(ctx, tx, ids, func(members []string) ([]FillItem, error) {
		var err error
		if data, err = readLocalScopeData(ctx, tx, members, entries); err != nil {
			return nil, err
		}
		return fillItemsForScopes(ctx, tx, data.correctionScopes(members), nil)
	})
	if err != nil {
		return err
	}
	if err := projectCorrectionItems(ctx, tx, members, data.entries, items); err != nil {
		return err
	}
	for id := range entries {
		entries[id] = data.entries[id]
	}
	if err := ReopenNoResultItems(ctx, tx, ids, version); err != nil {
		return err
	}
	return projectLocalScopes(ctx, tx, members, data)
}

func ProjectCorrectionScopes(ctx context.Context, tx *sql.Tx, ids []string, entries map[string]catalog.CurationEvidence) error {
	ctx = governance.CatalogWriteBatchContext(tx)(ctx)
	// 页投影传入同一可重复读快照中的证据。单独投影在目录写锁内重读，兼容读已提交事务。
	if entries == nil {
		if err := governance.LockCatalogWrites(ctx, tx); err != nil {
			return err
		}
	}
	members, items, err := expandCorrectionItems(ctx, tx, ids, func(members []string) ([]FillItem, error) {
		return loadFillScopes(ctx, tx, members, entries, nil)
	})
	if err != nil {
		return err
	}
	return projectCorrectionItems(ctx, tx, members, entries, items)
}

// correctionOwner 是一个范围里某次操作的值；同一操作可以分到几个范围，刷新只看这个范围的发行。
type correctionOwner struct {
	Operation string   `json:"operation_id"`
	Releases  []string `json:"release_ids"`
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
 SELECT coalesce(s.directory_key,w.key),coalesce(to_json(s.release_ids),'[]'),s.directory_key IS NOT NULL,
 CASE WHEN EXISTS(SELECT FROM curation_correction_values v WHERE v.directory_key=s.directory_key AND v.operation_id=s.operation_id AND v.withdrawn_by IS NULL)
      THEN s.operation_id::text ELSE '' END
 FROM stored s FULL JOIN jsonb_each($3::jsonb) w ON w.key=s.directory_key
 WHERE w.value IS DISTINCT FROM jsonb_build_object('digest',s.source_digest,'members',s.release_ids)
 ORDER BY coalesce(s.directory_key,w.key) COLLATE "C"`, ids, keys, state)
	if err != nil {
		return err
	}
	defer rows.Close()
	type storedChange struct {
		key, owner string
		members    []string
	}
	var changes []storedChange
	var added, removed []string
	for rows.Next() {
		var c storedChange
		var raw []byte
		var stored bool
		if err := rows.Scan(&c.key, &raw, &stored, &c.owner); err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &c.members); err != nil {
			return err
		}
		changes = append(changes, c)
		if _, ok := current[c.key]; !ok {
			removed = append(removed, c.key)
		} else if !stored {
			added = append(added, c.key)
		}
	}
	if err := rows.Err(); err != nil || len(changes) == 0 {
		return err
	}
	if err := governance.LockCatalogWrites(ctx, tx); err != nil {
		return err
	}
	whole, err := carryCorrectionScopes(ctx, tx, items, added, removed)
	if err != nil {
		return err
	}
	var owners []correctionOwner
	changed := map[string]bool{}
	for _, c := range changes {
		if whole[c.key] {
			continue
		}
		for _, id := range c.members {
			changed[id] = true
		}
		if c.owner != "" {
			owners = append(owners, correctionOwner{c.owner, c.members})
		}
	}
	var clueIDs []string
	var before map[string]catalog.CurationEvidence
	if len(owners) > 0 {
		fields, err := correctionFieldOwners(ctx, tx, owners)
		if err != nil {
			return err
		}
		clueIDs = slices.Compact(slices.Sorted(slices.Values(fields.Releases)))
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
		maps.Copy(before, entries)
	}
	type scopeUpdate struct {
		Key string `json:"key"`
		scopeState
	}
	updates := make([]scopeUpdate, 0, len(changes))
	for _, c := range changes {
		if item, ok := current[c.key]; ok {
			updates = append(updates, scopeUpdate{c.key, item})
		}
	}
	if len(removed) > 0 {
		if _, err = tx.ExecContext(ctx, `DELETE FROM curation_correction_scopes WHERE directory_key=ANY($1::text[])`, removed); err != nil {
			return err
		}
	}
	if len(updates) > 0 {
		batch, err := json.Marshal(updates)
		if err != nil {
			return err
		}
		const input = `jsonb_to_recordset($1::jsonb) AS item(key text,members uuid[],digest text)`
		// 有答案的范围先用新摘要屏蔽旧值、保留旧答案，交给本地复核；随后的写入因摘要已相同而跳过这些范围。
		_, err = tx.ExecContext(ctx, `UPDATE curation_correction_scopes asked SET release_ids=item.members,source_digest=item.digest,verify_version=0,
 status=`+correctionStatusAfterChange+`,attempts=`+correctionAttemptsAfterChange+`,run_id=NULL,claimed_at=NULL,last_error=NULL,next_attempt_at=NULL
 FROM `+input+` WHERE asked.directory_key=item.key AND asked.source_digest<>item.digest AND asked.operation_id IS NOT NULL AND jsonb_array_length(asked.result)>0`, batch)
		if err != nil {
			return err
		}
		// 没有答案的范围直接回到等待。等待行上的请求时间专指单张手动重试，做完的行上的不带过去。
		_, err = tx.ExecContext(ctx, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,verify_version)
 SELECT key,members,digest,$2 FROM `+input+` ORDER BY key COLLATE "C"
 ON CONFLICT(directory_key) DO UPDATE SET release_ids=excluded.release_ids,source_digest=excluded.source_digest,
 verify_version=excluded.verify_version,status='waiting',attempts=0,run_id=NULL,claimed_at=NULL,next_attempt_at=NULL,last_error=NULL,result='[]',finished_at=NULL,model=NULL,operation_id=NULL,
 redo_requested_at=CASE WHEN curation_correction_scopes.status<>'done' THEN curation_correction_scopes.redo_requested_at END
 WHERE curation_correction_scopes.source_digest<>excluded.source_digest`, batch, FillVerifyVersion)
		if err != nil {
			return err
		}
		// 仅成员变化时沿用现有核对结果和领取状态。
		if _, err = tx.ExecContext(ctx, `UPDATE curation_correction_scopes s SET release_ids=item.members
 FROM `+input+` WHERE s.directory_key=item.key AND s.release_ids<>item.members`, batch); err != nil {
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
	ctx = governance.CatalogWriteBatchContext(tx)(ctx)
	if err := governance.LockCatalogWrites(ctx, tx); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `DELETE FROM curation_correction_scopes WHERE `+obsolete+` RETURNING coalesce(operation_id::text,''),to_json(release_ids)`)
	if err != nil {
		return err
	}
	var owners []correctionOwner
	var changed []string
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
		owners = append(owners, correctionOwner{owner, members})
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

// 范围换轮或撤销后，旧操作在该范围涉及的发行和曲目也需要重算。
func correctionFieldOwners(ctx context.Context, tx *sql.Tx, owners []correctionOwner) (governance.FieldChanges, error) {
	var changes governance.FieldChanges
	owners = slices.DeleteFunc(slices.Clone(owners), func(o correctionOwner) bool { return o.Operation == "" })
	if len(owners) == 0 {
		return changes, nil
	}
	batch, err := json.Marshal(owners)
	if err != nil {
		return changes, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT v.release_id::text,coalesce(v.track_id::text,''),v.field
 FROM (SELECT o.operation_id,unnest(o.release_ids) AS release_id FROM jsonb_to_recordset($1::jsonb) AS o(operation_id uuid,release_ids uuid[])) o
 JOIN curation_correction_values v ON v.operation_id=o.operation_id AND v.release_id=o.release_id WHERE v.withdrawn_by IS NULL`, batch)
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

func refreshCorrectionFields(ctx context.Context, tx *sql.Tx, owners []correctionOwner, releases []string) error {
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
	return w.ReadyCorrectionClaims(ctx, now, occupied, true)
}

// 单张手动重试在等待行保留请求时间，全库重做的请求时间只在已完成行上。
func (w *Writer) ReadyCorrectionClaims(ctx context.Context, now time.Time, occupied []string, automatic bool) ([]CorrectionClaim, error) {
	rows, err := w.db.QueryContext(ctx, `SELECT directory_key,source_digest,to_json(release_ids) FROM curation_correction_scopes
 WHERE `+correctionReady+` AND ($3 OR (status='waiting' AND redo_requested_at IS NOT NULL))
 AND (SELECT correction_pause IS NULL FROM curation_model_state WHERE id) AND (next_attempt_at IS NULL OR next_attempt_at<=$1) AND NOT EXISTS(
 SELECT FROM unnest(release_ids) member(id) WHERE 'release/'||id::text=ANY($2::text[]) OR NOT EXISTS(SELECT FROM curation_stable_releases s WHERE s.id=member.id))
 ORDER BY (status='done'),next_attempt_at NULLS FIRST,directory_key LIMIT 8`, now, occupied, automatic)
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
	if len(claims) == 0 {
		return nil, nil
	}
	// 快照内一次读取整批的目录、原始标签和旧答案。写回时仍在目录锁内复核。
	snapshot, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer snapshot.Rollback()
	var members []string
	for _, c := range claims {
		members = append(members, c.Releases...)
	}
	items, err := loadFillScopes(ctx, snapshot, members, nil, nil)
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]FillItem, len(items))
	for _, item := range items {
		byKey[item.ID] = item
	}
	var ready []FillItem
	var keys, digests, changed []string
	for _, c := range claims {
		item, ok := byKey[c.Key]
		if !ok || item.Digest != c.Digest || !slices.Equal(fillMembers(item), c.Releases) {
			changed = append(changed, c.Releases...)
			continue
		}
		item.Previous, err = previousCorrection(ctx, snapshot, item)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		ready = append(ready, item)
		keys, digests = append(keys, c.Key), append(digests, c.Digest)
	}
	if err := snapshot.Commit(); err != nil {
		return nil, err
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if len(changed) > 0 {
		if err := ProjectCorrectionScopes(ctx, tx, changed, nil); err != nil {
			return nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, `UPDATE curation_correction_scopes s SET
 status=CASE WHEN status='waiting' THEN 'in_progress' ELSE status END, run_id=$3,claimed_at=now()
 FROM unnest($1::text[],$2::text[]) p(key,digest)
 WHERE s.directory_key=p.key AND s.source_digest=p.digest AND `+correctionReady+` RETURNING directory_key`, keys, digests, run)
	if err != nil {
		return nil, err
	}
	claimed, err := correctionIDs(rows)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(ready, func(item FillItem) bool { return !slices.Contains(claimed, item.ID) }), nil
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

// 回复截断和单项被拒不重试：未完成的范围立即搁置；重做中的已完成范围保持完成与旧值，立即清掉重做标记。
func (w *Writer) FailCorrection(ctx context.Context, run, key, reason string, now time.Time) error {
	_, err := w.db.ExecContext(ctx, `UPDATE curation_correction_scopes SET run_id=NULL,claimed_at=NULL,last_error=$3,attempts=least(3,attempts+1),
 status=CASE WHEN status='done' THEN 'done' WHEN attempts>=2 OR $3 IN ('output_limit','request_rejected','request_budget') THEN 'shelved' ELSE 'waiting' END,
 redo_requested_at=CASE WHEN attempts<2 AND $3 NOT IN ('output_limit','request_rejected') THEN redo_requested_at END,
 next_attempt_at=CASE WHEN attempts<2 AND $3 NOT IN ('output_limit','request_rejected') AND (status='done' OR $3<>'request_budget') THEN $4::timestamptz+(attempts+1)*interval '5 seconds' END
 WHERE directory_key=$1 AND run_id=$2`, key, run, reason, now)
	return err
}
