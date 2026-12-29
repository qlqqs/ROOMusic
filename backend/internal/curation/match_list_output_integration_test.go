package curation

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 列表改成先取键再取大列之前的写法，只作为下面用例比较输出的参照。
const (
	wideUnmatchedSQL = `WITH visible AS (` + catalog.VisibleReleaseIDsSQL + `),
 unmatched AS (
   SELECT m.release_id,m.source,m.status,m.reason,m.conflicts,m.candidates,m.checked_at,m.snapshot_id,s.file_digest,
     s.result#>'{match_snapshot,pages}' AS search_pages,s.result->'blocked' AS blocked,s.result->'skipped_sources' AS skipped_sources,
     s.result->>'method' AS method,s.result->>'mode' AS mode,s.result->>'fingerprint' AS fingerprint,
     ` + activeMatchDismissalSQL + ` AS dismissal
   FROM curation_release_match_results m JOIN visible v ON v.id=m.release_id
   JOIN curation_eligible_releases e ON e.id=v.id
   ` + sourceWorkJoinSQL + `
   LEFT JOIN ` + activeDismissals + ` d ON d.release_id=v.id AND d.source=m.source
   WHERE m.status='unmatched' AND ` + installedMatchSourceSQL + ` AND ` + unmatchedCurrentSQL + `
   AND ` + noMatchedSourceSQL + `
 ), filtered AS (SELECT * FROM unmatched WHERE (dismissal IS NOT NULL)=($4='dismissed')),
 page AS (SELECT * FROM filtered ORDER BY checked_at DESC NULLS LAST,release_id,source LIMIT $3 OFFSET ($2::bigint-1)*$3),
 items AS (
   SELECT p.*,r.group_id,r.title,coalesce(nullif(r.album_artist,''),r.artist,'') AS artist,
     coalesce(r.relative_directory,'') AS directory,
     local.fields->>'barcode' AS barcode,local.fields->>'catalog_number' AS catalog_number,
     EXISTS(SELECT FROM media m JOIN tracks t ON t.medium_id=m.id JOIN track_identifiers i ON i.track_id=t.id
       WHERE m.release_id=p.release_id AND t.source_status='present' AND i.kind='mb_disc' AND i.value<>'') AS has_disc_id,
     media.track_count,media.disc_count,media.discs
   FROM page p JOIN release_effective r ON r.id=p.release_id
   CROSS JOIN LATERAL (
     SELECT jsonb_object_agg(field,value) AS fields FROM (
       SELECT DISTINCT ON (field) field,value FROM catalog_field_layers
       WHERE release_id=p.release_id AND track_id IS NULL AND field IN ('barcode','catalog_number')
         AND valid AND layer IN ('manual','model','scan') ORDER BY field,rank,source
     ) values_by_field
   ) local
   CROSS JOIN LATERAL (
     SELECT coalesce(sum(track_count),0) AS track_count,count(*) AS disc_count,
       coalesce(jsonb_agg(to_jsonb(disc) ORDER BY position),'[]') AS discs FROM (
       SELECT m.position,count(t.id) AS track_count FROM media m
       LEFT JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
       WHERE m.release_id=p.release_id GROUP BY m.id,m.position
     ) disc
   ) media
 )
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg(to_jsonb(m)||jsonb_build_object('local',` + localMatchEvidenceSQL + `,'candidates',` + matchCandidatesSQL + `) ORDER BY checked_at DESC NULLS LAST,release_id,source) FROM items m),'[]'),
   'pagination',jsonb_build_object('page',$2::bigint,'page_size',$3::int,'total',(SELECT count(*) FROM filtered)),
   'summary',jsonb_build_object('total',(SELECT count(DISTINCT release_id) FROM unmatched WHERE dismissal IS NULL),
                                'dismissed',(SELECT count(DISTINCT release_id) FROM unmatched WHERE dismissal IS NOT NULL)))`

	wideConflictsSQL = `WITH visible AS (` + catalog.VisibleReleaseIDsSQL + `),
 mapping AS (SELECT * FROM unnest($4::text[], $5::text[]) AS m(code, category)),
 conflicts AS (
   SELECT m.*,r.group_id,r.title,coalesce(nullif(r.album_artist,''),r.artist,'') artist,
     coalesce(r.relative_directory,'') AS directory,
     ` + activeMatchDismissalSQL + ` AS dismissal,
     ARRAY(SELECT category FROM (
       SELECT DISTINCT coalesce(mapping.category,'other') AS category
       FROM (
         SELECT unnest(m.conflicts) AS code
         UNION ALL SELECT m.reason WHERE m.reason <> ''
       ) c LEFT JOIN mapping USING(code)
     ) item_categories ORDER BY array_position($6::text[],category)) categories
   FROM curation_release_match_results m JOIN visible v ON v.id=m.release_id JOIN release_effective r ON r.id=v.id
   JOIN curation_eligible_releases eligible ON eligible.id=v.id
   LEFT JOIN ` + activeDismissals + ` d ON d.release_id=m.release_id AND d.source=m.source WHERE m.status='conflict' AND ` + installedMatchSourceSQL + `
   AND (m.reason='requery_disagrees' OR (` + noMatchedSourceSQL + `))
 ), filtered AS (SELECT * FROM conflicts WHERE ($3::text='' OR $3=ANY(categories)) AND (dismissal IS NOT NULL)=($7='dismissed')),
 category_counts AS (
   SELECT category,count(DISTINCT release_id) AS n FROM conflicts CROSS JOIN unnest(categories) c(category) WHERE dismissal IS NULL GROUP BY category
 )
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg((` + matchResultIndexSQL + ` || jsonb_build_object('release_id',m.release_id,'group_id',m.group_id,
   'title',m.title,'artist',m.artist,'directory',m.directory,'dismissal',m.dismissal,'categories',m.categories,
   'local',` + localMatchIndexSQL + `,'selection',NULL)) ORDER BY checked_at DESC,release_id,source) FROM
 (SELECT * FROM filtered ORDER BY checked_at DESC,release_id,source LIMIT $2 OFFSET ($1::bigint-1)*$2) m),'[]'),
 'pagination',jsonb_build_object('page',$1::bigint,'page_size',$2::int,'total',(SELECT count(*) FROM filtered)),
 'summary',jsonb_build_object('total',(SELECT count(DISTINCT release_id) FROM conflicts WHERE dismissal IS NULL),'dismissed',(SELECT count(DISTINCT release_id) FROM conflicts WHERE dismissal IS NOT NULL),'categories',
   (SELECT jsonb_object_agg(category,coalesce(n,0)) FROM unnest($6::text[]) c(category) LEFT JOIN category_counts USING(category))))`
)

