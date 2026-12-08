package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

const (
	backupSystemPath   = "/api/v1/system/backups"
	systemRestoreFile  = "roomusic-20261105-120000-manual.dump"
	systemRestoreRoute = backupSystemPath + "/" + systemRestoreFile + "/restore"
)

var systemArchiveTime = time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)

type systemRestoreRunner struct{ latest int64 }

func (r systemRestoreRunner) Run(_ context.Context, c backup.Command) error {
	data, err := io.ReadAll(c.Stdin)
	if err != nil {
		return err
	}
	version := int64(1)
	switch string(data) {
	case "PGDMP-roomusic":
	case "PGDMP-newer-roomusic":
		version = r.latest + 1
	default:
		return errors.New("测试归档无效")
	}
	if c.Args[0] == "--list" {
		_, err = fmt.Fprintf(c.Stdout, "; Archive created at %s UTC\n", systemArchiveTime.Format("2006-01-02 15:04:05"))
		return err
	}
	if c.Args[0] != "--data-only" {
		return fmt.Errorf("未配置测试归档操作 %v", c.Args)
	}
	_, err = fmt.Fprintf(c.Stdout, "COPY public.schema_migrations (version) FROM stdin;\n%d\n\\.\n", version)
	return err
}

type uncompressedSystemDump struct{}

func (uncompressedSystemDump) Run(ctx context.Context, cmd backup.Command) error {
	if filepath.Base(cmd.Path) == "pg_dump" && cmd.Args[0] == "--format=custom" {
		cmd.Args = append([]string{"--compress=0"}, cmd.Args...)
	}
	return (backup.ExecRunner{}).Run(ctx, cmd)
}

func newSystemRestoreApplication(t *testing.T, settings config.Backup, runner backup.Runner, restart func()) (*integrationTestApplication, *backup.Service) {
	t.Helper()
	service := backup.NewService(settings, nil, backup.WithClock(func() time.Time { return systemTestNow }), backup.WithRunner(runner))
	return newIntegrationTestApplication(t, WithBackups(service), WithBackupRestart(restart)), service
}

func syntheticSystemRestoreSettings(dir string) config.Backup {
	return config.Backup{Directory: dir, DatabaseURL: "postgres://localhost/synthetic", Location: time.UTC, KeepDays: 14, Hour: 3}
}

func systemBackupUploadRequest(application *integrationTestApplication, method, path string, body io.Reader, user *integrationTestUser, headers map[string]string) *http.Request {
	req := httptest.NewRequest(method, path, body)
	req.Host = "roomusic.test"
	req.Header.Set("Origin", application.origin)
	req.Header.Set("X-Request-ID", sampleRequestID)
	if user != nil {
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: user.token})
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	return req
}

func systemBackupChunk(app *integrationTestApplication, path string, offset int, body io.Reader, user *integrationTestUser) *httptest.ResponseRecorder {
	req := systemBackupUploadRequest(app, http.MethodPut, fmt.Sprintf("%s?offset=%d", path, offset), body, user, map[string]string{"Content-Type": "application/octet-stream"})
	response := httptest.NewRecorder()
	app.handler.ServeHTTP(response, req)
	return response
}

