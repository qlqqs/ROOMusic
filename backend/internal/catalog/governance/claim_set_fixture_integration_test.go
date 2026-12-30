package governance

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// 待认领集合的共用夹具：改用集合之前的查询原样留在这里作对照，另有语句记录与覆盖各种命中方式的样本。
// 首字母大写的部分供同目录的外部测试包核对扫描报告。

// legacyClaimHints 是改前的单张提示：对全部发行逐张判断。调用方先确认目标可见。
func legacyClaimHints(ctx context.Context, database *sql.DB, releaseID string) ([]ClaimHint, error) {
	rows, err := database.QueryContext(ctx, `
		WITH target AS (
			SELECT releases.id, releases.source_root_id, releases.relative_directory FROM `+releasesql.ReleaseSource+` WHERE releases.id = $1::uuid AND `+releasesql.ReleaseVisiblePredicate+`
		)
		SELECT releases.id::text, releases.title FROM `+releasesql.ReleaseSource+`, target
		WHERE `+releaseClaimablePredicate+`
		  AND (
			(releases.source_root_id = target.source_root_id AND releases.relative_directory = target.relative_directory)
			OR EXISTS (
				SELECT 1 FROM `+claimPathSetFor("releases.id")+` path_set
				JOIN tracks claim_track ON claim_track.source_root_id = path_set.root_id AND claim_track.relative_path = path_set.relative_path AND claim_track.source_identity IS NOT NULL
				JOIN media claim_medium ON claim_medium.id = claim_track.medium_id
				WHERE path_set.relative_path <> '' AND claim_medium.release_id = target.id AND claim_track.source_status = 'present'
			)
		  )
		ORDER BY `+claimLastSeen+` DESC, releases.id LIMIT $2`, releaseID, maxClaimHints)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hints := []ClaimHint{}
	for rows.Next() {
		var hint ClaimHint
		if err := rows.Scan(&hint.ID, &hint.Title); err != nil {
			return nil, err
		}
		hints = append(hints, hint)
	}
	return hints, rows.Err()
}

// legacyClaimHintsBatch 是改前的批量提示，扫描报告的认领项也由它给出。
func legacyClaimHintsBatch(ctx context.Context, database *sql.DB, ids []string) (map[string][]ClaimHint, error) {
	hints := make(map[string][]ClaimHint, len(ids))
	for _, id := range ids {
		hints[id] = []ClaimHint{}
	}
	rows, err := database.QueryContext(ctx, `
  WITH targets AS (
   SELECT releases.id,releases.source_root_id,releases.relative_directory
   FROM `+releasesql.ReleaseSource+` WHERE releases.id=ANY($1::uuid[]) AND `+releasesql.ReleaseVisiblePredicate+`
  ), matches AS (
   SELECT target.id AS target_id,releases.id,releases.title,
    ROW_NUMBER() OVER (PARTITION BY target.id ORDER BY `+claimLastSeen+` DESC,releases.id) AS hint_rank
   FROM `+releasesql.ReleaseSource+`, targets target
   WHERE `+releaseClaimablePredicate+` AND (
    (releases.source_root_id=target.source_root_id AND releases.relative_directory=target.relative_directory)
    OR EXISTS (
     SELECT 1 FROM `+claimPathSetFor("releases.id")+` path_set
     JOIN tracks claim_track ON claim_track.source_root_id=path_set.root_id
      AND claim_track.relative_path=path_set.relative_path AND claim_track.source_identity IS NOT NULL
     JOIN media claim_medium ON claim_medium.id=claim_track.medium_id
     WHERE path_set.relative_path<>'' AND claim_medium.release_id=target.id AND claim_track.source_status='present'
    )
   )
  ) SELECT target_id::text,id::text,title FROM matches WHERE hint_rank<=$2 ORDER BY target_id,hint_rank`, ids, maxClaimHints)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var hint ClaimHint
		if err := rows.Scan(&id, &hint.ID, &hint.Title); err != nil {
			return nil, err
		}
		hints[id] = append(hints[id], hint)
	}
	return hints, rows.Err()
}

