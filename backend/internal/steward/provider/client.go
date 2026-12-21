package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/egress"
)

const (
	maxRequestAttempts = 5 // 包含首次请求。
	retryBaseDelay     = 300 * time.Millisecond
	retryMaxDelay      = 3 * time.Second
	retryBudget        = 10 * time.Second
)

type adapter struct {
	client   *http.Client
	endpoint string
	key      string
	protocol Protocol
}

type throttleObserverKey struct{}

// WithThrottleObserver 让后台调度器在主模型或审查模型结束 429、503 重试后暂停领取。
// 等待时长为零表示立即恢复，负值表示端点未给出可解析的 Retry-After。
func WithThrottleObserver(ctx context.Context, observe func(time.Duration)) context.Context {
	return context.WithValue(ctx, throttleObserverKey{}, observe)
}

func retryAfterDelay(header string, now time.Time) time.Duration {
	header = strings.TrimSpace(header)
	if seconds, err := strconv.ParseUint(header, 10, 64); err == nil {
		return time.Duration(min(seconds, uint64(math.MaxInt64/int64(time.Second)))) * time.Second
	}
	date, err := http.ParseTime(header)
	if err != nil {
		return -1
	}
	return max(0, date.Sub(now))
}

// NewOpenAI 创建 Chat Completions 适配器，只使用传入的客户端。
func NewOpenAI(client *http.Client, endpoint, key string) (Provider, error) {
	return newAdapter(client, endpoint, key, ProtocolOpenAI)
}

// NewMessages 创建 Messages 适配器，使用调研核实的 2026-10-21 版本。
func NewMessages(client *http.Client, endpoint, key string) (Provider, error) {
	return newAdapter(client, endpoint, key, ProtocolMessages)
}

// NewResponses 创建 Responses 适配器，复用调用方提供的出站客户端。
func NewResponses(client *http.Client, endpoint, key string) (Provider, error) {
	return newAdapter(client, endpoint, key, ProtocolResponses)
}

func newAdapter(client *http.Client, endpoint, key string, protocol Protocol) (*adapter, error) {
	if client == nil {
		return nil, failure(ErrorOther, 0, "必须传入 HTTP 客户端", "")
	}
	if _, err := parseEndpoint(endpoint); err != nil {
		return nil, err
	}
	return &adapter{client: client, endpoint: endpoint, key: key, protocol: protocol}, nil
}

func (a *adapter) Stream(ctx context.Context, request Request) (Stream, error) {
	if request.Model == "" || request.MaxOutputTokens < 0 {
		return nil, failure(ErrorOther, 0, "模型名或最大输出 token 数无效", "")
	}
	return a.compatibleStream(ctx, request)
}

func (a *adapter) openStream(ctx context.Context, request Request) (Stream, error) {
	encoded, _, err := a.encodeRequest(request)
	if err != nil {
		return nil, err
	}
	return a.openEncodedStream(ctx, request, encoded)
}

func (a *adapter) openEncodedStream(ctx context.Context, request Request, encoded []byte) (Stream, error) {
	var parser streamParser
	resource := "chat/completions"
	switch a.protocol {
	case ProtocolMessages:
		resource = "messages"
		parser = newMessagesParser(request)
	case ProtocolResponses:
		resource = "responses"
		parser = &responsesParser{}
	default:
		parser = &openAIParser{calls: make(map[int]*callFragments)}
	}
	address, err := endpointURL(a.endpoint, a.protocol, resource)
	if err != nil {
		return nil, err
	}
	requestCtx, cancel := context.WithCancel(ctx)
	response, err := a.do(requestCtx, http.MethodPost, address, encoded)
	if err != nil {
		cancel()
		return nil, err
	}
	stream := newStream(ctx, requestCtx, cancel, response, parser, a.key)
	if ctx.Value(singleAttemptKey{}) == true {
		now := time.Now()
		if delay := upstreamDelay(response.Header, now); delay != nil {
			return &recoveryStream{Stream: stream, retryAt: now.Add(*delay)}, nil
		}
	}
	return stream, nil
}

// 流中途失败仍遵守建立流时收到的上游恢复时刻。
type recoveryStream struct {
	Stream
	retryAt time.Time
}

func (s *recoveryStream) Next() (Event, error) {
	event, err := s.Stream.Next()
	var failure *Error
	if errors.As(err, &failure) && failure.BackgroundClass() == "temporary" {
		delay := max(0, time.Until(s.retryAt))
		if failure.RetryDelay == nil || delay > *failure.RetryDelay {
			failure.RetryDelay = &delay
		}
	}
	return event, err
}