func TestPostgreSQLSystemBackupUploadArchive(t *testing.T) {
	archiveURL := postgrestest.NewDatabase(t, "web_upload_archive_")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	source, err := postgres.Connect(ctx, archiveURL)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, err := source.ExecContext(ctx, `
		CREATE TABLE public.schema_migrations(version bigint PRIMARY KEY);
		INSERT INTO public.schema_migrations VALUES(1);
		CREATE TABLE public.upload_probe(content text);
		INSERT INTO public.upload_probe SELECT repeat('合成', 350000) FROM generate_series(1, 17);
	`); err != nil {
		t.Fatal(err)
	}
	settings := config.Backup{Directory: t.TempDir(), DatabaseURL: archiveURL, Location: time.UTC, PGBinDirectory: os.Getenv("ROOMUSIC_TEST_PG_BIN_DIR")}
	if settings.PGBinDirectory == "" {
		t.Fatal("需要隔离测试脚本提供固定 PostgreSQL 工具")
	}
	dumper := backup.NewService(settings, nil, backup.WithRunner(uncompressedSystemDump{}))
	archive, err := dumper.RunNow(ctx, source, backup.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	inspection, err := dumper.InspectBackup(ctx, archive.Name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(settings.Directory, archive.Name))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) <= backup.MaxChunkSize {
		t.Fatalf("归档应超过单块上限，实际 %d 字节", len(data))
	}

	settings.Directory = t.TempDir()
	app, service := newSystemRestoreApplication(t, settings, backup.ExecRunner{}, func() {})
	admin := app.createUser(t, "admin")
	create := func(t *testing.T, size int) (backup.Upload, string) {
		t.Helper()
		response := app.request(t, http.MethodPost, backupSystemPath+"/uploads", map[string]int{"size_bytes": size}, &admin, nil)
		upload := systemDecodeStatus[backup.Upload](t, response, http.StatusCreated)
		t.Cleanup(func() { _ = service.CancelUpload(upload.ID) })
		return upload, backupSystemPath + "/uploads/" + upload.ID
	}
	list := func(t *testing.T) backup.Overview {
		t.Helper()
		return systemDecode[backup.Overview](t, app.request(t, http.MethodGet, backupSystemPath, nil, &admin, nil))
	}

	t.Run("invalid_archive", func(t *testing.T) {
		const invalid = "普通文本"
		_, path := create(t, len(invalid))
		if r := systemBackupChunk(app, path, 0, strings.NewReader(invalid), &admin); r.Code != http.StatusNoContent {
			t.Fatalf("上传非备份文件分块：%d %s", r.Code, r.Body)
		}
		requireAPIError(t, app.request(t, http.MethodPost, path+"/complete", nil, &admin, nil), 422, "invalid_backup")
		systemRequireEmptyBackupDirectory(t, settings.Directory)
		if got := list(t); got.Total != 0 {
			t.Errorf("拒绝后列表新增文件：%+v", got.Backups)
		}
	})

	t.Run("cancel_partial_upload", func(t *testing.T) {
		_, path := create(t, len(data))
		if r := systemBackupChunk(app, path, 0, bytes.NewReader(data[:16]), &admin); r.Code != http.StatusNoContent {
			t.Fatalf("上传首块：%d %s", r.Code, r.Body)
		}
		if got := list(t); got.Total != 0 {
			t.Errorf("未完成的文件出现在列表：%+v", got.Backups)
		}
		if r := app.request(t, http.MethodDelete, path, nil, &admin, nil); r.Code != http.StatusNoContent {
			t.Fatalf("取消上传：%d %s", r.Code, r.Body)
		}
		requireAPIError(t, systemBackupChunk(app, path, 16, strings.NewReader("x"), &admin), 404, "backup_upload_not_found")
		systemRequireEmptyBackupDirectory(t, settings.Directory)
	})

	t.Run("publish_in_multiple_chunks", func(t *testing.T) {
		upload, path := create(t, len(data))
		if upload.ID == "" || upload.ChunkSize != backup.MaxChunkSize {
			t.Fatalf("上传会话无效：%+v", upload)
		}
		for offset := 0; offset < len(data); offset += upload.ChunkSize {
			end := min(offset+upload.ChunkSize, len(data))
			if r := systemBackupChunk(app, path, offset, bytes.NewReader(data[offset:end]), &admin); r.Code != http.StatusNoContent {
				t.Fatalf("分块 %d：%d %s", offset, r.Code, r.Body)
			}
		}
		published := app.request(t, http.MethodPost, path+"/complete", nil, &admin, nil)
		if published.Code != http.StatusOK {
			t.Fatalf("完成上传：%d %s", published.Code, published.Body)
		}
		file := systemDecode[backup.File](t, published)
		if file.Source != backup.SourceUploaded || file.SizeBytes != int64(len(data)) || !file.CreatedAt.Equal(systemTestNow) || file.Name != "roomusic-20261106-120000-uploaded.dump" {
			t.Fatalf("发布合同不符：%+v", file)
		}
		got := list(t)
		if got.Total != 1 || len(got.Backups) != 1 || got.Backups[0] != file || got.Status.LastSuccessAt != nil {
			t.Fatalf("上传列表或数据库备份状态不符：%+v", got)
		}
		filePath := backupSystemPath + "/" + file.Name
		preview := systemDecode[backup.WebRestorePreview](t, app.request(t, http.MethodGet, filePath+"/restore", nil, &admin, nil))
		if preview.BlockedReason != nil || !preview.CreatedAt.Equal(inspection.CreatedAt) || preview.CreatedAt.Equal(file.CreatedAt) || preview.BackupMigration != inspection.BackupMigration {
			t.Errorf("预览应使用归档创建时间和迁移摘要：%+v，列表时间 %v", preview, file.CreatedAt)
		}
		download := app.request(t, http.MethodGet, filePath, nil, &admin, nil)
		if download.Code != http.StatusOK || !bytes.Equal(download.Body.Bytes(), data) {
			t.Fatalf("已上传归档不能完整下载：HTTP %d，%d 字节", download.Code, download.Body.Len())
		}
		deleted := app.request(t, http.MethodDelete, filePath, nil, &admin, nil)
		if deleted.Code != http.StatusOK || list(t).Total != 0 {
			t.Fatalf("已上传归档无法删除：%d %s", deleted.Code, deleted.Body)
		}
		systemRequireEmptyBackupDirectory(t, settings.Directory)
	})
}

