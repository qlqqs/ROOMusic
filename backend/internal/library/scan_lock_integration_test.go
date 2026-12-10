package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
)

func TestPostgreSQLRememberCoveredReleasesIncludesCueAndRootDirectory(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "covered-releases")
	writeDirectoryCUE(t, root)
	writeDirectoryTrack(t, root, "solo.flac", "Root Single", 3)
	writeDirectoryTrack(t, root, "other/01.flac", "Uncovered Album", 4)
	boundaryCompletedScan(t, scannerTestApplication(f))
	releases := releaseIDsByTitle(t, f, root.ID)
	if len(releases) != 3 || releases["Cue Album"] == "" || releases["Root Single"] == "" {
		t.Fatalf("夹具发行不完整：%v", releases)
	}
	for _, tc := range []struct {
		name, directory, release string
	}{
		{"audio", "media", releases["Cue Album"]},
		{"sheet", "sheets", releases["Cue Album"]},
		{"root", "", releases["Root Single"]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			feedback := scanFeedback{executor: f.database}
			directoryOK(t, feedback.rememberCoveredReleases(t.Context(), scanCoverage{root.ID: {tc.directory}}))
			if want := []string{tc.release}; !slices.Equal(feedback.affectedReleases, want) {
				t.Errorf("目录 %q 记下的发行为 %v，期望 %v", tc.directory, feedback.affectedReleases, want)
			}
		})
	}
}

func TestPostgreSQLExpandDirectoriesKeepsLongCueDirectoriesDistinct(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "long-cue-directories")
	writeDirectoryCUE(t, root)
	boundaryCompletedScan(t, scannerTestApplication(f))
	assertDatabaseCount(t, f, "SELECT count(*) FROM tracks WHERE source_root_id=$1 AND source_kind='cue_virtual'", 2, root.ID)

	// 公开的 ASCII 摘要碰撞追加相同后缀后仍碰撞。
	// https://github.com/corkami/collisions/tree/master/examples/free/textcoll
	const first = "BASEX64G5MM2g4CpNnoHBeERiMZ3J5P2YsP7wIlz4Kfh+JGOxOiptV+pvQZ0whAt1q3Jt+la2CKWqu5H9bzDIxBaNrzCkij91ZB9M5DlPne5sUir5TZ6yQGfGKtaX0BG"
	const second = "BASEX64G5MM2g4CpNnoHBiERiMZ3J5P2YsP7wIlz4Kfh+JGOxOiptV+pvQZ0whAt1q3Jt+la2CKWqu5H9bzDIxBaNrzCkij91ZB9M5DlPne5sUir5TZ6yQGfGKtaX0BG"
	var tail strings.Builder
	for i := range 48 {
		fmt.Fprintf(&tail, "/%x", sha256.Sum256([]byte(fmt.Sprint(i))))
	}
	firstAudio, secondAudio := first+tail.String()+"/audio", second+tail.String()+"/audio"
	firstSheet, secondSheet := first+tail.String()+"/sheet", second+tail.String()+"/sheet"
	assertDatabaseCount(t, f, `SELECT count(*) FROM (VALUES ($1::text,$2::text),($3::text,$4::text)) dirs(a,b)
		WHERE octet_length(a)>2000 AND a<>b AND md5(a)=md5(b)`, 2, firstAudio, secondAudio, firstSheet, secondSheet)
	for i, paths := range [][2]string{{firstAudio, firstSheet}, {secondAudio, secondSheet}} {
		directoryExec(t, f, `UPDATE tracks SET cue_parent_relative_path=$3,cue_sheet_path=$4
			WHERE source_root_id=$1 AND position=$2 AND source_kind='cue_virtual'`,
			root.ID, i+1, paths[0]+"/image.flac", paths[1]+"/album.cue")
	}
	for _, tc := range []struct {
		name, start, dependency string
	}{
		{"audio_to_sheet", firstAudio, firstSheet},
		{"sheet_to_audio", secondSheet, secondAudio},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := root.expandDirectories(t.Context(), f.database, scanTarget{directories: []string{tc.start}})
			directoryOK(t, err)
			want := []string{tc.start, tc.dependency}
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("目录展开返回 %d 个目录，期望仅包含输入目录及其 CUE 关联目录", len(got))
			}
		})
	}
}

func TestPostgreSQLScanFavoriteTransferWithoutMovesSkipsTransaction(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "no-favorite-moves")
	scanID := insertRunningScan(t, f)
	lock, err := f.database.BeginTx(t.Context(), nil)
	directoryOK(t, err)
	defer lock.Rollback()
	directoryOK(t, ingest.LockProjectionWrites(t.Context(), lock))
	connection, err := f.database.Conn(t.Context())
	directoryOK(t, err)
	defer connection.Close()

	service := scannerTestApplication(f)
	service.SetAlbumFavoriteMover(func(context.Context, *sql.Tx, map[string]string) (int, error) {
		t.Error("无腾空组时调用了收藏转移")
		return 0, nil
	})
	begun := 0
	executor := feedbackBoundaryExecutor{
		scanExecutor: connection,
		begin: func(ctx context.Context, options *sql.TxOptions) (*sql.Tx, error) {
			begun++
			return connection.BeginTx(ctx, options)
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err = service.transferEmptiedAlbumFavorites(ctx, executor, scanID, root.ID)
	if err != nil || begun != 0 {
		t.Fatalf("投影写锁被另一连接持有时，应直接返回且不启动事务，实际启动 %d 次，错误 %v", begun, err)
	}
}
