package app

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

type fillTestObject = map[string]any

// 合成模型和提示例子按同一输入格式还原公共标签，以文件编号引用出处。
func (m *fillModelInput) UnmarshalJSON(data []byte) error {
	type plain fillModelInput
	var wire struct {
		plain
		Releases []struct {
			curation.FillRelease
			Common map[string][]string `json:"common_tags"`
		} `json:"releases"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*m = fillModelInput(wire.plain)
	for _, entry := range wire.Releases {
		for i := range entry.Files {
			f := &entry.Files[i]
			if len(entry.Common) > 0 && f.Tags == nil {
				f.Tags = map[string][]string{}
			}
			maps.Copy(f.Tags, entry.Common)
		}
		m.Releases = append(m.Releases, entry.FillRelease)
	}
	return nil
}

func fillTestRow(item fillModelInput, fields ...curation.FillField) fillTestObject {
	row := fillTestObject{"digest": item.Digest}
	curation.WalkFillSlots(item.Releases, func(slot curation.FillSlot, index int) {
		target, ok := row[slot.Target].(fillTestObject)
		if !ok {
			target = fillTestObject{}
			row[slot.Target] = target
		}
		if index >= 0 {
			roles, ok := target["role_credits"].(fillTestObject)
			if !ok {
				roles = fillTestObject{}
				target["role_credits"] = roles
			}
			roles[strconv.Itoa(index)] = "无"
		} else {
			target[slot.Field] = "无"
		}
	})
	for _, f := range fields {
		s := f.Source
		kind, id, segment := "tag", s.File, 0
		switch {
		case s.Directory != "":
			kind, id, segment = "directory_path", s.Directory, *s.Segment
		case s.CueSegment != nil:
			kind, segment = "cue_path", *s.CueSegment
		case s.Segment != nil:
			kind, segment = "path", *s.Segment
		case s.Encoding != "":
			kind = "encoded_tag"
		}
		v := fillTestObject{"value": f.Value, "source": fillTestObject{"kind": kind, "id": id, "tag": s.Tag, "encoding": s.Encoding, "segment": segment, "quote": s.Quote}}
		target := row[f.Target].(fillTestObject)
		switch f.Field {
		case "genre", "artist", "album_artist", "alias":
			field := f.Field
			if field == "alias" {
				v["kind"] = "alias"
				if strings.HasPrefix(f.Target, "r") {
					field = "album_artist"
				} else {
					field = "artist"
				}
			} else if field != "genre" {
				v["kind"] = "name"
			}
			list, _ := target[field].([]any)
			target[field] = append(list, v)
		default:
			target[f.Field] = v
		}
	}
	return row
}

func answerJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func fillTestReply(t *testing.T, item fillModelInput, fields ...curation.FillField) json.RawMessage {
	t.Helper()
	return answerJSON(t, fillTestObject{"items": fillTestObject{item.ID: fillTestRow(item, fields...)}})
}

func (q schedulerRequest) answerFill(t *testing.T, item fillModelInput, fields ...curation.FillField) {
	t.Helper()
	q.reply <- q.frame(t, map[string]string{"content": string(fillTestReply(t, item, fields...))}, "stop")
}

func TestBindFillAnswersIsolatesRows(t *testing.T) {
	makeRows := func() []fillRow {
		var rows []fillRow
		for i, album := range []struct{ id, digest, title string }{
			{"目录甲", "摘要甲", "雨天"}, {"目录乙", "摘要乙", "晴天"}, {"目录丙", "摘要丙", "雪天"},
		} {
			rows = append(rows, newFillRow(curation.FillItem{ID: album.id, Digest: album.digest, Releases: []curation.FillRelease{{
				ID: album.id + "发行", Files: []curation.FillFile{{
					ID: album.id + "文件", Tags: map[string][]string{"ALBUM": {album.title}},
				}},
			}}}, i+1))
		}
		return rows
	}
	answer := func(digest, title string) json.RawMessage {
		m := makeRows()[0].modelInput
		m.Digest = digest
		return answerJSON(t, fillTestRow(m, curation.FillField{Target: "r1", Field: "album", Value: title, Source: curation.FillCitation{File: "f1", Tag: "ALBUM", Quote: title}}))
	}
	a, b, c := answer("摘要甲", "雨天"), answer("摘要乙", "晴天"), answer("摘要丙", "雪天")
	for _, tc := range []struct {
		name                  string
		second                json.RawMessage
		key, rowError, reason string
	}{
		{"乱序照样按项号绑定", b, "i2", "", ""},
		{"缺行", nil, "", "missing_row", ""},
		{"重复行", nil, "i2", "duplicate_row", ""},
		{"串行摘要", a, "i2", "digest_mismatch", ""},
		{"串行片段", answer("摘要乙", "雨天"), "i2", "", "quote_not_found"},
		{"长号不能绑定", b, "目录乙", "missing_row", ""},
		{"单行格式错", json.RawMessage(`{"digest":"摘要乙","extra":0}`), "i2", "invalid_row", ""},
		{"缺来源摘要", json.RawMessage(`{}`), "i2", "invalid_row", ""},
		{"重复行级键", json.RawMessage(`{"digest":"摘要乙","digest":"摘要乙"}`), "i2", "invalid_row", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := makeRows()
			answers := map[string]json.RawMessage{"i3": c, "i1": a}
			if tc.key != "" {
				answers[tc.key] = tc.second
			}
			bindFillRows(rows, answers, false)
			for i, r := range rows {
				rowError, reason := "", ""
				if i == 1 {
					rowError, reason = tc.rowError, tc.reason
				}
				if r.Error != rowError || rowError != "" && len(r.Checks) != 0 ||
					rowError == "" && (len(r.Checks) != 1 || r.Checks[0].Reason != reason || r.Checks[0].Accepted != (reason == "")) {
					t.Errorf("项 %s 错误 %q，核对 %+v", r.Input.ShortID, r.Error, r.Checks)
				}
			}
		})
	}
}

func TestBindFillAnswersIsolatesInvalidSources(t *testing.T) {
	item := curation.FillItem{ID: "混合范围", Digest: "混合摘要",
		Directories: []string{"曲库/夜航", "曲库/合成 [WEB]"},
		Releases: []curation.FillRelease{
			{ID: "发行甲", Files: []curation.FillFile{{ID: "文件甲", Path: "曲库/夜航/01.flac", Tags: map[string][]string{"TITLE": {"启程"}}}}},
			{ID: "发行乙", Files: []curation.FillFile{{ID: "文件乙", Path: "曲库/合成 [WEB]/整轨.flac", Cue: "曲库/合成 [WEB]/AB-102.cue"}}},
		},
	}
	for _, tc := range []struct{ name, source string }{
		{"混用目录和标签", `{"kind":"directory_path","id":"d1","tag":"TITLE","encoding":"","segment":1,"quote":"夜航"}`},
		{"重复出处键", `{"kind":"directory_path","id":"d1","tag":"","encoding":"","segment":1,"segment":1,"quote":"夜航"}`},
		{"未知出处键", `{"kind":"directory_path","id":"d1","tag":"","encoding":"","segment":1,"quote":"夜航","side":0}`},
		{"缺必填引文", `{"kind":"directory_path","id":"d1","tag":"","encoding":"","segment":1}`},
		{"段号类型错误", `{"kind":"directory_path","id":"d1","tag":"","encoding":"","segment":"1","quote":"夜航"}`},
		{"空引文键值", `{"kind":"directory_path","id":"d1","tag":"","encoding":"","segment":1,"quote":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := json.RawMessage(`{"digest":"混合摘要","r1":{"album":{"value":"夜航","source":{"kind":"directory_path","id":"d1","tag":"","encoding":"","segment":1,"quote":"夜航"}},
				"year":{"value":"2024","source":` + tc.source + `}},
				"f1":{"title":{"value":"启程","source":{"kind":"tag","id":"f1","tag":"TITLE","encoding":"","segment":0,"quote":"启程"}}},
				"r2":{"medium":{"value":"WEB","source":{"kind":"path","id":"f2","tag":"","encoding":"","segment":1,"quote":"[WEB]"}},
				"catalog_number":{"value":"AB-102","source":{"kind":"cue_path","id":"f2","tag":"","encoding":"","segment":2,"quote":"AB-102.cue"}}}}`)
			rows := []fillRow{newFillRow(item, 1)}
			bindFillRows(rows, map[string]json.RawMessage{"i1": raw}, false)
			row := rows[0]
			if row.Error != "" || len(row.Checks) != 5 {
				t.Fatalf("混合答复应保留整行和五个核对结果：%+v", row)
			}
			for i, want := range []struct{ target, field, file, directory, reason string }{
				{"发行甲", "album", "", "曲库/夜航", ""},
				{"发行甲", "year", "", "", "invalid_source"},
				{"文件甲", "title", "文件甲", "", ""},
				{"发行乙", "medium", "文件乙", "", ""},
				{"发行乙", "catalog_number", "文件乙", "", ""},
			} {
				check := row.Checks[i]
				if check.Target != want.target || check.Field != want.field || check.Source.File != want.file ||
					check.Source.Directory != want.directory || check.Reason != want.reason || check.Accepted != (want.reason == "") {
					t.Errorf("字段 %d 核对=%+v，期望 %+v", i, check, want)
				}
			}
		})
	}
}

