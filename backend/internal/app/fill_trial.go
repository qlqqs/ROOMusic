package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/sources"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

const correctionCacheKey = "curation-correction"

type FillOptions struct {
	Limit int  `json:"limit"`
	Batch int  `json:"batch"`
	Probe bool `json:"probe_hints"`
}
type fillAttempt struct {
	Items  []string       `json:"items"`
	Answer string         `json:"raw_answer"`
	Usage  provider.Usage `json:"usage"`
	Error  string         `json:"error,omitempty"`
}
type fillDirectory struct {
	ID   string `json:"directory_id"`
	Path string `json:"path"`
}
type fillModelInput struct {
	ID          string                 `json:"item_id"`
	Digest      string                 `json:"digest"`
	Directories []fillDirectory        `json:"directories"`
	Releases    []curation.FillRelease `json:"releases"`
}

type fillReportInput struct {
	curation.FillItem
	ShortID string            `json:"short_item_id"`
	IDs     map[string]string `json:"id_map"`
}

type fillRow struct {
	slots        map[curation.FillSlot]string
	reconcile    model.CorrectionReconcile
	submitted    []fillSubmittedField
	MissingCells int `json:"missing_cells,omitempty"`
	modelInput   fillModelInput
	Sample       []curation.FillSample `json:"sample"`
	Input        fillReportInput       `json:"input"`
	Attempts     []int                 `json:"attempts"`
	Raw          json.RawMessage       `json:"raw_row,omitempty"`
	Error        string                `json:"error,omitempty"`
	Checks       []curation.FillCheck  `json:"checks"`
	Hints        []fillHintResult      `json:"hints"`
}
type fillHintResult struct {
	curation.FillHint
	Error string             `json:"error,omitempty"`
	Probe *program.FillProbe `json:"probe,omitempty"`
}
type fillRate struct {
	Total  int      `json:"total"`
	Passed int      `json:"passed"`
	Rate   *float64 `json:"rate"`
}
type FillSummary struct {
	Items             int                 `json:"items"`
	Fields            map[string]fillRate `json:"fields"`
	Reasons           map[string]int      `json:"rejections"`
	Swaps             int                 `json:"field_swaps"`
	Different         int                 `json:"scan_differences"`
	Local             int                 `json:"local_hints"`
	Memory            int                 `json:"memory_hints"`
	Probe             *fillRate           `json:"hint_probe,omitempty"`
	Found             int                 `json:"hints_found"`
	InputTokens       int64               `json:"input_tokens"`
	OutputTokens      int64               `json:"output_tokens"`
	CachedInputTokens int64               `json:"cached_input_tokens"`
	CacheWriteTokens  int64               `json:"cache_write_tokens"`
	MissingUsage      int                 `json:"calls_without_complete_usage"`
}
type FillReport struct {
	Options  FillOptions   `json:"options"`
	Albums   []fillRow     `json:"albums"`
	Attempts []fillAttempt `json:"attempts"`
	Summary  FillSummary   `json:"summary"`
}

type fillTrial struct {
	db     *sql.DB
	api    *stewardapi.Handlers
	finder program.FillFinder
}

func (t fillTrial) run(ctx context.Context, o FillOptions) (FillReport, error) {
	var r FillReport
	if o.Limit < 1 || o.Batch < 1 {
		return r, errors.New("limit 和 batch 必须为正数")
	}
	tx, err := t.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return r, errors.New("无法开始只读试填事务")
	}
	defer tx.Rollback()
	items, err := curation.LoadFillItems(ctx, tx, o.Limit)
	if err != nil {
		return r, errors.New("读取试填样本失败")
	}
	r.Options = o
	r.Albums = make([]fillRow, len(items))
	r.Attempts = []fillAttempt{}
	var actor, model string
	var requestBudget int64
	if len(items) > 0 {
		if err = tx.QueryRowContext(ctx, `SELECT coalesce(enabled_by::text,''),model,max_request_tokens FROM curation_settings WHERE id=1`).Scan(&actor, &model, &requestBudget); err != nil || actor == "" {
			return r, errors.New("缺少整理模型开启者")
		}
	}
	for i, item := range items {
		r.Albums[i] = newFillRow(item, i+1)
	}
	var evidence map[string]catalog.CurationEvidence
	if o.Probe {
		var ids []string
		for _, item := range items {
			for _, rel := range item.Releases {
				ids = append(ids, rel.ID)
			}
		}
		evidence, err = catalog.LoadCurationEvidence(ctx, tx, ids)
		if err != nil {
			return r, errors.New("读取线索核对证据失败")
		}
	}
	if err = tx.Commit(); err != nil {
		return r, errors.New("结束只读试填事务失败")
	}
	for batch := range slices.Chunk(r.Albums, o.Batch) {
		if err := t.batch(ctx, actor, model, requestBudget, batch, &r); err != nil {
			return r, err
		}
	}
	if o.Probe {
		for i := range r.Albums {
			for j := range r.Albums[i].Hints {
				h := &r.Albums[i].Hints[j]
				if h.Error != "" {
					continue
				}
				if ctx.Err() != nil {
					return r, ctx.Err()
				}
				e, ok := evidence[h.Release]
				if !ok {
					h.Error = "release_changed"
					continue
				}
				p, err := program.ProbeFillHint(sources.WithBackground(ctx, t.permitMusicBrainz), e, h.FillHint, t.finder)
				if err != nil {
					p.Reason = "query_failed"
				}
				h.Probe = &p
			}
		}
	}
	r.Summary = summarizeFill(r)
	return r, ctx.Err()
}