const matchListRuleVersion = 7

// matchListRow 是一条合成的匹配结论。plugin 为空时是 MusicBrainz 的结论。
type matchListRow struct {
	release, plugin, status, reason string
	conflicts                       []string
	checked                         any
	state                           string
	version                         int
}

func seedMatchList(t *testing.T, db *sql.DB) {
	t.Helper()
	root, actor := uuid.New(), uuid.New()
	exec := func(query string, args ...any) { t.Helper(); scopeIndexExec(t, db, query, args...) }
	exec(`INSERT INTO library_roots(id,path,status) VALUES($1,$2,'active')`, root, t.TempDir())
	exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'match-list-admin','synthetic','admin')`, actor)
	exec(`INSERT INTO source_plugins(id,manifest,capabilities,sha256,wasm_hash,manifest_hash)
 VALUES('synthetic-list','{"name":"合成来源"}','["album_search"]','a','b','c')`)

	number := 0
	// 发行编号按顺序生成，检查时间相同的结论靠它和来源排出先后。
	release := func() string {
		number++
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", number)
		albumArtist := any("合成专辑艺人")
		if number%3 == 0 {
			albumArtist = nil
		}
		exec(`WITH g AS (INSERT INTO release_groups(id) VALUES(gen_random_uuid()) RETURNING id)
 INSERT INTO releases(id,group_id,title,artist,album_artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
 SELECT $1,id,$2,'合成艺人',$3,$4,$5,$1::uuid::text,'ordinary_directory' FROM g`,
			id, fmt.Sprintf("合成专辑 %02d", number), albumArtist, root, fmt.Sprintf("合成目录/%02d", number))
		for disc := 1; disc <= 1+number%2; disc++ {
			medium := uuid.New()
			exec(`INSERT INTO media(id,release_id,position,title) VALUES($1,$2,$3,'')`, medium, id, disc)
			for position := 1; position <= 2; position++ {
				track := uuid.New()
				exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_size,source_modified_at,duration_seconds)
 VALUES($1,$2,$3,'合成曲目','合成艺人',$4,$5,$6,'present','2026-01-01Z','physical',1000,'2026-01-01Z',180)`,
					track, medium, position, disc, root, fmt.Sprintf("合成目录/%02d/%d-%d.flac", number, disc, position))
				if number%4 == 0 {
					exec(`INSERT INTO track_identifiers(track_id,kind,value,ordinal) VALUES($1,'mb_disc',$2,1)`, track, fmt.Sprintf("disc-%d", disc))
				}
			}
		}
		exec(`INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown) VALUES
 ($1,'title','scan','',100,to_jsonb($2::text),true,true),($1,'barcode','scan','',100,to_jsonb($3::text),true,true)`,
			id, fmt.Sprintf("合成专辑 %02d", number), fmt.Sprintf("49%011d", number))
		return id
	}
	verdict := func(r matchListRow) {
		source, subject := "musicbrainz", "release"
		if r.plugin != "" {
			source, subject = "plugin:"+r.plugin, "plugin_release"
		}
		exec(`INSERT INTO curation_release_match_results(release_id,source,status,checked_at,reason,conflicts,candidates,accepted_differences,found_via_hint)
 VALUES($1,$2,$3,$4,$5,coalesce($6::text[],'{}'),$7,'{duration_soft}',$8)`, r.release, source, r.status, r.checked, r.reason, r.conflicts,
			`[{"source":"`+source+`","entity":"release","external_id":"候选甲","title":"合成候选","artist":"合成艺人","track_count":4,"score":0.5,
 "counts":{"matched":3},"conflicts":["track_count"],"tracks":[{"title":"不进列表"}]},
 {"source":"`+source+`","entity":"release","external_id":"候选乙","title":"合成候选乙","catalog_numbers":["SYN-1"]}]`, number%2 == 0)
		exec(`INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,match_rule_version,file_digest,result)
 VALUES($1,$2,1,'digest',$3,$4,'files',$5) ON CONFLICT(subject,target_id) DO NOTHING`, subject, r.release, r.state, r.version,
			`{"method":"text","mode":"auto","fingerprint":"none","blocked":["synthetic"],"skipped_sources":["plugin:other"],"match_snapshot":{"pages":[{"query":"合成查询","total":2}]}}`)
	}
	operation := func(id, after, origin string) string {
		operationID := uuid.New()
		exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,origin,created_at)
 VALUES($1,$2,'curation_match_dismissal','release',$3,gen_random_uuid(),'match-list',1,2,'{}',
 jsonb_build_object('file_digest',curation_release_file_digest($3))||$4::jsonb,'{}','match-list',$5,'2026-02-01Z')`, operationID, actor, id, after, origin)
		return operationID
	}
	const wholeRelease = `{"scope":"release","reason":"整张都不对应","sources":["musicbrainz","plugin:synthetic-list"]}`
	dismissMusicBrainz := func(id, operationID, digest string) {
		exec(`INSERT INTO curation_match_dismissals(release_id,source,file_digest,reason,operation_id,created_at)
 VALUES($1,'musicbrainz',coalesce(nullif($2,''),curation_release_file_digest($1)),'合成理由',$3,'2026-02-01Z')`, id, digest, operationID)
	}

	day := func(n int) any { return time.Date(2026, 1, n, 0, 0, 0, 0, time.UTC) }
	for _, status := range []string{"unmatched", "conflict"} {
		row := func(id, plugin string, checked any, reason string, conflicts ...string) matchListRow {
			if status == "unmatched" {
				conflicts = nil
			}
			return matchListRow{release: id, plugin: plugin, status: status, reason: reason, conflicts: conflicts, checked: checked, state: status, version: matchListRuleVersion}
		}
		// 每种忽略方式都放三张，已忽略的列表也能跨页；检查时间两两相同，另有没查过的。
		for i := range 3 {
			structure, both, text, unknown := release(), release(), release(), release()
			verdict(row(structure, "", day(1+i/2), "", "track_count", "duration_mismatch"))
			verdict(row(both, "", day(1+i/2), "", "disc_spread", "track_count"))
			verdict(row(both, "synthetic-list", day(1+i/2), "", "title_mismatch"))
			verdict(row(text, "synthetic-list", nil, "", "artist_mismatch"))
			verdict(row(unknown, "", nil, "synthetic_unknown"))

			single, whole, undone, changed := release(), release(), release(), release()
			verdict(row(single, "", day(5+i/2), "", "position_conflict"))
			verdict(row(single, "synthetic-list", day(5+i/2), "", "barcode_mismatch"))
			dismissMusicBrainz(single, operation(single, `{}`, `{"source":"manual"}`), "")
			verdict(row(whole, "", day(5+i/2), "", "media_count_mismatch"))
			verdict(row(whole, "synthetic-list", nil, "", "ambiguous"))
			dismissMusicBrainz(whole, operation(whole, wholeRelease, `{"source":"chat"}`), "")
			verdict(row(undone, "synthetic-list", day(9), "", "track_count"))
			reverted := operation(undone, wholeRelease, `{"source":"manual"}`)
			exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,reverts_operation_id)
 VALUES(gen_random_uuid(),$1,'revert','release',$2,gen_random_uuid(),'match-list',2,3,'{}','{}','{}','match-list',$3)`, actor, undone, reverted)
			// 忽略之后文件变了，忽略不再生效。
			verdict(row(changed, "", day(10), "", "flattened_discs"))
			dismissMusicBrainz(changed, operation(changed, `{}`, `{"source":"manual"}`), "旧文件")
		}
		// 以下都不该进列表：另一来源已对上、来源插件已移除、文件不在了。
		matched, removed, missing := release(), release(), release()
		verdict(row(matched, "synthetic-list", day(20), "", "track_count"))
		verdict(matchListRow{release: matched, status: "matched", checked: day(20), state: "matched", version: matchListRuleVersion})
		verdict(row(removed, "removed-list", day(21), "", "track_count"))
		verdict(row(missing, "", day(22), "", "track_count"))
		exec(`UPDATE tracks SET source_status='missing' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, missing)
	}
	// 旧规则的未匹配结论等重查，不进列表；重查后与已采纳对应不一致的冲突，对上了也要列出。
	outdated, disagrees := release(), release()
	verdict(matchListRow{release: outdated, status: "unmatched", checked: day(23), state: "unmatched", version: matchListRuleVersion - 1})
	verdict(matchListRow{release: disagrees, status: "conflict", reason: "requery_disagrees", conflicts: []string{"track_count"}, checked: day(24), state: "matched", version: matchListRuleVersion})
}

// 先取键再取大列只改读法：两个列表在各种状态、类别和页码下的输出与改前逐字节相同。
func TestPostgreSQLMatchListsKeepWideQueryOutput(t *testing.T) {
	db := localScopeIndexDB(t)
	seedMatchList(t, db)
	w := NewWriter(db, t.TempDir(), nil)
	type listPage struct {
		Items      []json.RawMessage `json:"items"`
		Pagination struct {
			Total int `json:"total"`
		} `json:"pagination"`
	}
	const size = 4
	compare := func(t *testing.T, wantTotal int, read func(context.Context, int, int) (json.RawMessage, error), query string, args func(page, size int) []any) {
		t.Helper()
		// 前几页跨页，最后一页超出末页，另加一次全部放进一页。
		for _, at := range []struct{ page, size int }{{1, size}, {2, size}, {3, size}, {50, size}, {1, 100}} {
			got, err := read(t.Context(), at.page, at.size)
			scopeIndexOK(t, err)
			want, err := w.pageWithArtworks(t.Context(), db.QueryRowContext(t.Context(), query, args(at.page, at.size)...))
			scopeIndexOK(t, err)
			if !bytes.Equal(got, want) {
				t.Errorf("第 %d 页、每页 %d 条与改前不同：\n现在 %s\n改前 %s", at.page, at.size, got, want)
			}
			var page listPage
			scopeIndexOK(t, json.Unmarshal(got, &page))
			if wantItems := max(0, min(at.size, wantTotal-(at.page-1)*at.size)); page.Pagination.Total != wantTotal || len(page.Items) != wantItems {
				t.Errorf("第 %d 页、每页 %d 条返回 %d 条、共 %d 条，期望 %d 条、共 %d 条", at.page, at.size, len(page.Items), page.Pagination.Total, wantItems, wantTotal)
			}
		}
	}
	for state, total := range map[string]int{"open": 24, "dismissed": 9} {
		t.Run("未匹配/"+state, func(t *testing.T) {
			compare(t, total, func(ctx context.Context, page, size int) (json.RawMessage, error) {
				return w.UnmatchedReleases(ctx, matchListRuleVersion, page, size, []string{state})
			}, wideUnmatchedSQL, func(page, size int) []any { return []any{matchListRuleVersion, page, size, state} })
		})
	}
	codes, categories := conflictCodeMapping()
	for _, tc := range []struct {
		state, category string
		total           int
	}{
		{"open", "", 25}, {"open", "structure", 13}, {"open", "duration", 3}, {"open", "text", 6}, {"open", "identifier", 3}, {"open", "grouping", 0}, {"open", "other", 4},
		{"dismissed", "", 9}, {"dismissed", "structure", 6}, {"dismissed", "grouping", 3}, {"dismissed", "text", 0},
	} {
		t.Run("冲突/"+tc.state+"/"+tc.category, func(t *testing.T) {
			var filter []string
			if tc.category != "" {
				filter = []string{tc.category}
			}
			compare(t, tc.total, func(ctx context.Context, page, size int) (json.RawMessage, error) {
				return w.MatchConflictsByState(ctx, page, size, filter, []string{tc.state})
			}, wideConflictsSQL, func(page, size int) []any {
				return []any{page, size, tc.category, codes, categories, conflictCategories, tc.state}
			})
		})
	}
}