func TestFillDirectoryEvidenceScope(t *testing.T) {
	item := curation.FillItem{ID: "范围甲", Digest: "摘要甲",
		Directories: []string{"上层/北窗", "上层/南窗"},
		Releases: []curation.FillRelease{
			{ID: "北窗发行", Files: []curation.FillFile{{ID: "北窗文件", Path: "上层/北窗/01.flac"}}},
			{ID: "南窗发行", Files: []curation.FillFile{{ID: "南窗文件", Path: "上层/南窗/01.flac"}}},
		},
	}
	other := curation.FillItem{ID: "范围乙", Digest: "摘要乙", Directories: []string{"别库/东窗", "别库/西窗", "别库/后窗"}}
	for _, tc := range []struct {
		name, target, field, directory, quote, reason string
		segment                                       int
	}{
		{"同目录的发行", "r1", "album", "d1", "北窗", "", 1},
		{"另一张发行引用本目录", "r2", "album", "d2", "南窗", "", 1},
		{"曲目引用目录", "f1", "title", "d1", "北窗", "invalid_source", 1},
		{"发行引用别的目录", "r2", "album", "d1", "北窗", "invalid_source", 1},
		{"目录不能作为字段目标", "d2", "album", "d2", "南窗", "invalid_source", 1},
		{"其他范围的短号", "r1", "album", "d3", "后窗", "unknown_source_directory", 1},
		{"段号越界", "r1", "album", "d1", "北窗", "unknown_path_segment", 2},
		{"引文只在其他段", "r1", "album", "d1", "北窗", "quote_not_found", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			field := curation.FillField{Target: tc.target, Field: tc.field, Value: tc.quote,
				Source: curation.FillCitation{Directory: tc.directory, Segment: &tc.segment, Quote: tc.quote}}
			rows := []fillRow{newFillRow(item, 1), newFillRow(other, 2)}
			m := rows[0].modelInput
			if tc.target == "d2" {
				field.Target = "r1"
			}
			row := fillTestRow(m, field)
			if tc.target == "d2" {
				row["d2"] = row["r1"]
			}
			bindFillRows(rows, map[string]json.RawMessage{"i1": answerJSON(t, row), "i2": answerJSON(t, fillTestRow(rows[1].modelInput))}, false)
			if tc.target == "d2" {
				if rows[0].Error != "invalid_row" {
					t.Fatal(rows[0].Error)
				}
				return
			}
			if rows[0].Error != "" || rows[1].Error != "" || len(rows[0].Checks) != 1 {
				t.Fatalf("两行绑定出错：%+v", rows)
			}
			got := rows[0].Checks[0]
			wantDirectory := rows[0].Input.IDs[tc.directory]
			if got.Reason != tc.reason || got.Accepted != (tc.reason == "") || got.Source.Directory != wantDirectory {
				t.Errorf("核对=%+v，期望目录 %q、原因 %q", got, wantDirectory, tc.reason)
			}
		})
	}
}

