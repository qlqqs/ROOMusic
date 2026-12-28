package apitools

import (
	"encoding/json"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

var (
	inboxPage       = i18n.T("待处理", "Inbox")
	curationPage    = i18n.T("自动整理设置", "Automatic curation settings")
	pageAlbum       = i18n.T("专辑", "Album")
	artistsPage     = i18n.T("艺人", "Artists")
	operationsPage  = i18n.T("操作记录", "Activity")
	libraryPage     = i18n.T("曲库设置", "Library settings")
	membersPage     = i18n.T("成员", "Members")
	backupsPage     = i18n.T("备份", "Backups")
	networkPage     = i18n.T("网络", "Network")
	devicesPage     = i18n.T("局域网设备", "LAN devices")
	clientsPage     = i18n.T("第三方客户端", "Third-party clients")
	scrobblingPage  = i18n.T("听歌同步", "Scrobbling")
	pluginsPage     = i18n.T("数据源插件", "Data source plugins")
	stewardPage     = i18n.T("Agent 设置", "Steward settings")
	diagnosticsPage = i18n.T("诊断", "Diagnostics")
	aboutPage       = i18n.T("关于", "About")
)

var (
	descriptionLang    = required("lang", stringEnum(apicontract.ArtistBioLanguages()...))
	pageNumber         = optional("page", `{"type":"integer","minimum":1}`)
	pageSize           = optional("page_size", `{"type":"integer","minimum":1,"maximum":100,"description":"每页条数。结果过大时会自动缩页，续读请沿用返回的 pagination.page_size，并传入 pagination.page 加一。"}`)
	revision           = required("expected_revision", `{"type":"integer","minimum":1}`)
	password           = tool.UserField{Name: "password", Label: "密码", LabelEn: "Password", Secret: true}
	proxyPassword      = tool.UserField{Name: "password", Label: "代理密码", LabelEn: "Proxy password", Secret: true, Optional: true}
	modelKey           = tool.UserField{Name: "key", Label: "模型密钥", LabelEn: "Model API key", Secret: true, Optional: true, EmptyAsNull: true}
	sourceKey          = tool.UserField{Name: "key", Label: "数据源密钥", LabelEn: "Data source key", Secret: true}
	lastfmAPIKey       = tool.UserField{Name: "api_key", Label: "Last.fm API Key", LabelEn: "Last.fm API key", Secret: true}
	lastfmSharedSecret = tool.UserField{Name: "shared_secret", Label: "Last.fm 共享密钥", LabelEn: "Last.fm shared secret", Secret: true}
	folderPath         = tool.UserField{Name: "path", Label: "曲库目录", LabelEn: "Music folder"}
)

// 修正支持的字段随人工入口的字段表更新，具体值和操作组合仍由治理层核验。
func correctionFields(fields []catalog.CorrectableField) field {
	props := map[string]any{}
	for _, f := range fields {
		modes := []string{catalog.CorrectionSet}
		if !f.Required {
			modes = append(modes, catalog.CorrectionNull)
		}
		modes = append(modes, catalog.CorrectionClear)
		props[f.Name] = map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"mode":  map[string]any{"enum": modes},
				"value": map[string]any{},
			},
			"required": []string{"mode"},
		}
	}
	data, _ := json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "properties": props})
	return required("changes", string(data))
}

// 简介必须指定语言，图片不能附带语言。两种组合共用路径和版本参数。
func artistMediaReject() Endpoint {
	label := i18n.T("拒绝艺人素材", "Reject artist content")
	e := endpoint("POST artists/{id}/media/reject", "reject_artist_media", label, artistsPage, write, revision,
		required("field", stringEnum(apicontract.ArtistMediaFields()...)), optional("lang", string(descriptionLang.schema)))
	return e.anyOf(fmt.Sprintf(`[
 {"properties":{"field":%s},"required":["lang"]},
 {"properties":{"field":%s,"id":{},"expected_revision":{}},"additionalProperties":false}
 ]`, stringEnum(apicontract.ArtistMediaBio), stringEnum(apicontract.ArtistMediaImage))).action(label, "reject").on("artist", "id")
}

// 整张发行的忽略只带理由；针对单个来源时要写明来源，并带上所依据结论的快照编号或文件摘要。
func matchDismissal() Endpoint {
	e := endpoint("POST admin/curation/releases/{id}/match-dismissal", "dismiss_match_conflict",
		i18n.T("确认发行不对应外部来源并记录理由。scope=release 对整张发行的全部来源生效，含查询出错的来源，只传理由；省略 scope 时传 source，冲突传快照编号，未匹配传文件摘要和已有快照编号",
			"Record why a release has no external match. Use scope=release with only a reason to cover every source, including failed lookups; without scope, pass source plus the snapshot ID for a conflict, or the file digest and any snapshot ID for an unmatched release"),
		inboxPage, reversible, optional("scope", stringEnum(apicontract.DismissRelease)), optional("source", stringEnum(apicontract.MusicBrainz)),
		optional("snapshot_id", text), optional("file_digest", text), required("reason", `{"type":"string","minLength":1,"maxLength":1000}`))
	return e.anyOf(`[
 {"properties":{"id":{},"scope":{},"reason":{}},"required":["scope"],"additionalProperties":false},
 {"properties":{"id":{},"source":{},"snapshot_id":{},"file_digest":{},"reason":{}},"required":["source"],"additionalProperties":false}
 ]`).action(i18n.T("不匹配外部源", "Dismiss external match"), "dismiss").on("release", "id")
}

// anyOf 限定参数只能取给定的几种组合。
func (e Endpoint) anyOf(branches string) Endpoint {
	var schema map[string]json.RawMessage
	if err := json.Unmarshal(e.Input, &schema); err != nil {
		panic(err)
	}
	schema["anyOf"] = json.RawMessage(branches)
	input, err := json.Marshal(schema)
	if err != nil {
		panic(err)
	}
	e.Input = input
	return e
}

func stringEnum(values ...string) string {
	data, _ := json.Marshal(values)
	return `{"type":"string","enum":` + string(data) + `}`
}

const keyPairs = `{"type":"array","items":{"type":"object","additionalProperties":false,"properties":{"left_key_id":{"type":"string"},"right_key_id":{"type":"string"}},"required":["left_key_id","right_key_id"]}}`

var (
	splitTarget = fmt.Sprintf(`{"type":"object","additionalProperties":false,"properties":{
		"kind":%s,"artist_id":{"type":"string"},"display_name":{"type":"string"},"expected_revision":{"type":"integer"}
	},"required":["kind"]}`, stringEnum(apicontract.ArtistSplitTargets()...))
	revertScope = fmt.Sprintf(`{"type":"object","additionalProperties":false,"properties":{
		"kind":%s,"id":{"type":"string"},"provider":{"type":"string"},"release_id":{"type":"string"}
	},"required":["kind"]}`, stringEnum(apicontract.CurationRevertKinds()...))
	modelOverrides = fmt.Sprintf(`{"type":"object","additionalProperties":false,"properties":{
		"native_search":%s,"protocol":%s,"model":{"type":"string"},"tool_support":%s
	}}`, stringEnum(apicontract.NativeSearchOverrides()...), stringEnum(apicontract.ModelProtocols()...), stringEnum(apicontract.ToolSupportOverrides()...))
)

