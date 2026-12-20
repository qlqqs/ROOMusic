package render

import "testing"

// 长时间连续播放：检查点数量受查询窗口约束，裁剪后的换算与保留全部检查点时逐帧相同。
func TestDriftCheckpointsStayBoundedWithoutChangingAdjustments(t *testing.T) {
	const (
		span   = 3 * 48000
		lag    = 100000 // 播放位置落后渲染头约 2 秒。
		blocks = 50000  // 约 1 亿输出帧，48 kHz 下 35 分钟，每块都插删一帧。
	)
	d := driftFrames{maxBlock: span}
	d.SetRate(driftMaxPPM)
	var full []driftCheckpoint
	longest := 0
	for i := range blocks {
		switch i % 5000 {
		case 1000:
			d.SetRate(-driftMaxPPM)
		case 3000:
			d.SetRate(driftMaxPPM)
		case 4000:
			d.Adjust(3)
		}
		if _, step, need := d.nextBlock(1<<30, false); need != 0 {
			t.Fatalf("第 %d 块要求更多输入 %d", i, need)
		} else if step != 0 {
			full = append(full, d.history[len(d.history)-1])
		}
		longest = max(longest, len(d.history))
		if i%7 != 0 || d.written < lag {
			continue
		}
		// 播放位置整体前进，偶尔回退到 span 以内（播放器回报的抖动）。
		played := d.written - lag
		if i%21 == 0 {
			played -= span / 2
		}
		reference := driftFrames{history: full}
		for _, q := range []int64{played, played + 1000, played + lag/2} {
			if got, want := d.Source(q), q+reference.adjustmentAt(q); got != want {
				t.Fatalf("第 %d 块后播放到 %d 帧：源位置 %d，保留全部检查点时为 %d", i, q, got, want)
			}
		}
	}
	if limit := (lag+span)/driftFrameInterval + 4; longest > limit {
		t.Fatalf("检查点最多 %d 个，期望不超过 %d（共 %d 次调整）", longest, limit, len(full))
	}
}
