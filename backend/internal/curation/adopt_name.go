package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type AdoptName struct {
	TargetID string `json:"target_id"`
	Field    string `json:"field"`
	Basis    string `json:"basis_operation_id"`
	Revision int64  `json:"expected_revision"`
}

func (w *Writer) AdoptName(ctx context.Context, id, actor, key string, in AdoptName) (json.RawMessage, error) {
	if !uuid.Valid(id) || !uuid.Valid(key) || !uuid.Valid(in.Basis) || !uuid.Valid(in.TargetID) || in.Revision < 1 {
		return nil, operations.Invalid("invalid_input", i18n.T("名称、依据或记录版本无效。", "The name, supporting evidence, or record version is invalid."))
	}
	track := in.TargetID != id
	spec := operations.Spec{ActorID: actor, Key: key, Type: nameCorrectionType(track), Fingerprint: operations.Fingerprint([]any{id, in})}
	res, err := operations.Run(ctx, w.db, spec, func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
		if err := governance.LockCatalogWrites(ctx, tx); err != nil {
			return operations.Outcome{}, err
		}
		value, err := matchNameValue(ctx, tx, id, in)
		if err != nil {
			return operations.Outcome{}, err
		}
		fields := map[string]governance.RawCorrectionChange{in.Field: nameChange(value)}
		out, err := executeNameCorrection(ctx, tx, id, in, fields, track, op)
		if err == nil {
			out.Response = map[string]any{"field": in.Field, "effective_value": value, "revision": out.ResultRevision, "operation_id": op}
		}
		return out, err
	})
	return res.Response, err
}

func nameCorrectionType(track bool) string {
	if track {
		return governance.TypeTrackCorrection
	}
	return operations.TypeReleaseCorrection
}

func matchNameValue(ctx context.Context, tx *sql.Tx, releaseID string, item AdoptName) (string, error) {
	var value string
	err := tx.QueryRowContext(ctx, `SELECT n.mb_value FROM curation_match_names n JOIN external_links l ON l.id=n.basis_link_id AND l.operation_id=n.basis_operation_id AND l.external_id=n.external_id
 WHERE n.release_id=$1 AND n.target_id=$2 AND n.field=$3 AND n.basis_operation_id=$4 FOR SHARE OF n,l`, releaseID, item.TargetID, item.Field, item.Basis).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", operations.Conflict("item_stale", i18n.T("名称对应已变化。", "The name match has changed."))
	}
	return value, err
}

func nameChange(value string) governance.RawCorrectionChange {
	raw, _ := json.Marshal(value)
	return governance.RawCorrectionChange{Mode: catalog.CorrectionSet, Value: raw}
}

func executeNameCorrection(ctx context.Context, tx *sql.Tx, releaseID string, in AdoptName, fields map[string]governance.RawCorrectionChange, track bool, op string) (operations.Outcome, error) {
	if track {
		changes, err := governance.ParseTrackCorrectionChanges(fields)
		if err != nil {
			return operations.Outcome{}, err
		}
		return governance.TrackCorrectionExecutor(governance.TrackCorrectionRequest{TrackID: in.TargetID, ReleaseID: releaseID, ExpectedRevision: in.Revision, Changes: changes})(ctx, tx, op)
	}
	changes, err := governance.ParseCorrectionChanges(fields)
	if err != nil {
		return operations.Outcome{}, err
	}
	return governance.CorrectionExecutor(governance.CorrectionRequest{ReleaseID: releaseID, ExpectedRevision: in.Revision, Changes: changes})(ctx, tx, op)
}

type adoptedName struct {
	TargetID       string `json:"target_id"`
	Field          string `json:"field"`
	EffectiveValue string `json:"effective_value"`
	Revision       int64  `json:"revision"`
	OperationID    string `json:"operation_id"`
}

type adoptedNames struct {
	BatchID string        `json:"batch_id"`
	Count   int           `json:"count"`
	Items   []adoptedName `json:"items"`
}

const maxAdoptNames = 500

