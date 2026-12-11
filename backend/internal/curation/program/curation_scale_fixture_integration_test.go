package program

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type scaleFixture struct {
	pendingRefreshFixture
	conversation, otherConversation string
}

func seedCurationScale(t *testing.T, db *sql.DB) scaleFixture {
	t.Helper()
	f := scaleFixture{pendingRefreshFixture: pendingRefreshFixture{db: db, adminID: uuid.New(), rootID: uuid.New()}, conversation: uuid.New(), otherConversation: uuid.New()}
	f.exec(t, `CREATE FUNCTION scale_id(text,int) RETURNS uuid IMMUTABLE LANGUAGE sql AS 'SELECT md5($1 || $2)::uuid'`)
	f.exec(t, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'scale','synthetic','admin')`, f.adminID)
	f.exec(t, `UPDATE curation_settings SET enabled=true,enabled_by=$1,enabled_at=now(),model='synthetic',model_concurrency=4 WHERE id=1`, f.adminID)
	f.exec(t, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, f.rootID, t.TempDir())
	f.exec(t, `INSERT INTO steward_conversations(id,user_id,title,model,mode,kind)
		VALUES($1,$3,'合成','synthetic','steward','curation'),($2,$3,'占用夹具','synthetic','steward','curation')`, f.conversation, f.otherConversation, f.adminID)
	f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
		VALUES(scale_id('op',1),$1,'artist_merge','artist',scale_id('a',1),gen_random_uuid(),'scale',1,2,'{}','{}','{}','scale')`, f.adminID)
	f.exec(t, `INSERT INTO artists(id,initial_name) SELECT scale_id('a',n),'合成艺人'||n FROM generate_series(1,23999) n`)
	// 迁移已经带有一位艺人及其名字，补到正好 24,000 位。
	f.exec(t, `INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
		SELECT scale_id('k',n),1,'合成艺人'||n,sha256(convert_to('合成艺人'||n,'UTF8')),scale_id('a',n) FROM generate_series(1,23999) n`)
	f.exec(t, `INSERT INTO artist_names(id,key_id,spelling,spelling_hash,origin)
		SELECT id,id,normalized_key,key_hash,'scan' FROM artist_name_keys WHERE normalized_key LIKE '合成艺人%'`)
	f.exec(t, `INSERT INTO artist_name_bindings(key_id,artist_id,operation_id) SELECT id,initial_artist_id,scale_id('op',1) FROM artist_name_keys`)
	f.exec(t, `INSERT INTO artist_overrides(artist_id,redirect_artist_id,redirect_operation_id)
		SELECT scale_id('a',23000+n),scale_id('a',CASE WHEN n<=12 THEN 23012+n ELSE n END),scale_id('op',1) FROM generate_series(1,480) n`)
	f.exec(t, `INSERT INTO release_groups(id) SELECT scale_id('g',n) FROM generate_series(1,6500) n`)
	f.exec(t, `INSERT INTO releases(id,group_id,title,artist,album_artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
		SELECT scale_id('r',n),scale_id('g',n),'合成专辑'||greatest(2,n),'合成艺人'||greatest(2,n),'合成艺人'||greatest(2,n),$1,'合成目录'||((n-1)/8),'scale-'||n,'ordinary_directory' FROM generate_series(1,6500) n`, f.rootID)
	f.exec(t, `INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
		SELECT id,'album_title','scan','',10,to_jsonb(title),true,true FROM releases`)
	f.exec(t, `INSERT INTO media(id,release_id,position,title) SELECT scale_id('m',n),scale_id('r',n),1,'合成碟' FROM generate_series(1,6500) n`)
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
		SELECT scale_id('t',n),scale_id('m',(n-1)%6500+1),(n-1)/6500+1,'合成曲目'||n,'合成艺人'||((n-1)%23999+1),1,$1,'scale/'||n||'.flac',
		CASE WHEN (n-1+(n-1)/6500)%20=0 THEN 'missing' ELSE 'present' END,now(),'physical' FROM generate_series(1,98500) n`, f.rootID)
	f.exec(t, `INSERT INTO artist_credits(id,release_id,role,name_id,position,layer)
		SELECT scale_id('rc',n),scale_id('r',n),'album_artist',scale_id('k',greatest(2,n)),1,'scan' FROM generate_series(1,6500) n`)
	f.exec(t, `INSERT INTO artist_credits(id,track_id,role,name_id,position,layer)
		SELECT scale_id('tc',n),scale_id('t',n),'track_artist',scale_id('k',(n-1)%23999+1),1,'scan' FROM generate_series(1,98500) n`)
	f.exec(t, `INSERT INTO artist_effective_credits(credit_id,release_id,track_id,role,name_id,artist_id,position)
		SELECT c.id,c.release_id,c.track_id,c.role,c.name_id,coalesce(parent.redirect_artist_id,o.redirect_artist_id,b.artist_id),c.position FROM artist_credits c
		JOIN artist_name_bindings b ON b.key_id=c.name_id LEFT JOIN artist_overrides o ON o.artist_id=b.artist_id LEFT JOIN artist_overrides parent ON parent.artist_id=o.redirect_artist_id`)
	f.exec(t, `INSERT INTO artist_profiles(artist_id,auto_display_name,effective_display_name,sort_key,initial_group,version)
		SELECT a.id,a.initial_name,a.initial_name,a.initial_name,'#',1 FROM artists a
		WHERE NOT EXISTS(SELECT FROM artist_overrides o WHERE o.artist_id=a.id AND o.redirect_artist_id IS NOT NULL)
		ON CONFLICT (artist_id) DO NOTHING`)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(t.Context(), db))
	f.exec(t, `UPDATE catalog_projection_state SET status='ready',manifest_sealed=true,published_generation=target_generation WHERE capability='artists'`)
	f.exec(t, `INSERT INTO curation_work_states(subject,target_id,queue_release_id,rule_version,input_digest,status,needs_work,queue_class,queue_added_at)
		SELECT 'release',scale_id('r',n),scale_id('r',n),$1,'scale-'||n,(ARRAY['matched','matched','unmatched','pending'])[1+n%4],n%4=3,'local_complete',now() FROM generate_series(1,6500) n`, StoredRuleVersion)
	f.exec(t, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
		SELECT 'artist_media',id,$1,'scale',CASE WHEN edit_revision=1 AND initial_name LIKE '%3' THEN 'pending' ELSE 'done' END,initial_name LIKE '%3' FROM artists`, StoredRuleVersion)
	f.exec(t, `UPDATE curation_artist_web_queue SET generation=1,state='running',actor_id=$1,started_at=now()`, f.adminID)
	f.exec(t, `WITH fixture AS (
		SELECT n, CASE WHEN n<=720 THEN 'local_cleanup' WHEN n<=760 THEN 'verify_name' WHEN n<=800 THEN 'verify_artist_credit'
			WHEN n<=840 THEN 'verify_artist_merge' WHEN n<=860 THEN 'release_merge' WHEN n<=880 THEN 'rejudge'
			WHEN n<=888 THEN 'release_match' WHEN n<=896 THEN 'recording_match' ELSE 'artist_identity' END kind,
			n<=720 AND n%32=0 busy,n<=720 AND n%32=17 delayed,
			n BETWEEN 761 AND 768 OR n BETWEEN 801 AND 816 shelved,n BETWEEN 897 AND 904 identity_exception FROM generate_series(1,976) n)
		INSERT INTO curation_pending_items(id,kind,target_type,target_id,artist_id,status,route,rule_version,input_digest,evidence,candidates,
			claimed_at,conversation_id,next_attempt_at,artist_web_generation,artist_web_actor,artist_web_priority,created_at,resolution,resolved_at,shelved_reason)
		SELECT scale_id('p',n),kind,CASE WHEN kind='artist_identity' THEN 'artist' ELSE 'release' END,
			CASE WHEN kind<>'artist_identity' THEN scale_id('r',n) END,CASE WHEN kind='artist_identity' THEN scale_id('a',n) END,
			CASE WHEN busy THEN 'in_progress' WHEN shelved THEN 'shelved' WHEN identity_exception THEN 'resolved'
				WHEN n%3=0 THEN 'waiting_route' ELSE 'waiting_model' END,CASE WHEN n%3=0 THEN 'web' END,$1,'scale-'||n,
			CASE kind WHEN 'local_cleanup' THEN jsonb_build_object('directory_key','合成目录'||((n-1)/8),'release_ids',jsonb_build_array(scale_id('r',n)))
				WHEN 'verify_artist_credit' THEN jsonb_build_object('local',jsonb_build_object('artist_id',scale_id('a',n)))
				WHEN 'verify_artist_merge' THEN jsonb_build_object('pair_low','低'||n,'pair_high','高'||n,'artist_a',scale_id('a',n),'artist_b',scale_id('a',n+1))
				WHEN 'rejudge' THEN jsonb_build_object('operation_id',scale_id('op',1),'of',scale_id('p',n-100)) ELSE '{}'::jsonb END,
			CASE WHEN kind='release_merge' THEN jsonb_build_array(jsonb_build_object('release_id',scale_id('r',n+1))) ELSE '[]'::jsonb END,
			CASE WHEN busy THEN now() END,CASE WHEN busy THEN $2::uuid END,CASE WHEN delayed THEN now()+interval '1 day' END,
			CASE WHEN n>960 THEN 1 END,CASE WHEN n>960 THEN $3::uuid END,CASE WHEN n>960 THEN n END,
			now()-interval '1 day'+n*interval '1 second',CASE WHEN identity_exception THEN 'suggestion_recorded' END,
			CASE WHEN identity_exception THEN now() END,CASE WHEN shelved THEN 'unhandled' END
		FROM fixture`, StoredRuleVersion, f.otherConversation, f.adminID)
	f.exec(t, `INSERT INTO curation_model_exceptions(pending_item_id,tool,input,preview,provider,reason_code)
		SELECT scale_id('p',n),'resolve_artist_identity','{"source":"synthetic"}','{}','synthetic','unverified_fact'
		FROM generate_series(897,904) n`)
	// 两个测量目标各有一轨缺曲序，使程序投影产生可提交的本地项。
	f.exec(t, `UPDATE tracks SET position=0 WHERE medium_id IN (scale_id('m',1001),scale_id('m',3001)) AND position=2`)
	f.setTrackDirectories(t)
	return f
}

