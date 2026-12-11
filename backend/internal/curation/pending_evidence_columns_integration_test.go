package curation

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLPendingEvidenceColumns(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "pending_evidence_columns_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	root, actor, artist := uuid.New(), uuid.New(), uuid.New()
	exec("INSERT INTO library_roots(id,path,status) VALUES($1,$2,'active')", root, t.TempDir())
	exec("INSERT INTO users(id,username,password_hash) VALUES($1,'evidence-test','synthetic')", actor)
	exec("INSERT INTO artists(id,initial_name) VALUES($1,'合成艺人')", artist)
	release := func(name, trackStatus string) string {
		id, group, medium := uuid.New(), uuid.New(), uuid.New()
		exec("INSERT INTO release_groups(id) VALUES($1)", group)
		exec(`INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind,curation_confirmed)
			VALUES($1,$2,$3,$3,$4,$3,$3,'ordinary_directory',true)`, id, group, name, root)
		exec("INSERT INTO media(id,release_id,position,title) VALUES($1,$2,1,'合成介质')", medium, id)
		exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
			VALUES($1,$2,1,'合成曲目','合成艺人',1,$3,$4,$5,now(),'physical')`, uuid.New(), medium, root, name+".flac", trackStatus)
		return id
	}
	a, b, c := release("甲", "present"), release("乙", "present"), release("丙", "present")
	hidden := release("缺失", "missing")
	now := time.Now().UTC().Truncate(time.Second)
	insert := func(name, kind, status, target, evidence, candidates string, minute int) string {
		t.Helper()
		id := uuid.New()
		exec(`INSERT INTO curation_pending_items(id,target_type,target_id,artist_id,kind,status,rule_version,input_digest,evidence,candidates,created_at,resolved_at,resolution)
			VALUES($1,CASE WHEN $2='' THEN 'artist' ELSE 'release' END,NULLIF($2,'')::uuid,
			CASE WHEN $2='' THEN $3::uuid END,$4,$5,1,$6,$7::jsonb,$8::jsonb,$9::timestamptz,
			CASE WHEN $5='resolved' THEN $9 END,CASE WHEN $5='resolved' THEN 'undetermined' END)`,
			id, target, artist, kind, status, name, evidence, candidates, now.Add(time.Duration(minute)*time.Minute))
		return id
	}
	add := func(name, kind, status, target, evidence string, minute int) string {
		return insert(name, kind, status, target, evidence, "[]", minute)
	}

	op, reverted, reversal := uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,reverts_operation_id)
		VALUES($1,$4,'artist_merge','artist',$5,gen_random_uuid(),'evidence',1,2,'{}','{}','{}','evidence',NULL),
		($2,$4,'artist_merge','artist',$5,gen_random_uuid(),'evidence',1,2,'{}','{}','{}','evidence',NULL),
		($3,$4,'revert','artist',$5,gen_random_uuid(),'evidence',2,3,'{}','{}','{}','evidence',$2)`, op, reverted, reversal, actor, artist)
	exec("INSERT INTO curation_artist_negative_pairs(name_low,name_high,reason,model) VALUES('negative-a','negative-b','合成','合成')")

	missing := add("缺键", "verify_name", "waiting_model", a, "{}", -9)
	add("旧改名", "verify_name", "resolved", a, `{"track_id":""}`, -20)
	add("非可见目标", "verify_name", "waiting_model", hidden, `{"field":"title"}`, -7)
	redo := add("重做优先", "verify_name", "waiting_model", b, `{"field":"title","redo":{}}`, -2)
	firstPair := add("较早艺人对", "verify_artist_merge", "waiting_model", a,
		fmt.Sprintf(`{"pair_low":"pair-a","pair_high":"pair-b","artist_a":%q,"artist_b":%q}`, artist, uuid.New()), -15)
	add("较晚艺人对", "verify_artist_merge", "waiting_model", b, `{"pair_low":"pair-a","pair_high":"pair-b","rejudge":true}`, -14)
	add("否定艺人对", "verify_artist_credit", "waiting_model", b, `{"pair_low":"negative-a","pair_high":"negative-b"}`, -13)
	credit := add("署名问题", "verify_artist_credit", "shelved", b, fmt.Sprintf(`{"local":{"artist_id":%q,"name":"乙"},"external":{"credit_name":"甲"}}`, artist), -12)
	local := add("目录首项", "local_cleanup", "waiting_model", a,
		fmt.Sprintf(`{"directory_key":"shared","release_ids":[%q,%q]}`, a, b), -13)
	empty := add("空成员", "local_cleanup", "waiting_model", b, `{"directory_key":"shared","release_ids":[]}`, -8)
	add("旧多成员项", "local_cleanup", "resolved", a, fmt.Sprintf(`{"release_ids":[%q,%q]}`, a, c), -20)
	add("非可见成员", "local_cleanup", "waiting_model", c, fmt.Sprintf(`{"release_ids":[%q]}`, hidden), -6)
	merge := insert("并入", "release_merge", "waiting_model", b, `{"queued":true}`, fmt.Sprintf(`[{"release_id":%q}]`, a), -4)
	insert("旧并入", "release_merge", "resolved", c, "{}", fmt.Sprintf(`[{"release_id":%q}]`, a), -20)
	insert("非可见并入目标", "release_merge", "waiting_model", c, "{}", fmt.Sprintf(`[{"release_id":%q}]`, hidden), -3)
	rejudge := add("审查", "rejudge", "waiting_model", a, fmt.Sprintf(`{"operation_id":%q,"of":%q}`, op, firstPair), -5)
	add("已决定审查", "rejudge", "waiting_model", b, fmt.Sprintf(`{"operation_id":%q,"of":%q,"verdict":{}}`, op, merge), -3)
	add("已撤回审查", "rejudge", "waiting_model", c, fmt.Sprintf(`{"operation_id":%q,"of":%q}`, reverted, credit), -1)
	identity := add("身份候选", "artist_identity", "waiting_model", "", fmt.Sprintf(`{"local":{"artist_id":%q}}`, artist), -2)

	t.Run("生成列与原证据表达式", func(t *testing.T) {
		// IS DISTINCT FROM 同时区分缺键产生的 SQL NULL 和空 JSON 数组。
		mismatches, err := modelStrings(db.QueryContext(ctx, `SELECT input_digest FROM curation_pending_items p
			WHERE ROW(p.has_verdict,p.rejudge_operation_id,p.rejudge_requested,p.pair_low,p.pair_high,p.member_release_ids,
				p.local_directory_key,p.has_redo,p.original_item_id,p.identity_artist_a,p.identity_artist_b,p.merge_queued) IS DISTINCT FROM
			ROW(p.evidence ? 'verdict',p.evidence->>'operation_id',p.evidence @> '{"rejudge":true}',
				p.evidence->>'pair_low',p.evidence->>'pair_high',p.evidence->'release_ids',p.evidence->>'directory_key',
				p.evidence ? 'redo',p.evidence->>'of',coalesce(p.evidence->>'artist_a',p.evidence#>>'{local,artist_id}'),
				p.evidence->>'artist_b',p.kind='release_merge' AND p.evidence ? 'queued')
			ORDER BY input_digest`))
		if err != nil || len(mismatches) != 0 {
			t.Fatalf("表达式与生成列不一致的样本 %v，错误 %v", mismatches, err)
		}
		mismatches, err = modelStrings(db.QueryContext(ctx, legacyLatestJudgementsCTE+`
			SELECT p.input_digest FROM questions q JOIN curation_pending_items p ON p.id=q.id
			LEFT JOIN LATERAL jsonb_array_elements_text(CASE WHEN p.kind='local_cleanup' THEN p.member_release_ids END) member(id) ON true
			WHERE q.question IS DISTINCT FROM CASE WHEN p.kind='local_cleanup' THEN p.judgement_question||ARRAY[member.id] ELSE p.judgement_question END
			AND (p.kind<>'local_cleanup' OR q.question[2] IS NOT DISTINCT FROM member.id)
			UNION ALL SELECT input_digest FROM curation_pending_items WHERE id=ANY($1::uuid[]) AND judgement_question IS NOT NULL`, []string{identity, rejudge}))
		if err != nil || len(mismatches) != 0 {
			t.Fatalf("问题键不一致的样本 %v，错误 %v", mismatches, err)
		}
	})

	t.Run("可见性计数", func(t *testing.T) {
		const counts = `SELECT count(*) FILTER (WHERE p.status IN ('waiting_model','waiting_route')),
			count(*) FILTER (WHERE p.status='shelved') FROM curation_pending_items p
			WHERE p.status IN ('waiting_model','waiting_route','shelved') AND p.artist_web_generation IS NULL AND `
		for _, query := range []string{visibleReleasesCTE + " " + counts + legacyPendingTargetVisibleSQL, counts + PendingReviewItemSQL} {
			var waiting, shelved int
			if err := db.QueryRowContext(ctx, query).Scan(&waiting, &shelved); err != nil || waiting != 8 || shelved != 1 {
				t.Errorf("待处理计数 (%d,%d)，期望 (8,1)，错误 %v", waiting, shelved, err)
			}
		}
	})

	writer := NewWriter(db, t.TempDir(), nil)
	t.Run("取项顺序", func(t *testing.T) {
		for _, tc := range []struct {
			kind string
			want []string
		}{
			{"local", []string{local, empty}},
			{"verify", []string{firstPair}},
			{"rejudge", []string{rejudge}},
			{"", []string{firstPair, local, missing, empty, rejudge, merge, redo}},
		} {
			t.Run(tc.kind, func(t *testing.T) {
				targets := []string{"release", "artist"}
				old, err := modelStrings(db.QueryContext(ctx, legacyPendingPickSQL(tc.kind), now, 10, targets, tc.kind, "", []string{}))
				if err != nil {
					t.Fatal(err)
				}
				rows, err := writer.PeekModelKind(ctx, now, 10, tc.kind, []string{})
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, row := range rows {
					got = append(got, row.ID)
				}
				if !slices.Equal(old, tc.want) || !slices.Equal(got, old) {
					t.Errorf("取项顺序，旧=%v，新=%v，期望=%v", old, got, tc.want)
				}
			})
		}
	})

	t.Run("冲突键", func(t *testing.T) {
		ids := []string{rejudge, local, merge}
		keys, err := modelStrings(db.QueryContext(ctx, legacyModelItemsSQL+`id=ANY($1::uuid[]))`+legacyModelTargetKeysSQL+
			`SELECT DISTINCT key FROM target_keys WHERE key IS NOT NULL`, ids))
		if err != nil {
			t.Fatal(err)
		}
		got, err := writer.ModelTargetKeys(ctx, ids)
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(keys)
		slices.Sort(got)
		if !slices.Equal(got, keys) || !slices.Contains(keys, "release/"+b) || !slices.Contains(keys, "artist/"+artist) {
			t.Errorf("冲突键，旧=%v，新=%v", keys, got)
		}
		keys = []string{`pair/["pair-a", "pair-b"]`}
		old, err := modelStrings(db.QueryContext(ctx, legacyModelItemsSQL+`status IN ('waiting_model','waiting_route','in_progress') AND (next_attempt_at IS NULL OR next_attempt_at<=$2))`+legacyModelTargetKeysSQL+
			`SELECT DISTINCT id::text FROM target_keys WHERE key=ANY($1::text[])`, keys, now))
		if err != nil {
			t.Fatal(err)
		}
		current, err := writer.ConflictingModelItems(ctx, keys, now)
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(old)
		slices.Sort(current)
		if !slices.Equal(old, current) || len(old) != 3 || !slices.Contains(old, rejudge) {
			t.Errorf("冲突项，旧=%v，新=%v，期望三个且包含重审项 %s", old, current, rejudge)
		}
	})

	t.Run("判断历史分区", func(t *testing.T) {
		const latest = " SELECT p.input_digest FROM latest JOIN curation_pending_items p USING(id) ORDER BY p.input_digest"
		old, err := modelStrings(db.QueryContext(ctx, legacyLatestJudgementsCTE+latest))
		if err != nil {
			t.Fatal(err)
		}
		got, err := modelStrings(db.QueryContext(ctx, latestJudgementsCTE+latest))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, old) || !slices.Contains(old, "较晚艺人对") || slices.Contains(old, "较早艺人对") ||
			slices.Contains(old, "旧多成员项") || slices.Contains(old, "旧改名") || slices.Contains(old, "旧并入") {
			t.Errorf("最新问题，旧=%v，新=%v", old, got)
		}
	})
}

