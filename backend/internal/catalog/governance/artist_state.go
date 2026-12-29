package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/fieldlayers"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// ArtistResolutionRefresher 由 app 注入个人收藏能力；治理不访问 personal 私有表。
type ArtistResolutionRefresher interface {
	RefreshArtistResolution(context.Context, *sql.Tx, map[string]string) error
}

// ArtistGovernance 集中治理所需的跨能力端口，没有全局可变服务。
type ArtistGovernance struct{ resolution ArtistResolutionRefresher }

func NewArtistGovernance(resolution ArtistResolutionRefresher) *ArtistGovernance {
	if shared, ok := resolution.(*ArtistGovernance); ok {
		return shared
	}
	return &ArtistGovernance{resolution: resolution}
}

func lockArtistCatalog(ctx context.Context, tx *sql.Tx) error {
	if err := writegate.Lock(ctx, tx); err != nil {
		return err
	}
	ready, err := artistgraph.Ready(ctx, tx)
	if err != nil {
		return err
	}
	if !ready {
		return operations.Conflict("artist_catalog_not_ready", i18n.T("艺人资料正在整理。请稍后重试。", "Artist information is being updated. Try again later."))
	}
	return nil
}

type artistIdentity struct {
	ID                  string  `json:"id"`
	Name                string  `json:"name"`
	Revision            int64   `json:"revision"`
	DisplayName         *string `json:"display_name"`
	RedirectArtistID    *string `json:"redirect_artist_id"`
	NameOperationID     *string `json:"name_operation_id"`
	RedirectOperationID *string `json:"redirect_operation_id"`
}

