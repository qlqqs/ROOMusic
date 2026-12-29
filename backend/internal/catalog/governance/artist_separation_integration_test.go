package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// fullScanSeparationSQL 按定义直接核对一对艺人：先给全库曲目署名算出归属，再与双方比较。
// 它随全库增长，只在这里作为正确结论的参照。
const fullScanSeparationSQL = `WITH roots(id) AS (VALUES ($1::uuid),($2::uuid)), members(id,root) AS (
 SELECT id,id FROM roots
 UNION ALL SELECT o.artist_id,o.redirect_artist_id FROM artist_overrides o JOIN roots r ON o.redirect_artist_id=r.id), routed_keys AS (
 SELECT k.id,m.root FROM artist_name_keys k
 LEFT JOIN artist_name_bindings binding ON binding.key_id=k.id
 JOIN members m ON m.id=COALESCE(binding.artist_id,k.initial_artist_id))
 SELECT EXISTS(SELECT 1 FROM members p JOIN curation_suppressions s ON s.target_id=p.id
 JOIN members q ON q.id=(s.value->>'artist_id')::uuid AND q.root<>p.root
 WHERE s.target_type='artist' AND s.subject='artist_merge'),
 EXISTS(SELECT 1 FROM members p JOIN operations_artist_targets tp ON tp.artist_id=p.id
 JOIN operations o ON o.id=tp.operation_id LEFT JOIN operations original ON original.id=o.reverts_operation_id
 WHERE (o.operation_type='artist_split' OR (o.operation_type='revert' AND original.operation_type='artist_merge' AND NOT EXISTS(SELECT FROM curation_verification_decisions d WHERE d.operation_id=original.id)))
 AND EXISTS(SELECT 1 FROM operations_artist_targets tq JOIN members q ON q.id=tq.artist_id
 WHERE tq.operation_id=o.id AND q.root<>p.root))
 OR EXISTS(SELECT 1 FROM artist_candidate_ignores i JOIN routed_keys p ON p.id=i.left_key_id
 JOIN routed_keys q ON q.id=i.right_key_id WHERE p.root<>q.root),
 EXISTS (WITH credits AS (
 SELECT c.track_id,c.layer,c.position,m.root FROM artist_credits c JOIN tracks t ON t.id=c.track_id JOIN media medium ON medium.id=t.medium_id
 JOIN artist_names n ON n.id=c.name_id JOIN artist_name_keys k ON k.id=n.key_id
 LEFT JOIN artist_assignment_overrides ta ON ta.track_id=t.id AND ta.key_id=k.id
 LEFT JOIN artist_assignment_overrides ra ON ra.release_id=medium.release_id AND ra.key_id=k.id
 LEFT JOIN artist_name_bindings binding ON binding.key_id=k.id
 JOIN members m ON m.id=COALESCE(ta.artist_id,ra.artist_id,binding.artist_id,k.initial_artist_id)
 WHERE c.role='track_artist')
 SELECT FROM credits x JOIN credits y USING(track_id,layer) WHERE x.root<>y.root AND x.position<>y.position)`

// statementTracer 记录经过一个连接池的全部语句。
type statementTracer struct {
	mu         sync.Mutex
	statements []pgx.TraceQueryStartData
}

func (s *statementTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statements = append(s.statements, data)
	return ctx
}