func TestFillModelItemRowsRejectsInvalidBatch(t *testing.T) {
	for _, reply := range []string{
		"", "模型说明", `[]`, `{"items":null}`, `{"items":[]}`,
		`{"items":[],"items":[]}`, `{"items":[],"extra":0}`, `{"items":[]} {}`, `{"items":[{}`,
	} {
		if rows, err := fillItemRows(reply); err == nil {
			t.Errorf("错误整批 %q 被接受为 %s", reply, rows)
		}
	}
}

func TestFillTrialShortIDMapping(t *testing.T) {
	item := curation.FillItem{
		ID: "范围原编号", Digest: "真实来源摘要",
		Directories: []string{"测试集/青い海/碟一", "测试集/青い海/碟二"},
		Releases: []curation.FillRelease{
			{ID: "发行甲原编号", Files: []curation.FillFile{
				{ID: "虚轨甲", Path: "测试集/青い海/碟一/整轨.cue#track-1@整轨.flac", Cue: "测试集/青い海/碟一/整轨.cue"},
				{ID: "虚轨乙", Path: "测试集/青い海/碟一/整轨.cue#track-2@整轨.flac", Cue: "测试集/青い海/碟一/整轨.cue"},
			}},
			{ID: "发行乙原编号", Files: []curation.FillFile{{ID: "文件丙", Path: "测试集/青い海/碟二/03 空.flac"}}},
		},
	}
	row := newFillRow(item, 7)
	want := map[string]string{
		"i7": item.ID, "d1": item.Directories[0], "d2": item.Directories[1],
		"r1": "发行甲原编号", "r2": "发行乙原编号",
		"f1": "虚轨甲", "f2": "虚轨乙", "f3": "文件丙",
	}
	model := row.modelInput
	if row.Input.ShortID != "i7" || model.ID != "i7" || model.Digest != item.Digest || !maps.Equal(row.Input.IDs, want) {
		t.Fatalf("编号或摘要错误 %+v %+v", row.Input, model)
	}
	if len(model.Releases) != 2 || model.Releases[0].ID != "r1" || model.Releases[1].ID != "r2" ||
		!slices.Equal(model.Directories, []fillDirectory{{"d1", item.Directories[0]}, {"d2", item.Directories[1]}}) ||
		model.Releases[0].Files[0].ID != "f1" || model.Releases[0].Files[1].ID != "f2" || model.Releases[1].Files[0].ID != "f3" ||
		model.Releases[0].Files[1].Cue != item.Releases[0].Files[1].Cue {
		t.Fatalf("模型编号或虚轨信息错误 %+v", model)
	}
	if row.Input.ID != want["i7"] || row.Input.Releases[1].ID != want["r2"] || row.Input.Releases[1].Files[0].ID != want["f3"] {
		t.Fatalf("真实输入被短号改写 %+v", row.Input)
	}
	seg := 1
	f := func(target, field, file, value string, index int, quote string) curation.FillField {
		return curation.FillField{Target: target, Field: field, Value: value, Source: curation.FillCitation{File: file, Segment: &index, Quote: quote}}
	}
	answer := fillTestRow(model,
		f("r1", "album", "f2", "青い海", seg, "青い海"), f("r2", "album", "f3", "青い海", seg, "青い海"), f("f3", "title", "f3", "空", 3, "03 空.flac"),
		f("r1", "year", "r1", "2024", seg, "2024"), f("r1", "label", "f4", "甲", seg, "甲"), f("r1", "edition", "虚轨甲", "乙", seg, "乙"))
	answer["hints"] = []curation.FillHint{{Release: "r2", Origin: "local", Title: "青い海"}, {Release: "f3", Origin: "memory", Title: "青い海"}}
	raw := answerJSON(t, answer)
	row.reportHints = true
	rows := []fillRow{row}
	bindFillRows(rows, map[string]json.RawMessage{"i7": raw}, false)
	got := rows[0]
	if got.Error != "" || string(got.Raw) != string(raw) || len(got.Checks) != 6 || len(got.Hints) != 2 {
		t.Fatalf("报告错误 %+v", got)
	}
	for i, expected := range []struct{ target, file, reason string }{
		{want["r1"], want["f2"], ""}, {want["r1"], "", "unknown_source_file"}, {want["r1"], "", "unknown_source_file"}, {want["r1"], "", "unknown_source_file"},
		{want["r2"], want["f3"], ""}, {want["f3"], want["f3"], ""},
	} {
		check := got.Checks[i]
		if check.Target != expected.target || check.Source.File != expected.file || check.Reason != expected.reason || check.Accepted != (expected.reason == "") {
			t.Errorf("第 %d 项 %+v，期望 %+v", i, check, expected)
		}
	}
	if got.Hints[0].Release != want["r2"] || got.Hints[0].Error != "" || got.Hints[1].Error != "unknown_hint_release" {
		t.Errorf("线索发行号还原错误 %+v", got.Hints)
	}
}

