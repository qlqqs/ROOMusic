package libraryfilter

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestLibraryFilterCompileValidation(t *testing.T) {
	const leaf = `{"field":"album.year","op":"gte","value":2020}`
	four := strings.Repeat(leaf+",", 3) + leaf
	eight := `{"all":[{"all":[` + four + `]},{"any":[` + four + `]}]}`
	nine := `{"all":[{"all":[` + four + `]},{"any":[` + four + `]},` + leaf + `]}`
	regex := func(length int) string {
		return `{"all":[{"field":"album.title","op":"regex","value":"` + strings.Repeat("曲", length) + `"}]}`
	}
	for _, tc := range []struct {
		name, where, reason string
	}{
		{"eight_conditions_in_two_layers", eight, ""},
		{"nine_conditions_across_groups", nine, "最多 8 个条件"},
		{"third_group_layer", `{"all":[{"any":[{"all":[` + leaf + `]}]}]}`, "最多两层"},
		{"regex_200_characters", regex(200), ""},
		{"regex_201_characters", regex(201), "正则最多 200 个字符"},
		{"unknown_field", `{"all":[{"field":"album.unknown","op":"empty"}]}`, "第 1 项的字段不适用"},
		{"unknown_operator", `{"all":[{"field":"album.title","op":"startswith","value":"A"}]}`, "比较方式无效"},
		{"track_field_in_album_query", `{"all":[{"field":"track.title","op":"empty"}]}`, "track.title 仅适用于曲目查询"},
		{"text_cannot_order", `{"all":[{"field":"album.title","op":"gt","value":"A"}]}`, "仅数字和时间可比较大小"},
		{"number_cannot_contain", `{"all":[{"field":"album.year","op":"contains","value":"20"}]}`, "仅文本可使用包含或正则比较"},
		{"enum_cannot_regex", `{"all":[{"field":"album.mb_match","op":"regex","value":"release.*"}]}`, "仅文本可使用包含或正则比较"},
		{"number_rejects_string", `{"all":[{"field":"album.year","op":"eq","value":"2020"}]}`, "需要有效数字"},
		{"genre_eq", `{"all":[{"field":"album.genre","op":"eq","value":"Jazz"}]}`, ""},
		{"genre_contains", `{"all":[{"field":"album.genre","op":"contains","value":"%_~"}]}`, ""},
		{"genre_rejects_array", `{"all":[{"field":"album.genre","op":"eq","value":["Jazz"]}]}`, "需要不含空字符的字符串"},
		{"genre_rejects_number", `{"all":[{"field":"album.genre","op":"contains","value":12}]}`, "需要不含空字符的字符串"},
		{"text_rejects_boolean", `{"all":[{"field":"album.title","op":"eq","value":true}]}`, "需要不含空字符的字符串"},
		{"boolean_rejects_number", `{"all":[{"field":"album.latest_scan_added","op":"eq","value":1}]}`, "需要布尔值"},
		{"boolean_accepts_false", `{"all":[{"field":"album.latest_scan_added","op":"eq","value":false}]}`, ""},
		{"enum_rejects_unlisted_value", `{"all":[{"field":"album.mb_match","op":"eq","value":"recording"}]}`, "取值须为 release/release_group/none"},
		{"time_rejects_plain_date", `{"all":[{"field":"album.added_at","op":"gt","value":"2026-01-01"}]}`, "需要 RFC 3339 时间"},
		{"time_accepts_rfc3339", `{"all":[{"field":"album.added_at","op":"gt","value":"2026-01-01T10:00:00+08:00"}]}`, ""},
		{"eq_requires_value", `{"all":[{"field":"album.title","op":"eq"}]}`, "缺少有效的 value"},
		{"empty_omits_value", `{"all":[{"field":"album.barcode","op":"empty"}]}`, ""},
		{"not_empty_omits_value", `{"all":[{"field":"album.barcode","op":"not_empty"}]}`, ""},
		{"empty_rejects_value", `{"all":[{"field":"album.barcode","op":"empty","value":""}]}`, "不接受 value"},
		{"not_empty_rejects_null", `{"all":[{"field":"album.barcode","op":"not_empty","value":null}]}`, "不接受 value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile(json.RawMessage(tc.where), false, true)
			if tc.reason == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var invalid *Error
			if !errors.As(err, &invalid) || !strings.Contains(invalid.Message, tc.reason) {
				t.Fatalf("期望校验错误包含 %q，实际 %v", tc.reason, err)
			}
		})
	}
}

func TestAlbumGenreBindsEscapedLiteral(t *testing.T) {
	plan, err := Compile(json.RawMessage(`{"all":[{"field":"album.genre","op":"contains","value":"%_~"}]}`), true, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Args) != 2 || plan.Args[0] != "%~%~_~~%" || plan.Args[1] != "album.genre" {
		t.Fatalf("流派筛选参数 %v", plan.Args)
	}
}
