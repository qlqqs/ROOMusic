package main

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/app"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

func TestPostgreSQLServerRoutesWithoutFrontend(t *testing.T) {
	db, err := openDatabase(t.Context(), postgrestest.NewSchema(t, "missing_frontend_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	life, cancel := context.WithCancel(t.Context())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	application := app.New(life, config.Server{DataDirectory: t.TempDir()}, db, nil, logger)
	t.Cleanup(func() {
		cancel()
		ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		for _, wait := range []func(context.Context) error{application.WaitForScanScheduler, application.WaitForScans, application.WaitForCurationProgram, application.WaitForCatalogMaintenance, application.WaitForZones} {
			if err := wait(ctx); err != nil {
				t.Error(err)
			}
		}
	})
	handler := serverHandler(application, nil, logger)
	for _, tc := range []struct {
		path   string
		status int
		body   string
	}{
		{"/", http.StatusServiceUnavailable, "前端未构建"},
		{"/healthz", http.StatusOK, `"status":"ok"`},
		{"/readyz", http.StatusOK, `"status":"ready"`},
		{"/api/v1/setup/status", http.StatusOK, `"setup_required":true`},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if response.Code != tc.status || !strings.Contains(response.Body.String(), tc.body) {
			t.Errorf("GET %s：HTTP %d，正文 %s", tc.path, response.Code, response.Body)
		}
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/rest/ping.view", nil))
	var ping protocol.Response
	if err := xml.Unmarshal(response.Body.Bytes(), &ping); err != nil || response.Code != http.StatusOK ||
		ping.Status != "failed" || ping.Error == nil || ping.Error.Code != protocol.MissingParameter {
		t.Fatalf("缺少参数的 ping 应返回 Subsonic 错误 10，实际 HTTP %d：%s", response.Code, response.Body)
	}
}

func TestPostgreSQLMigrationRollbackOpenDatabaseRefusalIsNotReady(t *testing.T) {
	address := postgrestest.NewSchema(t, "migration_open_refusal_")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := postgres.Open(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	latest, err := postgres.LatestMigrationVersion()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES($1)`, latest+1); err != nil {
		t.Fatal(err)
	}
	opened, err := openDatabase(ctx, address)
	if opened != nil {
		opened.Close()
		t.Fatal("降级拒绝不能返回连接")
	}
	var ahead *postgres.SchemaAheadError
	if !errors.As(err, &ahead) || ahead.Reason != "missing_rollback" {
		t.Fatalf("openDatabase 未保留拒绝分类：%v", err)
	}
	handler := app.Degraded(frontendSub(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, path := range []string{"/readyz", "/api/v1/system/version"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusServiceUnavailable {
			t.Errorf("%s 应503，得到%d", path, recorder.Code)
		}
	}
	var maximum int64
	if err := db.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&maximum); err != nil || maximum != latest+1 {
		t.Fatalf("拒绝修改了历史：%d %v", maximum, err)
	}
}
