package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

func manualArtistNames(f *artistSamples, id string) map[string]catalog.ArtistName {
	f.t.Helper()
	response := f.call(http.MethodGet, "/api/v1/artists/"+id+"/names", nil, &f.admin)
	if response.Code != http.StatusOK {
		f.t.Fatalf("读取名字列表：HTTP %d，%s", response.Code, response.Body)
	}
	rows := systemDecode[struct {
		Items []catalog.ArtistName `json:"items"`
	}](f.t, response)
	result := make(map[string]catalog.ArtistName)
	for _, row := range rows.Items {
		if row.Origin == "manual" {
			if row.KeyID != nil || result[row.Name].ID != "" {
				f.t.Fatalf("手动别名应有唯一的列表项与空名字键：%+v", rows.Items)
			}
			result[row.Name] = row
		}
	}
	return result
}

func aliasCommand(f *artistSamples, method, path string, body any, key string) map[string]any {
	f.t.Helper()
	response := f.call(method, path, body, &f.admin, map[string]string{"Idempotency-Key": key})
	if response.Code != http.StatusOK {
		f.t.Fatalf("%s %s，输入 %v：HTTP %d，%s", method, path, body, response.Code, response.Body)
	}
	return decodeJSONMap(f.t, response)
}

func revertAliasTestOperation(f *artistSamples, receipt map[string]any) {
	f.t.Helper()
	aliasCommand(f, http.MethodPost, "/api/v1/operations/"+receipt["operation_id"].(string)+"/revert", nil, uuid.New())
}

func TestPostgreSQLArtistManualAliasLifecycle(t *testing.T) {
	t.Run("add_delete_replay_and_revert", func(t *testing.T) {
		f := newArtistSamples(t)
		f.publish()
		base := "/api/v1/artists/" + f.primary
		add := func(name string) map[string]any {
			t.Helper()
			return aliasCommand(f, http.MethodPost, base+"/aliases", map[string]any{"expected_revision": f.revision(f.primary), "name": name}, uuid.New())
		}
		const name = "Synthetic Stage Name"
		checkOperation := func(receipt map[string]any, kind string) {
			t.Helper()
			path := "/api/v1/operations?artist_id=" + f.primary
			page := systemDecode[struct {
				Items []struct {
					ID, Type   string
					Revertible bool
					Changes    map[string]any
				}
			}](t, f.call(http.MethodGet, path, nil, &f.admin))
			for _, item := range page.Items {
				if item.ID != receipt["operation_id"] {
					continue
				}
				if item.Type != kind || !item.Revertible || item.Changes["kind"] != kind || item.Changes["name"] != name {
					t.Fatalf("别名操作记录错误：%+v", item)
				}
				return
			}
			t.Fatalf("艺人操作列表缺少 %s 收据 %v", kind, receipt)
		}
		addBody := map[string]any{"expected_revision": f.revision(f.primary), "name": "  " + name + "  "}
		addKey := uuid.New()
		addReceipt := aliasCommand(f, http.MethodPost, base+"/aliases", addBody, addKey)
		if replay := aliasCommand(f, http.MethodPost, base+"/aliases", addBody, addKey); !reflect.DeepEqual(replay, addReceipt) {
			t.Fatalf("添加幂等回放改变收据：%v / %v", addReceipt, replay)
		}
		checkAlias := func(wantID string, display bool) {
			t.Helper()
			aliases := manualArtistNames(f, f.primary)
			want := catalog.ArtistName{ID: wantID, Name: name, Origin: "manual", IsDisplayName: display}
			if len(aliases) != 1 || aliases[name] != want {
				t.Fatalf("手动别名列表 = %+v，期望 %+v", aliases, want)
			}
		}
		checkAlias(addReceipt["alias_id"].(string), false)
		checkOperation(addReceipt, "artist_alias_add")
		for _, duplicate := range []string{"邓丽君", name} {
			requireAPIError(t, f.call(http.MethodPost, base+"/aliases", map[string]any{"expected_revision": f.revision(f.primary), "name": duplicate}, &f.admin), http.StatusConflict, "alias_exists")
		}
		revertAliasTestOperation(f, addReceipt)
		if got := manualArtistNames(f, f.primary); len(got) != 0 {
			t.Fatalf("撤销添加后仍有手动别名：%+v", got)
		}

		addReceipt = add(name)
		id := addReceipt["alias_id"].(string)
		deletePath := base + "/aliases/" + id
		rename := aliasCommand(f, http.MethodPatch, base+"/name", map[string]any{"expected_revision": f.revision(f.primary), "mode": "set", "name": name}, uuid.New())
		checkAlias(id, true)
		requireAPIError(t, f.call(http.MethodDelete, deletePath, map[string]any{"expected_revision": f.revision(f.primary)}, &f.admin), http.StatusConflict, "alias_in_use")
		revertAliasTestOperation(f, rename)
		checkAlias(id, false)

		deleteBody := map[string]any{"expected_revision": f.revision(f.primary)}
		deleteKey := uuid.New()
		deleted := aliasCommand(f, http.MethodDelete, deletePath, deleteBody, deleteKey)
		checkOperation(deleted, "artist_alias_remove")
		if replay := aliasCommand(f, http.MethodDelete, deletePath, deleteBody, deleteKey); !reflect.DeepEqual(replay, deleted) {
			t.Fatalf("删除幂等回放改变收据：%v / %v", deleted, replay)
		}
		if got := manualArtistNames(f, f.primary); len(got) != 0 {
			t.Fatalf("删除后仍有手动别名：%+v", got)
		}
		requireAPIError(t, f.call(http.MethodDelete, deletePath, map[string]any{"expected_revision": f.revision(f.primary)}, &f.admin), http.StatusNotFound, "alias_not_found")
		revertAliasTestOperation(f, deleted)
		checkAlias(id, false)
	})
	t.Run("rename_adds_only_new_spelling_and_reverts_it", func(t *testing.T) {
		f := newArtistSamples(t)
		f.publish()
		base := "/api/v1/artists/" + f.primary
		rename := func(name string) map[string]any {
			t.Helper()
			return aliasCommand(f, http.MethodPatch, base+"/name", map[string]any{"expected_revision": f.revision(f.primary), "mode": "set", "name": name}, uuid.New())
		}
		const name = "Fresh Display Name"
		operation := rename(name)
		if aliases := manualArtistNames(f, f.primary); len(aliases) != 1 || !aliases[name].IsDisplayName {
			t.Fatalf("新写法应成为当前默认的手动别名：%+v", aliases)
		}
		revertAliasTestOperation(f, operation)
		if aliases := manualArtistNames(f, f.primary); len(aliases) != 0 {
			t.Fatalf("撤销改名应移除一并创建的别名：%+v", aliases)
		}
		if got := decodeJSONMap(t, f.call(http.MethodGet, base, nil, &f.admin))["artist"].(map[string]any)["name"]; got != "邓丽君" {
			t.Fatalf("撤销改名后的默认名称 = %v，预期邓丽君", got)
		}

		rename("邓丽君")
		if aliases := manualArtistNames(f, f.primary); len(aliases) != 0 {
			t.Fatalf("设置已有扫描写法不应补手动别名：%+v", aliases)
		}
	})
}

