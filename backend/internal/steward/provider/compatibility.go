package provider

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// 缓存只使用协议、基础地址和模型名。重新检测可覆盖运行中的能力结论。
type modelEndpoint struct {
	protocol        Protocol
	endpoint, model string
}

var outputCeilings, unsupportedEfforts, automaticTools, unsupportedStrict sync.Map
var unsupportedCacheKey, unsupportedCacheControl sync.Map

func (a *adapter) modelEndpoint(model string) modelEndpoint {
	return modelEndpoint{a.protocol, strings.TrimRight(a.endpoint, "/"), model}
}

func (a *adapter) cachedRequest(r Request) Request {
	id := a.modelEndpoint(r.Model)
	if disabled, ok := unsupportedCacheKey.Load(id); ok && disabled.(bool) {
		r.noCacheKey = true
	}
	if disabled, ok := unsupportedCacheControl.Load(id); ok && disabled.(bool) {
		r.noCacheControl = true
	}
	if disabled, ok := unsupportedStrict.Load(id); ok && disabled.(bool) && requestsStrict(r) {
		r = withoutStrict(r)
	}
	if _, ok := unsupportedEfforts.Load(id); ok {
		r.ReasoningEffort = ""
	}
	if a.protocol == ProtocolMessages {
		if r.MaxOutputTokens == 0 || r.MaxOutputTokens > 128000 {
			r.MaxOutputTokens = 128000
		}
	}
	if r.MaxOutputTokens > 0 {
		if v, ok := outputCeilings.Load(id); ok {
			r.MaxOutputTokens = min(r.MaxOutputTokens, v.(int))
		}
	}
	if _, ok := automaticTools.Load(id); ok && r.ForceTool != "" {
		r = withAutomaticTool(r)
	}
	return r
}

func requestsStrict(r Request) bool {
	return slices.ContainsFunc(r.Tools, func(d ToolDefinition) bool { return d.Strict })
}

func withoutStrict(r Request) Request {
	r.Tools = slices.Clone(r.Tools)
	for i := range r.Tools {
		r.Tools[i].omitStrict = r.Tools[i].Strict
		r.Tools[i].Strict = false
	}
	return r
}

type strictLoggerKey struct{}

// WithStrictSchemaLogger 让端点的严格模式与缓存能力事件进入调用方的日志。
func WithStrictSchemaLogger(ctx context.Context, logger *slog.Logger) context.Context {
	if logger == nil {
		logger = slog.Default()
	}
	return context.WithValue(ctx, strictLoggerKey{}, logger)
}

func (s *compatibleStream) recordStrict(supported bool) {
	id := s.adapter.modelEndpoint(s.request.Model)
	prior, seen := unsupportedStrict.LoadOrStore(id, !supported)
	if seen && (supported || prior.(bool) || !unsupportedStrict.CompareAndSwap(id, false, true)) {
		return
	}
	u, _ := parseEndpoint(id.endpoint)
	s.logger().InfoContext(s.ctx, "整理模型严格模式能力", "event", "curation.model.strict_schema", "host", u.Hostname(), "protocol", id.protocol, "supported", supported)
}

func (s *compatibleStream) logger() *slog.Logger {
	logger, _ := s.ctx.Value(strictLoggerKey{}).(*slog.Logger)
	if logger == nil {
		logger = slog.Default()
	}
	return logger
}

func (s *compatibleStream) recordCacheCapability(supported bool) {
	cache := &unsupportedCacheKey
	if s.cacheField == "cache_control" {
		cache = &unsupportedCacheControl
	}
	id := s.adapter.modelEndpoint(s.request.Model)
	prior, seen := cache.LoadOrStore(id, !supported)
	if seen {
		if !supported && !prior.(bool) {
			cache.Store(id, true)
		}
		return
	}
	u, _ := parseEndpoint(id.endpoint)
	s.logger().InfoContext(s.ctx, "管家模型提示缓存能力", "event", "steward.model.cache_capability",
		"host", u.Hostname(), "protocol", id.protocol, "field", s.cacheField, "supported", supported)
}

func withAutomaticTool(r Request) Request {
	r.System += "\n必须调用工具 " + r.ForceTool + " 提交结果。"
	r.ForceTool = ""
	r.NativeSearch = false
	r.autoTool = true
	return r
}

var outputParameter = regexp.MustCompile(`max_tokens|max_completion_tokens|max_output_tokens|max(?:imum)? output tokens|output token limit|output limit|输出上限|输出 token`)

// 匹配数值在边界说明之前或之后的格式，避免把请求值或模型版本当成上限。
var upperBounds = []*regexp.Regexp{
	regexp.MustCompile(`(?:最多|上限(?:为|是)?|不能超过|不超过|最大值(?:为|是)?)\s*[:：]?\s*([0-9][0-9,]*)`),
	regexp.MustCompile(`(?:range|in)\s*\[\s*[0-9]+\s*,\s*([0-9][0-9,]*)\s*\]`),
	regexp.MustCompile(`(?:at most|at or below|up to|less than or equal to|<=|(?:cannot|must not|may not) exceed|between [0-9,]+ and|>)\s*([0-9][0-9,]*)`),
	regexp.MustCompile(`(?:maximum|max|limit|supports?)\s*(?:allowed |supported )?(?:value |(?:number of )?(?:allowed )?(?:output )?tokens? )?(?:of|is|:|=)?\s*([0-9][0-9,]*)`),
	regexp.MustCompile(`([0-9][0-9,]*)\s+(?:maximum|max(?: output)? tokens|(?:output )?tokens (?:maximum|max)|is the (?:maximum|limit))`),
	regexp.MustCompile(`(?:max_tokens|output tokens?)\s+(?:must be|should be)\s+(?:between [0-9,]+ and )?([0-9][0-9,]*) or (?:less|fewer)`),
}
var outputRejection = regexp.MustCompile(`exceed|too (?:large|high)|maximum|at most|up to|must be (?:less|between|<=?)|<=|greater than|limit|大于|超过|最多|上限|range|or (?:less|fewer)|>`)
var effortParameter = regexp.MustCompile(`reasoning[._ ]effort|output_config|\beffort\b|\badaptive\b|\bthinking\b|(?:unsupported parameter|unknown parameter|unrecognized request argument supplied).{0,5}reasoning\b`)
var forcedChoice = regexp.MustCompile(`tool_choice|forced? tool|forcing tool|forc(?:ed|ing) (?:a |specific )?tool`)