func TestSummarizeFillCountsChangedTargetsAndSwappedFields(t *testing.T) {
	check := func(target, field, value string, accepted, different bool, reason string) curation.FillCheck {
		return curation.FillCheck{
			FillField: curation.FillField{Target: target, Field: field, Value: value},
			Accepted:  accepted, Different: different, Reason: reason,
		}
	}
	summary := summarizeFill(FillReport{Albums: []fillRow{{
		Input: fillReportInput{FillItem: curation.FillItem{Releases: []curation.FillRelease{{
			ID: "发行", Scan: map[string]string{"album": "青い海", "album_artist": "白云"},
		}}}},
		Checks: []curation.FillCheck{
			check("甲", "artist", "青空", true, true, ""),
			check("甲", "artist", "雨", false, false, "quote_not_found"),
			check("甲", "artist", "白云", true, true, ""),
			check("乙", "artist", "青空", true, true, ""),
			check("发行", "album", "白云", false, false, "real_tag_replacement"),
			check("发行", "album_artist", "青い海", false, false, "real_tag_replacement"),
			check("目录", "group", "青い海", false, false, "invalid_target_or_field"),
		},
	}}})
	if _, ok := summary.Fields["group"]; ok || summary.Reasons["invalid_target_or_field"] != 1 {
		t.Fatalf("退役字段应只计入拒绝原因：%+v", summary)
	}
	count := summary.Fields["artist"]
	if summary.Different != 2 || summary.Swaps != 1 || count.Total != 4 || count.Passed != 3 || count.Rate == nil || *count.Rate != 0.75 ||
		summary.Reasons["quote_not_found"] != 1 || summary.Reasons["real_tag_replacement"] != 2 || summary.Fields["composer"].Rate != nil {
		t.Fatalf("汇总错误 %+v", summary)
	}
}

