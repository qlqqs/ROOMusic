package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

var orderCapabilities = []sources.Capability{
	sources.Identification, sources.CoverArt, sources.LyricsLookup, sources.ArtistImageLookup, sources.ArtistBioLookup, sources.ReleaseDescriptionLookup,
}

var builtinOrder = map[sources.Capability][]string{
	sources.Identification:           {"musicbrainz"},
	sources.CoverArt:                 {"coverartarchive"},
	sources.LyricsLookup:             {"lrclib"},
	sources.ArtistImageLookup:        {"fanarttv", "theaudiodb", "commons"},
	sources.ReleaseDescriptionLookup: {"wikipedia", "theaudiodb"},
	sources.ArtistBioLookup:          {"wikipedia", "theaudiodb"},
}

type OrderedSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type SourceOrder struct {
	Capability sources.Capability `json:"capability"`
	Version    int64              `json:"version"`
	Sources    []OrderedSource    `json:"sources"`
}

func (o SourceOrder) ids() []string {
	ids := make([]string, 0, len(o.Sources))
	for _, source := range o.Sources {
		ids = append(ids, source.ID)
	}
	return ids
}

// Order 返回该能力当前的取用先后，来源闸门仍在实际调用时检查。
func (s *Sources) Order(ctx context.Context, capability sources.Capability) ([]string, error) {
	item, err := s.loadOrder(ctx, s.db, capability)
	return item.ids(), err
}

// DefaultOrder 返回注册来源的默认先后，供艺人简介保留默认的语言优先规则。
func (s *Sources) DefaultOrder(capability sources.Capability) []string {
	return append(s.builtinOrder(capability).ids(), s.PluginIDs(capability)...)
}

func (s *Sources) builtinOrder(capability sources.Capability) SourceOrder {
	item := SourceOrder{Capability: capability, Sources: []OrderedSource{}}
	for _, id := range builtinOrder[capability] {
		for _, reg := range s.registered {
			if reg.Declaration.ID == id {
				item.Sources = append(item.Sources, OrderedSource{ID: id, Name: reg.Declaration.Name})
				break
			}
		}
	}
	return item
}

type sourceOrderQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Sources) loadOrder(ctx context.Context, q sourceOrderQueryer, capability sources.Capability) (SourceOrder, error) {
	item := s.builtinOrder(capability)
	var positionsJSON, pluginsJSON []byte
	err := q.QueryRowContext(ctx, `SELECT version,
        to_jsonb(ARRAY(SELECT source FROM curation_source_order o WHERE o.capability=v.capability ORDER BY position)),
        COALESCE((SELECT jsonb_agg(jsonb_build_object('id',source,'name',name) ORDER BY installed_at,source)
            FROM curation_plugin_order_sources p WHERE p.capability=v.capability), '[]'::jsonb)
        FROM curation_source_order_versions v WHERE v.capability=$1`, capability).Scan(&item.Version, &positionsJSON, &pluginsJSON)
	if err != nil {
		return SourceOrder{}, err
	}
	var positions []string
	var plugins []OrderedSource
	if err = json.Unmarshal(positionsJSON, &positions); err != nil {
		return SourceOrder{}, err
	}
	if err = json.Unmarshal(pluginsJSON, &plugins); err != nil {
		return SourceOrder{}, err
	}
	defaults := append(item.Sources, plugins...)
	byID := make(map[string]OrderedSource, len(defaults))
	for _, source := range defaults {
		byID[source.ID] = source
	}
	item.Sources = make([]OrderedSource, 0, len(defaults))
	appendSource := func(id string) {
		if source, ok := byID[id]; ok {
			item.Sources = append(item.Sources, source)
			delete(byID, id)
		}
	}
	for _, id := range positions {
		appendSource(id)
	}
	for _, source := range defaults {
		appendSource(source.ID)
	}
	return item, nil
}

type MatchSource struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Enabled        bool    `json:"enabled"`
	Active         bool    `json:"active"`
	InactiveReason *string `json:"inactive_reason"`
}

func (s *Sources) MatchSources(ctx context.Context) ([]MatchSource, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	items, err := s.matchSources(ctx, tx)
	if err != nil {
		return nil, err
	}
	return items, tx.Commit()
}

