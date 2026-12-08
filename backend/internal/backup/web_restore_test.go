package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	webRestoreName = "roomusic-20261105-120000-uploaded.dump"
	webSafetyName  = "roomusic-20261106-120000-pre-restore.dump"
)

func webRequestedState() restoreState {
	return restoreState{
		Version: 1, Phase: "requested", ActorID: "admin",
		LastRestore: LastRestore{Name: webRestoreName, BackupCreatedAt: instant("2026-11-04T05:00:00Z"), RequestedAt: instant("2026-11-06T11:59:00Z")},
	}
}

func TestUploadedBackupFileName(t *testing.T) {
	at := instant("2026-11-05T12:00:00Z")
	if got := fileName(at, SourceUploaded, 0); got != webRestoreName {
		t.Fatalf("上传文件名 = %q，期望 %q", got, webRestoreName)
	}
	source, version, ok := parseName(webRestoreName)
	if !ok || source != SourceUploaded || version != 0 || !validSource(source) {
		t.Fatalf("上传文件名解析 = %q / %d / %t", source, version, ok)
	}
	for _, name := range []string{"roomusic-20261105-120000-uploaded-1.dump", "roomusic-20261105-120000-uploaded.partial.dump"} {
		if _, _, ok := parseName(name); ok {
			t.Errorf("接受了非法上传文件名 %q", name)
		}
	}
}

func TestRestoreStateRoundTrip(t *testing.T) {
	settings := testSettings(t.TempDir())
	s := NewService(settings, nil)
	if got, err := s.readRestoreState(); got != nil || err != nil {
		t.Fatalf("状态不存在时读取 = %+v, %v", got, err)
	}
	at := instant("2026-11-06T12:00:00Z")
	for _, tc := range []struct {
		phase, result, reason string
		safety, cli           bool
	}{
		{phase: "requested"},
		{phase: "restoring", safety: true},
		{phase: "finished", result: "restored", safety: true},
		{phase: "finished", result: "restored", cli: true},
		{phase: "finished", result: "failed", reason: "safety_backup"},
		{phase: "finished", result: "rolled_back", reason: "restore", safety: true},
		{phase: "blocked", result: "failed", reason: "rollback_failed", safety: true},
	} {
		t.Run(strings.Join([]string{tc.phase, tc.result, tc.reason, fmt.Sprint(tc.cli)}, "_"), func(t *testing.T) {
			want := webRequestedState()
			want.Phase, want.Result = tc.phase, tc.result
			if tc.safety {
				name := webSafetyName
				want.SafetyBackup = &name
			}
			if tc.cli {
				want.ActorID = "cli"
			}
			if tc.reason != "" {
				want.Reason = &tc.reason
			}
			if tc.result != "" {
				want.FinishedAt = &at
			}
			if err := s.saveRestore(&want); err != nil {
				t.Fatal(err)
			}
			fresh := NewService(settings, nil)
			got, err := fresh.readRestoreState()
			if err != nil || !reflect.DeepEqual(got, &want) {
				t.Fatalf("读取状态 = %+v, %v，期望 %+v", got, err, want)
			}
			info, err := os.Stat(filepath.Join(settings.Directory, restoreStateName))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0600 {
				t.Errorf("状态文件权限 = %o", info.Mode().Perm())
			}
			overview, err := fresh.Overview(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var last *LastRestore
			if tc.phase == "finished" {
				last = &want.LastRestore
			}
			if !reflect.DeepEqual(overview.LastRestore, last) {
				t.Errorf("阶段 %s 的概览 = %+v，期望 %+v", tc.phase, overview.LastRestore, last)
			}
			assertNoPartial(t, settings.Directory)
		})
	}
}

func TestRestoreStateRejectsInvalidContent(t *testing.T) {
	at := instant("2026-11-06T12:00:00Z")
	valid := webRequestedState()
	valid.Phase, valid.Result, valid.FinishedAt = "finished", "restored", &at
	safety := webSafetyName
	valid.SafetyBackup = &safety
	dir := t.TempDir()
	s := NewService(testSettings(dir), nil)
	for _, tc := range []struct {
		name   string
		change func(*restoreState)
		suffix string
	}{
		{name: "version", change: func(st *restoreState) { st.Version++ }},
		{name: "phase", change: func(st *restoreState) { st.Phase = "unknown" }},
		{name: "result", change: func(st *restoreState) { st.Result = "unknown" }},
		{name: "reason", change: func(st *restoreState) { reason := "unknown"; st.Result, st.Reason = "failed", &reason }},
		{name: "missing_safety", change: func(st *restoreState) {
			st.Phase, st.Result, st.FinishedAt, st.SafetyBackup = "restoring", "", nil, nil
		}},
		{name: "invalid_safety_name", change: func(st *restoreState) { name := webRestoreName; st.SafetyBackup = &name }},
		{name: "missing_time", change: func(st *restoreState) { st.FinishedAt = nil }},
		{name: "missing_backup_time", change: func(st *restoreState) { st.BackupCreatedAt = time.Time{} }},
		{name: "invalid_name", change: func(st *restoreState) { st.Name = "../backup.dump" }},
		{name: "trailing_json", suffix: "\n{}"},
		{name: "over_limit", suffix: strings.Repeat(" ", 64<<10)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := valid
			if tc.change != nil {
				tc.change(&state)
			}
			data, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, restoreStateName), append(data, tc.suffix...), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := s.readRestoreState()
			requireBackupReason(t, err, "state_unreadable")
			if got != nil {
				t.Errorf("非法状态被读取：%+v", got)
			}
			requireBackupReason(t, s.RunPendingRestore(t.Context()), "state_unreadable")
		})
	}
}