func TestSummarizeFillIncludesCacheUsage(t *testing.T) {
	count := func(n int64) *int64 { return &n }
	summary := summarizeFill(FillReport{Attempts: []fillAttempt{
		{Usage: provider.Usage{InputTokens: count(17), OutputTokens: count(5), CachedInputTokens: count(8), CacheWriteTokens: count(3)}},
		{Usage: provider.Usage{InputTokens: count(29), OutputTokens: count(7), CachedInputTokens: count(4), CacheWriteTokens: count(2)}},
		{Usage: provider.Usage{InputTokens: count(11), OutputTokens: count(1)}},
		{},
	}})
	if summary.InputTokens != 57 || summary.OutputTokens != 13 || summary.CachedInputTokens != 12 || summary.CacheWriteTokens != 5 || summary.MissingUsage != 1 {
		t.Fatalf("试填用量汇总错误：%+v", summary)
	}
}

func TestFillCallErrorClassification(t *testing.T) {
	delay := 2 * time.Second
	for _, tc := range []struct {
		name  string
		err   error
		code  string
		retry bool
		after time.Duration
	}{
		{"超时", &provider.Error{Kind: provider.ErrorTimeout}, "temporary", true, 0},
		{"连接失败", &provider.Error{Kind: provider.ErrorUnreachable}, "temporary", true, 0},
		{"流中断", &provider.Error{Kind: provider.ErrorStreamInterrupted}, "temporary", true, 0},
		{"上游暂时限流", &provider.Error{Kind: provider.ErrorRateLimit, StatusCode: 429, RetryDelay: &delay}, "temporary", true, delay},
		{"服务端失败", &provider.Error{Kind: provider.ErrorOther, StatusCode: 503}, "temporary", true, 0},
		{"服务端未单列的状态码", &provider.Error{Kind: provider.ErrorOther, StatusCode: 501}, "temporary", true, 0},
		{"额度耗尽", &provider.Error{Kind: provider.ErrorRateLimit, StatusCode: 429, Class: "provider_quota"}, "provider_quota", false, 0},
		{"认证失败", &provider.Error{Kind: provider.ErrorAuthentication, StatusCode: 401}, "configuration", false, 0},
		{"配置错误", &stewardapi.ModelUnavailable{Reason: "not_configured"}, "not_configured", false, 0},
		{"输出截断", stewardapi.ErrFillOutputLimit, "output_limit", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, retry, after := fillCallError(tc.err)
			if code != tc.code || retry != tc.retry || after != tc.after {
				t.Fatalf("失败分类 %q %v %v，期望 %q %v %v", code, retry, after, tc.code, tc.retry, tc.after)
			}
		})
	}
}

