package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

type scaleSQL struct {
	query   string
	args    []any
	start   time.Time
	elapsed time.Duration
	err     error
}
type scaleTraceKey struct{}
type scaleCallKey struct{}
type scaleTracer struct{}

func (scaleTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if calls, ok := ctx.Value(scaleTraceKey{}).(*[]*scaleSQL); ok {
		call := &scaleSQL{query: d.SQL, args: append([]any(nil), d.Args...), start: time.Now()}
		*calls = append(*calls, call)
		return context.WithValue(ctx, scaleCallKey{}, call)
	}
	return ctx
}
func (scaleTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryEndData) {
	if call, ok := ctx.Value(scaleCallKey{}).(*scaleSQL); ok {
		call.err = d.Err
		call.elapsed = time.Since(call.start)
	}
}

type scanCounts struct{ scans, tuples int64 }

func scaleStats(t *testing.T, db *sql.DB) map[string]scanCounts {
	t.Helper()
	// 测量连接池固定一个后端；请求它在本命令结束时发布刚执行的统计。
	_, err := db.ExecContext(t.Context(), "SELECT pg_stat_force_next_flush()")
	requirePendingRefreshOK(t, err)
	rows, err := db.QueryContext(t.Context(), `SELECT relname,seq_scan,seq_tup_read FROM pg_stat_user_tables WHERE schemaname=current_schema() AND relname IN ('artists','tracks','curation_pending_items')`)
	requirePendingRefreshOK(t, err)
	defer rows.Close()
	m := map[string]scanCounts{}
	for rows.Next() {
		var name string
		var s scanCounts
		requirePendingRefreshOK(t, rows.Scan(&name, &s.scans, &s.tuples))
		m[name] = s
	}
	requirePendingRefreshOK(t, rows.Err())
	return m
}

func scaleTimeout(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "57014"
}

func checkScaleSettings(t *testing.T, db *sql.DB, wantJIT string) {
	t.Helper()
	var mem, jit string
	requirePendingRefreshOK(t, db.QueryRowContext(t.Context(), "SELECT current_setting('work_mem'),current_setting('jit')").Scan(&mem, &jit))
	if mem != "16MB" || jit != wantJIT {
		t.Fatalf("变体环境 work_mem=%s jit=%s，预期 16MB/%s", mem, jit, wantJIT)
	}
}

// UPDATE 的实际计划需要可写事务；该事务无条件回滚，普通查询只用只读事务。
func (m *scaleMeasurement) plan(ctx context.Context, call *scaleSQL, analyze, write bool) (string, error) {
	tx, err := m.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !write})
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	prefix := "EXPLAIN "
	if analyze {
		prefix = "EXPLAIN (ANALYZE, BUFFERS) "
	}
	rows, err := tx.QueryContext(ctx, prefix+call.query, call.args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return "", err
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String(), rows.Err()
}

var scaleNode = regexp.MustCompile(`rows=([0-9]+) width=[0-9]+\) \(actual time=[0-9.]+\.\.([0-9.]+) rows=([0-9.]+) loops=([0-9]+)\)`)

func (m *scaleMeasurement) planNotes(plan string) string {
	var notes []string
	var loopNode, estimateNode, scanNode string
	var mostLoops, estimateFactor, scanTime float64
	for _, line := range strings.Split(plan, "\n") {
		short := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "->"))
		if strings.Contains(short, "Sort Method: external") {
			notes = append(notes, short)
		}
		match := scaleNode.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		est, _ := strconv.ParseFloat(match[1], 64)
		ms, _ := strconv.ParseFloat(match[2], 64)
		actual, _ := strconv.ParseFloat(match[3], 64)
		loops, _ := strconv.ParseFloat(match[4], 64)
		node := strings.TrimSpace(strings.Split(short, "(cost=")[0])
		if strings.Contains(node, "Seq Scan on tracks ") || strings.HasSuffix(node, "Seq Scan on tracks") {
			m.maxTrackLoops = max(m.maxTrackLoops, int(loops))
		}
		if strings.Contains(node, "Scan") && ms*loops > scanTime {
			scanTime, scanNode = ms*loops, node
		}
		if strings.Contains(node, "Seq Scan on artists") || strings.Contains(node, " on curation_pending_items peer") || strings.Contains(node, "Seq Scan on tracks") {
			notes = append(notes, fmt.Sprintf("%s 实际 %.0f 行 × %.0f", node, actual, loops))
		}
		if loops > mostLoops {
			mostLoops, loopNode = loops, node
		}
		if factor := max((actual+1)/(est+1), (est+1)/(actual+1)); factor > estimateFactor {
			estimateFactor, estimateNode = factor, fmt.Sprintf("%s 估算 %.0f 行 / 实际 %.0f 行", node, est, actual)
		}
	}
	if scanTime > 0 {
		notes = append(notes, fmt.Sprintf("扫描节点累计时间最大 %s（含子节点，约 %.1f ms）", scanNode, scanTime))
	}
	if mostLoops > 1 {
		notes = append(notes, fmt.Sprintf("最多循环 %s × %.0f", loopNode, mostLoops))
	}
	if estimateFactor >= 2 {
		notes = append(notes, estimateNode)
	}
	if len(notes) == 0 {
		node, _, _ := strings.Cut(plan, " (cost=")
		notes = append(notes, node)
	}
	return strings.Join(notes, "；")
}

