package apitools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

type previewNameLookup func(kind, id string) (string, bool, error)

func (lookup previewNameLookup) Name(_ context.Context, kind, id string) (string, bool, error) {
	return lookup(kind, id)
}

func registeredPreviews(t *testing.T, names Names) *tool.Registry {
	t.Helper()
	registry := tool.NewRegistry()
	for _, definition := range Definitions(http.NewServeMux(), nil, nil, names) {
		if err := registry.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	return registry
}

func Test接口工具方案预览按运行语言显示标签(t *testing.T) {
	registry := registeredPreviews(t, nil)
	caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	for _, tc := range []struct {
		name           string
		locale         i18n.Locale
		action, target string
		param          tool.Param
	}{
		{"中文", i18n.ZhCN, "重查全库匹配", "自动整理设置", tool.Param{Label: "范围", Value: "全部"}},
		{"英文", i18n.En, "Recheck all library matches", "Automatic curation settings", tool.Param{Label: "Scope", Value: "All"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := i18n.WithLocale(t.Context(), tc.locale)
			preview, err := registry.PreviewCall(ctx, caller, "api_requery_all_releases", json.RawMessage(`{"scope":"all"}`))
			if err != nil {
				t.Fatal(err)
			}
			if preview.Label != tc.action || preview.Target != tc.target || !slices.Equal(preview.Params, []tool.Param{tc.param}) {
				t.Errorf("预览 = %+v，期望动作 %q、对象 %q、参数 %+v", preview, tc.action, tc.target, tc.param)
			}
		})
	}
}

func TestDescriptionSettingsPreview(t *testing.T) {
	registry := registeredPreviews(t, nil)
	caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	ctx := i18n.WithLocale(t.Context(), i18n.ZhCN)
	preview, err := registry.PreviewCall(ctx, caller, "api_update_curation_settings", json.RawMessage(`{"description_enabled":true,"description_paused":false}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []tool.Param{{Label: "模型补全开关", Value: "开"}, {Label: "暂停模型补全", Value: "关"}}
	if !slices.Equal(preview.Params, want) {
		t.Errorf("预览参数 %+v，期望 %+v", preview.Params, want)
	}
}

func TestCurationReplyLimitPreview(t *testing.T) {
	registry := registeredPreviews(t, nil)
	caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	ctx := i18n.WithLocale(t.Context(), i18n.ZhCN)
	preview, err := registry.PreviewCall(ctx, caller, "api_update_curation_settings", json.RawMessage(`{"max_output_tokens":null}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []tool.Param{{Label: "单次最多回复", Value: "不限"}}
	if !slices.Equal(preview.Params, want) {
		t.Errorf("预览参数 %+v，期望 %+v", preview.Params, want)
	}
}

func TestWriteEndpointActions(t *testing.T) {
	// 图标键来自任务设计的前端映射表。
	icons := strings.Fields(`
		dismiss select revert retry requery adopt toggle key key_clear start stop edit link
		reject accept merge split add remove delete rename ignore claim review group default
		folder move schedule scan cancel user password logout backup network test device pair
		plugin settings
	`)
	for _, endpoint := range Endpoints {
		if !endpoint.Write {
			continue
		}
		t.Run(endpoint.Tool, func(t *testing.T) {
			if strings.TrimSpace(endpoint.Action) == "" {
				t.Error("写入接口缺少动作")
			}
			if !slices.Contains(icons, endpoint.Icon) {
				t.Errorf("图标 %q 未列入设计表", endpoint.Icon)
			}
			if endpoint.Tool == "api_dismiss_match_conflict" && endpoint.Action != "不匹配外部源" {
				t.Errorf("动作 = %q，期望「不匹配外部源」", endpoint.Action)
			}
		})
	}
}

func TestWriteEndpointPreviews(t *testing.T) {
	names := map[string]map[string]string{
		"release": {"release-internal": "潮线以北"},
		"artist":  {"artist-internal": "纸屿", "source-artist-internal": "盐风小组"},
		"source":  {"musicbrainz": "MusicBrainz", "acoustid": "AcoustID", "lrclib": "LRCLIB", "plugin:lyrics-demo": "示例歌词源"},
	}
	registry := registeredPreviews(t, previewNameLookup(func(kind, id string) (string, bool, error) {
		name, found := names[kind][id]
		return name, found, nil
	}))
	for _, tc := range []struct {
		name, endpoint, input string
		label, icon, target   string
		statement             string
		params                []tool.Param
		userValues            map[string]string
		userFields            []tool.UserField
		forbidden             []string
	}{
		{
			name: "拒绝候选", endpoint: "api_dismiss_match_conflict",
			input: `{"id":"release-internal","snapshot_id":"snapshot-internal","source":"musicbrainz","reason":"曲目顺序与本地版本不同"}`,
			label: "不匹配外部源", icon: "dismiss", target: "潮线以北",
			statement: "曲目顺序与本地版本不同",
			params:    []tool.Param{{Label: "来源", Value: "MusicBrainz"}},
			forbidden: []string{"release-internal", "snapshot-internal"},
		},
		{
			name: "合并艺人", endpoint: "api_merge_artist",
			input: `{"id":"artist-internal","source_artist_id":"source-artist-internal","expected_revision":847296,"source_expected_revision":847297}`,
			label: "合并艺人", icon: "merge", target: "纸屿",
			params:    []tool.Param{{Label: "并入", Value: "盐风小组"}},
			forbidden: []string{"artist-internal", "source-artist-internal", "847296", "847297"},
		},
		{
			name: "开启来源", endpoint: "api_set_source_enabled",
			input: `{"id":"musicbrainz","enabled":true}`,
			label: "开启外部来源", icon: "toggle", target: "MusicBrainz",
		},
		{
			name: "关闭来源", endpoint: "api_set_source_enabled",
			input: `{"id":"musicbrainz","enabled":false}`,
			label: "关闭外部来源", icon: "toggle", target: "MusicBrainz",
		},
		{
			name: "调整来源先后", endpoint: "api_set_source_order",
			input: `{"capability":"lyrics","version":847296,"sources":["plugin:lyrics-demo","lrclib"]}`,
			label: "调整来源先后", icon: "settings", target: "自动整理设置",
			params: []tool.Param{
				{Label: "能力", Value: "歌词"},
				{Label: "来源先后", Value: "示例歌词源、LRCLIB"},
			},
			forbidden: []string{"plugin:lyrics-demo", "847296"},
		},
		{
			name: "设置来源密钥", endpoint: "api_set_source_key",
			input: `{"id":"acoustid","name":"application"}`,
			label: "设置来源密钥", icon: "key", target: "AcoustID",
			params:     []tool.Param{{Label: "密钥类型", Value: "应用密钥"}},
			userValues: map[string]string{"key": "synthetic-user-key"},
			userFields: []tool.UserField{{Name: "key", Label: "数据源密钥", Secret: true}},
			forbidden:  []string{"synthetic-user-key"},
		},
		{
			name: "设置 Last.fm 应用密钥", endpoint: "api_set_lastfm_key", input: `{}`,
			label: "设置 Last.fm 应用密钥", icon: "key", target: "听歌同步",
			userValues: map[string]string{"api_key": "synthetic-lastfm-api-key", "shared_secret": "synthetic-lastfm-shared-secret"},
			userFields: []tool.UserField{
				{Name: "api_key", Label: "Last.fm API Key", Secret: true},
				{Name: "shared_secret", Label: "Last.fm 共享密钥", Secret: true},
			},
			forbidden: []string{"synthetic-lastfm-api-key", "synthetic-lastfm-shared-secret"},
		},
		{
			name: "清除 Last.fm 应用密钥", endpoint: "api_clear_lastfm_key", input: `{}`,
			label: "清除 Last.fm 应用密钥", icon: "key_clear", target: "听歌同步",
		},
		{
			name: "全库重查", endpoint: "api_requery_all_releases",
			input: `{"scope":"all"}`,
			label: "重查全库匹配", icon: "requery", target: "自动整理设置",
			params: []tool.Param{{Label: "范围", Value: "全部"}},
		},
		{
			name: "批量删除备份", endpoint: "api_delete_backups",
			input: `{"names":["roomusic-2026-11-28.dump","roomusic-2026-11-29.dump"]}`,
			label: "批量删除备份", icon: "delete", target: "备份",
			params: []tool.Param{{Label: "备份", Value: "roomusic-2026-11-28.dump、roomusic-2026-11-29.dump"}},
		},
		{
			name: "修正专辑", endpoint: "api_correct_release",
			input: `{"id":"release-internal","expected_revision":847296,"changes":{
				"genre":{"mode":"set","value":["民谣","氛围"]},
				"label":{"mode":"clear"},
				"title":{"mode":"set","value":"潮线以南"},
				"year":{"mode":"null"}
			}}`,
			label: "修正专辑资料", icon: "edit", target: "潮线以北",
			params: []tool.Param{
				{Label: "流派", Value: "民谣、氛围"},
				{Label: "厂牌", Value: "移除人工修正"},
				{Label: "标题", Value: "潮线以南"},
				{Label: "年份", Value: "设为空"},
			},
			forbidden: []string{"release-internal", "847296"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat, UserValues: tc.userValues}
			preview, err := registry.PreviewCall(t.Context(), caller, tc.endpoint, json.RawMessage(tc.input))
			if err != nil {
				t.Fatal(err)
			}
			if preview.Label != tc.label || preview.Icon != tc.icon || preview.Target != tc.target {
				t.Errorf("动作、图标、对象 = (%q, %q, %q)，期望 (%q, %q, %q)",
					preview.Label, preview.Icon, preview.Target, tc.label, tc.icon, tc.target)
			}
			if !slices.Equal(preview.Params, tc.params) || len(preview.Changes) != 0 {
				t.Errorf("参数 = %+v，期望 %+v，字段改动应为空，实际 %+v", preview.Params, tc.params, preview.Changes)
			}
			if preview.Statement != tc.statement || !slices.Equal(preview.UserFields, tc.userFields) {
				t.Errorf("正文、填写项 = (%q, %+v)，期望 (%q, %+v)", preview.Statement, preview.UserFields, tc.statement, tc.userFields)
			}
			if len(tc.forbidden) == 0 {
				return
			}
			raw, err := json.Marshal(preview)
			if err != nil {
				t.Fatal(err)
			}
			for _, value := range tc.forbidden {
				if strings.Contains(string(raw), value) {
					t.Errorf("预览包含内部值 %q：%s", value, raw)
				}
			}
		})
	}
}

func TestWriteEndpointPreviewHidesInternalParams(t *testing.T) {
	internal := map[string]any{
		"id": "private-path-id", "snapshot_id": "private-snapshot-id", "target_id": "private-target-id",
		"source_artist_id": "private-source-artist-id", "other_artist_id": "private-other-artist-id",
		"source_release_id": "private-source-release-id", "release_id": "private-release-id",
		"group_id": "private-group-id", "alias_id": "private-alias-id",
		"basis_operation_id": "private-basis-operation-id", "external_id": "private-external-id",
		"expected_revision": 847296, "source_expected_revision": 847297, "other_expected_revision": 847298,
		"source_revision": 847299, "token": "private-token", "preview_token": "private-preview-token",
		"cursor": "private-cursor", "preview": "private-preview",
	}
	input := map[string]any{
		"source": "musicbrainz",
		"scope":  map[string]string{"kind": "batch", "id": "private-batch-id", "release_id": "private-scope-release-id"},
		"target": map[string]string{"kind": "restore", "artist_id": "private-restore-artist-id"},
		"changes": map[string]any{
			"title": map[string]string{"mode": "set", "value": "合成标题"},
		},
		"overrides":    map[string]string{"model": "合成模型"},
		"group_ids":    []string{"private-list-group-id"},
		"name_key_ids": []string{"private-list-name-key-id"},
		"user_ids":     []string{"private-list-user-id"},
	}
	hiddenValues := []string{
		"private-batch-id", "private-scope-release-id", "private-restore-artist-id",
		"private-list-group-id", "private-list-name-key-id", "private-list-user-id",
	}
	for name, value := range internal {
		input[name] = value
		hiddenValues = append(hiddenValues, fmt.Sprint(value))
	}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	names := previewNameLookup(func(kind, _ string) (string, bool, error) {
		return "合成名称 " + kind, true, nil
	})
	nameAdoption := func(context.Context, tool.Caller, json.RawMessage) (tool.Preview, error) {
		return tool.Preview{Target: "合成专辑"}, nil
	}
	jsonObject := regexp.MustCompile(`\{\s*(?:"|\})`)
	for _, endpoint := range Endpoints {
		if !endpoint.Write {
			continue
		}
		t.Run(endpoint.Tool, func(t *testing.T) {
			// 清单中的接口各有输入 schema。共用样本直接测试预览器的展示过滤。
			previewer := endpoint.previewer(names, nameAdoption)
			if previewer == nil {
				t.Fatal("写入接口缺少预览器")
			}
			preview, err := previewer(t.Context(), tool.Caller{}, raw)
			if err != nil {
				t.Fatal(err)
			}
			for _, param := range preview.Params {
				for _, value := range hiddenValues {
					if strings.Contains(param.Value, value) {
						t.Errorf("参数 %q 显示了内部值 %q：%q", param.Label, value, param.Value)
					}
				}
				if jsonObject.MatchString(param.Value) {
					t.Errorf("参数 %q 显示了 JSON 对象文本：%q", param.Label, param.Value)
				}
			}
		})
	}
}

func TestWriteEndpointPreviewFallsBackOnNameLookupFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "未找到"},
		{name: "查名报错", err: errors.New("合成查询错误")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lookups []string
			registry := registeredPreviews(t, previewNameLookup(func(kind, id string) (string, bool, error) {
				lookups = append(lookups, kind+"/"+id)
				return "", false, tc.err
			}))
			caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
			input := json.RawMessage(`{"id":"target-artist","expected_revision":1,"source_artist_id":"source-artist","source_expected_revision":2}`)
			preview, err := registry.PreviewCall(t.Context(), caller, "api_merge_artist", input)
			if err != nil {
				t.Fatal(err)
			}
			if preview.Target != "待处理" || len(preview.Params) != 0 {
				t.Errorf("查名失败后的对象 = %q，期望「待处理」，参数应为空，实际 %+v", preview.Target, preview.Params)
			}
			wantLookups := []string{"artist/source-artist", "artist/target-artist"}
			slices.Sort(lookups)
			if !slices.Equal(lookups, wantLookups) {
				t.Errorf("查名记录 = %v，期望 %v", lookups, wantLookups)
			}
		})
	}
}
