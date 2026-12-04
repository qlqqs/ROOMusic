package curation

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

type nameLetter struct {
	raw       rune
	key       string
	separator string
}

func splitNameLetters(name string) ([]nameLetter, string) {
	var letters []nameLetter
	start := 0
	for end := 0; end < len(name); {
		i := end
		r, size := utf8.DecodeRuneInString(name[i:])
		end += size
		if unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r) || r == '\u02bc' {
			continue
		}
		letters = append(letters, nameLetter{raw: r, key: textnorm.Text(string(r)), separator: name[start:i]})
		start = end
	}
	return letters, name[start:]
}

// 每个外部字对应一个本地下标，插入的字记为 -1。相同首尾无需进入编辑距离矩阵。
func alignNameLetters(local, external []nameLetter) []int {
	match := make([]int, len(external))
	start := 0
	for start < min(len(local), len(external)) && local[start].key == external[start].key {
		match[start] = start
		start++
	}
	n, m := len(local), len(external)
	for n > start && m > start && local[n-1].key == external[m-1].key {
		n--
		m--
		match[m] = n
	}
	local, external = local[start:n], external[start:m]
	n, m = len(local), len(external)
	steps := make([]byte, n*m)
	previous, next := make([]int, m+1), make([]int, m+1)
	for j := range previous {
		previous[j] = j
	}
	for i, l := range local {
		next[0] = i + 1
		for j, e := range external {
			cost := 1
			if l.key == e.key {
				cost = 0
			}
			diagonal, deletion, insertion := previous[j]+cost, previous[j+1]+1, next[j]+1
			next[j+1] = min(diagonal, deletion, insertion)
			switch next[j+1] {
			case diagonal:
				steps[i*m+j] = '='
			case deletion:
				steps[i*m+j] = '-'
			default:
				steps[i*m+j] = '+'
			}
		}
		previous, next = next, previous
	}
	for i, j := n, m; j > 0; {
		step := byte('+')
		if i > 0 {
			step = steps[(i-1)*m+j-1]
		}
		switch step {
		case '=':
			i--
			j--
			match[start+j] = start + i
		case '-':
			i--
		default:
			j--
			match[start+j] = -1
		}
	}
	return match
}

func patchNameTypo(local, external string) string {
	if local == external {
		return local
	}
	left, localEnd := splitNameLetters(local)
	right, externalEnd := splitNameLetters(external)
	match := alignNameLetters(left, right)
	var out strings.Builder
	for i, e := range right {
		j := match[i]
		separator, letter := e.separator, e.raw
		if j >= 0 {
			if i == 0 && j == 0 || i > 0 && j > 0 && match[i-1] == j-1 {
				separator = left[j].separator
			}
			if left[j].key == e.key {
				letter = left[j].raw
			}
		}
		out.WriteString(separator)
		out.WriteRune(letter)
	}
	end := externalEnd
	if len(match) == 0 && len(left) == 0 || len(match) > 0 && len(left) > 0 && match[len(match)-1] == len(left)-1 {
		end = localEnd
	}
	out.WriteString(end)
	patched := out.String()
	if normalizedName(patched) != normalizedName(external) {
		return external
	}
	return patched
}