func (*statementTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (s *statementTracer) matching(part string) []pgx.TraceQueryStartData {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []pgx.TraceQueryStartData
	for _, statement := range s.statements {
		if strings.Contains(statement.SQL, part) {
			out = append(out, statement)
		}
	}
	return out
}

// traced 用相同的连接配置另开一个连接池，只有经过它的语句会被记录。
func (f *artistFixture) traced() (*sql.DB, *statementTracer) {
	f.t.Helper()
	conn, err := f.database.Conn(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	defer conn.Close()
	var config *pgx.ConnConfig
	if err := conn.Raw(func(driver any) error {
		config = driver.(*stdlib.Conn).Conn().Config().Copy()
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
	tracer := &statementTracer{}
	config.Tracer = tracer
	database := stdlib.OpenDB(*config)
	f.t.Cleanup(func() {
		if err := database.Close(); err != nil {
			f.t.Error(err)
		}
	})
	return database, tracer
}

func (f *artistFixture) artistOperation(kind string, reverts any, targets ...string) string {
	f.t.Helper()
	id := uuid.New()
	f.exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,reverts_operation_id,request_id)
 VALUES($1,$2,$3,'artist',$4,$5,'x',1,2,'{}','{}','{}',$6,'artist-test')`, id, f.actorID, kind, targets[0], uuid.New(), reverts)
	for _, artist := range targets {
		f.exec(`INSERT INTO operations_artist_targets(operation_id,artist_id) VALUES($1,$2)`, id, artist)
	}
	return id
}

func (f *artistFixture) suppressMerge(artist, value string) {
	f.t.Helper()
	f.exec(`INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,created_by)
 VALUES('artist',$1,'artist_merge',$2,jsonb_build_object('artist_id',$3::text),$4)`, artist, uuid.New(), value, f.actorID)
}

// separationSample 直接写署名与路由，每位艺人初始各有一个同名的键和一种写法。
type separationSample struct {
	*artistFixture
	release                placementRelease
	operation              string
	artists, key, spelling map[string]string
	names                  []string
}

func (s *separationSample) add(names ...string) {
	s.t.Helper()
	for _, name := range names {
		s.artists[name], s.key[name], s.spelling[name] = uuid.New(), uuid.New(), uuid.New()
		s.names = append(s.names, name)
		s.exec(`INSERT INTO artists(id,initial_name) VALUES($1,$2)`, s.artists[name], name)
		s.exec(`INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id) VALUES($1,2,$2,sha256(convert_to($2,'UTF8')),$3)`, s.key[name], name, s.artists[name])
		s.exec(`INSERT INTO artist_names(id,key_id,spelling,spelling_hash,origin) VALUES($1,$2,$3,sha256(convert_to($3,'UTF8')),'scan')`, s.spelling[name], s.key[name], name)
	}
}

type separationCredit struct {
	name     string
	position int
	role     string
	layer    string
}

// credit 在一首新曲目上写署名，角色与层缺省为曲目艺人、扫描层。
func (s *separationSample) credit(credits ...separationCredit) string {
	s.t.Helper()
	track := s.track(s.release, "署名样本", "present", 100.0)
	for _, c := range credits {
		if c.role == "" {
			c.role = "track_artist"
		}
		if c.layer == "" {
			c.layer = "scan"
		}
		s.exec(`INSERT INTO artist_credits(id,track_id,role,name_id,position,layer) VALUES($1,$2,$3,$4,$5,$6)`, uuid.New(), track, c.role, s.spelling[c.name], c.position, c.layer)
	}
	return track
}

func (s *separationSample) bind(key, artist string) {
	s.t.Helper()
	s.exec(`INSERT INTO artist_name_bindings(key_id,artist_id,operation_id) VALUES($1,$2,$3)`, s.key[key], s.artists[artist], s.operation)
}

func (s *separationSample) override(release, track any, key, artist string) {
	s.t.Helper()
	s.exec(`INSERT INTO artist_assignment_overrides(release_id,track_id,key_id,artist_id,operation_id) VALUES($1,$2,$3,$4,$5)`, release, track, s.key[key], s.artists[artist], s.operation)
}

func (s *separationSample) redirect(from, to string) {
	s.t.Helper()
	s.exec(`INSERT INTO artist_overrides(artist_id,redirect_artist_id,redirect_operation_id) VALUES($1,$2,$3)`, s.artists[from], s.artists[to], s.operation)
}

func (s *separationSample) ignore(left, right string) {
	s.t.Helper()
	s.exec(`INSERT INTO artist_candidate_ignores(left_key_id,right_key_id,operation_id) VALUES(least($1::uuid,$2::uuid),greatest($1::uuid,$2::uuid),$3)`, s.key[left], s.key[right], s.operation)
}

func TestPostgreSQLArtistSeparationMatchesFullScan(t *testing.T) {
	f := newArtistFixture(t)
	s := &separationSample{artistFixture: f, release: f.first, artists: map[string]string{}, key: map[string]string{}, spelling: map[string]string{}}
	s.add("操作占位")
	s.operation = f.artistOperation(operations.TypeArtistRename, nil, s.artists["操作占位"])
	const none, together, suppressed, manual = "", "together", "suppressed", "manual"
	type pair struct{ a, b, want string }
	var pairs []pair

	s.add("并列甲", "并列乙", "同位甲", "同位乙", "作曲甲", "作曲乙", "分层甲", "分层乙", "独自甲", "独自乙")
	s.credit(separationCredit{name: "并列甲", position: 1}, separationCredit{name: "并列乙", position: 2})
	s.credit(separationCredit{name: "同位甲", position: 1}, separationCredit{name: "同位乙", position: 1})
	s.credit(separationCredit{name: "作曲甲", position: 1}, separationCredit{name: "作曲乙", position: 2, role: "composer"})
	s.credit(separationCredit{name: "分层甲", position: 1}, separationCredit{name: "分层乙", position: 2, layer: "auto"})
	pairs = append(pairs, pair{"并列甲", "并列乙", together}, pair{"同位甲", "同位乙", none}, pair{"作曲甲", "作曲乙", none}, pair{"分层甲", "分层乙", none})

	// 同一位置上双方都在，其中一方另有一个不同位置的写法，仍算并列；单方占两个位置不算。
	s.add("混位甲", "混位乙", "混位甲别名", "独自甲别名")
	s.bind("混位甲别名", "混位甲")
	s.bind("独自甲别名", "独自甲")
	s.credit(separationCredit{name: "混位甲", position: 1}, separationCredit{name: "混位乙", position: 1}, separationCredit{name: "混位甲别名", position: 2})
	s.credit(separationCredit{name: "独自甲", position: 1}, separationCredit{name: "独自甲别名", position: 2})
	pairs = append(pairs, pair{"混位甲", "混位乙", together}, pair{"独自甲", "独自乙", none})

	// 绑定把名字交给另一位艺人，原来的主人不再参与。
	s.add("绑定甲", "绑定乙", "绑定原主")
	s.bind("绑定原主", "绑定乙")
	s.credit(separationCredit{name: "绑定甲", position: 1}, separationCredit{name: "绑定原主", position: 2})
	pairs = append(pairs, pair{"绑定甲", "绑定乙", together}, pair{"绑定甲", "绑定原主", none})

	// 发行级覆盖只管本发行，曲目级覆盖优先于发行级。
	s.add("发行甲", "发行乙", "发行原主", "曲目甲", "曲目乙", "曲目原主", "曲目旁落")
	s.override(f.first.releaseID, nil, "发行原主", "发行乙")
	s.credit(separationCredit{name: "发行甲", position: 1}, separationCredit{name: "发行原主", position: 2})
	s.override(f.first.releaseID, nil, "曲目原主", "曲目旁落")
	track := s.credit(separationCredit{name: "曲目甲", position: 1}, separationCredit{name: "曲目原主", position: 2})
	s.override(nil, track, "曲目原主", "曲目乙")
	pairs = append(pairs, pair{"发行甲", "发行乙", together}, pair{"发行甲", "发行原主", none},
		pair{"曲目甲", "曲目乙", together}, pair{"曲目甲", "曲目旁落", none}, pair{"曲目甲", "曲目原主", none})
	s.add("他处甲", "他处乙", "他处原主")
	s.override(f.second.releaseID, nil, "他处原主", "他处乙")
	s.credit(separationCredit{name: "他处甲", position: 1}, separationCredit{name: "他处原主", position: 2})
	pairs = append(pairs, pair{"他处甲", "他处乙", none}, pair{"他处甲", "他处原主", together})

	s.add("重定向甲", "重定向乙", "重定向旧")
	s.redirect("重定向旧", "重定向乙")
	s.credit(separationCredit{name: "重定向甲", position: 1}, separationCredit{name: "重定向旧", position: 2})
	pairs = append(pairs, pair{"重定向甲", "重定向乙", together})

	// 分开决定：抑制标记、忽略的名字对、拆分、撤销合并。模型核对后撤销的合并不算人工分开。
	s.add("抑制甲", "抑制乙", "抑制旧甲", "抑制旧乙", "抑制丙", "抑制丁")
	f.suppressMerge(s.artists["抑制甲"], s.artists["抑制乙"])
	s.redirect("抑制旧甲", "抑制丙")
	s.redirect("抑制旧乙", "抑制丁")
	f.suppressMerge(s.artists["抑制旧甲"], s.artists["抑制旧乙"])
	pairs = append(pairs, pair{"抑制甲", "抑制乙", suppressed}, pair{"抑制丙", "抑制丁", suppressed}, pair{"抑制甲", "抑制丙", none})
	s.add("忽略甲", "忽略乙", "忽略丙", "忽略丁", "忽略丁旧键")
	s.ignore("忽略甲", "忽略乙")
	s.bind("忽略丁旧键", "忽略丁")
	s.ignore("忽略丙", "忽略丁旧键")
	pairs = append(pairs, pair{"忽略甲", "忽略乙", manual}, pair{"忽略丙", "忽略丁", manual}, pair{"忽略丙", "忽略丁旧键", none})
	s.add("拆分甲", "拆分乙", "撤销甲", "撤销乙", "核对甲", "核对乙", "改名甲", "改名乙")
	f.artistOperation(operations.TypeArtistSplit, nil, s.artists["拆分甲"], s.artists["拆分乙"])
	merge := f.artistOperation(operations.TypeArtistMerge, nil, s.artists["撤销甲"], s.artists["撤销乙"])
	f.artistOperation(operations.TypeRevert, merge, s.artists["撤销甲"], s.artists["撤销乙"])
	judged := f.artistOperation(operations.TypeArtistMerge, nil, s.artists["核对甲"], s.artists["核对乙"])
	f.artistOperation(operations.TypeRevert, judged, s.artists["核对甲"], s.artists["核对乙"])
	f.exec(`INSERT INTO curation_verification_decisions(operation_id,pending_item_id,verdict,reason,prior) VALUES($1,$2,'same','合成','{}')`, judged, uuid.New())
	f.artistOperation(operations.TypeArtistRename, nil, s.artists["改名甲"], s.artists["改名乙"])
	pairs = append(pairs, pair{"拆分甲", "拆分乙", manual}, pair{"撤销甲", "撤销乙", manual}, pair{"核对甲", "核对乙", none}, pair{"改名甲", "改名乙", none})

	// 同时命中多种时，并列署名先于抑制，抑制先于人工分开。
	s.add("多重甲", "多重乙", "双重甲", "双重乙")
	s.credit(separationCredit{name: "多重甲", position: 1}, separationCredit{name: "多重乙", position: 2})
	f.suppressMerge(s.artists["多重乙"], s.artists["多重甲"])
	s.ignore("多重甲", "多重乙")
	f.suppressMerge(s.artists["双重乙"], s.artists["双重甲"])
	s.ignore("双重甲", "双重乙")
	pairs = append(pairs, pair{"多重甲", "多重乙", together}, pair{"双重甲", "双重乙", suppressed})

	ctx := context.Background()
	reference := func(a, b string) (bool, bool, bool) {
		t.Helper()
		var suppressed, manual, together bool
		if err := f.database.QueryRow(fullScanSeparationSQL, a, b).Scan(&suppressed, &manual, &together); err != nil {
			t.Fatal(err)
		}
		return suppressed, manual, together
	}
	text := func(err error) string {
		if err == nil {
			return ""
		}
		_, code, message := operations.Problem(err)
		return code + " " + message.In(i18n.ZhCN)
	}
	expected := map[string]error{none: nil, together: artistSeparationConflict(false, false, true), suppressed: artistSeparationConflict(true, false, false), manual: artistSeparationConflict(false, true, false)}
	for _, p := range pairs {
		for _, ids := range [][2]string{{s.artists[p.a], s.artists[p.b]}, {s.artists[p.b], s.artists[p.a]}} {
			want := text(expected[p.want])
			if got := text(artistSeparationConflict(reference(ids[0], ids[1]))); got != want {
				t.Fatalf("样本 %s 与 %s 的参照结论为 %q，期望 %q", p.a, p.b, got, want)
			}
			if got := text(CheckArtistSeparation(ctx, f.database, ids[0], ids[1])); got != want {
				t.Errorf("%s 与 %s 的结论为 %q，期望 %q", p.a, p.b, got, want)
			}
		}
	}

	// 全部两两组合按收件箱的页大小成批核对，每对与逐对参照相同，互不串扰。
	var all [][2]string
	var labels []string
	for i, a := range s.names {
		for _, b := range s.names[i+1:] {
			all, labels = append(all, [2]string{s.artists[a], s.artists[b]}), append(labels, a+"与"+b)
		}
	}
	for start := 0; start < len(all); start += 50 {
		page := all[start:min(start+50, len(all))]
		conflicts, err := artistSeparationConflicts(ctx, f.database, page)
		if err != nil || len(conflicts) != len(page) {
			t.Fatalf("批量核对返回 %d 项，期望 %d，错误 %v", len(conflicts), len(page), err)
		}
		for i, p := range page {
			if got, want := text(conflicts[i]), text(artistSeparationConflict(reference(p[0], p[1]))); got != want {
				t.Errorf("批量核对 %s 为 %q，参照 %q", labels[start+i], got, want)
			}
		}
	}
	if conflicts, err := artistSeparationConflicts(ctx, f.database, nil); err != nil || len(conflicts) != 0 {
		t.Fatalf("空页返回 %v %v", conflicts, err)
	}
}

// sequentialScans 返回执行计划中顺序扫描的表。
func (f *artistFixture) sequentialScans(query string, args ...any) []string {
	f.t.Helper()
	var raw []byte
	if err := f.database.QueryRow(`EXPLAIN (FORMAT JSON) `+query, args...).Scan(&raw); err != nil {
		f.t.Fatal(err)
	}
	type node struct {
		Type     string `json:"Node Type"`
		Relation string `json:"Relation Name"`
		Plans    []json.RawMessage
	}
	var plans []struct{ Plan json.RawMessage }
	if err := json.Unmarshal(raw, &plans); err != nil {
		f.t.Fatal(err)
	}
	var tables []string
	var walk func(json.RawMessage)
	walk = func(raw json.RawMessage) {
		var n node
		if err := json.Unmarshal(raw, &n); err != nil {
			f.t.Fatal(err)
		}
		if strings.HasSuffix(n.Type, "Seq Scan") {
			tables = append(tables, n.Relation)
		}
		for _, child := range n.Plans {
			walk(child)
		}
	}
	walk(plans[0].Plan)
	return tables
}

func TestPostgreSQLArtistSeparationPlanUsesNameIndexes(t *testing.T) {
	f := newArtistFixture(t)
	const artists, tracks = 4000, 12000
	f.exec(`INSERT INTO artists(id,initial_name) SELECT md5('a'||i)::uuid,'n'||i FROM generate_series(1,$1::int) i`, artists)
	f.exec(`INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
 SELECT md5('k'||i)::uuid,2,'n'||i,sha256(convert_to('n'||i,'UTF8')),md5('a'||i)::uuid FROM generate_series(1,$1::int) i`, artists)
	f.exec(`INSERT INTO artist_names(id,key_id,spelling,spelling_hash,origin)
 SELECT md5('s'||i)::uuid,md5('k'||i)::uuid,'n'||i,sha256(convert_to('n'||i,'UTF8')),'scan' FROM generate_series(1,$1::int) i`, artists)
	f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
 SELECT md5('t'||i)::uuid,$1::uuid,i+100,'计划样本','x',1,$2::uuid,'plan/'||i,'present',NOW(),'physical' FROM generate_series(1,$3::int) i`, f.first.mediumID, f.rootID, tracks)
	f.exec(`INSERT INTO artist_credits(id,track_id,role,name_id,position,layer)
 SELECT gen_random_uuid(),md5('t'||i)::uuid,'track_artist',md5('s'||((i*7+p*1009)%$2::int+1))::uuid,p,'scan' FROM generate_series(1,$1::int) i,generate_series(1,3) p`, tracks, artists)
	postgrestest.AnalyzeSchema(t, context.Background(), f.database)
	ids := f.strings(`SELECT md5('a'||i)::uuid::text FROM generate_series(1000,1001) i ORDER BY i`)
	watched := []string{"artist_credits", "artist_name_keys"}
	// 参照写法在同一份样本上确实整表读取，说明样本大到足以区分两种写法。
	full := f.sequentialScans(fullScanSeparationSQL, ids[0], ids[1])
	for _, table := range watched {
		if !slices.Contains(full, table) {
			t.Fatalf("样本太小，参照写法没有顺序扫描 %s：%v", table, full)
		}
	}
	scanned := f.sequentialScans(artistSeparationSQL, ids[:1], ids[1:])
	for _, table := range watched {
		if slices.Contains(scanned, table) {
			t.Errorf("单对核对顺序扫描了 %s：%v", table, scanned)
		}
	}
}