// 以下 SQL 来自提交 3a938446。取项对照保留只读分支，并投影待处理项编号。

const legacyPendingTargetVisibleSQL = `((p.kind='rejudge' AND NOT p.evidence ? 'verdict'
 AND EXISTS(SELECT FROM operations o WHERE o.id=(p.evidence->>'operation_id')::uuid
 AND NOT EXISTS(SELECT FROM operations r WHERE r.reverts_operation_id=o.id))) OR (p.kind IN ('local_cleanup','release_match','recording_match','verify_name','verify_artist_credit','verify_artist_merge','release_merge')
 AND EXISTS(SELECT FROM visible v JOIN curation_eligible_releases e ON e.id=v.id WHERE v.id=p.target_id)
 AND (p.resolution='different' OR p.evidence @> '{"rejudge":true}' OR NOT EXISTS(SELECT FROM curation_artist_negative_pairs neg WHERE neg.name_low=p.evidence->>'pair_low' AND neg.name_high=p.evidence->>'pair_high'))
 AND (p.kind<>'release_merge' OR EXISTS(SELECT FROM curation_eligible_releases e WHERE e.id=(p.candidates->0->>'release_id')::uuid))
 AND NOT EXISTS(SELECT FROM jsonb_array_elements_text(p.evidence->'release_ids') m(id)
 WHERE p.kind='local_cleanup' AND NOT EXISTS (SELECT FROM curation_eligible_releases e WHERE e.id=m.id::uuid))))`

