package apitools

import (
	"slices"
	"strings"
	"testing"
)

func TestStewardAPIRedactionAllowlist(t *testing.T) {
	// 仅允许隐藏目录与定位路径、歌词、账号与操作者、凭据尾段、令牌及实例编号、服务与设备地址。
	// 两侧取值、理由、引用与证据对象应完整保留。
	allowed := map[string][]string{
		"list_inbox":               {"items.*.claim.location", "items.*.done.*.by.user", "items.*.artist.ignored.by.user"},
		"select_match":             {"selection.by.user", "dismissal.by.user"},
		"get_match_results":        {"results.*.selection.by.user", "results.*.dismissal.by.user"},
		"list_artist_candidates":   {"items.*.ignored.by.user"},
		"list_conflicts":           {"items.*.directory", "items.*.dismissal.by.user"},
		"list_unmatched":           {"items.*.directory", "items.*.dismissal.by.user"},
		"list_corrections":         {"items.*.fields.field=lyrics", "items.*.fields.*.sources.*.directory", "items.*.fields.*.sources.*.directory_id", "items.*.fields.*.sources.*.path", "items.*.fields.*.sources.*.cue", "items.*.fields.*.review_basis.**.directory_id", "items.*.fields.*.directory_key"},
		"list_sources":             {"items.*.keys.*.last_four"},
		"set_source_enabled":       {"keys.*.last_four"},
		"set_source_key":           {"keys.*.last_four"},
		"clear_source_key":         {"keys.*.last_four"},
		"list_suppressions":        {"items.subject=lyrics.value"},
		"accept_artist_candidate":  {"exception.decided_by", "exception.input.changes.lyrics", "exception.preview.changes.field=lyrics"},
		"decline_artist_candidate": {"exception.decided_by", "exception.input.changes.lyrics", "exception.preview.changes.field=lyrics"},
		"list_release_claims":      {"items.*.location.root_name", "items.*.location.directory"},
		"get_release_claim":        {"location.root_name", "location.directory", "reviews.*.reviewer.username", "objects.track_corrections.field=lyrics", "objects.suppressions.subject=lyrics.value"},
		"get_release_issues":       {"fields.field=lyrics&kind!=plugin_unverified", "fields.*.evidence.**.directory_key", "fields.*.evidence.**.directory_id", "fields.*.evidence.**.directory", "fields.*.evidence.**.path", "fields.*.evidence.**.cue", "correction_shelved.scopes.*.directory_key", "fields.*.review.by.user", "artwork_missing.review.by.user", "artwork_unselected.review.by.user", "grouping.review.by.user", "missing_tracks.review.by.user", "unidentified.review.by.user", "correction_shelved.review.by.user", "fields.*.review.reviewer", "artwork_missing.review.reviewer", "artwork_unselected.review.reviewer", "grouping.review.reviewer", "missing_tracks.review.reviewer", "unidentified.review.reviewer", "correction_shelved.review.reviewer"},
		"list_release_issues":      {"items.*.issues.field=lyrics&kind!=plugin_unverified", "items.*.issues.*.basis.**.directory_key", "items.*.issues.*.basis.**.directory_id"},
		"get_release_evidence":     {"fields.field=lyrics", "fields.*.evidence.**.directory", "fields.*.evidence.**.directory_id", "fields.*.evidence.**.path", "fields.*.evidence.**.cue"},
		"get_track_corrections":    {"fields.field=lyrics"},
		"correct_track":            {"fields.field=lyrics"},
		"list_operations":          {"items.*.origin.token_id", "items.*.origin.confirmed_by", "items.*.actor.username", "items.*.changes.fields.field=lyrics"},
		"list_operation_groups":    {"items.*.origin.token_id", "items.*.origin.confirmed_by", "items.*.actor.username", "items.*.item.origin.token_id", "items.*.item.origin.confirmed_by", "items.*.item.actor.username", "items.*.item.changes.fields.field=lyrics"},
		"revert_operation":         {"fields.field=lyrics"},
		"list_library_roots":       {"items.*.path"},
		"add_library_root":         {"path"},
		"disable_library_root":     {"path"},
		"restore_library_root":     {"path"},
		"relocate_library_root":    {"path"},
		"add_root_exclusion":       {"path"},
		"remove_root_exclusion":    {"path"},
		"list_scans":               {"items.*.root_progress.name"},
		"start_scan":               {"root_progress.name"},
		"get_active_scan":          {"scan.root_progress.name"},
		"get_scan":                 {"root_progress.name"},
		"cancel_scan":              {"root_progress.name"},
		"get_scan_diagnostics":     {"items.*.path"},
		"list_backups":             {"status.directory"},
		"start_backup":             {"status.directory"},
		"delete_backup":            {"status.directory"},
		"delete_backups":           {"overview.status.directory"},
		"get_network_proxy":        {"host", "username"},
		"set_network_proxy":        {"host", "username"},
		"list_lan_devices":         {"items.*.address"},
		"add_lan_device":           {"address"},
		"get_lastfm_key":           {"api_key_last_four", "shared_secret_last_four"},
		"set_lastfm_key":           {"api_key_last_four", "shared_secret_last_four"},
		"clear_lastfm_key":         {"api_key_last_four", "shared_secret_last_four"},
		"get_model_settings":       {"key_last_four", "search_key_last_four", "endpoint", "searxng_url"},
		"update_model_settings":    {"key_last_four", "search_key_last_four", "endpoint", "searxng_url"},
		"probe_model":              {"key_last_four", "search_key_last_four", "endpoint", "searxng_url"},
		"get_egress_allowlist":     {"items.*.host"},
		"add_egress_host":          {"host"},
		"get_insights_settings":    {"instance_id", "payload.instance_id"},
		"set_insights_enabled":     {"instance_id", "payload.instance_id"},
	}
	for _, endpoint := range Endpoints {
		name := strings.TrimPrefix(endpoint.Tool, "api_")
		got := slices.Clone(endpoint.Redact)
		want := allowed[name]
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s 脱敏路径为 %q，允许 %q", endpoint.Tool, got, want)
		}
		delete(allowed, name)
	}
	for name := range allowed {
		t.Errorf("api_%s 已不存在，仍有脱敏白名单", name)
	}
}
