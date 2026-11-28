package app

import (
	"net/http"
	"reflect"
	"testing"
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
		publishSearch(t, app)
		f := newStewardAPIFixture(t, app, env.admin)
		conversation := f.conversation(t, "assistant")
		const listTool = "api_list_artist_candidates"
		f.ask(t, conversation, listTool, map[string]any{})
		output := stewardAPICallOutput(t, f.call(t, conversation, listTool))
		items, ok := output["items"].([]any)
		if !ok || len(items) != 1 {
			t.Fatalf("预期一对合成重复艺人，列表 %v", output)
		}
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
		if got := stewardAPICallOutput(t, f.call(t, conversation, listTool))["items"]; !reflect.DeepEqual(got, []any{}) {
			t.Errorf("合并后仍列出候选 %v", got)
		}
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
