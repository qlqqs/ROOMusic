package clientevents

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"image/jpeg"
	"slices"
	"time"
)

// 现场检查：后端把固定的只读检查项经页面的推送通道发下去，等页面回传结果。检查不在页面上提示，每次都写审计表。

var (
	ErrProbeInvalid  = errors.New("invalid probe request")
	ErrPageNotFound  = errors.New("client page not found")
	ErrPageOffline   = errors.New("client page offline")
	ErrProbeTimeout  = errors.New("client page did not respond")
	ErrProbeNotFound = errors.New("probe not found")
)

// ProbeChecks 是页面能执行的全部检查项，与前端 shared/diagnostics/probe.ts 的 PROBE_CHECKS 一致。
var ProbeChecks = []string{"fetch", "page", "cache", "storage", "player", "resources", "console", "environment", "screenshot"}

const (
	// ProbeWait 是等页面回传的上限；前端的总时限（probe.ts 的 TOTAL_BUDGET_MS）比它短，留出回传时间。
	ProbeWait = 20 * time.Second
	// MaxProbeResult 与前端 probe.ts 的 RESULT_LIMIT 一致（按 UTF-8 字节）。
	MaxProbeResult     = 1 << 20
	MaxProbeScreenshot = 2 << 20
)

type ProbeFetch struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Accept string `json:"accept,omitempty"`
}

type ProbeRequest struct {
	PageID         string
	Checks         []string
	Fetch          *ProbeFetch
	RequestedBy    string
	ConversationID string
}

type ProbeResult struct {
	ProbeID    string
	PageID     string
	Results    json.RawMessage
	Screenshot []byte
}

type waiter struct {
	owner  pageOwner
	result chan ProbeResult
}

func validProbe(request ProbeRequest) bool {
	if !ValidPageID(request.PageID) || len(request.Checks) == 0 {
		return false
	}
	for _, check := range request.Checks {
		if !slices.Contains(ProbeChecks, check) {
			return false
		}
	}
	wantsFetch := slices.Contains(request.Checks, "fetch")
	if wantsFetch != (request.Fetch != nil) {
		return false
	}
	if request.Fetch != nil {
		method := request.Fetch.Method
		if (method != "GET" && method != "HEAD") || !probePath(request.Fetch.Path) || len(request.Fetch.Accept) > 256 {
			return false
		}
	}
	return true
}

// Probe 下发一次现场检查并等待结果，至多 20 秒。审计行在下发前写入，结束时更新状态。
func (p *Pages) Probe(ctx context.Context, request ProbeRequest) (ProbeResult, error) {
	request.Checks = slices.Compact(slices.Sorted(slices.Values(request.Checks)))
	if !validProbe(request) {
		return ProbeResult{}, ErrProbeInvalid
	}
	var owner string
	err := p.db.QueryRowContext(ctx, `SELECT user_id FROM client_diagnostic_pages WHERE page_id=$1`, request.PageID).Scan(&owner)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ProbeResult{}, ErrPageNotFound
		}
		return ProbeResult{}, err
	}
	key := pageOwner{owner, request.PageID}
	var conversation any
	if request.ConversationID != "" {
		conversation = request.ConversationID
	}
	var probeID string
	if err := p.db.QueryRowContext(ctx, `INSERT INTO client_diagnostic_probes (id,page_id,page_user_id,requested_by,conversation_id,checks,status)
		VALUES (gen_random_uuid(),$1,$2,$3,$4,$5,'pending') RETURNING id::text`, request.PageID, owner, request.RequestedBy, conversation, request.Checks).Scan(&probeID); err != nil {
		return ProbeResult{}, err
	}
	command, err := json.Marshal(struct {
		ProbeID string      `json:"probe_id"`
		Checks  []string    `json:"checks"`
		Fetch   *ProbeFetch `json:"fetch,omitempty"`
	}{probeID, request.Checks, request.Fetch})
	if err != nil {
		p.finish(probeID, "failed", "encode")
		return ProbeResult{}, err
	}

	w := &waiter{owner: key, result: make(chan ProbeResult, 1)}
	sent := p.dispatch(key, probeID, w, command)
	defer func() {
		p.mu.Lock()
		delete(p.waiting, probeID)
		p.mu.Unlock()
	}()
	if !sent {
		p.finish(probeID, "failed", "page_offline")
		return ProbeResult{}, ErrPageOffline
	}
	timer := time.NewTimer(ProbeWait)
	defer timer.Stop()
	select {
	case result := <-w.result:
		p.finish(probeID, "completed", "")
		return result, nil
	case <-timer.C:
		p.finish(probeID, "timeout", "")
		return ProbeResult{}, ErrProbeTimeout
	case <-ctx.Done():
		p.finish(probeID, "failed", "canceled")
		return ProbeResult{}, ctx.Err()
	}
}

// dispatch 登记等待者并把指令交给页面最新的一条推送通道；通道不在或已满时不下发。
func (p *Pages) dispatch(key pageOwner, probeID string, w *waiter, command []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	connections := p.connections[key]
	if len(connections) == 0 {
		return false
	}
	select {
	case connections[len(connections)-1].commands <- command:
		p.waiting[probeID] = w
		return true
	default:
		return false
	}
}

// finish 在调用方上下文结束后也要写审计状态，所以用独立的短超时。
func (p *Pages) finish(probeID, status, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var errorText any
	if reason != "" {
		errorText = reason
	}
	_, _ = p.db.ExecContext(ctx, `UPDATE client_diagnostic_probes SET status=$2, completed_at=now(), error=$3 WHERE id=$1 AND status='pending'`, probeID, status, errorText)
}

// validJPEG 只读文件头里的尺寸，不解码整张图。
func validJPEG(data []byte) bool {
	if len(data) > MaxProbeScreenshot {
		return false
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	return err == nil && config.Width > 0 && config.Height > 0
}

// Deliver 接收页面回传的结果：检查必须发给这个用户的这个页面且仍在等待。结果按入库规则再屏蔽一遍。
func (p *Pages) Deliver(userID, probeID string, raw []byte, screenshot []byte) error {
	var body struct {
		PageID  string         `json:"page_id"`
		Results map[string]any `json:"results"`
	}
	if len(raw) > MaxProbeResult || json.Unmarshal(raw, &body) != nil || body.Results == nil {
		return ErrProbeInvalid
	}
	if screenshot != nil && !validJPEG(screenshot) {
		return ErrProbeInvalid
	}
	p.mu.Lock()
	w, ok := p.waiting[probeID]
	if ok && (w.owner.userID != userID || w.owner.pageID != body.PageID) {
		ok = false
	}
	if ok {
		delete(p.waiting, probeID)
	}
	p.mu.Unlock()
	if !ok {
		return ErrProbeNotFound
	}
	for name, item := range body.Results {
		if object, isObject := item.(map[string]any); isObject && name == "fetch" {
			maskPrivateFetch(object)
		}
		body.Results[name] = redactValue(item)
	}
	results, err := json.Marshal(body.Results)
	if err != nil {
		return ErrProbeInvalid
	}
	w.result <- ProbeResult{ProbeID: probeID, PageID: body.PageID, Results: results, Screenshot: screenshot}
	return nil
}
