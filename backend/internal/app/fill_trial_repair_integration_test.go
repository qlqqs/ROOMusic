package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
)

// 每个回调只回答一次上游调用；多出的追问在此直接报错。
func runSlotModel(t *testing.T, f *schedulerFixture, item curation.FillItem, replies ...func(schedulerRequest)) model.CorrectionRow {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	type outcome struct {
		reply model.CorrectionReply
		err   error
	}
	done := make(chan outcome, 1)
	go func() {
		l := backgroundLauncher{api: f.application.app.trial.api}
		reply, err := l.CorrectionText(ctx, f.admin.id, "", 30000, -1, []curation.FillItem{item})
		done <- outcome{reply, err}
	}()
	for i, respond := range replies {
		select {
		case q := <-f.requests:
			respond(q)
		case got := <-done:
			t.Fatalf("模型调用提前结束，只发出 %d 次：%+v，%v", i, got.reply, got.err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	select {
	case got := <-done:
		requireCurationOK(t, got.err)
		if got.reply.Code != "" || got.reply.Failure != nil || len(got.reply.Rows) != 1 || got.reply.Rows[0].Error != "" {
			t.Fatalf("修正结果 %+v", got.reply)
		}
		return got.reply.Rows[0]
	case extra := <-f.requests:
		t.Fatalf("出现多余的模型请求：%s", extra.wire)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return model.CorrectionRow{}
}

func TestPostgreSQLFillStatusCombinedRepair(t *testing.T) {
	f := newSchedulerFixture(t, WithCurationModel(false, model.Options{}))
	f.configure(t, &f.admin)
	f.update(t, http.MethodPut, stewardBase+"/settings", map[string]any{"overrides": map[string]string{"tool_support": "supported"}})
	release, _ := seedCorrectionRelease(t, f.application, f.rootID, "合成目录", "扫描专辑")
	projectCorrections(t, f.application, release)
	f.enable(t)
	_, item := claimCorrection(t, f.writer)
	m := newFillRow(item, 1).modelInput
	artist := curation.FillSlot{Target: item.Releases[0].Files[0].ID, Field: "artist"}
	item.Previous = map[curation.FillSlot][]curation.FillCheck{artist: {{FillField: curation.FillField{Target: artist.Target, Field: "artist", Value: "旧模型艺名", Source: curation.FillCitation{File: artist.Target, Tag: "artist", Quote: "旧引文"}}, Accepted: true}}}
	var status map[string]map[string]any
	requireCurationOK(t, json.Unmarshal(fillTestStatus(m), &status))
	delete(status["r1"], "label")
	field := curation.FillField{Target: "r1", Field: "edition", Value: "合成目录", Source: curation.FillCitation{File: "f1", Quote: "合成目录", Segment: new(int)}}
	row := runSlotModel(t, f, item, func(q schedulerRequest) {
		if strings.Contains(string(q.wire), "旧模型艺名") || strings.Contains(string(q.wire), "旧引文") {
			t.Error("首轮请求包含上一轮的值或引文")
		}
		q.tool(t, "submit_corrections", map[string]any{"items": []any{answerRow(m, status, field)}})
	}, func(q schedulerRequest) {
		var feedback string
		requireCurationOK(t, json.Unmarshal(q.Messages[len(q.Messages)-1].Content, &feedback))
		for _, want := range []string{"missing_status", "r1.label", "status_conflict", "r1.edition", "旧模型艺名", "旧引文", "c1"} {
			if !strings.Contains(feedback, want) {
				t.Errorf("后续消息缺少 %q：%s", want, feedback)
			}
		}
		var wire struct {
			Tools []struct {
				Function struct {
					Parameters struct{ Properties map[string]json.RawMessage }
				}
			}
		}
		requireCurationOK(t, json.Unmarshal(q.wire, &wire))
		if len(wire.Tools) != 1 {
			t.Fatalf("后续工具数量 %d", len(wire.Tools))
		}
		props := wire.Tools[0].Function.Parameters.Properties
		if len(props) != 2 || props["items"] == nil || props["decisions"] == nil {
			t.Fatalf("合并修复 Schema：%v", props)
		}
		q.tool(t, "submit_corrections", map[string]any{"items": []any{answerRow(m, fillTestStatus(m, "r1.edition"), field)}, "decisions": map[string]string{"c1": "scan"}})
	})
	if row.Slots[artist] != "scan" || row.Reconcile.Reverted != 1 || len(row.Checks) != 1 || row.Checks[0].Field != "edition" || !row.Checks[0].Accepted || !row.Checks[0].Repaired {
		t.Fatalf("合并修复与决定未同时生效：%+v", row)
	}
	requireCurationRuleRequestCount(t, f, 2)
}

func TestPostgreSQLFillTrialCorrectionRepair(t *testing.T) {
	const toolName = "submit_corrections"
	const budget = 30_000
	for _, tc := range []struct {
		name       string
		support    string
		repair     bool
		dailyLimit bool
	}{
		{name: "工具答案定向修一次", support: "supported", repair: true},
		{name: "无工具时解析文本", support: "unsupported", repair: true},
		{name: "日余量不足", support: "supported", dailyLimit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSchedulerFixture(t, WithCurationModel(false, model.Options{}))
			f.configure(t, &f.admin)
			f.update(t, http.MethodPut, stewardBase+"/settings", map[string]any{"overrides": map[string]string{"tool_support": tc.support}})
			app := f.application
			release, track := seedCorrectionRelease(t, app, f.rootID, "海图", "扫描专辑")
			mustExec(t, app, `UPDATE tracks SET scan_tags='{"comments":[
				{"key":"COMMENT","value":"海图"},{"key":"COMMENT","value":"SYN-103"},
				{"key":"COMMENT","value":"CD+DVD"},{"key":"COMMENT","value":"初版"}]}' WHERE id=$1`, track)
			projectCorrections(t, app, release)
			f.enable(t)
			run, item := claimCorrection(t, f.writer)
			synthetic := func(fields ...string) json.RawMessage {
				var cells []string
				for _, field := range fields {
					f := repairField(json.RawMessage(field))
					cells = append(cells, f.Target+"."+f.Field)
				}
				status := fillTestStatus(newFillRow(item, 1).modelInput, cells...)
				return json.RawMessage(`{"items":[{"item_id":"i1","digest":"` + item.Digest + `","status":` + string(status) + `,"fields":[` + strings.Join(fields, ",") + `],"hints":[]}]}`)
			}
			const badQuote = `{"target":"r1","field":"label","value":"海图","source":{"file_id":"f1","tag":"COMMENT","quote":"原文没有这段"}}`
			const badID = `{"target":"r99","field":"catalog_number","value":"SYN-103","source":{"file_id":"f1","tag":"COMMENT","quote":"SYN-103"}}`
			const medium = `{"target":"r1","field":"medium","value":"CD+DVD","source":{"file_id":"f1","tag":"COMMENT","quote":"CD+DVD"}}`
			const undecodable = `{"target":"r1","field":"year","value":2024,"source":{"file_id":"f1","tag":"COMMENT","quote":"2024"}}`
			const good = `{"target":"r1","field":"edition","value":"初版","source":{"file_id":"f1","tag":"COMMENT","quote":"初版"}}`
			answer := func(q schedulerRequest, raw json.RawMessage) {
				t.Helper()
				if tc.support == "supported" {
					if len(q.Tools) != 1 || q.Tools[0].Function.Name != toolName ||
						!strings.Contains(string(q.ToolChoice), toolName) || strings.Contains(string(q.Messages[0].Content), "保留 item_id 与 digest") {
						t.Fatalf("工具修正请求的工具、选择器或提示不正确：%s", q.wire)
					}
					q.tool(t, toolName, raw)
				} else {
					if len(q.Tools) != 0 || len(q.ToolChoice) != 0 || !strings.Contains(string(q.Messages[0].Content), "保留 item_id 与 digest") {
						t.Fatalf("不支持工具时应请求文本 JSON：%s", q.wire)
					}
					q.reply <- q.frame(t, map[string]string{"content": string(raw)}, "stop")
				}
			}
			type outcome struct {
				reply model.CorrectionReply
				err   error
			}
			day := int64(-1)
			if tc.dailyLimit {
				day = budget + 100
			}
			done := make(chan outcome, 1)
			go func() {
				launcher := backgroundLauncher{api: app.app.trial.api}
				reply, err := launcher.CorrectionText(t.Context(), f.admin.id, "", budget, day, []curation.FillItem{item})
				done <- outcome{reply, err}
			}()
			first := f.nextModel(t, "test-main", tc.support == "supported")
			// 首轮仍有足够预算发出，结算后只剩一个 token，无法装入第二轮请求。
			if tc.dailyLimit {
				first.inputTokens = int(day) - 8
			}
			answer(first, synthetic(badQuote, badID, medium, undecodable, good))
			if tc.repair {
				second := f.nextModel(t, "test-main", tc.support == "supported")
				var feedback string
				requireCurationOK(t, json.Unmarshal(second.Messages[len(second.Messages)-1].Content, &feedback))
				for _, required := range []string{"quote_not_found", "invalid_target_or_field", "r99", "CD+DVD"} {
					if !strings.Contains(feedback, required) {
						t.Errorf("修复反馈缺少 %q：%s", required, feedback)
					}
				}
				if strings.Contains(feedback, "初版") {
					t.Errorf("已通过的版本说明出现在修复反馈：%s", feedback)
				}
				roles := []string{"system", "user", "assistant", "tool", "user"}
				if tc.support == "unsupported" {
					roles = []string{"system", "user", "assistant", "user"}
				}
				if len(second.Messages) != len(roles) {
					t.Fatalf("修复轮上下文 = %+v，期望角色 %v", second.Messages, roles)
				}
				for i, want := range roles {
					if second.Messages[i].Role != want {
						t.Errorf("修复轮消息 %d 角色 %q，期望 %q", i, second.Messages[i].Role, want)
					}
				}
				second.inputTokens = 23
				answer(second, synthetic(strings.Replace(badQuote, "原文没有这段", "海图", 1), strings.Replace(badID, "r99", "r1", 1), medium, undecodable))
			}
			var got outcome
			select {
			case got = <-done:
			case unexpected := <-f.requests:
				t.Fatalf("出现额外修复请求：%s", unexpected.wire)
			case <-t.Context().Done():
				t.Fatal(t.Context().Err())
			}
			requireCurationOK(t, got.err)
			reply := got.reply
			if reply.Code != "" || reply.Failure != nil || len(reply.Rows) != 1 || reply.Rows[0].Error != "" || len(reply.Rows[0].Checks) != 5 {
				t.Fatalf("修正结果 %+v", reply)
			}
			checks := reply.Rows[0].Checks
			input, output, calls := int64(13), int64(7), int32(1)
			if tc.repair {
				input, output, calls = 36, 14, 2
				for _, i := range []int{0, 1} {
					if !checks[i].Accepted || checks[i].Unverified {
						t.Errorf("修复轮应替换第 %d 条建议：%+v", i, checks[i])
					}
				}
			} else {
				input = int64(first.inputTokens)
				if checks[0].Reason != "quote_not_found" || !checks[0].Unverified || checks[1].Reason != "invalid_target_or_field" {
					t.Errorf("日余量不足时应保留首轮结果：%+v", checks)
				}
			}
			requireCurationRuleRequestCount(t, f, calls)
			if reply.Input != input || reply.Output != output {
				t.Errorf("用量 = %d/%d，期望 %d/%d", reply.Input, reply.Output, input, output)
			}
			for i, c := range checks {
				if c.Repaired != tc.repair {
					t.Errorf("第 %d 条修复记录 %+v，期望 Repaired=%t", i, c, tc.repair)
				}
			}
			if checks[2].Accepted || !checks[2].Unverified || checks[2].Reason != "invalid_value" ||
				checks[3].Accepted || checks[3].Unverified || checks[3].Reason != "invalid_target_or_field" {
				t.Fatalf("介质原文应待核实，错误类型年份应被拒：%+v", checks)
			}
			if !tc.repair {
				return
			}
			requireCurationOK(t, f.writer.CompleteCorrection(t.Context(), run, f.batch(t, "model"), f.admin.id, "test-main", item, checks))
			mustExec(t, app, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
				VALUES('release',$1,1,'合成识别摘要','unmatched',false)
				ON CONFLICT(subject,target_id) DO UPDATE SET status='unmatched',needs_work=false`, release)
			refreshFixtureLayers(t, app, release)
			b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1
				AND NOT unverified AND ((field='label' AND value='海图') OR (field='catalog_number' AND value='SYN-103'))`, release)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND field='medium' AND value='CD+DVD' AND unverified`, release)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='model_unverified' AND field='media_type'`, release)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_attention_items WHERE release_id=$1 AND kind='model_rejected' AND field='year'`, release)
			var detail catalog.ReleaseDetail
			getJSON(t, app, &f.ordinary, "/api/v1/releases/"+release, &detail)
			if detail.MediaType == nil || *detail.MediaType != "CD+DVD" {
				t.Errorf("发行详情应原样显示 CD+DVD，实际 %+v", detail.ReleaseSummary)
			}
			evidence, err := catalog.LoadCurationEvidence(t.Context(), app.database, []string{release})
			requireCurationOK(t, err)
			ev := evidence[release]
			if ev.MediaType == "CD+DVD" || ev.LocalVersionClues().Medium == "CD+DVD" || ev.CatalogNumber != "SYN-103" {
				t.Errorf("识别证据应含通过的目录号并排除待核实的介质：%+v", ev)
			}
		})
	}
}

func TestPostgreSQLFillTrialCorrectionRepairUsageLedger(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	releases := schedulerCorrectionScopes(t, f, 1)
	before := f.progress(t).Today
	f.enable(t)
	first := f.next(t, false)
	item := correctionRequestItems(t, first, 1)[0]
	dir := item.Directories[0]
	answer := func(q schedulerRequest, quote string) {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"items": []any{map[string]any{
			"item_id": item.ID, "digest": item.Digest, "hints": []any{}, "status": fillTestStatus(item, item.Releases[0].ID+".label"),
			"fields": []any{map[string]any{"target": item.Releases[0].ID, "field": "label", "value": dir.Path,
				"source": map[string]any{"directory_id": dir.ID, "segment": 0, "quote": quote}}},
		}}})
		requireCurationOK(t, err)
		q.reply <- q.frame(t, map[string]string{"content": string(raw)}, "stop")
	}
	answer(first, "不存在的引文")
	second := f.next(t, false)
	second.inputTokens = 23
	answer(second, dir.Path)
	app := f.application
	schedulerWait(t, "修复后的范围完成", func() bool {
		return countRows(t, app, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'
			AND result @> '[{"field":"label","accepted":true,"repaired":true}]'`) == 1
	})
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1
		AND field='label' AND value=$2 AND NOT unverified`, releases[0], dir.Path)
	after := f.progress(t).Today
	if after.InputTokens-before.InputTokens != 36 || after.OutputTokens-before.OutputTokens != 14 {
		t.Errorf("每日账本应合计两轮用量 36/14，实际从 %+v 变为 %+v", before, after)
	}
	requireCurationRuleRequestCount(t, f, 2)
}
