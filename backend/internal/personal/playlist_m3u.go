package personal

import (
	"bytes"
	"math"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/unicode/norm"
)

const MaxPlaylistFileBytes = 2 << 20

type m3uInfo struct {
	artist, title string
	seconds       float64
}

type m3uEntry struct {
	line       int
	text, path string
	info       m3uInfo
}

func decodeM3U(data []byte) (string, error) {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(data) {
		var err error
		data, err = simplifiedchinese.GB18030.NewDecoder().Bytes(data)
		if err != nil {
			return "", ErrInvalidInput
		}
	}
	return string(data), nil
}

func m3uKey(value string) string {
	return strings.ToLower(norm.NFC.String(value))
}

func m3uPath(value string) string {
	value = strings.ReplaceAll(value, `\`, "/")
	if scheme, rest, ok := strings.Cut(value, "://"); ok && !hasDriveLetter(value) && !strings.Contains(scheme, "/") {
		if !strings.EqualFold(scheme, "file") {
			return ""
		}
		decoded, err := url.PathUnescape(rest)
		if err != nil || !utf8.ValidString(decoded) {
			return ""
		}
		value = strings.ReplaceAll(decoded, `\`, "/")
		if host, rest, ok := strings.Cut(value, "/"); ok && strings.EqualFold(host, "localhost") {
			value = rest
		}
	}
	if strings.ContainsRune(value, 0) {
		return ""
	}
	value = strings.TrimLeft(value, "/")
	if hasDriveLetter(value) {
		value = value[2:]
	}
	// 上跳段之前的目录来自上传方，保留其后的可匹配后缀。
	var parts []string
	for part := range strings.SplitSeq(value, "/") {
		switch part {
		case "", ".":
		case "..":
			parts = parts[:0]
		default:
			parts = append(parts, part)
		}
	}
	return m3uKey(strings.Join(parts, "/"))
}

func hasDriveLetter(value string) bool {
	return len(value) >= 2 && value[1] == ':' && (value[0] >= 'A' && value[0] <= 'Z' || value[0] >= 'a' && value[0] <= 'z')
}

func parseExtInfo(value string) m3uInfo {
	duration, label, ok := strings.Cut(value, ",")
	if !ok {
		return m3uInfo{}
	}
	if strings.ContainsRune(label, 0) {
		return m3uInfo{}
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(duration), 64)
	if err != nil || seconds < 0 || math.IsInf(seconds, 0) || math.IsNaN(seconds) {
		return m3uInfo{}
	}
	artist, title, ok := strings.Cut(label, " - ")
	if !ok {
		title, artist = label, ""
	}
	return m3uInfo{m3uKey(strings.TrimSpace(artist)), m3uKey(strings.TrimSpace(title)), seconds}
}

func walkM3U(body string, visit func(m3uEntry)) string {
	var name string
	var info m3uInfo
	line := 0
	for raw := range strings.SplitSeq(body, "\n") {
		line++
		raw = strings.TrimSuffix(raw, "\r")
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if strings.HasPrefix(value, "#") {
			directive, arg, _ := strings.Cut(value, ":")
			switch strings.ToUpper(directive) {
			case "#PLAYLIST":
				if name == "" {
					name = strings.TrimSpace(arg)
				}
			case "#EXTINF":
				info = parseExtInfo(arg)
			}
			continue
		}
		visit(m3uEntry{line, raw, m3uPath(value), info})
		info = m3uInfo{}
	}
	return name
}

func importPlaylistName(name, filename string) (string, error) {
	if name == "" {
		base := path.Base(strings.ReplaceAll(filename, `\`, "/"))
		name = strings.TrimSuffix(base, path.Ext(base))
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	runes := []rune(strings.TrimSpace(name))
	return NormalizeName(string(runes[:min(100, len(runes))]))
}
