package curation

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/operations"
)

// 用户与管家写入的口径由变化标记和目标读取共用。整理自己的批次不计入：程序写入后直接更新本项，
// 模型写入登记受影响的发行（见 runBatchOperation）。
const (
	projectionOperationSQL = `batch_id IS NULL AND operation_type<>'model_correction'
 AND (operation_type<>'release_group_change' OR origin->>'provider' IS DISTINCT FROM 'local_tracks')`
	projectionBatchSQL          = `b.tier NOT IN ('program','model')`
	projectionBatchOperationSQL = `o.batch_id=b.id AND o.operation_type<>'model_correction'`
	manualRequestSQL            = `needs_work AND manual_requested_at IS NOT NULL
 AND manual_requested_at IS DISTINCT FROM redo_requested_at`
)

// 写入时间在提交前取得，较早写入的事务可能在标记读取之后才提交，曲库很大时一次艺人合并可能要几分钟。
// 读取时往前多看一段。
const projectionOverlapSQL = `coalesce($1::timestamptz,'-infinity')-interval '10 minutes'`

// ProjectionOperations 列出 since 前后起的用户与管家写入，由调用方去掉已投影过的。
func ProjectionOperations(ctx context.Context, q operations.Queryer, since sql.NullTime) ([]string, error) {
	return modelStrings(q.QueryContext(ctx, `SELECT id::text FROM operations WHERE `+projectionOperationSQL+`
 AND created_at>=`+projectionOverlapSQL+`
 UNION ALL SELECT o.id::text FROM curation_batches b JOIN operations o ON `+projectionBatchOperationSQL+`
 WHERE `+projectionBatchSQL+` AND o.created_at>=`+projectionOverlapSQL, since))
}

// OperationProjection 是一批写入牵涉的发行和艺人。Unmapped 是不知道怎样找到发行的目标类型，
// 不为空时只能整轮投影。
type OperationProjection struct {
	Releases, Artists []string
	Unmapped          string
}

func LoadOperationProjection(ctx context.Context, q operations.Queryer, ids []string) (OperationProjection, error) {
	var p OperationProjection
	if len(ids) == 0 {
		return p, nil
	}
	rows, err := q.QueryContext(ctx, operationProjectionSQL, ids)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, id string
		if err := rows.Scan(&kind, &id); err != nil {
			return p, err
		}
		switch kind {
		case operations.TargetRelease:
			p.Releases = append(p.Releases, id)
		case operations.TargetArtist:
			p.Artists = append(p.Artists, id)
		default:
			p.Unmapped = kind
		}
	}
	if err := rows.Err(); err != nil || p.Unmapped != "" || len(p.Artists) == 0 {
		return p, err
	}
	rows.Close()
	credited, err := creditedReleases(ctx, q, p.Artists)
	p.Releases = append(p.Releases, credited...)
	return p, err
}

// 操作目标之外还有三类牵涉：撤销恢复的是原操作的对象；外部对应写在前后态的 links 里；
// 撤销、自动修正和外部对应会按发行上已有的署名依据增删艺人对应，那些艺人只记在原来的写入上。
const operationProjectionSQL = `WITH RECURSIVE ids(id) AS (
 SELECT unnest($1::uuid[])
 UNION SELECT o.reverts_operation_id FROM ids JOIN operations o ON o.id=ids.id WHERE o.reverts_operation_id IS NOT NULL
 ), ops AS MATERIALIZED (
 SELECT o.id,o.operation_type,o.target_type,o.target_id,o.before_state->'links' before_links,o.after_state->'links' after_links
 FROM ids JOIN operations o ON o.id=ids.id
 ), objects(kind,id) AS (
 SELECT target_type,target_id FROM ops
 UNION SELECT 'release',t.release_id FROM ops JOIN operations_release_targets t ON t.operation_id=ops.id
 UNION SELECT 'artist',t.artist_id FROM ops JOIN operations_artist_targets t ON t.operation_id=ops.id
 UNION SELECT link->>'object_type',(link->>'object_id')::uuid
 FROM ops CROSS JOIN LATERAL (VALUES (before_links),(after_links)) state(links)
 CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(links)='array' THEN links ELSE '[]' END) link
 WHERE ops.operation_type='` + operations.TypeExternalLink + `'
 UNION SELECT 'artist',t.artist_id FROM ops
 JOIN operations credit ON credit.target_type='release' AND credit.target_id=ops.target_id AND credit.response ? 'artist_credit'
 JOIN operations_artist_targets t ON t.operation_id=credit.id
 WHERE ops.target_type='release' AND ops.operation_type IN ('` + operations.TypeRevert + `','` + operations.TypeExternalLink + `','` +
	operations.TypeReleaseAutoCorrection + `','track_auto_correction')
 )
 SELECT 'release',id::text FROM objects WHERE kind IN ('release','release_group_match')
 UNION SELECT 'release',r.id::text FROM objects JOIN releases r ON r.group_id=objects.id WHERE kind='release_group'
 UNION SELECT 'release',m.release_id::text FROM objects JOIN tracks t ON t.id=objects.id JOIN media m ON m.id=t.medium_id WHERE kind='track'
 UNION SELECT 'artist',coalesce(o.redirect_artist_id,objects.id)::text FROM objects LEFT JOIN artist_overrides o ON o.artist_id=objects.id WHERE kind='artist'
 UNION SELECT kind,'' FROM objects WHERE kind NOT IN ('release','release_group_match','release_group','track','artist')`

// creditedReleases 列出这些艺人署名涉及的全部发行。
func creditedReleases(ctx context.Context, q operations.Queryer, artists []string) ([]string, error) {
	return modelStrings(q.QueryContext(ctx, ArtistReleaseCreditsForIDsSQL+`SELECT DISTINCT release_id::text FROM credits`, artists))
}

// ManualRequestTargets 列出 since 以来登记了手动请求的工作项及其所属发行。
func ManualRequestTargets(ctx context.Context, q operations.Queryer, since sql.NullTime) ([]string, error) {
	return modelStrings(q.QueryContext(ctx, `SELECT DISTINCT id::text FROM curation_work_states
 CROSS JOIN LATERAL (VALUES (target_id),(queue_release_id)) target(id)
 WHERE `+manualRequestSQL+` AND manual_requested_at>=`+projectionOverlapSQL+` AND id IS NOT NULL`, since))
}
