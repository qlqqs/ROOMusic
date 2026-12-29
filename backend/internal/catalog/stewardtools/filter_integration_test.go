package stewardtools

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestPostgreSQLStewardStructuredFilterPermissionsAndValidation(t *testing.T) {
	db, group, release, track, _ := catalogToolFixture(t)
	if _, err := db.ExecContext(t.Context(), `UPDATE releases SET created_at='2026-01-02T00:00:00Z',catalog_number='123456789012' WHERE id=$1`, release); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
		VALUES($1,'musicbrainz','release_group_match',$2,$3,'tag','exact')`, uuid.New(), release, uuid.New()); err != nil {
		t.Fatal(err)
	}
	testsupport.RefreshFieldLayers(t, db, release)
	registry := structuredFilterRegistry(t, catalog.NewStore(db))
	t.Run("member_album_numbers", func(t *testing.T) {
		input := json.RawMessage(`{"where":{"all":[{"field":"album.catalog_number","op":"regex","value":"^\\d{12,13}$"},{"field":"album.barcode","op":"empty"}]}}`)
		result, err := registry.Invoke(t.Context(), tool.Caller{User: identity.User{Role: "user"}}, "list_albums", input)
		if err != nil {
			t.Fatal(err)
		}
		assertSafeCatalogOutput(t, result.Output)
		var page struct {
			Items      []catalog.FilteredAlbum `json:"items"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(result.Output, &page); err != nil {
			t.Fatal(err)
		}
		if page.Pagination.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != group || page.Items[0].MatchedReleaseID != release {
			t.Fatalf("编号及条码条件应命中版本 %s，实际 %s", release, result.Output)
		}
		var matched map[string]string
		if err := json.Unmarshal(page.Items[0].Matched, &matched); err != nil || len(matched) != 2 || matched["album.catalog_number"] != "123456789012" {
			t.Fatalf("期望 matched 包含编号和空条码，实际 %v，错误 %v", matched, err)
		}
		if barcode, ok := matched["album.barcode"]; !ok || barcode != "" {
			t.Errorf("期望 matched 含空条码，实际 %v", matched)
		}
	})

	for _, tc := range []struct {
		tool, args, field, value, idKey, id string
	}{
		{"list_albums", `{"where":{"all":[{"field":"album.source.title","op":"eq","value":"scan"}]}}`, "album.source.title", `"scan"`, "id", group},
		{"list_albums", `{"where":{"any":[{"all":[{"field":"album.added_at","op":"gt","value":"2026-01-01T00:00:00Z"},{"field":"album.mb_match","op":"eq","value":"release_group"}]}]}}`, "album.mb_match", `"release_group"`, "id", group},
		{"list_albums", `{"where":{"all":[{"field":"album.latest_scan_added","op":"eq","value":false}]}}`, "album.latest_scan_added", "false", "id", group},
		{"search_library", `{"type":"tracks","page_size":1,"where":{"all":[{"field":"track.source.title","op":"eq","value":"scan"}]}}`, "track.source.title", `"scan"`, "track_id", track},
	} {
		t.Run(tc.field, func(t *testing.T) {
			input := json.RawMessage(tc.args)
			_, err := registry.Invoke(t.Context(), tool.Caller{User: identity.User{Role: "user"}}, tc.tool, input)
			assertStructuredFilterError(t, err, "仅管理员可筛选 "+tc.field)

			res, err := registry.Invoke(t.Context(), tool.Caller{User: identity.User{Role: "admin"}}, tc.tool, input)
			if err != nil {
				t.Fatal(err)
			}
			assertSafeCatalogOutput(t, res.Output)
			if strings.Contains(string(res.Output), "album/00.flac") {
				t.Errorf("筛选结果泄露了合成音轨的相对路径：%s", res.Output)
			}
			var page struct {
				Items []map[string]json.RawMessage `json:"items"`
			}
			if err := json.Unmarshal(res.Output, &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Items) != 1 || string(page.Items[0][tc.idKey]) != `"`+tc.id+`"` {
				t.Fatalf("管理员期望命中 %s，实际 %s", tc.id, res.Output)
			}
			var matched map[string]json.RawMessage
			if err := json.Unmarshal(page.Items[0]["matched"], &matched); err != nil {
				t.Fatal(err)
			}
			if string(matched[tc.field]) != tc.value {
				t.Errorf("%s 的当前值期望 %s，实际 %s", tc.field, tc.value, matched[tc.field])
			}
			if tc.tool == "list_albums" && string(page.Items[0]["matched_release_id"]) != `"`+release+`"` {
				t.Errorf("期望命中版本 %s，实际 %s", release, res.Output)
			}
		})
	}

	for _, tc := range []struct {
		name, tool, args, reason string
	}{
		{"operator_for_field", "list_albums", `{"where":{"all":[{"field":"album.title","op":"gt","value":"A"}]}}`, "album.title：仅数字和时间可比较大小"},
		{"invalid_postgresql_regex", "list_albums", `{"where":{"all":[{"field":"album.title","op":"regex","value":"["}]}}`, "album.title 正则无效"},
		{"artists_with_where", "search_library", `{"type":"artists","q":"合成","where":{"all":[{"field":"album.title","op":"not_empty"}]}}`, "artists 不支持 where"},
		{"legacy_missing_q", "search_library", `{"type":"tracks"}`, `q`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := registry.Invoke(t.Context(), tool.Caller{User: identity.User{Role: "user"}}, tc.tool, json.RawMessage(tc.args))
			assertStructuredFilterError(t, err, tc.reason)
		})
	}
}

