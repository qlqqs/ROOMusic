package catalog

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// rawHitProbeLimit 只选择执行策略，不限制任何结果候选、计数或可翻页集合。
// 稀疏命中从GIN出发；密集命中按完整标题序探测唯一实体，避免热门词全量扇出。
// 作曲家名这类词原始命中几万、涉及的实体只有几百，逐实体探测凑不满一页就会扫完全库，所以阈值按几万行取。
const rawHitProbeLimit = 65536

var rawHitProbeLimitSQL = strconv.Itoa(rawHitProbeLimit)

func rawHitProbeSQL(predicate string) string {
	return `SELECT count(*) AS n FROM (SELECT 1 FROM catalog_search_values v WHERE ` + predicate + ` LIMIT ` + strconv.Itoa(rawHitProbeLimit+1) + `) raw_probe`
}

// pageWindowSQL 返回取一页需要排出的前 limit+offset 行；合法页码可能接近 bigint 上限，相加溢出时取最大值。
func pageWindowSQL(limit, offset string) string {
	return `(CASE WHEN ` + offset + `::bigint>9223372036854775807-` + limit + `::bigint
 THEN 9223372036854775807 ELSE ` + limit + `::bigint+` + offset + `::bigint END)`
}

// subjectMatchSQL 先按来源主键读该对象的完整字段，再检查搜索谓词。
// OFFSET 0 保留这一关联边界，避免通用计划为每个对象重扫热门词的全局GIN命中。
func subjectMatchSQL(relation, predicate string) string {
	columns := "field,normalized_value,projection_generation,short_grams,loose_value,loose_grams"
	if strings.Contains(predicate, "v.compact_value") {
		columns += ",compact_value,compact_grams"
	}
	return `EXISTS (SELECT 1 FROM (SELECT ` + columns + ` FROM catalog_search_values WHERE ` + relation + ` OFFSET 0) v
 WHERE ` + predicate + ` OFFSET 0)`
}

func (p searchPlan) normalizedEntityMatchSQL(entity, release, predicate string) string {
	if p.kind == "tracks" {
		return `(` + subjectMatchSQL("track_id="+entity, predicate) + ` OR ` + subjectMatchSQL("release_id="+release, predicate) + `)`
	}
	if p.representativeOnly {
		// release 已是当前可见代表，只查它本身。OFFSET 0 保留逐个判断，避免规划器先算出全部曲目的命中再做哈希。
		return `(` + subjectMatchSQL("release_id="+release, predicate) + `
 OR EXISTS (SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=` + release + ` AND t.source_status='present'
  AND ` + subjectMatchSQL("track_id=t.id", predicate) + ` OFFSET 0))`
	}
	link := "r.group_id=" + entity
	if p.kind == "releases" {
		link = "r.id=" + entity
	}
	return `EXISTS (SELECT 1 FROM releases r WHERE ` + link + ` AND (
 (` + subjectMatchSQL("release_id=r.id", predicate) + `
  AND EXISTS (SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=r.id AND t.source_status='present'))
 OR EXISTS (SELECT 1 FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=r.id AND t.source_status='present'
  AND ` + subjectMatchSQL("track_id=t.id", predicate) + `)
 ) OFFSET 0)`
}

// 搜索代表选择只需知道每个发行是否至少有一首在场曲目，不先聚合全库曲目。
// OFFSET 0 保持按发行关联的 EXISTS；语义与 releasesql.ReleaseVisiblePredicate 相同。
const searchReleaseVisiblePredicate = `EXISTS (
 SELECT 1 FROM media visible_media JOIN tracks visible_tracks ON visible_tracks.medium_id=visible_media.id
 WHERE visible_media.release_id=releases.id AND visible_tracks.source_status='present' OFFSET 0
)`

// candidateIsRepresentativeSQL 判断发行 candidate 是否为本组当前可见的代表版本。
const candidateIsRepresentativeSQL = `candidate.id=(
  SELECT releases.id FROM ` + releasesql.ReleaseSource + `
  WHERE releases.group_id=candidate.group_id AND ` + searchReleaseVisiblePredicate + `
  ORDER BY ` + releasesql.ReleaseGroupMemberOrder + ` LIMIT 1
 )`