type scaleTiming struct {
	name, status string
	elapsed      time.Duration
}
type scaleHot struct {
	scale, entry string
	index        int
	elapsed      time.Duration
	notes        string
}
type scaleMeasurement struct {
	t               *testing.T
	db              *sql.DB
	details         strings.Builder
	timings         map[string][]scaleTiming
	hot             []scaleHot
	round           string
	maxTrackLoops   int
	incompletePlans int
}

// 入口计时、表统计只包围业务调用，恢复夹具与计划重放均在区间外。
func (m *scaleMeasurement) measure(name string, run func(context.Context) (string, error), restore func()) {
	t := m.t
	t.Helper()
	before := scaleStats(t, m.db)
	var calls []*scaleSQL
	ctx := context.WithValue(t.Context(), scaleTraceKey{}, &calls)
	start := time.Now()
	status, err := run(ctx)
	elapsed := time.Since(start)
	after := scaleStats(t, m.db)
	if restore != nil {
		restore()
	}
	if scaleTimeout(err) {
		status = "超时"
	} else if err != nil {
		t.Fatalf("%s：%v", name, err)
	}
	t.Logf("%s %s %s %s", m.round, name, elapsed, status)
	m.timings[m.round] = append(m.timings[m.round], scaleTiming{name, status, elapsed})
	fmt.Fprintf(&m.details, "\n### %s · %s\n\n入口耗时 %.3f ms，%s。\n\n| 表 | Δseq_scan | Δseq_tup_read |\n|---|---:|---:|\n", m.round, name, float64(elapsed.Microseconds())/1000, status)
	for _, table := range []string{"artists", "tracks", "curation_pending_items"} {
		fmt.Fprintf(&m.details, "| %s | %d | %d |\n", table, after[table].scans-before[table].scans, after[table].tuples-before[table].tuples)
	}
	for i, c := range calls {
		fmt.Fprintf(&m.details, "\n#### SQL %d · %.3f ms\n\n```sql\n%s\n```\n\n参数：", i+1, float64(c.elapsed.Microseconds())/1000, strings.TrimSpace(c.query))
		for _, arg := range c.args {
			if b, ok := arg.([]byte); ok {
				arg = string(b)
			}
			fmt.Fprintf(&m.details, " `%v`", arg)
		}
		m.details.WriteString("\n")
		switch strings.Fields(strings.ToLower(c.query))[0] {
		case "begin", "commit", "rollback":
			m.details.WriteString("\n事务控制语句无执行计划。\n")
			continue
		}
		var plan, notes string
		err := c.err
		if !scaleTimeout(err) {
			plan, err = m.plan(t.Context(), c, true, false)
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "25006" {
				estimated, e := m.plan(t.Context(), c, false, false)
				requirePendingRefreshOK(t, e)
				fmt.Fprintf(&m.details, "\nPostgreSQL 拒绝在只读事务执行该写入或加锁语句（25006）。只读估算计划：\n\n```text\n%s```\n\n实际计划在可写事务内执行并回滚。\n", estimated)
				plan, err = m.plan(t.Context(), c, true, true)
			}
		}
		if scaleTimeout(err) {
			m.details.WriteString("\n实际执行超时，以下为只读事务的估算计划。\n")
			m.incompletePlans++
			notes = "实际执行超时，缺少实际节点计数"
			plan, err = m.plan(t.Context(), c, false, false)
		}
		requirePendingRefreshOK(t, err)
		if strings.Contains("\n"+plan, "\nJIT:") {
			t.Errorf("%s %s SQL %d 出现 JIT 段", m.round, name, i+1)
		}
		if notes == "" {
			notes = m.planNotes(plan)
		}
		fmt.Fprintf(&m.details, "\n```text\n%s```\n\n%s\n", plan, notes)
		m.hot = append(m.hot, scaleHot{m.round, name, i + 1, c.elapsed, notes})
	}
}

