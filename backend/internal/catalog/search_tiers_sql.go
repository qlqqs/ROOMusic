package catalog

import (
	"fmt"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// normalizedTierMatch 的哈希只是有界索引定位，仍比较完整键；长标签不放进B-tree键。
func (p searchPlan) normalizedTierMatch(rank int) string {
	return p.normalizedMatch(rank)
}

func (p searchPlan) rankedStageSQL(rank int, attention bool) string {
	name := fmt.Sprintf("tier%d", rank)
	priorPages := make([]string, 0, rank)
	for previous := 0; previous < rank; previous++ {
		priorPages = append(priorPages, fmt.Sprintf("SELECT entity_id FROM tier%d_page", previous))
	}
	// 窗口饱和的是整型表示范围，不是业务候选上限；实际页仍使用调用方完整OFFSET。
	remaining, exclude := pageWindowSQL("$14", "$15"), "TRUE"
	if rank > 0 {
		prior := strings.Join(priorPages, " UNION ALL ")
		remaining += `-(SELECT count(*) FROM (` + prior + `) preceding)`
		exclude = `NOT EXISTS (SELECT 1 FROM (` + prior + `) preceding WHERE preceding.entity_id=b.entity_id)`
	}
	// 使用常量子计划作为整层开关；不是截断subject候选。低等级无需求时底层节点actual loops=0。
	query := name + `_probe AS MATERIALIZED (` + rawHitProbeSQL(p.normalizedTierMatch(rank)) + `), ` + name + `_subjects AS MATERIALIZED (
 SELECT v.release_id,v.track_id FROM catalog_search_values v
 WHERE (` + remaining + `)>0 AND (SELECT n FROM ` + name + `_probe)<=` + rawHitProbeLimitSQL + ` AND ` + p.normalizedTierMatch(rank) + ` GROUP BY v.release_id,v.track_id
 ), `
	if p.representativeOnly {
		query += p.representativeEntitiesSQL(name)
	} else {
		query += p.memberEntitiesSQL(name)
	}
	titleSubject := "b.entity_id"
	base := name + `_entities`
	if p.kind == "albums" {
		// representatives已按命中组过滤且每组唯一，不再次连接entities导致重复扫描。
		base = name + `_representatives`
		titleSubject = "b.id"
	}
	query += `, ` + name + `_sparse_page AS MATERIALIZED (
 SELECT b.entity_id,` + fmt.Sprint(rank) + ` AS match_rank,COALESCE(tv.search_title,'') AS sort_title
 FROM ` + base + ` b `
	query += `LEFT JOIN title_values tv ON tv.subject_id=` + titleSubject + ` WHERE (SELECT n FROM ` + name + `_probe) BETWEEN 1 AND ` + rawHitProbeLimitSQL + ` AND (` + remaining + `)>0 AND ` + exclude
	if attention {
		condition := `releases.group_id=b.entity_id`
		if p.kind == "releases" {
			condition = `releases.id=b.entity_id`
		}
		query += ` AND EXISTS (SELECT 1 FROM ` + releasesql.ReleaseSource + ` WHERE ` + condition + ` AND ` +
			releasesql.ReleaseVisiblePredicate + ` AND ` + releasesql.ReleaseAttentionExpression + `>0)`
	}
	query += ` ORDER BY COALESCE(tv.search_title,'') COLLATE "C",b.entity_id LIMIT (` + remaining + `))`
	broadGuard := exclude + ` AND (` + remaining + `)>0 AND (SELECT n FROM ` + name + `_probe)>` + rawHitProbeLimitSQL
	return query + `, ` + name + `_page AS MATERIALIZED (
 SELECT * FROM ` + name + `_sparse_page UNION ALL SELECT * FROM (` + p.orderedTierSQL(rank, remaining, broadGuard, attention) + `) broad_page)`
}

// memberEntitiesSQL 从一层的稀疏命中传播出实体：任一可见成员命中即算专辑命中，曲目取全部在场曲目。专辑另按命中组各选一次代表，供排序。
func (p searchPlan) memberEntitiesSQL(name string) string {
	query := name + `_entities AS MATERIALIZED (`
	if p.kind == "tracks" {
		query += `SELECT t.id AS entity_id FROM ` + name + `_subjects h JOIN tracks t ON t.id=h.track_id
 WHERE t.source_status='present' AND h.track_id IS NOT NULL
 UNION ALL
 SELECT t.id FROM ` + name + `_subjects h JOIN media m ON m.release_id=h.release_id
 JOIN tracks t ON t.medium_id=m.id WHERE t.source_status='present' AND h.release_id IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM ` + name + `_subjects direct WHERE direct.track_id=t.id)`
	} else {
		entity := "releases.group_id"
		if p.kind == "releases" {
			entity = "releases.id"
		}
		query += `SELECT ` + entity + ` AS entity_id FROM ` + name + `_subjects h
 JOIN releases ON releases.id=h.release_id WHERE h.release_id IS NOT NULL AND ` + releasesql.ReleaseVisiblePredicate + `
 UNION
 SELECT ` + entity + ` FROM ` + name + `_subjects h JOIN tracks t ON t.id=h.track_id
 JOIN media m ON m.id=t.medium_id JOIN releases ON releases.id=m.release_id
 WHERE t.source_status='present' AND h.track_id IS NOT NULL`
	}
	query += `)`
	if p.kind == "albums" {
		query += `, ` + name + `_representatives AS MATERIALIZED (
 SELECT DISTINCT ON (releases.group_id) releases.group_id AS entity_id,releases.id
 FROM ` + releasesql.ReleaseSource + ` WHERE ` + releasesql.ReleaseVisiblePredicate + `
 AND releases.group_id IN (SELECT entity_id FROM ` + name + `_entities)
 ORDER BY releases.group_id,` + releasesql.ReleaseGroupMemberOrder + `)`
	}
	return query
}

// representativeEntitiesSQL 只保留代表版本本身的命中：代表按命中组各选一次，再核对它是否在命中的发行里，发行级命中只展开代表的曲目。
// 命中集合没有统计信息，成员判断写成 (IN) IS TRUE 固定为哈希子计划，估算偏小时也不会退化成逐行重扫。
func (p searchPlan) representativeEntitiesSQL(name string) string {
	query := name + `_hits AS MATERIALIZED (
 SELECT h.release_id,h.track_id FROM ` + name + `_subjects h WHERE h.release_id IS NOT NULL
 UNION ALL
 SELECT m.release_id,t.id FROM ` + name + `_subjects h JOIN tracks t ON t.id=h.track_id
 JOIN media m ON m.id=t.medium_id WHERE t.source_status='present'
 ), ` + name + `_representatives AS MATERIALIZED (
 SELECT representative.entity_id,representative.id FROM (
 SELECT DISTINCT r.group_id FROM ` + name + `_hits h JOIN releases r ON r.id=h.release_id
 ) hit_groups CROSS JOIN LATERAL (
 SELECT releases.group_id AS entity_id,releases.id FROM ` + releasesql.ReleaseSource + `
 WHERE releases.group_id=hit_groups.group_id AND ` + searchReleaseVisiblePredicate + `
 ORDER BY ` + releasesql.ReleaseGroupMemberOrder + ` LIMIT 1
 ) representative WHERE (representative.id IN (SELECT release_id FROM ` + name + `_hits)) IS TRUE)`
	if p.kind == "tracks" {
		query += `, ` + name + `_entities AS MATERIALIZED (
 SELECT h.track_id AS entity_id FROM ` + name + `_hits h
 WHERE h.track_id IS NOT NULL AND (h.release_id IN (SELECT id FROM ` + name + `_representatives)) IS TRUE
 UNION ALL
 SELECT t.id FROM ` + name + `_hits h JOIN media m ON m.release_id=h.release_id JOIN tracks t ON t.medium_id=m.id
 WHERE h.track_id IS NULL AND (h.release_id IN (SELECT id FROM ` + name + `_representatives)) IS TRUE AND t.source_status='present'
 AND (t.id IN (SELECT track_id FROM ` + name + `_hits WHERE track_id IS NOT NULL)) IS NOT TRUE)`
	}
	return query
}