// orderedEntitiesSQL 的前缀键只支持增量排序，后面仍比较完整标题，超过128 scalar不会被截词或误排。
func (p searchPlan) orderedEntitiesSQL() string {
	if p.kind == "tracks" {
		return `SELECT s.subject_id AS entity_id,s.search_title AS sort_title,left(s.search_title,128) COLLATE "C" AS sort_prefix
 FROM catalog_projection_subject_state s
 WHERE s.subject_kind='track' AND s.search_applied_generation=$7
 ORDER BY sort_prefix,s.search_title COLLATE "C",s.subject_id OFFSET 0`
	}
	if p.kind == "releases" {
		return `SELECT s.subject_id AS entity_id,s.search_title AS sort_title,left(s.search_title,128) COLLATE "C" AS sort_prefix FROM catalog_projection_subject_state s
 WHERE s.subject_kind='release' AND s.search_applied_generation=$7
 ORDER BY sort_prefix,s.search_title COLLATE "C",s.subject_id OFFSET 0`
	}
	// 先沿发行标题索引有序探测，只保留各组当前代表；不用为热门词先聚合全库在场曲目。
	// 同标题最后仍按group ID排序，不能沿用发行ID；OFFSET 0保留有序候选流，LIMIT在完整匹配之后。
	representative := ""
	if p.representativeOnly {
		representative = ",s.subject_id AS release_id"
	}
	return `SELECT placement.group_id AS entity_id,s.search_title AS sort_title,s.sort_prefix` + representative + ` FROM (
 SELECT subject_id,search_title,left(search_title,128) COLLATE "C" AS sort_prefix
 FROM catalog_projection_subject_state WHERE subject_kind='release' AND search_applied_generation=$7
 ORDER BY sort_prefix,search_title COLLATE "C",subject_id OFFSET 0
 ) s JOIN LATERAL (
 SELECT candidate.group_id FROM releases candidate WHERE candidate.id=s.subject_id AND ` + candidateIsRepresentativeSQL + ` OFFSET 0
 ) placement ON TRUE
 ORDER BY s.sort_prefix,s.search_title COLLATE "C",placement.group_id OFFSET 0`
}

func (p searchPlan) attentionSQL(entity string) string {
	link := "releases.group_id=" + entity
	if p.kind == "releases" {
		link = "releases.id=" + entity
	}
	return `EXISTS (SELECT 1 FROM ` + releasesql.ReleaseSource + ` WHERE ` + link + ` AND ` + releasesql.ReleaseVisiblePredicate + ` AND ` + releasesql.ReleaseAttentionExpression + `>0)`
}

func (p searchPlan) orderedTierSQL(rank int, remaining, exclude string, attention bool) string {
	release := ""
	if p.kind == "tracks" {
		release = "placement.release_id"
	} else if p.representativeOnly {
		release = "b.release_id"
	}
	predicate := p.matchPredicate + fmt.Sprintf(" AND (%s)=%d", normalizedSearchRank, rank)
	query := `SELECT b.entity_id,` + fmt.Sprint(rank) + ` AS match_rank,b.sort_title FROM (` + p.orderedEntitiesSQL() + `) b `
	if p.kind == "tracks" {
		candidate, representative := "", ""
		if p.representativeOnly {
			candidate, representative = ` JOIN releases candidate ON candidate.id=m.release_id`, ` AND `+candidateIsRepresentativeSQL
		}
		query += `JOIN LATERAL (SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id` + candidate + `
 WHERE t.id=b.entity_id AND t.source_status='present'` + representative + ` OFFSET 0) placement ON TRUE `
	}
	query += `WHERE ` + exclude + ` AND ` + p.normalizedEntityMatchSQL("b.entity_id", release, predicate)
	if attention {
		query += ` AND ` + p.attentionSQL("b.entity_id")
	}
	// 子查询已按完整标题/ID有序；保留同序LIMIT，外层仅对这一页重排成统一DTO顺序。
	order := `b.sort_prefix,b.sort_title COLLATE "C",b.entity_id`
	return query + ` ORDER BY ` + order + ` LIMIT (` + remaining + `)`
}

// denseCountCandidatesSQL 从唯一基表逐个做完整匹配；LIMIT1001前没有实体聚合或候选截取。
func (p searchPlan) denseCountCandidatesSQL(attention bool) string {
	entity, release, base := "g.id", "", "release_groups g"
	condition := ""
	if p.kind == "tracks" {
		entity, release, base = "t.id", "m.release_id", "tracks t JOIN media m ON m.id=t.medium_id"
		condition = " AND t.source_status='present'"
	} else if p.kind == "releases" {
		entity, base = "r0.id", "releases r0"
	}
	query := `SELECT ` + entity + ` FROM ` + base + ` WHERE (SELECT n FROM count_probe)>` + rawHitProbeLimitSQL + condition +
		` AND ` + p.normalizedEntityMatchSQL(entity, release, p.matchPredicate)
	if attention {
		query += ` AND ` + p.attentionSQL(entity)
	}
	return query
}