func (a *adapter) encodeRequest(r Request) ([]byte, string, error) {
	var body map[string]any
	var err error
	var cacheField string
	switch a.protocol {
	case ProtocolMessages:
		var marked bool
		body, marked, err = messagesRequest(r)
		if marked {
			cacheField = "cache_control"
		}
	case ProtocolResponses:
		body, err = responsesRequest(r)
	default:
		body, err = a.openAIRequest(r)
	}
	if err != nil {
		return nil, "", err
	}
	if _, ok := body["prompt_cache_key"]; ok {
		cacheField = "prompt_cache_key"
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, "", failure(ErrorOther, 0, "请求包含无效 JSON", "")
	}
	return encoded, cacheField, nil
}

// EncodeRequest 按协议与端点已知的能力编码实际请求体。
func EncodeRequest(protocol Protocol, endpoint string, request Request) ([]byte, error) {
	a := adapter{protocol: protocol, endpoint: endpoint}
	encoded, _, err := a.encodeRequest(a.cachedRequest(request))
	return encoded, err
}

// RequestTokens 使用所选协议的实际序列化内容估算上下文开销。
// 缓存键及其带出的缓存标记不是模型输入，不计入，同一提示有无会话编号估算相同。
func RequestTokens(protocol Protocol, endpoint string, request Request) (int64, error) {
	request.MaxOutputTokens, request.PromptCacheKey = 0, ""
	messages, count := withoutImages(request.Messages)
	request.Messages = messages
	raw, err := EncodeRequest(protocol, endpoint, request)
	if err != nil {
		return 0, err
	}
	return countClasses(string(raw)).tokens() + count*1600, nil
}

type classes struct {
	letters, digits, runs, punct, space, cjk, other, mixed int64
}

func countClasses(text string) classes {
	var counts classes
	var lower, upper, digits int64
	finishRun := func() {
		letters := lower + upper
		if letters+digits == 0 {
			return
		}
		counts.runs++
		if letters+digits > 16 && (lower > 0 && upper > 0 || letters > 0 && digits > 0) {
			counts.mixed += letters + digits
		} else {
			counts.letters += letters
			counts.digits += digits
		}
		lower, upper, digits = 0, 0, 0
	}
	for _, char := range text {
		switch {
		case char >= 'a' && char <= 'z':
			lower++
			continue
		case char >= 'A' && char <= 'Z':
			upper++
			continue
		case char >= '0' && char <= '9':
			digits++
			continue
		}
		finishRun()
		switch {
		case char == ' ' || char == '\n':
			counts.space++
		case char < 128:
			counts.punct++
		case char >= 0x2E80 && char <= 0x9FFF, char >= 0xF900 && char <= 0xFAFF, char >= 0xFF00 && char <= 0xFFEF:
			counts.cjk++
		default:
			counts.other++
		}
	}
	finishRun()
	return counts
}

func (counts classes) tokens() int64 {
	twentieths := 5*counts.letters + 4*counts.runs + 10*(counts.punct+counts.mixed) + 6*counts.space
	return counts.digits + counts.cjk + counts.other + (twentieths+19)/20
}

type singleAttemptKey struct{}

func SingleAttempt(ctx context.Context) context.Context {
	return context.WithValue(ctx, singleAttemptKey{}, true)
}

func upstreamDelay(header http.Header, now time.Time) *time.Duration {
	delay := retryAfterDelay(header.Get("Retry-After"), now)
	for _, key := range []string{"x-ratelimit-reset-requests", "x-ratelimit-reset-tokens"} {
		if d, err := time.ParseDuration(header.Get(key)); err == nil {
			delay = max(delay, d)
		}
	}
	for _, key := range []string{"anthropic-ratelimit-requests-reset", "anthropic-ratelimit-tokens-reset", "anthropic-ratelimit-input-tokens-reset", "anthropic-ratelimit-output-tokens-reset"} {
		if t, err := time.Parse(time.RFC3339, header.Get(key)); err == nil {
			delay = max(delay, max(0, t.Sub(now)))
		}
	}
	if delay < 0 {
		return nil
	}
	return &delay
}

// BackgroundRetry 共享同一模型步骤的发起次数及时间预算。
func BackgroundRetry(err error, attempt int, started time.Time) (time.Duration, bool) {
	var failure *Error
	if !errors.As(err, &failure) || failure.BackgroundClass() != "temporary" || attempt >= maxRequestAttempts {
		return 0, false
	}
	delay := min(retryBaseDelay<<(attempt-1), retryMaxDelay)
	if failure.RetryDelay != nil {
		delay = *failure.RetryDelay
	}
	return delay, delay <= time.Until(started.Add(retryBudget))
}