const legacyModelQueueFromSQL = ` FROM curation_pending_items p
 LEFT JOIN curation_work_states work ON
 (work.subject=CASE p.target_type WHEN 'artist' THEN 'artist_media' ELSE 'release' END AND work.target_id=COALESCE(p.artist_id,p.target_id))
 CROSS JOIN LATERAL (SELECT work.manual_requested_at,work.redo_requested_at, p.attempts) s
 LEFT JOIN curation_work_states r ON r.subject='release' AND r.target_id=COALESCE(p.target_id,work.queue_release_id)
 CROSS JOIN curation_settings settings
 WHERE settings.id=1 AND p.status IN ('waiting_model','waiting_route') AND (p.artist_web_generation IS NOT NULL OR ` + legacyPendingTargetVisibleSQL + `)
 AND p.kind NOT IN ('release_match','recording_match')
 AND (p.kind<>'local_cleanup' OR NOT EXISTS(
 SELECT FROM jsonb_array_elements_text(p.evidence->'release_ids') m(id)
 WHERE NOT EXISTS(SELECT FROM curation_stable_releases s WHERE s.id=m.id::uuid)))
 AND (CASE WHEN p.kind='rejudge' THEN true WHEN p.kind='artist_identity' THEN EXISTS(SELECT FROM curation_artist_web_queue q
 WHERE q.generation=p.artist_web_generation AND q.state='running' AND NOT p.artist_web_suspended) ELSE COALESCE(p.target_id,work.queue_release_id) IS NULL OR EXISTS (SELECT FROM curation_stable_releases stable
 WHERE stable.id=COALESCE(p.target_id,work.queue_release_id)) END)`

