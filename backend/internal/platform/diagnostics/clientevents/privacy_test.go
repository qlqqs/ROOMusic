package clientevents

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDiagnosticProbePaths(t *testing.T) {
	for _, raw := range []string{"api/v1/status", "//other.test/status", "/" + strings.Repeat("a", 2048), "/a\\b", "/a#b", "/a\x00", "/a\n", "/a?x=\t", "/a/./b", "/a/../b", "/a%2fb", "/a%2Fb", "/%2e", "/%2E", "/a%5cb", "/a%5Cb"} {
		if probePath(raw) {
			t.Errorf("probePath(%q) = true", raw)
		}
	}
	for _, raw := range []string{"/", "/api/v1/status?verbose=true", "/" + strings.Repeat("a", 2047), "/" + strings.Repeat("曲", 2047)} {
		if !probePath(raw) || PrivatePath(raw) {
			t.Errorf("普通路径被拒绝：字符数 %d，字节数 %d", utf8.RuneCountInString(raw), len(raw))
		}
	}
	for _, prefix := range []string{"/api/v1/me/steward/conversations", "/api/v1/me/steward/memories", "/api/v1/admin/curation/conversations"} {
		for _, suffix := range []string{"", "/example", "?page=1"} {
			if probePath(prefix + suffix) {
				t.Errorf("接受了私人路径 %q", prefix+suffix)
			}
		}
		for _, raw := range []string{prefix + "?page=1", prefix + "#top", "/" + strings.ReplaceAll(prefix, "/", "//"), strings.ReplaceAll(prefix, "/", "\\")} {
			if !PrivatePath(raw) {
				t.Errorf("未识别私人路径 %q", raw)
			}
		}
	}
}

func TestDiagnosticPrivateBodies(t *testing.T) {
	const private = "/api/v1/me/steward/conversations/example"
	for _, field := range []string{"route", "url", "final_url", "public"} {
		t.Run(field, func(t *testing.T) {
			route := "/library"
			data := map[string]any{"url": "/status", "final_url": "/status", "request_body": "输入样本", "response_body": "回复样本", "method": "GET"}
			if field == "route" {
				route = private
			} else if field != "public" {
				data[field] = private
			}
			maskPrivateBodies(route, data)
			for key, original := range map[string]string{"request_body": "输入样本", "response_body": "回复样本"} {
				var want any = map[string]any{"omitted": "private"}
				if field == "public" {
					want = original
				}
				if !reflect.DeepEqual(data[key], want) {
					t.Errorf("%s = %v", key, data[key])
				}
			}
			if data["method"] != "GET" {
				t.Error("丢失了方法")
			}
		})
	}
}

func TestDiagnosticRedactValue(t *testing.T) {
	obj := map[string]any{"headers": map[string]any{"AUTHORIZATION": "sample", "Cookie": "sample", "sEt-CoOkIe": "sample", "Accept": "text/html"}, "nested": []any{map[string]any{"password": "synthetic", "api_key": "", "token": nil}}, "message": "password=synthetic"}
	want := map[string]any{"headers": map[string]any{"Accept": "text/html"}, "nested": []any{map[string]any{"password": "[redacted]", "api_key": "", "token": nil}}, "message": "[redacted]"}
	if got := redactValue(obj); !reflect.DeepEqual(got, want) {
		t.Errorf("脱敏结果 = %#v", got)
	}
}

func TestDiagnosticClientCredentialKeys(t *testing.T) {
	input := map[string]any{
		"sort_key": "title", "group_key": "artist", "key": "sample",
		"KEY": "sample", "api-key": "sample", "private_key": "sample", "customKey": "sample",
	}
	want := map[string]any{
		"sort_key": "title", "group_key": "artist", "key": "[redacted]",
		"KEY": "[redacted]", "api-key": "[redacted]", "private_key": "[redacted]", "customKey": "[redacted]",
	}
	if got := redactValue(input); !reflect.DeepEqual(got, want) {
		t.Errorf("凭据键与普通业务键的脱敏结果 = %#v，期望 %#v", got, want)
	}
}
