package model

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
)

type curationRuleEstimateLauncher struct {
	Launcher
	size int64
}

type candidateBudgetLauncher struct{ Launcher }

func (candidateBudgetLauncher) Estimate(_ context.Context, params RunParams) (int64, error) {
	var candidates []program.Candidate
	err := json.Unmarshal(params.Items[0].Candidates, &candidates)
	return int64(len(candidates)), err
}

func TestCurationModelRulesTrimLegacyCandidates(t *testing.T) {
	item := curation.PendingItem{
		ID: "合成旧识别", Kind: "release_match",
		Evidence: json.RawMessage(`{"authenticity":{},"release_group_match":"","test_note":"原始备注"}`),
		Candidates: json.RawMessage(`[{"external_id":"低分","score":10},{"external_id":"高分一","score":90},
			{"external_id":"高分二","score":90},{"external_id":"中分","score":70}]`),
		Conflicts: json.RawMessage(`["search_only"]`),
	}
	work := &modelWork{budget: 3, items: []curation.PendingItem{item}}
	s := &Scheduler{launcher: candidateBudgetLauncher{}}
	got, err := s.prepareBatch(t.Context(), work)
	if err != nil || len(got) != 1 || got[0].ID != item.ID {
		t.Fatalf("旧识别项候选裁剪结果 %+v，错误 %v", got, err)
	}
	var candidates []program.Candidate
	if err := json.Unmarshal(got[0].Candidates, &candidates); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range candidates {
		ids = append(ids, c.ExternalID)
	}
	if !slices.Equal(ids, []string{"高分一", "高分二", "中分"}) || string(got[0].Evidence) != string(item.Evidence) ||
		string(got[0].Conflicts) != string(item.Conflicts) || string(work.items[0].Candidates) != string(item.Candidates) {
		t.Fatalf("应保留三个最高分候选、同分原次序与本地依据：%+v", got[0])
	}
}

func (l curationRuleEstimateLauncher) Estimate(_ context.Context, p RunParams) (int64, error) {
	return l.size, nil
}

func TestCurationModelRulesBatchBudgetBoundary(t *testing.T) {
	items := []curation.PendingItem{{ID: "合成甲", Kind: "release_match"}, {ID: "合成乙", Kind: "release_match"}}
	const budget = 32000
	for _, tc := range []struct {
		name string
		size int64
		fits bool
	}{
		{"刚好可发", budget, true},
		{"多一需拆", budget + 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Scheduler{launcher: curationRuleEstimateLauncher{size: tc.size}}
			got, err := s.batchFits(t.Context(), &modelWork{budget: budget}, items)
			if err != nil || got != tc.fits {
				t.Fatalf("请求估算 %d、预算 %d，期望可发=%t，实际 %t，错误 %v", tc.size, budget, tc.fits, got, err)
			}
		})
	}
}

func TestCurationModelRulesReadyKindOrder(t *testing.T) {
	ready := []TaskKind{Rejudge, DescriptionModel, Correction, VerifyEvidence, SelectCandidate, localQueue}
	for _, want := range []TaskKind{localQueue, SelectCandidate, VerifyEvidence, Correction, DescriptionModel, Rejudge} {
		queue := QueueOrder{Ready: func(_ context.Context, kind TaskKind, _ time.Time) (bool, error) {
			return slices.Contains(ready, kind), nil
		}}
		got, err := queue.NextModelKind(t.Context(), time.Time{})
		if err != nil || got != want {
			t.Fatalf("就绪 %v，期望先派 %s，实际 %s，错误 %v", ready, want, got, err)
		}
		ready = slices.DeleteFunc(ready, func(kind TaskKind) bool { return kind == got })
	}
}