func lowerOutputLimit(message string, current int, usedExact bool) (int, bool) {
	if usedExact || !outputParameter.MatchString(message) || !outputRejection.MatchString(message) || strings.Contains(message, "context window") || strings.Contains(message, "context length") {
		return 0, false
	}
	for _, pattern := range upperBounds {
		for _, m := range pattern.FindAllStringSubmatch(message, -1) {
			n, err := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
			if err == nil && n > 0 && n < current {
				return n, true
			}
		}
	}
	for _, n := range []int{64000, 32000, 8192} {
		if n < current {
			return n, false
		}
	}
	return 0, false
}

// 有些端点先返回 HTTP 200，再以首个 SSE 事件拒绝参数。只在首个事件交给调用方之前协商。
type compatibleStream struct {
	Stream
	ctx                   context.Context
	cancel                context.CancelFunc
	adapter               *adapter
	request               Request
	cacheField            string
	first, exact, lowered bool
}

func (s *compatibleStream) Close() error {
	// 各次实际 HTTP 流都绑定这个父上下文；Close 可与 Next 并发调用。
	s.cancel()
	return nil
}

func (s *compatibleStream) Next() (Event, error) {
	for {
		event, err := s.Stream.Next()
		if !s.first {
			return event, err
		}
		if err == nil {
			s.first = false
			if s.cacheField != "" {
				s.recordCacheCapability(true)
			}
			if requestsStrict(s.request) {
				s.recordStrict(true)
			}
			if s.lowered {
				outputCeilings.Store(s.adapter.modelEndpoint(s.request.Model), s.request.MaxOutputTokens)
			}
			return event, nil
		}
		if !s.adjust(err) {
			return Event{}, err
		}
		if err := s.open(); err != nil {
			return Event{}, err
		}
	}
}

func (s *compatibleStream) open() error {
	for {
		encoded, field, err := s.adapter.encodeRequest(s.request)
		if err != nil {
			return err
		}
		s.cacheField = field
		stream, err := s.adapter.openEncodedStream(s.ctx, s.request, encoded)
		if err == nil {
			s.Stream = stream
			return nil
		}
		if !s.adjust(err) {
			return err
		}
	}
}

func parameterRejection(e *Error) bool {
	return (e.Kind == ErrorOther || e.Kind == ErrorToolUnsupported) && e.Class != "provider_quota" && e.Class != "content_too_long" && (e.StatusCode == 400 || e.StatusCode == 422 || e.StatusCode == 200)
}

func (s *compatibleStream) adjust(err error) bool {
	var rejection *Error
	if s.ctx.Err() != nil || !errors.As(err, &rejection) || !parameterRejection(rejection) {
		return false
	}
	message := strings.ToLower(rejection.Message + " " + rejection.parameter)
	r := &s.request
	id := s.adapter.modelEndpoint(r.Model)
	switch {
	case s.cacheField != "" && slices.Contains(cacheParameter.FindAllString(message, -1), s.cacheField):
		s.recordCacheCapability(false)
		if s.cacheField == "prompt_cache_key" {
			r.noCacheKey = true
		} else {
			r.noCacheControl = true
		}
	case forcedChoice.MatchString(message):
		if r.ForceTool == "" {
			return false
		}
		automaticTools.Store(id, true)
		*r = withAutomaticTool(*r)
	case rejection.parameter == "reasoning" || effortParameter.MatchString(message):
		if r.ReasoningEffort == "" || strings.Contains(message, "thinking block") || strings.Contains(message, "thinking.signature") {
			return false
		}
		unsupportedEfforts.Store(id, true)
		r.ReasoningEffort = ""
	case outputParameter.MatchString(message):
		n, parsed := lowerOutputLimit(message, r.MaxOutputTokens, s.exact)
		if n == 0 {
			return false
		}
		s.exact, s.lowered = parsed, true
		r.MaxOutputTokens = n
	case requestsStrict(*r) && (strings.Contains(message, "strict") || rejection.StatusCode == 400 || rejection.StatusCode == 422):
		s.recordStrict(false)
		*r = withoutStrict(*r)
	default:
		return false
	}
	return true
}

func (a *adapter) compatibleStream(ctx context.Context, r Request) (Stream, error) {
	if a.protocol != ProtocolMessages && r.PromptCacheKey == "" && r.ReasoningEffort == "" && r.ForceTool == "" && !requestsStrict(r) {
		return a.openStream(ctx, r)
	}
	ctx, cancel := context.WithCancel(ctx)
	stream := &compatibleStream{ctx: ctx, cancel: cancel, adapter: a, request: a.cachedRequest(r), first: true}
	if err := stream.open(); err != nil {
		cancel()
		return nil, err
	}
	return stream, nil
}
