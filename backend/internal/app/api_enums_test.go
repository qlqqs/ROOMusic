package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
)

// 本文件导出“各接口字段可能给出的全部取值”（testdata/api-enums.json），前端测试用它核对解码器。
// 取值从源码自动收集：常量按类型名或前缀读，字面量按语法树找赋值、调用参数与返回值，数据库里的取值读迁移的 CHECK 约束。
// 新增取值后清单随之改变，本测试失败并提示更新；来源写错、收不到取值或遇到看不懂的写法也失败。
// 平时只改这里的名称表 apiEnums；来源种类见 api_enums_sources_test.go 与 api_enums_text_test.go，源码索引与求值见 api_enums_index_test.go。

// apiEnumsPath 是导出的取值清单。
const apiEnumsPath = "testdata/api-enums.json"

func loadEnumIndex(t *testing.T) *enumIndex {
	t.Helper()
	sources := backendSources(t)
	index := newEnumIndex(sources.fileSet, sources.files)
	var checks map[string][]string
	var checksErr error
	loaded := false
	index.migration = func() (map[string][]string, error) {
		if !loaded {
			var content string
			content, checksErr = readMigrations(filepath.Join("..", "..", "migrations"))
			checks = migrationChecksFromText(content)
			loaded = true
		}
		return checks, checksErr
	}
	return index
}