// 报告保留真实输入和短号对照，模型只接收单独的短编号视图。
func newFillRow(item curation.FillItem, number int) fillRow {
	short := "i" + strconv.Itoa(number)
	ids := map[string]string{short: item.ID}
	m := fillModelInput{ID: short, Digest: item.Digest, Releases: slices.Clone(item.Releases)}
	for i, dir := range item.Directories {
		id := "d" + strconv.Itoa(i+1)
		ids[id] = dir
		m.Directories = append(m.Directories, fillDirectory{ID: id, Path: dir})
	}
	fileNumber := 0
	for i := range m.Releases {
		r := &m.Releases[i]
		id := "r" + strconv.Itoa(i+1)
		ids[id] = r.ID
		r.ID = id
		r.Files = slices.Clone(r.Files)
		for j := range r.Files {
			fileNumber++
			f := &r.Files[j]
			id := "f" + strconv.Itoa(fileNumber)
			ids[id] = f.ID
			f.ID = id
		}
	}
	return fillRow{modelInput: m, Input: fillReportInput{FillItem: item, ShortID: short, IDs: ids}, Sample: item.Sample, Checks: []curation.FillCheck{}, Hints: []fillHintResult{}}
}

func (input fillReportInput) resolve(id, prefix string) string {
	if !strings.HasPrefix(id, prefix) {
		return ""
	}
	return input.IDs[id]
}
func (input fillReportInput) restore(p curation.FillField) curation.FillField {
	if p.Source.File != "" {
		p.Source.File = input.resolve(p.Source.File, "f")
		if p.Source.File == "" {
			p.Source.DecodeError = "unknown_source_file"
		}
	}
	if p.Source.Directory != "" {
		p.Source.Directory = input.resolve(p.Source.Directory, "d")
		if p.Source.Directory == "" {
			p.Source.DecodeError = "unknown_source_directory"
		}
	}
	if strings.HasPrefix(p.Target, "r") {
		p.Target = input.resolve(p.Target, "r")
	} else {
		p.Target = input.resolve(p.Target, "f")
	}
	return p
}

func fillCallError(err error) (code string, retry bool, after time.Duration) {
	var unavailable *stewardapi.ModelUnavailable
	var failure *provider.Error
	switch {
	case errors.Is(err, stewardapi.ErrFillToolReply):
		return "invalid_batch", false, 0
	case errors.Is(err, stewardapi.ErrFillOutputLimit):
		return "output_limit", false, 0
	case errors.As(err, &unavailable):
		return unavailable.Reason, false, 0
	case errors.As(err, &failure):
		class := failure.BackgroundClass()
		if class == "temporary" || (class == "request_rejected" && failure.StatusCode >= 500 && failure.StatusCode < 600) {
			if failure.RetryDelay != nil {
				after = *failure.RetryDelay
			}
			return "temporary", true, after
		}
		return class, false, 0
	default:
		return "model_request_failed", false, 0
	}
}

