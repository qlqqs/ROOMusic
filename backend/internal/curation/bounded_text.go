package curation

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// BoundedIndex 返回 substr 在 s 中第一处词边界完整的出现位置，没有时返回 -1。
// 核对证据的片段匹配都用它：命中段首尾若是字母或数字，相邻字符就不能也是字母或数字，
// 防止“US”由“Music”、“1999”由“VICL-61999”通过。中日韩文字之间不写空格，这类字符处不要求边界。
// 调用方传入规范化后的键时，规范化须保留空格或标点作为分隔。
func BoundedIndex(s, substr string) int {
	if substr == "" {
		return -1
	}
	for offset := 0; offset <= len(s)-len(substr); {
		i := strings.Index(s[offset:], substr)
		if i < 0 {
			return -1
		}
		start := offset + i
		if boundedAt(s, start, start+len(substr)) {
			return start
		}
		_, size := utf8.DecodeRuneInString(s[start:])
		offset = start + size
	}
	return -1
}

// ContainsBounded 判断 substr 是否以完整词出现在 s 中，规则见 BoundedIndex。
func ContainsBounded(s, substr string) bool { return BoundedIndex(s, substr) >= 0 }

// boundedAt 判断 s[start:end] 两端是否落在词边界上。
func boundedAt(s string, start, end int) bool {
	first, _ := utf8.DecodeRuneInString(s[start:end])
	last, _ := utf8.DecodeLastRuneInString(s[start:end])
	if start > 0 && wordRune(first) {
		if before, _ := utf8.DecodeLastRuneInString(s[:start]); wordRune(before) {
			return false
		}
	}
	if end < len(s) && wordRune(last) {
		if after, _ := utf8.DecodeRuneInString(s[end:]); wordRune(after) {
			return false
		}
	}
	return true
}

// wordRune 是需要词边界的字符：字母或数字，中日韩文字除外。
func wordRune(r rune) bool {
	return (unicode.IsLetter(r) || unicode.IsDigit(r)) && !unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}