func (a *adapter) do(ctx context.Context, method, address string, body []byte) (*http.Response, error) {
	deadline := time.Now().Add(retryBudget)
	for attempt := 1; ; attempt++ {
		response, err := a.send(ctx, method, address, body)
		if err != nil {
			return nil, err
		}
		status := response.StatusCode
		if status >= 200 && status < 300 {
			return response, nil
		}
		if ctx.Value(singleAttemptKey{}) == true {
			delay := upstreamDelay(response.Header, time.Now())
			err := a.readFailure(ctx, response)
			var failure *Error
			if errors.As(err, &failure) {
				failure.RetryDelay = delay
			}
			return nil, err
		}
		if status != http.StatusTooManyRequests && status != http.StatusServiceUnavailable {
			return nil, a.readFailure(ctx, response)
		}

		retryAfter := retryAfterDelay(response.Header.Get("Retry-After"), time.Now())
		delay := retryAfter
		if delay < 0 {
			delay = min(retryBaseDelay<<(attempt-1), retryMaxDelay)
		}
		if attempt < maxRequestAttempts && delay <= time.Until(deadline) {
			select {
			case <-ctx.Done():
				response.Body.Close()
				return nil, contextFailure(ctx.Err(), status)
			case <-time.After(delay):
			}
			if time.Now().Before(deadline) {
				response.Body.Close()
				continue
			}
		}
		if err := ctx.Err(); err != nil {
			response.Body.Close()
			return nil, contextFailure(err, status)
		}
		if observe, _ := ctx.Value(throttleObserverKey{}).(func(time.Duration)); observe != nil {
			observe(retryAfter)
		}
		return nil, a.readFailure(ctx, response)
	}
}

func (a *adapter) send(ctx context.Context, method, address string, body []byte) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, failure(ErrorOther, 0, "无法构造端点请求", "")
	}
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "text/event-stream")
	}
	if a.key != "" {
		// Messages 官方、Ollama 云端和 LM Studio 都接受 Bearer；DeepSeek
		// 的调研只核实了 x-api-key，因此只在该预设上使用它。
		if a.protocol == ProtocolMessages && request.URL.Hostname() == "api.deepseek.com" {
			request.Header.Set("x-api-key", a.key)
		} else {
			request.Header.Set("Authorization", "Bearer "+a.key)
		}
	}
	if a.protocol == ProtocolMessages {
		request.Header.Set("anthropic-version", "2026-10-21")
	}
	response, err := a.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, contextFailure(ctx.Err(), 0)
		}
		if isTimeout(err) {
			return nil, failure(ErrorTimeout, 0, "模型端点请求超时", "")
		}
		// net/http 的原始错误可能包含 URL 或非法请求头的值，不能作为公开 cause。
		if errors.Is(err, egress.ErrDenied) {
			return nil, failure(ErrorEgressDenied, 0, "出站地址不允许", "")
		}
		var redirect *RedirectError
		if errors.As(err, &redirect) {
			classified := failure(ErrorOther, redirect.StatusCode, redirect.Error(), a.key)
			classified.Class = "configuration"
			return nil, classified
		}
		return nil, failure(ErrorUnreachable, 0, "无法连接模型端点或建立传输", "")
	}
	return response, nil
}

func (a *adapter) readFailure(ctx context.Context, response *http.Response) error {
	defer response.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if ctx.Err() != nil {
		return contextFailure(ctx.Err(), response.StatusCode)
	}
	if isTimeout(readErr) {
		return failure(ErrorTimeout, response.StatusCode, "读取模型端点响应超时", "")
	}
	if readErr != nil && len(data) == 0 {
		data = []byte("无法读取端点错误响应")
	}
	return responseFailure(response.StatusCode, data, a.key)
}

func normalizedArguments(raw string) (json.RawMessage, error) {
	if len(bytes.TrimSpace([]byte(raw))) == 0 {
		raw = "{}"
	}
	if !json.Valid([]byte(raw)) {
		return nil, failure(ErrorInvalidResponse, 0, "工具参数不是完整的合法 JSON", "")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(raw)); err != nil {
		return nil, failure(ErrorInvalidResponse, 0, "工具参数无法编码", "")
	}
	return json.RawMessage(compact.Bytes()), nil
}

func finishEvent(protocol Protocol, raw string) Event {
	reason := FinishOther
	if protocol == ProtocolOpenAI {
		switch raw {
		case "stop":
			reason = FinishNormal
		case "tool_calls":
			reason = FinishToolCalls
		case "length":
			reason = FinishOutputLimit
		}
	} else {
		switch raw {
		case "end_turn", "stop_sequence":
			reason = FinishNormal
		case "pause_turn":
			reason = FinishPause
		case "tool_use":
			reason = FinishToolCalls
		case "max_tokens", "model_context_window_exceeded":
			reason = FinishOutputLimit
		}
	}
	return Event{Type: EventDone, Finish: &Finish{Reason: reason, RawReason: raw}}
}
