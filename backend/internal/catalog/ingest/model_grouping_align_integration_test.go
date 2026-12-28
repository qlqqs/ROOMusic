package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// legacyAlignModelStagingSQL 是集合式改写前的方案对齐语句（4d33296d），仅作等价对照。
var legacyAlignModelStagingSQL = `WITH plans AS (
 SELECT g.* FROM local_model_groupings g WHERE g.root_id=$2 AND NOT EXISTS(
 SELECT FROM jsonb_to_recordset(g.assignments) AS f(path text,size bigint,modified bigint,cue_start integer,cue_end integer)
 LEFT JOIN scan_observations s ON s.scan_run_id=$1 AND s.root_id=$2 AND s.relative_path=f.path
 LEFT JOIN tag_writeback_baselines b ON b.root_id=s.root_id AND b.relative_path=s.relative_path
 AND (b.physical_size,b.physical_modified_at)=(s.source_size,s.source_modified_at)
 WHERE s.relative_path IS NULL OR s.withheld OR coalesce(b.original_size,s.source_size) IS DISTINCT FROM f.size OR (extract(epoch FROM coalesce(b.original_modified_at,s.source_modified_at))*1000000)::bigint IS DISTINCT FROM f.modified OR s.cue_index_frames IS DISTINCT FROM f.cue_start OR s.cue_end_frames IS DISTINCT FROM f.cue_end)
 AND NOT EXISTS(SELECT FROM scan_observations s WHERE s.scan_run_id=$1 AND s.root_id=$2
 AND regexp_replace(s.fingerprint_path,'(^|/)[^/]*$','')=ANY(array_remove(` + GroupingScanDirectoriesSQL("g.directories") + `,''))
 AND NOT (s.relative_path=ANY(g.other_paths))
 AND NOT EXISTS(SELECT FROM jsonb_array_elements(g.assignments) f WHERE s.relative_path IN (f->>'path',f->>'file')))
 AND NOT EXISTS(SELECT FROM jsonb_array_elements(g.assignments) f JOIN tracks t ON t.source_root_id=g.root_id AND t.relative_path=f->>'path'
 JOIN media m ON m.id=t.medium_id WHERE EXISTS(SELECT FROM release_merges x WHERE x.source_release_id=m.release_id OR x.target_release_id=m.release_id)
 OR EXISTS(SELECT FROM operations o WHERE o.target_id=m.release_id AND o.operation_type IN ('release_merge','release_group_change') AND
 ` + manualGroupingDecisionSQL + ` AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id))))
 , positions AS (
 SELECT DISTINCT ON (o.id) o.id,p.directory_key,f FROM plans p CROSS JOIN LATERAL jsonb_array_elements(p.assignments) f
 JOIN scan_observations o ON o.scan_run_id=$1 AND o.root_id=$2 AND o.relative_path IN (f->>'path',f->>'file')
 ORDER BY o.id,(o.relative_path=f->>'path') DESC,f->>'path')
 UPDATE scan_observations o SET organization_scope='model:'||p.directory_key,
 observation=o.observation||jsonb_build_object('model_group',p.f->>'album','model_disc',(p.f->>'disc')::int,'model_track',(p.f->>'track')::int)
 FROM positions p WHERE o.id=p.id`

var alignFixtureModified = time.Date(2026, 1, 1, 0, 0, 0, 123456000, time.UTC)

type alignFixture struct {
	t      *testing.T
	db     *sql.DB
	scan   string
	root   string
	actor  string
	sizes  map[string]int64
	tracks map[string]string
}

