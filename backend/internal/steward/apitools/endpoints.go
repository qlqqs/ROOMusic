package apitools

import (
	"encoding/json"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

var (
	pageNumber         = optional("page", `{"type":"integer","minimum":1}`)
	pageSize           = optional("page_size", `{"type":"integer","minimum":1,"maximum":100,"description":"每页条数。结果过大时会自动缩页，续读请沿用返回的 pagination.page_size，并传入 pagination.page 加一。"}`)
	revision           = required("expected_revision", `{"type":"integer","minimum":1}`)
	password           = tool.UserField{Name: "password", Label: "密码", Secret: true}
	proxyPassword      = tool.UserField{Name: "password", Label: "代理密码", Secret: true, Optional: true}
	modelKey           = tool.UserField{Name: "key", Label: "模型密钥", Secret: true, Optional: true, EmptyAsNull: true}
	sourceKey          = tool.UserField{Name: "key", Label: "数据源密钥", Secret: true}
	lastfmAPIKey       = tool.UserField{Name: "api_key", Label: "Last.fm API Key", Secret: true}
	lastfmSharedSecret = tool.UserField{Name: "shared_secret", Label: "Last.fm 共享密钥", Secret: true}
	folderPath         = tool.UserField{Name: "path", Label: "曲库目录"}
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

	endpoint("GET admin/inbox", "list_inbox", "按对象列出待处理或已处理的发行、认领与艺人候选，并统计各类别", "待处理", read, pageNumber, pageSize, optional("view", stringEnum("open", "done")), optional("category", stringEnum(append(apicontract.InboxOpenCategories(), apicontract.InboxDoneCategories()...)...))).redact("items.*.claim.location", "items.*.done.*.by.user", "items.*.artist.ignored.by.user"),
	endpoint("GET admin/curation/conflicts", "list_conflicts", "分页列出有冲突的发行、版本线索及候选简表，按快照和候选编号读取曲表", "待处理", read, pageNumber, pageSize, optional("category", stringEnum(apicontract.ConflictCategories()...)), optional("state", stringEnum(apicontract.ConflictStates()...))).redact("items.*.directory", "items.*.dismissal.by.user"),
	endpoint("GET admin/curation/releases/{id}/plugin-candidates", "plugin_candidates", "按专辑名和艺人查询启用插件的候选，与本地碟数、曲数对照", "待处理", read, required("source", `{"type":"string","minLength":10,"maxLength":47}`), optional("title", text), optional("artist", text)),
	endpoint("GET admin/curation/unmatched", "list_unmatched", "列出未匹配的发行、本地版本信息及查询经过", "待处理", read, pageNumber, pageSize, optional("state", stringEnum(apicontract.ConflictStates()...))).redact("items.*.directory", "items.*.dismissal.by.user"),
	endpoint("POST admin/curation/releases/{id}/match-dismissal", "dismiss_match_conflict", "确认发行不对应外部来源并记录理由，冲突传快照编号，未匹配传文件摘要和已有快照编号", "待处理", reversible, required("source", stringEnum(apicontract.MusicBrainz)), optional("snapshot_id", text), optional("file_digest", text), required("reason", `{"type":"string","minLength":1,"maxLength":1000}`)).action("不匹配外部源", "dismiss").on("release", "id"),
	endpoint("POST admin/curation/releases/{id}/match-selection", "select_match", "选择外部匹配冲突的候选版本", "待处理", write, required("source", stringEnum(apicontract.MusicBrainz)), required("snapshot_id", text), required("external_id", text)).redact("selection.by.user", "dismissal.by.user").action("选定匹配版本", "select").on("release", "id"),
	endpoint("GET admin/curation/relaxed-matches/counts", "count_relaxed_matches", "统计放宽匹配的发行", "待处理", read),
	endpoint("GET admin/curation/relaxed-matches", "list_relaxed_matches", "列出放宽匹配的发行", "待处理", read, pageNumber, pageSize, optional("release_id", text), optional("scope", stringEnum(append(apicontract.RelaxedMatchScopes(), "")...))),
	endpoint("POST admin/curation/relaxed-matches/revert", "revert_relaxed_matches", "分段撤销放宽匹配", "待处理", write, required("scope", stringEnum(apicontract.RelaxedMatchScopes()...)), optional("cursor", text)).action("撤销宽松匹配", "revert"),
	endpoint("GET admin/curation/corrections", "list_corrections", "列出模型修正的发行和字段", "待处理", read, pageNumber, pageSize, optional("release_id", text), optional("state", stringEnum(apicontract.CorrectionStates()...))).redact("items.*.fields.field=lyrics", "items.*.fields.*.sources.*.directory", "items.*.fields.*.sources.*.directory_id", "items.*.fields.*.sources.*.path", "items.*.fields.*.sources.*.cue", "items.*.fields.*.review_basis.**.directory_id", "items.*.fields.*.directory_key"),
	endpoint("POST admin/curation/corrections/revert", "revert_corrections", "撤销指定发行或全部模型修正", "待处理", write, optional("scope", stringEnum(apicontract.CorrectionRevertScopes()...)), optional("release_id", text)).action("撤销模型修正", "revert").on("release", "release_id"),
	endpoint("POST admin/curation/corrections/retry", "retry_corrections", "重新处理模型修正", "待处理", write).action("重试模型修正", "retry"),
	endpoint("POST admin/curation/releases/{id}/correction", "retry_release_correction", "重新对这张发行提出模型修正", "待处理", write).action("重新修正专辑", "retry").on("release", "id"),
	endpoint("GET admin/curation/releases/{id}/match-results", "get_match_results", "查询发行的外部匹配结果、候选简表和快照编号", "待处理", read).redact("results.*.selection.by.user", "results.*.dismissal.by.user"),
	endpoint("GET admin/curation/releases/{id}/match-candidates/{external_id}", "get_match_candidate", "按冲突列表的发行、快照、候选编号读取已存版本证据和曲表，可以指定碟号并分页。tracklist_status 标示整个快照曲表的完整程度。", "待处理", read, required("source", stringEnum(apicontract.MusicBrainz)), required("snapshot_id", text), optional("disc", `{"type":"integer","minimum":1}`), pageNumber, pageSize),
	endpoint("POST admin/curation/releases/{id}/recheck", "recheck_release", "重新查询一张发行的外部匹配", "待处理", write).action("重查专辑匹配", "requery").on("release", "id"),
	endpoint("POST admin/curation/releases/{id}/adopt-name", "adopt_musicbrainz_name", "采用MusicBrainz提供的名称", "待处理", reversible, required("target_id", text), required("field", stringEnum(apicontract.MatchedNameFields()...)), required("basis_operation_id", text), revision).action("采用来源名称", "adopt").on("release", "id"),

	endpoint("GET admin/curation/settings", "get_curation_settings", "查看自动整理设置", "自动整理设置", read),
	endpoint("PUT admin/curation/settings", "update_curation_settings", "修改自动整理设置、模型和额度", "自动整理设置", write, optional("enabled", boolean), optional("paused", boolean), optional("model", text), optional("model_concurrency", integer), optional("daily_token_limit", `{}`), optional("max_request_tokens", integer)).action("调整自动整理", "settings"),
	endpoint("GET admin/curation/sources", "list_sources", "查看外部来源和密钥配置状态", "自动整理设置", read).redact("items.*.keys.*.last_four"),
	endpoint("GET admin/curation/source-order", "list_source_orders", "查看各能力的外部来源先后及版本", "自动整理设置", read),
	endpoint("PUT admin/curation/source-order/{capability}", "set_source_order", "按当前版本保存该能力的完整来源列表", "自动整理设置", write, required("version", integer), required("sources", stringsSchema)).action("调整来源先后", "settings"),
	endpoint("PUT admin/curation/sources/{id}", "set_source_enabled", "更改外部来源开关", "自动整理设置", write, required("enabled", boolean)).redact("keys.*.last_four").action("切换来源开关", "toggle").on("source", "id"),
	endpoint("PUT admin/curation/sources/{id}/keys/{name}", "set_source_key", "设置外部来源密钥", "自动整理设置", sensitive).user(sourceKey).redact("keys.*.last_four").action("设置来源密钥", "key").on("source", "id"),
	endpoint("DELETE admin/curation/sources/{id}/keys/{name}", "clear_source_key", "清除外部来源密钥", "自动整理设置", sensitive).redact("keys.*.last_four").action("清除来源密钥", "key_clear").on("source", "id"),
	endpoint("GET admin/curation/classifications", "get_classifications", "查看本地分类统计", "自动整理设置", read),
	endpoint("GET admin/curation/progress", "get_curation_progress", "查看自动整理进度", "自动整理设置", read),
	endpoint("POST admin/curation/model/retry", "retry_model", "测试并恢复自动整理模型", "自动整理设置", write).action("恢复整理模型", "retry"),
	endpoint("POST admin/curation/musicbrainz/fields/backfill", "backfill_musicbrainz_fields", "重新补全MusicBrainz字段", "自动整理设置", write).action("补全专辑资料", "requery"),
	endpoint("POST admin/curation/recheck", "recheck_releases", "重新查询未匹配的发行", "自动整理设置", write).action("重查未匹配专辑", "requery"),
	endpoint("GET admin/curation/redo/preview", "get_redo_preview", "统计全部重新修正、查询、判断各涉及多少", "自动整理设置", read),
	endpoint("POST admin/curation/corrections/redo", "redo_all_corrections", "所有目录交给模型重新修正", "自动整理设置", write).action("重新修正全库", "retry"),
	endpoint("POST admin/curation/requery", "requery_all_releases", "所有专辑重新查询外部匹配，包括已确定的", "自动整理设置", write, required("scope", stringEnum(apicontract.RequeryAll))).action("重查全库匹配", "requery"),
	// 全部重判（mode=all）会强制撤销并覆盖人工修改，只能由用户在界面上触发（ADR 0011）。
	endpoint("POST admin/curation/judgements/redo", "redo_unsettled_judgements", "让模型重判搁置的和拿不准的结论", "自动整理设置", write, required("mode", stringEnum(apicontract.JudgementUnsettled))).action("重判未定结果", "review"),
	endpoint("GET admin/curation/shelved", "list_shelved", "查看搁置项", "自动整理设置", read, pageNumber, pageSize),
	endpoint("POST admin/curation/shelved/retry", "retry_shelved", "重试全部搁置项", "自动整理设置", write).action("重试全部搁置项", "retry"),
	endpoint("POST admin/curation/shelved/{id}/retry", "retry_shelved_item", "重试指定搁置项", "自动整理设置", write).action("重试搁置项", "retry").on("shelved", "id"),
	endpoint("GET admin/curation/conversations", "list_curation_conversations", "列出自动整理会话", "自动整理设置", read, pageNumber, pageSize),
	endpoint("GET admin/curation/batches", "list_batches", "列出整理批次", "自动整理设置", read, pageNumber, pageSize),
	endpoint("GET admin/curation/batches/{id}", "get_batch", "查看整理批次详情", "自动整理设置", read),
	endpoint("POST admin/curation/reverts", "revert_curation_scope", "按批次或来源分段撤销整理", "自动整理设置", write, required("scope", revertScope), optional("cursor", text)).action("撤销整理结果", "revert"),
	endpoint("GET admin/curation/suppressions", "list_suppressions", "列出不再提出的项目", "自动整理设置", read, pageNumber, pageSize, optional("release_id", text)).redact("items.subject=lyrics.value"),
	endpoint("DELETE admin/curation/suppressions/{id}", "clear_suppression", "清除不再提出标记", "自动整理设置", write).action("恢复整理建议", "revert").on("suppression", "id"),

	endpoint("GET admin/curation/artist-web-search", "get_artist_web_queue", "查看艺人联网整理队列", "艺人", read),
	endpoint("POST admin/curation/artist-web-search", "start_artist_web_queue", "开始或接续艺人联网整理", "艺人", write).action("开始整理全部艺人", "start"),
	endpoint("DELETE admin/curation/artist-web-search", "stop_artist_web_queue", "停止艺人联网整理", "艺人", write).action("停止整理全部艺人", "stop"),
	endpoint("GET artists/{id}/web-search", "get_artist_web_search", "查看艺人联网整理状态", "艺人", read),
	endpoint("POST artists/{id}/web-search", "start_artist_web_search", "启动指定艺人的联网整理", "艺人", write).action("联网整理艺人", "start").on("artist", "id"),
	endpoint("PUT artists/{id}/bio", "update_artist_bio", "修改艺人简介", "艺人", reversible, revision, required("text", text), required("lang", stringEnum(apicontract.ArtistBioLanguages()...))).action("修改艺人简介", "edit").on("artist", "id"),
	endpoint("PUT artists/{id}/links", "update_artist_links", "保存艺人来源链接", "艺人", reversible, revision, required("source", stringEnum(apicontract.ArtistLinkSources()...)), required("external_id", text)).action("关联艺人来源", "link").on("artist", "id"),
	endpoint("POST artists/{id}/link-preview", "preview_artist_link", "预览艺人来源链接", "艺人", read, required("url", text)),
	endpoint("POST artists/{id}/media/reject", "reject_artist_media", "拒绝艺人素材", "艺人", write, revision, required("field", stringEnum(apicontract.ArtistMediaFields()...))).action("拒绝艺人素材", "reject").on("artist", "id"),
	endpoint("POST admin/curation/verifications/{pending_item_id}/decision", "decide_verification", "处理艺人核对项：same 确认同一身份（署名只加关联，合并项合并艺人），different 记录不同身份，拿不准用 keep 保持本地并收尾；填写判断理由", "待处理", reversible, required("verdict", stringEnum("same", "different", "keep")), required("reason", `{"type":"string","minLength":1,"maxLength":1000}`)).action("完成艺人身份核对", "review").on("shelved", "pending_item_id"),
	endpoint("POST admin/curation/exceptions/{id}/accept", "accept_artist_candidate", "采纳艺人身份或素材建议", "艺人", sensitive).redact("exception.decided_by", "exception.input.changes.lyrics", "exception.preview.changes.field=lyrics").action("采纳艺人建议", "accept").on("exception", "id"),
	endpoint("POST admin/curation/exceptions/{id}/decline", "decline_artist_candidate", "拒绝艺人身份或素材建议", "艺人", write).redact("exception.decided_by", "exception.input.changes.lyrics", "exception.preview.changes.field=lyrics").action("拒绝艺人建议", "reject").on("exception", "id"),

	endpoint("GET artist-candidates", "list_artist_candidates", "列出重复艺人候选", "待处理", read, pageNumber, pageSize, optional("kind", stringEnum("name", "same_external", "identity")), optional("ignored", boolean)).redact("items.*.ignored.by.user"),
	endpoint("GET artists/{id}/merged-sources", "get_merged_artists", "查看艺人已合并的来源", "待处理", read),
	endpoint("POST artists/{id}/merge", "merge_artist", "合并重复艺人", "待处理", reversible, revision, required("source_artist_id", text), required("source_expected_revision", integer)).action("合并艺人", "merge").on("artist", "id"),
	endpoint("POST artists/{id}/split-preview", "preview_artist_split", "预览艺人拆分并取得依据", "待处理", read, required("mode", stringEnum(apicontract.ArtistSplitModes()...)), required("name_key_ids", stringsSchema), optional("group_ids", stringsSchema)),
	endpoint("POST artists/{id}/split", "split_artist", "拆分艺人署名", "待处理", write, revision, required("mode", stringEnum(apicontract.ArtistSplitModes()...)), required("name_key_ids", stringsSchema), optional("group_ids", stringsSchema), required("basis", text), required("target", splitTarget)).action("拆分艺人署名", "split").on("artist", "id"),
	endpoint("POST artists/{id}/aliases", "add_artist_alias", "添加艺人别名", "艺人", reversible, revision, required("name", text)).action("添加艺人别名", "add").on("artist", "id"),
	endpoint("DELETE artists/{id}/aliases/{alias_id}", "remove_artist_alias", "删除艺人别名", "艺人", reversible, revision).action("移除艺人别名", "remove").on("artist", "id"),
	endpoint("PATCH artists/{id}/name", "rename_artist", "更新艺人名称", "待处理", reversible, revision, required("mode", stringEnum(apicontract.ArtistRenameModes()...)), optional("name", text)).action("更改艺人名称", "rename").on("artist", "id"),
	endpoint("POST artists/{id}/candidate-ignore", "ignore_artist_candidate", "忽略或恢复重复艺人候选", "待处理", reversible, revision, required("other_artist_id", text), required("other_expected_revision", integer), required("key_pairs", keyPairs), optional("external_id", text), required("ignored", boolean)).action("调整重复艺人提醒", "ignore").on("artist", "id"),

	endpoint("GET release-claims", "list_release_claims", "列出待认领的旧版本", "待处理", read, pageNumber, pageSize).redact("items.*.location.root_name", "items.*.location.directory"),
	endpoint("GET release-claims/{id}", "get_release_claim", "查看待认领版本详情", "待处理", read).redact("location.root_name", "location.directory", "reviews.*.reviewer.username", "objects.track_corrections.field=lyrics", "objects.suppressions.subject=lyrics.value"),
	endpoint("GET releases/{id}/claim-hints", "get_claim_hints", "查看版本认领建议", "待处理", read),
	endpoint("GET releases/{id}/claim-preview", "preview_claim", "预览认领的变更与令牌", "待处理", read, required("source", text)),
	endpoint("POST releases/{id}/claim", "claim_release", "认领旧版本的元数据和归组", "待处理", reversible, revision, required("source_release_id", text), required("source_revision", integer), required("preview", text)).action("认领旧版资料", "claim").on("release", "id"),

	endpoint("GET releases/{id}/merge-preview", "preview_release_merge", "预览发行合并并取得令牌", "待处理", read, required("source", text)),
	endpoint("POST releases/{id}/merge", "merge_releases", "合并两个发行版本", "待处理", reversible, required("source_release_id", text), required("token", text)).action("合并专辑版本", "merge").on("release", "id"),
	endpoint("GET releases/{id}/issues", "get_release_issues", "查看版本的元数据问题", "待处理", read).redact("fields.field=lyrics&kind!=plugin_unverified", "fields.*.evidence.**.directory_key", "fields.*.evidence.**.directory_id", "fields.*.evidence.**.directory", "fields.*.evidence.**.path", "fields.*.evidence.**.cue", "correction_shelved.scopes.*.directory_key", "fields.*.review.by.user", "grouping.review.by.user", "missing_tracks.review.by.user", "unidentified.review.by.user", "correction_shelved.review.by.user", "fields.*.review.reviewer", "grouping.review.reviewer", "missing_tracks.review.reviewer", "unidentified.review.reviewer", "correction_shelved.review.reviewer"),
	endpoint("GET release-issues", "list_release_issues", "列出需要核对的元数据问题", "待处理", read, pageNumber, pageSize, optional("status", stringEnum(apicontract.IssueListStatuses()...)), optional("category", stringEnum(apicontract.IssueListCategories()...))).redact("items.*.issues.field=lyrics&kind!=plugin_unverified", "items.*.issues.*.basis.**.directory_key", "items.*.issues.*.basis.**.directory_id"),
	endpoint("POST releases/{id}/issue-review", "review_issue", "核对发行的元数据问题", "待处理", reversible, revision, required("issue", text), required("action", stringEnum(apicontract.IssueReviewActions()...)), optional("basis", text)).action("核对专辑问题", "review").on("release", "id"),
	endpoint("GET releases/{id}/evidence", "get_release_evidence", "查看版本的整理证据", "待处理", read).redact("fields.field=lyrics", "fields.*.evidence.**.directory", "fields.*.evidence.**.directory_id", "fields.*.evidence.**.path", "fields.*.evidence.**.cue"),
	endpoint("GET releases/{id}/corrections", "get_release_corrections", "查看发行字段修正", "待处理", read),
	endpoint("PATCH releases/{id}/corrections", "correct_release", "修正发行元数据", "待处理", reversible, revision, correctionFields(catalog.EditableReleaseFields)).action("修正专辑资料", "edit").on("release", "id"),
	endpoint("GET tracks/{id}/corrections", "get_track_corrections", "查看曲目字段修正", "待处理", read).redact("fields.field=lyrics"),
	endpoint("PATCH tracks/{id}/corrections", "correct_track", "修正曲目元数据", "待处理", reversible, revision, correctionFields(catalog.EditableTrackFields)).redact("fields.field=lyrics").action("修正曲目资料", "edit").on("track", "id"),
	endpoint("POST releases/{id}/group", "change_group", "更改发行的专辑归组", "待处理", reversible, revision, required("action", stringEnum(apicontract.ReleaseGroupActions()...)), optional("group_id", text)).action("调整专辑归组", "group").on("release", "id"),
	endpoint("POST release-groups/{id}/default", "set_group_default", "设置专辑的默认版本", "待处理", reversible, revision, required("release_id", `{}`)).action("设置默认版本", "default").on("release_group", "id"),

	endpoint("GET operations", "list_operations", "查询曲库操作记录", "操作记录", read, pageNumber, pageSize, optional("source", stringEnum(apicontract.OperationSourceCuration, "")), optional("provider", text), optional("batch_id", text), optional("release_id", text), optional("group_id", text), optional("artist_id", text)).redact("items.*.origin.token_id", "items.*.origin.confirmed_by", "items.*.actor.username", "items.*.changes.fields.field=lyrics"),
	endpoint("GET operations/groups", "list_operation_groups", "按批次汇总曲库操作记录", "操作记录", read, optional("release_id", text), optional("group_id", text), optional("limit", integer)).redact("items.*.origin.token_id", "items.*.origin.confirmed_by", "items.*.actor.username", "items.*.item.origin.token_id", "items.*.item.origin.confirmed_by", "items.*.item.actor.username", "items.*.item.changes.fields.field=lyrics"),
	endpoint("POST operations/{id}/revert", "revert_operation", "撤销指定的曲库操作", "操作记录", write).redact("fields.field=lyrics").action("撤销曲库操作", "revert").on("operation", "id"),

	endpoint("GET library-folders", "list_library_folders", "浏览可登记目录的绝对路径", "曲库设置", read, optional("root_id", text), optional("path", text)).unsafeOutput(),
	endpoint("GET library-roots", "list_library_roots", "查看曲库目录和扫描间隔", "曲库设置", read).redact("items.*.path"),
	endpoint("POST library-roots", "add_library_root", "添加曲库目录", "曲库设置", sensitive).user(folderPath).redact("path").action("添加曲库目录", "folder"),
	endpoint("PATCH library-roots/{id}", "disable_library_root", "停用曲库目录", "曲库设置", write, revision, required("status", stringEnum(apicontract.LibraryRootDisabled))).redact("path").action("停用曲库目录", "stop").on("library_root", "id"),
	endpoint("POST library-roots/{id}/restore", "restore_library_root", "恢复曲库目录", "曲库设置", write, revision).redact("path").action("恢复曲库目录", "folder").on("library_root", "id"),
	endpoint("POST library-roots/{id}/relocate", "relocate_library_root", "更换曲库目录的位置", "曲库设置", sensitive, revision).user(folderPath).redact("path").action("更换曲库位置", "move").on("library_root", "id"),
	endpoint("PUT library-roots/{id}/scan-interval", "set_root_scan_interval", "设置曲库目录扫描间隔", "曲库设置", write, required("poll_interval_minutes", integer)).action("调整扫描间隔", "schedule").on("library_root", "id"),
	endpoint("POST library-roots/{id}/exclusions", "add_root_exclusion", "添加排除的子目录", "曲库设置", sensitive).user(tool.UserField{Name: "path", Label: "排除目录的绝对路径"}).redact("path").action("排除子目录", "ignore").on("library_root", "id"),
	endpoint("DELETE library-roots/{id}/exclusions", "remove_root_exclusion", "移除排除的子目录", "曲库设置", write, required("path", text)).query("path").redact("path").action("恢复扫描子目录", "folder").on("library_root", "id"),
	endpoint("GET library-root-operations", "list_root_operations", "查看目录操作记录", "曲库设置", read),
	endpoint("GET scan-schedule", "get_scan_schedule", "查看定时扫描设置", "曲库设置", read),
	endpoint("PUT scan-schedule", "set_scan_schedule", "保存定时扫描时间", "曲库设置", write, required("enabled", boolean), required("hour", integer)).action("设置定时扫描", "schedule"),
	endpoint("GET scans", "list_scans", "列出扫描记录", "曲库设置", read, pageNumber, pageSize).redact("items.*.root_progress.name"),
	endpoint("POST scans", "start_scan", "启动曲库扫描", "曲库设置", write, optional("mode", stringEnum(apicontract.ScanModes()...))).redact("root_progress.name").action("开始扫描曲库", "scan"),
	endpoint("GET scans/active", "get_active_scan", "查看正在运行的扫描", "曲库设置", read).redact("scan.root_progress.name"),
	endpoint("GET scans/{id}", "get_scan", "查看一次扫描的状态", "曲库设置", read).redact("root_progress.name"),
	endpoint("POST scans/{id}/cancel", "cancel_scan", "取消扫描", "曲库设置", write).redact("root_progress.name").action("取消扫描", "cancel").on("scan", "id"),
	endpoint("GET scans/{id}/diagnostics", "get_scan_diagnostics", "查看扫描诊断类别与统计", "曲库设置", read).redact("items.*.path"),
	endpoint("GET scans/{id}/report", "get_scan_report", "查看扫描报告和新增专辑", "曲库设置", read, pageNumber, pageSize),

	endpoint("GET users", "list_users", "查看成员列表", "成员", read),
	endpoint("POST users", "create_user", "创建成员并设置初始密码", "成员", sensitive, required("username", text)).user(password).action("创建成员", "user"),
	endpoint("PATCH users/{id}", "update_user", "修改成员停用状态", "成员", write, required("disabled", boolean)).otherMember().action("更改成员状态", "user").on("user", "id"),
	endpoint("POST users/{id}/password", "reset_password", "重置成员密码", "成员", sensitive).user(password).otherMember().action("重置成员密码", "password").on("user", "id"),
	endpoint("POST users/{id}/sessions/revoke", "revoke_user_sessions", "撤销成员的登录会话", "成员", write).otherMember().action("注销成员登录", "logout").on("user", "id"),

	endpoint("GET system/backups", "list_backups", "查看备份概况和文件列表", "备份", read).redact("status.directory"),
	endpoint("POST system/backups", "start_backup", "启动手动备份", "备份", write).redact("status.directory").action("开始备份", "backup"),
	endpoint("DELETE system/backups/{name}", "delete_backup", "删除一份指定备份", "备份", sensitive).redact("status.directory").action("删除备份", "delete").on("backup", "name"),
	endpoint("POST system/backups/deletions", "delete_backups", "批量删除指定备份", "备份", sensitive, required("names", stringsSchema)).redact("overview.status.directory").action("批量删除备份", "delete"),

	endpoint("GET admin/network/proxy", "get_network_proxy", "查看出站网络代理配置", "网络", read).redact("host", "username"),
	endpoint("PUT admin/network/proxy", "set_network_proxy", "设置出站网络代理", "网络", sensitive, required("enabled", boolean), required("scheme", stringEnum(apicontract.ProxySchemes()...)), optional("host", text), optional("port", integer), optional("username", text), required("version", integer)).user(proxyPassword).redact("host", "username").action("设置网络代理", "network"),
	endpoint("POST admin/network/proxy/test", "test_network_proxy", "测试出站代理连接", "网络", sensitive, optional("enabled", boolean), required("scheme", stringEnum(apicontract.ProxySchemes()...)), required("host", text), required("port", integer), optional("username", text), optional("version", integer)).user(proxyPassword).action("测试代理连接", "test"),

	endpoint("GET admin/upnp/settings", "get_lan_settings", "查看局域网设备发现与共享设置", "局域网设备", read),
	endpoint("PUT admin/upnp/settings", "set_lan_settings", "修改局域网设备发现和共享设置", "局域网设备", sensitive, optional("enabled", boolean), optional("shared", boolean), optional("slimproto_enabled", boolean), optional("upnp_enabled", boolean), optional("cast_enabled", boolean), optional("airplay_enabled", boolean)).action("调整设备发现共享", "settings"),
	endpoint("GET admin/upnp/devices", "list_lan_devices", "查看局域网设备和分配情况", "局域网设备", read).redact("items.*.address"),
	endpoint("POST admin/upnp/devices", "add_lan_device", "登记局域网播放设备", "局域网设备", sensitive, required("address", text), optional("kind", stringEnum(append(apicontract.ManualLANDeviceKinds(), "")...))).redact("address").action("添加播放设备", "device"),
	endpoint("DELETE admin/upnp/devices/{udn}", "remove_lan_device", "移除局域网播放设备", "局域网设备", sensitive).action("移除播放设备", "remove").on("lan_device", "udn"),
	endpoint("POST admin/upnp/devices/{udn}/pair/start", "begin_pairing", "开始局域网设备配对", "局域网设备", sensitive).action("开始设备配对", "pair").on("lan_device", "udn"),
	endpoint("POST admin/upnp/devices/{udn}/pair/finish", "finish_pairing", "完成局域网设备配对", "局域网设备", sensitive).user(tool.UserField{Name: "pin", Label: "设备配对码", Secret: true}).action("完成设备配对", "pair").on("lan_device", "udn"),
	endpoint("PUT admin/upnp/devices/{udn}/grants", "set_lan_grants", "分配设备给指定成员", "局域网设备", sensitive, required("user_ids", stringsSchema)).action("分配播放设备", "user").on("lan_device", "udn"),
	endpoint("PUT admin/upnp/devices/{udn}/format", "set_lan_format", "设置设备播放格式", "局域网设备", write, required("codec", stringEnum(apicontract.LANDeviceCodecs()...)), optional("max_sample_rate", `{}`), optional("max_bit_depth", integer), optional("volume", stringEnum(apicontract.SlimProtoVolumeModes()...))).action("设置播放格式", "settings").on("lan_device", "udn"),

	endpoint("GET admin/subsonic", "get_subsonic_settings", "查看第三方客户端开关", "第三方客户端", read),
	endpoint("PUT admin/subsonic", "set_subsonic_enabled", "修改第三方客户端开关", "第三方客户端", sensitive, required("enabled", boolean)).action("切换客户端接入", "toggle"),

	endpoint("GET admin/scrobbling/lastfm-key", "get_lastfm_key", "查看 Last.fm 应用密钥配置状态", "听歌同步", read).redact("api_key_last_four", "shared_secret_last_four"),
	endpoint("PUT admin/scrobbling/lastfm-key", "set_lastfm_key", "设置 Last.fm 应用密钥，已有连接需要重新授权", "听歌同步", sensitive).user(lastfmAPIKey, lastfmSharedSecret).redact("api_key_last_four", "shared_secret_last_four").action("设置 Last.fm 应用密钥", "key"),
	endpoint("DELETE admin/scrobbling/lastfm-key", "clear_lastfm_key", "清除自定义 Last.fm 应用密钥，已有连接需要重新授权", "听歌同步", sensitive).redact("api_key_last_four", "shared_secret_last_four").action("清除 Last.fm 应用密钥", "key_clear"),

	endpoint("GET admin/plugins", "list_plugins", "列出已安装的数据源插件", "数据源插件", read),
	endpoint("POST admin/plugins", "install_plugin", "使用上传预览令牌安装数据源插件", "数据源插件", sensitive, required("preview_token", text)).action("安装数据源插件", "plugin"),
	endpoint("DELETE admin/plugins/{id}", "remove_plugin", "卸载数据源插件", "数据源插件", sensitive).action("卸载数据源插件", "remove").on("plugin", "id"),

	endpoint("GET me/steward/settings", "get_model_settings", "查看当前管理员的管家模型设置", "Agent 设置", read).redact("key_last_four", "search_key_last_four", "endpoint", "searxng_url"),
	endpoint("PUT me/steward/settings", "update_model_settings", "更新管家模型和搜索设置", "Agent 设置", sensitive, optional("reasoning_effort", stringEnum(apicontract.ReasoningEfforts()...)), optional("search_source", stringEnum(apicontract.SearchSources()...)), optional("searxng_url", text), optional("endpoint", text), optional("protocol", stringEnum(append(apicontract.ModelProtocols(), "")...)), optional("model", text), optional("review_model", text), optional("display_name", text), optional("default_mode", stringEnum(apicontract.ConversationModes()...)), optional("overrides", modelOverrides)).user(modelKey, tool.UserField{Name: "search_key", Label: "搜索密钥", Secret: true, Optional: true, EmptyAsNull: true}).redact("key_last_four", "search_key_last_four", "endpoint", "searxng_url").action("调整模型与搜索", "settings"),
	endpoint("POST me/steward/settings/probe", "probe_model", "探测管家模型连接与工具能力", "Agent 设置", sensitive, optional("endpoint", text), optional("model", text)).user(modelKey).redact("key_last_four", "search_key_last_four", "endpoint", "searxng_url").action("测试模型连接", "test"),
	endpoint("POST me/steward/settings/search-test", "test_search", "测试管家网页搜索", "Agent 设置", read),
	endpoint("GET admin/steward/settings", "get_instance_settings", "查看成员使用管家的权限", "Agent 设置", read),
	endpoint("PUT admin/steward/settings", "set_instance_settings", "修改成员使用管家的权限", "Agent 设置", sensitive, required("members_enabled", boolean)).action("设置成员管家权限", "user"),
	endpoint("GET admin/steward/egress-allowlist", "get_egress_allowlist", "列出管家出网白名单", "Agent 设置", read).redact("items.*.host"),
	endpoint("POST admin/steward/egress-allowlist", "add_egress_host", "添加管家出网白名单地址", "Agent 设置", sensitive, required("host", text), required("port", integer)).redact("host").action("允许访问地址", "network"),
	endpoint("DELETE admin/steward/egress-allowlist", "remove_egress_host", "移除管家出网白名单地址", "Agent 设置", sensitive, required("host", text), required("port", integer)).action("移除允许地址", "remove"),

	endpoint("GET admin/diagnostics", "get_diagnostics_export", "导出系统状态、磁盘和日志", "诊断", read).unsafeOutput(),
	endpoint("GET system/version", "get_system_version", "查看服务器版本", "关于", read),
	endpoint("GET system/about", "get_system_about", "查看许可和源代码地址", "关于", read),
	endpoint("GET admin/insights", "get_insights_settings", "查看匿名统计设置与发送状态", "关于", read).redact("instance_id", "payload.instance_id"),
	endpoint("PUT admin/insights", "set_insights_enabled", "修改匿名统计设置", "关于", sensitive, required("enabled", boolean)).redact("instance_id", "payload.instance_id").action("切换匿名统计", "toggle"),
	endpoint("POST admin/insights/notice-acknowledgement", "acknowledge_insights", "确认已阅读匿名统计说明", "关于", sensitive).action("确认统计说明", "accept"),
}