func TestArchiveCreatedAt(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		want         time.Time
	}{
		{name: "utc", header: ";\n; Archive created at 2026-11-06 12:34:56 UTC\n;     dbname: roomusic", want: instant("2026-11-06T12:34:56Z")},
		{name: "offset", header: "; Archive created at 2026-11-06 12:34:56 +0800\r\n", want: instant("2026-11-06T04:34:56Z")},
		{name: "local", header: "; Archive created at 2026-11-06 12:34:56", want: time.Date(2026, 11, 6, 12, 34, 56, 0, time.Local).UTC()},
		{name: "missing", header: ";     dbname: roomusic"},
		{name: "invalid", header: "; Archive created at 2026-02-30 12:34:56 UTC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := archiveCreatedAt(tc.header)
			if tc.want.IsZero() {
				if err == nil {
					t.Fatalf("接受了无效的归档时间：%v", got)
				}
			} else if err != nil || got != tc.want {
				t.Fatalf("归档时间 = %v, %v，期望 %v", got, err, tc.want)
			}
		})
	}
}

func TestBackupUploadChunkBoundaries(t *testing.T) {
	dir := t.TempDir()
	s := NewService(testSettings(dir), nil)
	u, err := s.StartUpload(5)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.CancelUpload(u.ID) })
	if err := s.WriteUploadChunk(u.ID, 0, strings.NewReader("ab")); err != nil {
		t.Fatal(err)
	}
	requireBackupReason(t, s.WriteUploadChunk(u.ID, 1, strings.NewReader("c")), "offset_mismatch")
	requireBackupReason(t, s.WriteUploadChunk(u.ID, 2, strings.NewReader("cdef")), "invalid_input")
	requireBackupReason(t, s.WriteUploadChunk(u.ID, 2, strings.NewReader("")), "invalid_input")
	requireBackupReason(t, s.WriteUploadChunk(u.ID, 2, io.LimitReader(zeroUploadReader{}, MaxChunkSize+1)), "chunk_too_large")
	disconnected := errors.New("连接中断")
	if err := s.WriteUploadChunk(u.ID, 2, io.MultiReader(strings.NewReader("c"), readUploadError{disconnected})); !errors.Is(err, disconnected) {
		t.Errorf("中途中断返回 %v", err)
	}
	if err := s.WriteUploadChunk(u.ID, 2, strings.NewReader("cde")); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(s.upload.file.Name())
	if err != nil || !bytes.Equal(contents, []byte("abcde")) {
		t.Fatalf("重试后的暂存文件 = %q, %v", contents, err)
	}
}

