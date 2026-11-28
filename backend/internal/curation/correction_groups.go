package curation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const correctionGroupBasis = "模型修正的归组键"

// 每个艺人独立选入口。已有外部组优先；外部身份有歧义时，不给未知版本猜组。
// 普通目标按目录读取顺序（加入时间、发行编号）选取，已移动的成员不能再作为另一笔移动的依据。
func correctionGroupAnchors(members []catalog.CorrectionGroupMember) map[string]catalog.CorrectionGroupMember {
	anchors := map[string]catalog.CorrectionGroupMember{}
	identities := map[string]string{}
	ambiguous := map[string]bool{}
	for _, m := range members {
		if m.ValueID == 0 || m.ArtistKey == "" || m.Manual {
			continue
		}
		external := m.ExternalGroup
		if external == "" && m.JoinID == "" {
			external = m.GroupExternal
		}
		if external != "" {
			if prev := identities[m.ArtistKey]; prev != "" && prev != external {
				ambiguous[m.ArtistKey] = true
			}
			identities[m.ArtistKey] = external
		}
		if m.HasReleaseLink && m.ExternalGroup == "" || m.ExternalGroup != "" && m.GroupExternal != "" && m.ExternalGroup != m.GroupExternal {
			continue
		}
		if m.JoinID != "" && (m.ExternalGroup == "" || m.ExternalGroup != m.GroupExternal) {
			continue
		}
		prev, ok := anchors[m.ArtistKey]
		if !ok || m.ExternalGroup != "" && prev.ExternalGroup == "" || external != "" && prev.ExternalGroup == "" && prev.GroupExternal == "" {
			anchors[m.ArtistKey] = m
		}
	}
	for artist, external := range identities {
		a := anchors[artist]
		if ambiguous[artist] || a.ExternalGroup != external && a.GroupExternal != external {
			delete(anchors, artist)
		}
	}
	return anchors
}

func withdrawGroupJoin(ctx context.Context, tx *sql.Tx, m catalog.CorrectionGroupMember) error {
	spec := operations.Spec{Type: operations.TypeRevert, Key: DerivedKey(m.JoinID, "withdraw_correction_group"), ActorID: m.JoinActor, Fingerprint: operations.Fingerprint(m.JoinID),
		Origin: &operations.Origin{Source: "curation", Mode: correctionMode, ProviderKind: "model", Provider: correctionMode, Basis: "模型修正的归组键已失效"}}
	_, _, err := operations.RunInTx(ctx, tx, spec, func(ctx context.Context, tx *sql.Tx, id string) (operations.Outcome, error) {
		record, err := operations.LoadForUpdate(ctx, tx, m.JoinID)
		if err != nil {
			return operations.Outcome{}, err
		}
		out, err := governance.WithdrawCorrectionGroup(ctx, tx, id, record)
		out.RevertsID = record.ID
		out.Response = operations.RevertResult{OperationID: id, RevertsOperationID: record.ID, TargetType: out.TargetType, TargetID: m.ID, Revision: out.ResultRevision}
		return out, err
	})
	return err
}

