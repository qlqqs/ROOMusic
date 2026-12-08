package ingest

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

type observationRow struct {
	TrackID string `json:"track_id"`
	fieldObservation
}

type identifierRow struct {
	TrackID string `json:"track_id"`
	metadata.Identifier
	Ordinal int `json:"ordinal"`
}

type fileIDRow struct {
	TrackID string `json:"track_id"`
	Key     string `json:"key"`
	Value   string `json:"value"`
	Ordinal int    `json:"ordinal"`
}

type creditRow struct {
	TrackID string `json:"track_id"`
	metadata.Credit
	Position int `json:"position"`
}

type evidenceRow struct {
	TrackID string `json:"track_id"`
	metadata.ArtistTagEvidence
}

type trackChildren struct {
	observations []observationRow
	identifiers  []identifierRow
	fileIDs      []fileIDRow
	credits      []creditRow
	evidence     []evidenceRow
}

func (c *trackChildren) add(trackID string, o SourceObservation, creditNames map[string][]string) error {
	if err := metadata.ValidateArtistTagEvidence(o.ArtistTagEvidence); err != nil {
		return err
	}
	for _, field := range o.fieldObservations() {
		c.observations = append(c.observations, observationRow{trackID, field})
	}
	var normalized []metadata.Identifier
	for _, id := range o.Identifiers {
		normalized = metadata.AppendIdentifierValues(normalized, id.Kind, id.Value)
	}
	ordinals := make(map[string]int)
	for _, id := range normalized {
		c.identifiers = append(c.identifiers, identifierRow{trackID, id, ordinals[id.Kind]})
		ordinals[id.Kind]++
	}
	for key, values := range o.FileIDs {
		for ordinal, value := range values {
			c.fileIDs = append(c.fileIDs, fileIDRow{trackID, key, value, ordinal})
		}
	}
	for position, credit := range splitKnownCredits(o.Credits, creditNames) {
		c.credits = append(c.credits, creditRow{trackID, credit, position + 1})
	}
	for _, e := range o.ArtistTagEvidence {
		c.evidence = append(c.evidence, evidenceRow{trackID, e})
	}
	return nil
}

func (c *trackChildren) persist(ctx context.Context, tx *sql.Tx, scanID string, ids []string, changes *trackChanges) error {
	// catalog_layer_values 按 catalog_track_scan_fields 的键关联观察。传空行只取字段集合，子查询与观察行无关。
	// 艺人和搜索的子表输入分别与 artistgraph.refreshFacts 和 searchindex.loadTrackValues 同步。
	if err := persistChildRows(ctx, tx, ids, c.observations, scanID, changes,
		`CASE WHEN (SELECT catalog_track_scan_fields(NULL::tracks,NULL::media)) ? field_name THEN jsonb_build_array(field_name,value,source_kind,inferred)::text END,
 CASE WHEN field_name='artist' THEN jsonb_build_array(value,source_kind,inferred)::text END,
 CASE WHEN field_name IN ('title','artist') THEN jsonb_build_array(field_name,value,source_kind)::text END`,
		"track_observations", "track_id,field_name,value,source_kind,inferred",
		`o.track_id=n.track_id AND o.field_name IS NOT DISTINCT FROM n.field_name
				AND o.value IS NOT DISTINCT FROM n.value AND o.source_kind=n.source_kind AND o.inferred=n.inferred`); err != nil {
		return err
	}
	if err := persistChildRows(ctx, tx, ids, c.identifiers, "", changes, `CASE WHEN kind='isrc' THEN jsonb_build_array(value,ordinal)::text END,NULL,NULL`,
		"track_identifiers", "track_id,kind,value,ordinal",
		"(o.track_id,o.kind,o.value,o.ordinal)=(n.track_id,n.kind,n.value,n.ordinal)"); err != nil {
		return err
	}
	if err := persistChildRows(ctx, tx, ids, c.fileIDs, "", nil, "",
		"track_file_ids", "track_id,key,value,ordinal",
		"(o.track_id,o.key,o.value,o.ordinal)=(n.track_id,n.key,n.value,n.ordinal)"); err != nil {
		return err
	}
	if err := persistChildRows(ctx, tx, ids, c.credits, "", changes, `jsonb_build_array(role,name,position)::text,jsonb_build_array(role,name,position,source)::text,jsonb_build_array(role,name,position)::text`,
		"track_credits", "track_id,role,name,detail,source,position",
		`(o.track_id,o.role,o.name,o.source,o.position)=(n.track_id,n.role,n.name,n.source,n.position)
				AND o.detail IS NOT DISTINCT FROM n.detail`); err != nil {
		return err
	}
	return persistChildRows(ctx, tx, ids, c.evidence, "", changes, `NULL,jsonb_build_array(role,tag_key,occurrence_index,raw_value)::text,NULL`,
		"artist_tag_evidence", "track_id,role,tag_key,occurrence_index,raw_value,source_kind",
		`(o.track_id,o.role,o.tag_key,o.occurrence_index,o.raw_value,o.source_kind)=
				(n.track_id,n.role,n.tag_key,n.occurrence_index,n.raw_value,n.source_kind)`)
}

// 表名、列名及比较条件由上面的五个固定调用给出，扫描值通过参数绑定。
func persistChildRows[T any](ctx context.Context, tx *sql.Tx, ids []string, rows []T, scanID string, changes *trackChanges, projection, table, columns, same string) error {
	var delta childDelta
	if changes != nil {
		delta = childDelta{}
		defer delta.apply(changes)
	}
	if len(rows) == 0 {
		return delta.write(ctx, tx, -1, projection, "DELETE FROM "+table+" WHERE track_id=ANY($1::uuid[])", ids)
	}
	data, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	incoming := "jsonb_populate_recordset(NULL::" + table + ",$1::jsonb) n"
	if err := delta.write(ctx, tx, -1, projection, "DELETE FROM "+table+` o WHERE o.track_id=ANY($2::uuid[])
			AND NOT EXISTS (SELECT FROM `+incoming+" WHERE "+same+")", data, ids); err != nil {
		return err
	}
	values := columns
	args := []any{data}
	if scanID != "" {
		columns += ",scan_run_id"
		values += ",$2::uuid"
		args = append(args, scanID)
	}
	return delta.write(ctx, tx, 1, projection, "INSERT INTO "+table+"("+columns+") SELECT "+values+
		" FROM "+incoming+" WHERE NOT EXISTS (SELECT FROM "+table+" o WHERE "+same+")", args...)
}

func (d childDelta) write(ctx context.Context, tx *sql.Tx, sign int, projection, query string, args ...any) error {
	if d == nil {
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	}
	rows, err := tx.QueryContext(ctx, query+" RETURNING track_id::text,"+projection, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var field, artist, search sql.NullString
		if err := rows.Scan(&id, &field, &artist, &search); err != nil {
			return err
		}
		// 三种输入独立抵消；例如署名 source 只进入艺人事实。
		if field.Valid {
			d[childInput{track: id, field: field.String}] += sign
		}
		if artist.Valid {
			d[childInput{track: id, artist: artist.String}] += sign
		}
		if search.Valid {
			d[childInput{track: id, search: search.String}] += sign
		}
	}
	return rows.Err()
}