// TestAPIEnums 按 apiEnums 算出每个名称的取值，与 testdata/api-enums.json 比对。
func TestAPIEnums(t *testing.T) {
	index := loadEnumIndex(t)
	got := map[string][]string{}
	sources := map[string]map[string][]string{} // 名称 → 取值 → 位置
	for _, name := range sortedKeys(apiEnums) {
		values, positions, problems := collectEnum(index, apiEnums[name])
		for _, problem := range problems {
			t.Errorf("%s：%s", name, problem)
		}
		got[name] = values
		sources[name] = positions
	}
	if t.Failed() {
		return
	}

	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(got); err != nil {
		t.Fatal(err)
	}
	if os.Getenv(updateAPISamplesEnv) == "1" {
		if err := os.WriteFile(apiEnumsPath, encoded.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	content, err := os.ReadFile(apiEnumsPath)
	if err != nil {
		t.Fatalf("读取 %s：%v；首次生成须设置 %s=1", apiEnumsPath, err, updateAPISamplesEnv)
	}
	var want map[string][]string
	if err := json.Unmarshal(content, &want); err != nil {
		t.Fatalf("解析 %s：%v", apiEnumsPath, err)
	}
	var problems []string
	for _, name := range sortedKeys(mergeKeys(got, want)) {
		var added []string
		for _, value := range setDifference(got[name], want[name]) {
			added = append(added, fmt.Sprintf("%q（%s）", value, strings.Join(slices.Compact(slices.Sorted(slices.Values(sources[name][value]))), "、")))
		}
		removed := setDifference(want[name], got[name])
		if len(added) > 0 || len(removed) > 0 {
			problems = append(problems, fmt.Sprintf("%s：多了 [%s]，少了 %q", name, strings.Join(added, " "), removed))
		}
	}
	if len(problems) > 0 || !bytes.Equal(content, encoded.Bytes()) {
		t.Errorf("接口取值与 %s 不一致：\n  %s\n确认后在 backend 下运行 %s=1 mise exec -- go test ./internal/app -run '^TestAPIEnums$' -count=1 重写，并同步前端解码器。",
			apiEnumsPath, strings.Join(problems, "\n  "), updateAPISamplesEnv)
	}
}

func mergeKeys(left, right map[string][]string) map[string]bool {
	keys := map[string]bool{}
	for key := range left {
		keys[key] = true
	}
	for key := range right {
		keys[key] = true
	}
	return keys
}

func setDifference(left, right []string) []string {
	var difference []string
	for _, value := range left {
		if !slices.Contains(right, value) {
			difference = append(difference, value)
		}
	}
	return difference
}

// withModelPause 给 entry 加上库里 curation_model_state.pause_kind 的来源：SetModelFailure 写入失败分类
// ModelFailure.Class，FailModelItems 写入连续失败的种类。模型进度的暂停种类和不可用原因都取自这里。
func withModelPause(entry enumEntry) enumEntry {
	entry.sources = append(entry.sources,
		enumAssigned{pkg: "curation/...", field: "Class"},
		enumAssigned{pkg: "steward/...", field: "Class"},
		enumAssigned{pkg: "curation", field: "kind", function: "FailModelItems", local: true},
	)
	entry.exclude = maps.Clone(entry.exclude)
	if entry.exclude == nil {
		entry.exclude = map[string]string{}
	}
	maps.Copy(entry.exclude, map[string]string{
		"empty_reply":      "单项失败，FailModelItems 按连续次数改写成 empty_replies 后才暂停",
		"content_too_long": "单项失败，按项搁置，不暂停模型",
	})
	entry.covered = maps.Clone(entry.covered)
	if entry.covered == nil {
		entry.covered = map[string]string{}
	}
	maps.Copy(entry.covered, map[string]string{
		"curation.Writer.FailModelItems: pause.Class":             "连续失败的分类，由失败分类 Class 补上",
		"curation/program.Worker.projectReleasePage: class.Class": "整理证据的分类，不是模型失败分类；这一来源只为收集 Class 字面量",
		"steward/provider.eventStream.Next: typed.Class":          "上游流里的错误事件沿用 provider.Error 的分类，由 Class 字面量补上",
	})
	return entry
}

// apiEnums 是对外名称 → 取值来源。名称与前端核对测试共用。
var apiEnums = map[string]enumEntry{
	// ---- 账号 ----
	"user_role": {sources: []enumSource{enumCheck{"users", "role"}}},
	"locale":    {sources: []enumSource{enumConsts{pkg: "platform/i18n", typ: "Locale"}}},

	// ---- 曲库 ----
	"field_layer": {
		sources: []enumSource{enumAssigned{pkg: "catalog/fieldresolve", field: "Layers", function: "NewRegistry", keys: true}},
		covered: map[string]string{
			"catalog/fieldresolve.NewRegistry: names": "layers(…) 把调用处的参数写进 Field.Layers；每一层都要先在 Registry.Layers 的规则表里有一条，规则表的键已经收进来",
		},
	},
	"artists_state": {sources: []enumSource{enumAssigned{pkg: "catalog", field: "ArtistsState"}}},

	// ---- 治理 ----
	"handled_by_kind":  {sources: []enumSource{enumSQL{pkg: "operations", function: "HandledBySQL", alias: "kind"}}},
	"field_issue_kind": {sources: []enumSource{enumSQL{pkg: "catalog/governance", function: "fieldIssueKindsSQL", column: "kind"}}},
	"issue_status":     {sources: []enumSource{enumReturned{pkg: "catalog/governance", function: "issueStatus"}}},
	"operation_type":   {sources: []enumSource{enumCheck{"operations", "operation_type"}}},
	"operation_change_kind": {
		sources: []enumSource{enumCheck{"operations", "operation_type"}, enumConsts{pkg: "catalog/governance", prefix: "Type"}},
		exclude: map[string]string{"revert": "撤销记录的改动摘要沿用被撤销操作的类型（operations.Record.ChangeType）"},
	},
	"operation_target":           {sources: []enumSource{enumCheck{"operations", "target_type"}}},
	"claim_item_kind":            {sources: []enumSource{enumConsts{pkg: "catalog/governance", prefix: "ClaimKind"}}},
	"claim_action":               {sources: []enumSource{enumConsts{pkg: "catalog/governance", prefix: "ClaimAction"}}},
	"claim_effect":               {sources: []enumSource{enumConsts{pkg: "catalog/governance", prefix: "ClaimEffect"}}},
	"identity_verification_kind": {sources: []enumSource{enumSQL{pkg: "catalog/governance", function: "identityRowsSQL", column: "p.kind"}}},
	"identity_verification_state": {
		sources: []enumSource{
			enumSQL{pkg: "catalog/governance", function: "verificationIdentityJSON", alias: "state"},
			enumSQL{pkg: "catalog/governance", function: "identityRowsSQL", column: "p.resolution"},
		},
		covered: map[string]string{
			"catalog/governance.verificationIdentityJSON: SQL ELSE p.resolution": "identityRowsSQL 只取 resolution='undetermined' 的已结项，由它的条件补上",
		},
	},
	"identity_verification_resolution": {
		sources: []enumSource{
			enumAssigned{pkg: "curation", field: "Resolution", function: "DecideVerification"},
			enumCase{pkg: "curation", function: "DecideVerification", tag: "in.Verdict"},
			enumConsts{pkg: "curation", prefix: "credit"},
		},
		exclude: map[string]string{
			"keep": "请求里的 keep 落库并返回为 kept",
			"":     "readCreditPremise 出错时的返回，随错误一起丢弃",
		},
		covered: map[string]string{
			"curation.Writer.DecideVerification: in.Verdict":       "先经 switch in.Verdict 放行，由它的 case 补上",
			"curation.Writer.DecideVerification: *item.Resolution": "只在等于 creditAlreadyLinked 或 creditStale 时返回，由常量 credit* 补上",
		},
	},

	// ---- 管家 ----
	"probe_step": {
		sources: []enumSource{
			enumArgument{pkg: "steward/provider", callee: "addFailure", n: 0},
			enumAssigned{pkg: "steward/httpapi", field: "Step", typ: "ProbeFailure"},
		},
	},
	"model_protocol":        {sources: []enumSource{enumConsts{pkg: "steward/provider", typ: "Protocol"}}},
	"tool_support":          {sources: []enumSource{enumConsts{pkg: "steward/provider", typ: "ToolSupport"}}},
	"native_search_support": {sources: []enumSource{enumConsts{pkg: "steward/provider", typ: "NativeSearchSupport"}}},
	"vision_support":        {sources: []enumSource{enumConsts{pkg: "steward/provider", typ: "VisionSupport"}}},
	"steward_mode":          {sources: []enumSource{enumFunc{"apicontract.ConversationModes", apicontract.ConversationModes}}},
	"reasoning_effort":      {sources: []enumSource{enumFunc{"apicontract.ReasoningEfforts", apicontract.ReasoningEfforts}}},
	"search_source":         {sources: []enumSource{enumFunc{"apicontract.SearchSources", apicontract.SearchSources}}},
	"conversation_kind":     {sources: []enumSource{enumCheck{"steward_conversations", "kind"}}},
	"run_status": {
		sources: []enumSource{enumCheck{"steward_conversations", "status"}, enumAssigned{pkg: "steward/httpapi", field: "RunStatus"}},
		covered: map[string]string{"steward/httpapi.conversationView: c.Status": "会话状态列，由迁移约束 steward_conversations.status 补上"},
	},
	"tool_call_status": {sources: []enumSource{enumCheck{"steward_tool_calls", "status"}}},
	"message_role":     {sources: []enumSource{enumCheck{"steward_messages", "role"}}},
	"review_decision": {
		sources: []enumSource{
			enumSchema{pkg: "steward/runtime", constant: "reviewSchema", property: "decision"},
			enumAssigned{pkg: "steward/runtime", field: "Decision", typ: "ReviewItem"},
			enumAssigned{pkg: "steward/runtime", field: "Decision", function: "reviewPlan"},
		},
		exclude: map[string]string{
			"accepted":           "reviewPlan 里写的是方案项 PlanItem.Decision",
			"rejected_by_review": "reviewPlan 里写的是方案项 PlanItem.Decision",
		},
		covered: map[string]string{"steward/runtime.validateReview: item.Decision": "审查模型的输出，由 reviewSchema 的 enum 补上"},
	},
	"plan_item_decision": {sources: []enumSource{enumCheck{"steward_plan_items", "decision"}}},
	"plan_status":        {sources: []enumSource{enumCheck{"steward_plans", "status"}}},
	"run_end_reason":     {sources: []enumSource{enumConsts{pkg: "steward/runtime", typ: "EndReason"}}},
	"token_scope":        {sources: []enumSource{enumConsts{pkg: "steward/token", typ: "Scope"}}},
	"report_state":       {sources: []enumSource{enumCheck{"steward_reports", "state"}}},
	"report_verdict":     {sources: []enumSource{enumCheck{"steward_reports", "verdict"}}},

	// ---- 整理：来源与插件 ----
	"plugin_capability": {sources: []enumSource{enumVar{"plugins", "supportedCapabilities"}}},
	"plugin_disabled_reason": {
		sources: []enumSource{enumCheck{"source_plugins", "disabled_reason"}},
		exclude: map[string]string{"": "空串表示插件可用，接口给 null"},
	},
	"source_capability": {
		sources: []enumSource{
			enumAssigned{pkg: "sources/...", field: "Capabilities"},
			enumAssigned{pkg: "app", field: "Capabilities"},
			enumVar{"plugins", "supportedCapabilities"},
		},
	},
	"source_order_capability": {sources: []enumSource{enumVar{"curation", "orderCapabilities"}}},
	"source_key_status":       {sources: []enumSource{enumCheck{"curation_source_keys", "status"}}},
	"source_inactive_reason": {
		sources: []enumSource{
			enumAssigned{pkg: "curation", field: "InactiveReason", function: "sourceState"},
			enumAssigned{pkg: "app", field: "Unavailable"},
			enumCheck{"source_plugins", "disabled_reason"},
		},
		exclude: map[string]string{"": "原因为空时来源可用，接口给 null"},
		covered: map[string]string{
			"curation.Sources.sourceState: r.Unavailable(ctx, enabler)": "注册来源时给的 Unavailable 函数，由 app 里 Unavailable 字面量补上",
			"app.pluginRegistrations: p.Reason()":                       "插件的停用原因，由迁移约束 source_plugins.disabled_reason 补上",
		},
	},
	"source_requirement":       {sources: []enumSource{enumAssigned{pkg: "app", field: "Kind", typ: "SourceRequirement"}}},
	"curation_inactive_reason": {sources: []enumSource{enumAssigned{pkg: "curation", field: "InactiveReason", function: "loadSettings"}}},

	// ---- 整理：模型 ----
	"curation_model_state": {sources: []enumSource{enumAssigned{pkg: "curation/model", field: "State"}}},
	"curation_model_pause_kind": withModelPause(enumEntry{
		sources: []enumSource{enumAssigned{pkg: "curation/model", field: "PauseKind"}},
		covered: map[string]string{
			"curation/model.Scheduler.modelConditions: state.Pause": "库里的 curation_model_state.pause_kind，由失败分类 Class 与 FailModelItems 的 kind 补上",
			"curation/model.Scheduler.modelConditions: nil":         "清除暂停，接口给 null",
		},
	}),
	"curation_model_unavailable_reason": withModelPause(enumEntry{
		sources: []enumSource{
			enumAssigned{pkg: "curation/model", field: "UnavailableReason"},
			enumReturned{pkg: "steward/httpapi", function: "BackgroundModelIdentity", n: 3},
			enumAssigned{pkg: "steward/httpapi", field: "Reason", typ: "ModelUnavailable"},
		},
		exclude: map[string]string{
			"temporary":      "临时故障的暂停种类改写成 provider_error",
			"":               "原因为空时模型可用，接口给 null",
			"request_budget": "试填的单次预算不足，只在试填接口报错，不进模型配置",
			"daily_limit":    "试填的当日额度不足，只在试填接口报错；模型进度里的当日额度走 limit_reached",
		},
		covered: map[string]string{
			"curation/model.Scheduler.modelConditions: p.config.Reason":            "模型配置原因，由 BackgroundModelIdentity 的第 4 个返回值补上",
			"curation/model.Scheduler.modelConditions: *p.PauseKind":               "库里的暂停种类（temporary 改成 provider_error），由 withModelPause 的来源补上",
			"steward/httpapi.Handlers.BackgroundModelIdentity: unavailable.Reason": "由 ModelUnavailable 字面量补上",
		},
	}),

	// ---- 整理：程序队列 ----
	"program_queue_id": {sources: []enumSource{enumVar{"curation", "ProgramQueueSubjects"}}},
	"program_queue_state": {
		sources: []enumSource{
			enumAssigned{pkg: "curation/program", field: "State", function: "QueueProgress"},
			enumAssigned{pkg: "curation/program", field: "State", function: "queueSnapshot"},
			enumAssigned{pkg: "curation", field: "State", function: "readProgress"},
			enumArgument{pkg: "curation/program", callee: "setQueueState", n: 1},
			enumArgument{pkg: "curation/program", callee: "setState", n: 0},
		},
		covered: map[string]string{
			"curation/program.Worker.State: w.state":         "整体状态，由 setState 的参数补上",
			"curation/program.Worker.queueSnapshot: m.state": "队列状态，由 setQueueState 的第 2 个参数补上",
			"curation.Writer.readProgress: status.State()":   "程序整理的整体状态，取自 curation/program.Worker.State，由 setState 的参数补上",
		},
	},
	"program_queue_pause_reason": {
		sources: []enumSource{
			enumAssigned{pkg: "curation/program", field: "reason", function: "QueueProgress", local: true},
			enumArgument{pkg: "curation/program", callee: "setQueueState", n: 2},
			enumArgument{pkg: "curation/program", callee: "setState", n: 0},
			// 库里 work.result 的 retry.reason 与只记在内存里的补写延后：查询、插件请求、资料和补写失败时写入。
			enumAssigned{pkg: "curation/program", field: "Reason", function: "saveQueryFailure"},
			enumAssigned{pkg: "curation/program", field: "Reason", function: "processPluginRelease"},
			enumAssigned{pkg: "curation/program", field: "Reason", function: "failInternal"},
			enumAssigned{pkg: "curation/program", field: "Reason", function: "planMediaRetry"},
			enumAssigned{pkg: "curation/program", field: "Reason", function: "deferBackfill"},
			enumAssigned{pkg: "sources", field: "Reason", typ: "QueuePause"},
			enumArgument{pkg: "sources", callee: "failed", n: 1},
			enumArgument{pkg: "sources", callee: "pauseQueue", n: 1},
		},
		exclude: map[string]string{
			"":        "原因为空时接口给 null",
			"idle":    "setState 的整体状态只有 disabled、paused、waiting_for_scan 三种会写成原因",
			"running": "setState 的整体状态只有 disabled、paused、waiting_for_scan 三种会写成原因",
		},
		covered: map[string]string{
			"curation/program.Worker.QueueProgress: pause.Reason":        "来源暂停原因，由 sources 的 QueuePause 来源补上",
			"curation/program.Worker.QueueProgress: active.Reason":       "来源暂停原因，由 sources 的 QueuePause 来源补上",
			"curation/program.Worker.QueueProgress: *c.waitReason":       "库里 work.result 的 retry.reason，由写入它的各函数的 Reason 补上",
			"curation/program.Worker.drainQueues: pause.Reason":          "来源暂停原因，由 sources 的 QueuePause 来源补上",
			"curation/program.Worker.queueSnapshot: m.reason":            "队列记下的原因，由 setQueueState 的第 3 个参数补上",
			"curation/program.Worker.saveQueryFailure: pause.Reason":     "来源暂停原因，由 sources 的 QueuePause 来源补上",
			"curation/program.Worker.processPluginRelease: pause.Reason": "来源暂停原因，由 sources 的 QueuePause 来源补上",
			"curation/program.Worker.planMediaRetry: pause.Reason":       "来源暂停原因，由 sources 的 QueuePause 来源补上",
			"curation/program.Worker.deferBackfill: pause.Reason":        "来源暂停原因，由 sources 的 QueuePause 来源补上",
			"sources.QueuePolicy.failed: reason":                         "由 failed 的第 2 个参数补上",
			"sources.Requester.pauseQueue: reason":                       "由 pauseQueue 的第 2 个参数补上",
			"sources.Requester.do: throttled.Reason":                     "限流暂停的原因，取自 sources 的 QueuePause 字面量",
			"curation/program.Worker.State: w.state":                     "整体状态，由 setState 的参数补上",
		},
	},

	// ---- 整理：全库重做与修正 ----
	"redo_mode":  {sources: []enumSource{enumConsts{pkg: "apicontract", prefix: "Redo"}}},
	"redo_state": {sources: []enumSource{enumCheck{"curation_redo_runs", "state"}}},
	"redo_stage": {
		sources: []enumSource{enumCheck{"curation_redo_runs", "stage"}},
		exclude: map[string]string{"done": "只记在运行的 stage 列表示全部完成，不进 stages 与 skipped"},
	},
	"redo_stage_state": {
		sources: []enumSource{
			enumAssigned{pkg: "curation", field: "State", typ: "RedoStage"},
			enumAssigned{pkg: "curation", field: "State", receiver: `^(stage|.*Stages\[.*\])$`},
		},
	},
	"correction_pause_reason":    {sources: []enumSource{enumSQL{pkg: "curation", column: "correction_pause"}}},
	"correction_entry_field":     {sources: []enumSource{enumCheck{"curation_correction_values", "field"}}},
	"correction_inactive_reason": {sources: []enumSource{enumConsts{pkg: "apicontract", prefix: "CorrectionInactiveReason"}}},

	// ---- 整理：外部匹配 ----
	"match_entity": {
		sources: []enumSource{enumAssigned{pkg: "curation/...", field: "Entity"}},
		covered: map[string]string{
			"curation/httpapi.Handlers.externalMatch: body.Entity":       "请求参数回显，接口只接受 release（不是 release 时直接报参数错误），由 Entity 字面量补上",
			"curation/program.ModelMatcher.prepareSelected: match.Level": "已选匹配的层级，取值同 Entity 字面量",
			"curation/program.externalCandidate: in.Entity":              "外部候选的层级，取值同 Entity 字面量",
			"curation/program.recordPluginRequery: candidate.Entity":     "插件候选的层级，取值同 Entity 字面量",
		},
	},
	// 接口的匹配途径由读匹配详情的查询给出（库里插件搜索快照的 evidence.route）。
	"match_route":  {sources: []enumSource{enumSQL{pkg: "curation", function: "readMatchDetails", alias: "route"}}},
	"match_status": {sources: []enumSource{enumCheck{"curation_release_match_results", "status"}}},

	// ---- 整理：艺人与其他 ----
	"artist_web_queue_state": {
		sources: []enumSource{
			enumCheck{"curation_artist_web_queue", "state"},
			// 读库后按队列进度改写状态。
			enumAssigned{pkg: "curation", field: "State", function: "ArtistWebQueue"},
		},
	},
	"artist_web_search_state": {
		sources: []enumSource{
			enumSQL{pkg: "curation", function: "ArtistWebSearch"},
			enumAssigned{pkg: "curation", field: "State", function: "ArtistWebSearch"},
			enumCheck{"curation_pending_items", "status"},
		},
		exclude: map[string]string{
			"waiting_model": "CASE 改写成 queued",
			"waiting_route": "CASE 改写成 queued",
			"in_progress":   "CASE 改写成 running",
			"resolved":      "CASE 改写成 none 或 waiting_human",
		},
		covered: map[string]string{"curation.Writer.ArtistWebSearch: SQL ELSE status": "其余状态原样给出，由迁移约束 curation_pending_items.status 补上"},
	},
	"suppression_target": {
		sources: []enumSource{
			enumArgument{pkg: "curation", callee: "insertSuppression", n: 2},
			enumArgument{pkg: "curation", callee: "suppressField", n: 2},
			enumAssigned{pkg: "curation", field: "targetType"},
			enumCheck{"external_links", "object_type"},
		},
		covered: map[string]string{
			"curation.suppressField: target":              "由 suppressField 的第 3 个参数补上",
			"curation.SuppressExternalLink: objectType":   "外部对应的对象类型，由迁移约束 external_links.object_type 补上",
			"curation.Writer.SuppressCreditParts: target": "署名所在的发行或曲目，取值同 suppressField",
			"curation.externalKind.Revert: m.targetType":  "由 targetType 字面量补上",
		},
	},
	"background_conversation_kind": {
		sources: []enumSource{enumCheck{"steward_conversations", "kind"}},
		exclude: map[string]string{"chat": "后台会话列表只列整理会话与诊断会话（steward/runtime.listConversations）"},
	},

	// ---- 治理：其余 ----
	"external_link_object": {sources: []enumSource{enumCheck{"external_links", "object_type"}}},
	"release_manual_field": {
		sources: []enumSource{
			enumArgument{pkg: "catalog/fieldresolve", callee: "add", n: 1, function: "NewRegistry", when: map[int]string{0: "Release"}},
			// 人工层沿用旧槽位名（album_type）时，认领摘要里给出的是旧名。
			enumArgument{pkg: "catalog/fieldresolve", callee: "original", n: 1, function: "NewRegistry", when: map[int]string{0: "Manual"}},
		},
		exclude: map[string]string{"alias": "线索字段，不显示、不可编辑，没有人工层"},
	},
	"track_manual_field": {
		sources: []enumSource{enumArgument{pkg: "catalog/fieldresolve", callee: "add", n: 1, function: "NewRegistry", when: map[int]string{0: "Track"}}},
		exclude: map[string]string{"alias": "线索字段，不显示、不可编辑，没有人工层"},
	},
	"operation_source": {
		sources: []enumSource{
			enumAssigned{pkg: "...", field: "Source", typ: "Origin"},
			enumAssigned{pkg: "...", field: "Source", receiver: `(?i)origin$`},
			enumConsts{pkg: "steward/tool", prefix: "Source"},
		},
		exclude: map[string]string{"diagnosis": "后台错误调查只注册只读工具和 file_issue_report（app.diagnosisTool），不写操作记录"},
		covered: map[string]string{
			"app.registerStewardTools: caller.Source":                      "管家工具调用方的来源，由 steward/tool 的常量 Source* 补上",
			"catalog/governance/stewardtools.adapter.write: caller.Source": "管家工具调用方的来源，由 steward/tool 的常量 Source* 补上",
			"curation/stewardtools.MatchReleaseExternal: c.Source":         "管家工具调用方的来源，由 steward/tool 的常量 Source* 补上",
			"curation/stewardtools.RegroupLocalFiles: c.Source":            "管家工具调用方的来源，由 steward/tool 的常量 Source* 补上",
			"operations/stewardtools.RevertTools: caller.Source":           "管家工具调用方的来源，由 steward/tool 的常量 Source* 补上",
		},
	},
	"reviewable_issue": {sources: []enumSource{enumCheck{"release_issue_reviews", "issue"}}},
	"artist_role": {
		sources: []enumSource{enumAssigned{pkg: "catalog/internal/artistgraph", field: "Role"}, enumCheck{"track_credits", "role"}},
		covered: map[string]string{"catalog/internal/artistgraph.trackRoleSources: c.Role": "曲目署名角色，由迁移约束 track_credits.role 补上"},
	},
	"search_match_role": {
		sources: []enumSource{
			enumCase{pkg: "catalog/internal/searchindex", function: "appendCredit", tag: "role"},
			// 命中艺人时角色就是字段名，两种查询各写一处。
			enumSQL{pkg: "catalog", function: "pageSQL", column: "b.field"},
			enumSQL{pkg: "catalog", function: "normalizedPageSQL", column: "d.field"},
		},
	},

	// ---- 外部资料来源 ----
	"artist_image_source": {
		sources: []enumSource{enumSQL{pkg: "catalog", function: "ArtistImageRowsSQL", alias: "source"}, enumCheck{"artist_external_artworks", "source"}},
	},
	"artist_bio_source": {
		sources: []enumSource{enumSQL{pkg: "catalog", function: "ArtistBioRowsSQL", alias: "source"}, enumCheck{"artist_external_bios", "source"}},
	},
	"release_description_source": {
		sources: []enumSource{enumSQL{pkg: "catalog", function: "ReleaseDescriptionRowsSQL", alias: "source"}, enumCheck{"release_external_descriptions", "source"}},
	},

	// ---- 音乐库 ----
	"root_operation_kind": {sources: []enumSource{enumCheck{"library_root_operations", "operation_type"}}},
	"scan_phase":          {sources: []enumSource{enumCheck{"scan_runs", "phase"}}},
	"scan_unit":           {sources: []enumSource{enumAssigned{pkg: "library", field: "Unit"}}},
	"scan_status":         {sources: []enumSource{enumCheck{"scan_runs", "status"}}},
	"scan_mode":           {sources: []enumSource{enumFunc{"apicontract.ScanModes", apicontract.ScanModes}}},
	"scan_report_status": {
		sources: []enumSource{enumAssigned{pkg: "library", field: "ReportStatus"}, enumCheck{"scan_runs", "report_state"}},
		covered: map[string]string{"library.feedbackRow.apply: r.state.String": "扫描报告状态列，由迁移约束 scan_runs.report_state 补上"},
	},
	"folder_deployment": {
		sources: []enumSource{enumAssigned{pkg: "library", field: "Deployment"}},
		covered: map[string]string{"library.listFoldersAt: listing.Deployment": "同一结构体的复制，由 Deployment 字面量补上"},
	},
	"analysis_state": {
		sources: []enumSource{
			enumAssigned{pkg: "playback", field: "State"},
			enumAssigned{pkg: "playback", field: "waitingState"},
			enumArgument{pkg: "playback", callee: "setWaitingState", n: 0},
		},
		exclude: map[string]string{"": "setWaitingState(\"\") 清除等待状态后按运行状态给出"},
		covered: map[string]string{
			"playback.AnalysisWorker.State: w.waitingState":                       "由 setWaitingState 的参数补上",
			"playback.AnalysisWorker.setWaitingState: state":                      "由 setWaitingState 的参数补上",
			"playback.analysisProgressProvider.LoadQueueProgress: loudness.State": "响度分析的状态，取值同 State 字面量",
		},
	},
	"sonic_status":         {sources: []enumSource{enumAssigned{pkg: "playback", field: "SonicStatus"}}},
	"loudness_mode":        {sources: []enumSource{enumCheck{"audio_analysis_settings", "loudness_mode"}}},
	"upload_batch_status":  {sources: []enumSource{enumCheck{"upload_batches", "status"}}},
	"upload_file_state":    {sources: []enumSource{enumCheck{"upload_files", "state"}}},
	"upload_folder_status": {sources: []enumSource{enumCheck{"upload_folders", "status"}}},

	// ---- 播放 ----
	"peq_band_type": {sources: []enumSource{enumConsts{pkg: "dsp/peq"}}},
	"ir_container":  {sources: []enumSource{enumCheck{"dsp_ir_files", "container"}}},
	"lyrics_source": {sources: []enumSource{enumConsts{pkg: "catalog", prefix: "LyricsSource"}}},
	"track_analysis_status": {
		sources: []enumSource{
			enumAssigned{pkg: "catalog", field: "Status", typ: "TrackAnalysisResponse"},
			enumAssigned{pkg: "catalog", field: "Status", receiver: `^response$`},
		},
	},

	// ---- 搜索 ----
	"search_match_kind": {
		sources: []enumSource{
			enumAssigned{pkg: "catalog", field: "Kind", typ: "SearchMatch"},
			enumAssigned{pkg: "catalog", field: "Kind", receiver: `\.Match$`},
		},
	},
	"search_match_field": {
		sources: []enumSource{
			enumArgument{pkg: "catalog/internal/searchindex", callee: "appendValue", n: 1},
			enumAssigned{pkg: "catalog", field: "Field", typ: "SearchMatch"},
			enumAssigned{pkg: "catalog", field: "Field", receiver: `^match$`},
		},
		covered: map[string]string{"catalog/internal/searchindex.loadValues: field": "从索引行读回的字段名，由 appendValue 的第 2 个参数补上"},
	},

	// ---- 系统 ----
	"backup_source":          {sources: []enumSource{enumConsts{pkg: "backup", typ: "Source"}}},
	"backup_directory_state": {sources: []enumSource{enumAssigned{pkg: "backup", field: "Directory"}}},
	"backup_failure_stage": {
		sources: []enumSource{
			enumAssigned{pkg: "backup", field: "Stage", function: "recordFailure"},
			enumArgument{pkg: "backup", callee: "failure", n: 0},
			enumArgument{pkg: "backup", callee: "command", n: 1},
		},
		exclude: map[string]string{
			"restore":   "恢复失败作为恢复请求的错误返回，不记进 last_failure",
			"retention": "清理旧备份失败只写日志，不记进 last_failure",
			"upload":    "上传备份失败作为上传请求的错误返回，不记进 last_failure",
		},
		covered: map[string]string{
			"backup.Service.recordFailure: classified.Stage": "由 failure 与 command 的阶段参数补上",
		},
	},
	"restore_result": {
		sources: []enumSource{enumArgument{pkg: "backup", callee: "finishRestore", n: 1}},
	},
	"restore_blocked_reason": {sources: []enumSource{enumAssigned{pkg: "backup", field: "BlockedReason"}}},

	// ---- 播放记录同步 ----
	"scrobbling_account_state": {
		sources: []enumSource{enumCheck{"scrobble_accounts", "state"}, enumAssigned{pkg: "scrobbling", field: "State"}},
	},
	"scrobbling_key_source": {sources: []enumSource{enumAssigned{pkg: "scrobbling", field: "source"}}},

	// ---- 写标签 ----
	"tag_kept_reason": {
		sources: []enumSource{
			enumSQL{pkg: "catalog", function: "writableFieldsSQL", alias: "kept"},
			enumAssigned{pkg: "tagwriteback", field: "Reason", typ: "KeptField"},
		},
		exclude: map[string]string{"": "kept 为空表示照常写入，不进 kept 列表"},
		covered: map[string]string{"tagwriteback.effectiveTags: item.Kept": "由 catalog 写回导出的 kept 列补上"},
	},
	"tag_scope_type": {sources: []enumSource{enumCase{pkg: "tagwriteback", function: "validate", tag: "scope.Type"}}},
	"tag_run_state":  {sources: []enumSource{enumCheck{"tag_writeback_runs", "state"}}},

	// ---- 使用统计 ----
	"insights_library_bucket": {sources: []enumSource{enumReturned{pkg: "insights/schema", function: "LibraryBucket"}}},
	"insights_small_bucket":   {sources: []enumSource{enumReturned{pkg: "insights/schema", function: "DeviceBucket"}}},
	"insights_member_bucket": {
		sources: []enumSource{enumReturned{pkg: "insights/schema", function: "MembersBucket"}},
		exclude: map[string]string{"": "成员数为 0 时不上报"},
	},

	// ---- 设备与网络 ----
	"cast_codec": {sources: []enumSource{enumCheck{"cast_device_formats", "codec"}}},
	// 全部局域网设备的音量控制方式：库里登记的设备格式与发现到的设备各写一处。
	"lan_device_volume": {
		sources: []enumSource{
			enumCheck{"slimproto_device_formats", "volume"},
			enumAssigned{pkg: "devices", field: "Volume"},
			enumAssigned{pkg: "devices/upnp", field: "Volume"},
		},
		covered: map[string]string{
			"devices.applyFormat: f.Volume":  "SlimProto 设备在库里登记的格式，由迁移约束 slimproto_device_formats.volume 与 Volume 字面量补上",
			"devices.playbackCaps: c.Volume": "同一份能力的复制，由 Volume 字面量补上",
		},
	},
	"lan_device_kind": {
		sources: []enumSource{enumAssigned{pkg: "devices", field: "Kind"}, enumAssigned{pkg: "devices/upnp", field: "Kind", typ: "Device"}},
		covered: map[string]string{
			"devices.Service.visibleDevices: d.Kind":     "在线设备的种类，取自各协议发现到的设备，由 Kind 字面量补上",
			"devices.airplayOutput.reportPosition: kind": "播放区输出事件的种类（status、ended），不是设备种类；enumAssigned 按字段名 Kind 收到它",
			"devices.upnpDevice: d.Kind":                 "UPnP 发现到的设备种类，由 devices/upnp 的 Device 字面量补上",
		},
	},
	"proxy_scheme": {sources: []enumSource{enumFunc{"apicontract.ProxySchemes", apicontract.ProxySchemes}}},
	"proxy_test_code": {
		sources: []enumSource{enumReturned{pkg: "platform/egress", function: "ProbeProxy"}},
		exclude: map[string]string{"": "代理可用，接口不给错误代码"},
	},

	// ---- 后台任务 ----
	"background_queue_id": {
		sources: []enumSource{
			enumAssigned{pkg: "app", field: "ID", typ: "backgroundQueue"},
			enumArgument{pkg: "app", callee: "modelQueue", n: 0},
			enumArgument{pkg: "app", callee: "analysisQueue", n: 0},
			enumVar{"curation", "ProgramQueueSubjects"},
		},
		covered: map[string]string{
			"app.programQueue: id":  "由 curation.ProgramQueueSubjects 补上",
			"app.modelQueue: id":    "由 modelQueue 的第 1 个参数补上",
			"app.analysisQueue: id": "由 analysisQueue 的第 1 个参数补上",
		},
	},
	"background_queue_state": {
		sources: []enumSource{
			enumArgument{pkg: "app", callee: "block", n: 0},
			enumAssigned{pkg: "app", field: "State", receiver: `^(q|row|artistRow)$`},
		},
		covered: map[string]string{"app.backgroundQueue.block: state": "由 block 的第 1 个参数补上"},
	},
	"background_queue_reason": {
		sources: []enumSource{
			enumArgument{pkg: "app", callee: "block", n: 1},
			enumAssigned{pkg: "sources", field: "Reason", typ: "QueuePause"},
			enumArgument{pkg: "sources", callee: "failed", n: 1},
			enumArgument{pkg: "sources", callee: "pauseQueue", n: 1},
		},
		exclude: map[string]string{"": "programQueue 里 reason 为空时走 setProgress，不给原因"},
		covered: map[string]string{
			"app.programQueue: *p.PauseReason":       "只在 rate_limited 或 source_unavailable 时原样给出，由 sources 的 QueuePause 来源补上",
			"app.programQueue: *p.InactiveReason":    "只在 rate_limited 或 source_unavailable 时原样给出，由 sources 的 QueuePause 来源补上",
			"sources.QueuePolicy.failed: reason":     "由 failed 的第 2 个参数补上",
			"sources.Requester.pauseQueue: reason":   "由 pauseQueue 的第 2 个参数补上",
			"sources.Requester.do: throttled.Reason": "限流暂停的原因，取自 sources 的 QueuePause 字面量",
		},
	},

	"match_unresolved_state": {sources: []enumSource{enumFunc{"apicontract.UnresolvedStates", apicontract.UnresolvedStates}}},
	// 原因由识别队列写进工作行，接口原样给出。合同清单与各处实际写入的取值一起收集，写入新原因时清单随之改变。
	"match_unresolved_reason": {
		sources: []enumSource{
			enumFunc{"apicontract.UnresolvedReasons", apicontract.UnresolvedReasons},
			enumAssigned{pkg: "curation/program", field: "Reason", typ: "pluginRetry"},
			enumAssigned{pkg: "curation/program", field: "Reason", receiver: "^retry$"},
			enumAssigned{pkg: "sources", field: "Reason", typ: "QueuePause"},
			enumArgument{pkg: "sources", callee: "failed", n: 1},
			enumArgument{pkg: "sources", callee: "pauseQueue", n: 1},
		},
		covered: map[string]string{
			"curation/program.Worker.planMediaRetry: pause.Reason":       "封面、歌词等媒体的重试，不进识别的原因；暂停的取值由 sources 的 QueuePause 来源补上",
			"curation/program.Worker.processPluginRelease: pause.Reason": "来源暂停的原因，由 sources 的 QueuePause 来源补上",
			"curation/program.Worker.saveQueryFailure: pause.Reason":     "来源暂停的原因，由 sources 的 QueuePause 来源补上",
			"sources.QueuePolicy.failed: reason":                         "由 failed 的第 2 个参数补上",
			"sources.Requester.pauseQueue: reason":                       "由 pauseQueue 的第 2 个参数补上",
			"sources.Requester.do: throttled.Reason":                     "限流暂停的原因，取自 sources 的 QueuePause 字面量",
		},
	},
	"match_dismissal_scope": {sources: []enumSource{enumConsts{pkg: "apicontract", prefix: "DismissRelease"}}},

	// ---- 收件箱 ----
	"inbox_open_category": {sources: []enumSource{enumFunc{"apicontract.InboxOpenCategories", apicontract.InboxOpenCategories}}},
	"inbox_done_category": {
		sources: []enumSource{
			enumSQL{pkg: "curation", function: "InboxHandledSQL", alias: "category"},
			enumSQL{pkg: "inbox", function: "indexCTE", alias: "category"},
		},
	},
	"inbox_source_state": {
		sources: []enumSource{
			enumSQL{pkg: "curation", function: "InboxOpenSourcesSQL", alias: "state"},
			enumSQL{pkg: "inbox", function: "indexCTE", alias: "state"},
		},
	},
	"inbox_artwork_state": {sources: []enumSource{enumSQL{pkg: "inbox", function: "indexCTE", alias: "artwork"}}},
	// 种类写在 indexCTE 各段 UNION ALL 的第 3 列，每段的字面量都写了 AS kind（列名由 queue(…) 的列表给出，别名只供这里收集）。
	"inbox_item_kind": {sources: []enumSource{enumSQL{pkg: "inbox", function: "indexCTE", alias: "kind"}}},

	// ---- 管家方案与报告（模型按工具合同填写，后端按合同校验）----
	"plan_basis_source": {sources: []enumSource{enumSchema{pkg: "...", parent: "basis", property: "source"}}},
	"plan_outcome_kind": {
		sources: []enumSource{
			enumSchema{pkg: "steward/tool", constant: "KeepOutcomeSchema", property: "kind"},
			enumSchema{pkg: "steward/tool", constant: "EditOutcomeSchema", property: "kind"},
			enumAssigned{pkg: "...", field: "Kind", typ: "Outcome"},
		},
	},
	"report_fix_kind": {sources: []enumSource{enumSchema{pkg: "steward/reports", constant: "fileSchema", parent: "fix", property: "kind"}}},

	// ---- 个人 ----
	"playlist_system_kind": {sources: []enumSource{enumCheck{"personal_playlists", "system_kind"}}},
	"playlist_restore_placement": {
		sources: []enumSource{enumAssigned{pkg: "personal", field: "Placement"}},
		exclude: map[string]string{"": "没有可恢复位置时接口不给 placement"},
	},
}
