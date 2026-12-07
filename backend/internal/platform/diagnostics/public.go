package diagnostics

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

var email = regexp.MustCompile("(?i)[a-z0-9.!#$%&'*+/=?^_" + "`" + "{|}~-]+@[a-z0-9-]+(?:\\.[a-z0-9-]+)*")

// 发布报告还要识别紧跟中文标点或反引号的路径。
var publicPathPunctuation = regexp.MustCompile("([，。；、：【（`])(" + absolutePathStart + ")")

// PublicTextFilter 为公开报告和搜索词补上路径、邮箱及实例名词的屏蔽。
func PublicTextFilter(instanceNames []string) (func(string) string, error) {
	names := make([]string, 0, len(instanceNames))
	for _, name := range instanceNames {
		names = append(names, regexp.QuoteMeta(name))
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	var private *regexp.Regexp
	if len(names) > 0 {
		const boundary = `([^A-Za-z0-9_.-])`
		var err error
		private, err = regexp.Compile(boundary + "(?i:" + strings.Join(names, "|") + ")" + boundary)
		if err != nil {
			return nil, err
		}
	}

	return func(value string) string {
		lines := strings.Split(RedactCredentials(value), "\n")
		for i, line := range lines {
			line = publicPathPunctuation.ReplaceAllString(line, "${1} ${2}")
			line = RedactFieldText(line)
			line = email.ReplaceAllString(line, "[redacted]")
			if private != nil {
				line = redactNames(line, private)
			}
			lines[i] = line
		}
		return strings.Join(lines, "\n")
	}, nil
}

func redactNames(line string, names *regexp.Regexp) string {
	// 两端的空格让行首和行尾也有可捕获的边界。
	padded := " " + line + " "
	var out strings.Builder
	copied := 1
	for start := 0; start < len(padded); {
		m := names.FindStringSubmatchIndex(padded[start:])
		if m == nil {
			break
		}
		// 仅替换两个边界之间的名字，把边界字符写回原文。
		begin, end := start+m[3], start+m[4]
		out.WriteString(padded[copied:begin])
		out.WriteString("[redacted]")
		copied = end
		// 保留一个字符供下一个名字判定左边界，共用分隔符的相邻名字均可命中。
		_, size := utf8.DecodeLastRuneInString(padded[:end])
		start = end - size
	}
	if copied == 1 {
		return line
	}
	out.WriteString(padded[copied : len(padded)-1])
	return out.String()
}