func loadArtistIdentities(ctx context.Context, q operations.Queryer, ids []string) (map[string]artistIdentity, error) {
	rows, err := q.QueryContext(ctx, `SELECT a.id::text,COALESCE(p.effective_display_name,a.initial_name),a.edit_revision,
 o.display_name,o.redirect_artist_id::text,o.name_operation_id::text,o.redirect_operation_id::text
 FROM artists a LEFT JOIN artist_profiles p ON p.artist_id=a.id LEFT JOIN artist_overrides o ON o.artist_id=a.id
 WHERE a.id=ANY($1::text[]::uuid[]) ORDER BY a.id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]artistIdentity{}
	for rows.Next() {
		var a artistIdentity
		if err := rows.Scan(&a.ID, &a.Name, &a.Revision, &a.DisplayName, &a.RedirectArtistID, &a.NameOperationID, &a.RedirectOperationID); err != nil {
			return nil, err
		}
		out[a.ID] = a
	}
	return out, rows.Err()
}
func lockArtists(ctx context.Context, tx *sql.Tx, ids ...string) (map[string]artistIdentity, error) {
	sort.Strings(ids)
	rows, err := tx.QueryContext(ctx, `SELECT id::text FROM artists WHERE id=ANY($1::text[]::uuid[]) ORDER BY id FOR UPDATE`, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	result, err := loadArtistIdentities(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, ok := result[id]; !ok {
			return nil, operations.NotFound("not_found", i18n.T("艺人不存在。", "Artist not found."))
		}
	}
	return result, nil
}
func checkArtist(a artistIdentity, revision int64, allowRedirect bool) error {
	if a.Revision != revision {
		return operations.Conflict("revision_conflict", i18n.T("艺人信息已更新。请刷新后重试。", "This artist has been updated. Refresh the page and try again."))
	}
	if !allowRedirect && a.RedirectArtistID != nil {
		return operations.Conflict("artist_redirected", i18n.T("艺人已合并。请刷新后重试。", "This artist has been merged. Refresh the page and try again."))
	}
	return nil
}

type artistBindingState struct {
	KeyID       string  `json:"key_id"`
	ArtistID    string  `json:"artist_id"`
	OperationID *string `json:"operation_id"`
}
type artistAssignmentState struct {
	ReleaseID   *string `json:"release_id"`
	TrackID     *string `json:"track_id"`
	KeyID       string  `json:"key_id"`
	ArtistID    string  `json:"artist_id"`
	OperationID *string `json:"operation_id"`
}
type artistIgnoreState struct {
	ArtistKeyPair
	OperationID *string `json:"operation_id"`
}
type artistRecordState struct {
	MergeSuppressionID *string                 `json:"merge_suppression_id,omitempty"`
	SchemaVersion      int                     `json:"schema_version"`
	Artists            []artistIdentity        `json:"artists"`
	Bindings           []artistBindingState    `json:"bindings"`
	Assignments        []artistAssignmentState `json:"assignments"`
	Ignores            []artistIgnoreState     `json:"ignores,omitempty"`
	Alias              *artistAliasState       `json:"alias,omitempty"`
	Changes            any                     `json:"changes,omitempty"`
}

func emptyArtistState() artistRecordState {
	return artistRecordState{SchemaVersion: 1, Artists: []artistIdentity{}, Bindings: []artistBindingState{}, Assignments: []artistAssignmentState{}}
}
func boundedArtistState(state artistRecordState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if len(raw) > 8*1024*1024 {
		return artistScopeTooLarge()
	}
	return nil
}

// 原路由可以直接属于目标，也可以经过一层已扁平化的重定向。
const mappedArtistsCTE = `WITH mapped_artists(id) AS (
 SELECT $1::uuid WHERE NOT EXISTS (SELECT FROM artist_overrides WHERE artist_id=$1 AND redirect_artist_id IS NOT NULL)
 UNION ALL SELECT artist_id FROM artist_overrides WHERE redirect_artist_id=$1
) `

// loadArtistMappings 读取当前实际归属于 artist 的所有持久名字路由和作用域，记录旧身份而非只存数量。
func loadArtistMappings(ctx context.Context, q operations.Queryer, id string) (artistRecordState, error) {
	state := emptyArtistState()
	rows, err := q.QueryContext(ctx, mappedArtistsCTE+`SELECT key_id,artist_id,operation_id FROM (
 SELECT b.key_id,b.artist_id,b.operation_id FROM mapped_artists a JOIN artist_name_bindings b ON b.artist_id=a.id
 UNION ALL
 SELECT k.id,k.initial_artist_id,NULL FROM mapped_artists a JOIN artist_name_keys k ON k.initial_artist_id=a.id
 WHERE NOT EXISTS (SELECT FROM artist_name_bindings b WHERE b.key_id=k.id)
 ) bindings ORDER BY key_id LIMIT 1001`, id)
	if err != nil {
		return state, err
	}
	for rows.Next() {
		var b artistBindingState
		if err := rows.Scan(&b.KeyID, &b.ArtistID, &b.OperationID); err != nil {
			rows.Close()
			return state, err
		}
		state.Bindings = append(state.Bindings, b)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return state, err
	}
	if len(state.Bindings) > maxArtistBindings {
		return state, artistScopeTooLarge()
	}
	rows, err = q.QueryContext(ctx, mappedArtistsCTE+`SELECT a.release_id,a.track_id,a.key_id,a.artist_id,a.operation_id
 FROM mapped_artists m JOIN artist_assignment_overrides a ON a.artist_id=m.id
 ORDER BY a.release_id NULLS FIRST,a.track_id NULLS FIRST,a.key_id LIMIT 10001`, id)
	if err != nil {
		return state, err
	}
	for rows.Next() {
		var a artistAssignmentState
		if err := rows.Scan(&a.ReleaseID, &a.TrackID, &a.KeyID, &a.ArtistID, &a.OperationID); err != nil {
			rows.Close()
			return state, err
		}
		state.Assignments = append(state.Assignments, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return state, err
	}
	if len(state.Assignments) > maxArtistOverrides {
		return state, artistScopeTooLarge()
	}
	return state, nil
}
func affectedArtistReleases(ctx context.Context, q operations.Queryer, ids []string) ([]string, int, error) {
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT COALESCE(e.release_id,m.release_id)::text
 FROM artist_effective_credits e LEFT JOIN tracks t ON t.id=e.track_id LEFT JOIN media m ON m.id=t.medium_id
 WHERE e.artist_id=ANY($1::text[]::uuid[]) ORDER BY 1 LIMIT 100001`, ids)
	if err != nil {
		return nil, 0, err
	}
	var releases []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, 0, err
		}
		releases = append(releases, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, 0, err
	}
	if len(releases) > maxArtistTracks {
		return nil, 0, artistScopeTooLarge()
	}
	tracks, err := countArtistParticipants(ctx, q, ids, nil, nil)
	return releases, tracks, err
}

