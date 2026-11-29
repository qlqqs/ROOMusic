package app

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/devices/upnp"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
)

type stewardPreviewNames struct {
	db      *sql.DB
	devices *upnp.Service
	backups *backup.Service
}

var previewNameQueries = map[string]string{
	"release": `SELECT title FROM release_effective WHERE id=$1`,
	"track":   `SELECT title FROM track_effective WHERE id=$1`,
	"artist": `SELECT COALESCE(p.effective_display_name, a.initial_name) FROM artists a
		LEFT JOIN artist_profiles p ON p.artist_id=a.id WHERE a.id=$1`,
	"alias":        `SELECT name FROM artist_manual_aliases WHERE id=$1`,
	"name_key":     `SELECT spelling FROM artist_names WHERE key_id=$1 ORDER BY spelling,id LIMIT 1`,
	"user":         `SELECT username FROM users WHERE id=$1`,
	"plugin":       `SELECT manifest->>'name' FROM source_plugins WHERE id=$1`,
	"library_root": `SELECT path FROM library_roots WHERE id=$1`,
	"scan":         `SELECT '扫描 · ' || to_char(started_at AT TIME ZONE 'UTC','YYYY-MM-DD HH24:MI "UTC"') FROM scan_runs WHERE id=$1`,
	"batch":        `SELECT to_char(opened_at AT TIME ZONE 'UTC','YYYY-MM-DD HH24:MI "UTC"') FROM curation_batches WHERE id=$1`,
}

var previewTargetQueries = map[string]string{
	"exception": `SELECT p.target_type,COALESCE(p.artist_id,p.target_id)::text FROM curation_model_exceptions e
		JOIN curation_pending_items p ON p.id=e.pending_item_id WHERE e.id=$1`,
	"shelved":     `SELECT target_type,COALESCE(artist_id,target_id)::text FROM curation_pending_items WHERE id=$1`,
	"suppression": `SELECT target_type,target_id::text FROM curation_suppressions WHERE id=$1`,
	"operation":   `SELECT target_type,target_id::text FROM operations WHERE id=$1`,
}

func (n stewardPreviewNames) Name(ctx context.Context, kind, id string) (string, bool, error) {
	switch kind {
	case "source":
		if product := apitools.SourceProductName(id); product != "" {
			return product, true, nil
		}
		pluginID, ok := strings.CutPrefix(id, "plugin:")
		if !ok {
			return "", false, nil
		}
		kind, id = "plugin", pluginID
	case "backup":
		if n.backups == nil {
			return "", false, nil
		}
		file, info, err := n.backups.OpenBackup(id)
		if errors.Is(err, backup.ErrNotFound) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		return info.Name(), true, file.Close()
	case "lan_device":
		if n.devices == nil || n.db == nil {
			return "", false, nil
		}
		items, err := n.devices.Devices(ctx)
		if err != nil {
			return "", false, err
		}
		for _, device := range items {
			if device.UDN == id {
				return device.Name, true, nil
			}
		}
		return "", false, nil
	}

	if n.db == nil {
		return "", false, nil
	}
	// 搁置项、例外和操作记录引用实际曲库对象，沿用该对象的显示名。
	if query := previewTargetQueries[kind]; query != "" {
		err := n.db.QueryRowContext(ctx, query, id).Scan(&kind, &id)
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
	}
	if kind == "release_group" {
		items, err := catalog.NewStore(n.db).LoadReleaseGroupSummaries(ctx, []string{id})
		if err != nil {
			return "", false, err
		}
		if group := items[strings.ToLower(id)]; group.Representative != nil {
			return group.Representative.AlbumTitle, true, nil
		}
		return "", false, nil
	}
	query := previewNameQueries[kind]
	if query == "" {
		return "", false, nil
	}
	var name string
	err := n.db.QueryRowContext(ctx, query, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if kind == "library_root" {
		name = filepath.Base(name)
	}
	return name, name != "", nil
}
