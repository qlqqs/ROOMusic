package diagnostics

import (
	"io"
	"log/slog"
	"maps"
	"reflect"
	"testing"
	"time"
)

var problemLogStart = time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)

// problemLogRing 依次写入 count 条日志，第 i 条晚 i 秒、count 字段为 i，偶数条属于 library，奇数条属于 steward。
// history 是每条日志入环后的样子，从旧到新，供对照用。
func problemLogRing(t *testing.T, count int, level func(int) slog.Level) (ring *LogRing, history []LogRecord) {
	t.Helper()
	ring = NewLogRing()
	h := NewHandler(slog.NewJSONHandler(io.Discard, nil), ring)
	for i := range count {
		module := "library"
		if i%2 == 1 {
			module = "steward"
		}
		if err := c9Record(h, problemLogStart.Add(time.Duration(i)*time.Second), level(i), slog.String("module", module), slog.Int("count", i)); err != nil {
			t.Fatal(err)
		}
		// 对照自己复制一份，读取漏掉复制时才不会跟着环里的记录一起变。
		record := ring.Recent(LogFilter{Limit: 1, Detail: true})[0]
		record.Fields, record.Detail = maps.Clone(record.Fields), maps.Clone(record.Detail)
		history = append(history, record)
	}
	return ring, history
}

// singleRingRecent 是分出警告环之前的筛选规则，直接作用于从旧到新的记录，环里只有最近 1000 条。
func singleRingRecent(history []LogRecord, filter LogFilter) []LogRecord {
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultLogLimit
	}
	limit = min(limit, MaxLogLimit)
	result := []LogRecord{}
	for i := len(history) - 1; i >= max(0, len(history)-LogCapacity) && len(result) < limit; i-- {
		record := history[i]
		if filter.MinLevel != nil && record.severity < filter.MinLevel.Level() ||
			filter.Level != "" && record.Level != filter.Level ||
			filter.Module != "" && record.Fields["module"] != filter.Module ||
			!filter.Start.IsZero() && record.Time.Before(filter.Start) ||
			!filter.End.IsZero() && record.Time.After(filter.End) {
			continue
		}
		if !filter.Detail {
			record.Detail = nil
		}
		result = append(result, record)
	}
	return result
}

// 前 300 条里有 100 条 WARN、100 条 ERROR，随后 1200 条访问日志把它们全部挤出主环。
func TestLogRingProblemsSurviveAccessLogs(t *testing.T) {
	ring, history := problemLogRing(t, 1500, func(i int) slog.Level {
		switch {
		case i < 300 && i%3 == 0:
			return slog.LevelWarn
		case i < 300 && i%3 == 1:
			return slog.LevelError
		}
		return slog.LevelInfo
	})
	var problems []LogRecord
	for _, record := range history {
		if record.severity >= slog.LevelWarn {
			problems = append(problems, record)
		}
	}
	at := func(i int) time.Time { return problemLogStart.Add(time.Duration(i) * time.Second) }

	for _, tc := range []struct {
		name          string
		filter        LogFilter
		problems      bool // 从警告环读
		count         int
		newest, final int // 第一条与最后一条的 count 字段
	}{
		{"不筛选", LogFilter{}, false, 100, 1499, 1400},
		{"不筛选带详情", LogFilter{Detail: true, Limit: 200}, false, 200, 1499, 1300},
		{"条数上限", LogFilter{Limit: 1000}, false, 200, 1499, 1300},
		{"模块", LogFilter{Module: "steward", Limit: 5}, false, 5, 1499, 1491},
		{"时间范围", LogFilter{Start: at(600), End: at(649)}, false, 50, 649, 600},
		{"主环里已淘汰的时间", LogFilter{End: at(499)}, false, 0, 0, 0},
		{"指定 INFO", LogFilter{Level: "INFO"}, false, 100, 1499, 1400},
		{"最低 INFO", LogFilter{MinLevel: slog.LevelInfo}, false, 100, 1499, 1400},
		{"最低 DEBUG", LogFilter{MinLevel: slog.LevelDebug, Module: "library"}, false, 100, 1498, 1300},
		{"小写 warn", LogFilter{Level: "warn"}, false, 0, 0, 0},

		{"最低 WARN", LogFilter{MinLevel: slog.LevelWarn}, true, 100, 298, 150},
		{"最低 WARN 取满", LogFilter{MinLevel: slog.LevelWarn, Limit: 1000}, true, 200, 298, 0},
		{"最低 WARN 带详情", LogFilter{MinLevel: slog.LevelWarn, Detail: true, Limit: 7}, true, 7, 298, 289},
		{"最低 ERROR", LogFilter{MinLevel: slog.LevelError, Limit: 200}, true, 100, 298, 1},
		{"指定 WARN", LogFilter{Level: "WARN", Limit: 200}, true, 100, 297, 0},
		{"指定 ERROR", LogFilter{Level: "ERROR", Limit: 200}, true, 100, 298, 1},
		{"最低 INFO 且指定 ERROR", LogFilter{MinLevel: slog.LevelInfo, Level: "ERROR", Limit: 200}, true, 100, 298, 1},
		{"最低 WARN 且指定 ERROR", LogFilter{MinLevel: slog.LevelWarn, Level: "ERROR", Limit: 200}, true, 100, 298, 1},
		{"最低 ERROR 且指定 WARN", LogFilter{MinLevel: slog.LevelError, Level: "WARN"}, true, 0, 0, 0},
		{"最低 WARN 且指定小写 warn", LogFilter{MinLevel: slog.LevelWarn, Level: "warn"}, true, 0, 0, 0},
		{"警告的模块", LogFilter{MinLevel: slog.LevelWarn, Module: "library", Limit: 200}, true, 100, 298, 0},
		{"警告的时间范围", LogFilter{MinLevel: slog.LevelWarn, Start: at(30), End: at(60)}, true, 21, 60, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := history
			if tc.problems {
				source = problems
			}
			got, want := ring.Recent(tc.filter), singleRingRecent(source, tc.filter)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("读到 %d 条 %+v\n期望 %d 条 %+v", len(got), got, len(want), want)
			}
			if len(got) != tc.count {
				t.Fatalf("读到 %d 条，期望 %d 条", len(got), tc.count)
			}
			if tc.count > 0 && (got[0].Fields["count"] != int64(tc.newest) || got[tc.count-1].Fields["count"] != int64(tc.final)) {
				t.Fatalf("首尾为 %v、%v，期望 %d、%d", got[0].Fields, got[tc.count-1].Fields, tc.newest, tc.final)
			}
			for _, record := range got {
				if (len(record.Detail) > 0) != tc.filter.Detail {
					t.Fatalf("Detail 筛选为 %t，读到 %v", tc.filter.Detail, record.Detail)
				}
			}
		})
	}
}

