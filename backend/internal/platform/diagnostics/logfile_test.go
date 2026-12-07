package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

func TestLogFileMatchesStdoutAndSurvivesRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		data := t.TempDir()
		path := filepath.Join(data, "logs", "roomusic.log")
		var firstOutput bytes.Buffer
		ring := NewLogRing()
		logger := slog.New(NewHandler(slog.NewJSONHandler(ring.Output(&firstOutput), nil), ring))
		logger.Info("仅标准输出")
		if firstOutput.Len() == 0 {
			t.Fatal("启用文件日志前标准输出为空")
		}
		if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
			t.Fatalf("启用前不应创建日志目录，得到 %v", err)
		}
		firstOutput.Reset()

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ring.EnableFileLog(ctx, data, logger)
		logger.Info("第一条持久日志", "sequence", uint64(9007199254740993), "sequence", 2)
		const secret = "synthetic-log-credential"
		logger.Warn("合成请求失败", slog.Group("input", slog.String("password", secret), slog.String("action", "read")))
		cancel()
		synctest.Wait()

		firstFile, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		wantFirst := strings.Replace(firstOutput.String(), secret, "[redacted]", 1)
		if !strings.Contains(firstOutput.String(), secret) || string(firstFile) != wantFirst {
			t.Fatalf("文件与标准输出不符。文件 %s，期望 %s", firstFile, wantFirst)
		}

		var secondOutput bytes.Buffer
		restarted := NewLogRing()
		afterRestart := slog.New(NewHandler(slog.NewJSONHandler(restarted.Output(&secondOutput), nil), restarted))
		nextCtx, stop := context.WithCancel(t.Context())
		defer stop()
		restarted.EnableFileLog(nextCtx, data, afterRestart)
		afterRestart.Info("重启后的持久日志")

		service := &Service{DataDirectory: data}
		result, err := service.ReadFile(t.Context(), path, 0, 0, false)
		if err != nil {
			t.Fatal(err)
		}
		got := result.(map[string]any)
		if want := wantFirst + secondOutput.String(); got["type"] != "text" || got["content"] != want {
			t.Errorf("重启后读取日志得到 %+v，期望 %s", got, want)
		}
	})
}

func TestLogFileRollsAt20MiBKeepingThreeFiles(t *testing.T) {
	const sizeLimit = 20 << 20
	dir := t.TempDir()
	logDir := filepath.Join(dir, "logs")
	path := filepath.Join(logDir, "roomusic.log")
	lineFor := func(sequence int) string { return fmt.Sprintf("{\"sequence\":%d}\n", sequence) }
	write := func(operation func(t *testing.T, writer io.Writer)) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ring := NewLogRing()
			logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
			ring.EnableFileLog(ctx, dir, logger)
			operation(t, ring.Output(io.Discard))
			cancel()
			synctest.Wait()
		})
	}
	appendLine := func(t *testing.T, writer io.Writer, sequence int) {
		t.Helper()
		if _, err := io.WriteString(writer, lineFor(sequence)); err != nil {
			t.Fatal(err)
		}
	}
	write(func(t *testing.T, writer io.Writer) { appendLine(t, writer, 0) })
	// 稀疏文件占用少量磁盘块，重新打开时仍会读到真实的文件长度。
	if err := os.Truncate(path, int64(sizeLimit-len(lineFor(1)))); err != nil {
		t.Fatal(err)
	}
	write(func(t *testing.T, writer io.Writer) {
		appendLine(t, writer, 1)
		info, err := os.Stat(path)
		if err != nil || info.Size() != sizeLimit {
			t.Fatalf("写到恰好 20 MiB 时文件不应滚动，文件信息 %v，错误 %v", info, err)
		}
		if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
			t.Fatalf("写到恰好 20 MiB 时发现滚动文件，检查结果 %v", err)
		}
		appendLine(t, writer, 2)
	})
	for sequence := 3; sequence <= 4; sequence++ {
		if err := os.Truncate(path, sizeLimit); err != nil {
			t.Fatal(err)
		}
		write(func(t *testing.T, writer io.Writer) { appendLine(t, writer, sequence) })
	}

	entries, err := os.ReadDir(logDir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if want := []string{"roomusic.log", "roomusic.log.1", "roomusic.log.2"}; !slices.Equal(names, want) {
		t.Fatalf("滚动后的文件为 %v，期望 %v", names, want)
	}
	for i, name := range names {
		want := lineFor(4 - i)
		file, err := os.Open(filepath.Join(logDir, name))
		if err != nil {
			t.Fatal(err)
		}
		data := make([]byte, len(want))
		_, readErr := io.ReadFull(file, data)
		info, statErr := file.Stat()
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		if readErr != nil || statErr != nil {
			t.Fatalf("读取 %s 失败，正文错误 %v，元数据错误 %v", name, readErr, statErr)
		}
		wantSize := int64(sizeLimit)
		if i == 0 {
			wantSize = int64(len(want))
		}
		if string(data) != want || info.Size() != wantSize {
			t.Errorf("%s 的首行及文件长度为 %q、%d，期望 %q、%d", name, data, info.Size(), want, wantSize)
		}
	}
}

func TestLogFileWriteFailureDisablesFileAndPreservesStdout(t *testing.T) {
	data := t.TempDir()
	path := filepath.Join(data, "logs", "roomusic.log")
	ring := NewLogRing()
	var stdout bytes.Buffer
	logger := slog.New(NewHandler(slog.NewJSONHandler(ring.Output(&stdout), nil), ring))
	ring.EnableFileLog(t.Context(), data, logger)
	logger.Info("首次写入")
	// 先成功打开文件，再关闭文件描述符以使下一次 Write 确定失败。
	sink := ring.disk.Load()
	if sink == nil || sink.file == nil {
		t.Fatal("首次写入后没有打开日志文件")
	}
	if err := sink.file.Close(); err != nil {
		t.Fatal(err)
	}
	first := stdout.String()
	logger.Info("触发文件写入失败")
	logger.Info("后续输出")

	file, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(file) != first || !sink.disabled.Load() {
		t.Errorf("写入失败后文件应停用并保留已有内容，当前文件 %s", file)
	}
	var messages []string
	var warningCount int
	decoder := json.NewDecoder(&stdout)
	for decoder.More() {
		var row struct{ Msg, Event, Level string }
		if err := decoder.Decode(&row); err != nil {
			t.Fatal(err)
		}
		if row.Event == "diagnostics.logfile.disabled" && row.Level == "WARN" {
			warningCount++
		} else {
			messages = append(messages, row.Msg)
		}
	}
	if warningCount != 1 || !slices.Equal(messages, []string{"首次写入", "触发文件写入失败", "后续输出"}) {
		t.Errorf("标准输出的业务消息为 %v，停用告警 %d 条", messages, warningCount)
	}
}
