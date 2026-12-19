package textnorm

import (
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// MergeKey 比较专辑与艺人的原名，保留括号内的文字。
func MergeKey(raw string) string {
	folded := norm.NFD.String(cases.Fold().String(raw))
	return norm.NFC.String(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsMark(r) && unicode.Is(unicode.Diacritic, r) {
			return -1
		}
		return r
	}, folded))
}

// DescriptionText 仅用于介绍引用核对，消除标点与符号造成的分词差异。
func DescriptionText(raw string) string {
	return strings.ReplaceAll(Loose(descriptionKey(raw)), " ", "")
}

// DescriptionWords 仅用于介绍引用核对，按非字母数字字符切词。
func DescriptionWords(raw string) []string {
	return strings.FieldsFunc(descriptionKey(raw), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
}

func descriptionKey(raw string) string {
	japanese := embeddedTables.requireTables().japanese
	raw = strings.Map(func(r rune) rune {
		if old, ok := japanese[r]; ok {
			return old
		}
		return r
	}, raw)
	return strings.ReplaceAll(Text(raw), "&", " and ")
}

// MatchText 供识别核对标题和名字，沿用 Text，再移除紧邻汉字或假名的空格。
func MatchText(raw string) string {
	key := Text(raw)
	if !strings.ContainsRune(key, ' ') {
		return key
	}
	var out strings.Builder
	out.Grow(len(key))
	eastAsian := func(r rune) bool { return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) }
	var previous rune
	space := false
	for _, r := range key {
		if r == ' ' {
			space = true
			continue
		}
		if space && !eastAsian(previous) && !eastAsian(r) {
			out.WriteByte(' ')
		}
		out.WriteRune(r)
		previous, space = r, false
	}
	return out.String()
}
