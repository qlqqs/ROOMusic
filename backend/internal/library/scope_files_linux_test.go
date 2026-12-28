package library

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
)

// 平铺目录里每首散曲各成一张专辑：附件与抓轨日志一次扫描只打开一次，每张专辑都得到附件，
// 读不了时每张各记一条诊断。
func TestPostgreSQLScanFlatDirectoryReadsAttachmentsOnce(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "flat-attachments")
	service, logs := newIncrementalTestService(t, f)
	const singles = 6
	for i := 1; i <= singles; i++ {
		// 文件名不带编号，否则会归成一张普通专辑。
		writeFixtureFile(t, root, fmt.Sprintf("Singles/song-%c.flac", 'a'+i), parsertest.FLACWithAudio(t, [16]byte{byte(i)}, []byte{byte(i)},
			fmt.Sprintf("TITLE=散曲 %d", i), fmt.Sprintf("ARTIST=艺人 %d", i)))
	}
	const image, log = "Singles/Scans/page.png", "Singles/rip.log"
	writeFixtureFile(t, root, image, pngArtworkOfWidth(5))
	writeFixtureFile(t, root, log, []byte("Exact Audio Copy V1.3\nCopy OK\n"))
	paths := []string{filepath.Join(root.Path, image), filepath.Join(root.Path, log)}
	opens := scanReadOpenCounter(t, paths...)

	runIncrementalTestScan(t, service, logs, root)
	requireLooseSingles(t, f, root, singles)
	counts := opens()
	for _, path := range paths {
		if counts[path] != 1 {
			t.Errorf("%s 打开 %d 次，期望 1 次", filepath.Base(path), counts[path])
		}
	}
	assertDatabaseCount(t, f, `SELECT count(DISTINCT release_id) FROM release_attachments WHERE relative_path=$1 AND width=5`, singles, image)

	writeFixtureFile(t, root, image, []byte("损坏的图片"))
	failed := runFilterLifecycleScan(t, service)
	requireDiagnosticCount(t, f, failed.ID, "attachment_unreadable", singles)
	assertDatabaseCount(t, f, `SELECT count(*) FROM release_attachments WHERE relative_path=$1 AND width=5`, singles, image)

	// 读取结果不跨扫描保留。
	directoryOK(t, os.Remove(filepath.Join(root.Path, image)))
	writeFixtureFile(t, root, image, pngArtworkOfWidth(7))
	runIncrementalTestScan(t, service, logs, root)
	assertDatabaseCount(t, f, `SELECT count(DISTINCT release_id) FROM release_attachments WHERE relative_path=$1 AND width=7`, singles, image)
}
