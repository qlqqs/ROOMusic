package apitools

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
)

func TestEndpointEnumContracts(t *testing.T) {
	fields := endpointInputFields(t)
	const conflictCategory = "api_list_conflicts.category"
	const conflictState = "api_list_conflicts.state"
	want := map[string][]string{
		"api_set_release_artwork.kind":                      {"release", "release_group", "album"},
		"api_get_external_cover.kind":                       {"release", "release_group", "album"},
		"api_set_release_artwork.source":                    {"attachment", "external"},
		"api_list_inbox.view":                               {"open", "done"},
		"api_list_inbox.category":                           append(apicontract.InboxOpenCategories(), apicontract.InboxDoneCategories()...),
		"api_decide_verification.verdict":                   {"same", "different", "keep"},
		conflictCategory:                                    apicontract.ConflictCategories(),
		conflictState:                                       apicontract.ConflictStates(),
		"api_list_unmatched.state":                          apicontract.ConflictStates(),
		"api_dismiss_match_conflict.source":                 {apicontract.MusicBrainz},
		"api_dismiss_match_conflict.scope":                  {apicontract.DismissRelease},
		"api_select_match.source":                           {apicontract.MusicBrainz},
		"api_get_match_candidate.source":                    {apicontract.MusicBrainz},
		"api_list_relaxed_matches.scope":                    append(apicontract.RelaxedMatchScopes(), ""),
		"api_revert_relaxed_matches.scope":                  apicontract.RelaxedMatchScopes(),
		"api_list_corrections.state":                        apicontract.CorrectionStates(),
		"api_requery_all_releases.scope":                    {apicontract.RequeryAll},
		"api_redo_unsettled_judgements.mode":                {apicontract.JudgementUnsettled},
		"api_revert_corrections.scope":                      apicontract.CorrectionRevertScopes(),
		"api_adopt_musicbrainz_name.field":                  apicontract.MatchedNameFields(),
		"api_revert_curation_scope.scope.kind":              apicontract.CurationRevertKinds(),
		"api_list_artist_candidates.kind":                   {"name", "same_external", "identity"},
		"api_get_artist_bio.lang":                           apicontract.ArtistBioLanguages(),
		"api_get_release_description.lang":                  apicontract.ArtistBioLanguages(),
		"api_reject_artist_media.lang":                      apicontract.ArtistBioLanguages(),
		"api_reject_release_description.lang":               apicontract.ArtistBioLanguages(),
		"api_update_release_description.lang":               apicontract.ArtistBioLanguages(),
		"api_update_artist_bio.lang":                        apicontract.ArtistBioLanguages(),
		"api_update_artist_links.source":                    apicontract.ArtistLinkSources(),
		"api_reject_artist_media.field":                     apicontract.ArtistMediaFields(),
		"api_preview_artist_split.mode":                     apicontract.ArtistSplitModes(),
		"api_split_artist.mode":                             apicontract.ArtistSplitModes(),
		"api_split_artist.target.kind":                      apicontract.ArtistSplitTargets(),
		"api_rename_artist.mode":                            apicontract.ArtistRenameModes(),
		"api_list_release_issues.status":                    apicontract.IssueListStatuses(),
		"api_list_release_issues.category":                  apicontract.IssueListCategories(),
		"api_review_issue.action":                           apicontract.IssueReviewActions(),
		"api_change_group.action":                           apicontract.ReleaseGroupActions(),
		"api_list_operations.source":                        {apicontract.OperationSourceCuration, ""},
		"api_disable_library_root.status":                   {apicontract.LibraryRootDisabled},
		"api_start_scan.mode":                               apicontract.ScanModes(),
		"api_similar_tracks.type":                           {"track", "album", "artist"},
		"api_set_network_proxy.scheme":                      apicontract.ProxySchemes(),
		"api_test_network_proxy.scheme":                     apicontract.ProxySchemes(),
		"api_add_lan_device.kind":                           append(apicontract.ManualLANDeviceKinds(), ""),
		"api_set_lan_format.codec":                          apicontract.LANDeviceCodecs(),
		"api_set_lan_format.volume":                         apicontract.SlimProtoVolumeModes(),
		"api_update_model_settings.reasoning_effort":        apicontract.ReasoningEfforts(),
		"api_update_model_settings.search_source":           apicontract.SearchSources(),
		"api_update_model_settings.protocol":                append(apicontract.ModelProtocols(), ""),
		"api_update_model_settings.default_mode":            apicontract.ConversationModes(),
		"api_update_model_settings.overrides.native_search": apicontract.NativeSearchOverrides(),
		"api_update_model_settings.overrides.protocol":      apicontract.ModelProtocols(),
		"api_update_model_settings.overrides.tool_support":  apicontract.ToolSupportOverrides(),
	}

	// 治理层允许可留空字段使用 null 模式，必填字段只接受 set 和 clear。
	for tool, editable := range map[string][]catalog.CorrectableField{
		"api_correct_release": catalog.EditableReleaseFields,
		"api_correct_track":   catalog.EditableTrackFields,
	} {
		for _, field := range editable {
			modes := []string{catalog.CorrectionSet, catalog.CorrectionClear}
			if !field.Required {
				modes = append(modes, catalog.CorrectionNull)
			}
			want[tool+".changes."+field.Name+".mode"] = modes
		}
	}

	for _, path := range slices.Sorted(maps.Keys(want)) {
		t.Run(path, func(t *testing.T) {
			got := fields[path].Enum
			assertEndpointEnum(t, got, want[path])
			switch path {
			case conflictCategory:
				assertEndpointEnum(t, got, []string{"structure", "duration", "text", "identifier", "grouping", "other"})
			case conflictState:
				assertEndpointEnum(t, got, []string{"open", "dismissed"})
			}
		})
	}

	for path, field := range fields {
		if _, ok := want[path]; field.Enum != nil && !ok {
			t.Errorf("%s 的 enum 缺少合同用例", path)
		}
	}
}

