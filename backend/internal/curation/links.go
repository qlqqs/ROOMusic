package curation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type Link struct {
	Source, ObjectType, ObjectID, ExternalID, Method, Confidence, OperationID string
	ArtistPrimaryName                                                         string `json:"-"`
}

const linkColumns = `source,object_type,object_id::text,external_id,method,confidence,COALESCE(operation_id::text,''),COALESCE(artist_primary_name,'')`

func scanLink(row interface{ Scan(...any) error }) (Link, error) {
	var l Link
	err := row.Scan(&l.Source, &l.ObjectType, &l.ObjectID, &l.ExternalID, &l.Method, &l.Confidence, &l.OperationID, &l.ArtistPrimaryName)
	return l, err
}

func previousLink(row *sql.Row) (*Link, error) {
	l, err := scanLink(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

const insertLinkSQL = `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id,artist_primary_name)
 VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid,NULLIF($9,''))`

func (l Link) insertArgs() []any {
	return []any{uuid.New(), l.Source, l.ObjectType, l.ObjectID, l.ExternalID, l.Method, l.Confidence, l.OperationID, l.ArtistPrimaryName}
}

// PutLink 由 PostgreSQL 18 在同一次冲突更新中返回旧行，并发替换时也能得到实际被替换的值。
func PutLink(ctx context.Context, tx *sql.Tx, l Link) (*Link, error) {
	prior, err := previousLink(tx.QueryRowContext(ctx, `WITH changed AS (
 `+insertLinkSQL+`
 ON CONFLICT(source,object_type,object_id) DO UPDATE SET external_id=excluded.external_id,method=excluded.method,
 confidence=excluded.confidence,operation_id=excluded.operation_id,artist_primary_name=excluded.artist_primary_name,created_at=now()
 RETURNING OLD.*
 ) SELECT `+linkColumns+` FROM changed WHERE id IS NOT NULL`, l.insertArgs()...))
	if err == nil && prior != nil && (prior.Source == "musicbrainz" || pluginLinkSource(prior.Source)) && prior.ExternalID != l.ExternalID {
		var changes governance.FieldChanges
		err = withdrawLinkedFields(ctx, tx, *prior, &changes, true)
		if err == nil {
			err = changes.Refresh(ctx, tx)
		}
	}
	return prior, err
}

func RemoveLink(ctx context.Context, tx *sql.Tx, source, objectType, objectID string) (*Link, error) {
	var changes governance.FieldChanges
	prior, err := removeLink(ctx, tx, source, objectType, objectID, &changes, true)
	if err == nil {
		err = changes.Refresh(ctx, tx)
	}
	return prior, err
}

func removeLink(ctx context.Context, tx *sql.Tx, source, objectType, objectID string, changes *governance.FieldChanges, standalone bool) (*Link, error) {
	prior, err := previousLink(tx.QueryRowContext(ctx, `DELETE FROM external_links WHERE source=$1 AND object_type=$2 AND object_id=$3 RETURNING `+linkColumns, source, objectType, objectID))
	if err == nil && prior != nil && (source == "musicbrainz" || pluginLinkSource(source)) {
		err = withdrawLinkedFields(ctx, tx, *prior, changes, standalone)
	}
	return prior, err
}

func withdrawLinkedFields(ctx context.Context, tx *sql.Tx, link Link, changes *governance.FieldChanges, standalone bool) error {
	if link.Source == "musicbrainz" && (link.ObjectType == "release" || link.ObjectType == "release_group_match") {
		if err := withdrawStaleDescription(ctx, tx, link.ObjectID, standalone); err != nil {
			return err
		}
	}
	if link.ObjectType != "release" && link.ObjectType != "track" {
		return nil
	}
	if err := changes.WithdrawSnapshotFields(ctx, tx, link.Source, link.ObjectType, link.ObjectID, link.ExternalID); err != nil {
		return err
	}
	if pluginLinkSource(link.Source) {
		_, err := tx.ExecContext(ctx, `DELETE FROM curation_release_match_results m WHERE m.source=$1 AND m.status='matched' AND m.release_id=CASE WHEN $2='release' THEN $3::uuid ELSE (SELECT d.release_id FROM tracks t JOIN media d ON d.id=t.medium_id WHERE t.id=$3) END AND NOT EXISTS (SELECT FROM external_links l WHERE l.source=m.source AND l.object_type='release' AND l.object_id=m.release_id)`, link.Source, link.ObjectType, link.ObjectID)
		return err
	}
	// 同一版本重新对应或曲位改变后，允许维护队列重新补齐。
	_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET result=result-'snapshot_fields'
 WHERE subject='release' AND result ? 'snapshot_fields' AND target_id=CASE WHEN $2='release' THEN $1::uuid
 ELSE (SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=$1::uuid) END`, link.ObjectID, link.ObjectType)
	return err
}

func LinksOf(ctx context.Context, q operations.Queryer, objectType string, objectIDs []string) ([]Link, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+linkColumns+` FROM external_links WHERE object_type=$1 AND object_id=ANY($2::uuid[]) ORDER BY object_id,source`, objectType, objectIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	links := []Link{}
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, err
		}
		links = append(links, l)
	}
	return links, rows.Err()
}

func ObjectsLinkedTo(ctx context.Context, q operations.Queryer, source, objectType, externalID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT object_id::text FROM external_links WHERE source=$1 AND object_type=$2 AND external_id=$3 ORDER BY object_id`, source, objectType, externalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