func systemRequireEmptyBackupDirectory(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("备份目录有残留：%v, %v", entries, err)
	}
}

func TestPostgreSQLSystemBackupRestoreAuthorizationAndRestart(t *testing.T) {
	dir := t.TempDir()
	first := httptest.NewRecorder()
	entered := make(chan struct{})
	release := make(chan struct{})
	var restarts atomic.Int32
	app, _ := newSystemRestoreApplication(t, syntheticSystemRestoreSettings(dir), systemRestoreRunner{}, func() {
		if restarts.Add(1) == 1 {
			close(entered)
			<-release
		}
	})
	admin, member := app.createUser(t, "admin"), app.createUser(t, "user")
	systemWriteFile(t, dir, systemRestoreFile, []byte("PGDMP-roomusic"), systemTestNow)
	for _, endpoint := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, systemRestoreRoute, nil},
		{http.MethodPost, systemRestoreRoute, nil},
		{http.MethodPost, backupSystemPath + "/uploads", map[string]int{"size_bytes": 1}},
		{http.MethodPut, backupSystemPath + "/uploads/unknown?offset=0", nil},
		{http.MethodPost, backupSystemPath + "/uploads/unknown/complete", nil},
		{http.MethodDelete, backupSystemPath + "/uploads/unknown", nil},
	} {
		t.Run(endpoint.method+"_"+endpoint.path, func(t *testing.T) {
			requireAPIError(t, app.request(t, endpoint.method, endpoint.path, endpoint.body, nil, nil), 401, "unauthorized")
			requireAPIError(t, app.request(t, endpoint.method, endpoint.path, endpoint.body, &member, nil), 403, "forbidden")
			if endpoint.method != http.MethodGet {
				requireAPIError(t, app.request(t, endpoint.method, endpoint.path, endpoint.body, &admin, map[string]string{"Origin": ""}), 403, "origin_required")
				requireAPIError(t, app.request(t, endpoint.method, endpoint.path, endpoint.body, &admin, map[string]string{"Origin": "https://external.test"}), 403, "origin_forbidden")
				requireAPIError(t, app.request(t, endpoint.method, endpoint.path, endpoint.body, nil, map[string]string{"Origin": "https://external.test"}), 403, "origin_forbidden")
			}
		})
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != systemRestoreFile || restarts.Load() != 0 {
		t.Fatalf("拒绝的请求留下副作用：%v, %v，重启次数 %d", entries, err, restarts.Load())
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	holder, err := app.database.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holder.ExecContext(ctx, "SELECT pg_advisory_lock($1)", systemBackupLock); err != nil {
		holder.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { holder.Close() })
	requireAPIError(t, app.request(t, http.MethodPost, systemRestoreRoute, nil, &admin, nil), 409, "backup_busy")
	if _, err := holder.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", systemBackupLock); err != nil {
		t.Fatal(err)
	}
	holder.Close()
	systemRequireMissing(t, dir, ".roomusic-restore-state.json")
	if restarts.Load() != 0 {
		t.Fatal("备份忙时触发了重启")
	}

	request := systemBackupUploadRequest(app, http.MethodPost, systemRestoreRoute, nil, &admin, nil).WithContext(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		app.handler.ServeHTTP(first, request)
	}()
	defer func() {
		close(release)
		<-done
	}()
	select {
	case <-entered:
	case <-done:
		t.Fatalf("恢复请求没有触发重启：%d %s", first.Code, first.Body)
	case <-ctx.Done():
		t.Fatal("等待重启回调超时")
	}
	result := systemDecodeStatus[struct {
		RequestedAt time.Time `json:"requested_at"`
	}](t, first, http.StatusAccepted)
	if !result.RequestedAt.Equal(systemTestNow) {
		t.Fatalf("回调触发前应写完 202：%d %+v", first.Code, result)
	}
	statePath := filepath.Join(dir, ".roomusic-restore-state.json")
	state, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	requireAPIError(t, app.request(t, http.MethodPost, systemRestoreRoute, nil, &admin, nil), 409, "restore_pending")
	again, err := os.ReadFile(statePath)
	if err != nil || !bytes.Equal(again, state) || restarts.Load() != 1 {
		t.Fatalf("重复请求改写状态或触发重启：%v，重启次数 %d", err, restarts.Load())
	}
}
