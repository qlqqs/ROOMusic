package curation

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func localScopeIndexDB(t *testing.T) *sql.DB {
	t.Helper()
	scopeIndexOK(t, textnorm.LoadEmbedded())
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "local_scope_index_"))
	scopeIndexOK(t, err)
	t.Cleanup(func() { _ = db.Close() })
	scopeIndexOK(t, EnsureLocalScopeKeyVersion(t.Context(), db))
	return db
}

func scopeIndexOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func scopeIndexExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), query, args...)
	scopeIndexOK(t, err)
}

func drainScopeIndex(t *testing.T, db *sql.DB) {
	t.Helper()
	for {
		count, err := RefreshLocalScopeKeyPage(t.Context(), db)
		scopeIndexOK(t, err)
		if count == 0 {
			break
		}
	}
	var dirty int
	scopeIndexOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM local_scope_dirty`).Scan(&dirty))
	if dirty != 0 {
		t.Fatalf("刷新后仍有 %d 张脏发行", dirty)
	}
}

func TestPostgreSQLLocalScopeIndexRandomMutations(t *testing.T) {
	const seed int64 = 12110185
	random := rand.New(rand.NewSource(seed))
	var history []string
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("种子 %d，操作序列：\n%s", seed, strings.Join(history, "\n"))
		}
	})
	db := localScopeIndexDB(t)
	scopeIndexOK(t, testsupport.SetArtistProjectionVersionCurrent(t.Context(), db))
	f := newLocalScopeFixture(t, db)
	first, peer, bridge := f.release("扫描艺人"), f.release("共同艺人"), f.release("第三艺人")
	firstTrack := f.track(first, "下载/甲/01.flac", "甲专辑", "1")
	f.track(peer, "下载/乙/01.flac", "共同专辑", "1")
	f.track(bridge, "下载/乙/02.flac", "跨目录", "2")
	f.track(bridge, "另一批/丙/02.flac", "跨目录", "3")
	outside := f.release("共同艺人")
	missingTrack := f.track(outside, "另一批/丙/01.flac", "共同专辑", "1")
	artistLayout := f.release("共同艺人")
	cue := f.track(artistLayout, "虚拟/01.flac", "艺人分目录", "1")
	f.exec(`UPDATE tracks SET source_kind='cue_virtual',cue_sheet_path='音乐/共同艺人/壹/Image.cue',
 cue_parent_relative_path='音乐/共同艺人/壹/Image.flac',cue_index_frames=0 WHERE id=$1`, cue)
	artistPeer := f.release("共同艺人")
	f.track(artistPeer, "音乐/共同艺人/贰/01.flac", "另一发行", "1")
	f.operation(artistPeer, "local_model_grouping")

	extraRoot := uuid.New()
	f.exec(`INSERT INTO library_roots(id,path,status) VALUES($1,$2,'active')`, extraRoot, t.TempDir())
	multiRoot := f.release("多根发行")
	f.track(multiRoot, "下载/甲/04.flac", "多根发行", "4")
	secondary := f.track(multiRoot, "下载/甲/05.flac", "多根发行", "5")
	f.exec(`UPDATE tracks SET source_root_id=$2,sort_position=2 WHERE id=$1`, secondary, extraRoot)
	f.albumArtist(first, "scan", "扫描艺人", 100)
	correction := uuid.New()
	f.exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
 expected_revision,result_revision,before_state,after_state,response,request_id)
 VALUES($1,$2,'model_correction','release',$3,gen_random_uuid(),'scope-index',1,2,'{}','{}','{}','scope-index')`, correction, f.actor, first)
	f.exec(`INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,operation_id)
 VALUES('scope-index',ARRAY[$1::uuid],'fixture','done',$2)`, first, correction)
	f.exec(`INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,before_value,value,sources,operation_id,unverified,review_basis)
 VALUES('scope-index','fixture',$1,'album_artist','扫描艺人','共同艺人','[]',$2,false,'[]')`, first, correction)
	f.exec(`INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown,operation_id)
 VALUES($1,'album_artist','model','',20,'"共同艺人"',true,false,$2)`, first, correction)
	const issue = "model_unverified:album_artist"
	f.operation(first, operations.TypeReleaseIssueReview)
	f.exec(`INSERT INTO release_issue_reviews(release_id,issue,basis,operation_id)
 SELECT $1,$2,jsonb_build_object('value_ids',jsonb_build_array(v.id)),o.id
 FROM curation_correction_values v JOIN operations o ON o.target_id=v.release_id
 WHERE v.operation_id=$3 AND o.operation_type='release_issue_review'`, first, issue, correction)
	mergeTarget, mergeSource := f.release("合并目标"), f.release("合并来源")
	f.track(mergeTarget, "音乐/合并/甲/01.flac", "合并目标", "1")
	f.track(mergeSource, "音乐/合并/乙/01.flac", "合并来源", "1")
	scopeIndexOK(t, f.tx.Commit())

	seeds := [][]string{{first}, {peer}, {bridge}, {outside}, {artistLayout}, {multiRoot}, {mergeTarget, mergeSource}}
	drainScopeIndex(t, db)
	checkFreshLocalScopes(t, db, seeds, 0, "初始")
	mutate := func(name string, run func()) {
		history = append(history, fmt.Sprintf("%d. %s", len(history)+1, name))
		run()
		checkFreshLocalScopes(t, db, seeds, len(history), "脏")
		drainScopeIndex(t, db)
		checkFreshLocalScopes(t, db, seeds, len(history), "刷新后")
	}
	exec := func(query string, args ...any) { scopeIndexExec(t, db, query, args...) }
	artistNames := []string{"共同艺人", "扫描艺人", "", "Various Artists"}
	albumNames := []string{"共同专辑", "甲专辑", "另一专辑"}
	var mergeID, unreviewID string
	for round := range 20 {
		ops := []func(){
			func() {
				value, inferred := albumNames[random.Intn(len(albumNames))], random.Intn(3) == 0
				mutate(fmt.Sprintf("专辑观测 %q inferred=%t", value, inferred), func() {
					exec(`UPDATE track_observations SET value=$2,inferred=$3 WHERE track_id=$1 AND field_name='album'`, firstTrack, value, inferred)
				})
			},
			func() {
				value := artistNames[random.Intn(len(artistNames))]
				mutate(fmt.Sprintf("扫描艺人 %q", value), func() {
					exec(`UPDATE catalog_field_layers SET value=to_jsonb($2::text) WHERE release_id=$1 AND field='album_artist' AND layer='scan'`, first, value)
				})
			},
			func() {
				value := artistNames[random.Intn(len(artistNames))]
				mutate(fmt.Sprintf("模型艺人 %q", value), func() {
					exec(`UPDATE catalog_field_layers SET value=to_jsonb($2::text) WHERE release_id=$1 AND field='album_artist' AND layer='model'`, first, value)
				})
			},
			func() {
				value, valid := artistNames[random.Intn(len(artistNames))], random.Intn(3) == 0
				mutate(fmt.Sprintf("人工艺人 %q valid=%t", value, valid), func() {
					exec(`INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
 VALUES($1,'album_artist','manual','',1,to_jsonb($2::text),$3,false)
 ON CONFLICT(release_id,track_id,field,layer,source) DO UPDATE SET value=excluded.value,valid=excluded.valid`, first, value, valid)
				})
			},
			func() {
				if unreviewID == "" {
					mutate("取消核对，将模型修正标为待核实", func() {
						var revision int64
						scopeIndexOK(t, db.QueryRowContext(t.Context(), `SELECT edit_revision FROM releases WHERE id=$1`, first).Scan(&revision))
						req := governance.IssueReviewRequest{ReleaseID: first, ExpectedRevision: revision, Issue: issue, Action: governance.IssueUnreview}
						result, err := operations.Run(t.Context(), db, operations.Spec{ActorID: f.actor, Type: operations.TypeReleaseIssueReview,
							Key: uuid.New(), Fingerprint: req.Fingerprint(), RequestID: "scope-index"}, governance.IssueReviewExecutor(req))
						scopeIndexOK(t, err)
						unreviewID = result.OperationID
						checkScopeCorrectionStatus(t, db, correction, true)
					})
				} else {
					mutate("撤销取消核对，恢复模型修正资格", func() {
						_, err := operations.Run(t.Context(), db, operations.Spec{ActorID: f.actor, Type: operations.TypeRevert,
							Key: uuid.New(), Fingerprint: unreviewID, RequestID: "scope-index"}, operations.RevertExecutor(governance.IssueReviewOperations(), unreviewID))
						scopeIndexOK(t, err)
						unreviewID = ""
						checkScopeCorrectionStatus(t, db, correction, false)
					})
				}
			},
			func() {
				value := []string{"1", "2", ""}[random.Intn(3)]
				layer := []string{"scan", "model", "manual"}[random.Intn(3)]
				mutate(fmt.Sprintf("%s 层曲号 %q", layer, value), func() {
					exec(`INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown)
 VALUES($1,$2,'track_number',$4,'mutation',1,to_jsonb($3::text),true,false)
 ON CONFLICT(release_id,track_id,field,layer,source) DO UPDATE SET value=excluded.value`, first, firstTrack, value, layer)
				})
			},
			func() {
				dir := []string{"下载/甲", "下载/乙", "另一批/丙"}[random.Intn(3)]
				mutate("移动首曲到 "+dir, func() {
					exec(`UPDATE tracks SET relative_path=$2 WHERE id=$1`, firstTrack, dir+"/01-first.flac")
				})
			},
			func() {
				mutate("增加可独立删除的曲目", func() {
					exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
 VALUES(gen_random_uuid(),$1,7,'临时曲目','合成曲目艺人',1,$2,'下载/乙/临时.flac','present',clock_timestamp(),'physical')`, f.mediaByRelease[first], f.root)
				})
				mutate("删除临时曲目", func() {
					exec(`DELETE FROM tracks WHERE medium_id=$1 AND relative_path='下载/乙/临时.flac'`, f.mediaByRelease[first])
				})
			},
			func() {
				mutate("扫描标记缺失源", func() {
					tx, err := db.BeginTx(t.Context(), nil)
					scopeIndexOK(t, err)
					defer tx.Rollback()
					scan := uuid.New()
					_, err = tx.ExecContext(t.Context(), `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, scan)
					scopeIndexOK(t, err)
					_, err = tx.ExecContext(t.Context(), `UPDATE tracks SET observed_at=CASE WHEN id=$1 THEN now()-interval '1 hour' ELSE now() END,source_status='present' WHERE source_root_id=$2`, missingTrack, f.root)
					scopeIndexOK(t, err)
					scopeIndexOK(t, ingest.MarkMissingSourcesWithFeedback(t.Context(), tx, scan, []string{f.root}, nil))
					scopeIndexOK(t, tx.Commit())
				})
				mutate("恢复找到的源", func() { exec(`UPDATE tracks SET source_status='present' WHERE id=$1`, missingTrack) })
			},
			func() {
				if mergeID == "" {
					mutate("合并发行", func() {
						preview, err := governance.NewStore(db).PreviewReleaseMerge(t.Context(), mergeTarget, mergeSource)
						scopeIndexOK(t, err)
						req := governance.ReleaseMergeRequest{TargetID: mergeTarget, SourceID: mergeSource, Token: preview.Token}
						result, err := operations.Run(t.Context(), db, operations.Spec{ActorID: f.actor, Type: operations.TypeReleaseMerge,
							Key: uuid.New(), Fingerprint: req.Fingerprint(), RequestID: "scope-index"}, governance.ReleaseMergeExecutor(req))
						scopeIndexOK(t, err)
						mergeID = result.OperationID
					})
				} else {
					mutate("撤销合并发行", func() {
						kind := governance.ReleaseMergeOperations(operations.TypeReleaseMerge, scopeMergeSuppressions{})
						_, err := operations.Run(t.Context(), db, operations.Spec{ActorID: f.actor, Type: operations.TypeRevert,
							Key: uuid.New(), Fingerprint: mergeID, RequestID: "scope-index"}, operations.RevertExecutor(kind, mergeID))
						scopeIndexOK(t, err)
						mergeID = ""
					})
				}
			},
		}
		if round == 19 {
			ops = append(ops, func() {
				mutate("移除第二曲库根", func() {
					tx, err := db.BeginTx(t.Context(), nil)
					scopeIndexOK(t, err)
					defer tx.Rollback()
					result, err := ingest.RemoveRootCatalog(t.Context(), tx, extraRoot, func([]string) error { return nil })
					scopeIndexOK(t, err)
					if result.TrackCount != 1 {
						t.Fatalf("应移除一首跨根曲目，实际 %d", result.TrackCount)
					}
					_, err = tx.ExecContext(t.Context(), `DELETE FROM library_roots WHERE id=$1`, extraRoot)
					scopeIndexOK(t, err)
					scopeIndexOK(t, tx.Commit())
				})
			})
		}
		random.Shuffle(len(ops), func(i, j int) { ops[i], ops[j] = ops[j], ops[i] })
		for _, apply := range ops {
			apply()
		}
	}
	t.Logf("种子 %d，%d 步，每步核对键脏和刷新后", seed, len(history))
}

