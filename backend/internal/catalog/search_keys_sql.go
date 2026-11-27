package catalog

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// searchKeyBranch 只持有服务端列名、参数位置和条件；用户文字始终通过参数绑定。
// 同一套 N/L1/L2 分支用于完整匹配、逐层探测及最佳说明，避免计数与分页集合分叉。
type searchKeyBranch struct {
	value, grams, key, escaped, gram, guard string
	loose                                   bool
	trigram                                 bool
}

func looseSearchEnabled(key, loose string) bool {
	return loose != "" && (loose == key || utf8.RuneCountInString(strings.ReplaceAll(loose, " ", "")) >= 2)
}

func searchKeyArgs(key string) []any {
	return []any{key, searchindex.EscapeLike(key), searchindex.QueryGram(key)}
}

// 两种去标点查询键按同一顺序绑定原值、LIKE 字面量和短片段。
func punctuationQueryArgs(normalized string) []any {
	separated, compact := textnorm.SearchLoose(normalized), textnorm.SearchCompact(normalized)
	return []any{[]string{separated, compact},
		[]string{searchindex.EscapeLike(separated), searchindex.EscapeLike(compact)},
		[]string{searchindex.QueryGram(separated), searchindex.QueryGram(compact)}}
}

func (b searchKeyBranch) match(rank int) string {
	value := b.value
	if !b.trigram {
		value = "(" + value + " || '')"
	}
	condition := b.guard + " AND " + b.grams + " @> ARRAY[" + b.gram + "]::text[]"
	if b.loose {
		condition += " AND " + b.value + " IS NOT NULL"
	}
	if rank == 0 {
		return condition + " AND md5(" + b.value + ")=md5(" + b.key + ") AND " + b.value + ` COLLATE "C"=` + b.key + ` COLLATE "C"`
	}
	condition += " AND " + value + " LIKE '%' || " + b.escaped + " || '%' ESCAPE '~'"
	prefix := b.value + " LIKE " + b.escaped + " || '%' ESCAPE '~'"
	if rank == 1 {
		condition += " AND " + prefix + " AND " + b.value + "<>" + b.key
	} else if rank == 2 {
		condition += " AND NOT (" + prefix + ")"
	}
	return condition
}

