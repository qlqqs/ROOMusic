package app

import (
	"net/http"
	"reflect"
	"testing"
	"time"
)

func (f *stewardAPIFixture) runWrite(t *testing.T, conversation, name string, input map[string]any) map[string]any {
	t.Helper()
	plan := f.plan(t, f.ask(t, conversation, name, input), name)
	response := f.confirm(t, conversation, plan, nil, nil)
	requireStewardAPIStatus(t, response, http.StatusOK)
	return stewardAPICallOutput(t, f.call(t, conversation, name))
}

func TestPostgreSQLStewardAPIWorkflows(t *testing.T) {
	t.Run("发行合并", func(t *testing.T) {
		env := newGroupEnvironment(t)
		f := newStewardAPIFixture(t, env.application, env.admin)
		conversation := f.conversation(t, "assistant")
		const previewTool = "api_preview_release_merge"
		f.ask(t, conversation, previewTool, map[string]any{"id": env.a, "source": env.b})
		preview := stewardAPICallOutput(t, f.call(t, conversation, previewTool))
		token, ok := preview["token"].(string)
		if !ok || token == "" || token == "[redacted]" {
			t.Fatalf("合并预览缺少流程令牌 %v", preview)
		}
		f.runWrite(t, conversation, "api_merge_releases", map[string]any{"id": env.a, "source_release_id": env.b, "token": token})
		source := "/api/v1/releases/" + env.b
		requireAPIError(t, env.application.request(t, http.MethodGet, source, nil, &env.admin, nil), http.StatusNotFound, "not_found")
		b3RequireCount(t, env.application, 1, `SELECT count(*) FROM operations WHERE operation_type='release_merge' AND actor_id=$1 AND target_id=$2`, env.admin.id, env.a)
	})

	t.Run("待认领", func(t *testing.T) {
		env := newClaimEnvironment(t)
		f := newStewardAPIFixture(t, env.application, env.admin)
		conversation := f.conversation(t, "assistant")
		const previewTool = "api_preview_claim"
		f.ask(t, conversation, previewTool, map[string]any{"id": env.b, "source": env.a})
		preview := stewardAPICallOutput(t, f.call(t, conversation, previewTool))
		token, ok := preview["token"].(string)
		if !ok || token == "" || token == "[redacted]" || preview["revision"] == nil || preview["source_revision"] == nil {
			t.Fatalf("认领预览缺少流程参数 %v", preview)
		}
		f.runWrite(t, conversation, "api_claim_release", map[string]any{
			"id": env.b, "source_release_id": env.a, "preview": token,
			"expected_revision": preview["revision"], "source_revision": preview["source_revision"],
		})
		page := env.application.request(t, http.MethodGet, "/api/v1/releases/"+env.b, nil, &env.admin, nil)
		requireStewardAPIStatus(t, page, http.StatusOK)
		if got := decodeJSONMap(t, page)["title"]; got != "我改过的 A" {
			t.Errorf("认领后的生效标题 %v", got)
		}
		b3RequireCount(t, env.application, 1, `SELECT count(*) FROM operations WHERE operation_type='release_claim' AND actor_id=$1 AND target_id=$2`, env.admin.id, env.b)
	})

	t.Run("重复艺人", func(t *testing.T) {
		env := newGroupEnvironment(t)
		app := env.application
		seed := artistSamples{t: t, app: app}
		for i, name := range []string{"Alpha Example (Beta Example)", "Beta Example"} {
			seed.identity(20+i, name)
			release, _ := insertGroupedRelease(t, app, env.rootID, groupedRelease{title: "合成专辑 " + name, artist: name, tracks: []string{"present"}})
			mustExec(t, app, `UPDATE releases SET album_artist=artist WHERE id=$1`, release)
		}
		a, _, _ := seedCandidateArtist(t, env, 22, "潮岸合奏", "present")
		b, _, _ := seedCandidateArtist(t, env, 23, "山径独奏", "present")
		identity, _, _ := seedCandidateArtist(t, env, 24, "港湾三重奏", "present")
		publishSearch(t, app)
		linkArtistMedia(t, app, a, artistMediaMBID)
		linkArtistMedia(t, app, b, artistMediaMBID)
		api := &artistSamples{t: t, app: app, admin: env.admin}
		seedArtistIdentityCandidate(t, api, identity, time.Now())

		f := newStewardAPIFixture(t, app, env.admin)
		conversation := f.conversation(t, "assistant")
		const listTool = "api_list_artist_candidates"
		f.askTool(t, conversation, "find_api", map[string]any{"query": listTool})
		discovered := stewardAPICallOutput(t, f.call(t, conversation, "find_api"))
		tools := artistSampleItems(t, discovered, 1)
		if tools[0].(map[string]any)["tool"] != listTool {
			t.Fatalf("管家未发现候选工具：%v", discovered)
		}
		for _, filter := range []string{"name", "same_external", "identity"} {
			f.ask(t, conversation, listTool, map[string]any{"kind": filter, "page": 1, "page_size": 1})
			output := stewardAPICallOutput(t, f.call(t, conversation, listTool))
			items := artistCandidatePage(t, output, filter, 1, 1, 1, 1, [3]int{1, 1, 1})
			httpBody := getArtistCandidatePage(api, "?kind="+filter+"&page_size=1")
			if !reflect.DeepEqual(items, httpBody["items"]) {
				t.Fatalf("管家 %s 分区与 HTTP 响应不同：%v，期望 %v", filter, items, httpBody["items"])
			}
		}
		for _, tc := range []struct {
			input map[string]any
			code  string
		}{
			{map[string]any{"kind": "unknown"}, "validation_failed"},
			{map[string]any{"kind": "identity", "ignored": true}, "invalid_filter"},
		} {
			f.ask(t, conversation, listTool, tc.input)
			call := f.call(t, conversation, listTool)
			if call.Status != "failed" || call.ErrorCode == nil || *call.ErrorCode != tc.code {
				t.Fatalf("管家筛选错误：%+v，期望 %s", call, tc.code)
			}
		}
		f.ask(t, conversation, listTool, map[string]any{"kind": "identity", "page": 2, "page_size": 1})
		outOfRange := stewardAPICallOutput(t, f.call(t, conversation, listTool))
		artistCandidatePage(t, outOfRange, "identity", 2, 1, 1, 0, [3]int{1, 1, 1})

		f.ask(t, conversation, listTool, map[string]any{})
		output := stewardAPICallOutput(t, f.call(t, conversation, listTool))
		items := artistCandidatePage(t, output, "name", 1, 50, 1, 1, [3]int{1, 1, 1})
		pair := items[0].(map[string]any)
		left, right := pair["left"].(map[string]any), pair["right"].(map[string]any)
		target, source := left["id"].(string), right["id"].(string)
		revision := func(id string) any {
			t.Helper()
			f.askTool(t, conversation, "get_artist", map[string]any{"id": id})
			artist := stewardAPICallOutput(t, f.call(t, conversation, "get_artist"))
			got, ok := artist["revision"].(float64)
			if !ok || got < 1 {
				t.Fatalf("艺人专用读取工具未返回可用的版本号 %v", artist)
			}
			return got
		}
		f.runWrite(t, conversation, "api_merge_artist", map[string]any{
			"id": target, "source_artist_id": source, "expected_revision": revision(target), "source_expected_revision": revision(source),
		})
		b3RequireCount(t, app, 1, `SELECT count(*) FROM artist_overrides a JOIN operations o ON o.id=a.redirect_operation_id
			WHERE a.artist_id=$1 AND a.redirect_artist_id=$2 AND o.operation_type='artist_merge' AND o.actor_id=$3`, source, target, env.admin.id)
		f.ask(t, conversation, listTool, map[string]any{})
		after := stewardAPICallOutput(t, f.call(t, conversation, listTool))
		artistCandidatePage(t, after, "name", 1, 50, 0, 0, [3]int{0, 1, 1})
	})

	t.Run("插件安装", func(t *testing.T) {
		app := newIntegrationTestApplication(t)
		admin := app.createUser(t, "admin")
		manifest, wasm := demoPluginFiles(t)
		_, preview := previewDemoPlugin(t, app, admin, demoPluginArchive(t, manifest, wasm))
		f := newStewardAPIFixture(t, app, admin)
		conversation := f.conversation(t, "assistant")
		installed := f.runWrite(t, conversation, "api_install_plugin", map[string]any{"preview_token": preview.Token})
		page := app.request(t, http.MethodGet, pluginAPIBase, nil, &admin, nil)
		requireStewardAPIStatus(t, page, http.StatusOK)
		items, ok := decodeJSONMap(t, page)["items"].([]any)
		if !ok || len(items) != 1 || !reflect.DeepEqual(items[0], installed) || installed["sha256"] != preview.SHA256 {
			t.Fatalf("工具安装回执与网页列表不同。安装 %v，列表 %s", installed, page.Body)
		}
	})
}
