package library

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/library/parser"
	"github.com/qlqq/roomusic/backend/internal/playback/dsdio/dst/dsttest"
)

func TestPostgreSQLDFFDSTUpgradeRescan(t *testing.T) {
	fixture := newLibraryFixture(t)
	root := insertScannerRoot(t, fixture, "dst-upgrade")
	s, _ := newIncrementalTestService(t, fixture)
	const dir = "Album"
	const relative = "Album/track.dff"
	directory := filepath.Join(root.Path, dir)
	directoryOK(t, os.Mkdir(directory, 0755))
	path := filepath.Join(root.Path, relative)
	format := dsttest.Format{Channels: 2, SampleRate: 44100 * 64}
	dsd, err := dsttest.SineDSD(format, 2)
	directoryOK(t, err)
	file, err := dsttest.DSTDFF(format, dsd, dsttest.DFFOptions{Tags: dsttest.Tags{Title: "补扫曲目"}})
	directoryOK(t, err)
	// 未知 CMPR 与旧解析器遇到 DST 走同一 ErrUnsupportedEncoding 路径。
	// 用这一真实失败生成旧诊断和缓存状态，而不是手工更新扫描表。
	cmpr := bytes.Index(file, []byte("CMPR"))
	if cmpr < 0 {
		t.Fatal("夹具缺少 CMPR")
	}
	copy(file[cmpr+12:], "TEST")
	directoryOK(t, os.WriteFile(path, file, 0600))
	stamp := time.Unix(1700000000, 0)
	directoryOK(t, os.Chtimes(path, stamp, stamp))
	before, err := os.Stat(directory)
	directoryOK(t, err)
	first := scanDirectoryMode(t, s, ScanModeFull)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1 AND relative_path=$2 AND kind='unsupported_format'`, 1, first.ID, relative)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND relative_path=$2`, 0, root.ID, relative)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM library_parse_cache WHERE root_id=$1 AND relative_path=$2`, 0, root.ID, relative)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM library_directory_states WHERE root_id=$1 AND directory=$2 AND signature IS NOT NULL`, 0, root.ID, dir)

	// 原地恢复四字节编码名以及文件 mtime。路径、目录 mtime、文件大小等签名输入相同。
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	directoryOK(t, err)
	_, writeErr := f.WriteAt([]byte("DST "), int64(cmpr+12))
	directoryOK(t, f.Close())
	directoryOK(t, writeErr)
	directoryOK(t, os.Chtimes(path, stamp, stamp))
	after, err := os.Stat(directory)
	directoryOK(t, err)
	track, err := os.Stat(path)
	directoryOK(t, err)
	if !after.ModTime().Equal(before.ModTime()) || !track.ModTime().Equal(stamp) || track.Size() != int64(len(file)) {
		t.Fatal("补扫夹具修改了目录或文件签名输入")
	}
	second := scanDirectoryMode(t, s, ScanModeIncremental)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND relative_path=$2 AND title='补扫曲目' AND source_status='present' AND content_fingerprint LIKE 'dff-dst-v1:%'`, 1, root.ID, relative)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM library_parse_cache WHERE root_id=$1 AND relative_path=$2 AND parser_version=$3 AND seen_scan_id=$4`, 1, root.ID, relative, parser.CacheVersion(".dff"), second.ID)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1 AND relative_path=$2 AND kind='unsupported_format'`, 0, second.ID, relative)
}
