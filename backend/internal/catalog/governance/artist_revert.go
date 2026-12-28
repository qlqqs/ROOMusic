package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// ArtistSuppressionWriter 在撤销来源为自动整理的合并时，记录两位艺人的“不再提出”决定。
type ArtistSuppressionWriter interface {
	SuppressArtistMerge(ctx context.Context, tx *sql.Tx, targetID, sourceID, revertID, actorID string) error
}

type artistReverter struct {
	governance   *ArtistGovernance
	suppressions ArtistSuppressionWriter
}

type artistRevertPlan struct {
	before, after artistRecordState
	change        *artistChangeDescription
	ids           []string
}

func sameString(a, b *string) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

func validOptionalID(id *string) bool { return id == nil || uuid.Valid(*id) }

func decodeArtistRevert(r operations.Record, change *artistChangeDescription) *artistRevertPlan {
	if change == nil || r.Type == operations.TypeRevert || r.Type == operations.TypeArtistSplit || r.RevertedByID != "" {
		return nil
	}
	p := &artistRevertPlan{change: change}
	b, a := &p.before, &p.after
	if json.Unmarshal(r.Before, b) != nil || json.Unmarshal(r.After, a) != nil ||
		b.SchemaVersion != 1 || a.SchemaVersion != 1 || len(b.Artists) == 0 || len(b.Artists) != len(a.Artists) ||
		b.Bindings == nil || a.Bindings == nil || len(b.Bindings) != len(a.Bindings) ||
		b.Assignments == nil || a.Assignments == nil || len(b.Assignments) != len(a.Assignments) ||
		len(b.Ignores) != len(a.Ignores) || b.Artists[0].ID != r.TargetID {
		return nil
	}
	if b.MergeSuppressionID != nil || (a.MergeSuppressionID != nil && (r.Type != operations.TypeArtistCandidateIgnore || !uuid.Valid(*a.MergeSuppressionID) || change.Ignored == nil || !*change.Ignored || len(a.Ignores) != 0)) {
		return nil
	}
	ids := map[string]bool{}
	for i, old := range b.Artists {
		new := a.Artists[i]
		// 被合并来源此前带过来的自动重定向没有人工写入者，撤销时原样恢复。
		if !uuid.Valid(old.ID) || old.ID != new.ID || ids[old.ID] || old.Revision < 1 || new.Revision < 1 ||
			!validOptionalID(old.RedirectArtistID) || !validOptionalID(old.RedirectOperationID) || !validOptionalID(old.NameOperationID) ||
			(old.RedirectArtistID != nil && old.RedirectOperationID == nil && (r.Type != operations.TypeArtistMerge || i < 2)) {
			return nil
		}
		p.ids = append(p.ids, old.ID)
		ids[old.ID] = true
	}
	if b.Alias != nil || a.Alias != nil {
		var alias *artistAliasState
		switch r.Type {
		case operations.TypeArtistAliasAdd, operations.TypeArtistRename:
			alias = a.Alias
			if b.Alias != nil || alias == nil || alias.ArtistID != r.TargetID || !sameString(alias.OperationID, &r.ID) {
				return nil
			}
		case operations.TypeArtistAliasRemove:
			alias = b.Alias
			if a.Alias != nil || alias == nil {
				return nil
			}
		default:
			return nil
		}
		if !uuid.Valid(alias.ID) || !uuid.Valid(alias.ArtistID) || !validOptionalID(alias.OperationID) || alias.CreatedAt.IsZero() {
			return nil
		}
		if r.Type == operations.TypeArtistRename {
			if !sameString(a.Artists[0].DisplayName, &alias.Name) {
				return nil
			}
		} else if alias.Name != change.Name {
			return nil
		}
	}
	switch r.Type {
	case operations.TypeArtistMerge:
		if len(p.ids) < 2 || p.ids[1] != change.Source.ID || len(a.Ignores) != 0 || b.Artists[0].RedirectArtistID != nil ||
			b.Artists[1].RedirectArtistID != nil || a.Artists[0].RedirectArtistID != nil {
			return nil
		}
		for i := 1; i < len(p.ids); i++ {
			if !sameString(a.Artists[i].RedirectArtistID, &r.TargetID) || !sameString(a.Artists[i].RedirectOperationID, &r.ID) ||
				(i > 1 && !sameString(b.Artists[i].RedirectArtistID, &change.Source.ID)) {
				return nil
			}
		}
		keys := map[string]bool{}
		for i, old := range b.Bindings {
			new := a.Bindings[i]
			if keys[old.KeyID] || !uuid.Valid(old.KeyID) || !ids[old.ArtistID] || old.ArtistID == r.TargetID || !validOptionalID(old.OperationID) ||
				old.KeyID != new.KeyID || new.ArtistID != r.TargetID || !sameString(new.OperationID, &r.ID) {
				return nil
			}
			keys[old.KeyID] = true
		}
		for i, old := range b.Assignments {
			new := a.Assignments[i]
			if !uuid.Valid(old.KeyID) || !ids[old.ArtistID] || old.ArtistID == r.TargetID || old.OperationID == nil || !uuid.Valid(*old.OperationID) ||
				(old.ReleaseID == nil) == (old.TrackID == nil) || !validOptionalID(old.ReleaseID) || !validOptionalID(old.TrackID) ||
				!sameString(old.ReleaseID, new.ReleaseID) || !sameString(old.TrackID, new.TrackID) || old.KeyID != new.KeyID ||
				new.ArtistID != r.TargetID || !sameString(new.OperationID, &r.ID) {
				return nil
			}
			keys[old.KeyID] = true
		}
		if len(keys) != *change.NameCount {
			return nil
		}
	case operations.TypeArtistAliasAdd, operations.TypeArtistAliasRemove:
		if len(p.ids) != 1 || len(a.Bindings)+len(a.Assignments)+len(a.Ignores) != 0 || (a.Alias == nil && b.Alias == nil) {
			return nil
		}
	case operations.TypeArtistRename:
		if len(p.ids) != 1 || len(a.Bindings)+len(a.Assignments)+len(a.Ignores) != 0 ||
			!sameString(a.Artists[0].NameOperationID, &r.ID) || (b.Artists[0].DisplayName != nil && b.Artists[0].NameOperationID == nil) {
			return nil
		}
	case operations.TypeArtistCandidateIgnore:
		if len(p.ids) != 2 || p.ids[1] != change.OtherArtist.ID || len(a.Bindings)+len(a.Assignments) != 0 {
			return nil
		}
		changed := a.MergeSuppressionID != nil
		for i, old := range b.Ignores {
			new := a.Ignores[i]
			if !uuid.Valid(old.LeftKeyID) || !uuid.Valid(old.RightKeyID) || old.LeftKeyID >= old.RightKeyID ||
				old.ArtistKeyPair != new.ArtistKeyPair || !validOptionalID(old.OperationID) || (new.OperationID != nil) != *change.Ignored {
				return nil
			}
			if !sameString(old.OperationID, new.OperationID) {
				if new.OperationID != nil && (old.OperationID != nil || *new.OperationID != r.ID) {
					return nil
				}
				changed = true
			}
		}
		if !changed {
			return nil
		}
	default:
		return nil
	}
	return p
}