func (m *scaleMeasurement) runRound(f scaleFixture, localBatchPeers int) {
	t := m.t
	now := time.Now()
	ctx := t.Context()
	w := curation.NewWriter(m.db, t.TempDir(), nil)
	worker := NewWorker(m.db, w, curation.NewSources(m.db), nil, nil, Options{Now: func() time.Time { return now }})
	measure := func(name string, run func(context.Context) (string, error)) { m.measure(name, run, nil) }
	measure("ReadyModelKinds", func(ctx context.Context) (string, error) {
		k, e := w.ReadyModelKinds(ctx, now, []string{"release", "artist"}, []string{})
		if e == nil && (!k["local"] || !k["verify"] || !k["rejudge"] || !k["artist_web"]) {
			t.Fatalf("夹具缺少就绪类型：%v", k)
		}
		return fmt.Sprint(k), e
	})
	for _, kind := range []string{"local", "select", "verify", "rejudge", "artist_web"} {
		measure("PeekModelKind/"+kind, func(ctx context.Context) (string, error) {
			p, e := w.PeekModelKind(curation.WithArtistWebActor(ctx, f.adminID), now, 4, kind, []string{})
			if e == nil && kind != "select" && len(p) == 0 {
				t.Fatalf("夹具没有可预览的 %s 项", kind)
			}
			return fmt.Sprintf("%d 项", len(p)), e
		})
	}
	for _, c := range []struct {
		kind string
		n    int
	}{{"local", 1}, {"verify", 721}} {
		var id string
		requirePendingRefreshOK(t, m.db.QueryRowContext(ctx, "SELECT scale_id('p',$1)", c.n).Scan(&id))
		p, err := w.PendingItem(ctx, id)
		requirePendingRefreshOK(t, err)
		m.measure("ClaimPreparedKind/"+c.kind, func(ctx context.Context) (string, error) {
			items, e := w.ClaimPreparedKind(ctx, f.conversation, now, c.kind, []curation.PendingItem{p})
			if e == nil && (len(items) != 1 || items[0].ID != id) {
				t.Fatalf("夹具中的 %s 项未能领取", c.kind)
			}
			return fmt.Sprintf("%d 项", len(items)), e
		}, func() {
			f.exec(t, `UPDATE curation_pending_items SET status=$2,updated_at=$3,evidence=$4,conversation_id=NULL,claimed_at=NULL WHERE id=$1`, id, p.Status, p.UpdatedAt, p.Evidence)
		})
	}
	measure("Progress", func(ctx context.Context) (string, error) {
		p, e := w.Progress(ctx, StoredRuleVersion, nil)
		return fmt.Sprintf("发行 %d，待处理 %d", p.Releases.Total, p.Pending.WaitingModel), e
	})
	measure("QueueProgress", func(ctx context.Context) (string, error) {
		p, e := worker.QueueProgress(ctx)
		return fmt.Sprintf("发行待办 %d，艺人资料待办 %d", p[0].Remaining, p[3].Remaining), e
	})
	m.measureReviewEntries(f, w, now)
	var artist string
	requirePendingRefreshOK(t, m.db.QueryRowContext(ctx, "SELECT scale_id('a',2)").Scan(&artist))
	measure("artistMediaPage/单艺人", func(ctx context.Context) (string, error) {
		p, e := artistMediaPage(ctx, m.db, "SELECT $1::uuid", artist)
		return fmt.Sprintf("%d 位", len(p)), e
	})
	// 调用真实清理入口，在第一页处理完、将读取下一页时停止。夹具页面均有在库署名。
	stop := errors.New("已读第一页")
	measure("closeInactiveArtistItems/首页", func(ctx context.Context) (string, error) {
		calls := 0
		e := worker.closeInactiveArtistItems(ctx, func() error {
			calls++
			if calls == 2 {
				return stop
			}
			return nil
		})
		if errors.Is(e, stop) {
			return "1 页", nil
		}
		return "", e
	})
	var bucket string
	measure("LocalAlbumTitleBuckets", func(ctx context.Context) (string, error) {
		b, e := catalog.LocalAlbumTitleBuckets(ctx, m.db, nil, "")
		if e == nil {
			if len(b) != 1 {
				t.Fatalf("合成同名专辑桶数 %d", len(b))
			}
			bucket = b[0]
		}
		return fmt.Sprintf("%d 桶", len(b)), e
	})
	if bucket == "" {
		requirePendingRefreshOK(t, m.db.QueryRowContext(ctx, "SELECT md5('合成专辑2')").Scan(&bucket))
	}
	measure("LocalAlbumCandidates", func(ctx context.Context) (string, error) {
		p, e := catalog.LocalAlbumCandidates(ctx, m.db, bucket)
		if e == nil && len(p) != 1 {
			t.Fatalf("同桶同名艺人候选组数 %d", len(p))
		}
		return fmt.Sprintf("%d 组", len(p)), e
	})
	m.measureLocalEntries(f, w, f.localBatch(t, 1001), 8, localBatchPeers)
}