func (t fillTrial) batch(ctx context.Context, actor, model string, requestBudget int64, rows []fillRow, report *FillReport) error {
	items := make([]fillModelInput, len(rows))
	ids := make([]string, len(rows))
	for i, row := range rows {
		items[i] = row.modelInput
		ids[i] = row.Input.ID
	}
	input, err := json.Marshal(items)
	if err != nil {
		return err
	}
	var answerRows map[string]json.RawMessage
	var code string
	var previousDelay time.Duration
	schemaTooLarge := fillBatchSchema(items).size().exceedsLimits()
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		a := fillAttempt{Items: ids}
		var retry bool
		var delay time.Duration
		if schemaTooLarge {
			a.Error = "request_budget"
		} else {
			a.Answer, a.Usage, err = t.api.FillTrialText(ctx, actor, model, fillTrialPrompt+fillTextFormat, string(input), requestBudget)
			if err != nil {
				a.Error, retry, delay = fillCallError(err)
			} else if answerRows, err = fillItemRows(a.Answer); err != nil {
				a.Error = "invalid_batch"
			}
		}
		code = a.Error
		for i := range rows {
			rows[i].Attempts = append(rows[i].Attempts, len(report.Attempts))
		}
		report.Attempts = append(report.Attempts, a)
		if err := ctx.Err(); err != nil {
			return err
		}
		if !retry || attempt >= 2 {
			break
		}
		delay = max(delay, previousDelay+300*time.Millisecond)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		previousDelay = delay
	}
	if code != "" {
		chunk := len(rows)
		switch {
		case schemaTooLarge, code == "output_limit", code == "invalid_batch":
			chunk = (len(rows) + 1) / 2
		case code == "request_budget":
			chunk = 1
		}
		if chunk < len(rows) {
			for part := range slices.Chunk(rows, chunk) {
				if err := t.batch(ctx, actor, model, requestBudget, part, report); err != nil {
					return err
				}
			}
			return nil
		}
		for i := range rows {
			rows[i].Error = code
		}
		return nil
	}
	bindFillRows(rows, answerRows, false)
	return nil
}

// 只校验当前对象的键；字段及出处各自解码，错误留在对应层。
func fillObject(raw json.RawMessage, allowed ...string) (map[string]json.RawMessage, bool) {
	m, ok := fillObjectEntries(raw)
	if !ok {
		return nil, false
	}
	for key, value := range m {
		if value == nil || len(allowed) > 0 && !slices.Contains(allowed, key) {
			return nil, false
		}
	}
	return m, true
}

func fillStringArray(raw json.RawMessage, out *[]string) bool {
	var entries []*string
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return false
	}
	for _, entry := range entries {
		if entry == nil {
			return false
		}
		*out = append(*out, *entry)
	}
	return true
}

func validToolFillHints(raw json.RawMessage) bool {
	var entries []json.RawMessage
	if json.Unmarshal(raw, &entries) != nil || entries == nil {
		return false
	}
	for _, entry := range entries {
		m, ok := fillObject(entry, "release_id", "origin", "title", "artist")
		var s string
		if !ok || !fillString(m["release_id"], &s) || !fillString(m["title"], &s) || !fillString(m["artist"], &s) || !fillString(m["origin"], &s) || s != "local" {
			return false
		}
	}
	return true
}

func readFillHints(raw json.RawMessage) ([]curation.FillHint, bool) {
	var entries []json.RawMessage
	if raw != nil && json.Unmarshal(raw, &entries) != nil {
		return nil, false
	}
	hints := make([]curation.FillHint, len(entries))
	for i, entry := range entries {
		d := json.NewDecoder(bytes.NewReader(entry))
		d.DisallowUnknownFields()
		if httpserver.UniqueJSONObject(entry) != nil || d.Decode(&hints[i]) != nil {
			return nil, false
		}
	}
	return hints, true
}

// 只读当前一层，重复键记作 nil，供批次解析单独报告重复项号。
func fillObjectEntries(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	items := map[string]json.RawMessage{}
	for d.More() {
		key, err := d.Token()
		var value json.RawMessage
		if err != nil || d.Decode(&value) != nil {
			return nil, false
		}
		id := key.(string)
		if _, duplicate := items[id]; duplicate {
			value = nil
		}
		items[id] = value
	}
	end, err := d.Token()
	return items, err == nil && end == json.Delim('}')
}

func fillReplyObject(answer string, keys ...string) (map[string]json.RawMessage, bool) {
	body := strings.TrimSpace(answer)
	if fence, content, ok := strings.Cut(body, "\n"); ok && (fence == "```" || strings.EqualFold(fence, "```json")) {
		if raw, closed := strings.CutSuffix(content, "\n```"); closed {
			body = strings.TrimSpace(raw)
		}
	}
	raw := json.RawMessage(body)
	if !json.Valid(raw) {
		return nil, false
	}
	return fillObject(raw, keys...)
}