// 按原记录的键和次序重读意图。绑定缺行时读取初始路由，忽略缺行时操作 ID 为空。
// 列表一次读取整组记录，撤销在 CATP 和身份行锁内用同样的快照判断。
const artistSnapshotSQL = `SELECT o.id, jsonb_build_object(
 'schema_version',1,
 'merge_suppression_id',(SELECT s.id FROM curation_suppressions s WHERE s.id=(o.after_state->>'merge_suppression_id')::uuid AND s.operation_id=o.id AND s.subject='artist_merge'),
 'artists', COALESCE((SELECT jsonb_agg(to_jsonb(identity) ORDER BY item.ord)
   FROM jsonb_array_elements(o.after_state->'artists') WITH ORDINALITY item(v,ord)
   JOIN artists a ON a.id=(item.v->>'id')::uuid
   LEFT JOIN artist_profiles p ON p.artist_id=a.id LEFT JOIN artist_overrides ov ON ov.artist_id=a.id
   CROSS JOIN LATERAL (SELECT a.id,COALESCE(p.effective_display_name,a.initial_name) AS name,
     a.edit_revision AS revision,ov.display_name,ov.name_operation_id,ov.redirect_artist_id,ov.redirect_operation_id) identity),'[]'),
 'alias', (SELECT to_jsonb(m)-'name_hash' FROM artist_manual_aliases m
   WHERE m.id=coalesce(o.after_state->'alias'->>'id',o.before_state->'alias'->>'id')::uuid),
 'bindings', COALESCE((SELECT jsonb_agg(jsonb_build_object('key_id',k.id,'artist_id',COALESCE(b.artist_id,k.initial_artist_id),
     'operation_id',b.operation_id) ORDER BY item.ord)
   FROM jsonb_array_elements(o.after_state->'bindings') WITH ORDINALITY item(v,ord)
   JOIN artist_name_keys k ON k.id=(item.v->>'key_id')::uuid LEFT JOIN artist_name_bindings b ON b.key_id=k.id),'[]'),
 'assignments', COALESCE((SELECT jsonb_agg((to_jsonb(a)-'id') ORDER BY item.ord)
   FROM jsonb_array_elements(o.after_state->'assignments') WITH ORDINALITY item(v,ord)
   JOIN artist_assignment_overrides a ON a.key_id=(item.v->>'key_id')::uuid
     AND a.release_id IS NOT DISTINCT FROM (item.v->>'release_id')::uuid
     AND a.track_id IS NOT DISTINCT FROM (item.v->>'track_id')::uuid),'[]'),
 'ignores', COALESCE((SELECT jsonb_agg(item.v || jsonb_build_object('operation_id',i.operation_id) ORDER BY item.ord)
   FROM jsonb_array_elements(NULLIF(o.after_state->'ignores','null'::jsonb)) WITH ORDINALITY item(v,ord)
   LEFT JOIN artist_candidate_ignores i ON i.left_key_id=(item.v->>'left_key_id')::uuid
     AND i.right_key_id=(item.v->>'right_key_id')::uuid),'[]'))
 FROM operations o WHERE o.id=ANY($1::uuid[])`