// 只有同目录的在途项与延后项全部允许时，才分派整目录。
func legacyLocalDirectoryReadySQL(at, excluded string) string {
	return ` AND (p.kind<>'local_cleanup' OR p.single_request OR NOT EXISTS (
 SELECT FROM curation_pending_items peer
 WHERE peer.kind='local_cleanup' AND peer.evidence->>'directory_key'=p.evidence->>'directory_key'
 AND peer.status IN ('waiting_model','waiting_route','in_progress')
 AND (peer.status='in_progress' OR peer.next_attempt_at>` + at + ` OR peer.id=ANY(` + excluded + `::uuid[]))))`
}

const legacyModelItemsSQL = `WITH selected AS (
 SELECT id,target_id,artist_id,kind,evidence,candidates FROM curation_pending_items WHERE `

var legacyModelTargetKeysSQL = `, origins AS (
 SELECT p.id,p.target_id,p.artist_id,coalesce(o.kind,p.kind) kind,coalesce(o.evidence,p.evidence) evidence,coalesce(o.candidates,p.candidates) candidates
 FROM selected p LEFT JOIN curation_pending_items o ON p.kind='rejudge' AND o.id=(p.evidence->>'of')::uuid
 ), items AS (
 SELECT id,target_id,artist_id,kind,evidence,evidence->'release_ids' AS members,
 CASE WHEN kind='release_merge' THEN candidates->0->>'release_id' END AS merge_release,
 CASE WHEN kind='verify_artist_merge' THEN evidence->>'artist_a' END AS artist_a,
 CASE WHEN kind='verify_artist_merge' THEN evidence->>'artist_b' END AS artist_b
 FROM origins
 ), releases_for_item AS (
 SELECT id,target_id AS release_id FROM items WHERE target_id IS NOT NULL
 UNION SELECT p.id,v::uuid FROM items p CROSS JOIN LATERAL jsonb_array_elements_text(p.members) v WHERE p.kind='local_cleanup'
 UNION SELECT p.id,r.id FROM items p JOIN releases r ON r.id=p.merge_release::uuid
 ),
 target_keys AS (
 SELECT id,'release/'||release_id::text AS key FROM releases_for_item
 UNION ALL SELECT f.id,'artist/'||c.artist_id::text FROM releases_for_item f
 CROSS JOIN LATERAL (WITH ` + catalog.CurationReleaseCreditsCTE("f.release_id") + ` SELECT artist_id FROM credits) c
 UNION ALL SELECT f.id,'name/'||lower(btrim(COALESCE(NULLIF(r.album_artist,''),r.artist)))
 FROM releases_for_item f JOIN releases r ON r.id=f.release_id WHERE COALESCE(NULLIF(r.album_artist,''),r.artist)<>''
 UNION ALL SELECT id,'artist/'||artist_id::text FROM items WHERE artist_id IS NOT NULL
 UNION ALL SELECT id,'artist/'||v.artist FROM items CROSS JOIN LATERAL
 (VALUES(artist_a),(artist_b)) v(artist) WHERE kind='verify_artist_merge'
 UNION ALL SELECT id,'pair/'||jsonb_build_array(evidence->>'pair_low',evidence->>'pair_high')::text FROM items WHERE evidence ? 'pair_low'
 ) `

