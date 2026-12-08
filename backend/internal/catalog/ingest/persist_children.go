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

func (c *trackChildren) persist(ctx context.Context, tx *sql.Tx, scanID string, ids []string) error {
	return persistChildSets(ctx, tx, ids, []childSet{
		{table: "track_observations", columns: "track_id,field_name,value,source_kind,inferred",
			same: `o.track_id=n.track_id AND o.field_name IS NOT DISTINCT FROM n.field_name
				AND o.value IS NOT DISTINCT FROM n.value AND o.source_kind=n.source_kind AND o.inferred=n.inferred`,
			rows: c.observations, count: len(c.observations), scanID: scanID},
		{table: "track_identifiers", columns: "track_id,kind,value,ordinal",
			same: "(o.track_id,o.kind,o.value,o.ordinal)=(n.track_id,n.kind,n.value,n.ordinal)", rows: c.identifiers, count: len(c.identifiers)},
		{table: "track_file_ids", columns: "track_id,key,value,ordinal",
			same: "(o.track_id,o.key,o.value,o.ordinal)=(n.track_id,n.key,n.value,n.ordinal)", rows: c.fileIDs, count: len(c.fileIDs)},
		{table: "track_credits", columns: "track_id,role,name,detail,source,position",
			same: `(o.track_id,o.role,o.name,o.source,o.position)=(n.track_id,n.role,n.name,n.source,n.position)
				AND o.detail IS NOT DISTINCT FROM n.detail`, rows: c.credits, count: len(c.credits)},
		{table: "artist_tag_evidence", columns: "track_id,role,tag_key,occurrence_index,raw_value,source_kind",
			same: `(o.track_id,o.role,o.tag_key,o.occurrence_index,o.raw_value,o.source_kind)=
				(n.track_id,n.role,n.tag_key,n.occurrence_index,n.raw_value,n.source_kind)`, rows: c.evidence, count: len(c.evidence)},
	})
}

// 表名、列名及比较条件由上面的五个固定表定义给出，所有扫描值都走绑定参数。
type childSet struct {
	table, columns, same string
	rows                 any
	count                int
	scanID               string
}

func persistChildSets(ctx context.Context, tx *sql.Tx, ids []string, sets []childSet) error {
	for _, set := range sets {
		if set.count == 0 {
			if _, err := tx.ExecContext(ctx, "DELETE FROM "+set.table+" WHERE track_id=ANY($1::uuid[])", ids); err != nil {
				return err
			}
			continue
		}
		data, err := json.Marshal(set.rows)
		if err != nil {
			return err
		}
		incoming := "jsonb_populate_recordset(NULL::" + set.table + ",$1::jsonb) n"
		_, err = tx.ExecContext(ctx, "DELETE FROM "+set.table+` o WHERE o.track_id=ANY($2::uuid[])
			AND NOT EXISTS (SELECT FROM `+incoming+" WHERE "+set.same+")", data, ids)
		if err != nil {
			return err
		}
		columns, values := set.columns, set.columns
		args := []any{data}
		if set.scanID != "" {
			columns += ",scan_run_id"
			values += ",$2::uuid"
			args = append(args, set.scanID)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+set.table+"("+columns+") SELECT "+values+
			" FROM "+incoming+" WHERE NOT EXISTS (SELECT FROM "+set.table+" o WHERE "+set.same+")", args...); err != nil {
			return err
		}
	}
	return nil
}