func fillItemRows(answer string) (map[string]json.RawMessage, error) {
	obj, ok := fillReplyObject(answer, "items")
	if ok {
		if items, valid := fillObjectEntries(obj["items"]); valid {
			return items, nil
		}
	}
	return nil, errors.New("批次答复格式无效")
}

func bindFillRows(rows []fillRow, answers map[string]json.RawMessage, toolReply bool) {
	for i := range rows {
		row := &rows[i]
		raw, found := answers[row.Input.ShortID]
		if !found {
			row.Error = "missing_row"
			continue
		}
		if raw == nil {
			row.Error = "duplicate_row"
			continue
		}
		row.Raw = raw
		m, ok := fillObject(raw)
		var digest string
		if !ok || !fillString(m["digest"], &digest) || digest == "" {
			row.Error = "invalid_row"
			continue
		}
		if digest != row.Input.Digest {
			row.Error = "digest_mismatch"
			continue
		}
		hints, validHints := readFillHints(m["hints"])
		if !validHints || toolReply && !validToolFillHints(m["hints"]) || !row.bindCells(m, toolReply) {
			row.Error = "invalid_row"
			continue
		}
		nids := 0
		for j, h := range hints {
			h.Release = row.Input.resolve(h.Release, "r")
			hr := fillHintResult{FillHint: h}
			if h.MBID != "" {
				nids++
			}
			switch {
			case !slices.ContainsFunc(row.Input.Releases, func(r curation.FillRelease) bool { return r.ID == h.Release }):
				hr.Error = "unknown_hint_release"
			case h.Origin != "local" && h.Origin != "memory":
				hr.Error = "invalid_hint_origin"
			case j >= 5 || nids > 3 && h.MBID != "":
				hr.Error = "hint_limit"
			case h.MBID == "" && strings.TrimSpace(h.Title+h.Artist) == "":
				hr.Error = "empty_hint"
			}
			row.Hints = append(row.Hints, hr)
		}
	}
}

func summarizeFill(r FillReport) FillSummary {
	s := FillSummary{Items: len(r.Albums), Fields: map[string]fillRate{}, Reasons: map[string]int{}}
	for _, name := range curation.FillFieldNames() {
		s.Fields[name] = fillRate{}
	}
	if r.Options.Probe {
		s.Probe = &fillRate{}
	}
	for _, a := range r.Attempts {
		if a.Usage.InputTokens != nil {
			s.InputTokens += *a.Usage.InputTokens
		}
		if a.Usage.OutputTokens != nil {
			s.OutputTokens += *a.Usage.OutputTokens
		}
		if a.Usage.CachedInputTokens != nil {
			s.CachedInputTokens += *a.Usage.CachedInputTokens
		}
		if a.Usage.CacheWriteTokens != nil {
			s.CacheWriteTokens += *a.Usage.CacheWriteTokens
		}
		if a.Usage.InputTokens == nil || a.Usage.OutputTokens == nil {
			s.MissingUsage++
		}
	}
	for _, row := range r.Albums {
		if row.Error != "" {
			s.Reasons[row.Error]++
		}
		differences := map[[2]string]bool{}
		for _, c := range row.Checks {
			if !c.Accepted {
				s.Reasons[c.Reason]++
			}
			if c.Carried {
				continue
			}
			rate, known := s.Fields[c.Field]
			if !known {
				continue
			}
			rate.Total++
			if c.Accepted {
				rate.Passed++
			}
			ratio := float64(rate.Passed) / float64(rate.Total)
			rate.Rate = &ratio
			s.Fields[c.Field] = rate
			if c.Different {
				differences[[2]string{c.Target, c.Field}] = true
			}
		}
		s.Different += len(differences)
		for _, rel := range row.Input.Releases {
			title, artist := rel.Scan["album"], rel.Scan["album_artist"]
			if title != "" && artist != "" && title != artist {
				swapped := func(field, val string) bool {
					return slices.ContainsFunc(row.Checks, func(c curation.FillCheck) bool { return c.Target == rel.ID && c.Field == field && c.Value == val })
				}
				if swapped("album", artist) && swapped("album_artist", title) {
					s.Swaps++
				}
			}
		}
		for _, h := range row.Hints {
			if h.Error != "" {
				s.Reasons[h.Error]++
				continue
			}
			if h.Origin == "local" {
				s.Local++
			} else {
				s.Memory++
			}
			if h.Probe != nil {
				s.Probe.Total++
				if h.Probe.Found {
					s.Found++
				}
				if h.Probe.Passed {
					s.Probe.Passed++
				} else {
					s.Reasons[h.Probe.Reason]++
				}
			}
		}
	}
	if s.Probe != nil && s.Probe.Total > 0 {
		ratio := float64(s.Probe.Passed) / float64(s.Probe.Total)
		s.Probe.Rate = &ratio
	}
	return s
}

