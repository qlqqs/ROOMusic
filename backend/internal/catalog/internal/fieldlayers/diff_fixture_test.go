package fieldlayers

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// statementTrace 记录连接池执行的语句与参数，供核对走到的分支和执行计划。
type statementTrace struct {
	mu         sync.Mutex
	statements []pgx.TraceQueryStartData
}

func (s *statementTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statements = append(s.statements, q)
	return ctx
}

func (*statementTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (s *statementTrace) take() []pgx.TraceQueryStartData {
	s.mu.Lock()
	defer s.mu.Unlock()
	taken := s.statements
	s.statements = nil
	return taken
}

type diffFixture struct {
	*testing.T
	db                    *sql.DB
	trace                 *statementTrace
	root, scan, operation string
}

type diffAlbum struct {
	release, medium string
	tracks          []string
}

type diffExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func newDiffFixture(t *testing.T) *diffFixture {
	t.Helper()
	scoped := postgrestest.NewSchema(t, "field_diff_")
	db, err := postgres.Open(t.Context(), scoped)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	cfg, err := pgx.ParseConfig(scoped)
	if err != nil {
		t.Fatal(err)
	}
	// 与应用的连接设置相同，执行计划才有代表性。
	cfg.RuntimeParams["jit"] = "off"
	cfg.DefaultQueryExecMode = pgx.QueryExecModeDescribeExec
	f := &diffFixture{T: t, trace: &statementTrace{}, root: uuid.New(), scan: uuid.New(), operation: uuid.New()}
	cfg.Tracer = f.trace
	f.db = stdlib.OpenDB(*cfg)
	t.Cleanup(func() { f.db.Close() })
	actor := uuid.New()
	f.exec(f.db, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'disabled',1)`, f.root, t.TempDir())
	f.exec(f.db, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, f.scan)
	f.exec(f.db, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'fixture-admin','synthetic','admin')`, actor)
	f.exec(f.db, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id)
		VALUES($1,$2,'release_auto_correction','release',$3,$4,'fixture',1,2,'{}','{}','{}','fixture')`, f.operation, actor, uuid.New(), uuid.New())
	// 语句级触发器按转换表登记实际写入的行，随所在事务或保存点一起回滚。
	f.exec(f.db, `CREATE TABLE test_layer_writes(op text NOT NULL, key text NOT NULL);
		CREATE FUNCTION test_log_layer_writes() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO test_layer_writes SELECT TG_OP,jsonb_build_array(release_id,track_id,field,layer,source)::text FROM written;
			RETURN NULL;
		END $$;
		CREATE TRIGGER test_log_insert AFTER INSERT ON catalog_field_layers REFERENCING NEW TABLE AS written
			FOR EACH STATEMENT EXECUTE FUNCTION test_log_layer_writes();
		CREATE TRIGGER test_log_update AFTER UPDATE ON catalog_field_layers REFERENCING NEW TABLE AS written
			FOR EACH STATEMENT EXECUTE FUNCTION test_log_layer_writes();
		CREATE TRIGGER test_log_delete AFTER DELETE ON catalog_field_layers REFERENCING OLD TABLE AS written
			FOR EACH STATEMENT EXECUTE FUNCTION test_log_layer_writes();`)
	return f
}

func (f *diffFixture) exec(q diffExecer, query string, args ...any) {
	f.Helper()
	if _, err := q.ExecContext(f.Context(), query, args...); err != nil {
		f.Fatalf("%v\n%s", err, query)
	}
}

func (f *diffFixture) strings(q diffExecer, query string, args ...any) []string {
	f.Helper()
	rows, err := q.QueryContext(f.Context(), query, args...)
	if err != nil {
		f.Fatal(err)
	}
	values, err := readIDs(rows)
	if err != nil {
		f.Fatal(err)
	}
	return values
}

func (f *diffFixture) begin(options *sql.TxOptions) *sql.Tx {
	f.Helper()
	tx, err := f.db.BeginTx(f.Context(), options)
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { tx.Rollback() })
	return tx
}

func (f *diffFixture) commit(change func(tx *sql.Tx) error) {
	f.Helper()
	tx := f.begin(nil)
	if err := change(tx); err != nil {
		f.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		f.Fatal(err)
	}
}

// album 建一张有扫描厂牌、年份和 n 首曲目的发行。整理结论已得出，因此会登记关注项；首曲标题标为推断值。
func (f *diffFixture) album(name string, n int) diffAlbum {
	f.Helper()
	a := diffAlbum{release: uuid.New(), medium: uuid.New()}
	group := uuid.New()
	f.exec(f.db, `INSERT INTO release_groups(id) VALUES($1)`, group)
	f.exec(f.db, `INSERT INTO releases(id,group_id,title,artist,album_artist,label,year) VALUES($1,$2,$3,'合成艺人','合成专辑艺人','扫描厂牌',1999)`, a.release, group, name)
	f.exec(f.db, `INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, a.medium, a.release)
	f.exec(f.db, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status) VALUES('release',$1,1,'fixture','unmatched')`, a.release)
	for range n {
		a.tracks = append(a.tracks, f.track(f.db, a, len(a.tracks)+1, name))
	}
	f.exec(f.db, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		SELECT id,$2,'title','filename',true,title FROM tracks WHERE id=$1`, a.tracks[0], f.scan)
	return a
}

