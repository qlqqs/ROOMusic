package library

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
)

func TestPostgreSQLScannerAlbumArtistNameBudgetConfirmsRelease(t *testing.T) {
	names := make([]string, 150)
	for i := range names {
		names[i] = fmt.Sprintf("合成艺人%03d", len(names)-i)
	}
	raw := strings.Join(names, " / ")
	if got := metadata.CanonicalArtistNames(raw); !slices.Equal(got, names) {
		t.Fatalf("合成专辑艺人标签拆分结果与输入不符，得到 %d 个名字，期望 %d 个", len(got), len(names))
	}

	fixture := newLibraryFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	f := &scannerArtistGovernanceFixture{
		t: t, fixture: fixture, service: scannerTestApplication(fixture),
		root: insertScannerRoot(t, fixture, "artist-name-budget"), ctx: ctx,
	}
	writeScanFixtureFile(t, f.root, "合成专辑/01.flac", parsertest.FLACWithAudio(t, [16]byte{1}, []byte{1, 2, 3},
		"TITLE=合成曲目", "ALBUM=合成专辑", "ALBUMARTIST="+raw, "ARTIST=合成曲目艺人", "TRACKNUMBER=1"))

	// 首轮扫描记录成员签名，第二轮全量扫描确认同一份成员签名。
	f.scan("succeeded")
	var releaseID string
	var confirmed bool
	if err := fixture.database.QueryRowContext(ctx, `SELECT id,curation_confirmed FROM releases WHERE source_root_id=$1`, f.root.ID).
		Scan(&releaseID, &confirmed); err != nil {
		t.Fatalf("读取首轮扫描的发行确认状态失败：%v", err)
	}
	if confirmed {
		t.Fatal("首轮扫描提前确认了发行")
	}
	f.scan("succeeded")
	if err := fixture.database.QueryRowContext(ctx, `SELECT curation_confirmed FROM releases WHERE id=$1`, releaseID).
		Scan(&confirmed); err != nil {
		t.Fatalf("读取第二轮扫描的发行确认状态失败：%v", err)
	}
	if !confirmed {
		t.Fatal("第二轮扫描未确认发行")
	}

	var count int
	if err := fixture.database.QueryRowContext(ctx, `SELECT count(*) FROM artist_credits
 WHERE release_id=$1 AND role='album_artist' AND layer='scan'`, releaseID).Scan(&count); err != nil {
		t.Fatalf("查询扫描层专辑艺人署名失败：%v", err)
	}
	if count != 100 {
		t.Fatalf("扫描层专辑艺人署名有 %d 条，期望 100 条", count)
	}
}