func searchBranchesMatch(branches []searchKeyBranch, rank int) string {
	parts := make([]string, 0, len(branches))
	for _, b := range branches {
		if rank >= 0 && b.loose != (rank%2 == 1) {
			continue
		}
		level := -1
		if rank >= 0 {
			level = rank / 2
		}
		parts = append(parts, "("+b.match(level)+")")
	}
	if len(parts) == 0 {
		return "FALSE"
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

func searchBranchesRank(branches []searchKeyBranch) string {
	parts := make([]string, 0, len(branches))
	for _, b := range branches {
		bias := 0
		if b.loose {
			bias = 1
		}
		parts = append(parts, "CASE WHEN "+b.match(-1)+" THEN CASE WHEN "+b.value+"="+b.key+fmt.Sprintf(" THEN %d WHEN ", bias)+b.value+" LIKE "+b.escaped+fmt.Sprintf(" || '%%' ESCAPE '~' THEN %d ELSE %d END ELSE 6 END", 2+bias, 4+bias))
	}
	return "LEAST(" + strings.Join(parts, ",") + ")"
}

// 一组查询参数依次保存键、转义后的 LIKE 字面量、短片段。两种去标点键共用数组参数。
type searchParam struct {
	first, element int
	text           string
	trigram        bool
}

func (p searchParam) sql(offset int) string {
	if p.element > 0 {
		return fmt.Sprintf("($%d::text[])[%d]", p.first+offset, p.element)
	}
	return fmt.Sprintf("$%d", p.first+offset)
}

func (p searchParam) branch(alias, value, grams, guard string, loose bool) searchKeyBranch {
	return searchKeyBranch{value: alias + "." + value, grams: alias + "." + grams, key: p.sql(0),
		escaped: p.sql(1), gram: p.sql(2), guard: guard, loose: loose, trigram: p.trigram}
}

// 每种去标点查询键都匹配两种已存的去标点键，以及字段原键。编号仅有删除式键。
func keyBranches(alias, scope string, normal searchParam, variants []searchParam, prune bool) []searchKeyBranch {
	key := normal.sql(0)
	result := []searchKeyBranch{normal.branch(alias, "normalized_value", "short_grams", scope+" AND "+key+"<>''", false)}
	for i, variant := range variants {
		if prune && (!looseSearchEnabled(normal.text, variant.text) || (i > 0 && variant.text == variants[0].text)) {
			continue
		}
		loose := variant.sql(0)
		guard := scope + " AND " + loose + "<>'' AND (" + loose + "=" + key + " OR char_length(replace(" + loose + ",' ',''))>=2)"
		result = append(result, variant.branch(alias, "loose_value", "loose_grams", guard, true))
		if len(variants) == 2 {
			result = append(result, variant.branch(alias, "compact_value", "compact_grams", guard, true))
		}
		if !prune || variant.text != normal.text {
			result = append(result, variant.branch(alias, "normalized_value", "short_grams", guard+" AND "+loose+"<>"+key, true))
		}
	}
	return result
}

// 即使某个分支被裁去，也为完整绑定参数声明类型。
const normalizedSearchGuard = `$1::text<>'' AND $2::text IS NOT NULL AND $3::text IS NOT NULL
 AND $4::text IS NOT NULL AND $5::text IS NOT NULL AND $6::text IS NOT NULL
 AND $8::text[] IS NOT NULL AND $9::text[] IS NOT NULL AND $10::text[] IS NOT NULL
 AND $11::text IS NOT NULL AND $12::text IS NOT NULL AND $13::text IS NOT NULL AND v.projection_generation=$7`

func catalogSearchBranches(p *searchPlan) []searchKeyBranch {
	normal := searchParam{first: 1, trigram: true}
	number := searchParam{first: 4, trigram: true}
	separated := searchParam{first: 8, element: 1, trigram: true}
	compact := searchParam{first: 8, element: 2, trigram: true}
	numberLoose := searchParam{first: 11, trigram: true}
	if p != nil {
		normal.text, normal.trigram = p.args[0].(string), p.trigrams[0]
		number.text, number.trigram = p.args[3].(string), p.trigrams[1]
		separated.text, separated.trigram = p.args[7].([]string)[0], p.trigrams[2]
		compact.text, compact.trigram = p.args[7].([]string)[1], p.trigrams[4]
		numberLoose.text, numberLoose.trigram = p.args[10].(string), p.trigrams[3]
	}
	textVariants := []searchParam{separated, compact}
	if p != nil && normal.text == number.text && separated.text == compact.text && separated.text == numberLoose.text {
		return keyBranches("v", "TRUE", normal, textVariants, true)
	}
	scoped := keyBranches("v", "v.field NOT IN ('catalog_number','work_catalog')", normal, textVariants, p != nil)
	return append(scoped, keyBranches("v", "v.field IN ('catalog_number','work_catalog')", number, []searchParam{numberLoose}, p != nil)...)
}

var normalizedSearchRank = searchBranchesRank(catalogSearchBranches(nil))

func (p searchPlan) normalizedMatch(rank int) string {
	return normalizedSearchGuard + " AND " + searchBranchesMatch(catalogSearchBranches(&p), rank)
}

func artistSearchBranches(key string, variants []string, trigrams [3]bool) []searchKeyBranch {
	normal := searchParam{first: 1, text: key, trigram: trigrams[0]}
	return keyBranches("n", "TRUE", normal, []searchParam{
		{first: 4, element: 1, text: variants[0], trigram: trigrams[1]},
		{first: 4, element: 2, text: variants[1], trigram: trigrams[2]},
	}, true)
}

func artistNamePredicate(branches []searchKeyBranch) string {
	return `$1::text<>'' AND $2::text IS NOT NULL AND $3::text IS NOT NULL
 AND $4::text[] IS NOT NULL AND $5::text[] IS NOT NULL AND $6::text[] IS NOT NULL
 AND n.projection_generation=(SELECT published_generation FROM catalog_projection_state WHERE capability='artists') AND ` + searchBranchesMatch(branches, -1)
}