// Endpoints 登记工具用途、权限、参数和出参过滤；路径变量自动成为必填文本字段。
var Endpoints = []Endpoint{
	endpoint("GET similar", "similar_tracks", i18n.T("按曲目、专辑或艺人查找声音相似的曲目", "Find sonically similar tracks from a track, album, or artist"), i18n.T("曲库", "Library"), read, required("type", stringEnum("track", "album", "artist")), required("id", text), optional("count", `{"type":"integer","minimum":1,"maximum":100}`)),
	endpoint("GET admin/steward/reports/{id}", "get_issue_report", i18n.T("读取问题报告及处理状态", "Read an issue report and its current state"), inboxPage, read),
	endpoint("POST admin/steward/reports/{id}/close", "close_issue_report", i18n.T("关闭问题报告", "Close an issue report"), inboxPage, write).action(i18n.T("关闭报告", "Close report"), "dismiss"),
	endpoint("POST admin/steward/reports/{id}/opened", "mark_issue_report_opened", i18n.T("记录已打开 GitHub 填报页面", "Record that the GitHub issue form was opened"), inboxPage, write).action(i18n.T("记录打开时间", "Mark opened"), "link"),
	endpoint("GET releases/{id}/attachments", "list_release_attachments", i18n.T("列出发行文件夹里的图片附件：库根 ID、相对路径、尺寸与当前手动封面", "List the release folder's image attachments with root ID, relative path, size and the current manual cover"), inboxPage, read),
	endpoint("GET releases/{id}/external-cover", "get_external_cover", i18n.T("按来源和外部编号预览正封面，不写入；provider 为 coverartarchive 或 plugin:<插件 ID>，kind 为 release、release_group 或插件的 album", "Preview the front cover for a source and external ID without saving; provider is coverartarchive or plugin:<id>, kind is release, release_group or a plugin album"), inboxPage, read, required("provider", text), required("kind", stringEnum("release", "release_group", "album")), required("external_id", text)),
	endpoint("PUT releases/{id}/artwork", "set_release_artwork", i18n.T("把附图（source=attachment，传 root_id 和 path）或已知外部来源的正封面（source=external，传 provider、kind、external_id）设为手动封面；手动封面优先于扫描和外部补齐，不接受网址", "Set the manual cover from an attachment (source=attachment with root_id and path) or a known external front cover (source=external with provider, kind, external_id); manual covers win over scanned and external ones, and URLs are not accepted"), inboxPage, reversible, revision, required("source", stringEnum("attachment", "external")), optional("root_id", text), optional("path", text), optional("provider", text), optional("kind", stringEnum("release", "release_group", "album")), optional("external_id", text)).action(i18n.T("设封面", "Set cover"), "edit").on("release", "id"),
	endpoint("DELETE releases/{id}/artwork", "clear_release_artwork", i18n.T("清除手动封面，恢复扫描与外部来源自动选出的封面", "Clear the manual cover and go back to the automatically selected one"), inboxPage, reversible, revision).action(i18n.T("恢复自动封面", "Restore automatic cover"), "revert").on("release", "id"),

	endpoint("GET admin/inbox", "list_inbox", i18n.T("按对象列出待处理或已处理的发行、认领、艺人候选和问题报告，并统计各类别", "List pending and resolved releases, claims, artist candidates and issue reports with counts by category"), inboxPage, read, pageNumber, pageSize, optional("view", stringEnum("open", "done")), optional("category", stringEnum(append(apicontract.InboxOpenCategories(), apicontract.InboxDoneCategories()...)...))).redact("items.*.claim.location", "items.*.done.*.by.user", "items.*.artist.ignored.by.user"),
	endpoint("GET admin/curation/conflicts", "list_conflicts", i18n.T("分页列出有冲突的发行、版本线索及候选简表，按快照和候选编号读取曲表", "List conflicting releases, edition clues and match candidates"), inboxPage, read, pageNumber, pageSize, optional("category", stringEnum(apicontract.ConflictCategories()...)), optional("state", stringEnum(apicontract.ConflictStates()...))).redact("items.*.directory", "items.*.dismissal.by.user"),
	endpoint("GET admin/curation/releases/{id}/plugin-candidates", "plugin_candidates", i18n.T("按专辑名和艺人查询启用插件的候选，与本地碟数、曲数对照", "Find plugin candidates by album and artist and compare disc and track counts"), inboxPage, read, required("source", `{"type":"string","minLength":10,"maxLength":47}`), optional("title", text), optional("artist", text)),
	endpoint("GET admin/curation/unmatched", "list_unmatched", i18n.T("列出未匹配的发行、本地版本信息及查询经过", "List unmatched releases, edition details and previous searches"), inboxPage, read, pageNumber, pageSize, optional("state", stringEnum(apicontract.ConflictStates()...))).redact("items.*.directory", "items.*.dismissal.by.user"),
	matchDismissal(),
	endpoint("POST admin/curation/releases/{id}/match-selection", "select_match", i18n.T("选择外部匹配冲突的候选版本", "Select a candidate edition to resolve a match conflict"), inboxPage, write, required("source", stringEnum(apicontract.MusicBrainz)), required("snapshot_id", text), required("external_id", text)).redact("selection.by.user", "dismissal.by.user").action(i18n.T("选定匹配版本", "Select matching release"), "select").on("release", "id"),
	endpoint("GET admin/curation/relaxed-matches/counts", "count_relaxed_matches", i18n.T("统计放宽匹配的发行", "Count releases matched using relaxed criteria"), inboxPage, read),
	endpoint("GET admin/curation/relaxed-matches", "list_relaxed_matches", i18n.T("列出放宽匹配的发行", "List releases matched using relaxed criteria"), inboxPage, read, pageNumber, pageSize, optional("release_id", text), optional("scope", stringEnum(append(apicontract.RelaxedMatchScopes(), "")...))),
	endpoint("POST admin/curation/relaxed-matches/revert", "revert_relaxed_matches", i18n.T("分段撤销放宽匹配", "Undo relaxed matches in batches"), inboxPage, write, required("scope", stringEnum(apicontract.RelaxedMatchScopes()...)), optional("cursor", text)).action(i18n.T("撤销宽松匹配", "Undo relaxed matches"), "revert"),
	endpoint("GET admin/curation/corrections", "list_corrections", i18n.T("列出模型修正的发行和字段", "List releases and fields corrected by the model"), inboxPage, read, pageNumber, pageSize, optional("release_id", text), optional("state", stringEnum(apicontract.CorrectionStates()...))).redact("items.*.fields.field=lyrics", "items.*.fields.*.sources.*.directory", "items.*.fields.*.sources.*.directory_id", "items.*.fields.*.sources.*.path", "items.*.fields.*.sources.*.cue", "items.*.fields.*.review_basis.**.directory_id", "items.*.fields.*.directory_key"),
	endpoint("POST admin/curation/corrections/revert", "revert_corrections", i18n.T("撤销指定发行或全部模型修正", "Undo model corrections for one release or the whole library"), inboxPage, write, optional("scope", stringEnum(apicontract.CorrectionRevertScopes()...)), optional("release_id", text)).action(i18n.T("撤销模型修正", "Undo model corrections"), "revert").on("release", "release_id"),
	endpoint("POST admin/curation/corrections/retry", "retry_corrections", i18n.T("重新处理模型修正", "Retry model corrections"), inboxPage, write).action(i18n.T("重试模型修正", "Retry model corrections"), "retry"),
	endpoint("POST admin/curation/releases/{id}/correction", "retry_release_correction", i18n.T("重新对这张发行提出模型修正", "Request new model corrections for this release"), inboxPage, write).action(i18n.T("重新修正专辑", "Correct album again"), "retry").on("release", "id"),
	endpoint("GET admin/curation/releases/{id}/match-results", "get_match_results", i18n.T("查询发行的外部匹配结果、候选简表和快照编号", "View external matches, candidates and snapshots for a release"), inboxPage, read).redact("results.*.selection.by.user", "results.*.dismissal.by.user"),
	endpoint("GET admin/curation/releases/{id}/match-candidates/{external_id}", "get_match_candidate", i18n.T("按冲突列表的发行、快照、候选编号读取已存版本证据和曲表，可以指定碟号并分页。tracklist_status 标示整个快照曲表的完整程度。", "View saved edition evidence and tracks for a match candidate"), inboxPage, read, required("source", stringEnum(apicontract.MusicBrainz)), required("snapshot_id", text), optional("disc", `{"type":"integer","minimum":1}`), pageNumber, pageSize),
	endpoint("POST admin/curation/releases/{id}/recheck", "recheck_release", i18n.T("重新查询一张发行的外部匹配", "Check external matches for a release again"), inboxPage, write).action(i18n.T("重查专辑匹配", "Recheck album match"), "requery").on("release", "id"),
	endpoint("POST admin/curation/releases/{id}/adopt-name", "adopt_musicbrainz_name", i18n.T("采用MusicBrainz提供的名称", "Use the name from MusicBrainz"), inboxPage, reversible, required("target_id", text), required("field", stringEnum(apicontract.MatchedNameFields()...)), required("basis_operation_id", text), revision).action(i18n.T("采用来源名称", "Use source name"), "adopt").on("release", "id"),

	endpoint("GET admin/curation/settings", "get_curation_settings", i18n.T("查看自动整理设置", "View automatic curation settings"), curationPage, read),
	endpoint("PUT admin/curation/settings", "update_curation_settings", i18n.T("启用或暂停自动整理、模型修正、模型判断和联网补全介绍，调整模型与用量上限", "Enable or pause automatic curation, model corrections, judgements and web-based description generation, and change the model and usage limits"), curationPage, write, optional("enabled", boolean), optional("paused", boolean), optional("correction_enabled", boolean), optional("correction_paused", boolean), optional("judgement_enabled", boolean), optional("judgement_paused", boolean), optional("description_enabled", boolean), optional("description_paused", boolean), optional("model", text), optional("model_concurrency", integer), optional("daily_token_limit", `{}`), optional("max_request_tokens", integer), optional("max_output_tokens", `{}`)).action(i18n.T("调整自动整理", "Adjust automatic curation"), "settings"),
	endpoint("GET admin/background/queues", "get_background_queues", i18n.T("查看后台队列的状态、剩余数量和预计时间", "View background queue states, remaining items and estimated times"), curationPage, read),
	endpoint("GET admin/curation/sources", "list_sources", i18n.T("查看外部来源和密钥配置状态", "View external sources and key status"), curationPage, read).redact("items.*.keys.*.last_four"),
	endpoint("GET admin/curation/source-order", "list_source_orders", i18n.T("查看各能力的外部来源先后及版本", "View the source order and revision for each capability"), curationPage, read),
	endpoint("PUT admin/curation/source-order/{capability}", "set_source_order", i18n.T("按当前版本保存该能力的完整来源列表", "Save the source order for this capability"), curationPage, write, required("version", integer), required("sources", stringsSchema)).action(i18n.T("调整来源先后", "Change source order"), "settings"),
	endpoint("PUT admin/curation/sources/{id}", "set_source_enabled", i18n.T("更改外部来源开关", "Enable or disable an external source"), curationPage, write, required("enabled", boolean)).redact("keys.*.last_four").action(i18n.T("切换来源开关", "Toggle source"), "toggle").on("source", "id"),
	endpoint("PUT admin/curation/sources/{id}/keys/{name}", "set_source_key", i18n.T("设置外部来源密钥", "Set an external source key"), curationPage, sensitive).user(sourceKey).redact("keys.*.last_four").action(i18n.T("设置来源密钥", "Set source key"), "key").on("source", "id"),
	endpoint("DELETE admin/curation/sources/{id}/keys/{name}", "clear_source_key", i18n.T("清除外部来源密钥", "Clear an external source key"), curationPage, sensitive).redact("keys.*.last_four").action(i18n.T("清除来源密钥", "Clear source key"), "key_clear").on("source", "id"),
	endpoint("GET admin/curation/classifications", "get_classifications", i18n.T("查看本地分类统计", "View local classification counts"), curationPage, read),
	endpoint("GET admin/curation/corrections/summary", "get_correction_summary", i18n.T("查看有效修正的发行数和字段数", "View active corrected release and field counts"), curationPage, read),
	endpoint("GET admin/curation/progress", "get_curation_progress", i18n.T("查看自动整理进度和模型修正范围状态", "View automatic curation progress and correction scope status"), curationPage, read),
	endpoint("POST admin/curation/model/retry", "retry_model", i18n.T("测试并恢复自动整理模型", "Test and resume the automatic curation model"), curationPage, write).action(i18n.T("恢复整理模型", "Resume curation model"), "retry"),
	endpoint("POST admin/curation/musicbrainz/fields/backfill", "backfill_musicbrainz_fields", i18n.T("重新补全MusicBrainz字段", "Fill in missing MusicBrainz fields again"), curationPage, write).action(i18n.T("补全专辑资料", "Fill in album details"), "requery"),
	endpoint("POST admin/curation/recheck", "recheck_releases", i18n.T("重新查询未匹配的发行", "Check unmatched releases again"), curationPage, write).action(i18n.T("重查未匹配专辑", "Recheck unmatched albums"), "requery"),
	endpoint("GET admin/curation/redo/preview", "get_redo_preview", i18n.T("统计全部重新修正、查询、判断各涉及多少", "Count items affected by new corrections, searches and reviews"), curationPage, read),
	endpoint("POST admin/curation/corrections/redo", "redo_all_corrections", i18n.T("所有目录交给模型重新修正", "Request new model corrections for all folders"), curationPage, write).action(i18n.T("重新修正全库", "Correct the entire library again"), "retry"),
	endpoint("POST admin/curation/requery", "requery_all_releases", i18n.T("所有专辑重新查询外部匹配，包括已确定的", "Check external matches for all albums, including confirmed matches"), curationPage, write, required("scope", stringEnum(apicontract.RequeryAll))).action(i18n.T("重查全库匹配", "Recheck all library matches"), "requery"),
	// 全部重判（mode=all）会强制撤销并覆盖人工修改，只能由用户在界面上触发（ADR 0011）。
	endpoint("POST admin/curation/judgements/redo", "redo_unsettled_judgements", i18n.T("让模型重判搁置的和拿不准的结论", "Reassess shelved and uncertain results"), curationPage, write, required("mode", stringEnum(apicontract.JudgementUnsettled))).action(i18n.T("重判未定结果", "Reassess unresolved results"), "review"),
	endpoint("GET admin/curation/shelved", "list_shelved", i18n.T("查看搁置项", "View shelved items"), curationPage, read, pageNumber, pageSize),
	endpoint("POST admin/curation/shelved/retry", "retry_shelved", i18n.T("重试全部搁置项", "Retry all shelved items"), curationPage, write).action(i18n.T("重试全部搁置项", "Retry all shelved items"), "retry"),
	endpoint("POST admin/curation/shelved/{id}/retry", "retry_shelved_item", i18n.T("重试指定搁置项", "Retry this shelved item"), curationPage, write).action(i18n.T("重试搁置项", "Retry shelved item"), "retry").on("shelved", "id"),
	endpoint("GET admin/curation/conversations", "list_curation_conversations", i18n.T("列出自动整理会话", "List automatic curation conversations"), curationPage, read, pageNumber, pageSize),
	endpoint("GET admin/curation/batches", "list_batches", i18n.T("列出整理批次", "List curation batches"), curationPage, read, pageNumber, pageSize),
	endpoint("GET admin/curation/batches/{id}", "get_batch", i18n.T("查看整理批次详情", "View curation batch details"), curationPage, read),
	endpoint("POST admin/curation/reverts", "revert_curation_scope", i18n.T("按批次或来源分段撤销整理", "Undo curation by batch or source"), curationPage, write, required("scope", revertScope), optional("cursor", text)).action(i18n.T("撤销整理结果", "Undo curation results"), "revert"),
	endpoint("GET admin/curation/suppressions", "list_suppressions", i18n.T("列出不再提出的项目", "List suppressed suggestions"), curationPage, read, pageNumber, pageSize, optional("release_id", text)).redact("items.subject=lyrics.value"),
	endpoint("DELETE admin/curation/suppressions/{id}", "clear_suppression", i18n.T("清除不再提出标记", "Allow suggestions for this item again"), curationPage, write).action(i18n.T("恢复整理建议", "Restore curation suggestions"), "revert").on("suppression", "id"),

	endpoint("GET admin/curation/artist-web-search", "get_artist_web_queue", i18n.T("查看艺人联网整理队列", "View the online artist curation queue"), artistsPage, read),
	endpoint("POST admin/curation/artist-web-search", "start_artist_web_queue", i18n.T("开始或接续艺人联网整理", "Start or resume online artist curation"), artistsPage, write).action(i18n.T("开始整理全部艺人", "Start curation for all artists"), "start"),
	endpoint("DELETE admin/curation/artist-web-search", "stop_artist_web_queue", i18n.T("停止艺人联网整理", "Stop online artist curation"), artistsPage, write).action(i18n.T("停止整理全部艺人", "Stop curation for all artists"), "stop"),
	endpoint("GET artists/{id}/web-search", "get_artist_web_search", i18n.T("查看艺人联网整理状态", "View online artist curation status"), artistsPage, read),
	endpoint("POST artists/{id}/web-search", "start_artist_web_search", i18n.T("启动指定艺人的联网整理", "Start online curation for this artist"), artistsPage, write).action(i18n.T("联网整理艺人", "Curate artist online"), "start").on("artist", "id"),
	endpoint("GET releases/{id}/description", "get_release_description", i18n.T("按语言查看专辑介绍", "Get album description by language"), pageAlbum, read, descriptionLang),
	endpoint("GET artists/{id}/bio", "get_artist_bio", i18n.T("按语言查看艺人简介", "Get artist bio by language"), artistsPage, read, descriptionLang),
	endpoint("PUT releases/{id}/description", "update_release_description", i18n.T("修改专辑介绍", "Edit album description"), pageAlbum, reversible, revision, required("text", text), descriptionLang).action(i18n.T("修改专辑介绍", "Edit album description"), "edit").on("release", "id"),
	endpoint("POST releases/{id}/description/reject", "reject_release_description", i18n.T("标记专辑介绍不对", "Reject album description"), pageAlbum, write, revision, descriptionLang).action(i18n.T("标记专辑介绍不对", "Reject album description"), "reject").on("release", "id"),
	endpoint("PUT artists/{id}/bio", "update_artist_bio", i18n.T("修改艺人简介", "Edit artist bio"), artistsPage, reversible, revision, required("text", text), descriptionLang).action(i18n.T("修改艺人简介", "Edit artist bio"), "edit").on("artist", "id"),
	endpoint("PUT artists/{id}/links", "update_artist_links", i18n.T("保存艺人来源链接", "Save artist source links"), artistsPage, reversible, revision, required("source", stringEnum(apicontract.ArtistLinkSources()...)), required("external_id", text)).action(i18n.T("关联艺人来源", "Link artist source"), "link").on("artist", "id"),
	endpoint("POST artists/{id}/link-preview", "preview_artist_link", i18n.T("预览艺人来源链接", "Preview an artist source link"), artistsPage, read, required("url", text)),
	artistMediaReject(),
	endpoint("POST admin/curation/verifications/{pending_item_id}/decision", "decide_verification", i18n.T("处理艺人核对项：same 确认同一身份（署名只加关联，合并项合并艺人），different 记录不同身份，拿不准用 keep 保持本地并收尾；填写判断理由", "Review artist identity and record the reason for the decision"), inboxPage, reversible, required("verdict", stringEnum("same", "different", "keep")), required("reason", `{"type":"string","minLength":1,"maxLength":1000}`)).action(i18n.T("完成艺人身份核对", "Complete artist identity review"), "review").on("shelved", "pending_item_id"),
	endpoint("POST admin/curation/exceptions/{id}/accept", "accept_artist_candidate", i18n.T("采纳艺人身份建议", "Accept an artist identity suggestion"), artistsPage, sensitive).redact("exception.decided_by", "exception.input.changes.lyrics", "exception.preview.changes.field=lyrics").action(i18n.T("采纳艺人建议", "Accept artist suggestion"), "accept").on("exception", "id"),
	endpoint("POST admin/curation/exceptions/{id}/decline", "decline_artist_candidate", i18n.T("拒绝艺人身份建议", "Reject an artist identity suggestion"), artistsPage, write).redact("exception.decided_by", "exception.input.changes.lyrics", "exception.preview.changes.field=lyrics").action(i18n.T("拒绝艺人建议", "Reject artist suggestion"), "reject").on("exception", "id"),

	endpoint("GET artist-candidates", "list_artist_candidates", i18n.T("列出重复艺人候选", "List possible duplicate artists"), inboxPage, read, pageNumber, pageSize, optional("kind", stringEnum("name", "same_external", "identity")), optional("ignored", boolean)).redact("items.*.ignored.by.user"),
	endpoint("GET artists/{id}/merged-sources", "get_merged_artists", i18n.T("查看艺人已合并的来源", "View artists merged into this artist"), inboxPage, read),
	endpoint("POST artists/{id}/merge", "merge_artist", i18n.T("合并重复艺人", "Merge duplicate artists"), inboxPage, reversible, revision, required("source_artist_id", text), required("source_expected_revision", integer)).action(i18n.T("合并艺人", "Merge artists"), "merge").on("artist", "id"),
	endpoint("POST artists/{id}/split-preview", "preview_artist_split", i18n.T("预览艺人拆分并取得依据", "Preview an artist split and its basis"), inboxPage, read, required("mode", stringEnum(apicontract.ArtistSplitModes()...)), required("name_key_ids", stringsSchema), optional("group_ids", stringsSchema)),
	endpoint("POST artists/{id}/split", "split_artist", i18n.T("拆分艺人署名", "Split artist credits"), inboxPage, write, revision, required("mode", stringEnum(apicontract.ArtistSplitModes()...)), required("name_key_ids", stringsSchema), optional("group_ids", stringsSchema), required("basis", text), required("target", splitTarget)).action(i18n.T("拆分艺人署名", "Split artist credits"), "split").on("artist", "id"),
	endpoint("POST artists/{id}/aliases", "add_artist_alias", i18n.T("添加艺人别名", "Add an artist alias"), artistsPage, reversible, revision, required("name", text)).action(i18n.T("添加艺人别名", "Add artist alias"), "add").on("artist", "id"),
	endpoint("DELETE artists/{id}/aliases/{alias_id}", "remove_artist_alias", i18n.T("删除艺人别名", "Remove an artist alias"), artistsPage, reversible, revision).action(i18n.T("移除艺人别名", "Remove artist alias"), "remove").on("artist", "id"),
	endpoint("PATCH artists/{id}/name", "rename_artist", i18n.T("更新艺人名称", "Update an artist name"), inboxPage, reversible, revision, required("mode", stringEnum(apicontract.ArtistRenameModes()...)), optional("name", text)).action(i18n.T("更改艺人名称", "Change artist name"), "rename").on("artist", "id"),
	endpoint("POST artists/{id}/candidate-ignore", "ignore_artist_candidate", i18n.T("忽略或恢复重复艺人候选", "Ignore or restore a possible duplicate artist"), inboxPage, reversible, revision, required("other_artist_id", text), required("other_expected_revision", integer), required("key_pairs", keyPairs), optional("external_id", text), required("ignored", boolean)).action(i18n.T("调整重复艺人提醒", "Adjust duplicate artist alerts"), "ignore").on("artist", "id"),

	endpoint("GET release-claims", "list_release_claims", i18n.T("列出待认领的旧版本", "List older releases available to claim"), inboxPage, read, pageNumber, pageSize).redact("items.*.location.root_name", "items.*.location.directory"),
	endpoint("GET release-claims/{id}", "get_release_claim", i18n.T("查看待认领版本详情", "View a release available to claim"), inboxPage, read).redact("location.root_name", "location.directory", "reviews.*.reviewer.username", "objects.track_corrections.field=lyrics", "objects.suppressions.subject=lyrics.value"),
	endpoint("GET releases/{id}/claim-hints", "get_claim_hints", i18n.T("查看版本认领建议", "View release claim suggestions"), inboxPage, read),
	endpoint("GET releases/{id}/claim-preview", "preview_claim", i18n.T("预览认领的变更与令牌", "Preview the changes for a release claim"), inboxPage, read, required("source", text)),
	endpoint("POST releases/{id}/claim", "claim_release", i18n.T("认领旧版本的元数据和归组", "Claim metadata and grouping from an older release"), inboxPage, reversible, revision, required("source_release_id", text), required("source_revision", integer), required("preview", text)).action(i18n.T("认领旧版资料", "Claim older release metadata"), "claim").on("release", "id"),

	endpoint("GET releases/{id}/merge-preview", "preview_release_merge", i18n.T("预览发行合并并取得令牌", "Preview a release merge"), inboxPage, read, required("source", text)),
	endpoint("POST releases/{id}/merge", "merge_releases", i18n.T("合并两个发行版本", "Merge two releases"), inboxPage, reversible, required("source_release_id", text), required("token", text)).action(i18n.T("合并专辑版本", "Merge album releases"), "merge").on("release", "id"),
	endpoint("GET releases/{id}/issues", "get_release_issues", i18n.T("查看版本的元数据问题", "View metadata issues for a release"), inboxPage, read).redact("fields.field=lyrics&kind!=plugin_unverified", "fields.*.evidence.**.directory_key", "fields.*.evidence.**.directory_id", "fields.*.evidence.**.directory", "fields.*.evidence.**.path", "fields.*.evidence.**.cue", "correction_shelved.scopes.*.directory_key", "fields.*.review.by.user", "artwork_missing.review.by.user", "artwork_unselected.review.by.user", "grouping.review.by.user", "missing_tracks.review.by.user", "unidentified.review.by.user", "correction_shelved.review.by.user", "fields.*.review.reviewer", "artwork_missing.review.reviewer", "artwork_unselected.review.reviewer", "grouping.review.reviewer", "missing_tracks.review.reviewer", "unidentified.review.reviewer", "correction_shelved.review.reviewer"),
	endpoint("GET release-issues", "list_release_issues", i18n.T("列出需要核对的元数据问题", "List metadata issues that need review"), inboxPage, read, pageNumber, pageSize, optional("status", stringEnum(apicontract.IssueListStatuses()...)), optional("category", stringEnum(apicontract.IssueListCategories()...))).redact("items.*.issues.field=lyrics&kind!=plugin_unverified", "items.*.issues.*.basis.**.directory_key", "items.*.issues.*.basis.**.directory_id"),
	endpoint("POST releases/{id}/issue-review", "review_issue", i18n.T("核对发行的元数据问题", "Review a release metadata issue"), inboxPage, reversible, revision, required("issue", text), required("action", stringEnum(apicontract.IssueReviewActions()...)), optional("basis", text), optional("reason", text)).action(i18n.T("核对专辑问题", "Review album issues"), "review").on("release", "id"),
	endpoint("GET releases/{id}/evidence", "get_release_evidence", i18n.T("查看版本的整理证据", "View curation evidence for a release"), inboxPage, read).redact("fields.field=lyrics", "fields.*.evidence.**.directory", "fields.*.evidence.**.directory_id", "fields.*.evidence.**.path", "fields.*.evidence.**.cue"),
	endpoint("GET releases/{id}/corrections", "get_release_corrections", i18n.T("查看发行字段修正", "View corrections to release fields"), inboxPage, read),
	endpoint("PATCH releases/{id}/corrections", "correct_release", i18n.T("修正发行元数据", "Correct release metadata"), inboxPage, reversible, revision, correctionFields(catalog.EditableReleaseFields)).action(i18n.T("修正专辑资料", "Correct album metadata"), "edit").on("release", "id"),
	endpoint("GET tracks/{id}/corrections", "get_track_corrections", i18n.T("查看曲目字段修正", "View corrections to track fields"), inboxPage, read).redact("fields.field=lyrics"),
	endpoint("PATCH tracks/{id}/corrections", "correct_track", i18n.T("修正曲目元数据", "Correct track metadata"), inboxPage, reversible, revision, correctionFields(catalog.EditableTrackFields)).redact("fields.field=lyrics").action(i18n.T("修正曲目资料", "Correct track metadata"), "edit").on("track", "id"),
	endpoint("POST releases/{id}/group", "change_group", i18n.T("更改发行的专辑归组", "Change the album a release belongs to"), inboxPage, reversible, revision, required("action", stringEnum(apicontract.ReleaseGroupActions()...)), optional("group_id", text)).action(i18n.T("调整专辑归组", "Change album grouping"), "group").on("release", "id"),
	endpoint("POST release-groups/{id}/default", "set_group_default", i18n.T("设置专辑的默认版本", "Set the default release for an album"), inboxPage, reversible, revision, required("release_id", `{}`)).action(i18n.T("设置默认版本", "Set default release"), "default").on("release_group", "id"),

	endpoint("GET operations", "list_operations", i18n.T("查询曲库操作记录", "View library operation history"), operationsPage, read, pageNumber, pageSize, optional("source", stringEnum(apicontract.OperationSourceCuration, "")), optional("provider", text), optional("batch_id", text), optional("release_id", text), optional("group_id", text), optional("artist_id", text)).redact("items.*.origin.token_id", "items.*.origin.confirmed_by", "items.*.actor.username", "items.*.changes.fields.field=lyrics"),
	endpoint("GET operations/groups", "list_operation_groups", i18n.T("按批次汇总曲库操作记录", "Group library operations by batch"), operationsPage, read, optional("release_id", text), optional("group_id", text), optional("limit", integer)).redact("items.*.origin.token_id", "items.*.origin.confirmed_by", "items.*.actor.username", "items.*.item.origin.token_id", "items.*.item.origin.confirmed_by", "items.*.item.actor.username", "items.*.item.changes.fields.field=lyrics"),
	endpoint("POST operations/{id}/revert", "revert_operation", i18n.T("撤销指定的曲库操作", "Undo a library operation"), operationsPage, write).redact("fields.field=lyrics").action(i18n.T("撤销曲库操作", "Undo library operation"), "revert").on("operation", "id"),

	endpoint("GET library-folders", "list_library_folders", i18n.T("浏览可登记目录的绝对路径", "Browse music folders available to add"), libraryPage, read, optional("root_id", text), optional("path", text)).unsafeOutput(),
	endpoint("GET library-roots", "list_library_roots", i18n.T("查看曲库目录和扫描间隔", "View music folders and scan intervals"), libraryPage, read).redact("items.*.path"),
	endpoint("POST library-roots", "add_library_root", i18n.T("添加曲库目录", "Add a music folder"), libraryPage, sensitive).user(folderPath).redact("path").action(i18n.T("添加曲库目录", "Add music folder"), "folder"),
	endpoint("PATCH library-roots/{id}", "disable_library_root", i18n.T("停用曲库目录", "Disable a music folder"), libraryPage, write, revision, required("status", stringEnum(apicontract.LibraryRootDisabled))).redact("path").action(i18n.T("停用曲库目录", "Disable music folder"), "stop").on("library_root", "id"),
	endpoint("POST library-roots/{id}/restore", "restore_library_root", i18n.T("恢复曲库目录", "Restore a music folder"), libraryPage, write, revision).redact("path").action(i18n.T("恢复曲库目录", "Restore music folder"), "folder").on("library_root", "id"),
	endpoint("POST library-roots/{id}/relocate", "relocate_library_root", i18n.T("更换曲库目录的位置", "Change a music folder location"), libraryPage, sensitive, revision).user(folderPath).redact("path").action(i18n.T("更换曲库位置", "Change music folder location"), "move").on("library_root", "id"),
	endpoint("PUT library-roots/{id}/scan-interval", "set_root_scan_interval", i18n.T("设置曲库目录扫描间隔", "Set the scan interval for a music folder"), libraryPage, write, required("poll_interval_minutes", integer)).action(i18n.T("调整扫描间隔", "Adjust scan interval"), "schedule").on("library_root", "id"),
	endpoint("POST library-roots/{id}/exclusions", "add_root_exclusion", i18n.T("添加排除的子目录", "Exclude a subfolder from scans"), libraryPage, sensitive).user(tool.UserField{Name: "path", Label: "排除目录的绝对路径", LabelEn: "Absolute path of the excluded folder"}).redact("path").action(i18n.T("排除子目录", "Exclude subfolder"), "ignore").on("library_root", "id"),
	endpoint("DELETE library-roots/{id}/exclusions", "remove_root_exclusion", i18n.T("移除排除的子目录", "Remove a subfolder exclusion"), libraryPage, write, required("path", text)).query("path").redact("path").action(i18n.T("恢复扫描子目录", "Resume scanning subfolder"), "folder").on("library_root", "id"),
	endpoint("GET library-root-operations", "list_root_operations", i18n.T("查看目录操作记录", "View folder operation history"), libraryPage, read),
	endpoint("GET scan-schedule", "get_scan_schedule", i18n.T("查看定时扫描设置", "View the scan schedule"), libraryPage, read),
	endpoint("PUT scan-schedule", "set_scan_schedule", i18n.T("保存定时扫描时间", "Save the scheduled scan time"), libraryPage, write, required("enabled", boolean), required("hour", integer)).action(i18n.T("设置定时扫描", "Schedule scans"), "schedule"),
	endpoint("GET scans", "list_scans", i18n.T("列出扫描记录", "List past scans"), libraryPage, read, pageNumber, pageSize).redact("items.*.root_progress.name"),
	endpoint("POST scans", "start_scan", i18n.T("启动曲库扫描", "Start a library scan"), libraryPage, write, optional("mode", stringEnum(apicontract.ScanModes()...))).redact("root_progress.name").action(i18n.T("开始扫描曲库", "Scan library"), "scan"),
	endpoint("GET scans/active", "get_active_scan", i18n.T("查看正在运行的扫描", "View the scan in progress"), libraryPage, read).redact("scan.root_progress.name"),
	endpoint("GET scans/{id}", "get_scan", i18n.T("查看一次扫描的状态", "View scan status"), libraryPage, read).redact("root_progress.name"),
	endpoint("POST scans/{id}/cancel", "cancel_scan", i18n.T("取消扫描", "Cancel scan"), libraryPage, write).redact("root_progress.name").action(i18n.T("取消扫描", "Cancel scan"), "cancel").on("scan", "id"),
	endpoint("GET scans/{id}/diagnostics", "get_scan_diagnostics", i18n.T("查看扫描诊断类别与统计", "View scan diagnostics and counts"), libraryPage, read).redact("items.*.path"),
	endpoint("GET scans/{id}/report", "get_scan_report", i18n.T("查看扫描报告和新增专辑", "View the scan report and new albums"), libraryPage, read, pageNumber, pageSize),

	endpoint("GET users", "list_users", i18n.T("查看成员列表", "View members"), membersPage, read),
	endpoint("POST users", "create_user", i18n.T("创建成员并设置初始密码", "Create a member and set an initial password"), membersPage, sensitive, required("username", text)).user(password).action(i18n.T("创建成员", "Create member"), "user"),
	endpoint("PATCH users/{id}", "update_user", i18n.T("修改成员停用状态", "Enable or disable a member"), membersPage, write, required("disabled", boolean)).otherMember().action(i18n.T("更改成员状态", "Change member status"), "user").on("user", "id"),
	endpoint("POST users/{id}/password", "reset_password", i18n.T("重置成员密码", "Reset a member password"), membersPage, sensitive).user(password).otherMember().action(i18n.T("重置成员密码", "Reset member password"), "password").on("user", "id"),
	endpoint("POST users/{id}/sessions/revoke", "revoke_user_sessions", i18n.T("撤销成员的登录会话", "Revoke a member’s sessions"), membersPage, write).otherMember().action(i18n.T("注销成员登录", "Sign member out"), "logout").on("user", "id"),

	endpoint("GET system/backups", "list_backups", i18n.T("查看备份概况和文件列表", "View backup status and files"), backupsPage, read).redact("status.directory"),
	endpoint("POST system/backups", "start_backup", i18n.T("启动手动备份", "Start a manual backup"), backupsPage, write).redact("status.directory").action(i18n.T("开始备份", "Start backup"), "backup"),
	endpoint("DELETE system/backups/{name}", "delete_backup", i18n.T("删除一份指定备份", "Delete a backup"), backupsPage, sensitive).redact("status.directory").action(i18n.T("删除备份", "Delete backup"), "delete").on("backup", "name"),
	endpoint("POST system/backups/deletions", "delete_backups", i18n.T("批量删除指定备份", "Delete selected backups"), backupsPage, sensitive, required("names", stringsSchema)).redact("overview.status.directory").action(i18n.T("批量删除备份", "Delete selected backups"), "delete"),

	endpoint("GET admin/network/proxy", "get_network_proxy", i18n.T("查看出站网络代理配置", "View the outbound network proxy"), networkPage, read).redact("host", "username"),
	endpoint("PUT admin/network/proxy", "set_network_proxy", i18n.T("设置出站网络代理", "Set the outbound network proxy"), networkPage, sensitive, required("enabled", boolean), required("scheme", stringEnum(apicontract.ProxySchemes()...)), optional("host", text), optional("port", integer), optional("username", text), required("version", integer)).user(proxyPassword).redact("host", "username").action(i18n.T("设置网络代理", "Set network proxy"), "network"),
	endpoint("POST admin/network/proxy/test", "test_network_proxy", i18n.T("测试出站代理连接", "Test the outbound proxy connection"), networkPage, sensitive, optional("enabled", boolean), required("scheme", stringEnum(apicontract.ProxySchemes()...)), required("host", text), required("port", integer), optional("username", text), optional("version", integer)).user(proxyPassword).action(i18n.T("测试代理连接", "Test proxy connection"), "test"),

	endpoint("GET admin/upnp/settings", "get_lan_settings", i18n.T("查看局域网设备发现与共享设置", "View network device discovery and sharing settings"), devicesPage, read),
	endpoint("PUT admin/upnp/settings", "set_lan_settings", i18n.T("修改局域网设备发现和共享设置", "Change network device discovery and sharing settings"), devicesPage, sensitive, optional("enabled", boolean), optional("shared", boolean), optional("slimproto_enabled", boolean), optional("upnp_enabled", boolean), optional("cast_enabled", boolean), optional("airplay_enabled", boolean)).action(i18n.T("调整设备发现共享", "Adjust device discovery and sharing"), "settings"),
	endpoint("GET admin/upnp/devices", "list_lan_devices", i18n.T("查看局域网设备和分配情况", "View network devices and their assignments"), devicesPage, read).redact("items.*.address"),
	endpoint("POST admin/upnp/devices", "add_lan_device", i18n.T("登记局域网播放设备", "Add a network playback device"), devicesPage, sensitive, required("address", text), optional("kind", stringEnum(append(apicontract.ManualLANDeviceKinds(), "")...))).redact("address").action(i18n.T("添加播放设备", "Add playback device"), "device"),
	endpoint("DELETE admin/upnp/devices/{udn}", "remove_lan_device", i18n.T("移除局域网播放设备", "Remove a network playback device"), devicesPage, sensitive).action(i18n.T("移除播放设备", "Remove playback device"), "remove").on("lan_device", "udn"),
	endpoint("POST admin/upnp/devices/{udn}/pair/start", "begin_pairing", i18n.T("开始局域网设备配对", "Start pairing a network device"), devicesPage, sensitive).action(i18n.T("开始设备配对", "Start device pairing"), "pair").on("lan_device", "udn"),
	endpoint("POST admin/upnp/devices/{udn}/pair/finish", "finish_pairing", i18n.T("完成局域网设备配对", "Finish pairing a network device"), devicesPage, sensitive).user(tool.UserField{Name: "pin", Label: "设备配对码", LabelEn: "Device pairing code", Secret: true}).action(i18n.T("完成设备配对", "Finish device pairing"), "pair").on("lan_device", "udn"),
	endpoint("PUT admin/upnp/devices/{udn}/grants", "set_lan_grants", i18n.T("分配设备给指定成员", "Assign a device to selected members"), devicesPage, sensitive, required("user_ids", stringsSchema)).action(i18n.T("分配播放设备", "Assign playback device"), "user").on("lan_device", "udn"),
	endpoint("PUT admin/upnp/devices/{udn}/format", "set_lan_format", i18n.T("设置设备播放格式", "Set the device playback format"), devicesPage, write, required("codec", stringEnum(apicontract.LANDeviceCodecs()...)), optional("max_sample_rate", `{}`), optional("max_bit_depth", integer), optional("volume", stringEnum(apicontract.SlimProtoVolumeModes()...))).action(i18n.T("设置播放格式", "Set playback format"), "settings").on("lan_device", "udn"),

	endpoint("GET admin/subsonic", "get_subsonic_settings", i18n.T("查看第三方客户端开关", "View third-party client access settings"), clientsPage, read),
	endpoint("PUT admin/subsonic", "set_subsonic_enabled", i18n.T("修改第三方客户端开关", "Enable or disable third-party client access"), clientsPage, sensitive, required("enabled", boolean)).action(i18n.T("切换客户端接入", "Toggle client access"), "toggle"),

	endpoint("GET admin/scrobbling/lastfm-key", "get_lastfm_key", i18n.T("查看 Last.fm 应用密钥配置状态", "View Last.fm application key status"), scrobblingPage, read).redact("api_key_last_four", "shared_secret_last_four"),
	endpoint("PUT admin/scrobbling/lastfm-key", "set_lastfm_key", i18n.T("设置 Last.fm 应用密钥，已有连接需要重新授权", "Set the Last.fm application key. Existing connections will need authorization again."), scrobblingPage, sensitive).user(lastfmAPIKey, lastfmSharedSecret).redact("api_key_last_four", "shared_secret_last_four").action(i18n.T("设置 Last.fm 应用密钥", "Set Last.fm application key"), "key"),
	endpoint("DELETE admin/scrobbling/lastfm-key", "clear_lastfm_key", i18n.T("清除自定义 Last.fm 应用密钥，已有连接需要重新授权", "Clear the custom Last.fm application key. Existing connections will need authorization again."), scrobblingPage, sensitive).redact("api_key_last_four", "shared_secret_last_four").action(i18n.T("清除 Last.fm 应用密钥", "Clear Last.fm application key"), "key_clear"),

	endpoint("GET admin/plugins", "list_plugins", i18n.T("列出已安装的数据源插件", "List installed data source plugins"), pluginsPage, read),
	endpoint("POST admin/plugins", "install_plugin", i18n.T("使用上传预览令牌安装数据源插件", "Install a data source plugin using the upload preview"), pluginsPage, sensitive, required("preview_token", text)).action(i18n.T("安装数据源插件", "Install data source plugin"), "plugin"),
	endpoint("DELETE admin/plugins/{id}", "remove_plugin", i18n.T("卸载数据源插件", "Uninstall a data source plugin"), pluginsPage, sensitive).action(i18n.T("卸载数据源插件", "Uninstall data source plugin"), "remove").on("plugin", "id"),

	endpoint("GET me/steward/settings", "get_model_settings", i18n.T("查看当前管理员的管家模型设置", "View the administrator’s Steward model settings"), stewardPage, read).redact("key_last_four", "search_key_last_four", "endpoint", "searxng_url"),
	endpoint("PUT me/steward/settings", "update_model_settings", i18n.T("更新管家模型和搜索设置", "Update the Steward model and search settings"), stewardPage, sensitive, optional("reasoning_effort", stringEnum(apicontract.ReasoningEfforts()...)), optional("search_source", stringEnum(apicontract.SearchSources()...)), optional("searxng_url", text), optional("endpoint", text), optional("protocol", stringEnum(append(apicontract.ModelProtocols(), "")...)), optional("model", text), optional("review_model", text), optional("display_name", text), optional("default_mode", stringEnum(apicontract.ConversationModes()...)), optional("overrides", modelOverrides)).user(modelKey, tool.UserField{Name: "search_key", Label: "搜索密钥", LabelEn: "Search API key", Secret: true, Optional: true, EmptyAsNull: true}).redact("key_last_four", "search_key_last_four", "endpoint", "searxng_url").action(i18n.T("调整模型与搜索", "Adjust model and search"), "settings"),
	endpoint("POST me/steward/settings/probe", "probe_model", i18n.T("探测管家模型连接与工具能力", "Test the Steward model connection and tool support"), stewardPage, sensitive, optional("endpoint", text), optional("model", text)).user(modelKey).redact("key_last_four", "search_key_last_four", "endpoint", "searxng_url").action(i18n.T("测试模型连接", "Test model connection"), "test"),
	endpoint("POST me/steward/settings/search-test", "test_search", i18n.T("测试管家网页搜索", "Test Steward web search"), stewardPage, read),
	endpoint("GET admin/steward/settings", "get_instance_settings", i18n.T("查看成员使用管家的权限", "View member access to Steward"), stewardPage, read),
	endpoint("PUT admin/steward/settings", "set_instance_settings", i18n.T("修改成员使用管家的权限", "Change member access to Steward"), stewardPage, sensitive, required("members_enabled", boolean)).action(i18n.T("设置成员管家权限", "Set member access to Steward"), "user"),
	endpoint("GET admin/steward/egress-allowlist", "get_egress_allowlist", i18n.T("列出管家出网白名单", "List allowed hosts for Steward"), stewardPage, read).redact("items.*.host"),
	endpoint("POST admin/steward/egress-allowlist", "add_egress_host", i18n.T("添加管家出网白名单地址", "Allow Steward to access a host"), stewardPage, sensitive, required("host", text), required("port", integer)).redact("host").action(i18n.T("允许访问地址", "Allow host"), "network"),
	endpoint("DELETE admin/steward/egress-allowlist", "remove_egress_host", i18n.T("移除管家出网白名单地址", "Remove a host from Steward’s allowed hosts"), stewardPage, sensitive, required("host", text), required("port", integer)).action(i18n.T("移除允许地址", "Remove allowed host"), "remove"),

	endpoint("GET admin/diagnostics", "get_diagnostics_export", i18n.T("导出系统状态、磁盘和日志", "Export system status, disk usage and logs"), diagnosticsPage, read).unsafeOutput(),
	endpoint("GET system/version", "get_system_version", i18n.T("查看服务器版本", "View the server version"), aboutPage, read),
	endpoint("GET system/about", "get_system_about", i18n.T("查看许可和源代码地址", "View the license and source code link"), aboutPage, read),
	endpoint("GET admin/insights", "get_insights_settings", i18n.T("查看匿名统计设置与发送状态", "View anonymous statistics settings and delivery status"), aboutPage, read).redact("instance_id", "payload.instance_id"),
	endpoint("PUT admin/insights", "set_insights_enabled", i18n.T("修改匿名统计设置", "Change anonymous statistics settings"), aboutPage, sensitive, required("enabled", boolean)).redact("instance_id", "payload.instance_id").action(i18n.T("切换匿名统计", "Toggle anonymous statistics"), "toggle"),
	endpoint("POST admin/insights/notice-acknowledgement", "acknowledge_insights", i18n.T("确认已阅读匿名统计说明", "Acknowledge the anonymous statistics notice"), aboutPage, sensitive).action(i18n.T("确认统计说明", "Acknowledge statistics notice"), "accept"),
}
