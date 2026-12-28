package governance

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 下面两段是收件箱改为缓存索引之前（提交 09e4dbcf 的父提交）的原文，只用来核对改写没有改变结果，不与现写法共用任何片段。
const (
	legacyCandidateResolvedSQL = `WITH resolved AS (
 SELECT s.id,s.left_key_id,s.right_key_id,s.kind,s.release_id,s.alias_release_id,s.track_id,s.role,s.left_name,s.right_name,s.bracket_key_id,s.alias_part,
 COALESCE(lo.redirect_artist_id,lt.artist_id,lr.artist_id,lb.artist_id,lk.initial_artist_id) AS left_artist_id,
 COALESCE(ro.redirect_artist_id,rt.artist_id,rr.artist_id,rb.artist_id,rk.initial_artist_id) AS right_artist_id
 FROM (
 SELECT id,left_key_id,right_key_id,kind,release_id,NULL::uuid AS alias_release_id,track_id,role,left_name,right_name,
 NULL::uuid AS bracket_key_id,NULL::text AS alias_part FROM artist_candidate_signals
 UNION ALL
 SELECT id,left_key_id,right_key_id,'bracket_alias',release_id,alias_release_id,NULL::uuid,NULL::text,left_name,right_name,
 bracket_key_id,alias_part FROM artist_alias_signals
 ) s
 JOIN artist_name_keys lk ON lk.id=s.left_key_id JOIN artist_name_keys rk ON rk.id=s.right_key_id
 LEFT JOIN artist_name_bindings lb ON lb.key_id=lk.id LEFT JOIN artist_name_bindings rb ON rb.key_id=rk.id
 LEFT JOIN artist_assignment_overrides lt ON lt.track_id=s.track_id AND lt.key_id=lk.id
 LEFT JOIN artist_assignment_overrides rt ON rt.track_id=s.track_id AND rt.key_id=rk.id
 LEFT JOIN artist_assignment_overrides lr ON lr.release_id=ANY(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AND lr.key_id=lk.id
 LEFT JOIN artist_assignment_overrides rr ON rr.release_id=ANY(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AND rr.key_id=rk.id
 LEFT JOIN artist_overrides lo ON lo.artist_id=COALESCE(lt.artist_id,lr.artist_id,lb.artist_id,lk.initial_artist_id)
 LEFT JOIN artist_overrides ro ON ro.artist_id=COALESCE(rt.artist_id,rr.artist_id,rb.artist_id,rk.initial_artist_id)
 WHERE (s.track_id IS NULL OR EXISTS(SELECT 1 FROM tracks t WHERE t.id=s.track_id AND t.source_status='present'))
 AND NOT EXISTS (
 SELECT 1 FROM unnest(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AS required(release_id)
 WHERE NOT EXISTS (SELECT 1 FROM tracks t JOIN media m ON m.id=t.medium_id
 WHERE m.release_id=required.release_id AND t.source_status='present'))
 AND lt.id IS NULL AND rt.id IS NULL AND lr.id IS NULL AND rr.id IS NULL
 AND (s.track_id IS NOT NULL OR NOT EXISTS (
 SELECT 1 FROM artist_assignment_overrides scoped JOIN tracks st ON st.id=scoped.track_id
 JOIN media sm ON sm.id=st.medium_id WHERE sm.release_id=ANY(ARRAY[s.release_id,COALESCE(s.alias_release_id,s.release_id)]) AND st.source_status='present'
 AND scoped.key_id IN (s.left_key_id,s.right_key_id)))
)`
	legacyVisibleArtistsSQL = `WITH visible_artists AS NOT MATERIALIZED (
 SELECT a.id FROM artists a JOIN artist_profiles p ON p.artist_id=a.id
 LEFT JOIN artist_overrides o ON o.artist_id=a.id WHERE o.redirect_artist_id IS NULL
 AND EXISTS (SELECT FROM artist_effective_credits c WHERE c.artist_id=a.id AND (
 EXISTS (SELECT FROM tracks t WHERE t.id=c.track_id AND t.source_status='present') OR
 EXISTS (SELECT FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=c.release_id AND t.source_status='present'))))`
)

