package governance

import (
	"context"
	"database/sql"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// MusicBrainzSpecialArtist 排除用于汇总多人或缺失署名的公共身份。
func MusicBrainzSpecialArtist(id string) bool {
	switch strings.ToLower(id) {
	case "89ad4ac3-39f7-470e-963a-56509c546377", // Various Artists
		"125ec42a-7229-4250-afc5-e057484327fe": // [unknown]
		return true
	}
	return false
}

// artistClosuresSQL 展开每对艺人及并入双方的旧身份。$1、$2 按位置配对，pair 从 1 起。
const artistClosuresSQL = `WITH pairs AS (
 SELECT * FROM unnest($1::uuid[],$2::uuid[]) WITH ORDINALITY p(first_id,second_id,pair)
 ), roots(pair,id) AS (SELECT pair,first_id FROM pairs UNION ALL SELECT pair,second_id FROM pairs),
 members(pair,id,root) AS (
 SELECT pair,id,id FROM roots
 UNION ALL SELECT r.pair,o.artist_id,o.redirect_artist_id FROM artist_overrides o JOIN roots r ON o.redirect_artist_id=r.id)`

// CheckLockedArtistEvidence 在自动写入前锁住本次判断依据的外部对应。
func CheckLockedArtistEvidence(ctx context.Context, tx *sql.Tx, a, b, externalID string) error {
	return checkArtistEvidence(ctx, tx, a, b, externalID, " FOR SHARE OF l")
}

func checkArtistEvidence(ctx context.Context, q operations.Queryer, a, b, externalID, lockSQL string) error {
	var strong bool
	err := q.QueryRowContext(ctx, artistClosuresSQL+`, links AS MATERIALIZED (
 SELECT m.root,l.object_id,l.external_id,l.operation_id FROM members m JOIN external_links l ON l.object_id=m.id
 WHERE l.source='musicbrainz' AND l.object_type='artist'`+lockSQL+`)
 SELECT NOT EXISTS(SELECT 1 FROM links WHERE external_id<>$3) AND
 (SELECT count(DISTINCT l.root) FROM links l JOIN operations o ON o.id=l.operation_id
 WHERE l.external_id=$3 AND o.operation_type='external_link' AND o.target_type='release' AND o.after_state->>'source'='musicbrainz'
 AND o.after_state->'links' @> jsonb_build_array(jsonb_build_object('object_type','artist','object_id',l.object_id,'external_id',l.external_id))
 AND NOT EXISTS(SELECT 1 FROM operations r WHERE r.reverts_operation_id=o.id))=2`, []string{a}, []string{b}, externalID).Scan(&strong)
	if err == nil && !strong {
		return operations.Conflict("no_strong_evidence", i18n.T("两位艺人没有唯一且一致的 MusicBrainz 对应。", "The two artists do not share a single MusicBrainz match."))
	}
	return err
}

// suppressedArtistSQL 取“不再提出合并”标记里的另一位艺人，编号不合法的标记不对应任何艺人。
const suppressedArtistSQL = `CASE
 WHEN s.value->>'artist_id' ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
 THEN (s.value->>'artist_id')::uuid END`

// artistRouteKeysSQL 取可能路由到 members 中身份的名字键：初始归属、全局绑定与发行、曲目级覆盖各走艺人索引。
// 同一个键可以在别处归给其他艺人，使用方须再按完整的路由次序核对。
const artistRouteKeysSQL = `SELECT k.id FROM members m JOIN artist_name_keys k ON k.initial_artist_id=m.id
 UNION SELECT b.key_id FROM members m JOIN artist_name_bindings b ON b.artist_id=m.id
 UNION SELECT a.key_id FROM members m JOIN artist_assignment_overrides a ON a.artist_id=m.id`

// 署名从双方的名字键出发读取，代价随这些名字的署名数增长，不随全库增长。
const artistSeparationSQL = artistClosuresSQL + `, route_keys AS MATERIALIZED (` + artistRouteKeysSQL + `), routed_keys AS (
 SELECT k.id,m.pair,m.root FROM route_keys r JOIN artist_name_keys k ON k.id=r.id
 LEFT JOIN artist_name_bindings binding ON binding.key_id=k.id
 JOIN members m ON m.id=COALESCE(binding.artist_id,k.initial_artist_id)
 ), credits AS MATERIALIZED (
 SELECT c.track_id,c.layer,c.position,COALESCE(ta.artist_id,ra.artist_id,binding.artist_id,k.initial_artist_id) AS artist_id
 FROM route_keys r JOIN artist_name_keys k ON k.id=r.id JOIN artist_names n ON n.key_id=k.id
 CROSS JOIN LATERAL (SELECT track_id,layer,position FROM artist_credits WHERE name_id=n.id AND role='track_artist' OFFSET 0) c
 JOIN tracks t ON t.id=c.track_id JOIN media medium ON medium.id=t.medium_id
 LEFT JOIN artist_assignment_overrides ta ON ta.track_id=t.id AND ta.key_id=k.id
 LEFT JOIN artist_assignment_overrides ra ON ra.release_id=medium.release_id AND ra.key_id=k.id
 LEFT JOIN artist_name_bindings binding ON binding.key_id=k.id
 ), suppressed AS (
 SELECT p.pair FROM members p JOIN curation_suppressions s ON s.target_id=p.id
 JOIN members q ON q.id=` + suppressedArtistSQL + ` AND q.pair=p.pair AND q.root<>p.root
 WHERE s.target_type='artist' AND s.subject='artist_merge'
 ), manual AS (
 SELECT p.pair FROM members p JOIN operations_artist_targets tp ON tp.artist_id=p.id
 JOIN operations o ON o.id=tp.operation_id LEFT JOIN operations original ON original.id=o.reverts_operation_id
 WHERE (o.operation_type='artist_split' OR (o.operation_type='revert' AND original.operation_type='artist_merge' AND NOT EXISTS(SELECT FROM curation_verification_decisions d WHERE d.operation_id=original.id)))
 AND EXISTS(SELECT 1 FROM operations_artist_targets tq JOIN members q ON q.id=tq.artist_id
 WHERE tq.operation_id=o.id AND q.pair=p.pair AND q.root<>p.root)
 UNION ALL
 SELECT p.pair FROM artist_candidate_ignores i JOIN routed_keys p ON p.id=i.left_key_id
 JOIN routed_keys q ON q.id=i.right_key_id AND q.pair=p.pair WHERE p.root<>q.root
 ), together AS (
 -- 双方都在且位置不全相同，即存在两个不同位置分属双方。分组避免把热门艺人的署名两两连接。
 SELECT m.pair FROM credits c JOIN members m ON m.id=c.artist_id
 GROUP BY m.pair,c.track_id,c.layer HAVING min(c.position)<>max(c.position) AND count(DISTINCT m.root)>1
 )
 SELECT pair IN (SELECT pair FROM suppressed),pair IN (SELECT pair FROM manual),pair IN (SELECT pair FROM together)
 FROM pairs ORDER BY pair`

// CheckArtistSeparation 检查两位艺人的分开决定与并列署名。
func CheckArtistSeparation(ctx context.Context, tx operations.Queryer, a, b string) error {
	conflicts, err := artistSeparationConflicts(ctx, tx, [][2]string{{a, b}})
	if err != nil {
		return err
	}
	return conflicts[0]
}

// artistSeparationConflicts 一次核对多对艺人，按输入次序返回每对的冲突，没有冲突的为 nil。
func artistSeparationConflicts(ctx context.Context, tx operations.Queryer, pairs [][2]string) ([]error, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	first, second := make([]string, len(pairs)), make([]string, len(pairs))
	for i, pair := range pairs {
		first[i], second[i] = pair[0], pair[1]
	}
	rows, err := tx.QueryContext(ctx, artistSeparationSQL, first, second)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	conflicts := make([]error, 0, len(pairs))
	for rows.Next() {
		var suppressed, manual, together bool
		if err := rows.Scan(&suppressed, &manual, &together); err != nil {
			return nil, err
		}
		conflicts = append(conflicts, artistSeparationConflict(suppressed, manual, together))
	}
	return conflicts, rows.Err()
}

func artistSeparationConflict(suppressed, manual, together bool) error {
	if together {
		return operations.Conflict("no_strong_evidence", i18n.T("两位艺人曾在同一首曲目上并列署名。", "Both artists have been credited on the same track."))
	}
	if suppressed {
		return operations.Conflict("nothing_to_apply", i18n.T("两位艺人的自动合并已忽略。", "The automatic merge of these artists has been dismissed."))
	}
	if manual {
		return operations.Conflict("manual_structure", i18n.T("两位艺人已标记为分别保留。", "These artists are marked to be kept separate."))
	}
	return nil
}
