package governance_test

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/library"
)

// 扫描报告的认领项：library 依赖治理包，用例放在外部测试包里才能与改前的查询对照。

func reportService(t *testing.T, database *sql.DB) *library.Service {
	t.Helper()
	return library.NewService(t.Context(), database, t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestPostgreSQLScanReportClaimHintsMatchWholeLibraryQueries(t *testing.T) {
	sample := governance.NewClaimSample(t)
	database, statements := governance.OpenClaimTrace(t, sample.DatabaseURL())
	service := reportService(t, database)
	// read 按每页三张读完整份报告，逐页与改前的批量提示对照，返回全部提示的旧版本。
	read := func(step string) []string {
		t.Helper()
		var reported, hinted []string
		for page := 1; page <= 4; page++ {
			report, err := service.GetScanReport(t.Context(), sample.ScanID, page, 3)
			if err != nil {
				t.Fatal(err)
			}
			ids, got := []string{}, map[string][]governance.ClaimHint{}
			for _, album := range report.AddedAlbums.Items {
				ids = append(ids, album.ReleaseID)
				got[album.ReleaseID] = album.ClaimHints
				for _, hint := range album.ClaimHints {
					hinted = append(hinted, hint.ID)
				}
			}
			if want := sample.LegacyHints(ids); !reflect.DeepEqual(got, want) {
				t.Errorf("%s第 %d 页的认领项 = %+v，期望 %+v", step, page, got, want)
			}
			reported = append(reported, ids...)
		}
		want := sample.TargetIDs()
		slices.Sort(want)
		slices.Sort(reported)
		if !slices.Equal(reported, want) {
			t.Fatalf("%s报告列出 %v，期望 %v", step, reported, want)
		}
		return hinted
	}
	if hinted := read("认领之前"); len(hinted) != 12 {
		t.Errorf("认领之前有 %d 条提示，期望 12 条", len(hinted))
	}
	if checks := statements.WholeLibraryChecks(); checks != 1 {
		t.Errorf("四页报告对全部发行判断了 %d 次，期望只有首次构建的一次", checks)
	}
	// 认领之后立即再读：已不在其中，也没有重建。
	if claimed := sample.ClaimFirstHint(); slices.Contains(read("认领之后"), claimed) {
		t.Errorf("报告仍提示已认领的 %s", claimed)
	}
	if checks := statements.WholeLibraryChecks(); checks != 0 {
		t.Errorf("缓存就绪后的报告对全部发行判断了 %d 次", checks)
	}
}

// 取集合要等后台重建另取连接，所以在报告的事务之前。连接池只有一个连接时，先开事务会一直等下去。
func TestPostgreSQLScanReportTakesClaimSetBeforeTransaction(t *testing.T) {
	sample := governance.NewClaimSample(t)
	database, _ := governance.OpenClaimTrace(t, sample.DatabaseURL())
	database.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if _, err := reportService(t, database).GetScanReport(ctx, sample.ScanID, 1, 20); err != nil {
		t.Fatalf("只有一个连接时读取报告：%v", err)
	}
}
