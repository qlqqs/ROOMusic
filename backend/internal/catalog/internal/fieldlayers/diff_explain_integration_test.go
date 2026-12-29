package fieldlayers

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

type planNode struct {
	Type     string     `json:"Node Type"`
	Relation string     `json:"Relation Name"`
	Index    string     `json:"Index Name"`
	HashCond string     `json:"Hash Cond"`
	Children []planNode `json:"Plans"`
}

// 完整键的哈希条件，两边次序由规划器决定。同一语句里第二次出现的别名会带编号，例如 n_1。
var fullKey = regexp.MustCompile(`^\((n(_\d+)?\.key = )?ARRAY\[[^\]]*release_id[^\]]*track_id[^\]]*field[^\]]*layer[^\]]*source\]( = n(_\d+)?\.key)?\)$`)

func (n planNode) walk(visit func(planNode)) {
	visit(n)
	for _, child := range n.Children {
		child.walk(visit)
	}
}

// 取刷新实际执行的写入语句看计划，防止范围条件退回整表扫描、同一发行的行两两比较。
func TestPostgreSQLFieldLayersDiffPlans(t *testing.T) {
	f := newDiffFixture(t)
	f.exec(f.db, `INSERT INTO release_groups(id) SELECT md5('group'||n)::uuid FROM generate_series(1,400) n`)
	f.exec(f.db, `INSERT INTO releases(id,group_id,title,artist,label,year)
		SELECT md5('release'||n)::uuid,md5('group'||n)::uuid,'专辑'||n,'合成艺人','厂牌'||n%7,1980+n%40 FROM generate_series(1,400) n`)
	f.exec(f.db, `INSERT INTO media(id,release_id,position) SELECT md5('medium'||n)::uuid,md5('release'||n)::uuid,1 FROM generate_series(1,400) n`)
	f.exec(f.db, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at)
		SELECT gen_random_uuid(),md5('medium'||n)::uuid,p,'曲'||p,'合成艺人',$1,n||'/'||p||'.flac','present',now()
		FROM generate_series(1,400) n CROSS JOIN generate_series(1,CASE WHEN n=1 THEN 200 ELSE 6 END) p`, f.root)
	f.commit(func(tx *sql.Tx) error {
		return RefreshReleases(t.Context(), tx, f.strings(tx, `SELECT id::text FROM releases`))
	})
	postgrestest.AnalyzeSchema(t, t.Context(), f.db)

	const scopeKey, trackKey = "catalog_field_layers_release_id_track_id_field_layer_source_key", "catalog_field_layers_track"
	large := f.strings(f.db, `SELECT md5('release1')::uuid::text`)
	single := f.strings(f.db, `SELECT md5('release2')::uuid::text`)
	several := f.strings(f.db, `SELECT md5('release'||n)::uuid::text FROM generate_series(1,10) n`)
	track := f.strings(f.db, `SELECT id::text FROM tracks WHERE medium_id=md5('medium2')::uuid LIMIT 1`)[0]
	for _, tc := range []struct {
		name       string
		refresh    func(*sql.Tx) error
		statements int
	}{
		{"一个发行", func(tx *sql.Tx) error { return RefreshReleases(t.Context(), tx, single) }, 3},
		{"一个大发行", func(tx *sql.Tx) error { return RefreshReleases(t.Context(), tx, large) }, 3},
		{"十个发行", func(tx *sql.Tx) error { return RefreshReleases(t.Context(), tx, several) }, 3},
		{"歌词", func(tx *sql.Tx) error { return RefreshLyrics(t.Context(), tx, single[0], track) }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := f.begin(nil)
			defer tx.Rollback()
			f.trace.take()
			if err := tc.refresh(tx); err != nil {
				t.Fatal(err)
			}
			checked := 0
			for _, statement := range f.trace.take() {
				moved := strings.HasPrefix(statement.SQL, "DELETE FROM catalog_field_layers")
				if !moved && !strings.Contains(statement.SQL, "UPDATE catalog_field_layers") {
					continue
				}
				checked++
				var raw []byte
				if err := tx.QueryRowContext(t.Context(), "EXPLAIN (FORMAT JSON) "+statement.SQL, statement.Args...).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				var plans []struct{ Plan planNode }
				if err := json.Unmarshal(raw, &plans); err != nil {
					t.Fatal(err)
				}
				scans, joins := 0, 0
				plans[0].Plan.walk(func(n planNode) {
					problem := ""
					switch {
					case n.Type == "Bitmap Index Scan" || strings.HasPrefix(n.Type, "Index"):
						if strings.HasPrefix(n.Index, "catalog_field_layers") {
							scans++
							if n.Index != scopeKey && n.Index != trackKey {
								problem = "范围条件走了其他索引 " + n.Index
							}
						}
					case n.Relation == "catalog_field_layers" && n.Type != "ModifyTable" && n.Type != "Bitmap Heap Scan":
						problem = "没有经索引读取取值行"
					case !moved && (n.Type == "Nested Loop" || n.Type == "Merge Join"):
						problem = "新旧行没有用完整键的哈希连接"
					case !moved && n.Type == "Hash Join":
						joins++
						if !fullKey.MatchString(n.HashCond) {
							problem = fmt.Sprintf("哈希条件 %s 不是完整的唯一键", n.HashCond)
						}
					}
					if problem != "" {
						t.Errorf("%s：%s\n语句 %s\n计划 %s", n.Type, problem, statement.SQL, raw)
					}
				})
				if scans == 0 || !moved && joins == 0 {
					t.Errorf("计划里没有找到取值行的索引读取或新旧行的连接：%s", raw)
				}
			}
			if checked != tc.statements {
				t.Errorf("核对了 %d 条写入语句，期望 %d 条", checked, tc.statements)
			}
		})
	}
}
