package library

import (
	"context"
	"testing"
	"time"
)

func TestPostgreSQLScanOrganizingProgressSnapshots(t *testing.T) {
	fixture := newLibraryFixture(t)
	service := scannerTestApplication(fixture)
	root := insertScannerRoot(t, fixture, "organizing-progress")
	boundaryAudio(t, root, "a.flac")
	ctx := context.Background()
	id := feedbackFixtureScan(t, fixture)
	holder := boundaryHolder(t, fixture)
	roots := []registeredRoot{root}
	feedback := newScanFeedback(service, holder, id, roots)
	if !service.countScanRoots(ctx, holder, id, roots, feedback) {
		t.Fatal("扫描计数失败")
	}
	feedback.selectRoot(0, root)
	feedback.weight = feedback.counts[0].files
	feedback.phase(ctx, "reading_tags", feedback.weight)

	var snapshots []ScanProgress
	now := time.Now()
	feedback.now = func() time.Time {
		// 每到刷新点先读取上一次已提交的进度，再推进节流时钟。
		scan, err := service.GetScan(ctx, id)
		if err != nil {
			t.Fatalf("读取扫描快照：%v", err)
		}
		if scan.Progress != nil && scan.Progress.Phase == "organizing" {
			snapshots = append(snapshots, *scan.Progress)
		}
		now = now.Add(time.Second)
		return now
	}
	if err := service.scanRootWithOptions(ctx, holder, uncancelableScanExecutor{holder}, id, root, StartOptions{Mode: ScanModeFull}, feedback); err != nil {
		t.Fatalf("全量扫描失败：%v", err)
	}

	const startPPM, alignedPPM, endPPM = 614_000, 661_000, 802_000
	if len(snapshots) == 0 {
		t.Fatal("扫描未写入整理进度")
	}
	if first, last := snapshots[0], snapshots[len(snapshots)-1]; first.PercentPPM != startPPM || last.PercentPPM != endPPM {
		t.Errorf("整理阶段起止百万分比 = %d/%d，期望 %d/%d", first.PercentPPM, last.PercentPPM, startPPM, endPPM)
	}
	previousPPM := int64(startPPM)
	var advancedDuringAlignment, advancedDuringPlanning bool
	for index, progress := range snapshots {
		if progress.PercentPPM < previousPPM || progress.PercentPPM > endPPM {
			t.Errorf("快照 %d 的百万分比 = %d，期望位于 [%d, %d]", index, progress.PercentPPM, previousPPM, endPPM)
		}
		wantCompleted := int64(0)
		if index == len(snapshots)-1 {
			wantCompleted = 1
		}
		if progress.Phase != "organizing" || progress.Unit != "roots" || progress.Completed != wantCompleted || progress.Total != 1 {
			t.Errorf("快照 %d 的阶段、单位和计数 = %s/%s/%d/%d，期望 organizing/roots/%d/1", index, progress.Phase, progress.Unit, progress.Completed, progress.Total, wantCompleted)
		}
		if index > 0 && progress.PercentPPM > previousPPM && !progress.UpdatedAt.After(snapshots[index-1].UpdatedAt) {
			t.Errorf("快照 %d 的百万分比增加后更新时间未前进", index)
		}
		advancedDuringAlignment = advancedDuringAlignment || (startPPM < progress.PercentPPM && progress.PercentPPM <= alignedPPM)
		advancedDuringPlanning = advancedDuringPlanning || (alignedPPM < progress.PercentPPM && progress.PercentPPM < endPPM)
		previousPPM = progress.PercentPPM
	}
	if !advancedDuringAlignment || !advancedDuringPlanning {
		t.Errorf("未完整记录整理阶段内的推进：对齐=%v，身份规划=%v", advancedDuringAlignment, advancedDuringPlanning)
	}
}
