package parser

import (
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// ExternalLyricsIndex 是一个目录里外置歌词文件名的索引；扫描与标签写回共用这套同名规则。
// 零值可用。
type ExternalLyricsIndex struct {
	names    map[string]bool
	variants map[string][]string
}

// Add 记录目录里的一个文件名；扩展名不区分大小写不是 .lrc 的忽略。
func (index *ExternalLyricsIndex) Add(name string) {
	extension := filepath.Ext(name)
	if !strings.EqualFold(extension, ".lrc") {
		return
	}
	if index.names == nil {
		index.names = make(map[string]bool)
		index.variants = make(map[string][]string)
	}
	index.names[name] = true
	key := externalLyricsNameKey(strings.TrimSuffix(name, extension))
	index.variants[key] = append(index.variants[key], name)
}

// Lookup 返回音频文件名对应的外置歌词文件名。主名是去掉最后一个扩展名的部分：
// 有名字恰为“主名.lrc”的项就用它；否则主名经 NFC 后不区分大小写相等的 .lrc 恰好一个时用它，零个或多个时没有。
func (index *ExternalLyricsIndex) Lookup(audioName string) (string, bool) {
	stem := strings.TrimSuffix(audioName, filepath.Ext(audioName))
	if name := stem + ".lrc"; index.names[name] {
		return name, true
	}
	variants := index.variants[externalLyricsNameKey(stem)]
	if len(variants) != 1 {
		return "", false
	}
	return variants[0], true
}

// externalLyricsNameKey 先做 NFC，再取每个 SimpleFold 循环中的最小字符，保持与 EqualFold 相同的比较语义。
func externalLyricsNameKey(stem string) string {
	return strings.Map(func(character rune) rune {
		minimum := character
		for folded := unicode.SimpleFold(character); folded != character; folded = unicode.SimpleFold(folded) {
			minimum = min(minimum, folded)
		}
		return minimum
	}, norm.NFC.String(stem))
}