func TestPostgreSQLArtistManualAliasMergeRevertAndSplit(t *testing.T) {
	f := newArtistSamples(t)
	f.publish()
	primaryPath := "/api/v1/artists/" + f.primary
	sourcePath := "/api/v1/artists/" + f.alias
	add := func(id, path, name string) string {
		t.Helper()
		receipt := aliasCommand(f, http.MethodPost, path+"/aliases", map[string]any{"expected_revision": f.revision(id), "name": name}, uuid.New())
		return receipt["alias_id"].(string)
	}
	const primaryName, sourceName = "Primary Artist Alias", "Source Artist Alias"
	primaryAliasID := add(f.primary, primaryPath, primaryName)
	sourceAliasID := add(f.alias, sourcePath, sourceName)
	merge := func() map[string]any {
		t.Helper()
		return aliasCommand(f, http.MethodPost, primaryPath+"/merge", map[string]any{
			"expected_revision": f.revision(f.primary), "source_artist_id": f.alias, "source_expected_revision": f.revision(f.alias),
		}, uuid.New())
	}
	merged := merge()
	if names := manualArtistNames(f, f.primary); len(names) != 2 || names[primaryName].ID != primaryAliasID || names[sourceName].ID != sourceAliasID {
		t.Fatalf("合并后保留方应列出两条手动别名：%+v", names)
	}
	revertAliasTestOperation(f, merged)
	if names := manualArtistNames(f, f.primary); len(names) != 1 || names[primaryName].ID != primaryAliasID {
		t.Errorf("撤销合并后保留方应仅有自己的别名：%+v", names)
	}
	if names := manualArtistNames(f, f.alias); len(names) != 1 || names[sourceName].ID != sourceAliasID {
		t.Errorf("撤销合并后来源方应重新列出原别名：%+v", names)
	}

	merge()
	scope := map[string]any{"mode": "aliases", "name_key_ids": []string{f.key(f.alias)}}
	preview := aliasCommand(f, http.MethodPost, primaryPath+"/split-preview", scope, uuid.New())
	scope["basis"] = preview["basis"]
	scope["expected_revision"] = f.revision(f.primary)
	scope["target"] = map[string]any{"kind": "new", "display_name": "Split Artist"}
	split := aliasCommand(f, http.MethodPost, primaryPath+"/split", scope, uuid.New())
	target := split["target"].(map[string]any)["id"].(string)
	if names := manualArtistNames(f, target); len(names) != 0 {
		t.Errorf("从合并家族拆分署名到新身份时，别名应留在原身份：%+v", names)
	}
	if names := manualArtistNames(f, f.primary); len(names) != 2 || names[primaryName].ID != primaryAliasID || names[sourceName].ID != sourceAliasID {
		t.Errorf("拆分后保留方应仍可读取两条手动别名：%+v", names)
	}
}

