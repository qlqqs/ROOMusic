package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

const FillVerifyVersion = 6

const correctionNeedsVerify = `status='done' AND run_id IS NULL AND redo_requested_at IS NULL AND verify_version<$1`

// ReverifyCorrections 用保存的建议核对旧范围，每轮最多处理八个，各自提交。
func (w *Writer) ReverifyCorrections(ctx context.Context) error {
	var pending bool
	err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_correction_scopes WHERE `+correctionNeedsVerify+`)`, FillVerifyVersion).Scan(&pending)
	if err != nil || !pending {
		return err
	}
	for range 8 {
		processed, err := w.reverifyCorrection(ctx)
		if err != nil || !processed {
			return err
		}
	}
	return nil
}

func (w *Writer) reverifyCorrection(ctx context.Context) (bool, error) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err = governance.LockCatalogWrites(ctx, tx); err != nil {
		return false, err
	}
	var key, digest, previousOwner, model string
	var members, result []byte
	err = tx.QueryRowContext(ctx, `SELECT directory_key,source_digest,coalesce(operation_id::text,''),coalesce(model,''),to_json(release_ids),result
 FROM curation_correction_scopes WHERE `+correctionNeedsVerify+` ORDER BY verify_version,directory_key LIMIT 1 FOR UPDATE SKIP LOCKED`, FillVerifyVersion).
		Scan(&key, &digest, &previousOwner, &model, &members, &result)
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
	items, err := loadFillScopes(ctx, tx, ids, nil, nil)
	if err != nil {
		return false, err
	}
	pos := slices.IndexFunc(items, func(item FillItem) bool {
		return item.ID == key && item.Digest == digest && slices.Equal(fillMembers(item), ids)
	})
	if pos < 0 {
		if err = ProjectCorrectionScopes(ctx, tx, ids, nil); err != nil {
			return false, err
		}
		// 投影可能保留摘要相同的已完成范围，登记版本以免下一次再次领取。
		if _, err = tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET verify_version=$1
 WHERE directory_key=$2 AND `+correctionNeedsVerify, FillVerifyVersion, key); err != nil {
			return false, err
		}
		return true, tx.Commit()
	}
	var answers []FillCheck
	if err = json.Unmarshal(result, &answers); err != nil {
		return false, err
	}
	// 升级前保存的目录归组名只留作历史，复核时跳过。
	answers = slices.DeleteFunc(answers, func(a FillCheck) bool { return a.Field == "group" })
	// 解码时已丢弃的非法键或短编号不能从还原后的出处重新解析。
	for i := range answers {
		a := &answers[i]
		if fillFormatError(a.Reason) && !a.Source.Valid() {
			a.Source.DecodeError = a.Reason
		}
	}
	checks := CheckFillAnswers(items[pos], answers)
	repaired := slices.ContainsFunc(answers, func(c FillCheck) bool { return c.Repaired })
	requestRedo := !repaired && slices.ContainsFunc(checks, func(c FillCheck) bool { return !c.Unverified && fillFormatError(c.Reason) })
	err = storeCheckedCorrection(ctx, tx, items[pos], checks, correctionCompletion{
		actor: actor, model: model, previousOwner: previousOwner, compare: true, requestRedo: requestRedo,
		operationKey: DerivedKey(digest, "fill-verify-v"+strconv.Itoa(FillVerifyVersion)+"/"+key),
	})
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}
