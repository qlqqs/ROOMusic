package textnorm

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode"
)

// relationPieces 覆盖标点与符号、全角写法、变音、特殊大小写折叠、假名、繁简汉字和各种空白。
// 种类多而每类写法少，随机拼接才会反复得到比对键相同、写法不同的字符串。
var relationPieces = []string{
	"-", "－", "‐", "/", "／", ".", "．", "…", "'", "’", "ʼ", "ŉ", "+", "＋", "&", "＆", "$", "＄", "★", "☆", "·", "・", "~", "～", "!", "！", "(", ")", "（", "）", "《", "》", "_", "¿",
	"a", "A", "ａ", "Ａ", "á", "a\u0301", "\u0301", "ß", "ẞ", "ss", "İ", "i", "I", "ı", "ﬁ", "fi", "Σ", "ς", "Ж", "ж",
	"カ", "か", "ｶ", "ガ", "が", "ｶﾞ", "ー", "ヷ", "樂", "乐", "周杰倫", "周杰伦", "가", "ᄀ", "ᅡ", "1", "１", "①",
	" ", " ", "  ", "\t", "\u3000", "\u00a0", "\n", "\u200d", "\ufe0f",
}

var relationRewrites = [][2]string{
	{"a", "Ａ"}, {"á", "a"}, {"ß", "SS"}, {"か", "カ"}, {"カ", "ｶ"}, {"樂", "乐"}, {"周杰倫", "周杰伦"}, {"-", "－"}, {"/", "／"}, {"(", "（"}, {"&", "＆"}, {"!", "！"}, {" ", "\u3000"}, {"i", "I"},
}

// rewriteForSameKey 改写大小写、全半角、繁简、假名与标点旁的空白，结果多数与原文比对键相同。
func rewriteForSameKey(r *rand.Rand, raw string) string {
	for range 1 + r.IntN(3) {
		pair := relationRewrites[r.IntN(len(relationRewrites))]
		raw = strings.ReplaceAll(raw, pair[0], pair[1])
	}
	var out strings.Builder
	space := func() {
		if r.IntN(3) == 0 {
			out.WriteString([]string{" ", "  ", "\t", "\u3000"}[r.IntN(4)])
		}
	}
	space()
	for _, c := range raw {
		if unicode.IsPunct(c) {
			space()
			out.WriteRune(c)
			space()
		} else {
			out.WriteRune(c)
		}
	}
	space()
	return out.String()
}

// 旧版取歌词按搜索键预筛标题，并在搜索键没有标点时省去包含匹配，结果不变就靠这两条关系。
func TestSearchTextRelationsToText(t *testing.T) {
	requireEmbedded(t)
	r := rand.New(rand.NewPCG(20261228, 1))
	unspaced := func(key string) string { return strings.ReplaceAll(key, " ", "") }
	hasPunct := func(key string) bool { return strings.ContainsFunc(key, unicode.IsPunct) }
	covered := map[rune]bool{}
	var differ, plain int
	check := func(a, b string) {
		keyA, keyB := SearchText(a), SearchText(b)
		if unspaced(keyA) != unspaced(keyB) {
			t.Fatalf("比对键相同，搜索键去掉空格后不同：%q → %q，%q → %q", a, keyA, b, keyB)
		}
		if (!hasPunct(keyA) || !hasPunct(keyB)) && keyA != keyB {
			t.Fatalf("搜索键没有标点、比对键相同，搜索键却不同：%q → %q，%q → %q", a, keyA, b, keyB)
		}
		if a == b {
			return
		}
		if keyA != keyB {
			differ++
		} else if !hasPunct(keyA) {
			plain++
		}
		for _, c := range a + b {
			covered[c] = true
		}
	}
	// 按比对键分组，每个新写法与组内第一个和上一个写法比较；两条关系都是相等，可以传递到整组。
	groups := map[string][2]string{}
	add := func(raw string) {
		key := Text(raw)
		if seen, ok := groups[key]; ok {
			check(seen[0], raw)
			check(seen[1], raw)
			groups[key] = [2]string{seen[0], raw}
		} else {
			groups[key] = [2]string{raw, raw}
		}
	}
	for range 60_000 {
		var raw strings.Builder
		for range 1 + r.IntN(7) {
			raw.WriteString(relationPieces[r.IntN(len(relationPieces))])
		}
		add(raw.String())
		add(rewriteForSameKey(r, raw.String()))
	}
	if differ < 10_000 || plain < 5_000 {
		t.Fatalf("有效对照不足：搜索键不同 %d 对，无标点而写法不同 %d 对", differ, plain)
	}
	for _, c := range "-/.'ʼ+&$★－／．＋＆＄ａＡáßİカかｶ樂乐가 \t\u3000" {
		if !covered[c] {
			t.Errorf("对照没有覆盖 %q", c)
		}
	}
}
