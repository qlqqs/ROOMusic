package governance

import (
	"context"
	"database/sql"
	"encoding/json"
)

// 跳过的对应从旧对象移除时，外键会级联删除名称依据与拆分出处。
// 最后一条拆分出处还会删除它建立的艺人对应。撤销按原编号恢复这三类行。
type claimLinkDependencies struct {
	Names      []json.RawMessage `json:"names,omitempty"`
	Parts      []json.RawMessage `json:"parts,omitempty"`
	Artists    []json.RawMessage `json:"artists,omitempty"`
	Operations []string          `json:"operations,omitempty"`
}

func skippedLinkDependencies(ctx context.Context, tx *sql.Tx, source claimSide, plan claimPlan) (*claimLinkDependencies, error) {
	var ids []string
	for _, item := range plan.Items {
		if item.Kind == ClaimKindExternalLink && item.Action == ClaimActionSkip {
			ids = append(ids, source.Links[item.row].ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var raw []byte
	err := tx.QueryRowContext(ctx, `WITH parts AS (
		SELECT * FROM release_match_credit_parts WHERE basis_link_id=ANY($1::uuid[])
	), artists AS (
		SELECT l.* FROM external_links l WHERE l.method='split_credit'
			AND l.id IN (SELECT artist_link_id FROM parts)
			AND NOT EXISTS (SELECT FROM release_match_credit_parts p WHERE p.artist_link_id=l.id
				AND p.basis_link_id<>ALL($1::uuid[]))
	), names AS (
		SELECT * FROM curation_match_names WHERE basis_link_id=ANY($1::uuid[]) OR basis_link_id IN (SELECT id FROM artists)
	), owners AS (
		SELECT operation_id AS id FROM parts UNION SELECT operation_id FROM artists UNION SELECT basis_operation_id FROM names
	)
	SELECT jsonb_build_object('parts',(SELECT jsonb_agg(p) FROM parts p),
		'artists',(SELECT jsonb_agg(a) FROM artists a),'names',(SELECT jsonb_agg(n) FROM names n),
		'operations',(SELECT jsonb_agg(id) FROM owners WHERE id IS NOT NULL))`, ids).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var deps claimLinkDependencies
	if err := json.Unmarshal(raw, &deps); err != nil {
		return nil, err
	}
	if len(deps.Parts)+len(deps.Names) == 0 {
		return nil, nil
	}
	return &deps, nil
}

func (d *claimLinkDependencies) restore(ctx context.Context, tx *sql.Tx) error {
	if d == nil {
		return nil
	}
	for _, group := range []struct {
		table string
		rows  []json.RawMessage
	}{
		{"external_links", d.Artists}, {"release_match_credit_parts", d.Parts}, {"curation_match_names", d.Names},
	} {
		if len(group.rows) == 0 {
			continue
		}
		raw, err := json.Marshal(group.rows)
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO "+group.table+" SELECT * FROM jsonb_populate_recordset(NULL::"+group.table+",$1::jsonb) ON CONFLICT DO NOTHING", raw)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != int64(len(group.rows)) {
			return errRevertConflict()
		}
	}
	return nil
}