const noLaterArtistOperationSQL = ` AND NOT EXISTS (SELECT 1 FROM operations r WHERE r.reverts_operation_id=o.id)
 AND NOT EXISTS (SELECT 1 FROM operations_artist_targets mine
 JOIN operations_artist_targets t ON t.artist_id=mine.artist_id AND t.operation_id<>mine.operation_id
 JOIN operations l ON l.id=t.operation_id WHERE mine.operation_id=o.id AND l.operation_type<>'revert'
 AND (l.created_at,l.id)>(o.created_at,o.id) AND NOT EXISTS(SELECT 1 FROM operations r WHERE r.reverts_operation_id=l.id))`

func (p *artistRevertPlan) matches(current artistRecordState) bool {
	a := p.after
	if len(current.Artists) != len(a.Artists) {
		return false
	}
	if !sameAlias(current.Alias, a.Alias) {
		return false
	}
	switch p.change.Kind {
	case operations.TypeArtistMerge:
		if current.Artists[0].RedirectArtistID != nil || !reflect.DeepEqual(current.Bindings, a.Bindings) ||
			!reflect.DeepEqual(current.Assignments, a.Assignments) {
			return false
		}
		for i := 1; i < len(a.Artists); i++ {
			if !sameString(current.Artists[i].RedirectArtistID, a.Artists[i].RedirectArtistID) ||
				!sameString(current.Artists[i].RedirectOperationID, a.Artists[i].RedirectOperationID) {
				return false
			}
		}
	case operations.TypeArtistRename:
		return sameString(current.Artists[0].DisplayName, a.Artists[0].DisplayName) && sameString(current.Artists[0].NameOperationID, a.Artists[0].NameOperationID)
	case operations.TypeArtistCandidateIgnore:
		if !sameString(current.MergeSuppressionID, a.MergeSuppressionID) || len(current.Ignores) != len(a.Ignores) {
			return false
		}
		for i, old := range p.before.Ignores {
			if !sameString(old.OperationID, a.Ignores[i].OperationID) && !sameString(current.Ignores[i].OperationID, a.Ignores[i].OperationID) {
				return false
			}
		}
	}
	return true
}

