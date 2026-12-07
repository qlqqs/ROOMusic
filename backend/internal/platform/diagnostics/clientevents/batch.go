// Package clientevents 管理浏览器端诊断：页面上传记录的校验、屏蔽、入库、额度与清理，在线页面的推送通道，以及管家现场检查的下发、等待与审计。
package clientevents

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

var (
	ErrInvalid    = errors.New("invalid client events")
	// 页面编号由前端 shared/lib/ids.ts 的 newPageId 生成，迁移 0165 的 CHECK 约束同一格式。
	pageIDPattern = regexp.MustCompile("^page-[0-9a-f]{16}$")
)

const retention = 30 * 24 * time.Hour

type Batch struct {
	Page   Page    `json:"page"`
	Events []Event `json:"events"`
}

type Page struct {
	PageID        string          `json:"page_id"`
	StartedAt     time.Time       `json:"started_at"`
	FrontendBuild *string         `json:"frontend_build"`
	UserAgent     *string         `json:"user_agent"`
	Origin        string          `json:"origin"`
	Environment   json.RawMessage `json:"environment"`
}

type Event struct {
	OccurredAt time.Time       `json:"occurred_at"`
	Kind       string          `json:"kind"`
	Route      string          `json:"route"`
	RequestID  *string         `json:"request_id"`
	Status     *int32          `json:"status"`
	Data       json.RawMessage `json:"data"`
}

func ValidPageID(id string) bool { return pageIDPattern.MatchString(id) }

func validKind(kind string) bool {
	switch kind {
	case "request", "request_summary", "stream", "error", "console", "resource", "media", "action", "notice", "environment", "dropped":
		return true
	}
	return false
}

func validRoute(route string) bool {
	return strings.HasPrefix(route, "/") && !strings.ContainsAny(route, "?#\x00\r\n") && utf8.RuneCountInString(route) <= 512
}

func jsonObject(raw json.RawMessage, maxBytes int) (map[string]any, error) {
	if len(raw) > maxBytes || !json.Valid(raw) {
		return nil, ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil || object == nil {
		return nil, ErrInvalid
	}
	return object, nil
}

// prepare 在进入事务前完成整批校验和脱敏，减少并发上报的锁等待。
func (s *Service) prepare(batch *Batch, now time.Time) ([]bool, error) {
	p := &batch.Page
	if !ValidPageID(p.PageID) || p.StartedAt.IsZero() || p.FrontendBuild == nil || p.UserAgent == nil || p.Origin == "" ||
		len(batch.Events) < 1 || len(batch.Events) > 200 {
		return nil, ErrInvalid
	}
	environment, err := jsonObject(p.Environment, 16<<10)
	if err != nil {
		return nil, err
	}
	p.Environment, err = json.Marshal(redactValue(environment))
	if err != nil {
		return nil, err
	}
	p.Origin = diagnostics.RedactCredentials(p.Origin)
	build := diagnostics.RedactCredentials(*p.FrontendBuild)
	agent := diagnostics.RedactCredentials(*p.UserAgent)
	p.FrontendBuild, p.UserAgent = &build, &agent

	warn := make([]bool, len(batch.Events))
	for i := range batch.Events {
		e := &batch.Events[i]
		if !validRoute(e.Route) || !validKind(e.Kind) || e.OccurredAt.Before(now.Add(-retention)) || e.OccurredAt.After(now.Add(5*time.Minute)) {
			return nil, ErrInvalid
		}
		data, err := jsonObject(e.Data, 96<<10)
		if err != nil {
			return nil, err
		}
		warn[i] = isReportedError(*e, data)
		maskPrivateBodies(e.Route, data)
		e.Data, err = json.Marshal(redactValue(data))
		if err != nil {
			return nil, err
		}
		e.Route = diagnostics.RedactCredentials(e.Route)
		if e.RequestID != nil {
			id := diagnostics.RedactCredentials(*e.RequestID)
			e.RequestID = &id
		}
	}
	return warn, nil
}

func isReportedError(e Event, data map[string]any) bool {
	switch e.Kind {
	case "error", "media", "resource":
		return true
	case "request":
		if e.Status == nil || *e.Status < 200 || *e.Status >= 300 {
			return true
		}
		outcome, _ := data["outcome"].(string)
		return outcome != "" && outcome != "ok"
	}
	return false
}