// routedArtistReleases 按当前的绑定与覆盖，取署名直接归给这些身份（不看重定向）的发行。
func routedArtistReleases(ctx context.Context, q operations.Queryer, ids []string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `WITH members AS (SELECT DISTINCT id FROM unnest($1::uuid[]) ids(id)),
 route_keys AS MATERIALIZED (`+artistRouteKeysSQL+`)
 SELECT DISTINCT c.owner_id::text FROM route_keys r JOIN artist_name_keys k ON k.id=r.id JOIN artist_names n ON n.key_id=k.id
 CROSS JOIN LATERAL (
 SELECT e.track_id,COALESCE(e.release_id,m.release_id) AS owner_id FROM artist_effective_credits e
 LEFT JOIN tracks t ON t.id=e.track_id LEFT JOIN media m ON m.id=t.medium_id WHERE e.name_id=n.id OFFSET 0
 ) c
 LEFT JOIN artist_assignment_overrides ta ON ta.track_id=c.track_id AND ta.key_id=k.id
 LEFT JOIN artist_assignment_overrides ra ON ra.release_id=c.owner_id AND ra.key_id=k.id
 LEFT JOIN artist_name_bindings binding ON binding.key_id=k.id
 JOIN members m ON m.id=COALESCE(ta.artist_id,ra.artist_id,binding.artist_id,k.initial_artist_id) ORDER BY 1`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var releases []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		releases = append(releases, id)
	}
	return releases, rows.Err()
}

// mergeChangesProtectedNames 判断合并或撤销合并是否可能改变角色署名的整名保护，双方须处于分开的状态。
// 有 MusicBrainz 对应的艺人，名字在角色署名里不拆。只有一方有对应时，合并让另一方的名字也受保护，撤销则相反；
// 其中带连接符的名字会改变保留方发行的拆分结果，须按双方的全部发行重建。
func mergeChangesProtectedNames(ctx context.Context, q operations.Queryer, a, b string) (bool, error) {
	var changes bool
	err := q.QueryRowContext(ctx, `WITH members(root,id) AS (
 SELECT id,id FROM unnest(ARRAY[$1,$2]::uuid[]) roots(id)
 UNION ALL SELECT redirect_artist_id,artist_id FROM artist_overrides WHERE redirect_artist_id IN ($1::uuid,$2::uuid)
 ) SELECT (SELECT count(DISTINCT m.root) FROM members m JOIN external_links l ON l.object_id=m.id
 WHERE l.object_type='artist' AND l.source='musicbrainz')=1
 AND EXISTS(SELECT FROM members m JOIN artist_search_names s ON s.artist_id=m.id
 WHERE s.manual_alias_id IS NULL AND s.normalized_value ~ $3)`, a, b, metadata.RoleCreditJoinPattern).Scan(&changes)
	return changes, err
}

// RefreshFieldLayers 用于整理事务中范围或出处变化后的同步重算。
func RefreshFieldLayers(ctx context.Context, tx *sql.Tx, ids []string) error {
	return fieldlayers.RefreshReleases(ctx, tx, ids)
}
func RefreshReleaseFields(ctx context.Context, tx *sql.Tx, id string) error {
	ids := []string{id}
	return projections.Refresh(ctx, tx, projections.Changes{Releases: ids, ArtistReleases: ids, SearchReleases: ids})
}
func (g *ArtistGovernance) refresh(ctx context.Context, tx *sql.Tx, releases []string, artistIDs []string, mapping map[string]string) error {
	if err := artistgraph.Refresh(ctx, tx, releases); err != nil {
		return err
	}
	if err := artistgraph.RefreshProfiles(ctx, tx, artistIDs); err != nil {
		return err
	}
	// 艺人治理不改发行文本；别名搜索由 profiles 的搜索投影和有效署名联结传播。
	if len(mapping) > 0 {
		return g.RefreshArtistResolution(ctx, tx, mapping)
	}
	return nil
}

// RefreshArtistResolution 使既有接收收藏解析端口的装配入口也能复用同一治理实例。
func (g *ArtistGovernance) RefreshArtistResolution(ctx context.Context, tx *sql.Tx, mapping map[string]string) error {
	if g == nil || g.resolution == nil {
		return errors.New("artist resolution refresher is required")
	}
	return g.resolution.RefreshArtistResolution(ctx, tx, mapping)
}

func incrementArtists(ctx context.Context, tx *sql.Tx, ids []string) error {
	_, err := tx.ExecContext(ctx, `UPDATE artists SET edit_revision=edit_revision+1 WHERE id=ANY($1::text[]::uuid[])`, ids)
	return err
}
func artistNameSnapshot(a artistIdentity) map[string]string {
	return map[string]string{"id": a.ID, "name": a.Name}
}
func artistTargets(ids ...string) []operations.Target {
	out := make([]operations.Target, 0, len(ids))
	for _, id := range ids {
		out = append(out, operations.Target{Type: operations.TargetArtist, ID: id})
	}
	return out
}