const legacyLatestJudgementsCTE = visibleReleasesCTE + `, questions AS (
 SELECT p.id,p.created_at,CASE p.kind
 WHEN 'verify_name' THEN ARRAY[p.kind,p.target_id::text,p.evidence->>'field',NULLIF(p.evidence->>'track_id','')]
 WHEN 'release_merge' THEN ARRAY[p.kind,p.candidates->0->>'release_id']
 WHEN 'local_cleanup' THEN ARRAY[p.kind,member.id]
 ELSE ARRAY['artist_pair',
 coalesce(p.evidence->>'pair_low',least(coalesce(p.evidence->>'before',p.evidence#>>'{local,name}'),coalesce(p.evidence->>'after',p.evidence#>>'{external,credit_name}'))),
 coalesce(p.evidence->>'pair_high',greatest(coalesce(p.evidence->>'before',p.evidence#>>'{local,name}'),coalesce(p.evidence->>'after',p.evidence#>>'{external,credit_name}')))] END AS question
 FROM curation_pending_items p
 LEFT JOIN LATERAL jsonb_array_elements_text(CASE WHEN p.kind='local_cleanup' THEN p.evidence->'release_ids' END) member(id) ON true
 WHERE p.kind IN ('verify_name','verify_artist_credit','verify_artist_merge','release_merge','local_cleanup') AND p.artist_web_generation IS NULL
), ranked AS (
 SELECT id,row_number() OVER (PARTITION BY question ORDER BY created_at DESC,id DESC) AS position
 FROM questions
), latest AS (
 SELECT id FROM ranked GROUP BY id HAVING bool_and(position=1)
)`

