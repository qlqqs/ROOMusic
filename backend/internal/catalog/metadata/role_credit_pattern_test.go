package metadata_test

import (
	"regexp"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// 艺人治理用 RoleCreditJoinPattern 在规范化后的名字里判断合并会不会改变角色署名的拆分。
// 模式漏掉任何一个分隔符，合并就会漏刷新保留方的发行，所以凡是拆分规则能拆开的名字都必须命中。
func rolePattern(t *testing.T) *regexp.Regexp {
	t.Helper()
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	return regexp.MustCompile(metadata.RoleCreditJoinPattern)
}

func TestRoleCreditJoinPatternCoversSeparatorRules(t *testing.T) {
	pattern := rolePattern(t)
	for _, separator := range metadata.ArtistSeparatorRules {
		name := "Kilo" + separator + "Lima"
		if len(metadata.RoleCreditJoins(name, false)) == 0 {
			t.Errorf("分隔符 %q 没有拆开 %q", separator, name)
		}
		if normalized := textnorm.SearchText(name); !pattern.MatchString(normalized) {
			t.Errorf("模式没有覆盖分隔符 %q（规范化后 %q）", separator, normalized)
		}
	}
	for _, name := range []string{"Kilo", "Kilo Lima", "Simon and Garfunkel", "Without You"} {
		if pattern.MatchString(textnorm.SearchText(name)) {
			t.Errorf("没有连接符的名字 %q 不应命中", name)
		}
	}
}

func TestRoleCreditJoinPatternCoversEverySplittableName(t *testing.T) {
	pattern := rolePattern(t)
	var joiners []string
	for _, span := range [][2]rune{{'!', '/'}, {':', '@'}, {'[', '`'}, {'{', '~'}, {0x3000, 0x303F}, {0xFF00, 0xFFEF}} {
		for r := span[0]; r <= span[1]; r++ {
			joiners = append(joiners, string(r))
		}
	}
	joiners = append(joiners, "feat.", "ft.", "featuring", "with", "x", "vs", "vs.", "and", "prod.", "feat", "ft", "Feat.", "FT.", "With")
	split := map[string]bool{}
	for _, joiner := range joiners {
		for _, name := range []string{"Kilo" + joiner + "Lima", "Kilo " + joiner + " Lima", "Kilo" + joiner + " Lima", "Kilo " + joiner + "Lima"} {
			if len(metadata.RoleCreditJoins(name, false)) == 0 {
				continue
			}
			split[joiner] = true
			if normalized := textnorm.SearchText(name); !pattern.MatchString(normalized) {
				t.Errorf("拆分规则会拆开 %q，模式却没有命中 %q", name, normalized)
			}
		}
	}
	// 样本须真的碰到各类分隔符，否则上面的检查没有意义。
	for _, joiner := range []string{",", "&", "/", "、", ";", "，", "＆", "／", "；", "feat.", "ft.", "with"} {
		if !split[joiner] {
			t.Errorf("样本里的 %q 没有拆开任何名字", joiner)
		}
	}
}
