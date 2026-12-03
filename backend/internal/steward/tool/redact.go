package tool

import "strings"

// RedactPaths 按工具声明的路径替换已解析 JSON 中的隐私值。
func RedactPaths(value any, paths ...string) {
	for _, path := range paths {
		redactPath(value, strings.Split(path, "."))
	}
}

func redactPath(node any, parts []string) {
	// 已存依据可能是来源数组，也可能包在原始依据对象中。双星号只在指定子树内匹配。
	if parts[0] == "**" {
		redactPath(node, parts[1:])
		switch obj := node.(type) {
		case map[string]any:
			for _, child := range obj {
				redactPath(child, parts)
			}
		case []any:
			for _, child := range obj {
				redactPath(child, parts)
			}
		}
		return
	}
	switch obj := node.(type) {
	case map[string]any:
		if val, ok := obj[parts[0]]; ok {
			if len(parts) == 1 {
				obj[parts[0]] = "[redacted]"
			} else {
				redactPath(val, parts[1:])
			}
		}
	case []any:
		selector, except, _ := strings.Cut(parts[0], "&")
		key, expected, condition := strings.Cut(selector, "=")
		exceptKey, exceptValue, hasException := strings.Cut(except, "!=")
		for i, v := range obj {
			if parts[0] != "*" {
				row, ok := v.(map[string]any)
				if !condition || !ok || row[key] != expected || hasException && row[exceptKey] == exceptValue {
					continue
				}
			}
			if len(parts) == 1 {
				obj[i] = "[redacted]"
			} else {
				redactPath(v, parts[1:])
			}
		}
	}
}
