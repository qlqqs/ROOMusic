package inbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/maintenance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const rule = program.MatchRuleVersion

var epoch = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// minutes 返回样本基准时间之前 n 分钟。不同种类用同样的时间，次序便要靠键决定。
func minutes(n int) time.Time { return epoch.Add(-time.Duration(n) * time.Minute) }

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// statements 数出一个连接池执行整库语句的次数。
type statements struct {
	mu              sync.Mutex
	builds, current int
}

func (s *statements) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case data.SQL == indexSQL:
		s.builds++
	case strings.Contains(data.SQL, indexCTE):
		s.current++
	}
	return ctx
}

func (*statements) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// require 核对上次以来构建索引与现算一页的次数，并清零。
func (s *statements) require(t *testing.T, step string, builds, current int) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.builds != builds || s.current != current {
		t.Errorf("%s：构建索引 %d 次、现算 %d 次，期望 %d 次、%d 次", step, s.builds, s.current, builds, current)
	}
	s.builds, s.current = 0, 0
}

// fixture 是隔离 schema 里的合成曲库，发行、艺人与人工状态都是直接写入的行，不读任何文件。
type fixture struct {
	t           *testing.T
	db          *sql.DB
	url         string
	root, actor string
	counter     int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	url := postgrestest.NewSchema(t, "inbox_test_")
	db, err := postgres.Open(t.Context(), url)
	must(t, err)
	t.Cleanup(func() { must(t, db.Close()) })
	must(t, maintenance.Initialize(t.Context(), db))
	f := &fixture{t: t, db: db, url: url, root: uuid.New(), actor: uuid.New()}
	f.exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'合成管理员','x','admin')`, f.actor)
	f.exec(`INSERT INTO library_roots(id,path,status,revision) VALUES($1,'/library','active',1)`, f.root)
	f.source(apicontract.MusicBrainz, true)
	return f
}

// reader 返回另开连接池的 Reader，和它执行整库语句的次数。gap 是索引的重建间隔，claimGap 是待认领集合的重建间隔。
func (f *fixture) reader(gap, claimGap time.Duration) (*Reader, *statements) {
	f.t.Helper()
	config, err := pgx.ParseConfig(f.url)
	must(f.t, err)
	counted := &statements{}
	config.Tracer = counted
	config.DefaultQueryExecMode = pgx.QueryExecModeDescribeExec
	config.RuntimeParams["jit"] = "off"
	db := stdlib.OpenDB(*config)
	f.t.Cleanup(func() { must(f.t, db.Close()) })
	store := governance.NewStore(db).WithLifecycle(f.t.Context()).WithClaimRefreshGap(claimGap)
	return NewReader(db, store, rule).WithLifecycle(f.t.Context()).WithRefreshGap(gap), counted
}

// current 返回不经缓存、每次现算的 Reader。
func (f *fixture) current() *Reader {
	f.t.Helper()
	r, _ := f.reader(0, 0)
	r.limit = 0
	return r
}

func (f *fixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(query, args...); err != nil {
		f.t.Fatalf("执行 %q：%v", query, err)
	}
}

func (f *fixture) text(query string, args ...any) string {
	f.t.Helper()
	var value string
	if err := f.db.QueryRow(query, args...).Scan(&value); err != nil {
		f.t.Fatalf("读取 %q：%v", query, err)
	}
	return value
}

func (f *fixture) source(id string, enabled bool) {
	f.t.Helper()
	f.exec(`INSERT INTO curation_source_settings(source,enabled,updated_by) VALUES($1,$2,$3)
 ON CONFLICT(source) DO UPDATE SET enabled=excluded.enabled`, id, enabled, f.actor)
}

// release 放一张有一首曲目的发行，status 是曲目的状态，at 同时是创建时间与曲目最后被看到的时间。
func (f *fixture) release(title, artist, albumArtist, status string, at time.Time) string {
	f.t.Helper()
	f.counter++
	group, id, medium, track := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	directory := fmt.Sprintf("dir-%03d", f.counter)
	f.exec(`INSERT INTO release_groups(id) VALUES($1)`, group)
	f.exec(`INSERT INTO releases(id,group_id,title,artist,album_artist,created_at,source_root_id,relative_directory,candidate_anchor,candidate_kind)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8,'ordinary_directory')`, id, group, title, artist, albumArtist, at, f.root, directory)
	f.exec(`INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, medium, id)
	f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity,duration_seconds)
 VALUES($1,$2,1,'合成曲目',$3,1,$4,$5,$6,$7,'physical',$5,100)`, track, medium, artist, f.root, directory+"/1.flac", status, at)
	return id
}

func (f *fixture) track(release string) string {
	f.t.Helper()
	return f.text(`SELECT t.id::text FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1`, release)
}

func (f *fixture) operation(kind, target, id, origin string, at time.Time) string {
	f.t.Helper()
	op := uuid.New()
	f.exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id,origin,created_at)
 VALUES($1,$2,$3,$4,$5,$1,'f',1,2,'{}','{}','{}','test',nullif($6,'')::jsonb,$7)`, op, f.actor, kind, target, id, origin, at)
	return op
}