// legacyListClaims 是改前的列表：计数与取页各判断全部发行一次。
func legacyListClaims(ctx context.Context, s *Store, database *sql.DB, params ClaimListParams) (ClaimPage, error) {
	page := ClaimPage{Items: []ClaimEntry{}}
	if err := database.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+releasesql.ReleaseSource+` WHERE `+releaseClaimablePredicate).Scan(&page.Total); err != nil {
		return ClaimPage{}, err
	}
	rows, err := database.QueryContext(ctx, `SELECT `+claimEntryProjection+claimEntrySource+` WHERE `+
		releaseClaimablePredicate+` ORDER BY `+claimLastSeen+` DESC,releases.id LIMIT $1 OFFSET $2`, params.PageSize, (params.Page-1)*params.PageSize)
	if err != nil {
		return ClaimPage{}, err
	}
	defer rows.Close()
	var all []claimEntryColumns
	for rows.Next() {
		var columns claimEntryColumns
		if err := rows.Scan(columns.targets()...); err != nil {
			return ClaimPage{}, err
		}
		all = append(all, columns)
	}
	if err := rows.Err(); err != nil || len(all) == 0 {
		return page, err
	}
	rows.Close()
	ids := make([]string, 0, len(all))
	for _, c := range all {
		ids = append(ids, c.entry.Release.ID)
	}
	suggestions, err := s.claimSuggestions(ctx, ids)
	if err != nil {
		return ClaimPage{}, err
	}
	for index := range all {
		entry, err := all[index].finish(ctx, database)
		if err != nil {
			return ClaimPage{}, err
		}
		entry.Suggestions = suggestions[entry.Release.ID]
		page.Items = append(page.Items, entry)
	}
	return page, nil
}

// 语句记录里的种类。
const (
	claimSQLRevision = "修订号"
	claimSQLTargets  = "目标"
	claimSQLPaths    = "路径"
	claimSQLConfirm  = "复核"
	claimSQLWhole    = "整库判定"
	claimSQLOther    = "其他"
)

func claimStatementKind(statement string) string {
	byID := strings.Contains(statement, "releases.id=ANY($1::uuid[])")
	switch {
	case statement == claimRevisionSQL:
		return claimSQLRevision
	case strings.HasPrefix(statement, "SELECT DISTINCT old.id"):
		return claimSQLPaths
	case strings.Contains(statement, releaseClaimablePredicate) && byID:
		return claimSQLConfirm
	case strings.Contains(statement, releaseClaimablePredicate):
		return claimSQLWhole
	case strings.Contains(statement, releasesql.ReleaseVisiblePredicate) && byID:
		return claimSQLTargets
	}
	return claimSQLOther
}

// ClaimStatements 按次序记录一个连接池执行的语句种类。
type ClaimStatements struct {
	mu    sync.Mutex
	kinds []string
}

func (s *ClaimStatements) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kinds = append(s.kinds, claimStatementKind(data.SQL))
	return ctx
}

func (*ClaimStatements) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Take 返回上次以来的语句种类并清空。
func (s *ClaimStatements) Take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	kinds := s.kinds
	s.kinds = nil
	return kinds
}

// WholeLibraryChecks 返回上次以来对全部发行判断是否待认领的次数，并清空记录。
func (s *ClaimStatements) WholeLibraryChecks() int {
	count := 0
	for _, kind := range s.Take() {
		if kind == claimSQLWhole {
			count++
		}
	}
	return count
}

// OpenClaimTrace 另开一个记录语句的连接池，会话参数与 postgres.Connect 相同。
func OpenClaimTrace(t *testing.T, databaseURL string) (*sql.DB, *ClaimStatements) {
	t.Helper()
	config, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	statements := &ClaimStatements{}
	config.Tracer = statements
	config.DefaultQueryExecMode = pgx.QueryExecModeDescribeExec
	config.RuntimeParams["jit"] = "off"
	database := stdlib.OpenDB(*config)
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	return database, statements
}

func (fixture *placementFixture) tracedClaims() (*Store, *ClaimStatements) {
	fixture.t.Helper()
	database, statements := OpenClaimTrace(fixture.t, fixture.databaseURL)
	return NewStore(database).WithLifecycle(fixture.t.Context()), statements
}

// claimHoldNames 是七类人工状态，与 holdClaim 对应。
var claimHoldNames = []string{"发行修正", "同组的别的发行", "默认版本", "核对", "曲目修正", "人工对应", "不再提出"}

// holdClaim 给不可见的发行留下一类人工状态。operation 事先写好，使这一步只改动状态自己的表。
func (f *correctionFixture) holdClaim(name string, release placementRelease, track, sibling, operation string) {
	f.t.Helper()
	switch name {
	case "发行修正":
		f.exec(`INSERT INTO release_corrections(release_id,field,mode,value,operation_id) VALUES($1,'title','set',to_jsonb($2::text),$3)`,
			release.releaseID, "改过的标题 "+release.releaseID[:8], operation)
	case "同组的别的发行":
		f.exec(`UPDATE releases SET group_id=$2::uuid WHERE id=$1::uuid`, sibling, release.groupID)
	case "默认版本":
		f.exec(`UPDATE release_groups SET default_release_id=$1::uuid WHERE id=$2::uuid`, release.releaseID, release.groupID)
	case "核对":
		f.claimReview(release.releaseID, "grouping", operation)
	case "曲目修正":
		f.claimTrackCorrection(track, "title", "set", `"人工曲名"`, operation)
	case "人工对应":
		f.claimLink("release", release.releaseID, "musicbrainz", "exact", operation)
	case "不再提出":
		f.claimMarker("release", release.releaseID, "genre", "值", operation)
	default:
		f.t.Fatalf("未知的人工状态 %s", name)
	}
}