func (m *scaleMeasurement) measureReviewEntries(f scaleFixture, w *curation.Writer, now time.Time) {
	t := m.t
	// model 依赖 program。这里复用 ModelStatus 计数语句的可见性 CTE 和待处理谓词。
	m.measure("ModelStatus/待处理计数", func(ctx context.Context) (string, error) {
		var waiting, busy, human, shelved int64
		err := m.db.QueryRowContext(ctx, `WITH visible AS (`+catalog.VisibleReleaseIDsSQL+`)
 SELECT count(*) FILTER (WHERE status IN ('waiting_model','waiting_route')),count(*) FILTER (WHERE status='in_progress'),
 0,count(*) FILTER (WHERE status='shelved')
 FROM curation_pending_items p WHERE p.status IN ('waiting_model','waiting_route','in_progress','shelved') AND p.artist_web_generation IS NULL AND `+curation.PendingReviewItemSQL).Scan(&waiting, &busy, &human, &shelved)
		if err == nil && (waiting == 0 || busy == 0 || human != 0 || shelved != 24) {
			t.Fatalf("模型待处理计数与夹具不符：等待 %d，在途 %d，等人工 %d，搁置 %d", waiting, busy, human, shelved)
		}
		return fmt.Sprintf("等待 %d，在途 %d，搁置 %d", waiting, busy, shelved), err
	}, nil)
	m.measure("ShelvedItems", func(ctx context.Context) (string, error) {
		raw, err := w.ShelvedItems(ctx, 1, 20)
		if err != nil {
			return "", err
		}
		var page struct {
			Items      []json.RawMessage
			Pagination struct{ Total int }
		}
		requirePendingRefreshOK(t, json.Unmarshal(raw, &page))
		if len(page.Items) != 20 || page.Pagination.Total != 24 {
			t.Fatalf("搁置列表与夹具不符：%d/%d", len(page.Items), page.Pagination.Total)
		}
		return fmt.Sprintf("%d/%d 项", len(page.Items), page.Pagination.Total), nil
	}, nil)
	var busyID, targetID string
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT id::text,target_id::text FROM curation_pending_items
		WHERE id=scale_id('p',32) AND status='in_progress' AND conversation_id=$1`, f.otherConversation).Scan(&busyID, &targetID))
	m.measure("ConflictingModelItems", func(ctx context.Context) (string, error) {
		ids, err := w.ConflictingModelItems(ctx, []string{"release/" + targetID}, now)
		if err == nil && !slices.Contains(ids, busyID) {
			t.Fatal("冲突键没有命中另一会话的在途项")
		}
		return fmt.Sprintf("%d 项，含另一会话在途项", len(ids)), err
	}, nil)
	m.measure("ReadArtistCandidateQueue/identity", func(ctx context.Context) (string, error) {
		p, err := governance.ReadArtistCandidateQueue(ctx, m.db, "identity", false, 1, 50)
		if err == nil && p.Pagination.Total != 32 {
			t.Fatalf("身份候选队列与夹具不符：%d 项", p.Pagination.Total)
		}
		return fmt.Sprintf("%d 项", p.Pagination.Total), err
	}, nil)
}

func (m *scaleMeasurement) measureLocalEntries(f scaleFixture, w *curation.Writer, batch []string, wantSingle, wantBatch int) {
	t := m.t
	requirePendingRefreshOK(t, curation.EnsureLocalScopeKeyVersion(t.Context(), f.db))
	for {
		count, err := curation.RefreshLocalScopeKeyPage(t.Context(), f.db)
		requirePendingRefreshOK(t, err)
		if count == 0 {
			break
		}
	}
	var dirty int
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM local_scope_dirty`).Scan(&dirty))
	if dirty != 0 {
		t.Fatalf("测量前仍有 %d 张脏发行", dirty)
	}
	postgrestest.AnalyzeSchema(t, t.Context(), f.db)
	peers, batchPeers := f.directoryCandidates(t, batch[:1]), f.directoryCandidates(t, batch)
	if peers != wantSingle || batchPeers != wantBatch {
		t.Fatalf("目录候选数为 %d/%d，预期 %d/%d", peers, batchPeers, wantSingle, wantBatch)
	}
	input, run := f.prepareLocalSubmission(t, batch[0])
	m.measure("SubmitLocal/范围读取", func(ctx context.Context) (string, error) {
		// 空决定在读取和稳定性检查完成后由 SubmitLocal 拒绝。
		err := w.SubmitLocal(curation.WithModelRun(ctx, &run), input)
		var failure *operations.Failure
		if errors.As(err, &failure) && failure.Code == "invalid_input" {
			return fmt.Sprintf("1 张输入，目录边界 %d 张候选", peers), nil
		}
		if err == nil {
			t.Fatal("本地整理读取后未拒绝空决定")
		}
		return "", err
	}, nil)
	f.exec(t, "DELETE FROM curation_pending_items WHERE id=$1", input.ItemID)
	m.measure("ProjectLocalItems/单批", func(ctx context.Context) (string, error) {
		tx, err := m.db.BeginTx(ctx, nil)
		if err != nil {
			return "", err
		}
		defer tx.Rollback()
		err = curation.ProjectLocalItems(ctx, tx, batch, nil)
		return fmt.Sprintf("%d 张输入，目录边界 %d 张候选", len(batch), batchPeers), err
	}, nil)
}

