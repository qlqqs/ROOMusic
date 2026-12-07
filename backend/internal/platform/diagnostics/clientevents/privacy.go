package clientevents

import (
	"net/url"
	"path"
	"strings"
	"unicode/utf8"
)

// 管家对话与记忆接口的请求体、响应体含正文，不入库，现场检查也不能读。浏览器端不重复这份清单。
var privatePrefixes = []string{
	"/api/v1/me/steward/conversations",
	"/api/v1/me/steward/memories",
	"/api/v1/admin/curation/conversations",
}

func privateLocation(clean string) bool {
	for _, prefix := range privatePrefixes {
		if strings.HasPrefix(clean, prefix) {
			return true
		}
	}
	return false
}

// PrivatePath 规范化记录里的地址后判断是不是私人接口；解析不了的地址按私人处理。
func PrivatePath(raw string) bool {
	location, _, _ := strings.Cut(raw, "?")
	location, _, _ = strings.Cut(location, "#")
	location = strings.ReplaceAll(location, "\\", "/")
	// ServeMux 会把重复的开头斜杠重定向到规范路径。
	if strings.HasPrefix(location, "/") {
		location = "/" + strings.TrimLeft(location, "/")
	}
	u, err := url.Parse(location)
	if err != nil {
		return true
	}
	return privateLocation(path.Clean(strings.ReplaceAll(u.Path, "\\", "/")))
}

// probePath 校验现场检查要经页面请求的本站路径：不接受需要规范化才能判断的写法，私人接口拒绝。
func probePath(raw string) bool {
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || utf8.RuneCountInString(raw) > 2048 || strings.ContainsAny(raw, "\\\x00\r\n#") {
		return false
	}
	location, _, _ := strings.Cut(raw, "?")
	lower := strings.ToLower(location)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%2e") || strings.Contains(lower, "%5c") {
		return false
	}
	for _, segment := range strings.Split(location, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	if _, err := url.Parse(raw); err != nil {
		return false
	}
	return !privateLocation(path.Clean(location))
}

// maskPrivateBodies 处理入库的事件：页面路径、请求地址或最终地址命中私人接口时去掉请求体与响应体。
func maskPrivateBodies(route string, data map[string]any) {
	requestURL, _ := data["url"].(string)
	finalURL, _ := data["final_url"].(string)
	if !PrivatePath(route) && !PrivatePath(requestURL) && !PrivatePath(finalURL) {
		return
	}
	for _, key := range []string{"request_body", "response_body"} {
		if _, exists := data[key]; exists {
			data[key] = map[string]any{"omitted": "private"}
		}
	}
}

// maskPrivateFetch 处理现场检查的 fetch 结果（字段见前端 shared/diagnostics/probe.ts 的 runFetch：path、final_url、body）：
// 请求路径或重定向后的地址命中私人接口时去掉正文。
func maskPrivateFetch(result map[string]any) {
	path, _ := result["path"].(string)
	finalURL, _ := result["final_url"].(string)
	if _, exists := result["body"]; exists && (PrivatePath(path) || PrivatePath(finalURL)) {
		result["body"] = map[string]any{"omitted": "private"}
	}
}