// ClaimSample 是对照用例的样本：几个可见版本，以及以各种方式对上（或对不上）它们的旧版本。
type ClaimSample struct {
	*correctionFixture
	// Targets 是可见版本，键是命中方式。
	Targets map[string]string
	// Hidden 是一个待认领的旧版本，Unknown 不存在；两者都没有提示。
	Hidden, Unknown string
	// ScanID 是把全部 Targets、Hidden 与 Unknown 记为新增的扫描。
	ScanID string
	// claimable 是全部待认领的旧版本。
	claimable []placementRelease
}

const claimSampleEpoch = `TIMESTAMPTZ '2026-06-01 12:00:00+00'`

// NewClaimSample 造出样本：两个扫描目录、同目录、同路径、七类人工状态、并入来源、没有曲目的旧版本，以及并列的观察时间。
func NewClaimSample(t *testing.T) *ClaimSample {
	t.Helper()
	f := newCorrectionFixture(t)
	sample := &ClaimSample{correctionFixture: f, Targets: map[string]string{}, Unknown: uuid.New()}
	other := uuid.New()
	f.exec(`INSERT INTO library_roots(id,path,status,revision) VALUES($1::uuid,'/other','active',1)`, other)
	place := func(release placementRelease, root, directory any) {
		f.exec(`UPDATE releases SET source_root_id=$2::uuid,relative_directory=$3 WHERE id=$1::uuid`, release.releaseID, root, directory)
	}
	track := func(release placementRelease, root, path, status string, bound bool) string {
		var identity any
		if bound {
			identity = root + ":physical:v1:" + path
		}
		f.counter++
		id := uuid.New()
		f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity,duration_seconds)
			VALUES($1::uuid,$2::uuid,$3,$4,'艺术家',1,$5::uuid,$6,$7,`+claimSampleEpoch+`,'physical',$8,100)`,
			id, release.mediumID, f.counter, "曲目 "+path, root, path, status, identity)
		return id
	}

	// 可见版本。
	for _, target := range []struct {
		name            string
		root, directory any
		trackRoot, path string
	}{
		{"目录和路径", f.rootID, "shared", f.rootID, "files/one.flac"},
		{"另一扫描目录", other, "shared", other, "files/two.flac"},
		{"只有路径", f.rootID, "elsewhere", f.rootID, "files/two.flac"},
		{"别的扫描目录里的同名路径", other, "none", other, "files/one.flac"},
		{"扫描目录的根", f.rootID, "", f.rootID, "root.flac"},
		{"没有位置", nil, nil, f.rootID, "nowhere.flac"},
		{"两个以内", f.rootID, "pair", f.rootID, "pair/new.flac"},
		{"路径只对上缺失曲目", f.rootID, "lost", f.rootID, "lost/now.flac"},
	} {
		release := f.release("新版本 " + target.name)
		place(release, target.root, target.directory)
		track(release, target.trackRoot, target.path, "present", true)
		if target.name == "路径只对上缺失曲目" {
			track(release, f.rootID, "files/three.flac", "missing", true)
		}
		sample.Targets[target.name] = release.releaseID
	}

	hold := func(name string, release placementRelease, trackID string) {
		sibling := ""
		if name == "同组的别的发行" {
			sibling = f.visibleRelease("同组 " + release.releaseID[:8]).releaseID
		}
		f.holdClaim(name, release, trackID, sibling, f.operation(release.releaseID))
	}
	seen := func(release placementRelease, hours int) {
		f.exec(`UPDATE tracks SET observed_at=`+claimSampleEpoch+`-make_interval(hours=>$2) WHERE medium_id=$1::uuid`, release.mediumID, hours)
	}
	// 七类人工状态各配四种位置。观察时间打乱次序，并且每三张并列，并列时按 ID。
	for index := range 4 * len(claimHoldNames) {
		name := claimHoldNames[index%len(claimHoldNames)]
		old := f.release(fmt.Sprintf("旧版本 %02d %s", index, name))
		var trackID string
		switch index / len(claimHoldNames) {
		case 0: // 与“目录和路径”同目录
			place(old, f.rootID, "shared")
			trackID = track(old, f.rootID, fmt.Sprintf("gone/%d.flac", index), "missing", false)
		case 1: // 另一个扫描目录里的同名目录
			place(old, other, "shared")
			trackID = track(old, other, fmt.Sprintf("gone/%d.flac", index), "missing", false)
		case 2: // 名下缺失的曲目记着路径
			trackID = track(old, f.rootID, "files/one.flac", "missing", false)
		default: // 归组依据记着路径
			trackID = track(old, f.rootID, fmt.Sprintf("gone/%d.flac", index), "missing", false)
			f.groupingConflict(old.releaseID, `["files/two.flac","files/three.flac"]`)
		}
		hold(name, old, trackID)
		seen(old, index*11%28/3)
		sample.claimable = append(sample.claimable, old)
	}
	sample.Hidden = sample.claimable[0].releaseID

	// 没有曲目：次序取归组依据的观察时间，再没有就取创建时间。
	evidenced, bare := f.release("只有归组依据"), f.release("什么线索都没有")
	f.groupingConflict(evidenced.releaseID, `["pair/old.flac"]`)
	f.exec(`UPDATE release_grouping_evidence SET observed_at=`+claimSampleEpoch+`-interval '90 minutes' WHERE release_id=$1::uuid`, evidenced.releaseID)
	f.exec(`UPDATE releases SET created_at=`+claimSampleEpoch+`-interval '30 minutes' WHERE id=$1::uuid`, bare.releaseID)
	root, nowhere := f.release("扫描目录根下的旧版本"), f.release("没有位置的旧版本")
	for release, directory := range map[placementRelease]any{evidenced: "pair", bare: "pair", root: "", nowhere: nil} {
		if directory == nil {
			place(release, nil, nil)
		} else {
			place(release, f.rootID, directory)
		}
		hold("发行修正", release, "")
		sample.claimable = append(sample.claimable, release)
	}

	// 不在集合里的：没有人工状态、并入来源、可见发行，都与“目录和路径”同目录。
	plain, merged, visible := f.release("没有人工状态"), f.release("并入来源"), f.release("可见且有修正")
	for _, release := range []placementRelease{plain, merged, visible} {
		place(release, f.rootID, "shared")
	}
	track(plain, f.rootID, "gone/plain.flac", "missing", false)
	hold("人工对应", merged, track(merged, f.rootID, "gone/merged.flac", "missing", false))
	f.exec(`INSERT INTO release_merges(source_release_id,target_release_id,operation_id) VALUES($1,$2,$3)`,
		merged.releaseID, sample.Targets["目录和路径"], f.operation(merged.releaseID))
	hold("发行修正", visible, track(visible, f.rootID, "shared/visible.flac", "present", true))

	sample.ScanID = uuid.New()
	f.exec(`INSERT INTO scan_runs(id,status,started_at,finished_at,feedback_version,progress_ppm,report_state) VALUES($1,'succeeded',NOW(),NOW(),1,1000000,'ready')`, sample.ScanID)
	f.exec(`INSERT INTO scan_reports(scan_run_id,schema_version,finalized_at,files_counted,files_total,files_processed,count_complete,files_changed,albums_added,albums_updated,albums_missing,
		tracks_added,tracks_updated,tracks_missing,diagnostics_recorded,diagnostics_may_be_truncated,missing_reconciled) VALUES($1,1,NOW(),1,1,1,true,false,1,0,0,1,0,0,0,false,true)`, sample.ScanID)
	for index, id := range sample.TargetIDs() {
		f.exec(`INSERT INTO scan_added_releases(scan_run_id,release_id,group_id_at_creation,added_at,title_at_creation,artist_at_creation)
			VALUES($1,$2,$3,NOW()-make_interval(secs=>$4),'扫描标题','扫描艺人')`, sample.ScanID, id, uuid.New(), index)
	}
	testsupport.RefreshFieldLayers(t, f.database)
	return sample
}

// TargetIDs 返回全部目标，含不可见与不存在的。
func (sample *ClaimSample) TargetIDs() []string {
	ids := []string{sample.Hidden, sample.Unknown}
	for _, name := range slices.Sorted(maps.Keys(sample.Targets)) {
		ids = append(ids, sample.Targets[name])
	}
	return ids
}

// DatabaseURL 供外部测试包另开连接池。
func (sample *ClaimSample) DatabaseURL() string { return sample.databaseURL }

// LegacyHints 按改前的查询给出批量提示。
func (sample *ClaimSample) LegacyHints(ids []string) map[string][]ClaimHint {
	sample.t.Helper()
	hints, err := legacyClaimHintsBatch(sample.t.Context(), sample.database, ids)
	if err != nil {
		sample.t.Fatal(err)
	}
	return hints
}

// ClaimFirstHint 把“目录和路径”的第一条提示认领给它，返回旧版本。
func (sample *ClaimSample) ClaimFirstHint() string {
	sample.t.Helper()
	target := placementRelease{releaseID: sample.Targets["目录和路径"]}
	source := placementRelease{releaseID: sample.LegacyHints([]string{target.releaseID})[target.releaseID][0].ID}
	(&claimScenario{fixture: sample.correctionFixture, source: source, target: target}).mustClaim(sample.t)
	return source.releaseID
}