func TestEndpointEnumRequiredForNamedStringFields(t *testing.T) {
	exceptions := map[string]struct{}{
		"api_plugin_candidates.source":     {}, // 可选来源由管理员安装的插件决定。
		"api_preview_claim.source":         {}, // 待认领的旧发行版本 UUID。
		"api_preview_release_merge.source": {}, // 要并入目标的发行版本 UUID。
	}
	for path, field := range endpointInputFields(t) {
		if field.Type != "string" || len(field.Enum) > 0 {
			continue
		}
		switch path[strings.LastIndexByte(path, '.')+1:] {
		case "category", "scope", "state", "status", "mode", "kind", "action", "source":
			if _, ok := exceptions[path]; !ok {
				t.Errorf("%s 是缺少 enum 的字符串参数", path)
			}
		}
	}
}

type endpointInputField struct {
	Type       string                        `json:"type"`
	Enum       []any                         `json:"enum"`
	Properties map[string]endpointInputField `json:"properties"`
	Items      *endpointInputField           `json:"items"`
}

func endpointInputFields(t *testing.T) map[string]endpointInputField {
	t.Helper()
	fields := make(map[string]endpointInputField)
	for _, endpoint := range Endpoints {
		var schema endpointInputField
		if err := json.Unmarshal(endpoint.Input, &schema); err != nil {
			t.Fatalf("%s 的 input_schema 无法解析：%v", endpoint.Tool, err)
		}
		collectEndpointInputFields(fields, endpoint.Tool, schema)
	}
	return fields
}

func collectEndpointInputFields(fields map[string]endpointInputField, path string, field endpointInputField) {
	fields[path] = field
	for name, property := range field.Properties {
		collectEndpointInputFields(fields, path+"."+name, property)
	}
	if field.Items != nil {
		collectEndpointInputFields(fields, path+"[]", *field.Items)
	}
}

func assertEndpointEnum(t *testing.T, enum []any, want []string) {
	t.Helper()
	got := make([]string, 0, len(enum))
	for _, value := range enum {
		text, ok := value.(string)
		if !ok {
			t.Fatalf("enum 包含非字符串取值 %#v", value)
		}
		got = append(got, text)
	}
	slices.Sort(got)
	if !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		t.Errorf("enum = %q，期望 %q", got, want)
	}
}