// strongLink 写入外部对应及建立它的发行匹配操作，满足自动合并对外部证据的要求。
func (f *artistFixture) strongLink(artist, release, externalID string) {
	f.t.Helper()
	op := f.operation(release)
	f.exec(`UPDATE operations SET operation_type='external_link',after_state=jsonb_build_object('source','musicbrainz','links',
 jsonb_build_array(jsonb_build_object('object_type','artist','object_id',$2::text,'external_id',$3::text))) WHERE id=$1`, op, artist, externalID)
	f.exec(`INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence,operation_id) VALUES($1,'musicbrainz','artist',$2,$3,'release_match','certain',$4)`, uuid.New(), artist, externalID, op)
}

func TestPostgreSQLArtistCandidateExternalPageChecksSeparationOnce(t *testing.T) {
	f := newArtistFixture(t)
	type candidate struct {
		label, externalID, code, message string
		a, b                             string
		linked                           bool
	}
	const (
		weak    = "两位艺人没有唯一且一致的 MusicBrainz 对应。"
		special = "89ad4ac3-39f7-470e-963a-56509c546377"
	)
	// 按外部编号排序即页内次序；没有外部对应的艺人对夹在中间，核对其余各对时不能错位。
	candidates := []*candidate{
		{label: "可以合并", linked: true},
		{label: "对应不足", code: "no_strong_evidence", message: weak},
		{label: "并列署名", code: "no_strong_evidence", message: "两位艺人曾在同一首曲目上并列署名。", linked: true},
		{label: "特殊用途", externalID: special, code: "no_strong_evidence", message: "特殊用途艺人不能作为合并依据。"},
		{label: "人工分开", code: "manual_structure", message: "两位艺人已标记为分别保留。", linked: true},
		{label: "范围过大", code: "artist_scope_too_large", linked: true},
		{label: "非法抑制标记", linked: true},
	}
	releases := map[string]string{}
	for i, c := range candidates {
		if c.externalID == "" {
			// 首位数字随次序递增，特殊用途编号以 8 开头，排在第四。
			c.externalID = fmt.Sprintf("%d0000000-0000-4000-8000-%012d", []int{1, 2, 3, 8, 9, 9, 9}[i], i)
		}
		for _, side := range []string{"甲", "乙"} {
			name := c.label + side
			release, _ := f.scopeRelease(name, name, name)
			f.refresh(release.releaseID)
			releases[f.artistNamed(name)] = release.releaseID
		}
		first, second := f.artistNamed(c.label+"甲"), f.artistNamed(c.label+"乙")
		c.a, c.b = min(first, second), max(first, second)
		for _, artist := range []string{c.a, c.b} {
			if c.label == "对应不足" {
				f.linkMusicBrainz(artist, c.externalID)
			} else {
				f.strongLink(artist, releases[artist], c.externalID)
			}
		}
	}
	shared, _ := f.scopeRelease("并列样本", "并列署名甲", "并列署名甲 / 并列署名乙")
	f.refresh(shared.releaseID)
	// “对应不足”同时有人工分开的决定：外部对应先于分开决定，原因不能变成后者。
	for _, c := range candidates {
		if c.label == "人工分开" || c.label == "对应不足" {
			f.artistOperation(operations.TypeArtistSplit, nil, c.a, c.b)
		}
	}
	// 双方名下的名字键都超过上限，无论选谁作保留方都会超出合并范围。
	f.exec(`INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
 SELECT gen_random_uuid(),1,'大量名字-'||x||n,sha256(convert_to('大量名字-'||x||n,'UTF8')),x FROM generate_series(1,$2::int) n,unnest($1::uuid[]) x`,
		[]string{candidates[5].a, candidates[5].b}, maxArtistBindings+1)
	for _, value := range []string{"不是编号", " " + candidates[6].b} {
		f.suppressMerge(candidates[6].a, value)
	}

	ctx := i18n.WithLocale(context.Background(), i18n.ZhCN)
	database, tracer := f.traced()
	page, err := NewStore(database).ReadArtistCandidateQueue(ctx, "same_external", false, 1, 50)
	if err != nil {
		t.Fatalf("整页读取失败：%v", err)
	}
	items := page.Items.([]sameExternalCandidateRow)
	if len(items) != len(candidates) || page.Summary.SameExternal != int64(len(candidates)) {
		t.Fatalf("候选数为 %d，期望 %d", len(items), len(candidates))
	}

	// 逐对核对：外部对应、分开决定、范围预算，取首个冲突。
	tx, err := f.database.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	oneByOne := func(c *candidate) *artistCandidateBlock {
		err := checkCandidateEvidence(ctx, tx, [2]string{c.a, c.b}, c.externalID)
		if err == nil {
			err = CheckArtistSeparation(ctx, tx, c.a, c.b)
		}
		if err == nil {
			err = checkCandidateMergeScope(ctx, tx, [2]string{c.a, c.b})
		}
		if err == nil {
			return nil
		}
		_, code, message := operations.Problem(err)
		return &artistCandidateBlock{Code: code, Message: message.In(i18n.ZhCN)}
	}
	var first, second []string
	for i, c := range candidates {
		row := items[i].SameExternal
		if row.ExternalID != c.externalID || row.Artists[0].ID != c.a || row.Artists[1].ID != c.b {
			t.Fatalf("第 %d 项不是“%s”：%+v", i+1, c.label, row)
		}
		want := oneByOne(c)
		if (row.Blocked == nil) != (want == nil) || (want != nil && *row.Blocked != *want) {
			t.Errorf("“%s”整页核对为 %+v，逐对核对为 %+v", c.label, row.Blocked, want)
		}
		if c.code == "" {
			if row.Blocked != nil {
				t.Errorf("“%s”不应受阻：%+v", c.label, row.Blocked)
			}
		} else if row.Blocked == nil || row.Blocked.Code != c.code || (c.message != "" && row.Blocked.Message != c.message) {
			t.Errorf("“%s”的原因为 %+v，期望 %s %s", c.label, row.Blocked, c.code, c.message)
		}
		if c.linked {
			first, second = append(first, c.a), append(second, c.b)
		}
	}
	checks := tracer.matching(artistSeparationSQL)
	if len(checks) != 1 {
		t.Fatalf("整页核对分开决定执行了 %d 次，期望 1 次", len(checks))
	}
	// 驱动会在参数前面加结果格式选项，只取语句自己的两个数组。
	args := checks[0].Args[len(checks[0].Args)-2:]
	if got, want := fmt.Sprint(args[0], args[1]), fmt.Sprint(first, second); got != want {
		t.Errorf("批量核对的艺人对为 %s，期望只含外部对应成立的 %s", got, want)
	}
}