func TestPostgreSQLArtistManualAliasSearchRescanAndDisplay(t *testing.T) {
	app := newSubsonicTestApplication(t)
	admin := setupSubsonicAdmin(t, app)
	setSubsonicEnabled(t, app, &admin, true)
	f := &artistSamples{t: t, app: app, admin: admin}
	subsonic := &subsonicBrowseFixture{app: app, admin: admin}
	root := filepath.Join(app.allowedRoot, "alias-scan")
	const mainName, guestName, otherName = "Harbor Lead", "Glass Trails", "Echo Pilot"
	const mainDefault, guestDefault = "Drift Marker", "Saffron Echo"
	const duet = mainName + " feat. " + guestName
	const duetDisplay = mainDefault + " feat. " + guestDefault
	writeSyntheticTrack(t, filepath.Join(root, "duet", "01.flac"), 1, "TITLE=Harbor Duet", "ALBUM=Paper Horizon", "ARTIST="+duet, "ALBUMARTIST="+mainName, "COMPOSER="+mainName)
	writeSyntheticTrack(t, filepath.Join(root, "other", "01.flac"), 2, "TITLE=Other Single", "ALBUM=Pilot Record", "ARTIST="+otherName, "ALBUMARTIST="+otherName)
	createRoot(t, app, admin, root, uuid.New())
	runScan(t, app, &admin)
	publishSearch(t, app)
	artistID := func(name string) string {
		t.Helper()
		return programString(t, app, `SELECT artist_id::text FROM artist_profiles WHERE effective_display_name=$1`, name)
	}
	main, guest, other := artistID(mainName), artistID(guestName), artistID(otherName)
	trackID := func(title string) string {
		t.Helper()
		return programString(t, app, `SELECT id::text FROM tracks WHERE title=$1 AND source_status='present'`, title)
	}
	track, otherTrack := trackID("Harbor Duet"), trackID("Other Single")
	release := programString(t, app, `SELECT id::text FROM releases WHERE title='Paper Horizon'`)
	group := programString(t, app, `SELECT group_id::text FROM releases WHERE id=$1`, release)
	keys := func() string {
		t.Helper()
		return programString(t, app, `SELECT jsonb_agg(to_jsonb(k) ORDER BY k.id)::text FROM artist_name_keys k`)
	}
	beforeKeys := keys()
	add := func(id, name string) {
		t.Helper()
		aliasCommand(f, http.MethodPost, "/api/v1/artists/"+id+"/aliases", map[string]any{"expected_revision": f.revision(id), "name": name}, uuid.New())
	}
	add(main, mainDefault)
	add(main, otherName)
	add(guest, guestDefault)
	checkSearch := func() {
		t.Helper()
		for _, tc := range []struct {
			kind, want, idKey string
		}{{"artists", main, "artist"}, {"albums", release, "matched_release_id"}, {"tracks", track, "track_id"}} {
			items := artistSampleItems(t, decodeJSONMap(t, searchResponse(t, app, &admin, searchURL(tc.kind, mainDefault))), 1)
			hit := items[0].(map[string]any)
			id := hit[tc.idKey]
			if tc.kind == "artists" {
				id = id.(map[string]any)["id"]
			}
			if id != tc.want || hit["match"].(map[string]any)["field"] != "artist_alias" {
				t.Errorf("按 %q 搜索 %s 应经别名命中 %s，实际 %v", mainDefault, tc.kind, tc.want, hit)
			}
		}
	}
	checkSearch()
	// 通过真实扫描处理新增的同名署名，再对比已有关联与名字键。
	writeSyntheticTrack(t, filepath.Join(root, "other", "02.flac"), 3, "TITLE=Second Single", "ALBUM=Pilot Record", "ARTIST="+otherName, "ALBUMARTIST="+otherName, "TRACKNUMBER=2")
	runScan(t, app, &admin)
	if got := keys(); got != beforeKeys {
		t.Errorf("增加手动别名和重扫改变了名字键：%s / %s", beforeKeys, got)
	}
	if got := programString(t, app, `SELECT count(*)::text FROM artist_name_bindings`); got != "0" {
		t.Errorf("手动别名不应建立名字键绑定，实际 %s 条", got)
	}
	checkSearch()
	collision := artistSampleItems(t, decodeJSONMap(t, searchResponse(t, app, &admin, searchURL("artists", otherName))), 2)
	var collisionIDs []string
	for _, item := range collision {
		collisionIDs = append(collisionIDs, item.(map[string]any)["artist"].(map[string]any)["id"].(string))
	}
	if !slices.Contains(collisionIDs, main) || !slices.Contains(collisionIDs, other) {
		t.Errorf("同名搜索应仍命中两位艺人，实际 %v", collisionIDs)
	}
	refs := func(id string) []catalog.ArtistRef {
		t.Helper()
		summaries, err := catalog.NewStore(app.database).LoadTrackSummaries(t.Context(), []string{id})
		if err != nil {
			t.Fatal(err)
		}
		return summaries[id].ArtistRefs
	}
	for _, tc := range []struct {
		id   string
		want []catalog.ArtistRef
	}{
		{track, []catalog.ArtistRef{{ArtistID: guest, Name: guestName, DisplayName: guestName}, {ArtistID: main, Name: mainName, DisplayName: mainName}}},
		{otherTrack, []catalog.ArtistRef{{ArtistID: other, Name: otherName, DisplayName: otherName}}},
		{trackID("Second Single"), []catalog.ArtistRef{{ArtistID: other, Name: otherName, DisplayName: otherName}}},
	} {
		if got := refs(tc.id); !slices.Equal(got, tc.want) {
			t.Errorf("重扫后曲目 %s 的署名归属 = %+v，预期 %+v", tc.id, got, tc.want)
		}
	}

	setDefault := func(id, mode, name string) {
		t.Helper()
		body := map[string]any{"expected_revision": f.revision(id), "mode": mode}
		if mode == "set" {
			body["name"] = name
		}
		aliasCommand(f, http.MethodPatch, "/api/v1/artists/"+id+"/name", body, uuid.New())
	}
	setDefault(main, "set", mainDefault)
	setDefault(guest, "set", guestDefault)
	t.Run("public_display", func(t *testing.T) {
		media, err := catalog.NewStore(app.database).LoadReleaseMedia(t.Context(), release)
		if err != nil || len(media) != 1 || len(media[0].Tracks) != 1 {
			t.Fatalf("发行曲目读取失败：%+v，%v", media, err)
		}
		entry := media[0].Tracks[0]
		if entry.Artist != duetDisplay || len(entry.Credits) != 1 || entry.Credits[0].Role != "composer" || entry.Credits[0].Name != mainDefault {
			t.Errorf("曲目应保留 feat. 且作曲署名应显示默认名称，实际艺人 %q、署名 %+v", entry.Artist, entry.Credits)
		}
		for _, format := range []string{"json", "xml"} {
			t.Run(format, func(t *testing.T) {
				checkSong := func(song protocol.Song) {
					t.Helper()
					if song.ID != track || song.Artist != duetDisplay || song.DisplayArtist != duetDisplay || song.DisplayAlbumArtist != mainDefault {
						t.Errorf("Subsonic 曲目默认名称字段：%+v", song)
					}
				}
				checkSong(subsonicBrowseResult[protocol.Song](t, subsonic, format, "getSong", "song", "id", track))
				album := subsonicBrowseResult[protocol.Album](t, subsonic, format, "getAlbum", "album", "id", group)
				if album.ID != group || album.Artist != mainDefault || album.DisplayArtist != mainDefault || len(album.Songs) != 1 {
					t.Fatalf("Subsonic 专辑默认名称字段：%+v", album)
				}
				checkSong(album.Songs[0])
			})
		}
	})
	t.Run("metadata_and_editor", func(t *testing.T) {
		get := func(path string) *httptest.ResponseRecorder {
			t.Helper()
			response := f.call(http.MethodGet, path, nil, &admin)
			if response.Code != http.StatusOK {
				t.Fatalf("GET %s：HTTP %d，%s", path, response.Code, response.Body)
			}
			return response
		}
		issues := systemDecode[governance.ReleaseIssues](t, get("/api/v1/releases/"+release+"/issues"))
		if issues.Release.Artist != mainName || issues.Release.AlbumArtist == nil || *issues.Release.AlbumArtist != mainName {
			t.Errorf("元数据问题详情应保留 %q，实际 %+v", mainName, issues.Release)
		}
		if raw := programString(t, app, `SELECT raw_value FROM artist_tag_evidence WHERE track_id=$1 AND role='track_artist'`, track); raw != duet {
			t.Errorf("文件 ARTIST 标签应保留 %q，实际 %q", duet, raw)
		}
		// 曲目编辑使用现有扫描字段的署名，扫描字段会按名字排序。
		releaseState := systemDecode[governance.CorrectionState](t, get("/api/v1/releases/"+release+"/corrections"))
		trackState := systemDecode[governance.TrackCorrectionState](t, get("/api/v1/tracks/"+track+"/corrections"))
		for _, tc := range []struct {
			field, want string
			fields      []governance.CorrectionField
		}{{"album_artist", mainName, releaseState.Fields}, {"artist", guestName + " / " + mainName, trackState.Fields}} {
			index := slices.IndexFunc(tc.fields, func(field governance.CorrectionField) bool { return field.Field == tc.field })
			if index == -1 || tc.fields[index].ScanValue != tc.want || tc.fields[index].EffectiveValue != tc.want {
				t.Errorf("编辑框预填 %s 应为原署名 %q，实际 %+v", tc.field, tc.want, tc.fields)
			}
		}
	})
	setDefault(main, "auto", "")
	setDefault(guest, "auto", "")
	song := subsonicBrowseResult[protocol.Song](t, subsonic, "json", "getSong", "song", "id", track)
	if song.DisplayArtist != duet || song.DisplayAlbumArtist != mainName {
		t.Errorf("恢复自动后应显示 %q / %q，实际 %q / %q", duet, mainName, song.DisplayArtist, song.DisplayAlbumArtist)
	}
}

func recordManualAliasSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	f := newArtistSamples(t)
	f.publish()
	samples.forbid(f.admin.token)
	samples.forbid(f.app.allowedRoot)
	f.samples = samples
	base := "/api/v1/artists/" + f.primary
	const name = "Teresa Stage Name"
	addBody := func() map[string]any {
		return map[string]any{"expected_revision": f.revision(f.primary), "name": name}
	}
	added := f.record("governance/artist-alias-add", http.MethodPost, base+"/aliases", addBody(), http.StatusOK)
	f.error("artists/errors/alias-exists", http.MethodPost, base+"/aliases", addBody(), http.StatusConflict, "alias_exists")
	aliasCommand(f, http.MethodPatch, base+"/name", map[string]any{
		"expected_revision": f.revision(f.primary), "mode": "set", "name": name,
	}, uuid.New())
	names := artistSampleItems(t, f.get("artists/names-manual", base+"/names"), 2)
	index := slices.IndexFunc(names, func(item any) bool { return item.(map[string]any)["id"] == added["alias_id"] })
	if index == -1 {
		t.Fatalf("名字列表样本缺少已添加的手动别名：%v", names)
	}
	row := names[index].(map[string]any)
	if key, exists := row["key_id"]; !exists || key != nil || row["origin"] != "manual" || row["is_display_name"] != true {
		t.Fatalf("默认手动别名的样本字段错误：%+v", row)
	}
	deletePath := base + "/aliases/" + added["alias_id"].(string)
	deleteBody := func() map[string]any {
		return map[string]any{"expected_revision": f.revision(f.primary)}
	}
	f.error("artists/errors/alias-in-use", http.MethodDelete, deletePath, deleteBody(), http.StatusConflict, "alias_in_use")
	aliasCommand(f, http.MethodPatch, base+"/name", map[string]any{"expected_revision": f.revision(f.primary), "mode": "auto"}, uuid.New())
	f.record("governance/artist-alias-remove", http.MethodDelete, deletePath, deleteBody(), http.StatusOK)
	f.error("artists/errors/alias-not-found", http.MethodDelete, deletePath, deleteBody(), http.StatusNotFound, "alias_not_found")
}