// 警告环同样只留最近 1000 条，夹在中间的访问日志不占位置。
func TestLogRingProblemCapacity(t *testing.T) {
	ring, _ := problemLogRing(t, 2200, func(i int) slog.Level {
		if i%2 == 0 {
			return slog.LevelWarn
		}
		return slog.LevelInfo
	})
	at := func(i int) time.Time { return problemLogStart.Add(time.Duration(i) * time.Second) }
	// 1100 条警告淘汰最早的 100 条，剩下的从第 200 条日志开始。
	if got := ring.Recent(LogFilter{MinLevel: slog.LevelWarn, End: at(199)}); len(got) != 0 {
		t.Fatalf("应淘汰的警告仍有 %d 条", len(got))
	}
	kept := 0
	for from := 200; from < 2200; from += 200 {
		got := ring.Recent(LogFilter{MinLevel: slog.LevelWarn, Start: at(from), End: at(from + 199), Limit: MaxLogLimit})
		for i, record := range got {
			if want := int64(from + 198 - 2*i); record.Fields["count"] != want {
				t.Fatalf("从第 %d 条起的一段里，倒数第 %d 条警告为 %v，期望 %d", from, i+1, record.Fields["count"], want)
			}
		}
		kept += len(got)
	}
	if kept != LogCapacity {
		t.Fatalf("警告环留下 %d 条，期望 %d 条", kept, LogCapacity)
	}
}

// 警告在两个环里共用字段映射，读取时要复制：改动任一份返回值都不影响两个环。
func TestLogRingProblemSnapshotsAreIndependent(t *testing.T) {
	ring, history := problemLogRing(t, 1, func(int) slog.Level { return slog.LevelWarn })
	filters := map[string]LogFilter{
		"主环":  {Detail: true},
		"警告环": {MinLevel: slog.LevelWarn, Detail: true},
	}
	for changed, filter := range filters {
		record := ring.Recent(filter)[0]
		record.Fields["module"], record.Fields["added"] = "被改动", true
		record.Detail["msg"] = "被改动"
		for name, filter := range filters {
			if got := ring.Recent(filter); !reflect.DeepEqual(got, history) {
				t.Errorf("改动从%s读到的记录后，%s里变成 %+v，期望 %+v", changed, name, got, history)
			}
		}
	}
}