// ServeFillTrial 仅由进程入口的私有 Unix 套接字调用。
func (a *App) ServeFillTrial(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.URL.Path != "/fill-trial" {
		http.NotFound(w, r)
		return
	}
	if a.trial.api == nil || a.trial.db == nil {
		http.Error(w, "整理模型服务不可用", 503)
		return
	}
	var o FillOptions
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&o) != nil || o.Limit < 1 || o.Batch < 1 {
		http.Error(w, "试填参数无效", 400)
		return
	}
	report, err := a.trial.run(r.Context(), o)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(report)
}

func (t fillTrial) permitMusicBrainz(ctx context.Context) error {
	var enabled bool
	err := t.db.QueryRowContext(ctx, `SELECT coalesce((SELECT enabled FROM curation_source_settings WHERE source='musicbrainz'),true)`).Scan(&enabled)
	if err != nil || !enabled {
		return errors.New("MusicBrainz 来源不可用")
	}
	return nil
}

func (l backgroundLauncher) CorrectionText(ctx context.Context, actor, name string, budget, day int64, items []curation.FillItem) (model.CorrectionReply, error) {
	var reply model.CorrectionReply
	rows := make([]fillRow, len(items))
	input := make([]fillModelInput, len(items))
	for i, item := range items {
		rows[i] = newFillRow(item, i+1)
		input[i] = rows[i].modelInput
	}
	schema := fillAnswerSchema(input)
	if schema == nil {
		reply.Code = "request_budget"
		return reply, nil
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return reply, err
	}
	req := stewardapi.FillTrialRequest{
		System: fillTrialPrompt, TextFormat: fillTextFormat, Budget: budget, RemainingDay: day,
		CacheKey:                correctionCacheKey,
		SkipMessagesSystemCache: true,
		Messages:                []provider.Message{fillTextMessage(provider.RoleUser, string(raw))},
		Tool:                    &provider.ToolDefinition{Name: "submit_corrections", Description: "按本批的范围编号和摘要提交逐字段的本地出处及名字线索。", InputSchema: schema, Strict: true},
	}
	first, err := l.api.FillTrialMessages(ctx, actor, name, req)
	addFillUsage(&reply, first)
	if err != nil {
		if ctx.Err() != nil {
			return reply, ctx.Err()
		}
		code, _, _ := fillCallError(err)
		switch code {
		case "request_budget", "output_limit", "daily_limit", "empty_reply", "invalid_batch":
			reply.Code = code
		default:
			reply.Failure = backgroundFailure(err)
			if code == "temporary" && reply.Failure != nil {
				reply.Failure.Class = code
			}
			if reply.Failure == nil {
				reply.Failure = &curation.ModelFailure{Class: "temporary", Message: "模型调用失败"}
			}
		}
		return reply, nil
	}
	if reply.Code = bindCorrectionReply(rows, first); reply.Code != "" {
		return reply, nil
	}
	if err := l.repairFillAnswers(ctx, actor, name, req, first, rows, &reply); err != nil {
		return reply, err
	}
	for _, r := range rows {
		r.reconcile.MissingCells = r.MissingCells
		reply.Rows = append(reply.Rows, model.CorrectionRow{Checks: r.Checks, Slots: r.slots, Reconcile: r.reconcile, Error: r.Error})
	}
	return reply, nil
}

func bindCorrectionReply(rows []fillRow, answer stewardapi.FillTrialReply) string {
	if strings.TrimSpace(answer.Answer) == "" {
		return "empty_reply"
	}
	parsed, err := fillItemRows(answer.Answer)
	if err != nil {
		return "invalid_batch"
	}
	bindFillRows(rows, parsed, answer.Call != nil)
	return ""
}

func addFillUsage(reply *model.CorrectionReply, call stewardapi.FillTrialReply) {
	if call.Sent {
		reply.Calls++
	}
	usage := call.Usage
	if usage.InputTokens != nil {
		reply.Input += *usage.InputTokens
	}
	if usage.OutputTokens != nil {
		reply.Output += *usage.OutputTokens
	}
	if usage.CachedInputTokens != nil {
		reply.Cached += *usage.CachedInputTokens
	}
	if usage.CacheWriteTokens != nil {
		reply.CacheWrite += *usage.CacheWriteTokens
	}
}