func (s *Sources) matchSources(ctx context.Context, tx *sql.Tx) ([]MatchSource, error) {
	order, err := s.loadOrder(ctx, tx, sources.Identification)
	if err != nil {
		return nil, err
	}
	settings, err := loadSettings(ctx, tx)
	if err != nil {
		return nil, err
	}
	items := make([]MatchSource, 0, len(order.Sources))
	for _, source := range order.Sources {
		row := MatchSource{ID: source.ID, Name: source.Name}
		if reg, ok := s.lookup(source.ID); ok {
			state, err := s.sourceState(ctx, tx, reg, settings)
			if err != nil {
				return nil, err
			}
			row.Enabled, row.Active, row.InactiveReason = state.Enabled, state.Active, state.InactiveReason
		} else {
			// 已安装记录可能先于运行时登记可见。
			err := tx.QueryRowContext(ctx, `SELECT coalesce(c.enabled,false),coalesce(nullif(p.disabled_reason,''),'source_unavailable')
   FROM source_plugins p LEFT JOIN curation_source_settings c ON c.source='plugin:'||p.id WHERE 'plugin:'||p.id=$1`, source.ID).Scan(&row.Enabled, &row.InactiveReason)
			if err != nil {
				return nil, err
			}
		}
		items = append(items, row)
	}
	return items, nil
}

func (s *Sources) ListOrders(ctx context.Context) ([]SourceOrder, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	items := make([]SourceOrder, 0, len(orderCapabilities))
	for _, capability := range orderCapabilities {
		item, err := s.loadOrder(ctx, tx, capability)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, tx.Commit()
}

func (s *Sources) SetOrder(ctx context.Context, capabilityName string, version int64, ids []string) (SourceOrder, error) {
	capability := sources.Capability(capabilityName)
	if !slices.Contains(orderCapabilities, capability) {
		return SourceOrder{}, operations.Invalid("invalid_input", i18n.T("来源能力无效。", "The source capability is invalid."))
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SourceOrder{}, err
	}
	defer tx.Rollback()
	// 校验与保存使用同一套来源；安装、替换和删除在本事务后修改插件登记。
	if _, err := tx.ExecContext(ctx, `LOCK TABLE source_plugins IN SHARE MODE`); err != nil {
		return SourceOrder{}, err
	}
	if capability == sources.Identification {
		if err := catalog.AcquireArtistWriteGate(ctx, tx); err != nil {
			return SourceOrder{}, err
		}
	}
	var current int64
	if err := tx.QueryRowContext(ctx, `SELECT version FROM curation_source_order_versions WHERE capability=$1 FOR UPDATE`, capability).Scan(&current); err != nil {
		return SourceOrder{}, err
	}
	if version != current {
		return SourceOrder{}, operations.Conflict("order_conflict", i18n.T("来源先后已更新。请刷新设置。", "The source order has been updated. Refresh the settings."))
	}
	item, err := s.loadOrder(ctx, tx, capability)
	if err != nil {
		return SourceOrder{}, err
	}
	ordered, err := item.reordered(ids)
	if err != nil {
		return SourceOrder{}, err
	}
	if slices.Equal(item.ids(), ids) {
		return item, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM curation_source_order WHERE capability=$1`, capability); err != nil {
		return SourceOrder{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO curation_source_order (capability,source,position)
        SELECT $1,id,ordinality-1 FROM unnest($2::text[]) WITH ORDINALITY AS input(id,ordinality)`, capability, ids); err != nil {
		return SourceOrder{}, err
	}
	if err := tx.QueryRowContext(ctx, `UPDATE curation_source_order_versions SET version=version+1 WHERE capability=$1 RETURNING version`, capability).Scan(&ordered.Version); err != nil {
		return SourceOrder{}, err
	}
	if capability == sources.Identification {
		if _, err := tx.ExecContext(ctx, `SELECT catalog_mark_external_order_refresh()`); err != nil {
			return SourceOrder{}, err
		}
	}
	return ordered, tx.Commit()
}

func (o SourceOrder) reordered(ids []string) (SourceOrder, error) {
	invalid := operations.Invalid("invalid_input", i18n.T("请提交支持此功能的全部来源，每个来源只能出现一次。", "Include every source that supports this feature exactly once."))
	if len(ids) != len(o.Sources) {
		return SourceOrder{}, invalid
	}
	byID := make(map[string]OrderedSource, len(o.Sources))
	for _, source := range o.Sources {
		byID[source.ID] = source
	}
	o.Sources = make([]OrderedSource, 0, len(ids))
	for _, id := range ids {
		source, ok := byID[id]
		if !ok {
			return SourceOrder{}, invalid
		}
		o.Sources = append(o.Sources, source)
		delete(byID, id)
	}
	return o, nil
}