func TestPostgreSQLCurationScaleExplain(t *testing.T) {
	if os.Getenv("ROOMUSIC_CURATION_EXPLAIN") != "1" {
		t.Skip("设置 ROOMUSIC_CURATION_EXPLAIN=1 运行规模诊断")
	}
	output := os.Getenv("ROOMUSIC_CURATION_EXPLAIN_OUTPUT")
	if !filepath.IsAbs(output) {
		t.Fatal("ROOMUSIC_CURATION_EXPLAIN_OUTPUT 需要绝对路径")
	}
	scoped := postgrestest.NewSchema(t, "curation_scale_")
	db, err := postgres.Open(t.Context(), scoped)
	requirePendingRefreshOK(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	f := seedCurationScale(t, db)
	kinds := f.checkShape(t)
	// 从已由 postgres.Open 建立的物理连接复制配置，保留应用会话设置，再挂实际 SQL 捕获器。
	conn, err := db.Conn(t.Context())
	requirePendingRefreshOK(t, err)
	var config *pgx.ConnConfig
	err = conn.Raw(func(raw any) error { config = raw.(*stdlib.Conn).Conn().Config().Copy(); return nil })
	requirePendingRefreshOK(t, conn.Close())
	requirePendingRefreshOK(t, err)
	config.Tracer = scaleTracer{}
	config.RuntimeParams["statement_timeout"] = "90s"
	traced := stdlib.OpenDB(*config)
	defer traced.Close()
	traced.SetMaxOpenConns(1)
	m := scaleMeasurement{t: t, db: traced, timings: map[string][]scaleTiming{}}
	var report strings.Builder
	report.WriteString("# 自动整理规模诊断\n\n## 环境与方法\n\n")
	var environment string
	requirePendingRefreshOK(t, db.QueryRowContext(t.Context(), `SELECT version()||'；work_mem='||current_setting('work_mem')||'；shared_buffers='||current_setting('shared_buffers')||'；jit='||current_setting('jit')`).Scan(&environment))
	fmt.Fprintf(&report, "%s。独立测试库与 schema。24,000 艺人（480 条重定向，12 条两跳链），6,500 发行、6,500 介质、98,500 曲目（4,925 missing）、105,000 条有效署名。发行与艺人工作状态各 6,500、24,000 行。976 条待办含 %s。720 条本地项分布在 90 个目录，每目录 8 项，其中 22 条由另一会话领取、22 条将来可领。24 条艺人核对已搁置，另有 8 条待人工处理的艺人身份例外。\n\n", environment, kinds)
	report.WriteString("实际入口顺序运行一次，随后用 pgx 捕获的 SQL 和参数逐条重放，不清缓存。每条业务语句及计划限时 90 秒。两个进度入口独立计时，QueueProgress 使用空外部源注册表。表统计只计入口本身。select 夹具保留 16 条识别项，当前 modelQueueFromSQL 显式排除这两种 kind。\n\n全库巡检从 Worker.refreshChanged → refreshQueueProjection → Writer.ReconcileLocalAlbumGroups → catalog.LocalAlbumTitleBuckets 找跨入口同名桶，再由 reconcileLocalAlbumBucket → catalog.LocalAlbumCandidates 查 release_groups、发行、在库曲目。启动、投影标记变化及默认 6 小时巡检触发；单发行更新也会核对该发行的桶。DiscoverReleaseMerges 则由版本识别结果触发。缺少远端 SQL 原文，以上为本地调度路径定位。\n")
	report.WriteString("\nModelStatus 计时为待处理计数语句。SubmitLocal 计时包含读取领取项、计算范围、检查成员稳定性及回绝空决定。ProjectLocalItems 在单批事务内完成投影后回滚。确认本地分组键脏队列清空后更新查询统计。候选计数与领取项准备在入口计时和计划重放前执行，相关数据已预热。\n")
	for _, kib := range []int{370, 3} {
		physical, logical, total := f.evidenceRound(t, kib)
		m.round = fmt.Sprintf("%d KiB", kib)
		fmt.Fprintf(&report, "\n- %s：平均 evidence 文本 %d B，平均 pg_column_size %d B，待办表 pg_total_relation_size %d B（%.2f MiB）。\n", m.round, logical, physical, total, float64(total)/(1<<20))
		f.exec(t, "SELECT pg_stat_force_next_flush()")
		m.runRound(f, 56)
	}
	report.WriteString("\n## 入口耗时\n\n| 入口 | 370 KiB (ms) | 3 KiB (ms) |\n|---|---:|---:|\n")
	for i, a := range m.timings["370 KiB"] {
		b := m.timings["3 KiB"][i]
		fmt.Fprintf(&report, "| %s | %.3f · %s | %.3f · %s |\n", a.name, a.elapsed.Seconds()*1000, a.status, b.elapsed.Seconds()*1000, b.status)
	}
	report.WriteString(m.details.String())
	report.WriteString("\n## 结论\n\n同一批 976 项下，以下为 370 KiB / 3 KiB 的入口耗时比。目录同伴的访问次数可由计划中的 peer 扫描与 loops 核对；固定项数的两轮只改变快照大小，不能从耗时比外推项数的增长阶。\n")
	for i, a := range m.timings["370 KiB"] {
		if a.name == "ReadyModelKinds" || a.name == "PeekModelKind/local" || a.name == "Progress" || a.name == "QueueProgress" {
			b := m.timings["3 KiB"][i]
			if a.status != "超时" && b.status != "超时" {
				fmt.Fprintf(&report, "\n- %s：%.2f 倍。\n", a.name, float64(a.elapsed)/float64(b.elapsed))
			}
		}
	}
	report.WriteString("\n按实际入口的 SQL 耗时排序，两轮各列最慢三条。节点来自紧随其后的同参数重放，每次执行的缓存状态可能不同。\n")
	sort.SliceStable(m.hot, func(i, j int) bool { return m.hot[i].elapsed > m.hot[j].elapsed })
	for _, round := range []string{"370 KiB", "3 KiB"} {
		n := 0
		for _, h := range m.hot {
			if h.scale == round && n < 3 {
				fmt.Fprintf(&report, "\n- %s %s SQL %d，%.3f ms。%s。\n", round, h.entry, h.index, h.elapsed.Seconds()*1000, h.notes)
				n++
			}
		}
	}
	runScaleDistribution(t, &report, f, config)
	runScaleFlatDirectories(t, &report, f, traced)
	requirePendingRefreshOK(t, os.WriteFile(output, []byte(report.String()), 0600))
}

func runScaleFlatDirectories(t *testing.T, report *strings.Builder, f scaleFixture, db *sql.DB) {
	t.Helper()
	f.seedFlatDirectories(t)
	m := scaleMeasurement{t: t, db: db, timings: map[string][]scaleTiming{}}
	w := curation.NewWriter(db, t.TempDir(), nil)
	const flat, artists, large = "370 KiB · 平铺 3000 张", "370 KiB · 按艺人", "370 KiB · 平铺 10000 张"
	batch := f.localBatch(t, 1001)
	m.round = flat
	m.measureLocalEntries(f, w, batch, 3000, 3000)
	m.round = artists
	m.measureLocalEntries(f, w, f.localBatch(t, 3001), 5, 50)
	f.expandFlatDirectories(t)
	m.round = large
	m.measureLocalEntries(f, w, batch, 10000, 10000)
	report.WriteString("\n## 变体：平铺目录\n\n沿用真实分布轮的 370 KiB 证据和同一个曲库根，清除 podcast 和 audiobook 排除标签。下载目录下平铺 3,000 张专辑，其余 3,500 张按艺人分目录，每个艺人目录 5 张专辑。完成两种布局的测量后，再向下载目录新增 7,000 张专辑（每张 15 轨），用原来的种子和批次复测。每种布局读取一个领取项并投影一批 50 张发行。平铺批来自同一父目录，按艺人批来自 10 个父目录。候选数是夹具目录边界内的发行数。\n")
	report.WriteString("\n| 入口 | 平铺 3,000 张 (ms) | 按艺人 (ms) | 平铺 10,000 张 (ms) |\n|---|---:|---:|---:|\n")
	for i, a := range m.timings[flat] {
		b, c := m.timings[artists][i], m.timings[large][i]
		fmt.Fprintf(report, "| %s | %.3f · %s | %.3f · %s | %.3f · %s |\n", a.name, a.elapsed.Seconds()*1000, a.status, b.elapsed.Seconds()*1000, b.status, c.elapsed.Seconds()*1000, c.status)
	}
	report.WriteString(m.details.String())
}

func runScaleDistribution(t *testing.T, report *strings.Builder, f scaleFixture, config *pgx.ConnConfig) {
	t.Helper()
	report.WriteString("\n## 变体：真实分布\n\n")
	report.WriteString(f.seedDistribution(t))
	physical, logical, total := f.evidenceRound(t, 370)
	fmt.Fprintf(report, "平均 evidence 文本 %d B、pg_column_size %d B，待办表 pg_total_relation_size %d B（%.2f MiB）。重新 ANALYZE 后串行测量，work_mem=16MB，使用应用连接设置 jit=off，逐条核查实际计划的 JIT 段。\n", logical, physical, total, float64(total)/(1<<20))
	f.exec(t, "SELECT pg_stat_force_next_flush()")
	c := config.Copy()
	c.RuntimeParams["work_mem"] = "16MB"
	db := stdlib.OpenDB(*c)
	defer db.Close()
	db.SetMaxOpenConns(1)
	checkScaleSettings(t, db, "off")
	const round = "370 KiB · 真实分布"
	m := scaleMeasurement{t: t, db: db, round: round, timings: map[string][]scaleTiming{}}
	m.runRound(f, 55)
	report.WriteString("\n| 入口 | jit off (ms) |\n|---|---:|\n")
	for _, p := range m.timings[round] {
		fmt.Fprintf(report, "| %s | %.3f · %s |\n", p.name, p.elapsed.Seconds()*1000, p.status)
	}
	report.WriteString(m.details.String())
	report.WriteString("\n### 变体结论\n\n")
	fmt.Fprintf(report, "在得到实际计划的语句中，单个 tracks 顺序扫描节点最多执行 %d 次（夹具共 6,500 张发行）。有 %d 条语句只得到超时后的估算计划。\n", m.maxTrackLoops, m.incompletePlans)
	sort.SliceStable(m.hot, func(i, j int) bool { return m.hot[i].elapsed > m.hot[j].elapsed })
	n := 0
	for _, h := range m.hot {
		if h.scale == round {
			fmt.Fprintf(report, "\n- %s SQL %d，%.3f ms。%s。\n", h.entry, h.index, h.elapsed.Seconds()*1000, h.notes)
			n++
			if n == 3 {
				break
			}
		}
	}
}