func (f *fixture) run(kind, fingerprint string, execute operations.Executor) string {
	f.t.Helper()
	result, err := operations.Run(f.t.Context(), f.db, operations.Spec{ActorID: f.actor, Type: kind, Key: uuid.New(), Fingerprint: fingerprint, RequestID: "test"}, execute)
	must(f.t, err)
	return result.OperationID
}

// unmatched 放一张 MusicBrainz 没认出的发行。
func (f *fixture) unmatched(title string, at time.Time) string {
	f.t.Helper()
	id := f.release(title, "合成乐团", "合成乐团", "present", at)
	must(f.t, curation.SaveWorkState(f.t.Context(), f.db, curation.WorkState{Subject: "release", TargetID: id, RuleVersion: rule, MatchRuleVersion: rule, Status: "unmatched"}))
	must(f.t, curation.SaveReleaseMatchResult(f.t.Context(), f.db, id, curation.ReleaseMatchResult{Source: apicontract.MusicBrainz, Status: "unmatched", CheckedAt: &at}))
	return id
}

// queryError 放一张 MusicBrainz 查询出错的发行。
func (f *fixture) queryError(title string, at time.Time) string {
	f.t.Helper()
	id := f.release(title, "合成乐团", "合成乐团", "present", at)
	result, err := json.Marshal(map[string]any{"retry": map[string]any{"kind": "album", "source": apicontract.MusicBrainz, "reason": "invalid_response", "since": at}})
	must(f.t, err)
	must(f.t, curation.SaveWorkState(f.t.Context(), f.db, curation.WorkState{Subject: "release", TargetID: id, RuleVersion: rule, MatchRuleVersion: rule, Status: "query_error", Result: result}))
	return id
}

// titleIssue 是 uncertain 产生的问题。
const titleIssue = "uncertain:title"

// uncertain 让发行的标题取值拿不准。
func (f *fixture) uncertain(release string) {
	f.t.Helper()
	f.exec(`INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates,reason)
 VALUES($1,'title','"合成标题"','tag','medium','uncertain_apply','majority_v1','["合成标题","另一标题"]','inconsistent_candidates')`, release)
}

// review 按问题现在的依据写入核对。
func (f *fixture) review(release, issue, origin string, at time.Time) {
	f.t.Helper()
	f.exec(`INSERT INTO release_issue_reviews(release_id,issue,basis,operation_id) SELECT release_id,issue,basis,$3 FROM catalog_attention_reviews WHERE release_id=$1 AND issue=$2`,
		release, issue, f.operation(operations.TypeReleaseIssueReview, "release", release, origin, at))
}

// claimable 放一个待认领的旧版本：曲目不在了，留有人工标题。
func (f *fixture) claimable(title string, at time.Time) string {
	f.t.Helper()
	id := f.release(title, "合成乐团", "合成乐团", "missing", at)
	f.exec(`INSERT INTO release_corrections(release_id,field,mode,value,operation_id) VALUES($1,'title','set',to_jsonb($2::text),$3)`,
		id, title+"（人工）", f.operation(operations.TypeReleaseCorrection, "release", id, "", at))
	return id
}

// pair 放一张专辑艺人与曲目艺人不同的发行，投影据此产生一对名字候选。
func (f *fixture) pair(n int, at time.Time) string {
	f.t.Helper()
	return f.release(fmt.Sprintf("名字候选 %02d", n), fmt.Sprintf("乙%02d", n), fmt.Sprintf("甲%02d", n), "present", at)
}

// publishArtists 由现有发行建立并发布艺人投影，同时重算取值与问题。
func (f *fixture) publishArtists() {
	f.t.Helper()
	testsupport.RefreshFieldLayers(f.t, f.db)
	ctx, cancel := context.WithTimeout(f.t.Context(), time.Minute)
	defer cancel()
	must(f.t, maintenance.Run(ctx, f.db, slog.New(slog.NewTextHandler(io.Discard, nil)),
		maintenance.RunOptions{RefreshArtistResolutions: func(context.Context, *sql.Tx, map[string]string) error { return nil }}))
	f.fixTimes()
}

func (f *fixture) key(name string) string {
	f.t.Helper()
	return f.text(`SELECT id::text FROM artist_name_keys WHERE normalized_key=$1`, name)
}