// AdoptNames 在同一事务里写入每个目标，并把整批收据存在首个目标的操作记录上。
func (w *Writer) AdoptNames(ctx context.Context, releaseID, actor, key, requestID string, items []AdoptName) (json.RawMessage, error) {
	key, ok := operations.NormalizeKey(key)
	if !ok || !uuid.Valid(releaseID) {
		return nil, operations.Invalid("invalid_input", i18n.T("发行标识无效，或请求缺少有效标识。", "The release ID is invalid, or the request is missing a valid ID."))
	}
	if len(items) == 0 || len(items) > maxAdoptNames {
		return nil, operations.Invalid("invalid_input", i18n.T("请选择 1 至 500 条要采用的项目。", "Select 1 to 500 items to adopt."))
	}
	releaseID = strings.ToLower(releaseID)
	items = slices.Clone(items)
	var targets [][]int
	targetIndices := make(map[string]int)
	seen := make(map[[2]string]bool, len(items))
	for i := range items {
		item := &items[i]
		if !uuid.Valid(item.TargetID) || !uuid.Valid(item.Basis) || item.Revision < 1 || !slices.Contains(apicontract.MatchedNameFields(), item.Field) {
			return nil, operations.Invalid("invalid_input", i18n.T("名称、依据或记录版本无效。", "The name, supporting evidence, or record version is invalid."))
		}
		item.TargetID, item.Basis = strings.ToLower(item.TargetID), strings.ToLower(item.Basis)
		fieldKey := [2]string{item.TargetID, item.Field}
		if seen[fieldKey] {
			return nil, operations.Invalid("invalid_input", i18n.T("同一项信息不能重复提交。", "You can submit each item only once."))
		}
		seen[fieldKey] = true
		index, found := targetIndices[item.TargetID]
		if !found {
			index = len(targets)
			targetIndices[item.TargetID] = index
			targets = append(targets, nil)
		}
		targets[index] = append(targets[index], i)
	}

	batchID := uuid.New()
	spec := operations.Spec{
		ActorID: actor, Key: key, BatchID: batchID, RequestID: requestID,
		Type: nameCorrectionType(items[0].TargetID != releaseID), Fingerprint: operations.Fingerprint([]any{"adopt_names", releaseID, items}),
	}
	result, err := operations.Run(ctx, w.db, spec, func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
		if err := governance.LockCatalogWrites(ctx, tx); err != nil {
			return operations.Outcome{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO curation_batches(id,tier,closed_at,actor_id) VALUES ($1,'manual',now(),$2)`, batchID, actor); err != nil {
			return operations.Outcome{}, err
		}
		response := adoptedNames{BatchID: batchID, Count: len(items), Items: make([]adoptedName, len(items))}
		first, err := adoptNameTarget(ctx, tx, releaseID, items, targets[0], op, response.Items)
		if err != nil {
			return operations.Outcome{}, err
		}
		var committed []func()
		if first.AfterCommit != nil {
			committed = append(committed, first.AfterCommit)
		}
		for _, indices := range targets[1:] {
			step := spec
			// 整批重放由首条收据处理，附属操作只需要各自的唯一键。
			step.Key = uuid.New()
			step.Type = nameCorrectionType(items[indices[0]].TargetID != releaseID)
			_, after, err := operations.RunInTx(ctx, tx, step, func(ctx context.Context, tx *sql.Tx, op string) (operations.Outcome, error) {
				outcome, err := adoptNameTarget(ctx, tx, releaseID, items, indices, op, response.Items)
				outcome.Response = response.Items[indices[0]]
				return outcome, err
			})
			if err != nil {
				return operations.Outcome{}, err
			}
			if after != nil {
				committed = append(committed, after)
			}
		}
		first.Response = response
		first.AfterCommit = func() {
			for _, after := range committed {
				after()
			}
		}
		return first, nil
	})
	return result.Response, err
}

func adoptNameTarget(ctx context.Context, tx *sql.Tx, releaseID string, items []AdoptName, indices []int, op string, response []adoptedName) (operations.Outcome, error) {
	first := items[indices[0]]
	fields := make(map[string]governance.RawCorrectionChange, len(indices))
	for _, index := range indices {
		item := items[index]
		value, err := matchNameValue(ctx, tx, releaseID, item)
		if err != nil {
			return operations.Outcome{}, adoptNameDetails(err, item)
		}
		fields[item.Field] = nameChange(value)
		response[index] = adoptedName{TargetID: item.TargetID, Field: item.Field, OperationID: op}
	}
	outcome, err := executeNameCorrection(ctx, tx, releaseID, first, fields, first.TargetID != releaseID, op)
	if err != nil {
		return operations.Outcome{}, adoptNameDetails(err, first)
	}
	var corrected []governance.CorrectionField
	switch result := outcome.Response.(type) {
	case governance.CorrectionResult:
		corrected = result.Fields
	case governance.TrackCorrectionResult:
		corrected = result.Fields
	}
	for _, index := range indices {
		item := items[index]
		if item.Revision != outcome.ExpectedRevision {
			return operations.Outcome{}, adoptNameDetails(operations.Conflict("revision_conflict", i18n.T("目标内容已更新。请刷新后重试。", "The target has been updated. Refresh and try again.")), item)
		}
		for _, field := range corrected {
			if field.Field == item.Field {
				response[index].EffectiveValue, _ = field.EffectiveValue.(string)
				break
			}
		}
		response[index].Revision = outcome.ResultRevision
	}
	return outcome, nil
}

func adoptNameDetails(err error, item AdoptName) error {
	var failure *operations.Failure
	if errors.As(err, &failure) && (failure.Code == "item_stale" || failure.Code == "revision_conflict") {
		detailed := *failure
		detailed.Details = map[string]string{"target_id": item.TargetID, "field": item.Field}
		return &detailed
	}
	return err
}
