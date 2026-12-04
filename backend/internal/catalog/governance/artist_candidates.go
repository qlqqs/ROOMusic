package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

type ArtistCandidateReason struct {
	Kind            string  `json:"kind"`
	TrackID         *string `json:"track_id,omitempty"`
	ReleaseID       string  `json:"release_id"`
	Role            *string `json:"role,omitempty"`
	LeftName        string  `json:"left_name"`
	RightName       string  `json:"right_name"`
	AlbumArtistName *string `json:"album_artist_name,omitempty"`
	TrackArtistName *string `json:"track_artist_name,omitempty"`
	BracketSide     *string `json:"bracket_side,omitempty"`
	AliasPart       *string `json:"alias_part,omitempty"`
}
type ArtistCandidate struct {
	Ignored       json.RawMessage         `json:"ignored,omitempty"`
	Kind          string                  `json:"kind"`
	Left          catalog.ArtistSummary   `json:"left"`
	Right         catalog.ArtistSummary   `json:"right"`
	KeyPairs      []ArtistKeyPair         `json:"key_pairs"`
	Reasons       []ArtistCandidateReason `json:"reasons"`
	EvidenceCount int64                   `json:"evidence_count"`
}

// 同一在库曲目上以同一身份共同署名的两位艺人，不在待处理或已忽略列表里提示。
const artistCandidateCoCreditExclusionSQL = ` AND NOT EXISTS (
 SELECT 1 FROM artist_effective_credits a
 JOIN artist_effective_credits b ON b.track_id=a.track_id AND b.role=a.role
 JOIN tracks t ON t.id=a.track_id AND t.source_status='present'
 WHERE a.artist_id=r.left_artist_id AND b.artist_id=r.right_artist_id)`

const artistCandidatesGroupedSQL = artistCandidateResolvedSQL + `, visible AS MATERIALIZED (
 SELECT r.*,LEAST(left_artist_id,right_artist_id) AS first_artist,GREATEST(left_artist_id,right_artist_id) AS second_artist
 FROM resolved r WHERE left_artist_id<>right_artist_id AND NOT EXISTS (
 SELECT 1 FROM artist_candidate_ignores i WHERE i.left_key_id=r.left_key_id AND i.right_key_id=r.right_key_id)` + artistCandidateCoCreditExclusionSQL + `
), pairs AS (
 SELECT first_artist,second_artist,left_key_id,right_key_id,count(*) AS evidence_count FROM visible
 GROUP BY first_artist,second_artist,left_key_id,right_key_id
), ranked AS (
 SELECT *, (row_number() OVER (PARTITION BY first_artist,second_artist ORDER BY left_key_id,right_key_id)-1)/100 AS chunk FROM pairs
), grouped AS (
 SELECT first_artist,second_artist,chunk,sum(evidence_count)::bigint AS evidence_count,
 jsonb_agg(jsonb_build_object('left_key_id',left_key_id,'right_key_id',right_key_id) ORDER BY left_key_id,right_key_id) AS key_pairs
 FROM ranked GROUP BY first_artist,second_artist,chunk
)`

// 已忽略分支沿用相同的解析与分块规则，忽略时间来自受治理操作的提交记录。
const ignoredArtistCandidatesGroupedSQL = artistCandidateResolvedSQL + `, visible AS MATERIALIZED (
 SELECT r.*,LEAST(left_artist_id,right_artist_id) AS first_artist,GREATEST(left_artist_id,right_artist_id) AS second_artist,
 (SELECT o.created_at FROM artist_candidate_ignores i JOIN operations o ON o.id=i.operation_id
 WHERE i.left_key_id=r.left_key_id AND i.right_key_id=r.right_key_id) AS ignored_at
 FROM resolved r WHERE left_artist_id<>right_artist_id AND EXISTS (
 SELECT 1 FROM artist_candidate_ignores i WHERE i.left_key_id=r.left_key_id AND i.right_key_id=r.right_key_id)` + artistCandidateCoCreditExclusionSQL + `
), pairs AS (
 SELECT first_artist,second_artist,left_key_id,right_key_id,count(*) AS evidence_count,max(ignored_at) AS ignored_at FROM visible
 GROUP BY first_artist,second_artist,left_key_id,right_key_id
), ranked AS (
 SELECT *, (row_number() OVER (PARTITION BY first_artist,second_artist ORDER BY left_key_id,right_key_id)-1)/100 AS chunk FROM pairs
), grouped AS (
 SELECT first_artist,second_artist,chunk,sum(evidence_count)::bigint AS evidence_count,max(ignored_at) AS ignored_at,
 jsonb_agg(jsonb_build_object('left_key_id',left_key_id,'right_key_id',right_key_id) ORDER BY left_key_id,right_key_id) AS key_pairs
 FROM ranked GROUP BY first_artist,second_artist,chunk
)`

const nameOrder = "g.evidence_count DESC,g.first_artist,g.second_artist,g.chunk"
const ignoredNameOrder = "g.ignored_at DESC," + nameOrder
const ignoredNameInfo = `(SELECT jsonb_build_object('at',o.created_at,'operation_id',o.id,'by',` + operations.HandledBySQL + `)
 FROM jsonb_to_recordset(g.key_pairs) k(left_key_id uuid,right_key_id uuid)
 JOIN artist_candidate_ignores i USING(left_key_id,right_key_id) JOIN operations o ON o.id=i.operation_id
 ORDER BY o.created_at DESC,o.id LIMIT 1)`