func TestPostgreSQLFillTrialSplitsInputBudget(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	f.update(t, "PUT", stewardBase+"/settings", map[string]string{"reasoning_effort": "low"})
	rows := []fillRow{
		newFillRow(curation.FillItem{ID: "合成甲", Digest: "摘要甲", Directories: []string{strings.Repeat("甲", 1000)}}, 1),
		newFillRow(curation.FillItem{ID: "合成乙", Digest: "摘要乙", Directories: []string{strings.Repeat("乙", 1000)}}, 2),
		newFillRow(curation.FillItem{ID: "合成超长项", Digest: "摘要超长项", Directories: []string{strings.Repeat("丙", 10000)}}, 3),
	}
	var budget int64
	for _, row := range rows[:2] {
		raw, err := json.Marshal([]fillModelInput{row.modelInput})
		requireCurationOK(t, err)
		n, err := provider.RequestTokens(provider.ProtocolOpenAI, f.endpoint, provider.Request{
			Model: "test-main", System: fillTrialPrompt + fillTextFormat + fillTrialHintRule, ReasoningEffort: "low",
			Messages: []provider.Message{{Role: provider.RoleUser, Content: []provider.ContentBlock{{Type: provider.BlockText, Text: string(raw)}}}},
		})
		requireCurationOK(t, err)
		budget = max(budget, n)
	}
	expected := []fillModelInput{rows[0].modelInput, rows[1].modelInput}
	var report FillReport
	done := make(chan error, 1)
	go func() {
		done <- f.application.app.trial.batch(t.Context(), f.admin.id, "", budget, 0, rows, &report)
	}()
	for _, item := range expected {
		q := f.next(t, false)
		var userText string
		requireCurationOK(t, json.Unmarshal(q.Messages[len(q.Messages)-1].Content, &userText))
		var input []fillModelInput
		requireCurationOK(t, json.Unmarshal([]byte(userText), &input))
		if len(input) != 1 || input[0].ID != item.ID || modelWireInput(q.wire) > budget || q.outputLimit() != 0 || q.ReasoningEffort != "low" {
			t.Fatalf("试填拆批请求项数=%d，输入估算=%d，输出上限=%d，强度=%q", len(input), modelWireInput(q.wire), q.outputLimit(), q.ReasoningEffort)
		}
		q.answerFill(t, item)
	}
	select {
	case err := <-done:
		requireCurationOK(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("试填预算检查未结束")
	}
	if len(report.Attempts) != 4 || report.Attempts[0].Error != "request_budget" || rows[0].Error != "" || rows[1].Error != "" || rows[2].Error != "request_budget" {
		t.Fatalf("试填拆批报告错误：尝试数=%d，各项错误=%q/%q/%q", len(report.Attempts), rows[0].Error, rows[1].Error, rows[2].Error)
	}
	requireCurationRuleRequestCount(t, f, 2)
}

func TestFillTrialPromptMatchesCorrectionEvidenceRules(t *testing.T) {
	for _, rule := range []string{"每项原样抄 digest", "items 按输入项号作键"} {
		if strings.Contains(fillTrialPrompt, rule) || !strings.Contains(fillTextFormat, rule) {
			t.Errorf("文本格式说明 %q 应只出现在文本路径", rule)
		}
	}
	for _, rule := range []string{
		"不联网，不凭记忆增字、翻译、校对或填写编号",
		"旧编码从 readings 选择 encoding 和 tag",
		"值须作为连续片段出现在引文里",
		"一人一行",
		"带 CV、Vo.、feat.、with 等角色标记的括注不是别名",
		"专辑名和曲名只可删去整段全为噪声词的括注",
		"其中一侧正好是本项已知的艺人名",
		"Single、EP、Live、Instrumental、Remix、Acoustic、Remaster、Remastered",
		"保留 feat.、ft.、with 等署名括注",
		"曲名还可去掉文件名开头的碟曲编号",
		"介质写介质名",
		curation.FillNoiseWords,
		"不填碟号、曲号",
		"角色署名单独按本文件 role_credits 的条目提交",
		"姓名和连接词交替拼回须逐字等于该条目的完整原文",
	} {
		if !strings.Contains(fillTrialPrompt, rule) {
			t.Errorf("修正提示词缺少核对规则 %q", rule)
		}
	}
}