func TestPostgreSQLArtistSplitPreviewTokenIsStable(t *testing.T) {
	f := newArtistFixture(t)
	const (
		artist = "a5000000-0000-4000-8000-000000000001"
		key    = "b5000000-0000-4000-8000-000000000001"
		group  = "c5000000-0000-4000-8000-000000000001"
	)
	f.exec(`INSERT INTO artists(id,initial_name) VALUES($1,'Zeta')`, artist)
	f.exec(`INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
 SELECT $1,normalization_version,'zeta',sha256(convert_to('zeta','UTF8')),$2 FROM artist_name_keys WHERE id=$3`, key, artist, f.keyAlpha)
	f.exec(`INSERT INTO artist_names(id,key_id,spelling,spelling_hash,origin)
 VALUES('d5000000-0000-4000-8000-000000000001',$1,'Zeta',sha256(convert_to('Zeta','UTF8')),'scan')`, key)
	f.exec(`INSERT INTO release_groups(id) VALUES($1)`, group)
	var releases []string
	for i := 1; i <= 2; i++ {
		release := fmt.Sprintf("e0000000-0000-4000-8000-%012d", i)
		medium := fmt.Sprintf("f0000000-0000-4000-8000-%012d", i)
		releases = append(releases, release)
		f.exec(`INSERT INTO releases(id,group_id,title,artist,album_artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
 VALUES($1,$2,'固定样本','Zeta','Zeta',$3,$1::uuid::text,$1::uuid::text,'ordinary_directory')`, release, group, f.rootID)
		f.exec(`INSERT INTO media(id,release_id,position,title) VALUES($1,$2,1,'')`, medium, release)
		for j := 1; j <= 3; j++ {
			track := fmt.Sprintf("1%d%d00000-0000-4000-8000-000000000001", i, j)
			f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
 VALUES($1,$2,$3,'固定曲目',CASE WHEN $3=3 THEN 'Alpha' ELSE 'Zeta' END,1,$4,$1::uuid::text,CASE WHEN $3=2 THEN 'missing' ELSE 'present' END,NOW(),'physical')`, track, medium, j, f.rootID)
		}
	}
	f.refresh(releases...)
	// 预览令牌会留在打开的页面里跨升级使用；算法或读取次序变了，这两个值就会变。
	for _, tc := range []struct {
		scope ArtistSplitScope
		basis string
	}{
		{ArtistSplitScope{Mode: "aliases", NameKeyIDs: []string{key}}, "8c590f2badaf353ab23d97a81d728eda7b6fab3922f369c4df63fbaefcd9a831"},
		{ArtistSplitScope{Mode: "albums", NameKeyIDs: []string{key}, GroupIDs: []string{group}}, "c171a418418d78319a1a32d3ff0bbbfb6144ce9a3dc1216a342206d6d1bc7942"},
	} {
		preview, err := PreviewArtistSplit(context.Background(), f.database, artist, tc.scope)
		if err != nil {
			t.Fatal(err)
		}
		if preview.Scope.TrackCount != 6 || preview.Scope.ReleaseCount != 2 {
			t.Fatalf("%s 预览范围为 %+v", tc.scope.Mode, preview.Scope)
		}
		if preview.Basis != tc.basis {
			t.Errorf("%s 预览令牌为 %s，期望 %s", tc.scope.Mode, preview.Basis, tc.basis)
		}
	}
}
