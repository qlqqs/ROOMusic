package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const FillVerifyVersion = 7

// 文字变了的不论状态都要复核；规则升级只复核做完且没有重做请求的。
// 括号内与索引 correction_scope_reverify_idx 的谓词一致，版本另列一条、再按索引的次序取第一行，没有要复核的时几乎不读行。
const nextCorrectionToVerify = `FROM curation_correction_scopes
 WHERE run_id IS NULL AND verify_version<$1 AND (verify_version=0 OR status='done' AND redo_requested_at IS NULL)
 ORDER BY verify_version,directory_key LIMIT 1`

// ReverifyCorrections 用保存的建议核对旧范围，一直处理到没有需要复核的为止，每个范围各自提交。
// 批量改标签后几百个范围同时等复核，按轮分批会让旧值长时间不显示。
func (w *Writer) ReverifyCorrections(ctx context.Context) error {
	var pending bool
	// EXISTS 会丢掉自己这层的排序，放进子查询才沿索引找第一行，否则规划器按估算的行数改选顺序扫描。
	err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM (SELECT directory_key `+nextCorrectionToVerify+`) next)`, FillVerifyVersion).Scan(&pending)
	if err != nil || !pending {
		return err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		processed, err := w.reverifyCorrection(ctx)
		if err != nil || !processed {
			return err
		}
	}
}

func (w *Writer) reverifyCorrection(ctx context.Context) (bool, error) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	ctx = governance.CatalogWriteBatchContext(tx)(ctx)
	if err = governance.LockCatalogWrites(ctx, tx); err != nil {
		return false, err
	}
	var key, digest, previousOwner, model string
	var members, result []byte
	var sourceChanged bool
	err = tx.QueryRowContext(ctx, `SELECT directory_key,source_digest,coalesce(operation_id::text,''),coalesce(model,''),to_json(release_ids),result,verify_version=0
 `+nextCorrectionToVerify+` FOR UPDATE SKIP LOCKED`, FillVerifyVersion).
		Scan(&key, &digest, &previousOwner, &model, &members, &result, &sourceChanged)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	actor, err := activeEnabler(ctx, tx)
	if err != nil {
		var failure *operations.Failure
		if errors.As(err, &failure) && failure.Code == "curation_disabled" {
			return false, nil
		}
		return false, err
	}
	var ids []string
	if err = json.Unmarshal(members, &ids); err != nil {
		return false, err
	}
	beforeEvidence, err := catalog.LoadCurationEvidence(ctx, tx, ids)
	if err != nil {
		return false, err
	}
	items, err := loadFillScopes(ctx, tx, ids, beforeEvidence, nil)
	if err != nil {
		return false, err
	}
	pos := slices.IndexFunc(items, func(item FillItem) bool {
		return item.ID == key && item.Digest == digest && slices.Equal(fillMembers(item), ids)
	})
	if pos < 0 {
		if err = ProjectCorrectionScopes(ctx, tx, ids, beforeEvidence); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	var saved []storedCorrectionCheck
	if err = json.Unmarshal(result, &saved); err != nil {
		return false, err
	}
	answers := make([]FillCheck, 0, len(saved))
	for _, entry := range saved {
		if entry.Field != "group" {
			answers = append(answers, entry.FillCheck)
		}
	}
	item := items[pos]
	if !sourceChanged {
		present := map[FillSlot]bool{}
		for _, c := range answers {
			present[item.Slot(c.FillField)] = true
		}
		history, err := readCorrectionSlots(ctx, tx, item, previousOwner, true)
		if err != nil {
			return false, err
		}
		WalkFillSlots(item.Releases, func(slot FillSlot, _ int) {
			if !present[slot] {
				answers = append(answers, rebuildCorrectionSlot(slot, history[slot])...)
			}
		})
	}
	// 解码时已丢弃的非法键或短编号不能从还原后的出处重新解析。
	for i := range answers {
		a := &answers[i]
		// 旧答复用空值和空引文表示无修正；复核仍按当时的空格语义处理。
		if (sourceChanged || strings.TrimSpace(a.Value+a.Source.Quote) != "" || len(a.Parts) > 0) && fillFormatError(a.Reason) && !a.Source.Valid() {
			a.Source.DecodeError = a.Reason
		}
	}
	checks := CheckFillAnswers(item, answers)
	var asked map[FillSlot]bool
	if sourceChanged {
		checks, asked = keepReverifiedChecks(item, saved, answers, checks)
	}
	repaired := slices.ContainsFunc(answers, func(c FillCheck) bool { return !c.Carried && c.Repaired })
	requestRedo := asked == nil && !repaired && slices.ContainsFunc(checks, func(c FillCheck) bool { return !c.Carried && !c.Unverified && fillFormatError(c.Reason) })
	ns, err := loadFreshSweepNamespace(ctx, tx)
	if err != nil {
		return false, err
	}
	operationKey := ns.key(DerivedKey(digest, "fill-verify-v"+strconv.Itoa(FillVerifyVersion)+"/"+key))
	if sourceChanged {
		// 目录可多次回到同一摘要；每次已锁定的复核独立完成。
		operationKey = uuid.New()
	}
	projectionIDs, err := storeCheckedCorrection(ctx, tx, item, checks, beforeEvidence, correctionCompletion{
		actor: actor, model: model, previousOwner: previousOwner, compare: true, requestRedo: requestRedo,
		operationKey: operationKey, sourceChanged: sourceChanged, asked: asked,
	})
	if err != nil {
		return false, err
	}
	return true, w.commitProjectionChanges(tx, projectionIDs)
}

// keepReverifiedChecks 在文字变化后逐条比对旧答案：核对通过，或与存的结果一样（原来没通过、现在同样没通过）的沿用，
// 变差的连同所在格一起丢掉。有新格或丢掉过的范围返回仍算问过的格，由等待队列带着沿用的值再问一次；全部沿用时返回 nil。
func keepReverifiedChecks(item FillItem, saved []storedCorrectionCheck, answers, checks []FillCheck) ([]FillCheck, map[FillSlot]bool) {
	asked := askedCorrectionSlots(item, saved)
	complete := true
	WalkFillSlots(item.Releases, func(slot FillSlot, _ int) {
		complete = complete && asked[slot]
	})
	dropped := map[FillSlot]bool{}
	for i, c := range checks {
		before := answers[i]
		if !c.Accepted && (before.Accepted || c.Unverified != before.Unverified || c.Reason != before.Reason) {
			dropped[item.Slot(before.FillField)] = true
		}
	}
	if complete && len(dropped) == 0 {
		return checks, nil
	}
	for slot := range dropped {
		delete(asked, slot)
	}
	var kept []FillCheck
	for i, c := range checks {
		if !dropped[item.Slot(answers[i].FillField)] {
			kept = append(kept, c)
		}
	}
	return kept, asked
}

type storedCorrectionCheck struct {
	FillCheck
	SlotFields map[string][]string `json:"slot_fields,omitempty"`
}

// asked 为 nil 时范围的格都已问过；否则只记其中问过的格，没问完的范围不能把新格记成问过。
func marshalCorrectionChecks(item FillItem, checks []FillCheck, hasOwner bool, asked map[FillSlot]bool) ([]byte, error) {
	saved := make([]storedCorrectionCheck, len(checks))
	for i, c := range checks {
		saved[i].FillCheck = c
	}
	if hasOwner && len(saved) > 0 {
		fields := map[string][]string{}
		WalkFillSlots(item.Releases, func(slot FillSlot, _ int) {
			if asked == nil || asked[slot] {
				fields[slot.Target] = append(fields[slot.Target], correctionSlotName(slot))
			}
		})
		saved[0].SlotFields = fields
	}
	return json.Marshal(saved)
}

// 格子清单（slot_fields）保存在首条结果，记已经问过的格，包含上轮填“无”的格。角色键保留原标签与出现序号。
func correctionSlotName(slot FillSlot) string {
	if slot.Tag == "" {
		return slot.Field
	}
	return slot.Field + "/" + strconv.Itoa(slot.Occurrence) + "/" + slot.Tag
}

// askedCorrectionSlots 返回当前范围里已经问过的格。
func askedCorrectionSlots(item FillItem, answers []storedCorrectionCheck) map[FillSlot]bool {
	var known map[string][]string
	if len(answers) > 0 {
		known = answers[0].SlotFields
	}
	// 旧结果只存过建议；引用过的文件已处理过其固定曲目格。
	targets := map[string]bool{}
	roles := map[FillSlot]bool{}
	if known == nil {
		for _, c := range answers {
			targets[c.Target] = true
			targets[c.Source.File] = true
			roles[item.Slot(c.FillField)] = true
		}
		for _, r := range item.Releases {
			for _, f := range r.Files {
				if targets[f.ID] {
					targets[r.ID] = true
				}
			}
		}
	}
	asked := map[FillSlot]bool{}
	WalkFillSlots(item.Releases, func(slot FillSlot, index int) {
		switch {
		case known != nil:
			asked[slot] = slices.Contains(known[slot.Target], correctionSlotName(slot))
		case index >= 0:
			asked[slot] = roles[slot]
		default:
			asked[slot] = targets[slot.Target]
		}
	})
	return asked
}

// 以当前范围的文件编号定位目标。每格只取最近的同一操作，保留该操作内的行序。
func readCorrectionSlots(ctx context.Context, tx *sql.Tx, item FillItem, owner string, history bool) (map[FillSlot][]correctionValue, error) {
	join := correctionScopeJoin
	predicate := "v.operation_id=nullif($2,'')::uuid AND (" + correctionInactiveReason + ") IS NULL"
	if history {
		join = ""
		predicate = "v.operation_id IS DISTINCT FROM nullif($2,'')::uuid"
	}
	rows, err := tx.QueryContext(ctx, `SELECT v.operation_id::text,v.release_id::text,coalesce(v.track_id::text,''),
 v.field,v.value,v.sources,v.unverified,v.review_basis,p.parts,p.joins
 FROM curation_correction_values v JOIN operations o ON o.id=v.operation_id `+join+`
 LEFT JOIN local_credit_parts p ON p.operation_id=v.operation_id AND p.target_id=coalesce(v.track_id,v.release_id)
 AND p.role=CASE v.field WHEN 'artist' THEN 'track_artist' ELSE v.field END
 AND p.source_ref=CASE WHEN v.field IN ('artist','album_artist')
 THEN p.target_id::text||'/scan/'||p.role
 ELSE p.target_id::text||'/'||(v.sources->0->>'tag')||'/'||(v.sources->0->>'occurrence_index') END
 WHERE v.directory_key=$1 AND v.field<>'group' AND v.withdrawn_by IS NULL AND `+predicate+`
 ORDER BY o.created_at DESC,o.id,v.id`, item.ID, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := map[string]string{}
	for _, r := range item.Releases {
		for _, f := range r.Files {
			files[f.TrackID] = f.ID
		}
	}
	owners := map[FillSlot]string{}
	out := map[FillSlot][]correctionValue{}
	for rows.Next() {
		var v correctionValue
		var op string
		var sources, basis, parts, joins []byte
		if err := rows.Scan(&op, &v.release, &v.track, &v.field, &v.value, &sources, &v.unverified, &basis, &parts, &joins); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(sources, &v.sources); err != nil {
			return nil, err
		}
		if basis != nil {
			if err := json.Unmarshal(basis, &v.reviewBasis); err != nil {
				return nil, err
			}
		}
		if parts != nil {
			v.split = &LocalSplit{}
			if err := json.Unmarshal(parts, &v.split.Parts); err != nil {
				return nil, err
			}
			if err := json.Unmarshal(joins, &v.split.Joins); err != nil {
				return nil, err
			}
		}
		f := FillField{Target: v.release, Field: v.field}
		if v.track != "" {
			f.Target = files[v.track]
		}
		if len(v.sources) > 0 {
			f.Source = v.sources[0].FillCitation
		}
		slot := item.Slot(f)
		if prior := owners[slot]; prior != "" && prior != op {
			continue
		}
		owners[slot] = op
		out[slot] = append(out[slot], v)
	}
	return out, rows.Err()
}

func rebuildCorrectionSlot(slot FillSlot, values []correctionValue) []FillCheck {
	var out []FillCheck
	for _, v := range values {
		// 带复核依据的值无论是否已被核实，都按依据带入，核实状态在写入时从值行继承。
		if len(v.reviewBasis) > 0 {
			for i, c := range v.reviewBasis {
				c.Carried, c.Unverified, c.reviewBasis = true, true, &v.reviewBasis[i]
				out = append(out, c)
			}
			continue
		}
		if v.unverified {
			return nil
		}
		names := []string{v.value}
		if fillArtist(v.field) {
			if len(v.sources) > 0 && v.sources[0].ModelArtist != "" {
				names = nil
				for _, s := range v.sources {
					names = append(names, s.ModelArtist)
				}
			} else if v.split != nil {
				names = v.split.Parts
			} else {
				names = strings.Split(v.value, " / ")
			}
		}
		if len(v.sources) == 0 || len(names) != len(v.sources) {
			return nil
		}
		for i, name := range names {
			src := v.sources[i].FillCitation
			if v.sources[i].Directory != "" {
				src.Directory = v.sources[i].Directory
			}
			if !src.Valid() {
				return nil
			}
			c := FillCheck{FillField: FillField{Target: slot.Target, Field: v.field, Value: name, Source: src}, Carried: true, Accepted: true}
			if IsRoleCreditField(v.field) {
				if v.split == nil || src.Occurrence == nil || len(v.split.Parts) < 2 || len(v.split.Joins) != len(v.split.Parts)-1 {
					return nil
				}
				c.Parts, c.Joins = v.split.Parts, v.split.Joins
			}
			out = append(out, c)
		}
	}
	return out
}