func TestPostgreSQLArtistManualAliasAndDefaultCreditSplitting(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	f := &artistSamples{t: t, app: app, admin: admin}
	root := filepath.Join(app.allowedRoot, "compact-alias-scan")
	const ownerName = "Route Keeper"
	const left, right = "Hidden North", "Hidden South"
	const alias = left + "/" + right
	writeSyntheticTrack(t, filepath.Join(root, "owner", "01.flac"), 1, "TITLE=Owner Song", "ALBUM=Owner Record", "ARTIST="+ownerName, "ALBUMARTIST="+ownerName)
	createRoot(t, app, admin, root, uuid.New())
	runScan(t, app, &admin)
	publishSearch(t, app)
	owner := programString(t, app, `SELECT artist_id::text FROM artist_profiles WHERE effective_display_name=$1`, ownerName)
	path := "/api/v1/artists/" + owner
	aliasCommand(f, http.MethodPost, path+"/aliases", map[string]any{"expected_revision": f.revision(owner), "name": alias}, uuid.New())

	writeCredit := func(file, title, number, want string, fingerprint byte) {
		t.Helper()
		writeSyntheticTrack(t, filepath.Join(root, "credits", file), fingerprint, "TITLE="+title, "ALBUM=Credit Record",
			"ARTIST=Credit Ensemble", "ALBUMARTIST=Credit Ensemble", "TRACKNUMBER="+number, "COMPOSER="+alias)
		runScan(t, app, &admin)
		got := programString(t, app, `SELECT string_agg(c.name,' | ' ORDER BY c.name COLLATE "C")
 FROM track_credits c JOIN tracks t ON t.id=c.track_id WHERE t.title=$1 AND c.role='composer'`, title)
		if got != want {
			t.Errorf("扫描曲目 %q 的 COMPOSER=%s 应存为 %q，实际 %q", title, alias, want, got)
		}
	}
	writeCredit("01.flac", "Before Default", "1", left+" | "+right, 2)
	aliasCommand(f, http.MethodPatch, path+"/name", map[string]any{"expected_revision": f.revision(owner), "mode": "set", "name": alias}, uuid.New())
	// 既有的主名保护规则会把含分隔符的有效主名保留为一个完整署名。
	writeCredit("02.flac", "After Default", "2", alias, 3)
}

