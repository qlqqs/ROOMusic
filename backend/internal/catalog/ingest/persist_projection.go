package ingest

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
)

// 发行的扫描字段、决定及碟序在保存中分多步替换，封面又在回调中绑定。
// 保留各投影读取的值，批末只比较第一次成功写入之前和最后一次写入之后的状态。
type releaseInputs struct {
	fields, artists, search, layout, attention string
}

// 扫描字段复用 catalog_release_scan_fields。决定证据、艺人、搜索及待关注输入分别与
// catalog_layer_values、artistgraph.refreshFacts、searchindex.loadReleaseValues 及 catalog_refresh_attention 同步。
func readReleaseInputs(ctx context.Context, tx *sql.Tx, ids []string) (map[string]releaseInputs, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id::text,
 jsonb_build_array(f.v,extra.v,d.evidence)::text,
 jsonb_build_array(r.artist,r.album_artist,d.artist_source,d.album_artist)::text,
 jsonb_build_array(r.title,r.artist,r.album_artist,r.label,r.catalog_number,d.title,d.album_artist)::text,
 coalesce((SELECT jsonb_agg(jsonb_build_array(m.id,m.release_id,m.origin_release_id,m.position,m.origin_position) ORDER BY m.id)
 FROM media m WHERE m.release_id=r.id OR m.origin_release_id=r.id),'[]')::text,
 jsonb_build_array(r.relative_directory,d.issues,
 (SELECT jsonb_build_array(reason,source_refs) FROM release_grouping_evidence WHERE release_id=r.id AND nullif(btrim(reason),'') IS NOT NULL),
 (SELECT jsonb_agg(jsonb_build_array(relative_path,width,height) ORDER BY relative_path COLLATE "C") FROM release_attachments WHERE release_id=r.id AND kind='image'))::text
 FROM releases r CROSS JOIN LATERAL (SELECT catalog_release_scan_fields(r) v OFFSET 0) f
 CROSS JOIN LATERAL (SELECT jsonb_object_agg(field,value) v FROM release_scan_values
 WHERE release_id=r.id AND field NOT IN ('status','language','script')) extra
 CROSS JOIN LATERAL (SELECT
 jsonb_object_agg(field_key,jsonb_build_array(selected_source,selected_value,candidates,rule_id,reason))
 FILTER (WHERE f.v ? (CASE field_key WHEN 'album_type' THEN 'album_types' ELSE field_key END) OR extra.v ? field_key) evidence,
 max(selected_source) FILTER(WHERE field_key='artist') artist_source,
 jsonb_agg(jsonb_build_array(selected_source,selected_value)) FILTER(WHERE field_key='album_artist') album_artist,
 jsonb_agg(jsonb_build_array(selected_source,selected_value)) FILTER(WHERE field_key='title') title,
 jsonb_object_agg(field_key,to_jsonb(d)-ARRAY['id','release_id','scan_run_id','observed_at'])
 FILTER (WHERE rule_id='album_artist_roster_v1' OR action='uncertain_apply') issues
 FROM release_field_decisions d WHERE release_id=r.id) d
 WHERE r.id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]releaseInputs, len(ids))
	for rows.Next() {
		var id string
		var r releaseInputs
		if err := rows.Scan(&id, &r.fields, &r.artists, &r.search, &r.layout, &r.attention); err != nil {
			return nil, err
		}
		result[id] = r
	}
	return result, rows.Err()
}

func releaseChanges(ctx context.Context, tx *sql.Tx, before map[string]releaseInputs) (projections.Changes, error) {
	var ids []string
	for id := range before {
		ids = append(ids, id)
	}
	after, err := readReleaseInputs(ctx, tx, ids)
	var c projections.Changes
	if err != nil {
		return c, err
	}
	for id, old := range before {
		current := after[id]
		layout := old.layout != current.layout
		if layout || old.fields != current.fields {
			c.Releases = append(c.Releases, id)
		} else if old.attention != current.attention {
			c.AttentionReleases = append(c.AttentionReleases, id)
		}
		if layout || old.artists != current.artists {
			c.ArtistReleases = append(c.ArtistReleases, id)
		}
		if layout {
			c.SearchReleases = append(c.SearchReleases, id)
		} else if old.search != current.search {
			c.CheckSearchReleases = append(c.CheckSearchReleases, id)
		}
	}
	return c, nil
}

type trackChanges struct {
	fields, artists, attention, membership bool
	search, checkSearch, visibility        []string
}

func (d *trackChanges) projections(release string, affected []string) projections.Changes {
	c := projections.Changes{SearchTracks: d.search, CheckSearchTracks: d.checkSearch, VisibilityTracks: d.visibility}
	if d.membership || len(d.visibility) > 0 {
		c.Releases, c.ArtistReleases, c.SearchReleases = affected, affected, affected
		return c
	}
	if d.fields {
		c.Releases = []string{release}
	} else if d.attention {
		c.AttentionReleases = []string{release}
	}
	if d.artists {
		c.ArtistReleases = []string{release}
	}
	return c
}

// 子表只返回实际增删的行。相同署名仅改变 detail/source 时，抵消两侧相同的搜索输入。
type childInput struct{ track, field, artist, search string }
type childDelta map[childInput]int

func (d childDelta) apply(changes *trackChanges) {
	for row, n := range d {
		if n == 0 {
			continue
		}
		changes.fields = changes.fields || row.field != ""
		changes.artists = changes.artists || row.artist != ""
		if row.search != "" {
			changes.checkSearch = append(changes.checkSearch, row.track)
		}
	}
}

func (b *CandidateBatch) collectReleaseInputs(s savedCandidate) {
	if b.before == nil {
		b.before = map[string]releaseInputs{}
	}
	for id, state := range s.before {
		if _, ok := b.before[id]; !ok {
			b.before[id] = state
		}
	}
}

func (c *trackChanges) newTracks(rows []trackRow) {
	for _, r := range rows {
		c.search = append(c.search, r.ID)
	}
	c.membership = len(rows) > 0
}