// ListArtistCandidates 对同一艺人的超过一百对名字分块分页；忽略不会吞掉未展示的名字对。
func ListArtistCandidates(ctx context.Context, db *sql.DB, page, size int) (catalog.ArtistPage[ArtistCandidate], error) {
	return listArtistCandidates(ctx, db, page, size, false)
}

// ListIgnoredArtistCandidates 按最近忽略时间列出仍然有效的候选名字对。
func ListIgnoredArtistCandidates(ctx context.Context, db *sql.DB, page, size int) (catalog.ArtistPage[ArtistCandidate], error) {
	return listArtistCandidates(ctx, db, page, size, true)
}

func listArtistCandidates(ctx context.Context, db *sql.DB, page, size int, ignored bool) (catalog.ArtistPage[ArtistCandidate], error) {
	result := catalog.ArtistPage[ArtistCandidate]{Items: []ArtistCandidate{}, Pagination: catalog.ArtistPagination{Page: page, PageSize: size}}
	if page < 1 || size < 1 || size > 100 {
		return result, invalidArtistScope()
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err := checkCandidateReady(ctx, tx); err != nil {
		return result, err
	}
	if err := readNameCandidates(ctx, tx, &result, ignored); err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func checkCandidateReady(ctx context.Context, tx *sql.Tx) error {
	ready, err := artistgraph.Ready(ctx, tx)
	if err != nil {
		return err
	}
	if !ready {
		return ErrArtistPreviewPreparing
	}
	return nil
}

func readNameCandidates(ctx context.Context, tx *sql.Tx, result *catalog.ArtistPage[ArtistCandidate], ignored bool, positions ...int) error {
	page, size := result.Pagination.Page, result.Pagination.PageSize
	groupedSQL := artistCandidatesGroupedSQL
	orderSQL := nameOrder
	ignoredInfo := "NULL::jsonb"
	if ignored {
		groupedSQL = ignoredArtistCandidatesGroupedSQL
		orderSQL = ignoredNameOrder
		ignoredInfo = ignoredNameInfo
	}
	if len(positions) == 0 {
		if err := tx.QueryRowContext(ctx, groupedSQL+` SELECT count(*) FROM grouped`).Scan(&result.Pagination.Total); err != nil {
			return err
		}
	}
	window, args := candidateWindow("grouped g", orderSQL, page, size, positions)
	rows, err := tx.QueryContext(ctx, groupedSQL+` SELECT g.first_artist::text,g.second_artist::text,g.evidence_count,g.key_pairs,`+ignoredInfo+`,
 COALESCE((SELECT jsonb_agg(reason ORDER BY id) FROM (
 SELECT DISTINCT ON (detail) v.id,detail || jsonb_build_object('release_id',v.release_id) AS reason
 FROM visible v JOIN ranked r ON r.first_artist=v.first_artist AND r.second_artist=v.second_artist
 AND r.left_key_id=v.left_key_id AND r.right_key_id=v.right_key_id
 CROSS JOIN LATERAL (SELECT jsonb_strip_nulls(jsonb_build_object('kind',v.kind,
 'left_name',CASE WHEN v.left_artist_id=v.first_artist THEN v.left_name ELSE v.right_name END,
 'right_name',CASE WHEN v.left_artist_id=v.first_artist THEN v.right_name ELSE v.left_name END,
 'album_artist_name',CASE v.role WHEN 'album_artist' THEN v.left_name WHEN 'track_artist' THEN v.right_name END,
 'track_artist_name',CASE v.role WHEN 'album_artist' THEN v.right_name WHEN 'track_artist' THEN v.left_name END,
 'bracket_side',CASE WHEN v.kind='bracket_alias' THEN
 CASE WHEN (v.bracket_key_id=v.left_key_id)=(v.left_artist_id=v.first_artist) THEN 'left' ELSE 'right' END END,
 'alias_part',v.alias_part)) AS detail) rendered
 WHERE r.first_artist=g.first_artist AND r.second_artist=g.second_artist AND r.chunk=g.chunk
 ORDER BY detail,v.id LIMIT 3) samples),'[]'::jsonb)
 FROM (`+window+`) g ORDER BY `+orderSQL, args...)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		c := ArtistCandidate{Kind: "name"}
		var keys, reasons, ignoredData []byte
		if err := rows.Scan(&c.Left.ID, &c.Right.ID, &c.EvidenceCount, &keys, &ignoredData, &reasons); err != nil {
			rows.Close()
			return err
		}
		c.Ignored = ignoredData
		if err := json.Unmarshal(keys, &c.KeyPairs); err != nil {
			rows.Close()
			return err
		}
		if err := json.Unmarshal(reasons, &c.Reasons); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, c.Left.ID, c.Right.ID)
		result.Items = append(result.Items, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	summaries, err := catalog.NewStore(tx).LoadArtistSummaries(ctx, ids)
	if err != nil {
		return err
	}
	for i := range result.Items {
		c := &result.Items[i]
		left, lok := summaries[c.Left.ID]
		right, rok := summaries[c.Right.ID]
		if !lok || !rok {
			return fmt.Errorf("candidate missing artist summary")
		}
		c.Left, c.Right = left, right
	}
	return nil
}