func TestPostgreSQLStewardArtistManualAliasWorkflow(t *testing.T) {
	artists := newArtistSamples(t)
	artists.publish()
	steward := newStewardAPIFixture(t, artists.app, artists.admin)
	conversation := steward.conversation(t, "assistant")
	const name = "Synthesized Alias"
	added := steward.runWrite(t, conversation, "api_add_artist_alias", map[string]any{
		"id": artists.primary, "expected_revision": artists.revision(artists.primary), "name": name,
	})
	setName := func(mode string, name string) {
		t.Helper()
		input := map[string]any{"id": artists.primary, "expected_revision": artists.revision(artists.primary), "mode": mode}
		if mode == "set" {
			input["name"] = name
		}
		steward.runWrite(t, conversation, "api_rename_artist", input)
	}
	setName("set", name)
	if got := manualArtistNames(artists, artists.primary)[name]; got.ID != added["alias_id"] || !got.IsDisplayName {
		t.Fatalf("管家应把已添加的别名设为默认名称：%+v", got)
	}
	setName("auto", "")
	steward.runWrite(t, conversation, "api_remove_artist_alias", map[string]any{
		"id": artists.primary, "alias_id": added["alias_id"], "expected_revision": artists.revision(artists.primary),
	})
	if aliases := manualArtistNames(artists, artists.primary); len(aliases) != 0 {
		t.Errorf("管家删除后仍有手动别名：%+v", aliases)
	}
	requests := steward.modelRequests()
	var first struct {
		Messages []struct{ Role, Content string }
	}
	if len(requests) == 0 || json.Unmarshal(requests[0], &first) != nil || len(first.Messages) == 0 {
		t.Fatal("未记录模型收到的首个请求")
	}
	system := first.Messages[0]
	if system.Role != "system" || !strings.Contains(system.Content, "先确认手头有对应的工具") || !strings.Contains(system.Content, "说明系统不支持") {
		t.Errorf("管家系统提示应要求先确认工具并如实说明不支持的功能：%q", system.Content)
	}
}