// 先恢复已失去依据的移动，再从恢复后的入口选择目标，避免多次移动串成撤销链。
// 出处失效时先恢复原入口，再按现有模型配置重组仍有效的成员。
func reconcileCorrectionGroup(ctx context.Context, tx *sql.Tx, key string, allowJoin bool, batch string) error {
	if err := governance.LockCatalogWrites(ctx, tx); err != nil {
		return err
	}
	for {
		members, err := catalog.CorrectionGroupMembers(ctx, tx, key)
		if err != nil {
			return err
		}
		anchors := correctionGroupAnchors(members)
		restored := false
		for _, m := range members {
			if m.JoinID == "" || m.ExternalGroup != "" && m.ExternalGroup == m.GroupExternal {
				continue
			}
			a := anchors[m.ArtistKey]
			if m.ValueID == m.MemberValueID && m.AnchorID == a.ID && m.AnchorValueID == a.ValueID && a.Group == m.Group {
				continue
			}
			if err := withdrawGroupJoin(ctx, tx, m); err != nil {
				return err
			}
			restored = true
		}
		if restored {
			allowJoin = true
			continue
		}
		if !allowJoin {
			return nil
		}
		configured, err := MatchModelConfigured(ctx, tx)
		if err != nil || !configured {
			return err
		}
		settings, err := loadSettings(ctx, tx)
		if err != nil || !settings.Active || settings.Paused {
			return err
		}
		scoped := Writer{matchTransaction: &stewardMatchTransaction{tx: tx, origin: operations.Origin{Source: "curation", Mode: correctionMode}}}
		for _, m := range members {
			a := anchors[m.ArtistKey]
			if a.ID == "" || m.Group == a.Group || m.ValueID == 0 || m.Protected || m.ExternalGroup != "" || m.HasReleaseLink || m.GroupExternal != "" || m.JoinID != "" {
				continue
			}
			evidence := &governance.CorrectionGroupEvidence{Key: key, AnchorID: a.ID, AnchorValueID: a.ValueID, MemberValueID: m.ValueID}
			_, err := scoped.JoinGroup(ctx, JoinRequest{ReleaseID: m.ID, GroupID: a.Group, correction: evidence, Source: Source{Kind: "model", Provider: correctionMode, WriterLevel: catalog.LevelModelLocal, Basis: correctionGroupBasis}, BatchID: batch, Key: uuid.New()})
			var failure *operations.Failure
			if errors.As(err, &failure) && failure.Code == "nothing_to_apply" {
				continue
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
}

// 根据成员及依据发行同时找键，覆盖目标入口一方的撤回或失效。
func refreshCorrectionGroups(ctx context.Context, tx *sql.Tx, ids []string, allowJoin bool, batch string) error {
	query := `SELECT group_key FROM curation_owned_group_joins WHERE release_id=ANY($1::uuid[]) OR anchor_id=ANY($1::uuid[])`
	if allowJoin {
		query += ` UNION SELECT group_key FROM curation_release_group_keys WHERE release_id=ANY($1::uuid[])`
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT group_key FROM (`+query+`) affected ORDER BY group_key`, ids)
	if err != nil {
		return err
	}
	keys, err := correctionIDs(rows)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := reconcileCorrectionGroup(ctx, tx, key, allowJoin, batch); err != nil {
			return err
		}
	}
	return nil
}

// RefreshReleaseCorrectionGroups 在 MusicBrainz 完成单个发行的识别后更新其归组。
func (w *Writer) RefreshReleaseCorrectionGroups(ctx context.Context, id string) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := refreshCorrectionGroups(ctx, tx, []string{id}, true, ""); err != nil {
		return err
	}
	return tx.Commit()
}

// ReconcileCorrectionGroups 在启动盘点及周期盘点时消费已有归组键，无需重新请求模型。
func (w *Writer) ReconcileCorrectionGroups(ctx context.Context) error {
	after := ""
	for {
		rows, err := w.db.QueryContext(ctx, `SELECT group_key FROM (
 SELECT group_key FROM curation_release_group_keys WHERE group_key>$1 GROUP BY group_key HAVING count(*)>1
 UNION SELECT group_key FROM curation_owned_group_joins WHERE group_key>$1
 ) keys ORDER BY group_key LIMIT 100`, after)
		if err != nil {
			return err
		}
		keys, err := correctionIDs(rows)
		if err != nil || len(keys) == 0 {
			return err
		}
		for _, key := range keys {
			tx, err := w.db.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			if err = reconcileCorrectionGroup(ctx, tx, key, true, ""); err != nil {
				tx.Rollback()
				return err
			}
			if err = tx.Commit(); err != nil {
				return err
			}
		}
		after = keys[len(keys)-1]
	}
}