func legacyPendingPickSQL(kind string) string {
	group := "p.kind"
	if kind == "local" {
		// 同目录的本地辅助共享一次会话。
		group = "CASE WHEN p.kind='local_cleanup' THEN COALESCE(p.evidence->>'directory_key',p.id::text) ELSE p.id::text END"
	}
	group = "CASE WHEN p.single_request THEN p.id::text ELSE " + group + " END"
	query := `WITH visible AS (` + catalog.VisibleReleaseIDsSQL + `), eligible AS (
 SELECT p.id,p.target_id,p.artist_id,p.created_at,p.kind,p.evidence->>'pair_low' pair_low,p.evidence->>'pair_high' pair_high,` + group + ` AS pack,
 CASE WHEN $4='artist_web' THEN p.artist_web_priority WHEN p.evidence ? 'redo' THEN 5 WHEN $4='' THEN 0 ELSE ` + QueueRankSQL + ` END AS priority` + legacyModelQueueFromSQL + `
 AND p.target_type=ANY($3::text[]) AND (p.next_attempt_at IS NULL OR p.next_attempt_at<=$1)
 AND ($4='' OR ` + modelKindSQL + `=$4 OR ($4='unavailable_web' AND p.route='web'))
 AND NOT (p.id=ANY(COALESCE($6::uuid[], '{}')))`
	if kind == "local" {
		query += legacyLocalDirectoryReadySQL("$1", "$6")
	}
	if kind == "" {
		query += " AND p.artist_web_generation IS NULL"
	}
	query += `), seed AS (
 SELECT pack,priority,kind FROM eligible WHERE $5='' OR target_id=NULLIF($5,'')::uuid
 ORDER BY priority,CASE WHEN $4='artist_web' THEN artist_id END,created_at,id LIMIT 1
 ), picked AS (
 SELECT p.id,e.priority FROM eligible e JOIN curation_pending_items p ON p.id=e.id
 WHERE ($4='' OR e.pack=(SELECT pack FROM seed)) AND ($4 NOT IN ('select','verify') OR e.priority=(SELECT priority FROM seed)) AND ($4<>'verify' OR e.kind=(SELECT kind FROM seed)) AND (e.pair_low IS NULL OR NOT EXISTS(SELECT FROM eligible same_pair WHERE same_pair.pair_low=e.pair_low AND same_pair.pair_high=e.pair_high AND (same_pair.created_at,same_pair.id)<(e.created_at,e.id))) AND p.status IN ('waiting_model','waiting_route')`
	query += ` ORDER BY (e.target_id=NULLIF($5,'')::uuid) DESC NULLS LAST,e.priority,CASE WHEN $4='artist_web' THEN e.artist_id END,e.created_at,e.id LIMIT CASE WHEN $4='local' THEN NULL ELSE $2::int END`
	return query + `) SELECT c.id::text FROM curation_pending_items c JOIN picked p ON p.id=c.id ORDER BY p.priority,c.created_at,c.id`
}
