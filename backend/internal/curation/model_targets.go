package curation

import (
	"context"
	"database/sql"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

// 领取和重审使用同一组互斥键。巡检块可能含多个艺人，发行并入涉及两张发行。
const modelItemsSQL = `WITH selected AS (
 SELECT id,target_id,artist_id,kind,p.original_item_id FROM curation_pending_items p WHERE `

var modelTargetKeysSQL = `, origins AS (
 SELECT p.id,p.target_id,p.artist_id,coalesce(o.id,p.id) AS source_id
 FROM selected p LEFT JOIN curation_pending_items o ON p.kind='rejudge' AND o.id=p.original_item_id::uuid
 ), items AS (
 SELECT p.id,p.target_id,p.artist_id,s.kind,s.member_release_ids,s.identity_artist_a,s.identity_artist_b,s.pair_low,s.pair_high,
 CASE WHEN s.kind='release_merge' THEN s.candidates->0->>'release_id' END AS merge_release
 FROM origins p JOIN curation_pending_items s ON s.id=p.source_id
 ), releases_for_item AS (
 SELECT id,target_id AS release_id FROM items WHERE target_id IS NOT NULL
 UNION SELECT p.id,v::uuid FROM items p CROSS JOIN LATERAL jsonb_array_elements_text(p.member_release_ids) v WHERE p.kind='local_cleanup'
 UNION SELECT p.id,r.id FROM items p JOIN releases r ON r.id=p.merge_release::uuid
 ),
 target_keys AS (
 SELECT id,'release/'||release_id::text AS key FROM releases_for_item
 UNION ALL SELECT f.id,'artist/'||c.artist_id::text FROM releases_for_item f
 CROSS JOIN LATERAL (WITH ` + catalog.CurationReleaseCreditsCTE("f.release_id") + ` SELECT artist_id FROM credits) c
 UNION ALL SELECT f.id,'name/'||lower(btrim(COALESCE(NULLIF(r.album_artist,''),r.artist)))
 FROM releases_for_item f JOIN releases r ON r.id=f.release_id WHERE COALESCE(NULLIF(r.album_artist,''),r.artist)<>''
 UNION ALL SELECT id,'artist/'||artist_id::text FROM items WHERE artist_id IS NOT NULL
 UNION ALL SELECT id,'artist/'||v.artist FROM items p CROSS JOIN LATERAL
 (VALUES(p.identity_artist_a),(p.identity_artist_b)) v(artist) WHERE kind='verify_artist_merge'
 UNION ALL SELECT id,'pair/'||jsonb_build_array(p.pair_low,p.pair_high)::text FROM items p WHERE p.pair_low IS NOT NULL
 ) `

func (w *Writer) ModelTargetKeys(ctx context.Context, ids []string) ([]string, error) {
	return modelStrings(w.db.QueryContext(ctx, modelItemsSQL+`id=ANY($1::uuid[]))`+modelTargetKeysSQL+
		`SELECT DISTINCT key FROM target_keys WHERE key IS NOT NULL`, ids))
}

func (w *Writer) ConflictingModelItems(ctx context.Context, keys []string, now time.Time) ([]string, error) {
	if len(keys) == 0 {
		return []string{}, nil
	}
	return modelStrings(w.db.QueryContext(ctx, modelItemsSQL+`status IN ('waiting_model','waiting_route','in_progress') AND (next_attempt_at IS NULL OR next_attempt_at<=$2))`+modelTargetKeysSQL+
		`SELECT DISTINCT id::text FROM target_keys WHERE key=ANY($1::text[])`, keys, now))
}

func modelStrings(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}