func TestPostgreSQLStewardStructuredFilterTimeout(t *testing.T) {
	db, _, _, _, _ := catalogToolFixture(t)
	registry := structuredFilterRegistry(t, catalog.NewStore(db))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	blocker, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback()
	// 在隔离库持有互斥表锁，让实际筛选语句触发生产使用的 statement_timeout。
	if _, err := blocker.ExecContext(ctx, `LOCK TABLE releases IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	caller := tool.Caller{User: identity.User{Role: "user"}}
	input := json.RawMessage(`{"where":{"all":[{"field":"album.title","op":"not_empty"}]}}`)
	_, err = registry.Invoke(ctx, caller, "list_albums", input)
	assertStructuredFilterError(t, err, "加条件缩小范围")
	if err := blocker.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Invoke(ctx, caller, "list_albums", input); err != nil {
		t.Fatalf("释放锁后，同一个工具请求应成功：%v", err)
	}
}

func TestPostgreSQLStewardStructuredFilterLegacyOutput(t *testing.T) {
	db, group, _, _, _ := catalogToolFixture(t)
	// 夹具只写扫描事实与显示投影，未构建搜索索引。模拟重建期间的旧搜索入口。
	if _, err := db.ExecContext(t.Context(), `UPDATE catalog_projection_state SET status='building' WHERE capability='search'`); err != nil {
		t.Fatal(err)
	}
	store := catalog.NewStore(db)
	registry := structuredFilterRegistry(t, store)
	ctx := t.Context()
	caller := tool.Caller{User: identity.User{Role: "user"}}

	legacyList, err := store.ListReleaseGroups(ctx, catalog.ListParams{Page: 1, PageSize: 20})
	if err != nil || legacyList.Total != 1 || len(legacyList.Items) != 1 || legacyList.Items[0].ID != group {
		t.Fatalf("合成曲库应有 1 个可见专辑组，实际 %+v，错误 %v", legacyList, err)
	}
	legacySearch, err := store.Search(ctx, catalog.SearchParams{Type: "tracks", Query: "合成", Page: 1, PageSize: 20})
	if err != nil || legacySearch.Pagination.Total != 55 || !legacySearch.Pagination.HasMore {
		t.Fatalf("合成关键词应命中 55 首曲目并有下一页，实际 %+v，错误 %v", legacySearch, err)
	}
	for _, tc := range []struct {
		tool, args string
		want       any
	}{
		{"list_albums", `{}`, map[string]any{"items": legacyList.Items, "pagination": map[string]any{"page": 1, "page_size": 20, "total": 1, "total_relation": "eq", "has_more": false}}},
		{"search_library", `{"type":"tracks","q":"合成"}`, legacySearch},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			result, err := registry.Invoke(ctx, caller, tc.tool, json.RawMessage(tc.args))
			if err != nil {
				t.Fatal(err)
			}
			assertSafeCatalogOutput(t, result.Output)
			want, err := json.Marshal(tc.want)
			if err != nil {
				t.Fatal(err)
			}
			var gotValue, wantValue any
			if err := json.Unmarshal(result.Output, &gotValue); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(want, &wantValue); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotValue, wantValue) {
				t.Fatalf("旧调用输出不符\n期望 %s\n实际 %s", want, result.Output)
			}
		})
	}
}

func structuredFilterRegistry(t *testing.T, store *catalog.Store) *tool.Registry {
	t.Helper()
	registry := tool.NewRegistry()
	for _, definition := range StewardTools(store, nil) {
		if err := registry.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	return registry
}

func assertStructuredFilterError(t *testing.T, err error, reason string) {
	t.Helper()
	var invalid *tool.Error
	if !errors.As(err, &invalid) || string(invalid.Code) != "validation_failed" || !strings.Contains(invalid.Message, reason) {
		t.Fatalf("期望 validation_failed 且说明含 %q，实际 %v", reason, err)
	}
}
