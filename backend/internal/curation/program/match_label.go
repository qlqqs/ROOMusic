package program

import (
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// 字表需在应用加载后使用，词表与实际厂牌走相同的规范化。
var labelCompanyTerms = sync.OnceValue(func() []string {
	terms := strings.Fields(`音乐 音樂 唱片 影音 文化 娱乐 娛樂 传媒 傳媒 传播 傳播 制作 製作 出版 发行 發行 有限 责任 責任 公司 股份 集团 集團 工作室
		株式会社 有限会社 レコード レコーズ ミュージック エンタテインメント エンターテインメント
		records record recordings music entertainment label inc ltd limited co corp corporation company gmbh llc`)
	for i := range terms {
		terms[i] = textnorm.MatchText(terms[i])
	}
	return terms
})

func sameLabel(a, b string) bool {
	if sameText(a, b) {
		return true
	}
	return sameText(labelSubject(a), labelSubject(b))
}

func labelSeparator(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
}

func labelSubject(raw string) string {
	name := strings.TrimFunc(textnorm.MatchText(raw), labelSeparator)
	for name != "" {
		before := name
		for _, term := range labelCompanyTerms() {
			latin := term[0] < utf8.RuneSelf
			if rest, ok := strings.CutPrefix(name, term); ok {
				next, _ := utf8.DecodeRuneInString(rest)
				if !latin || rest == "" || labelSeparator(next) {
					name = strings.TrimLeftFunc(rest, labelSeparator)
					break
				}
			}
			if rest, ok := strings.CutSuffix(name, term); ok {
				prev, _ := utf8.DecodeLastRuneInString(rest)
				if !latin || rest == "" || labelSeparator(prev) {
					name = strings.TrimRightFunc(rest, labelSeparator)
					break
				}
			}
		}
		if name == before {
			break
		}
	}
	return name
}