func TestBackupUploadSingleSessionExpiryAndCancellation(t *testing.T) {
	dir := t.TempDir()
	now := instant("2026-11-06T12:00:00Z")
	s := NewService(testSettings(dir), nil, WithClock(func() time.Time { return now }))
	t.Cleanup(func() {
		if s.upload != nil {
			_ = s.CancelUpload(s.upload.id)
		}
	})
	u, err := s.StartUpload(3)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.StartUpload(1)
	requireBackupReason(t, err, "backup_upload_busy")
	now = now.Add(uploadTimeout - time.Second)
	if err := s.WriteUploadChunk(u.ID, 0, strings.NewReader("a")); err != nil {
		t.Fatal(err)
	}
	now = now.Add(uploadTimeout - time.Second)
	if err := s.WriteUploadChunk(u.ID, 1, strings.NewReader("b")); err != nil {
		t.Fatalf("成功接收的块应延长会话：%v", err)
	}
	now = now.Add(uploadTimeout)
	requireBackupReason(t, s.WriteUploadChunk(u.ID, 2, strings.NewReader("c")), "backup_upload_not_found")
	requireEmptyUploadDirectory(t, dir)

	u, err = s.StartUpload(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteUploadChunk(u.ID, 0, strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelUpload(u.ID); err != nil {
		t.Fatal(err)
	}
	requireBackupReason(t, s.CancelUpload(u.ID), "backup_upload_not_found")
	requireEmptyUploadDirectory(t, dir)
}

func TestBackupUploadAbandonedPartialCleanup(t *testing.T) {
	settings := testSettings(t.TempDir())
	now := instant("2026-11-06T12:00:00Z")
	clock := WithClock(func() time.Time { return now })
	s := NewService(settings, nil, clock)
	u, err := s.StartUpload(3)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.CancelUpload(u.ID) })
	path := s.upload.file.Name()
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	restarted := NewService(settings, nil, clock)
	restarted.cleanPartials()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("刚中断的文件应保留到清理期限：%v", err)
	}
	beforeCutoff := now.Add(-24*time.Hour - time.Second)
	if err := os.Chtimes(path, beforeCutoff, beforeCutoff); err != nil {
		t.Fatal(err)
	}
	restarted.cleanPartials()
	requireEmptyUploadDirectory(t, settings.Directory)
}

type zeroUploadReader struct{}

func (zeroUploadReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

type readUploadError struct{ err error }

func (r readUploadError) Read([]byte) (int, error) { return 0, r.err }

func requireEmptyUploadDirectory(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("目录仍有残留：%v, %v", entries, err)
	}
}

func requireBackupReason(t *testing.T, err error, want string) {
	t.Helper()
	var backupErr *Error
	if !errors.As(err, &backupErr) || backupErr.Reason != want {
		t.Fatalf("备份错误 = %v，期望 %q", err, want)
	}
}

func requireRestoreReason(t *testing.T, err error, want string) {
	t.Helper()
	var restoreErr *RestoreError
	if !errors.As(err, &restoreErr) || restoreErr.Reason != want {
		t.Fatalf("恢复错误 = %v，期望 %q", err, want)
	}
}

func fakeWebArchive(version int64) Runner {
	return runnerFunc(func(_ context.Context, c Command) error {
		switch c.Args[0] {
		case "--version":
			_, err := fmt.Fprintln(c.Stdout, "pg (PostgreSQL) 18.1")
			return err
		case "--list":
			_, err := fmt.Fprintln(c.Stdout, "; Archive created at 2026-11-05 12:00:00 UTC")
			return err
		case "--data-only":
			_, err := fmt.Fprintf(c.Stdout, "COPY public.schema_migrations (version) FROM stdin;\n%d\n\\.\n", version)
			return err
		default:
			if filepath.Base(c.Path) == "pg_dump" {
				_, err := io.WriteString(c.Stdout, "PGDMP-safety-backup")
				return err
			}
			return fmt.Errorf("未配置测试工具操作 %s %v", filepath.Base(c.Path), c.Args)
		}
	})
}