// candidateFixture 有三种来源的候选信号：曲目级与发行级的专辑艺人和曲目艺人不同，以及跨两张发行的括号别名。
type candidateFixture struct {
	*artistFixture
	releases []placementRelease
	tracks   []string
}

// newCandidateFixture 在一张括号写法、一张单独写法的发行之外放 pairs 张发行，第 n 张的曲目艺人与专辑艺人是“乙n”与“甲n”。
func newCandidateFixture(t *testing.T, pairs int) *candidateFixture {
	t.Helper()
	f := &candidateFixture{artistFixture: newArtistIgnoredCandidatesFixture(t)}
	var ids []string
	for n := range pairs {
		release := f.release(fmt.Sprintf("候选 %d", n))
		track := f.track(release, "曲目", "present", 100.0)
		f.exec(`UPDATE releases SET artist=$2,album_artist=$3 WHERE id=$1`, release.releaseID, fmt.Sprintf("乙%d", n), fmt.Sprintf("甲%d", n))
		f.exec(`UPDATE tracks SET artist=$2 WHERE id=$1`, track, fmt.Sprintf("乙%d", n))
		f.releases, f.tracks, ids = append(f.releases, release), append(f.tracks, track), append(ids, release.releaseID)
	}
	testsupport.RefreshFieldLayers(t, f.database, ids...)
	f.refresh(ids...)
	return f
}

func (f *candidateFixture) query(query string, args ...any) string {
	f.t.Helper()
	var value string
	if err := f.database.QueryRow(query, args...).Scan(&value); err != nil {
		f.t.Fatalf("读取 %q：%v", query, err)
	}
	return value
}

func (f *candidateFixture) nameKey(name string) string {
	return f.query(`SELECT id::text FROM artist_name_keys WHERE normalized_key=$1`, name)
}

func (f *candidateFixture) nameArtist(name string) string {
	return f.query(`SELECT initial_artist_id::text FROM artist_name_keys WHERE normalized_key=$1`, name)
}

// side 返回第 n 对名字里信号左端（0）或右端（1）的名字，左右由键的次序决定。
func (f *candidateFixture) side(n, end int) string {
	names := []string{fmt.Sprintf("甲%d", n), fmt.Sprintf("乙%d", n)}
	if f.nameKey(names[0]) > f.nameKey(names[1]) {
		slices.Reverse(names)
	}
	return names[end]
}

