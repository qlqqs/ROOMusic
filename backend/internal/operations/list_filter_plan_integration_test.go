package operations

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 改前的筛选写法：EXISTS 与目标列、来源表达式用 OR 连接。用它对照新写法的结果集与顺序。
const referenceListFilter = ` WHERE EXISTS (SELECT 1 FROM operations_release_targets ort WHERE ort.operation_id=o.id AND ort.release_id=$1::uuid)
 OR (o.target_type='release' AND o.target_id=$1::uuid)
 OR EXISTS (SELECT 1 FROM operations_artist_targets oat WHERE oat.operation_id=o.id AND oat.artist_id=$2::uuid)
 OR (o.target_type='release_group' AND o.target_id=$3::uuid)
 OR (o.after_state #>> '{source,release_id}')=$4`

// R13a：按发行、艺人、专辑与来源筛选时，计数与分页都由各路索引取 ID 再按主键连回 operations，不整表扫描；
// 结果与改前的 OR 写法逐条一致，同时命中多路的记录只出现一次。
func TestPostgreSQLListTargetFiltersUseIndexes(t *testing.T) {
	f := newRunFixture(t)
	ctx := t.Context()
	artist, otherArtist, source := uuid.New(), uuid.New(), uuid.New()
	f.exec(`INSERT INTO artists(id,initial_name) VALUES($1::uuid,'筛选艺人'),($2::uuid,'另一位艺人')`, artist, otherArtist)
	// 噪声记录：随机目标、随机来源，各自也有目标表行，让统计信息接近真实规模。
	f.exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,created_at)
 SELECT gen_random_uuid(),$1,'release_correction','release',gen_random_uuid(),gen_random_uuid(),'noise',1,2,'{}',
 CASE WHEN n%10=0 THEN jsonb_build_object('source',jsonb_build_object('release_id',gen_random_uuid()::text)) ELSE '{}' END,'{}','noise',
 timestamptz '2026-01-01T00:00:00Z'+n*interval '1 second' FROM generate_series(1,6000) n`, f.actorID)
	f.exec(`INSERT INTO operations_release_targets(operation_id,release_id) SELECT id,gen_random_uuid() FROM operations WHERE request_id='noise' AND random()<0.3`)

	insert := func(operationType, targetType, targetID, afterState, at string) string {
		t.Helper()
		id := uuid.New()
		f.exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,created_at)
 VALUES($1::uuid,$2::uuid,$3,$4,$5::uuid,gen_random_uuid(),'f',1,2,'{}',$6::jsonb,'{}','fixture',$7::timestamptz)`, id, f.actorID, operationType, targetType, targetID, afterState, at)
		return id
	}
	// 发行：目标列直接指向、只在目标表里、两者都有（只能出现一次）。
	direct := insert(TypeReleaseCorrection, TargetRelease, f.releaseID, `{}`, "2026-03-01T00:00:01Z")
	merged := insert(TypeReleaseGroupDefault, TargetReleaseGroup, uuid.New(), `{}`, "2026-03-01T00:00:02Z")
	f.exec(`INSERT INTO operations_release_targets(operation_id,release_id) VALUES($1::uuid,$2::uuid)`, merged, f.releaseID)
	both := insert(TypeReleaseCorrection, TargetRelease, f.releaseID, `{}`, "2026-03-01T00:00:03Z")
	f.exec(`INSERT INTO operations_release_targets(operation_id,release_id) VALUES($1::uuid,$2::uuid)`, both, f.releaseID)
	// 艺人只经目标表匹配；目标列写着这位艺人但没有目标表行的记录不计入（与改前一致）。
	renamed := insert(TypeArtistRename, TargetArtist, artist, `{}`, "2026-03-01T00:00:04Z")
	f.exec(`INSERT INTO operations_artist_targets(operation_id,artist_id) VALUES($1::uuid,$2::uuid)`, renamed, artist)
	artistMerge := insert(TypeArtistMerge, TargetArtist, otherArtist, `{}`, "2026-03-01T00:00:05Z")
	f.exec(`INSERT INTO operations_artist_targets(operation_id,artist_id) VALUES($1::uuid,$2::uuid),($1::uuid,$3::uuid)`, artistMerge, artist, otherArtist)
	insert(TypeArtistRename, TargetArtist, artist, `{}`, "2026-03-01T00:00:06Z")
	group := insert(TypeReleaseGroupDefault, TargetReleaseGroup, f.groupID, `{}`, "2026-03-01T00:00:07Z")
	// 来源：认领记录的目标是别的发行；同一时刻的并列记录按 id 倒序。
	claimState := `{"source":{"release_id":"` + source + `"}}`
	claim := insert(TypeReleaseClaim, TargetRelease, uuid.New(), claimState, "2026-03-01T00:00:08Z")
	tied := insert(TypeReleaseClaim, TargetRelease, f.releaseID, claimState, "2026-03-01T00:00:08Z")
	f.exec("ANALYZE operations")
	f.exec("ANALYZE operations_release_targets")
	f.exec("ANALYZE operations_artist_targets")

	params := ListParams{
		Targets: []Target{{TargetRelease, f.releaseID}, {TargetArtist, artist}, {TargetReleaseGroup, f.groupID}},
		Sources: []string{source},
	}
	reference := referenceIDs(t, f.database, f.releaseID, artist, f.groupID, source)
	want := []string{direct, merged, both, renamed, artistMerge, group, claim, tied}
	if got := sortedCopy(reference); !slices.Equal(got, sortedCopy(want)) {
		t.Fatalf("改前写法的结果 %v，期望 %v", got, want)
	}
	all, err := List(ctx, f.database, ListParams{Targets: params.Targets, Sources: params.Sources, Page: 1, PageSize: 100})
	if err != nil || all.Total != int64(len(reference)) || !slices.Equal(recordIDs(all), reference) {
		t.Fatalf("List = total %d %v, %v；期望改前写法的 %d 条 %v", all.Total, recordIDs(all), err, len(reference), reference)
	}
	for page := 1; page <= 3; page++ {
		listed, err := List(ctx, f.database, ListParams{Targets: params.Targets, Sources: params.Sources, Page: page, PageSize: 3})
		start := min((page-1)*3, len(reference))
		if err != nil || listed.Total != int64(len(reference)) || !slices.Equal(recordIDs(listed), reference[start:min(start+3, len(reference))]) {
			t.Errorf("第 %d 页 = total %d %v, %v", page, listed.Total, recordIDs(listed), err)
		}
	}
	for name, tc := range map[string]struct {
		params ListParams
		want   []string
	}{
		"release": {ListParams{Targets: []Target{{TargetRelease, f.releaseID}}}, []string{direct, merged, both, tied}},
		"artist":  {ListParams{Targets: []Target{{TargetArtist, artist}}}, []string{renamed, artistMerge}},
		"group":   {ListParams{Targets: []Target{{TargetReleaseGroup, f.groupID}}}, []string{group}},
		"source":  {ListParams{Sources: []string{source}}, []string{claim, tied}},
	} {
		tc.params.Page, tc.params.PageSize = 1, 100
		listed, err := List(ctx, f.database, tc.params)
		if err != nil || listed.Total != int64(len(tc.want)) || !slices.Equal(sortedCopy(recordIDs(listed)), sortedCopy(tc.want)) {
			t.Errorf("%s 筛选 = total %d %v, %v；期望 %v", name, listed.Total, recordIDs(listed), err, tc.want)
		}
	}

	// 小表上规划器本来就会选顺序扫描；关掉顺序扫描后，若写法合不成各路索引扫描，计划里仍会出现整表扫描或 OR 里的子计划。
	tx, err := f.database.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SET LOCAL enable_seqscan=off"); err != nil {
		t.Fatal(err)
	}
	where, arguments := listFilter(params)
	countPlan := explainPlan(t, ctx, tx, "SELECT COUNT(*) FROM operations o"+where, arguments...)
	probe := &curationPlanProbe{Tx: tx}
	if _, err := List(ctx, probe, ListParams{Targets: params.Targets, Sources: params.Sources, Page: 2, PageSize: 3}); err != nil {
		t.Fatal(err)
	}
	for label, plan := range map[string]string{"计数": countPlan, "分页": probe.plan} {
		for _, index := range []string{"operations_release_targets_release_idx", "operations_target_index", "operations_artist_targets_artist_idx", "operations_claim_source_index"} {
			if !strings.Contains(plan, index) {
				t.Errorf("%s计划没有用 %s：\n%s", label, index, plan)
			}
		}
		for _, forbidden := range []string{"Seq Scan on operations", "SubPlan"} {
			if strings.Contains(plan, forbidden) {
				t.Errorf("%s计划出现 %q：\n%s", label, forbidden, plan)
			}
		}
	}
}

func referenceIDs(t *testing.T, database *sql.DB, release, artist, group, source string) []string {
	t.Helper()
	rows, err := database.Query(`SELECT o.id::text FROM operations o`+referenceListFilter+` ORDER BY o.created_at DESC,o.id DESC`, release, artist, group, source)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ids
}

func recordIDs(page Page) []string {
	ids := make([]string, len(page.Items))
	for i, item := range page.Items {
		ids[i] = item.ID
	}
	return ids
}

func explainPlan(t *testing.T, ctx context.Context, tx *sql.Tx, query string, arguments ...any) string {
	t.Helper()
	rows, err := tx.QueryContext(ctx, "EXPLAIN (COSTS OFF) "+query, arguments...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}