func (f scaleFixture) setTrackDirectories(t *testing.T) {
	t.Helper()
	f.exec(t, `UPDATE tracks t SET relative_path=r.relative_directory||'/'||t.id||'.flac'
		FROM media m JOIN releases r ON r.id=m.release_id WHERE t.medium_id=m.id
		AND t.relative_path IS DISTINCT FROM r.relative_directory||'/'||t.id||'.flac'`)
}

func (f scaleFixture) seedFlatDirectories(t *testing.T) {
	t.Helper()
	f.exec(t, `UPDATE tracks SET scan_tags=NULL WHERE scan_tags @> '{"podcast":true}' OR scan_tags @> '{"audiobook":true}'`)
	f.exec(t, `UPDATE releases r SET relative_directory=
		CASE WHEN n<=3000 THEN '下载' ELSE '艺人'||((n-3001)/5+1) END||'/专辑'||n
		FROM generate_series(1,6500) n WHERE r.id=scale_id('r',n)`)
	f.setTrackDirectories(t)
	postgrestest.AnalyzeSchema(t, t.Context(), f.db)
}

func (f scaleFixture) expandFlatDirectories(t *testing.T) {
	t.Helper()
	f.exec(t, `INSERT INTO release_groups(id) SELECT scale_id('g',n) FROM generate_series(6501,13500) n`)
	f.exec(t, `INSERT INTO releases(id,group_id,title,artist,album_artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
		SELECT scale_id('r',n),scale_id('g',n),'合成专辑'||n,'合成艺人'||n,'合成艺人'||n,
			$1,'下载/专辑'||n,'scale-'||n,'ordinary_directory' FROM generate_series(6501,13500) n`, f.rootID)
	f.exec(t, `INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
		SELECT id,'album_title','scan','',10,to_jsonb(title),true,true FROM releases WHERE NOT EXISTS (
			SELECT FROM catalog_field_layers f WHERE f.release_id=releases.id AND f.field='album_title')`)
	f.exec(t, `INSERT INTO media(id,release_id,position,title)
		SELECT scale_id('m',n),scale_id('r',n),1,'合成碟' FROM generate_series(6501,13500) n`)
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
		SELECT scale_id('flat-track-'||n||'/',p),scale_id('m',n),p,'合成曲目'||p,'合成艺人'||n,1,$1,
			'下载/专辑'||n||'/'||p||'.flac',CASE WHEN (n+p)%20=0 THEN 'missing' ELSE 'present' END,now(),'physical'
		FROM generate_series(6501,13500) n CROSS JOIN generate_series(1,15) p`, f.rootID)
	postgrestest.AnalyzeSchema(t, t.Context(), f.db)
}

// 夹具中每张发行只在 relative_directory 下有曲目。按布局统计读取边界的发行数，独立于待测的候选查询。
func (f scaleFixture) directoryCandidates(t *testing.T, seeds []string) int {
	t.Helper()
	var count int
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `WITH wanted AS (
		SELECT relative_directory AS dir, NULLIF(regexp_replace(relative_directory,'(^|/)[^/]*$',''),'') AS parent
		FROM releases WHERE id=ANY($1::uuid[])
	) SELECT count(*) FROM releases r JOIN curation_eligible_releases e USING(id)
	WHERE r.source_root_id=$2::uuid AND EXISTS (
		SELECT FROM wanted w WHERE r.relative_directory=w.dir OR
			NULLIF(regexp_replace(r.relative_directory,'(^|/)[^/]*$',''),'')=w.parent)`, seeds, f.rootID).Scan(&count))
	return count
}

func (f scaleFixture) localBatch(t *testing.T, first int) []string {
	t.Helper()
	rows, err := f.db.QueryContext(t.Context(), `SELECT scale_id('r',n)::text FROM generate_series($1::int,$1+49) n ORDER BY n`, first)
	requirePendingRefreshOK(t, err)
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		requirePendingRefreshOK(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	requirePendingRefreshOK(t, rows.Err())
	return ids
}

func (f scaleFixture) prepareLocalSubmission(t *testing.T, id string) (curation.LocalInput, curation.ModelRun) {
	t.Helper()
	ctx := t.Context()
	tx, err := f.db.BeginTx(ctx, nil)
	requirePendingRefreshOK(t, err)
	defer tx.Rollback()
	requirePendingRefreshOK(t, curation.ProjectLocalItems(ctx, tx, []string{id}, nil))
	// 保留投影算出的摘要，提交时额外读取同轮尺寸的合成快照。
	var item curation.PendingItem
	err = tx.QueryRowContext(ctx, `UPDATE curation_pending_items p
		SET status='in_progress',conversation_id=$2,claimed_at=now(),
		evidence=p.evidence||jsonb_build_object('decision_snapshot',(SELECT evidence->'decision_snapshot' FROM curation_pending_items WHERE id=scale_id('p',1)))
		WHERE p.kind='local_cleanup' AND p.status='waiting_model' AND p.identity_digest IS NOT NULL
		AND (p.evidence->'release_ids') ? $1
		RETURNING p.id::text,p.input_digest,p.identity_digest`, id, f.conversation).Scan(&item.ID, &item.InputDigest, &item.IdentityDigest)
	requirePendingRefreshOK(t, err)
	requirePendingRefreshOK(t, tx.Commit())
	return curation.LocalInput{ItemID: item.ID}, curation.ModelRun{
		ConversationID: f.conversation, TaskKind: "local", ClaimDigests: map[string]string{item.ID: item.ModelClaimDigest()},
	}
}

func (f scaleFixture) evidenceRound(t *testing.T, kib int) (physical, logical, relation int64) {
	t.Helper()
	// 每个快照用独立随机字节生成，避免重复串在 TOAST 中压缩成几 KB。
	buf := make([]byte, kib*1024*3/4)
	for start := 1; start <= 976; start += 16 {
		var values []string
		for i := start; i < start+16; i++ {
			rand.Read(buf)
			values = append(values, base64.StdEncoding.EncodeToString(buf))
		}
		f.exec(t, `UPDATE curation_pending_items p SET evidence=jsonb_set(p.evidence,'{decision_snapshot}',to_jsonb(v.payload))
			FROM unnest($1::text[]) WITH ORDINALITY v(payload,i) WHERE p.id=scale_id('p',$2::int+v.i::int-1)`, values, start)
	}
	// 移除上一轮的旧快照，使两次总关系大小可比。
	f.exec(t, "VACUUM FULL curation_pending_items")
	postgrestest.AnalyzeSchema(t, t.Context(), f.db)
	err := f.db.QueryRowContext(t.Context(), `SELECT avg(pg_column_size(evidence))::bigint,avg(octet_length(evidence::text))::bigint,pg_total_relation_size('curation_pending_items') FROM curation_pending_items`).Scan(&physical, &logical, &relation)
	requirePendingRefreshOK(t, err)
	if logical < int64(kib*1024) || logical > int64(kib*1024+512) || (kib == 370 && relation < 300*1024*1024) {
		t.Fatalf("夹具 evidence 尺寸不符：%d KiB，物理 %d，逻辑 %d，关系 %d", kib, physical, logical, relation)
	}
	return
}

func (f scaleFixture) checkShape(t *testing.T) string {
	t.Helper()
	for _, s := range []struct {
		table string
		want  int
	}{
		{"artists", 24000}, {"artist_name_bindings", 24001}, {"artist_overrides", 480}, {"releases", 6500}, {"media", 6500}, {"tracks", 98500},
		{"tracks WHERE source_status='missing'", 4925}, {"artist_effective_credits", 105000}, {"curation_work_states WHERE subject='release'", 6500},
		{"curation_work_states WHERE subject='artist_media'", 24000}, {"curation_pending_items", 976},
		{"curation_pending_items WHERE status='in_progress'", 22},
	} {
		var got int
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), "SELECT count(*) FROM "+s.table).Scan(&got))
		if got != s.want {
			t.Fatalf("%s 行数 %d，预期 %d", s.table, got, s.want)
		}
	}
	want := map[string]int{"local_cleanup": 720, "verify_name": 40, "verify_artist_credit": 40, "verify_artist_merge": 40, "release_merge": 20, "rejudge": 20, "release_match": 8, "recording_match": 8, "artist_identity": 80}
	rows, err := f.db.QueryContext(t.Context(), "SELECT kind,count(*) FROM curation_pending_items GROUP BY kind ORDER BY kind")
	requirePendingRefreshOK(t, err)
	defer rows.Close()
	var kinds []string
	for rows.Next() {
		var kind string
		var n int
		requirePendingRefreshOK(t, rows.Scan(&kind, &n))
		if want[kind] != n {
			t.Fatalf("%s=%d，预期 %d", kind, n, want[kind])
		}
		delete(want, kind)
		kinds = append(kinds, fmt.Sprintf("%s=%d", kind, n))
	}
	requirePendingRefreshOK(t, rows.Err())
	if len(want) > 0 {
		t.Fatalf("缺少类型 %v", want)
	}
	return strings.Join(kinds, "、")
}

// 按发行抽取在库曲目，使两种排除标签都有实际命中。每个本地目录再分配 4 张真实发行，
// 连同原来的 8 张，为同目录各项提供有重叠、包含目标本身的 3–12 张发行。
func (f scaleFixture) seedDistribution(t *testing.T) string {
	t.Helper()
	f.exec(t, `WITH candidates AS (
		SELECT t.id,n,row_number() OVER (PARTITION BY m.release_id ORDER BY t.position,t.id) pos
		FROM generate_series(1,150) n JOIN media m ON m.release_id=scale_id('r',43*n)
		JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
	)
	UPDATE tracks t SET scan_tags=CASE WHEN n%2=0 THEN '{"podcast":true}'::jsonb ELSE '{"audiobook":true}'::jsonb END
	FROM candidates c WHERE t.id=c.id AND c.pos<=12+(n<=72)::int`)
	f.exec(t, `UPDATE releases r SET relative_directory='合成目录'||(n/4) FROM generate_series(0,359) n WHERE r.id=scale_id('r',2001+n)`)
	f.setTrackDirectories(t)
	f.exec(t, `WITH members AS (
		SELECT n,(n-1)/8 directory,((n-1)%8+i)%12 slot,i
		FROM generate_series(1,720) n CROSS JOIN LATERAL generate_series(0,2+(n-1)%10) i
	), lists AS (
		SELECT n,jsonb_agg(scale_id('r',CASE WHEN slot<8 THEN directory*8+1+slot ELSE 2001+directory*4+slot-8 END) ORDER BY i) ids
		FROM members GROUP BY n
	)
	UPDATE curation_pending_items p SET evidence=jsonb_set(p.evidence,'{release_ids}',lists.ids) FROM lists WHERE p.id=scale_id('p',lists.n)`)
	var podcast, audiobook, releases, minIDs, maxIDs, invalid, candidates int
	err := f.db.QueryRowContext(t.Context(), `WITH tagged AS (
		SELECT m.release_id,t.scan_tags FROM tracks t JOIN media m ON m.id=t.medium_id
		WHERE t.source_status='present' AND (t.scan_tags @> '{"podcast":true}' OR t.scan_tags @> '{"audiobook":true}')
	), locals AS (SELECT evidence FROM curation_pending_items WHERE kind='local_cleanup')
	SELECT count(*) FILTER(WHERE scan_tags @> '{"podcast":true}'),count(*) FILTER(WHERE scan_tags @> '{"audiobook":true}'),count(DISTINCT release_id),
		(SELECT min(jsonb_array_length(evidence->'release_ids')) FROM locals),(SELECT max(jsonb_array_length(evidence->'release_ids')) FROM locals),
		(SELECT count(*) FROM locals l CROSS JOIN LATERAL jsonb_array_elements_text(l.evidence->'release_ids') x(id)
			LEFT JOIN releases r ON r.id=x.id::uuid WHERE r.relative_directory IS DISTINCT FROM l.evidence->>'directory_key'),
		(SELECT count(*) FROM curation_pending_items p JOIN releases r ON r.id=(p.candidates->0->>'release_id')::uuid WHERE p.kind='release_merge') FROM tagged`).Scan(&podcast, &audiobook, &releases, &minIDs, &maxIDs, &invalid, &candidates)
	requirePendingRefreshOK(t, err)
	if podcast != 936 || audiobook != 936 || releases != 150 || minIDs != 3 || maxIDs != 12 || invalid != 0 || candidates != 20 {
		t.Fatalf("变体夹具不符：podcast=%d audiobook=%d 发行=%d 本地成员=%d–%d 错误成员=%d 有效并入候选=%d", podcast, audiobook, releases, minIDs, maxIDs, invalid, candidates)
	}
	return fmt.Sprintf("93,575 条在库曲目中，%d 条 podcast、%d 条 audiobook，分布于 %d 张发行。720 个本地项各关联同目录 %d–%d 张发行，每目录 8 项。%d 个发行并入候选指向实际发行。", podcast, audiobook, releases, minIDs, maxIDs, candidates)
}
