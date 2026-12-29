package diagnostics

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	LogCapacity     = 1000
	DefaultLogLimit = 100
	MaxLogLimit     = 200
)

// LogRecord 保存白名单字段和供管理员管家读取的凭据脱敏详情。
type LogRecord struct {
	severity slog.Level
	Time     time.Time         `json:"time"`
	Level    string            `json:"level"`
	Fields   map[string]any    `json:"fields"`
	Detail   map[string]string `json:"detail,omitempty"`
}

type LogFilter struct {
	MinLevel   slog.Leveler
	Level      string
	Module     string
	Start, End time.Time
	Limit      int
	Detail     bool
}

// problemsOnly 报告筛选结果是否只可能是警告及以上。
func (f LogFilter) problemsOnly() bool {
	return f.MinLevel != nil && f.MinLevel.Level() >= slog.LevelWarn ||
		f.Level == slog.LevelWarn.String() || f.Level == slog.LevelError.String()
}

// LogRing 在内存里保留最近的日志。problems 只收警告及以上：每个请求都有一条访问日志，
// 客户端整库同步时几秒就能把 recent 换一遍，较早的警告要从 problems 读。
type LogRing struct {
	mu       sync.Mutex
	recent   logBuffer
	problems logBuffer
	errors   chan LogRecord
	disk     atomic.Pointer[rollingLog]
}

type logBuffer struct {
	records     [LogCapacity]LogRecord
	next, count int
}

func (b *logBuffer) add(record LogRecord) {
	b.records[b.next] = record
	b.next = (b.next + 1) % LogCapacity
	b.count = min(b.count+1, LogCapacity)
}

// newest 返回倒数第 i 条，0 是最新的一条。
func (b *logBuffer) newest(i int) LogRecord {
	return b.records[(b.next-1-i+LogCapacity)%LogCapacity]
}

func NewLogRing() *LogRing { return &LogRing{errors: make(chan LogRecord, 32)} }

type diagnosisContextKey struct{}

// DuringDiagnosis 标记调查产生的日志，仍照常写入输出和诊断环。
func DuringDiagnosis(ctx context.Context) context.Context {
	return context.WithValue(ctx, diagnosisContextKey{}, true)
}

func (r *LogRing) Errors() <-chan LogRecord { return r.errors }

// Recent 返回最新在前的独立快照；写入遇到读取锁时丢弃该次环记录。
func (r *LogRing) Recent(filter LogFilter) []LogRecord {
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultLogLimit
	}
	if limit > MaxLogLimit {
		limit = MaxLogLimit
	}
	var minLevel slog.Level
	if filter.MinLevel != nil {
		minLevel = filter.MinLevel.Level()
	}
	source := &r.recent
	if filter.problemsOnly() {
		source = &r.problems
	}
	r.mu.Lock()
	result := make([]LogRecord, 0, limit)
	for i := 0; i < source.count && len(result) < limit; i++ {
		record := source.newest(i)
		if filter.MinLevel != nil && record.severity < minLevel {
			continue
		}
		if filter.Level != "" && record.Level != filter.Level {
			continue
		}
		if filter.Module != "" && record.Fields["module"] != filter.Module {
			continue
		}
		if !filter.Start.IsZero() && record.Time.Before(filter.Start) {
			continue
		}
		if !filter.End.IsZero() && record.Time.After(filter.End) {
			continue
		}
		result = append(result, record)
	}
	r.mu.Unlock()
	// 入环后的字段不可变，在锁外复制可减少并发写入被丢弃的机会。
	for i := range result {
		result[i].Fields = maps.Clone(result[i].Fields)
		if filter.Detail {
			result[i].Detail = maps.Clone(result[i].Detail)
		} else {
			result[i].Detail = nil
		}
	}
	return result
}

type boundAttrs struct {
	groups []string
	attrs  []slog.Attr
}
type Handler struct {
	next   slog.Handler
	ring   *LogRing
	groups []string
	bound  []boundAttrs
}

func NewHandler(next slog.Handler, ring *LogRing) *Handler {
	if existing, ok := next.(*Handler); ok && existing.ring == ring {
		return existing
	}
	return &Handler{next: next, ring: ring}
}
func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}
func (h *Handler) Handle(ctx context.Context, record slog.Record) error {
	err := h.next.Handle(ctx, record)
	if disk := h.ring.disk.Load(); disk != nil {
		// 原 JSON Handler 已释放输出锁，此处才能通过同一 logger 发出告警。
		if failure := disk.failure.Swap(nil); failure != nil {
			disk.warnings.WarnContext(ctx, "持久日志写入失败", "event", "diagnostics.logfile.disabled", "error", failure.err)
		}
	}
	h.capture(ctx, record)
	return err
}
func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	copy := *h
	copy.next = h.next.WithAttrs(attrs)
	copy.bound = append(append([]boundAttrs(nil), h.bound...), boundAttrs{append([]string(nil), h.groups...), append([]slog.Attr(nil), attrs...)})
	return &copy
}
func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	copy := *h
	copy.next = h.next.WithGroup(name)
	copy.groups = append(append([]string(nil), h.groups...), name)
	return &copy
}
func (h *Handler) capture(ctx context.Context, record slog.Record) {
	// 诊断旁路的失败不得影响原日志与业务结果；不解析用户提供的 LogValuer。
	defer func() { _ = recover() }()
	fields := map[string]any{}
	var detail logDetail
	if _, fixed := fixedLogMessages[record.Message]; fixed {
		fields["msg"] = RedactFieldText(record.Message)
	} else {
		detail.add("msg", record.Message)
	}
	budget := 64
	add := func(groups []string, attr slog.Attr) {
		redactAttr(fields, &detail, strings.Join(groups, "."), attr, 0, &budget)
	}
	for _, bound := range h.bound {
		for _, attr := range bound.attrs {
			add(bound.groups, attr)
			if budget <= 0 {
				break
			}
		}
		if budget <= 0 {
			break
		}
	}
	record.Attrs(func(attr slog.Attr) bool { add(h.groups, attr); return budget > 0 })
	raw, err := json.Marshal(fields)
	if err != nil || len(raw) > 16*1024 {
		return
	}
	entry := LogRecord{severity: record.Level, Time: record.Time.UTC(), Level: record.Level.String(), Fields: fields, Detail: detail.values}
	if record.Level >= slog.LevelError && ctx.Value(diagnosisContextKey{}) == nil {
		notice := entry
		notice.Fields = maps.Clone(fields)
		notice.Detail = maps.Clone(entry.Detail)
		select {
		case h.ring.errors <- notice:
		default:
		}
	}
	if !h.ring.mu.TryLock() {
		return
	}
	defer h.ring.mu.Unlock()
	h.ring.recent.add(entry)
	if entry.severity >= slog.LevelWarn {
		h.ring.problems.add(entry)
	}
}