func checkScopeCorrectionStatus(t *testing.T, db *sql.DB, operation string, want bool) {
	t.Helper()
	var got bool
	scopeIndexOK(t, db.QueryRowContext(t.Context(), `SELECT unverified FROM curation_correction_values WHERE operation_id=$1`, operation).Scan(&got))
	if got != want {
		t.Fatalf("模型修正的待核实标记 = %t，期望 %t", got, want)
	}
}

type scopeMergeSuppressions struct{}

func (scopeMergeSuppressions) SuppressReleaseMerge(context.Context, *sql.Tx, string, string, string, string) error {
	return nil
}

func checkFreshLocalScopes(t *testing.T, db *sql.DB, seeds [][]string, step int, phase string) {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	scopeIndexOK(t, err)
	defer tx.Rollback()
	f := &localScopeFixture{t: t, tx: tx}
	for i, ids := range seeds {
		want := f.readAllCandidates(ids)
		peers, err := f.directoryPeers(ids)
		scopeIndexOK(t, err)
		releases, err := catalog.LoadLocalScopeReleases(t.Context(), tx, peers)
		scopeIndexOK(t, err)
		keys := make(map[string][]string, len(releases))
		for _, release := range releases {
			keys[release.ID] = localScopeKeys(release)
		}
		want.groups = connectedLocalGroups(keys, ids)
		for id, values := range keys {
			keys[id] = withoutArtistKeys(values)
		}
		want.correctionGroups = connectedLocalGroups(keys, ids)
		got, err := readLocalScopeData(t.Context(), tx, ids, nil)
		scopeIndexOK(t, err)
		// 修正范围有两种读法：归组与修正一起读，和只读修正的键；两种都要与现算一致。单独读每步轮换一组种子，不让用时翻倍。
		reads := map[string]*localScopeData{"一起读": got}
		if i == step%len(seeds) {
			reads["单独读"], err = readScopeData(t.Context(), tx, ids, nil, false)
			scopeIndexOK(t, err)
		}
		wantCorrections := want.correctionScopes(ids)
		for name, data := range reads {
			if a := data.correctionScopes(ids); !reflect.DeepEqual(a, wantCorrections) {
				t.Fatalf("%s，第 %d 组种子 %v，修正范围（%s）%+v，现算范围 %+v", phase, i, ids, name, a, wantCorrections)
			}
		}
		for _, explicit := range []bool{false, true} {
			if a, b := got.scopes(ids, explicit), want.scopes(ids, explicit); !reflect.DeepEqual(a, b) {
				t.Fatalf("%s，第 %d 组种子 %v，explicit=%t，索引范围 %+v，现算范围 %+v", phase, i, ids, explicit, a, b)
			}
		}
	}
}