func newAlignFixture(t *testing.T) *alignFixture {
	db := feedbackDB(t)
	f := &alignFixture{t: t, db: db, scan: feedbackRun(t, db), root: feedbackRoot(t, db), actor: uuid.New(),
		sizes: map[string]int64{}, tracks: map[string]string{}}
	feedbackExec(t, db, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'align-admin','synthetic','admin')`, f.actor)
	return f
}

// stage 写入一行暂存；fingerprint 为空时取自身路径。大小按路径递增，便于区分。
func (f *alignFixture) stage(scanID, rootID, path, fingerprint string, cueStart, cueEnd any) {
	f.t.Helper()
	if fingerprint == "" {
		fingerprint = path
	}
	size := int64(1000 + len(f.sizes))
	f.sizes[path] = size
	feedbackExec(f.t, f.db, `INSERT INTO scan_observations(scan_run_id,root_id,organization_scope,relative_path,observation,source_identity,
		fingerprint_path,source_size,source_modified_at,cue_index_frames,cue_end_frames)
		VALUES($1,$2,'directory:'||regexp_replace($4,'(^|/)[^/]*$',''),$3,jsonb_build_object('title',$3::text),'synthetic:'||$3,$4,$5,$6,$7,$8)`,
		scanID, rootID, path, fingerprint, size, alignFixtureModified, cueStart, cueEnd)
}

type alignEntry struct {
	path, file       string
	noFile           bool
	cueStart, cueEnd any
}

// plan 写入一份归组方案；分配的大小与修改时间取暂存值，path 没有暂存行时取 0。
func (f *alignFixture) plan(rootID, key string, directories, otherPaths []string, entries ...alignEntry) {
	f.t.Helper()
	assignments := make([]map[string]any, 0, len(entries))
	for index, entry := range entries {
		assignment := map[string]any{"path": entry.path, "size": f.sizes[entry.path], "modified": alignFixtureModified.UnixMicro(),
			"cue_start": entry.cueStart, "cue_end": entry.cueEnd, "album": key + "-album", "disc": 1, "track": index + 1}
		if !entry.noFile {
			assignment["file"] = entry.path
			if entry.file != "" {
				assignment["file"] = entry.file
			}
		}
		assignments = append(assignments, assignment)
	}
	payload, err := json.Marshal(assignments)
	if err != nil {
		f.t.Fatal(err)
	}
	operation := f.operation("local_model_grouping", uuid.New(), nil)
	feedbackExec(f.t, f.db, `INSERT INTO local_model_groupings(root_id,directory_key,operation_id,source_digest,directories,assignments,other_paths)
		VALUES($1,$2,$3,'synthetic',$4,$5,$6)`, rootID, key, operation, directories, payload, otherPaths)
}

func (f *alignFixture) operation(kind, target string, origin any, reverts ...string) string {
	f.t.Helper()
	id := uuid.New()
	var revert any
	if len(reverts) > 0 {
		revert = reverts[0]
	}
	feedbackExec(f.t, f.db, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id,origin,reverts_operation_id)
		VALUES($1,$2,$3,'release',$4,gen_random_uuid(),'synthetic',1,2,'{}','{}','{}','align',$5::jsonb,$6)`, id, f.actor, kind, target, origin, revert)
	return id
}