func sameAlias(a, b *artistAliasState) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID && a.ArtistID == b.ArtistID && a.Name == b.Name && sameString(a.OperationID, b.OperationID) && a.CreatedAt.Equal(b.CreatedAt)
}

func artistRevertible(ctx context.Context, q operations.Queryer, plans map[string]*artistRevertPlan) (map[string]artistRecordState, error) {
	result := map[string]artistRecordState{}
	if len(plans) == 0 {
		return result, nil
	}
	ids := make([]string, 0, len(plans))
	for id := range plans {
		ids = append(ids, id)
	}
	writers := map[string][]string{}
	for id, plan := range plans {
		if previous := plan.previousWriters(); len(previous) > 0 {
			writers[id] = previous
		}
	}
	references, err := json.Marshal(writers)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, artistSnapshotSQL+noLaterArtistOperationSQL+` AND NOT EXISTS (
 SELECT 1 FROM jsonb_array_elements_text($2::jsonb->o.id::text) prior(id)
 WHERE NOT EXISTS (SELECT 1 FROM operations w WHERE w.id=prior.id::uuid))
 AND (o.operation_type<>'artist_alias_remove' OR EXISTS (
 WITH RECURSIVE family(id) AS (SELECT o.target_id UNION SELECT ov.artist_id FROM artist_overrides ov JOIN family f ON ov.redirect_artist_id=f.id)
 SELECT FROM family WHERE id=(o.before_state->'alias'->>'artist_id')::uuid AND NOT EXISTS (
 SELECT FROM artist_manual_aliases m WHERE m.artist_id=family.id AND m.name_hash=sha256(convert_to(o.before_state->'alias'->>'name','UTF8')))))`, ids, references)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var state artistRecordState
		if err := json.Unmarshal(raw, &state); err != nil {
			return nil, err
		}
		if p := plans[id]; p.matches(state) {
			state.Changes = p.change
			result[id] = state
		}
	}
	return result, rows.Err()
}