func TestCurationModelRulesFirstMessageLocalEvidence(t *testing.T) {
	item := curation.PendingItem{
		ID: "synthetic-id", Kind: "release_match",
		Evidence:   json.RawMessage(`{"title":"中日한\"","directory":"盘一","comment":"注释","tracks":[{"position":1,"length_ms":123456}]}`),
		Candidates: json.RawMessage(`[{"external_id":"保留候选"}]`),
		Conflicts:  json.RawMessage(`["合成冲突"]`),
	}
	// 用已裁过的发出副本验证本地字段及冲突仍原样进入请求。
	message, err := firstMessage([]curation.PendingItem{item})
	if err != nil {
		t.Fatal(err)
	}
	_, content, _ := strings.Cut(message, "\n")
	content, _, _ = strings.Cut(content, "\n")
	var sent []struct {
		Evidence, Candidates, Conflicts json.RawMessage
	}
	if err := json.Unmarshal([]byte(content), &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || string(sent[0].Evidence) != string(item.Evidence) ||
		string(sent[0].Candidates) != string(item.Candidates) || string(sent[0].Conflicts) != string(item.Conflicts) {
		t.Fatalf("本地信息、冲突和候选应原样进入请求，实际 %s", content)
	}
}

func TestCorrectionBatchLogsUsage(t *testing.T) {
	items := []curation.FillItem{{ID: "synthetic-first"}, {ID: "synthetic-second"}}
	for _, tc := range []struct {
		name  string
		reply CorrectionReply
	}{
		{"two_calls", CorrectionReply{Calls: 2, Input: 40, Output: 10, Cached: 18, CacheWrite: 7}},
		{"missing_cache_usage", CorrectionReply{Calls: 2, Input: 40, Output: 10}},
		{"unsent", CorrectionReply{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			db := sql.OpenDB(correctionUsageDB{})
			t.Cleanup(func() { _ = db.Close() })
			writer := curation.NewWriter(db, "", logger)
			reply := tc.reply
			reply.Rows = []CorrectionRow{{Error: "missing_row"}, {Error: "missing_row"}}
			launcher := correctionUsageLauncher{reply: reply}
			s := NewScheduler(db, writer, curation.NewSources(db), launcher, logger, Options{})
			work := &modelWork{actor: "synthetic-admin", config: "synthetic-config", model: "synthetic-model"}
			if err := s.correctionBatch(t.Context(), work, "synthetic-run", "synthetic-batch", items); err != nil {
				t.Fatalf("处理修正批次失败：%v", err)
			}
			if tc.reply.Calls == 0 {
				if logs.Len() != 0 {
					t.Errorf("没有发出请求时产生了日志：%s", &logs)
				}
				return
			}

			var record map[string]json.RawMessage
			if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
				t.Fatalf("期望一条结构化日志，实际 %q，解析错误 %v", &logs, err)
			}
			if string(record["event"]) != `"curation.correction.usage"` || string(record["level"]) != `"INFO"` {
				t.Errorf("修正用量日志的事件或级别错误：%s", &logs)
			}
			for key, want := range map[string]int64{
				"calls": int64(tc.reply.Calls), "items": int64(len(items)),
				"input_tokens": tc.reply.Input, "output_tokens": tc.reply.Output,
				"cached_input_tokens": tc.reply.Cached, "cache_write_tokens": tc.reply.CacheWrite,
			} {
				if got := string(record[key]); got != strconv.FormatInt(want, 10) {
					t.Errorf("日志 %s = %q，期望 %d", key, got, want)
				}
			}
		})
	}
}

type correctionUsageLauncher struct {
	Launcher
	reply CorrectionReply
}

func (correctionUsageLauncher) OnSettingsChanged(func()) {}

func (correctionUsageLauncher) Availability(context.Context, string, string) (Configuration, error) {
	return Configuration{Key: "synthetic-config", Model: "synthetic-model"}, nil
}

func (l correctionUsageLauncher) CorrectionText(context.Context, string, string, int64, int64, func(int64) int64, []curation.FillItem) (CorrectionReply, error) {
	return l.reply, nil
}

// 提供批次启动所需的合成设置及额度，允许记录日用量。
type correctionUsageDB struct{}

func (d correctionUsageDB) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d correctionUsageDB) Driver() driver.Driver                        { return d }
func (d correctionUsageDB) Open(string) (driver.Conn, error)             { return d, nil }
func (d correctionUsageDB) Close() error                                 { return nil }
func (d correctionUsageDB) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (d correctionUsageDB) Begin() (driver.Tx, error)                    { return d, nil }
func (d correctionUsageDB) Rollback() error                              { return nil }
func (d correctionUsageDB) Commit() error                                { return nil }

func (d correctionUsageDB) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	var values []driver.Value
	switch {
	case strings.Contains(query, "FROM curation_settings"):
		values = []driver.Value{false, true, "synthetic-admin", nil, "synthetic-model", nil, int64(30_000), nil, int64(1), true, false, true, false, false, false, time.Time{}}
	case strings.HasPrefix(query, "SELECT username FROM users"):
		values = []driver.Value{"synthetic-admin"}
	case strings.HasPrefix(query, "SELECT EXISTS (SELECT 1 FROM users"):
		values = []driver.Value{true}
	case strings.Contains(query, "FROM curation_model_usage"):
		values = []driver.Value{int64(0), int64(0), int64(0), int64(0)}
	case strings.HasPrefix(query, "SELECT config_key,model_key"):
		values = []driver.Value{"synthetic-config", "", nil, nil, nil, nil, nil, false}
	case strings.HasPrefix(query, "SELECT correction_pause IS NOT NULL"):
		values = []driver.Value{false}
	default:
		return nil, fmt.Errorf("意外的修正批次查询：%s", query)
	}
	return &correctionUsageRow{values: values}, nil
}

func (d correctionUsageDB) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	switch {
	case strings.HasPrefix(query, "INSERT INTO curation_model_usage"),
		strings.HasPrefix(query, "UPDATE curation_correction_scopes SET run_id=NULL"):
		return driver.RowsAffected(1), nil
	default:
		return nil, fmt.Errorf("意外的修正批次写入：%s", query)
	}
}

type correctionUsageRow struct{ values []driver.Value }

func (r *correctionUsageRow) Columns() []string { return make([]string, len(r.values)) }
func (r *correctionUsageRow) Close() error      { return nil }
func (r *correctionUsageRow) Next(dest []driver.Value) error {
	if r.values == nil {
		return io.EOF
	}
	copy(dest, r.values)
	r.values = nil
	return nil
}