func (f *fixture) artist(name string) string {
	f.t.Helper()
	return f.text(`SELECT initial_artist_id::text FROM artist_name_keys WHERE normalized_key=$1`, name)
}

func (f *fixture) revision(artist string) int64 {
	f.t.Helper()
	var revision int64
	must(f.t, f.db.QueryRow(`SELECT edit_revision FROM artists WHERE id=$1`, artist).Scan(&revision))
	return revision
}

func (f *fixture) link(artist, externalID string, at time.Time) {
	f.t.Helper()
	f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,created_at)
 VALUES(gen_random_uuid(),'musicbrainz','artist',$1,$2,'artist_credit','certain',$3)`, artist, externalID, at)
}

func (f *fixture) report(title string, at time.Time) string {
	f.t.Helper()
	return f.text(`INSERT INTO steward_reports(created_at,origin,signature,app_version,state,verdict,report)
 VALUES($1,'background',$2,'dev','ready','bug',jsonb_build_object('title',$2::text)) RETURNING id::text`, at, title)
}

// artistKey 是一对艺人在收件箱里的键。
func artistKey(a, b string) string {
	return "artist:name:" + min(a, b) + ":" + max(a, b)
}

// seedAll 放入七类来源的样本：发行、报告、认领、名字候选、同一外部艺人、身份建议、已忽略，另有各种已处理的发行。
func (f *fixture) seedAll() {
	f.t.Helper()
	ctx := f.t.Context()
	for n := range 9 {
		id := f.unmatched(fmt.Sprintf("未匹配 %d", n), minutes(n/2))
		if n%3 == 0 {
			f.exec(`UPDATE curation_release_match_results SET status='conflict',candidates='[{},{}]' WHERE release_id=$1`, id)
		}
	}
	for n := range 4 {
		f.queryError(fmt.Sprintf("查询出错 %d", n), minutes(n))
	}
	var issues []string
	for n := range 10 {
		id := f.release(fmt.Sprintf("有问题 %d", n), "合成乐团", "合成乐团", "present", minutes(n))
		issues = append(issues, id)
		f.uncertain(id)
		if n%2 == 0 {
			f.exec(`INSERT INTO release_grouping_evidence(release_id,candidate_kind,rule_id,source_refs,reason) VALUES($1,'same_dir_split','organizer_v2','["a/1.flac"]','same_directory_conflict')`, id)
		}
		if n%3 == 0 {
			f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
 SELECT gen_random_uuid(),id,9,'缺失曲目','合成乐团',1,$2,$3,'missing',$4,'physical' FROM media WHERE release_id=$1`, id, f.root, id+"/9.flac", minutes(n))
		}
		if n%5 == 0 {
			f.exec(`INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,last_error,attempts) VALUES($1::text,ARRAY[$1::uuid],'x','shelved','missing_row',3)`, id)
		}
	}
	testsupport.PendingArtworkFixture(f.t, f.db, issues[:8]...) // 最后两张另有封面问题。
	testsupport.CompleteAttentionFixture(f.t, f.db, issues...)
	for n := range 9 {
		f.claimable(fmt.Sprintf("旧版本 %d", n), minutes(n/2))
	}
	for n := range 3 {
		f.report(fmt.Sprintf("后台报告 %d", n), minutes(n))
	}
	pairs := make([]string, 16)
	for n := range pairs {
		pairs[n] = f.pair(n, minutes(n/2))
	}
	f.release("括号写法", "丙（丁）", "丙（丁）", "present", minutes(3))
	f.release("单独写法", "丁", "丁", "present", minutes(4))
	f.publishArtists()

	// 人工覆盖：发行级、曲目级各排除一对；名字绑定改变一端的归属；重定向的艺人不再单独出现。
	for n, column := range map[int]string{0: "release_id", 1: "track_id"} {
		target := pairs[n]
		if column == "track_id" {
			target = f.track(target)
		}
		artist := f.artist(fmt.Sprintf("甲%02d", n))
		f.exec(`INSERT INTO artist_assignment_overrides(`+column+`,key_id,artist_id,operation_id) VALUES($1,$2,$3,$4)`,
			target, f.key(fmt.Sprintf("甲%02d", n)), artist, f.operation(operations.TypeArtistSplit, "artist", artist, "", minutes(0)))
	}
	bound, target := f.key("乙02"), f.artist("甲03")
	f.exec(`INSERT INTO artist_name_bindings(key_id,artist_id,operation_id) VALUES($1,$2,$3)`, bound, target, f.operation(operations.TypeArtistMerge, "artist", target, "", minutes(0)))
	source, target := f.artist("乙04"), f.artist("甲05")
	op := f.operation(operations.TypeArtistMerge, "artist", target, "", minutes(0))
	f.exec(`INSERT INTO artist_overrides(artist_id,redirect_artist_id,redirect_operation_id) VALUES($1,$2,$3)`, source, target, op)

	for n, name := range []string{"甲06", "甲07", "乙06", "乙07", "乙08", "甲09", "乙04"} {
		f.link(f.artist(name), fmt.Sprintf("00000000-0000-4000-8000-%012d", []int{1, 1, 2, 2, 2, 3, 3}[n]), minutes(n/3))
	}
	for n := range 3 {
		artist, item := f.artist(fmt.Sprintf("甲%02d", n)), uuid.New()
		f.exec(`INSERT INTO curation_pending_items(id,target_type,artist_id,kind,status,resolution,rule_version,input_digest,evidence) VALUES($1,'artist',$2,'artist_identity','resolved','suggestion_recorded',1,'x','{}')`, item, artist)
		f.exec(`INSERT INTO curation_model_exceptions(pending_item_id,tool,input,preview,provider,reason_code,created_at) VALUES($1,'resolve_artist_identity',$2,'{"changes":[]}','sample-model','no_evidence',$3)`,
			item, `{"source":"musicbrainz","external_id":"x","basis":{"note":"合成说明","citations":["https://example.org/a"]}}`, minutes(n))
		evidence, err := json.Marshal(curation.VerificationCandidate{ReleaseID: pairs[n], ArtistA: artist, ArtistB: f.artist(fmt.Sprintf("乙%02d", n)), Before: "甲", After: "乙", Field: "artist_merge", ExternalID: "x"})
		must(f.t, err)
		f.exec(`INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence,updated_at) VALUES('release',$1,'verify_artist_merge','shelved',2,'x',$2,$3)`, pairs[n], evidence, minutes(n))
	}
	// 忽略时间两两相同。
	for n := 12; n < 16; n++ {
		artist := f.artist(fmt.Sprintf("甲%02d", n))
		f.exec(`INSERT INTO artist_candidate_ignores(left_key_id,right_key_id,operation_id) SELECT least($1::uuid,$2::uuid),greatest($1::uuid,$2::uuid),$3`,
			f.key(fmt.Sprintf("甲%02d", n)), f.key(fmt.Sprintf("乙%02d", n)), f.operation(operations.TypeArtistCandidateIgnore, "artist", artist, "", minutes(n/2)))
	}

	// 已处理的发行：核对、忽略、放宽匹配、模型修正，时间与已忽略的候选交错。
	for n := range 8 {
		at := minutes(n)
		id := f.release(fmt.Sprintf("已处理 %d", n), "合成乐团", "合成乐团", "present", at)
		if n < 5 {
			f.uncertain(id)
			testsupport.PendingArtworkFixture(f.t, f.db, id)
			testsupport.CompleteAttentionFixture(f.t, f.db, id)
			f.review(id, titleIssue, []string{"", `{"source":"chat"}`}[n%2], at)
		}
		if n >= 2 && n < 5 {
			must(f.t, curation.SaveReleaseMatchResult(ctx, f.db, id, curation.ReleaseMatchResult{Source: apicontract.MusicBrainz, Status: "unmatched", CheckedAt: &at}))
			f.exec(`INSERT INTO curation_match_dismissals(release_id,source,file_digest,reason,operation_id) VALUES($1,'musicbrainz',curation_release_file_digest($1),'合成理由',$2)`,
				id, f.operation("curation_match_dismissal", "release", id, "", at))
		}
		if n >= 4 && n < 7 {
			op := f.operation("model_correction", "release", id, `{"source":"curation","provider_kind":"model","provider":"mock-model"}`, at)
			f.exec(`INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,operation_id) VALUES($1::text,ARRAY[$1::uuid],'x','done',$2)`, id, op)
			f.exec(`INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,before_value,value,sources,operation_id) VALUES($1::text,'x',$1::uuid,'alias','旧','新','[]',$2)`, id, op)
		}
		if n >= 5 {
			op := f.operation("external_link", "release", id, `{"source":"curation","provider_kind":"source","provider":"musicbrainz"}`, at)
			f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id) VALUES(gen_random_uuid(),'musicbrainz','release',$1,$2,'search','certain',$3)`, id, uuid.New(), op)
			must(f.t, curation.SaveReleaseMatchResult(ctx, f.db, id, curation.ReleaseMatchResult{Source: apicontract.MusicBrainz, Status: "matched", CheckedAt: &at, AcceptedDifferences: []string{"title_mismatch"}}))
		}
	}
	f.fixTimes()
}

// fixTimes 把问题的出现时间定为发行的创建时间，次序才由样本决定。
func (f *fixture) fixTimes() {
	f.t.Helper()
	f.exec(`UPDATE catalog_attention_items a SET detected_at=r.created_at FROM releases r WHERE r.id=a.release_id`)
}
