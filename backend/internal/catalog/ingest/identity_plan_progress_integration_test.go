package ingest

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

type planningProgressFingerprinter struct{}

func (planningProgressFingerprinter) Fingerprint(_ context.Context, relativePath string) (string, error) {
	return relativePath, nil
}

func TestPostgreSQLPlanStagedRootProgressAcrossFingerprintPages(t *testing.T) {
	db := feedbackDB(t)
	scanID, rootID := feedbackRun(t, db), feedbackRoot(t, db)
	ctx := context.Background()
	const files = fingerprintPathPageSize + 1
	for index := 1; index <= files; index++ {
		name := fmt.Sprintf("album/%03d.flac", index)
		if err := StageObservation(ctx, db, scanID, rootID, observation(name, name, index)); err != nil {
			t.Fatalf("暂存文件 %s：%v", name, err)
		}
	}

	const totalUnits = 10000
	var progress []int
	plan, err := PlanStagedRoot(ctx, db, scanID, rootID, PlanOptions{
		Mode:          "full",
		WalkComplete:  true,
		Fingerprinter: planningProgressFingerprinter{},
		Progress: func(done, total int) {
			if total != totalUnits {
				t.Errorf("进度总量 = %d，期望始终为 %d", total, totalUnits)
			}
			progress = append(progress, done)
		},
	})
	if err != nil {
		t.Fatalf("规划暂存根：%v", err)
	}
	if plan.FingerprintsComputed != files || plan.FingerprintFailures != 0 {
		t.Fatalf("指纹计算数量 = %d，失败数量 = %d，期望全部 %d 个文件成功", plan.FingerprintsComputed, plan.FingerprintFailures, files)
	}
	// 首批按两个批次的文件总数推进，最后一批给指纹步骤收尾留一个单位。
	firstBatch := 3000 + fingerprintPathPageSize*1000/files
	want := []int{1000, 2000, 3000, firstBatch, 3999, 4000, 5000, 6000, 7000, 8000, 9000, totalUnits}
	if !slices.Equal(progress, want) {
		t.Errorf("规划进度 = %v，期望 %v", progress, want)
	}
}