// governed 写入一条受治理操作的记录，返回编号。
func (f *candidateFixture) governed(kind, artist string) string {
	f.t.Helper()
	id := uuid.New()
	f.exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
 VALUES($1,$2,$3,'artist',$4,$1,'f',1,2,'{}','{}','{}','test')`, id, f.actorID, kind, artist)
	return id
}

func (f *candidateFixture) override(column, target, name string) {
	f.t.Helper()
	artist := f.nameArtist(name)
	f.exec(`INSERT INTO artist_assignment_overrides(`+column+`,key_id,artist_id,operation_id) VALUES($1,$2,$3,$4)`,
		target, f.nameKey(name), artist, f.governed(operations.TypeArtistSplit, artist))
}

// requireSameRows 核对两条查询的结果作为多重集相同，返回行数。
func (f *candidateFixture) requireSameRows(step, legacy, current string) int {
	f.t.Helper()
	var old, now, missing, extra int
	if err := f.database.QueryRow(`WITH old AS MATERIALIZED (`+legacy+`), now AS MATERIALIZED (`+current+`)
 SELECT (SELECT count(*) FROM old),(SELECT count(*) FROM now),
 (SELECT count(*) FROM (SELECT * FROM old EXCEPT ALL SELECT * FROM now) x),(SELECT count(*) FROM (SELECT * FROM now EXCEPT ALL SELECT * FROM old) x)`).Scan(&old, &now, &missing, &extra); err != nil {
		f.t.Fatal(err)
	}
	if missing != 0 || extra != 0 {
		f.t.Errorf("%s：旧写法 %d 行，现写法 %d 行，少 %d 行、多 %d 行", step, old, now, missing, extra)
	}
	return now
}

func TestPostgreSQLArtistCandidateRewritesMatchLegacy(t *testing.T) {
	f := newCandidateFixture(t, 7)
	// 投影现在只产生发行级信号（曲目为空），另把前三张的换成曲目级。
	for n := range 3 {
		f.exec(`DELETE FROM artist_candidate_signals WHERE release_id=$1`, f.releases[n].releaseID)
		f.exec(`INSERT INTO artist_candidate_signals(left_key_id,right_key_id,kind,release_id,track_id,role,left_name,right_name) VALUES($1,$2,'album_track_one_to_one',$3,$4,'track_artist','左','右')`,
			f.nameKey(f.side(n, 0)), f.nameKey(f.side(n, 1)), f.releases[n].releaseID, f.tracks[n])
	}
	if got := f.query(`SELECT count(track_id)||'/'||count(*) FROM artist_candidate_signals`); got != "3/7" {
		t.Fatalf("曲目级信号 %s，期望 3/7", got)
	}
	compare := func(step string) (signals, artists int) {
		t.Helper()
		signals = f.requireSameRows(step+"（候选）", legacyCandidateResolvedSQL+` SELECT * FROM resolved`, artistCandidateResolvedSQL+` SELECT * FROM resolved`)
		artists = f.requireSameRows(step+"（艺人）", legacyVisibleArtistsSQL+` SELECT id FROM visible_artists`, visibleCandidateArtistsSQL+` SELECT id FROM visible_artists`)
		return signals, artists
	}
	listed := func() int {
		t.Helper()
		page, err := ListArtistCandidates(t.Context(), f.database, 1, 100)
		if err != nil {
			t.Fatal(err)
		}
		return int(page.Pagination.Total)
	}

	signals, artists := compare("覆盖表为空")
	if total := listed(); signals == 0 || artists == 0 || total != 8 {
		t.Fatalf("样本有 %d 条信号、%d 位艺人、%d 个候选，期望 8 个候选", signals, artists, total)
	}
	bracket := f.query(`SELECT normalized_key FROM artist_name_keys WHERE id=$1`, f.keyAlpha)
	// 每一步多排除一个候选，前面的覆盖一直留着。
	excluded := 0
	for _, step := range []struct {
		name  string
		apply func()
	}{
		{"曲目级信号，曲目级覆盖左端", func() { f.override("track_id", f.tracks[0], f.side(0, 0)) }},
		{"曲目级信号，曲目级覆盖右端", func() { f.override("track_id", f.tracks[1], f.side(1, 1)) }},
		{"曲目级信号，发行级覆盖", func() { f.override("release_id", f.releases[2].releaseID, f.side(2, 0)) }},
		{"发行级信号，发行级覆盖", func() { f.override("release_id", f.releases[3].releaseID, f.side(3, 1)) }},
		{"发行级信号，曲目级覆盖", func() { f.override("track_id", f.tracks[4], f.side(4, 0)) }},
		{"括号别名，覆盖在单独写法的发行上", func() { f.override("release_id", f.second.releaseID, "羊鹿鹿") }},
	} {
		step.apply()
		excluded++
		now, _ := compare(step.name)
		if now >= signals {
			t.Errorf("%s：仍有 %d 条信号，期望比之前的 %d 条少", step.name, now, signals)
		}
		signals = now
		if total := listed(); total != 8-excluded {
			t.Errorf("%s：列出 %d 个候选，期望 %d 个", step.name, total, 8-excluded)
		}
	}
	// 覆盖换到括号写法的发行、换成曲目级，仍然排除。
	f.exec(`DELETE FROM artist_assignment_overrides WHERE release_id=$1`, f.second.releaseID)
	f.override("release_id", f.first.releaseID, bracket)
	compare("括号别名，覆盖在括号写法的发行上")
	f.exec(`DELETE FROM artist_assignment_overrides WHERE release_id=$1`, f.first.releaseID)
	f.override("track_id", f.trackB, "羊鹿鹿")
	compare("括号别名，曲目级覆盖")
	if total := listed(); total != 2 {
		t.Errorf("括号别名的曲目级覆盖之后列出 %d 个候选，期望 2 个", total)
	}
	// 无关名字的覆盖不排除候选。
	f.override("release_id", f.releases[5].releaseID, "甲6")
	compare("覆盖的是无关名字")
	if total := listed(); total != 2 {
		t.Errorf("无关名字的覆盖之后列出 %d 个候选，期望 2 个", total)
	}

	// 名字绑定与重定向改变两端的归属，不排除信号。
	bound := f.nameArtist("甲0")
	f.exec(`INSERT INTO artist_name_bindings(key_id,artist_id,operation_id) VALUES($1,$2,$3)`, f.nameKey("乙5"), bound, f.governed(operations.TypeArtistMerge, bound))
	compare("名字绑定")
	source, target := f.nameArtist("甲6"), f.nameArtist("甲1")
	f.exec(`INSERT INTO artist_overrides(artist_id,redirect_artist_id,redirect_operation_id) VALUES($1,$2,$3)`, source, target, f.governed(operations.TypeArtistMerge, target))
	renamed := f.nameArtist("乙6")
	f.exec(`INSERT INTO artist_overrides(artist_id,display_name,name_operation_id) VALUES($1,'改过的名字',$2)`, renamed, f.governed(operations.TypeArtistRename, renamed))
	if _, now := compare("重定向与改名"); now != artists-1 {
		t.Errorf("重定向之后可见艺人 %d 位，期望 %d 位", now, artists-1)
	}
	for n := range 2 {
		f.exec(`UPDATE tracks SET source_status='missing' WHERE id=$1`, f.tracks[n])
	}
	if _, now := compare("曲目缺失"); now >= artists-1 {
		t.Errorf("曲目缺失之后可见艺人仍有 %d 位", now)
	}

	// 忽略执行器按同一套解析核对名字对：被覆盖排除的拒绝，绑定之后的归属可以忽略。
	page, err := ListArtistCandidates(t.Context(), f.database, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(page.Items, func(c ArtistCandidate) bool { return c.Left.ID == bound || c.Right.ID == bound })
	if at < 0 {
		t.Fatalf("候选里没有绑定后的艺人：%+v", page.Items)
	}
	f.setCandidateIgnored(page.Items[at], true)
	if total := listed(); total != int(page.Pagination.Total)-1 {
		t.Errorf("忽略之后列出 %d 个候选，期望 %d 个", total, page.Pagination.Total-1)
	}
	for _, name := range []string{"2", "3", "4"} { // 三种覆盖
		left, right := f.nameKey("甲"+name), f.nameKey("乙"+name)
		ignored, a, b := true, f.nameArtist("甲"+name), f.nameArtist("乙"+name)
		request := ArtistCandidateIgnoreRequest{ArtistID: a, ExpectedRevision: f.revision(a), OtherArtistID: b, OtherExpectedRevision: f.revision(b),
			KeyPairs: []ArtistKeyPair{{LeftKeyID: min(left, right), RightKeyID: max(left, right)}}, Ignored: &ignored}
		if err := request.Normalize(); err != nil {
			t.Fatal(err)
		}
		_, err := f.run(operations.TypeArtistCandidateIgnore, uuid.New(), request.Fingerprint(), f.governor.CandidateIgnoreExecutor(request))
		var failure *operations.Failure
		if !errors.As(err, &failure) {
			t.Errorf("忽略被覆盖排除的第 %s 对：%v，期望拒绝", name, err)
		}
	}
}

// 收件箱按键读出的详情与队列按位置读出的相同，时间与索引里的相同。
func TestPostgreSQLInboxArtistsMatchQueues(t *testing.T) {
	f := newCandidateFixture(t, 8)
	seen := time.Date(2026, 6, 1, 0, 0, 0, 123456000, time.UTC)
	for n, release := range f.releases {
		f.exec(`UPDATE releases SET created_at=$2 WHERE id=$1`, release.releaseID, seen.Add(time.Duration(n)*time.Hour))
	}
	// 一对艺人有 101 对名字，分成两块，收件箱只取队列里的第一块。
	for n := range 100 {
		key, id := fmt.Sprintf("甲0 别名 %03d", n), uuid.New()
		hash, other := sha256.Sum256([]byte(key)), f.nameKey("乙0")
		f.exec(`INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id) VALUES($1,1,$2,$3,$4)`, id, key, hash[:], f.nameArtist("甲0"))
		f.exec(`INSERT INTO artist_candidate_signals(left_key_id,right_key_id,kind,release_id,left_name,right_name) VALUES($1,$2,'album_track_one_to_one',$3,$4,$4)`,
			min(id, other), max(id, other), f.releases[0].releaseID, key)
	}
	// 三位艺人对应同一编号，有三对，收件箱取第一对；另一编号的两位里有一位已并入别人。
	source, target := f.nameArtist("甲3"), f.nameArtist("甲4")
	f.exec(`INSERT INTO artist_overrides(artist_id,redirect_artist_id,redirect_operation_id) VALUES($1,$2,$3)`, source, target, f.governed(operations.TypeArtistMerge, target))
	for name, externalID := range map[string]string{"甲1": "x-1", "乙1": "x-1", "甲2": "x-1", "甲3": "x-2", "乙4": "x-2"} {
		f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,created_at) VALUES(gen_random_uuid(),'musicbrainz','artist',$1,$2,'artist_credit','certain',$3)`,
			f.nameArtist(name), externalID, seen)
	}
	for n := range 2 {
		at, artist, item := seen.Add(time.Duration(n)*time.Minute), f.nameArtist(fmt.Sprintf("甲%d", n)), uuid.New()
		f.exec(`INSERT INTO curation_pending_items(id,target_type,artist_id,kind,status,resolution,rule_version,input_digest,evidence) VALUES($1,'artist',$2,'artist_identity','resolved','suggestion_recorded',1,'x','{}')`, item, artist)
		f.exec(`INSERT INTO curation_model_exceptions(pending_item_id,tool,input,preview,provider,reason_code,evidence,created_at)
 VALUES($1,'resolve_artist_identity','{"source":"musicbrainz","external_id":"x","basis":{"note":"说明","citations":["https://example.org/a"]}}','{"changes":[]}','m','no_evidence','{}',$2)`, item, at)
		f.exec(`INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence,shelved_reason,shelved_reason_en,updated_at)
 VALUES('release',$1,'verify_artist_merge','shelved',2,'x',jsonb_build_object('artist_a',$2::text,'artist_b',$3::text,'before','甲','after','乙','field','artist'),'合成理由','synthetic reason',$4)`,
			f.releases[n].releaseID, artist, f.nameArtist(fmt.Sprintf("乙%d", n)), at)
	}
	page, err := ListArtistCandidates(t.Context(), f.database, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"甲5", "甲6"} {
		artist := f.nameArtist(name)
		at := slices.IndexFunc(page.Items, func(c ArtistCandidate) bool { return c.Left.ID == artist || c.Right.ID == artist })
		f.setCandidateIgnored(page.Items[at], true)
	}

	tx, err := f.database.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	encode := func(value any) string {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	// 按位置读出整个队列，每个键留第一项。
	want := map[bool]map[string]string{false: {}, true: {}}
	repeated := 0
	add := func(ignored bool, key string, item any) {
		if _, ok := want[ignored][key]; ok {
			repeated++
			return
		}
		want[ignored][key] = encode(item)
	}
	for _, ignored := range []bool{false, true} {
		list, err := listArtistCandidates(t.Context(), f.database, 1, 100, ignored)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range list.Items {
			add(ignored, "name:"+min(item.Left.ID, item.Right.ID)+":"+max(item.Left.ID, item.Right.ID), item)
		}
	}
	externals, err := readSameExternal(t.Context(), tx, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range externals {
		add(false, "same_external:"+item.SameExternal.ExternalID, item)
	}
	identities, err := readIdentityCandidates(t.Context(), tx, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range identities {
		var id struct {
			Exception string `json:"exception_id"`
			Pending   string `json:"pending_item_id"`
		}
		if err := json.Unmarshal(item.Identity, &id); err != nil {
			t.Fatal(err)
		}
		if id.Exception != "" {
			add(false, "identity:exception:"+id.Exception, item)
		} else {
			add(false, "identity:pending:"+id.Pending, item)
		}
	}
	if repeated != 3 {
		t.Errorf("有 %d 项与前面的键相同，期望 3 项（名字分块 1、同一编号 2）", repeated)
	}

	index := map[bool]map[string]string{false: {}, true: {}}
	rows, err := tx.QueryContext(t.Context(), `SELECT view,key,to_jsonb(at)::text FROM (`+InboxArtistIndexSQL+`) i`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var view, key, at string
		if err := rows.Scan(&view, &key, &at); err != nil {
			t.Fatal(err)
		}
		index[view == "done"][key] = at
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()

	kinds := map[string]int{}
	for ignored, items := range want {
		var keys []string
		for key := range items {
			keys = append(keys, key)
			kinds[fmt.Sprint(ignored)+":"+strings.Split(key, ":")[0]]++
		}
		if len(index[ignored]) != len(items) {
			t.Errorf("已忽略=%t：索引有 %d 个键，队列有 %d 个", ignored, len(index[ignored]), len(items))
		}
		// 另一个列表的键与不存在的键都不返回。
		others := []string{"name:" + uuid.New() + ":" + uuid.New(), "same_external:none", "identity:pending:" + uuid.New()}
		for key := range want[!ignored] {
			if strings.HasPrefix(key, "name:") {
				others = append(others, key)
			}
		}
		check := func(step string, keys, wanted []string) {
			t.Helper()
			found, err := ReadInboxArtists(t.Context(), tx, ignored, keys)
			if err != nil {
				t.Fatal(err)
			}
			if len(found) != len(wanted) {
				t.Errorf("%s：已忽略=%t 读出 %d 项，期望 %d 项", step, ignored, len(found), len(wanted))
			}
			for _, key := range wanted {
				got, ok := found[key]
				if !ok {
					t.Errorf("%s：没有读出 %s", step, key)
					continue
				}
				if item := encode(got.Item); item != items[key] {
					t.Errorf("%s：%s\n按键   %s\n按位置 %s", step, key, item, items[key])
				}
				if string(got.At) != index[ignored][key] {
					t.Errorf("%s：%s 的时间 %s，索引里是 %s", step, key, got.At, index[ignored][key])
				}
				if (len(got.HandledBy) > 0) != ignored {
					t.Errorf("%s：%s 的处理者 %s", step, key, got.HandledBy)
				}
			}
		}
		check("一起读", append(slices.Clone(keys), others...), keys)
		for _, key := range keys {
			check("单独读", []string{key}, []string{key})
		}
	}
	for kind, n := range map[string]int{"false:name": 7, "false:same_external": 2, "false:identity": 4, "true:name": 2} {
		if kinds[kind] != n {
			t.Errorf("样本的种类 %v，期望 %s 有 %d 项", kinds, kind, n)
		}
	}
}