func TestPostgreSQLLocalScopeIndexRefreshGeneration(t *testing.T) {
	db := localScopeIndexDB(t)
	f := newLocalScopeFixture(t, db)
	release := f.release("合成艺人")
	track := f.track(release, "指定/甲/01.flac", "初始标签", "1")
	scopeIndexOK(t, f.tx.Commit())
	drainScopeIndex(t, db)
	scopeIndexExec(t, db, `UPDATE track_observations SET value='过期标签' WHERE track_id=$1`, track)
	var generation int64
	scopeIndexOK(t, db.QueryRowContext(t.Context(), `SELECT generation FROM local_scope_dirty WHERE release_id=$1`, release).Scan(&generation))

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	writer, err := db.BeginTx(ctx, nil)
	scopeIndexOK(t, err)
	defer writer.Rollback()
	var writerPID int
	scopeIndexOK(t, writer.QueryRowContext(ctx, `SELECT pg_backend_pid() FROM releases WHERE id=$1 FOR UPDATE`, release).Scan(&writerPID))
	refreshed := make(chan error, 1)
	go func() {
		count, err := RefreshLocalScopeKeyPage(ctx, db)
		if err == nil && count != 1 {
			err = fmt.Errorf("读取 %d 条脏标，期望 1", count)
		}
		refreshed <- err
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting bool
		scopeIndexOK(t, db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity
 WHERE query LIKE 'SELECT id::text FROM releases WHERE id=ANY%' AND $1=ANY(pg_blocking_pids(pid)))`, writerPID).Scan(&waiting))
		if waiting {
			break
		}
		select {
		case err := <-refreshed:
			t.Fatalf("刷新器未等待发行锁，提前返回 %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
	}
	_, err = writer.ExecContext(ctx, `UPDATE track_observations SET value='最新标签' WHERE track_id=$1`, track)
	scopeIndexOK(t, err)
	scopeIndexOK(t, writer.Commit())
	select {
	case err := <-refreshed:
		scopeIndexOK(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var current int64
	scopeIndexOK(t, db.QueryRowContext(ctx, `SELECT generation FROM local_scope_dirty WHERE release_id=$1`, release).Scan(&current))
	if current != generation+1 {
		t.Fatalf("刷新期间更新的代次 = %d，期望 %d", current, generation+1)
	}
	drainScopeIndex(t, db)
	checkPersistedScopeKeys(t, db, []string{release})
}

func TestPostgreSQLLocalScopeIndexRefreshVersionAndDeletedRelease(t *testing.T) {
	db := localScopeIndexDB(t)
	f := newLocalScopeFixture(t, db)
	first, second := f.release("合成甲"), f.release("合成乙")
	f.track(first, "指定/甲/01.flac", "甲专辑", "1")
	f.track(second, "指定/乙/01.flac", "乙专辑", "1")
	scopeIndexOK(t, f.tx.Commit())
	drainScopeIndex(t, db)
	scopeIndexExec(t, db, `UPDATE local_scope_keys SET scope_key='旧规则结果'`)
	scopeIndexExec(t, db, `UPDATE local_scope_key_version SET version='旧规则'`)
	scopeIndexOK(t, EnsureLocalScopeKeyVersion(t.Context(), db))
	var dirty, ready int
	scopeIndexOK(t, db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM local_scope_dirty),(SELECT count(*) FROM local_scope_key_state)`).Scan(&dirty, &ready))
	if dirty != 2 || ready != 0 {
		t.Fatalf("换版本后脏标 %d，就绪 %d，期望 2 和 0", dirty, ready)
	}
	drainScopeIndex(t, db)
	checkPersistedScopeKeys(t, db, []string{first, second})

	scopeIndexExec(t, db, `DELETE FROM releases WHERE id=$1`, second)
	scopeIndexOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM local_scope_dirty WHERE release_id=$1`, second).Scan(&dirty))
	if dirty != 1 {
		t.Fatalf("发行删除后待清理脏标 %d，期望 1", dirty)
	}
	drainScopeIndex(t, db)
	scopeIndexOK(t, db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM local_scope_keys WHERE release_id=$1),
 (SELECT count(*) FROM local_scope_key_state WHERE release_id=$1)`, second).Scan(&dirty, &ready))
	if dirty != 0 || ready != 0 {
		t.Fatalf("删除后还留有 %d 个键及 %d 个就绪标", dirty, ready)
	}
}

func checkPersistedScopeKeys(t *testing.T, db *sql.DB, ids []string) {
	t.Helper()
	releases, err := catalog.LoadLocalScopeReleases(t.Context(), db, ids)
	scopeIndexOK(t, err)
	for _, release := range releases {
		id := release.ID
		values, err := modelStrings(db.QueryContext(t.Context(), `SELECT scope_key FROM local_scope_keys WHERE release_id=$1 ORDER BY scope_key`, id))
		scopeIndexOK(t, err)
		want := slices.DeleteFunc(localScopeKeys(release), func(key string) bool { return strings.HasPrefix(key, "dir/") })
		slices.Sort(want)
		if !slices.Equal(values, want) {
			t.Fatalf("发行 %s 的预存键 %v，现算 %v", id, values, want)
		}
	}
}