// release 为路径建一张发行及其曲目，返回发行 ID。
func (f *alignFixture) release(path string) string {
	f.t.Helper()
	release, medium, track := uuid.New(), uuid.New(), uuid.New()
	feedbackExec(f.t, f.db, `WITH album_group AS (INSERT INTO release_groups(id) VALUES(gen_random_uuid()) RETURNING id),
		album AS (INSERT INTO releases(id,group_id,title,artist,source_root_id,candidate_anchor,candidate_kind)
		SELECT $1,id,'合成发行','合成艺人',$3,$1::uuid::text,'ordinary_directory' FROM album_group RETURNING id)
		INSERT INTO media(id,release_id,position,title) SELECT $2,id,1,'合成碟' FROM album`, release, medium, f.root)
	if path != "" {
		feedbackExec(f.t, f.db, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
			VALUES($1,$2,1,'合成曲目','合成艺人',1,$3,$4,'present',now(),'physical')`, track, medium, f.root, path)
		f.tracks[path] = release
	}
	return release
}

type alignRow struct{ scope, observation string }

// align 在回滚的事务里先执行 mutate 再执行 statement，返回全部暂存行。
func (f *alignFixture) align(statement func(context.Context, *sql.Tx) error, mutate func(*sql.Tx)) map[string]alignRow {
	f.t.Helper()
	ctx := f.t.Context()
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	defer tx.Rollback()
	if mutate != nil {
		mutate(tx)
	}
	if err := statement(ctx, tx); err != nil {
		f.t.Fatalf("执行对齐语句：%v", err)
	}
	rows, err := tx.QueryContext(ctx, `SELECT scan_run_id::text||'|'||root_id::text||'|'||relative_path,organization_scope,observation::text FROM scan_observations`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	result := map[string]alignRow{}
	for rows.Next() {
		var key string
		var row alignRow
		if err := rows.Scan(&key, &row.scope, &row.observation); err != nil {
			f.t.Fatal(err)
		}
		result[key] = row
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return result
}

// 两份方案有共同文件时只认后写入的一份。旧方案整份失效，不看新方案是否仍有效；撤销新方案后旧方案恢复。
func TestPostgreSQLAlignModelStagingScopesOverlap(t *testing.T) {
	const wide, narrow = "wide", "narrow"
	for _, order := range [][]string{{wide, narrow}, {narrow, wide}} {
		f := newAlignFixture(t)
		var all, pair []alignEntry
		for _, dir := range []string{"艺人/A1", "艺人/A2", "艺人/A3"} {
			for i := range 3 {
				entry := alignEntry{path: fmt.Sprintf("%s/%02d.flac", dir, i+1)}
				f.stage(f.scan, f.root, entry.path, "", nil, nil)
				all = append(all, entry)
				if dir != "艺人/A3" {
					pair = append(pair, entry)
				}
			}
		}
		plans := map[string][]alignEntry{wide: all, narrow: pair}
		directories := map[string][]string{wide: {"艺人/A1", "艺人/A2", "艺人/A3"}, narrow: {"艺人/A1", "艺人/A2"}}
		for _, key := range order {
			f.plan(f.root, key, directories[key], []string{}, plans[key]...)
		}
		older, newer := order[0], order[1]
		exec := func(query string, args ...any) func(*sql.Tx) {
			return func(tx *sql.Tx) {
				if _, err := tx.ExecContext(t.Context(), query, args...); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, tc := range []struct {
			name, owner string
			mutate      func(*sql.Tx)
		}{
			{"后写入的接管", newer, nil},
			{"撤销后写入的", older, exec(`DELETE FROM local_model_groupings WHERE directory_key=$1`, newer)},
			{"后写入的因文件变化失效", "", exec(`UPDATE scan_observations SET source_size=source_size+1 WHERE relative_path=$1`, pair[0].path)},
		} {
			t.Run(newer+"后写入/"+tc.name, func(t *testing.T) {
				rows := f.align(func(ctx context.Context, tx *sql.Tx) error {
					return AlignModelStagingScopes(ctx, tx, f.scan, f.root)
				}, tc.mutate)
				for _, entry := range all {
					want := "directory:" + path.Dir(entry.path)
					if tc.owner != "" && slices.Contains(plans[tc.owner], entry) {
						want = "model:" + tc.owner
					}
					if got := rows[f.scan+"|"+f.root+"|"+entry.path].scope; got != want {
						t.Errorf("%s 归入 %q，期望 %q", entry.path, got, want)
					}
				}
			})
		}
	}

	t.Run("只经音频文件重叠", func(t *testing.T) {
		f := newAlignFixture(t)
		f.stage(f.scan, f.root, "整轨/disc.flac", "", nil, nil)
		f.plan(f.root, "whole", []string{"整轨"}, []string{"整轨/disc.flac#1"}, alignEntry{path: "整轨/disc.flac"})
		f.stage(f.scan, f.root, "整轨/disc.flac#1", "整轨/disc.flac", 0, nil)
		f.plan(f.root, "cue", []string{"整轨"}, []string{}, alignEntry{path: "整轨/disc.flac#1", file: "整轨/disc.flac", cueStart: 0})
		rows := f.align(func(ctx context.Context, tx *sql.Tx) error {
			return AlignModelStagingScopes(ctx, tx, f.scan, f.root)
		}, nil)
		for _, name := range []string{"整轨/disc.flac", "整轨/disc.flac#1"} {
			if got := rows[f.scan+"|"+f.root+"|"+name].scope; got != "model:cue" {
				t.Errorf("%s 归入 %q，期望后写入的 cue", name, got)
			}
		}
	})
}

func TestPostgreSQLAlignModelStagingScopesMatchesLegacy(t *testing.T) {
	f := newAlignFixture(t)
	otherRoot, otherScan := feedbackRoot(t, f.db), feedbackRun(t, f.db)
	stage := func(path string) { f.stage(f.scan, f.root, path, "", nil, nil) }
	entries := func(paths ...string) []alignEntry {
		result := make([]alignEntry, 0, len(paths))
		for _, path := range paths {
			result = append(result, alignEntry{path: path})
		}
		return result
	}
	simple := func(key, directory string, paths ...string) {
		for _, path := range paths {
			stage(path)
		}
		f.plan(f.root, key, []string{directory}, []string{}, entries(paths...)...)
	}

	// file 为空的分配只按 path 命中。
	for _, path := range []string{"Valid/01.flac", "Valid/02.flac", "Valid/03.flac"} {
		stage(path)
	}
	f.release("Valid/01.flac")
	f.plan(f.root, "valid", []string{"Valid"}, []string{}, alignEntry{path: "Valid/01.flac"}, alignEntry{path: "Valid/02.flac", noFile: true}, alignEntry{path: "Valid/03.flac"})
	simple("missing", "Missing", "Missing/01.flac", "Missing/02.flac")
	simple("size", "Size", "Size/01.flac")
	simple("mtime", "Mtime", "Mtime/01.flac")
	simple("withheld", "Withheld", "Withheld/01.flac")
	simple("foreign", "Foreign", "Foreign/01.flac")
	simple("other", "Other", "Other/01.flac")
	exec := func(query string, args ...any) { feedbackExec(t, f.db, query, args...) }
	exec(`UPDATE local_model_groupings SET other_paths=ARRAY['Other/bonus.flac'] WHERE directory_key='other'`)
	// CUE 虚拟轨的 path 与 file 不同；父文件本身也暂存时只能经 file 命中。
	f.stage(f.scan, f.root, "Cue/disc.flac#1", "Cue/disc.flac", 0, 1000)
	f.stage(f.scan, f.root, "Cue/disc.flac#2", "Cue/disc.flac", 1000, nil)
	stage("Cue/disc.flac")
	f.plan(f.root, "cue", []string{"Cue"}, []string{},
		alignEntry{path: "Cue/disc.flac#1", file: "Cue/disc.flac", cueStart: 0, cueEnd: 1000},
		alignEntry{path: "Cue/disc.flac#2", file: "Cue/disc.flac", cueStart: 1000})
	// 库根方案：根目录可以有方案外散曲，子目录不行。
	stage("loose-01.flac")
	f.plan(f.root, "loose", []string{"."}, []string{}, entries("loose-01.flac")...)
	stage("rootsub-01.flac")
	stage("RootSub/01.flac")
	f.plan(f.root, "rootsub", []string{".", "RootSub"}, []string{}, entries("rootsub-01.flac", "RootSub/01.flac")...)
	// 标签写回基线：暂存值是写回后的物理值，方案记的是写回前的原值。
	stage("Baseline/01.flac")
	original := f.sizes["Baseline/01.flac"]
	exec(`UPDATE scan_observations SET source_size=source_size+500,source_modified_at=source_modified_at+interval '1 hour' WHERE relative_path='Baseline/01.flac'`)
	exec(`INSERT INTO tag_writeback_baselines(root_id,relative_path,original_size,original_ns,original_modified_at,physical_size,physical_ns,physical_modified_at)
		VALUES($1,'Baseline/01.flac',$2,0,$3,$4,0,$5)`, f.root, original, alignFixtureModified, original+500, alignFixtureModified.Add(time.Hour))
	f.plan(f.root, "baseline", []string{"Baseline"}, []string{}, entries("Baseline/01.flac")...)
	for _, key := range []string{"merge_source", "merge_target", "group_change", "group_reverted", "curation_auto", "curation_human"} {
		path := key + "/01.flac"
		stage(path)
		f.release(path)
		f.plan(f.root, key, []string{key}, []string{}, entries(path)...)
	}
	// Borrow 的分配经 file 指向另一个目录的文件。两份方案重叠时新旧语句有意不同，另见重叠方案的用例。
	stage("Shared/x.flac")
	stage("Borrow/01.flac")
	f.plan(f.root, "borrow", []string{"Borrow"}, []string{}, alignEntry{path: "Borrow/01.flac", file: "Shared/x.flac"})
	// 其他根的方案与其他扫描的暂存行都不受影响。
	stage("Elsewhere/01.flac")
	f.plan(otherRoot, "elsewhere", []string{"Elsewhere"}, []string{}, entries("Elsewhere/01.flac")...)
	f.stage(otherScan, f.root, "Valid/01.flac", "", nil, nil)
	// 合并的另一端与无关的人工改组：不指向任何方案曲目。
	mergeSource, mergeTarget := f.release(""), f.release("")
	mergeOperation := f.operation("release_merge", mergeSource, `{"source":"chat"}`)

	breakAll := func(tx *sql.Tx) {
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := tx.ExecContext(t.Context(), query, args...); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
		exec(`DELETE FROM scan_observations WHERE relative_path='Missing/02.flac'`)
		exec(`UPDATE scan_observations SET source_size=source_size+1 WHERE relative_path='Size/01.flac'`)
		exec(`UPDATE scan_observations SET source_modified_at=source_modified_at+interval '1 microsecond' WHERE relative_path='Mtime/01.flac'`)
		exec(`UPDATE scan_observations SET withheld=TRUE WHERE relative_path='Withheld/01.flac'`)
		exec(`UPDATE scan_observations SET cue_end_frames=2000 WHERE relative_path='Cue/disc.flac#1'`)
		exec(`UPDATE tag_writeback_baselines SET physical_size=physical_size+1 WHERE relative_path='Baseline/01.flac'`)
		for _, path := range []string{"Foreign/extra.flac", "Other/bonus.flac", "loose-extra.flac", "RootSub/extra.flac"} {
			exec(`INSERT INTO scan_observations(scan_run_id,root_id,organization_scope,relative_path,observation,source_identity,fingerprint_path)
				VALUES($1,$2,'directory:x',$3,'{}','synthetic:'||$3,$3)`, f.scan, f.root, path)
		}
		exec(`INSERT INTO release_merges(source_release_id,target_release_id,operation_id) VALUES($1,$2,$3),($4,$5,$3)`,
			f.tracks["merge_source/01.flac"], mergeTarget, mergeOperation, mergeSource, f.tracks["merge_target/01.flac"])
		insertOperation := func(kind, target string, origin any) string {
			id := uuid.New()
			exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
				expected_revision,result_revision,before_state,after_state,response,request_id,origin)
				VALUES($1,$2,$3,'release',$4,gen_random_uuid(),'synthetic',1,2,'{}','{}','{}','align',$5::jsonb)`, id, f.actor, kind, target, origin)
			return id
		}
		insertOperation("release_group_change", f.tracks["group_change/01.flac"], nil)
		reverted := insertOperation("release_group_change", f.tracks["group_reverted/01.flac"], nil)
		exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
			expected_revision,result_revision,before_state,after_state,response,request_id,reverts_operation_id)
			VALUES(gen_random_uuid(),$1,'revert','release',$2,gen_random_uuid(),'synthetic',2,3,'{}','{}','{}','align',$3)`,
			f.actor, f.tracks["group_reverted/01.flac"], reverted)
		insertOperation("release_merge", f.tracks["curation_auto/01.flac"], `{"source":"curation"}`)
		insertOperation("release_merge", f.tracks["curation_human/01.flac"], `{"source":"curation","review_decision":"human"}`)
	}

	legacy := func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, legacyAlignModelStagingSQL, f.scan, f.root)
		return err
	}
	current := func(ctx context.Context, tx *sql.Tx) error { return AlignModelStagingScopes(ctx, tx, f.scan, f.root) }
	row := func(scanID, path string) string { return scanID + "|" + f.root + "|" + path }
	allKeys := []string{"valid", "missing", "size", "mtime", "withheld", "foreign", "other", "cue", "loose", "rootsub", "baseline",
		"merge_source", "merge_target", "group_change", "group_reverted", "curation_auto", "curation_human", "borrow"}
	for _, phase := range []struct {
		name   string
		mutate func(*sql.Tx)
		valid  []string
		scopes map[string]string
	}{
		{name: "未破坏", valid: allKeys, scopes: map[string]string{"Shared/x.flac": "model:borrow", "Cue/disc.flac": "model:cue"}},
		{name: "逐项破坏", mutate: breakAll,
			valid: []string{"valid", "other", "loose", "group_reverted", "curation_auto", "borrow"},
			// 方案外文件不归入任何方案。
			scopes: map[string]string{"Shared/x.flac": "model:borrow", "Other/bonus.flac": "directory:x", "loose-extra.flac": "directory:x"}},
	} {
		t.Run(phase.name, func(t *testing.T) {
			want := f.align(legacy, phase.mutate)
			got := f.align(current, phase.mutate)
			if !maps.Equal(got, want) {
				for key, row := range want {
					if got[key] != row {
						t.Errorf("%s：新语句 %+v，旧语句 %+v", key, got[key], row)
					}
				}
				t.Fatalf("新旧语句写出的暂存行不一致：新 %d 行，旧 %d 行", len(got), len(want))
			}
			applied := map[string]bool{}
			for _, value := range got {
				if key, ok := strings.CutPrefix(value.scope, "model:"); ok {
					applied[key] = true
				}
			}
			if keys := slices.Sorted(maps.Keys(applied)); !slices.Equal(keys, slices.Sorted(slices.Values(phase.valid))) {
				t.Fatalf("生效方案 = %v，期望 %v", keys, slices.Sorted(slices.Values(phase.valid)))
			}
			for path, scope := range phase.scopes {
				if got[row(f.scan, path)].scope != scope {
					t.Errorf("%s 的范围 = %q，期望 %q", path, got[row(f.scan, path)].scope, scope)
				}
			}
			for _, key := range []string{row(f.scan, "Elsewhere/01.flac"), row(otherScan, "Valid/01.flac")} {
				if scope := got[key].scope; !strings.HasPrefix(scope, "directory:") {
					t.Errorf("%s 被其他根或其他扫描的方案改写为 %q", key, scope)
				}
			}
			var observation map[string]any
			if err := json.Unmarshal([]byte(got[row(f.scan, "Valid/02.flac")].observation), &observation); err != nil {
				t.Fatal(err)
			}
			if observation["model_group"] != "valid-album" || observation["model_disc"] != float64(1) || observation["model_track"] != float64(2) {
				t.Fatalf("Valid/02.flac 的方案位置 = %v", observation)
			}
		})
	}
}

// 用户报告的规模：3.8 万行暂存、约 3,200 份方案，暂存表从未 ANALYZE。
const (
	alignScaleTracks      = 38298
	alignScaleAlbumTracks = 12
	alignScaleBudget      = 10 * time.Second
)

func TestPostgreSQLAlignModelStagingScopesScale(t *testing.T) {
	if os.Getenv("ROOMUSIC_MODEL_GROUPING_ALIGN_SCALE") != "1" {
		t.Skip("设置 ROOMUSIC_MODEL_GROUPING_ALIGN_SCALE=1 运行归组方案对齐规模诊断")
	}
	f := newAlignFixture(t)
	exec := func(query string, args ...any) { feedbackExec(t, f.db, query, args...) }
	exec(`ALTER TABLE scan_observations SET (autovacuum_enabled=off)`)
	exec(`CREATE TABLE align_seed AS SELECT n,n/$1 AS album,
		format('Artist %s/Album %s/%s - Track %s.flac',(n/$1)/8,n/$1,lpad((n%$1+1)::text,2,'0'),n) AS path,
		gen_random_uuid() AS track,md5('m'||(n/$1))::uuid AS medium,md5('r'||(n/$1))::uuid AS release
		FROM generate_series(0,$2-1) n`, alignScaleAlbumTracks, alignScaleTracks)
	exec(`INSERT INTO release_groups(id) SELECT DISTINCT release FROM align_seed`)
	exec(`INSERT INTO releases(id,group_id,title,artist,source_root_id,candidate_anchor,candidate_kind)
		SELECT DISTINCT release,release,'Album '||album,'Artist '||album/8,$1::uuid,release::text,'ordinary_directory' FROM align_seed`, f.root)
	exec(`INSERT INTO media(id,release_id,position,title) SELECT DISTINCT medium,release,1,'Disc' FROM align_seed`)
	exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
		SELECT track,medium,n%$2+1,'Track '||n,'Artist '||album/8,1,$1::uuid,path,'present',now(),'physical' FROM align_seed`, f.root, alignScaleAlbumTracks)
	exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id,origin)
		SELECT gen_random_uuid(),$1,'release_correction','release',md5('r'||(g%3192))::uuid,gen_random_uuid(),'synthetic',1,2,'{}','{}','{}','align','{"source":"curation"}'
		FROM generate_series(1,20000) g`, f.actor)
	exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id)
		SELECT md5('plan'||release)::uuid,$1,'local_model_grouping','release',release,gen_random_uuid(),'synthetic',1,2,'{}','{}','{}','align'
		FROM (SELECT DISTINCT release FROM align_seed) r`, f.actor)
	// 每张专辑一份方案；第 5 张专辑的大小与暂存不符，整份失效。
	exec(`INSERT INTO local_model_groupings(root_id,directory_key,operation_id,source_digest,directories,assignments,other_paths)
		SELECT $1,'album-'||album,md5('plan'||release)::uuid,'synthetic',ARRAY[regexp_replace(min(path),'/[^/]*$','')],
		jsonb_agg(jsonb_build_object('path',path,'file',path,'size',1000000+n+CASE WHEN album=5 THEN 1 ELSE 0 END,
			'modified',$2::bigint,'cue_start',NULL,'cue_end',NULL,'album','a'||album,'disc',1,'track',n%12+1)),'{}'
		FROM align_seed GROUP BY album,release`, f.root, alignFixtureModified.UnixMicro())
	exec(`ANALYZE release_groups, releases, media, tracks, operations, local_model_groupings, tag_writeback_baselines, release_merges`)
	exec(`INSERT INTO scan_observations(scan_run_id,root_id,organization_scope,relative_path,observation,source_identity,fingerprint_path,source_size,source_modified_at)
		SELECT $1,$2,'directory:'||regexp_replace(path,'/[^/]*$',''),path,
		jsonb_build_object('title','Track '||n,'tags',(SELECT jsonb_object_agg('k'||i,md5(n::text||i)) FROM generate_series(1,30) i)),
		'synthetic:'||path,path,1000000+n,$3 FROM align_seed`, f.scan, f.root, alignFixtureModified)
	var plans, staged int
	var analyzed bool
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ok(f.db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM local_model_groupings),(SELECT count(*) FROM scan_observations),
		EXISTS(SELECT FROM pg_statistic WHERE starelid='scan_observations'::regclass)
		OR EXISTS(SELECT FROM pg_stat_user_tables WHERE relid='scan_observations'::regclass AND (last_analyze IS NOT NULL OR last_autoanalyze IS NOT NULL))`).
		Scan(&plans, &staged, &analyzed))
	if plans < 3000 || staged != alignScaleTracks || analyzed {
		t.Fatalf("夹具：方案 %d 份，暂存 %d 行，已有统计 %v", plans, staged, analyzed)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	start := time.Now()
	ok(AlignModelStagingScopes(ctx, f.db, f.scan, f.root))
	elapsed := time.Since(start)
	var applied int
	ok(f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM scan_observations WHERE organization_scope LIKE 'model:%'`).Scan(&applied))
	t.Logf("方案 %d 份，暂存 %d 行，对齐 %d 行，耗时 %s", plans, staged, applied, elapsed)
	if applied != alignScaleTracks-alignScaleAlbumTracks {
		t.Fatalf("对齐 %d 行，期望 %d 行（只有一份方案失效）", applied, alignScaleTracks-alignScaleAlbumTracks)
	}
	if elapsed > alignScaleBudget {
		t.Fatalf("对齐耗时 %s，超过 %s", elapsed, alignScaleBudget)
	}
}
