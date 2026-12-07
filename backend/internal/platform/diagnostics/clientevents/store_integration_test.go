package clientevents

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

func TestPostgreSQLClientDiagnosticQuotaAndRetention(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "client_events_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(query string, want int) {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("%s = %d，期望 %d", query, n, want)
		}
	}
	const user = "10000000-0000-4000-8000-000000000001"
	exec("INSERT INTO users(id,username,password_hash,role) VALUES ($1,'quota','synthetic','user')", user)
	build, ua := "index-new.js", "synthetic"
	now := time.Now().UTC()
	page := Page{PageID: testPage, StartedAt: now, FrontendBuild: &build, UserAgent: &ua, Origin: "https://roomusic.test", Environment: json.RawMessage(`{"url":"/library"}`)}
	svc := New(db, slog.Default())
	record := func(n int) {
		t.Helper()
		events := make([]Event, n)
		for i := range events {
			events[i] = Event{OccurredAt: now, Kind: "action", Route: "/library", Data: json.RawMessage(`{"name":"合成操作"}`)}
		}
		if err := svc.Record(ctx, user, true, Batch{Page: page, Events: events}); err != nil {
			t.Fatal(err)
		}
	}
	for range 14 {
		record(200)
	}
	record(199)
	page.PageID = "page-0000000000000002"
	record(2)
	record(3)
	count("SELECT count(*) FROM client_diagnostic_events WHERE kind='action' AND data->>'name'='合成操作'", 2999)
	count("SELECT (data->>'count')::int FROM client_diagnostic_events WHERE kind='dropped'", 5)
	record(1)
	count("SELECT count(*) FROM client_diagnostic_events WHERE kind='action'", 3000)
	record(1)
	count("SELECT (data->>'count')::int FROM client_diagnostic_events WHERE kind='dropped'", 6)
	exec("UPDATE client_diagnostic_events SET received_at=now()-interval '11 minutes' WHERE page_id=$1", testPage)
	record(2)
	count("SELECT count(*) FROM client_diagnostic_events WHERE kind='action'", 3002)

	exec("UPDATE client_diagnostic_events SET occurred_at=now()-interval '31 days' WHERE page_id=$1", testPage)
	exec("UPDATE client_diagnostic_pages SET last_seen_at=now()-interval '31 days' WHERE page_id=$1", testPage)
	exec(`INSERT INTO client_diagnostic_probes(id,page_id,page_user_id,requested_by,checks,status,requested_at,completed_at)
 VALUES(gen_random_uuid(),$1,$2,$2,ARRAY['page'],'completed',now()-interval '31 days',now()-interval '31 days'),
 (gen_random_uuid(),$1,$2,$2,ARRAY['page'],'completed',now()-interval '29 days',now()-interval '29 days')`, testPage, user)
	if err := svc.Cleanup(ctx, now); err != nil {
		t.Fatal(err)
	}
	count("SELECT count(*) FROM client_diagnostic_pages", 1)
	count("SELECT count(*) FROM client_diagnostic_events", 4)
	count("SELECT count(*) FROM client_diagnostic_probes WHERE requested_at>now()-interval '30 days'", 1)
	count("SELECT count(*) FROM client_diagnostic_probes", 1)
}

func TestPostgreSQLClientDiagnosticTimeout(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "client_timeout_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const owner = "10000000-0000-4000-8000-000000000002"
	const admin = "10000000-0000-4000-8000-000000000001"
	if _, err = db.ExecContext(ctx, "INSERT INTO users(id,username,password_hash,role) VALUES ($1,'member','synthetic','user'), ($2,'admin','synthetic','admin')", owner, admin); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO client_diagnostic_pages(page_id,user_id,started_at,last_seen_at,frontend_build,backend_version,user_agent,origin,origin_trusted,environment)
  VALUES ($1,$2,now(),now(),'index-test.js','test','synthetic','https://roomusic.test',true,'{}')`, testPage, owner); err != nil {
		t.Fatal(err)
	}
	pages := NewPages(db, "index-test.js")
	commands, disconnect := pages.Connect(owner, testPage)
	defer disconnect()
	// 数据库与连接在外部建立。只有等待页面回复的计时器使用虚拟时间。
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		_, err := pages.Probe(context.Background(), ProbeRequest{PageID: testPage, RequestedBy: admin, Checks: []string{"page"}})
		if !errors.Is(err, ErrProbeTimeout) || time.Since(start) != 20*time.Second {
			t.Fatalf("等待 %v，返回 %v", time.Since(start), err)
		}
	})
	select {
	case <-commands:
	default:
		t.Fatal("在线页面没有收到指令")
	}
	var status string
	var completed bool
	if err := db.QueryRowContext(ctx, "SELECT status, completed_at IS NOT NULL FROM client_diagnostic_probes WHERE page_id=$1 AND requested_by=$2", testPage, admin).Scan(&status, &completed); err != nil {
		t.Fatal(err)
	}
	if status != "timeout" || !completed {
		t.Errorf("审计状态=%s，已结束=%v", status, completed)
	}
}