func (f *diffFixture) track(q diffExecer, a diffAlbum, position int, name string) string {
	f.Helper()
	id := uuid.New()
	f.exec(q, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at)
		VALUES($1,$2,$3,$4||' '||$3::integer,'合成艺人',$5,$1::uuid::text||'.flac','present',now())`, id, a.medium, position, name, f.root)
	return id
}

func (f *diffFixture) external(q diffExecer, release, field, source, value, basis string) {
	f.Helper()
	f.exec(q, `INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id,scan_basis,writer_level)
		VALUES($1,$2,$3,'set',$4::jsonb,$5,$6::jsonb,3)`, release, field, source, value, f.operation, basis)
}

func (f *diffFixture) manual(q diffExecer, release, field, value string) {
	f.Helper()
	f.exec(q, `INSERT INTO release_corrections(release_id,field,mode,value,operation_id) VALUES($1,$2,'set',$3::jsonb,$4)`, release, field, value, f.operation)
}

func (f *diffFixture) onlineLyrics(q diffExecer, track, lyrics string) {
	f.Helper()
	f.exec(q, `INSERT INTO track_external_lyrics(track_id,lyrics,content_hash,source,external_id,operation_id,scan_basis)
		VALUES($1,$2,'fixture','lrclib','1',$3,'null') ON CONFLICT(track_id) DO UPDATE SET lyrics=EXCLUDED.lyrics`, track, lyrics, f.operation)
}

type layerKey struct{ Release, Track, Field, Layer, Source string }

type storedLayer struct {
	content string
	// scope 是本地归组读取的投影，不参与归组的行为空串。
	scope string
}

// layers 读出整张表。content 含全部列。
func (f *diffFixture) layers(q diffExecer) map[layerKey]storedLayer {
	f.Helper()
	out := map[layerKey]storedLayer{}
	for _, raw := range f.strings(q, `SELECT to_jsonb(f)::text FROM catalog_field_layers f`) {
		var row struct {
			ReleaseID   string `json:"release_id"`
			TrackID     string `json:"track_id"`
			Field       string
			Layer       string
			Source      string
			Rank        int
			Value       json.RawMessage
			Valid       bool
			OperationID string `json:"operation_id"`
		}
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			f.Fatal(err)
		}
		key := layerKey{row.ReleaseID, row.TrackID, row.Field, row.Layer, row.Source}
		if _, repeated := out[key]; repeated {
			f.Fatalf("取值行重复：%+v", key)
		}
		stored := storedLayer{content: raw}
		grouping := row.TrackID == "" && row.Field == "album_artist" || row.TrackID != "" && row.Field == "track_number"
		if row.Valid && grouping && slices.Contains([]string{"manual", "model", "scan"}, row.Layer) {
			scope, err := json.Marshal([]any{row.Rank, row.Value, row.OperationID})
			if err != nil {
				f.Fatal(err)
			}
			stored.scope = string(scope)
		}
		out[key] = stored
	}
	return out
}

// layerDiff 由前后两份表内容算出最少要写的行，以及归组输入有变化的发行。
func layerDiff(before, after map[layerKey]storedLayer) (writes, dirty []string) {
	releases := map[string]bool{}
	add := func(op string, key layerKey) {
		var track any
		if key.Track != "" {
			track = key.Track
		}
		text, _ := json.Marshal([]any{key.Release, track, key.Field, key.Layer, key.Source})
		writes = append(writes, op+" "+string(text))
	}
	for key, old := range before {
		now, kept := after[key]
		if !kept {
			add("DELETE", key)
		} else if now.content != old.content {
			add("UPDATE", key)
		}
		if now.scope != old.scope {
			releases[key.Release] = true
		}
	}
	for key, now := range after {
		if _, kept := before[key]; !kept {
			add("INSERT", key)
			if now.scope != "" {
				releases[key.Release] = true
			}
		}
	}
	slices.Sort(writes)
	return writes, slices.Sorted(maps.Keys(releases))
}

func (f *diffFixture) writes(q diffExecer) []string {
	f.Helper()
	writes := f.strings(q, `SELECT op||' '||key FROM test_layer_writes`)
	for i, entry := range writes {
		// jsonb 文本在逗号后有空格，改成与 encoding/json 相同的写法。
		var key []any
		op, raw := entry[:6], entry[7:]
		if err := json.Unmarshal([]byte(raw), &key); err != nil {
			f.Fatal(err)
		}
		text, _ := json.Marshal(key)
		writes[i] = op + " " + string(text)
	}
	slices.Sort(writes)
	return writes
}

func (f *diffFixture) attention(q diffExecer) []string {
	f.Helper()
	return f.strings(q, `SELECT to_jsonb(i)::text FROM catalog_attention_items i ORDER BY 1`)
}

func (f *diffFixture) dirty(q diffExecer) []string {
	f.Helper()
	return f.strings(q, `SELECT release_id::text FROM local_scope_dirty ORDER BY release_id::text`)
}

// resetLogs 清空写入登记与归组脏标记，只留下随后刷新产生的部分。
func (f *diffFixture) resetLogs(q diffExecer) {
	f.Helper()
	f.exec(q, `DELETE FROM test_layer_writes`)
	f.exec(q, `DELETE FROM local_scope_dirty`)
}