// normalizedCountSQL 的有界计数仅在探测确认稀疏时物化完整原始命中（不超过 rawHitProbeLimit 行），
// 密集时逐实体探测，找满1001个就停。精确计数没有早停机会，直接使用全部原始命中，避免逐实体关联全库。
// 显式的原始命中边界防止新增关系索引后planner反向逐曲目扫描值表。
func (p searchPlan) normalizedCountSQL(bounded, attention bool) string {
	prefix, candidates := p.matchingSourcesSQL(bounded), p.matchingCandidatesSQL(attention)
	if !bounded {
		return prefix + ` SELECT COUNT(*) FROM (` + candidates + `) counted`
	}
	broad := p.denseCountCandidatesSQL(attention)
	candidates += ` LIMIT 1001`
	broad += ` LIMIT 1001`
	return prefix + ` SELECT COUNT(*) FROM (SELECT * FROM (` + candidates + `) sparse WHERE (SELECT n FROM count_probe)<=` + rawHitProbeLimitSQL + `
 UNION ALL SELECT * FROM (` + broad + `) dense) counted`
}

// matchingTracksCTE 把 source 里的命中传播成去重后的在场曲目：曲目命中直接取，发行命中经介质展开。
// 计数与歌曲页取页都从它出发，代价只随命中规模增长，不从全部曲目逐行判断。
func matchingTracksCTE(source string) string {
	return `matching_tracks AS (
 SELECT t.id FROM ` + source + ` h JOIN tracks t ON t.id=h.track_id
 WHERE h.track_id IS NOT NULL AND t.source_status='present'
 UNION
 SELECT t.id FROM ` + source + ` h JOIN media m ON m.release_id=h.release_id JOIN tracks t ON t.medium_id=m.id
 WHERE h.release_id IS NOT NULL AND t.source_status='present')`
}

// matchingSourcesSQL 物化原始命中并传播到曲目或可见发行。probed 为真时先探测，超过阈值就不物化，由密集路径承担。
// 旧搜索没有原始命中表，曲目直接从命中关系传播，不探测。
func (p searchPlan) matchingSourcesSQL(probed bool) string {
	if p.mode != "normalized" {
		return "WITH " + p.hits + ", " + matchingTracksCTE("hits")
	}
	probe, sparse := "", ""
	if probed {
		probe = `count_probe AS MATERIALIZED (` + rawHitProbeSQL(p.matchPredicate) + `),
 `
		sparse = `(SELECT n FROM count_probe)<=` + rawHitProbeLimitSQL + ` AND `
	}
	prefix := `WITH ` + probe + `hit_subjects AS MATERIALIZED (
 SELECT v.release_id,v.track_id FROM catalog_search_values v
 WHERE ` + sparse + p.matchPredicate + `), `
	if p.kind == "tracks" {
		return prefix + matchingTracksCTE("hit_subjects")
	}
	return prefix + `matching_releases AS NOT MATERIALIZED (
 SELECT h.release_id FROM hit_subjects h JOIN releases ON releases.id=h.release_id
 WHERE h.release_id IS NOT NULL AND ` + releasesql.ReleaseVisiblePredicate + `
 UNION ALL
 SELECT m.release_id FROM hit_subjects h JOIN tracks t ON t.id=h.track_id JOIN media m ON m.id=t.medium_id
 WHERE h.track_id IS NOT NULL AND t.source_status='present')`
}

func (p searchPlan) matchingCandidatesSQL(attention bool) string {
	if p.kind == "tracks" {
		return `SELECT id FROM matching_tracks`
	}
	entity := "r.id"
	candidates := `SELECT r.id FROM releases r WHERE (r.id IN (SELECT release_id FROM matching_releases)) IS TRUE`
	if p.kind == "albums" {
		entity = "g.id"
		candidates = `SELECT g.id FROM release_groups g WHERE (g.id IN (
 SELECT r.group_id FROM matching_releases mr JOIN releases r ON r.id=mr.release_id)) IS TRUE`
	}
	if attention {
		candidates += ` AND ` + p.attentionSQL(entity)
	}
	return candidates
}