// 目录和身份行已加锁。拆分可能另建身份，因此也核对拆分所取的名字键。
func (p *artistRevertPlan) forcedMergeState(ctx context.Context, tx *sql.Tx, r operations.Record) (artistRecordState, error) {
	var state artistRecordState
	var split bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT FROM operations_artist_targets t JOIN operations later ON later.id=t.operation_id
		WHERE t.artist_id=ANY($1::uuid[]) AND later.operation_type='artist_split'
		AND (later.created_at,later.id)>($2,$3::uuid)
		AND (t.artist_id=ANY($4::uuid[]) OR EXISTS (
			SELECT FROM jsonb_array_elements((later.after_state->'bindings') || (later.after_state->'assignments')) part
			JOIN jsonb_array_elements(($5::jsonb->'bindings') || ($5::jsonb->'assignments')) merged
			ON part->>'key_id'=merged->>'key_id')))`, p.ids, r.CreatedAt, r.ID, p.ids[1:], r.After).Scan(&split)
	if err != nil {
		return state, err
	}
	if split {
		return state, operations.Conflict("later_artist_split", i18n.T("后续拆分已涉及并入的艺人或署名。", "A later split affected a merged artist or their credits."))
	}
	var id string
	var raw []byte
	if err := tx.QueryRowContext(ctx, artistSnapshotSQL, []string{r.ID}).Scan(&id, &raw); err != nil {
		return state, err
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return state, err
	}
	if len(state.Artists) != len(p.after.Artists) {
		return state, operations.Conflict("artist_missing", i18n.T("合并涉及的艺人已不存在。", "An artist involved in the merge no longer exists."))
	}
	for i, artist := range state.Artists {
		expected := p.after.Artists[i]
		if !sameString(artist.RedirectArtistID, expected.RedirectArtistID) || !sameString(artist.RedirectOperationID, expected.RedirectOperationID) {
			return state, operations.Conflict("artist_redirect_changed", i18n.Tf("艺人 %[1]s 的合并去向已变化。",
				"The artist that \"%[2]s\" was merged into has changed.", artist.ID, artist.Name))
		}
	}
	if !p.matches(state) {
		return state, operations.Conflict("artist_mapping_changed", i18n.T("合并涉及的艺人署名归属已变化。", "The artist credits involved in the merge have been reassigned."))
	}
	state.Changes = p.change
	return state, nil
}

func artistRevertConflict() error {
	return operations.Conflict("revert_conflict", i18n.T("此艺人已有后续修改，无法撤销此次操作。", "This artist has changed since the operation, so it can't be undone."))
}

// 写回旧的 operation_id 会在提交时检查外键。先取得相应记录的 KEY SHARE，
// 避免另一笔撤销持有旧记录的 UPDATE 锁等待 CATP，同时本事务持有 CATP 等待旧记录。
func (p *artistRevertPlan) previousWriters() []string {
	ids := map[string]bool{}
	add := func(id *string) {
		if id != nil {
			ids[*id] = true
		}
	}
	switch p.change.Kind {
	case operations.TypeArtistMerge:
		for _, a := range p.before.Artists[1:] {
			add(a.RedirectOperationID)
		}
		for _, b := range p.before.Bindings {
			add(b.OperationID)
		}
		for _, a := range p.before.Assignments {
			add(a.OperationID)
		}
	case operations.TypeArtistRename:
		add(p.before.Artists[0].NameOperationID)
	case operations.TypeArtistAliasRemove:
		add(p.before.Alias.OperationID)
	case operations.TypeArtistCandidateIgnore:
		for i, pair := range p.before.Ignores {
			if !sameString(pair.OperationID, p.after.Ignores[i].OperationID) {
				add(pair.OperationID)
			}
		}
	}
	return slices.Collect(maps.Keys(ids))
}

func (k artistReverter) Revert(ctx context.Context, tx *sql.Tx, id string, r operations.Record) (operations.Outcome, error) {
	change, _ := decodeArtistChanges(r)
	p := decodeArtistRevert(r, change)
	if p != nil {
		if writers := p.previousWriters(); len(writers) > 0 {
			if _, err := tx.ExecContext(ctx, `SELECT id FROM operations WHERE id=ANY($1::uuid[]) ORDER BY id FOR KEY SHARE`, writers); err != nil {
				return operations.Outcome{}, err
			}
		}
	}
	if err := lockArtistCatalog(ctx, tx); err != nil {
		return operations.Outcome{}, err
	}
	if p == nil {
		return operations.Outcome{}, artistRevertConflict()
	}
	// lockArtists 会排序入参，快照中的主目标与来源次序不能变。
	forcedMerge := operations.ForcedRevert(ctx) && r.Type == operations.TypeArtistMerge
	if _, err := lockArtists(ctx, tx, slices.Clone(p.ids)...); err != nil {
		if status, _, _ := operations.Problem(err); status == 404 {
			if forcedMerge {
				return operations.Outcome{}, operations.Conflict("artist_missing", i18n.T("合并涉及的艺人已不存在。", "An artist involved in the merge no longer exists."))
			}
			return operations.Outcome{}, artistRevertConflict()
		}
		return operations.Outcome{}, err
	}
	candidates, err := artistRevertible(ctx, tx, map[string]*artistRevertPlan{r.ID: p})
	if err != nil {
		return operations.Outcome{}, err
	}
	current, ok := candidates[r.ID]
	if !ok && operations.FreshRedoID(ctx) != "" {
		var originalID string
		var raw []byte
		if err := tx.QueryRowContext(ctx, artistSnapshotSQL, []string{r.ID}).Scan(&originalID, &raw); err != nil {
			return operations.Outcome{}, err
		}
		if err := json.Unmarshal(raw, &current); err != nil {
			return operations.Outcome{}, err
		}
		if len(current.Artists) != len(p.ids) {
			return operations.Outcome{}, operations.Conflict("artist_missing", i18n.T("操作涉及的艺人已不存在。", "An artist involved in the operation no longer exists."))
		}
		current.Changes = p.change
	} else if !ok && forcedMerge {
		current, err = p.forcedMergeState(ctx, tx, r)
		if err != nil {
			return operations.Outcome{}, err
		}
	} else if !ok {
		return operations.Outcome{}, artistRevertConflict()
	}
	var releases []string
	if r.Type == operations.TypeArtistMerge {
		releases, _, err = affectedArtistReleases(ctx, tx, p.ids)
		if err != nil {
			return operations.Outcome{}, err
		}
	}
	var mapping map[string]string
	switch r.Type {
	case operations.TypeArtistMerge:
		releases, err = restoreArtistMerge(ctx, tx, r, p.ids, releases)
		mapping = map[string]string{}
		for _, old := range p.before.Artists[1:] {
			resolved := old.ID
			if old.RedirectArtistID != nil {
				resolved = *old.RedirectArtistID
			}
			mapping[old.ID] = resolved
		}
	case operations.TypeArtistAliasRemove:
		old := p.before.Alias
		_, err = tx.ExecContext(ctx, `INSERT INTO artist_manual_aliases(id,artist_id,name,name_hash,operation_id,created_at)
 VALUES($1,$2,$3,sha256(convert_to($3,'UTF8')),$4,$5)`, old.ID, old.ArtistID, old.Name, old.OperationID, old.CreatedAt)
	case operations.TypeArtistRename:
		old := p.before.Artists[0]
		_, err = tx.ExecContext(ctx, `UPDATE artist_overrides SET display_name=$2,name_operation_id=$3 WHERE artist_id=$1`, old.ID, old.DisplayName, old.NameOperationID)
	case operations.TypeArtistCandidateIgnore:
		if p.after.MergeSuppressionID != nil {
			var deleted string
			err = tx.QueryRowContext(ctx, `DELETE FROM curation_suppressions WHERE id=$1 AND operation_id=$2 AND subject='artist_merge' RETURNING id`, *p.after.MergeSuppressionID, r.ID).Scan(&deleted)
			if err == sql.ErrNoRows {
				return operations.Outcome{}, artistRevertConflict()
			}
		} else {
			err = restoreArtistIgnores(ctx, tx, p)
		}
	}
	if err != nil {
		return operations.Outcome{}, err
	}
	if p.after.Alias != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM artist_manual_aliases WHERE id=$1 AND operation_id=$2`, p.after.Alias.ID, r.ID); err != nil {
			return operations.Outcome{}, err
		}
	}
	if err = incrementArtists(ctx, tx, p.ids[:min(2, len(p.ids))]); err != nil {
		return operations.Outcome{}, err
	}
	if r.Type != operations.TypeArtistCandidateIgnore {
		if _, err = tx.ExecContext(ctx, `DELETE FROM artist_overrides WHERE artist_id=ANY($1::uuid[])
 AND display_name IS NULL AND name_operation_id IS NULL AND redirect_artist_id IS NULL AND redirect_operation_id IS NULL`, p.ids); err != nil {
			return operations.Outcome{}, err
		}
		if err = k.governance.refresh(ctx, tx, releases, p.ids, mapping); err != nil {
			return operations.Outcome{}, err
		}
	}
	if r.Type == operations.TypeArtistMerge && len(r.Origin) > 0 {
		var origin operations.Origin
		if err = json.Unmarshal(r.Origin, &origin); err != nil {
			return operations.Outcome{}, err
		}
		if origin.Source == "curation" {
			if k.suppressions == nil {
				return operations.Outcome{}, errors.New("artist merge suppression writer is required")
			}
			if err = k.suppressions.SuppressArtistMerge(ctx, tx, r.TargetID, p.change.Source.ID, id, operations.ActorID(ctx)); err != nil {
				return operations.Outcome{}, err
			}
		}
	}
	var originalID string
	var raw []byte
	if err := tx.QueryRowContext(ctx, artistSnapshotSQL, []string{r.ID}).Scan(&originalID, &raw); err != nil {
		return operations.Outcome{}, err
	}
	var restored artistRecordState
	if err := json.Unmarshal(raw, &restored); err != nil {
		return operations.Outcome{}, err
	}
	restored.Changes = p.change
	return operations.Outcome{TargetType: operations.TargetArtist, TargetID: r.TargetID, Targets: artistTargets(p.ids[1:]...),
		RevertDetails: operations.ForcedRevertDetails{Forced: !ok}, ExpectedRevision: current.Artists[0].Revision, ResultRevision: restored.Artists[0].Revision, Before: current, After: restored}, nil
}

