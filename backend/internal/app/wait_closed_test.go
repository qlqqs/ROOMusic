package app

import (
	"context"
	"errors"
	"testing"
)

// 停机等待耗尽期限时，后台若已经退出，等待仍算完成，不会因 select 随机选中而报超时。
func TestShutdownWaitsReportFinishedWorkersEvenAfterTheDeadline(t *testing.T) {
	closed := make(chan struct{})
	close(closed)
	application := &App{
		zonesDone: closed, catalogDone: closed, catalogOrderDone: closed, lifecycleDone: closed, analysisDone: closed,
		programDone: closed, modelDone: closed, redoDone: closed, tagDone: closed, scanSchedulerDone: closed, recommendationDone: closed,
	}
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	for name, wait := range map[string]func(context.Context) error{
		"WaitForZones":              application.WaitForZones,
		"WaitForCatalogMaintenance": application.WaitForCatalogMaintenance,
		"WaitForAnalysis":           application.WaitForAnalysis,
		"WaitForCurationProgram":    application.WaitForCurationProgram,
		"WaitForScanScheduler":      application.WaitForScanScheduler,
	} {
		for range 200 {
			if err := wait(expired); err != nil {
				t.Fatalf("%s：后台已退出却返回 %v", name, err)
			}
		}
	}
	application.zonesDone = make(chan struct{})
	if err := application.WaitForZones(expired); !errors.Is(err, context.Canceled) {
		t.Fatalf("后台未退出时期限已过，得到 %v", err)
	}
}