// restoreArtistMerge 恢复合并前的意图，返回需要重建署名的发行。targetReleases 是撤销前保留方名下的全部发行。
func restoreArtistMerge(ctx context.Context, tx *sql.Tx, r operations.Record, ids, targetReleases []string) ([]string, error) {
	// 所有恢复都定位原操作写下的行；无原绑定时删除覆盖，重新使用该键的初始路由。
	const bindings = `jsonb_to_recordset($1::jsonb->'bindings') b(key_id uuid,artist_id uuid,operation_id uuid)`
	queries := []string{
		`DELETE FROM artist_name_bindings a USING ` + bindings + ` WHERE a.key_id=b.key_id AND a.operation_id=$2 AND b.operation_id IS NULL`,
		`UPDATE artist_name_bindings a SET artist_id=b.artist_id,operation_id=b.operation_id FROM ` + bindings +
			` WHERE a.key_id=b.key_id AND a.operation_id=$2 AND b.operation_id IS NOT NULL`,
		`UPDATE artist_assignment_overrides a SET artist_id=b.artist_id,operation_id=b.operation_id
 FROM jsonb_to_recordset($1::jsonb->'assignments') b(release_id uuid,track_id uuid,key_id uuid,artist_id uuid,operation_id uuid)
 WHERE a.key_id=b.key_id AND a.release_id IS NOT DISTINCT FROM b.release_id AND a.track_id IS NOT DISTINCT FROM b.track_id AND a.operation_id=$2`,
		`UPDATE artist_overrides a SET redirect_artist_id=b.redirect_artist_id,redirect_operation_id=b.redirect_operation_id
 FROM jsonb_to_recordset($1::jsonb->'artists') b(id uuid,redirect_artist_id uuid,redirect_operation_id uuid)
 WHERE a.artist_id=b.id AND a.redirect_operation_id=$2`,
	}
	for _, query := range queries {
		if _, err := tx.ExecContext(ctx, query, r.Before, r.ID); err != nil {
			return nil, err
		}
	}
	widen, err := mergeChangesProtectedNames(ctx, tx, ids[0], ids[1])
	if err != nil || widen {
		return targetReleases, err
	}
	// 恢复的绑定、覆盖与重定向都指回来源方的身份，其余署名仍归保留方。
	return routedArtistReleases(ctx, tx, ids[1:])
}

func restoreArtistIgnores(ctx context.Context, tx *sql.Tx, p *artistRevertPlan) error {
	changed := []artistIgnoreState{}
	for i, old := range p.before.Ignores {
		if !sameString(old.OperationID, p.after.Ignores[i].OperationID) {
			changed = append(changed, old)
		}
	}
	raw, err := json.Marshal(changed)
	if err != nil {
		return err
	}
	const pairs = `jsonb_to_recordset($1::jsonb) p(left_key_id uuid,right_key_id uuid,operation_id uuid)`
	query := `INSERT INTO artist_candidate_ignores(left_key_id,right_key_id,operation_id) SELECT p.left_key_id,p.right_key_id,p.operation_id FROM ` + pairs
	if *p.change.Ignored {
		query = `DELETE FROM artist_candidate_ignores i USING ` + pairs + ` WHERE i.left_key_id=p.left_key_id AND i.right_key_id=p.right_key_id`
	}
	_, err = tx.ExecContext(ctx, query, raw)
	return err
}
