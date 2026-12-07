package diagnostics

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	MaxSearchMatches = 500
	MaxSearchContext = 3
	maxSearchEntries = 4096
	maxSearchBytes   = 16 << 20
	maxMatchLine     = 2048
	maxMatchText     = 192 << 10
)

type SearchOptions struct {
	Path       string
	Pattern    string
	Glob       string
	MaxMatches int `json:"max_matches"`
	Context    int
}

type fileMatch struct {
	Path   string   `json:"path"`
	Line   int      `json:"line"`
	Text   string   `json:"text"`
	Before []string `json:"before,omitempty"`
	After  []string `json:"after,omitempty"`
}

type fileSearch struct {
	options            SearchOptions
	pattern            *regexp.Regexp
	policy             fileAccess
	remaining          int64
	entries, textBytes int
	matches            []fileMatch
	limit              string
}

func (s *Service) SearchFiles(ctx context.Context, options SearchOptions) (any, error) {
	pattern, err := regexp.Compile(options.Pattern)
	if err != nil {
		return nil, errors.New("pattern 必须是有效的 RE2 正则")
	}
	if _, err := filepath.Match(options.Glob, ""); err != nil {
		return nil, errors.New("glob 无效")
	}
	if options.MaxMatches < 0 || options.MaxMatches > MaxSearchMatches || options.Context < 0 || options.Context > MaxSearchContext {
		return nil, errors.New("搜索范围无效")
	}
	if options.MaxMatches == 0 {
		options.MaxMatches = 100
	}
	search := fileSearch{policy: s.fileAccess(), matches: []fileMatch{}, options: options, pattern: pattern, remaining: maxSearchBytes}
	err = search.visit(ctx, options.Path, true)
	if err != nil {
		return nil, err
	}
	return map[string]any{"matches": search.matches, "truncated": search.limit != "", "limit": search.limit}, nil
}

func (s *fileSearch) visit(ctx context.Context, path string, root bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.entries++
	if s.entries > maxSearchEntries {
		s.limit = "entries"
		return nil
	}
	file, err := s.policy.open(path)
	if err != nil {
		if root {
			return err
		}
		return nil
	}
	defer file.Close()
	if file.metadataOnly {
		return nil
	}
	if !file.info.IsDir() {
		if s.options.Glob != "" {
			if match, _ := filepath.Match(s.options.Glob, filepath.Base(path)); !match {
				return nil
			}
		}
		return s.scan(ctx, path, file.File)
	}
	for s.limit == "" {
		entries, err := file.ReadDir(64)
		if err != nil && err != io.EOF {
			return errors.New("无法列出搜索目录")
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 {
				s.entries++
				if s.entries > maxSearchEntries {
					s.limit = "entries"
					return nil
				}
				continue
			}
			if err := s.visit(ctx, filepath.Join(path, entry.Name()), false); err != nil {
				return err
			}
			if s.limit != "" {
				return nil
			}
		}
		if len(s.matches) >= s.options.MaxMatches {
			s.limit = "matches"
			return nil
		}
		if err == io.EOF {
			return nil
		}
	}
	return nil
}

func (s *fileSearch) scan(ctx context.Context, path string, file *os.File) error {
	// 用一次读取预算覆盖二进制判断、正则搜索和上下文行。
	data, err := io.ReadAll(io.LimitReader(file, s.remaining+1))
	if err != nil {
		return errors.New("无法读取搜索文件")
	}
	if int64(len(data)) > s.remaining {
		data = data[:s.remaining]
		if last := bytes.LastIndexByte(data, '\n'); last >= 0 {
			data = data[:last+1]
		} else {
			data = nil
		}
		s.limit = "bytes"
	}
	s.remaining -= int64(len(data))
	if binaryHeader(data) || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil
	}
	var before []string
	number := 0
	firstMatch := len(s.matches)
	return walkLines(ctx, bytes.NewReader(data), func(_ int64, _ []byte, safe string) bool {
		number++
		line := strings.TrimSuffix(safe, "\n")
		match := s.pattern.MatchString(line)
		_, end := utf8Range([]byte(line), 0, min(len(line), maxMatchLine))
		line = line[:end]
		for i := len(s.matches) - 1; i >= firstMatch && number-s.matches[i].Line <= s.options.Context; i-- {
			s.matches[i].After = append(s.matches[i].After, line)
			s.textBytes += len(line)
		}
		if match && len(s.matches) < s.options.MaxMatches {
			m := fileMatch{Path: RedactCredentials(path), Line: number, Text: line, Before: append([]string(nil), before...)}
			s.matches = append(s.matches, m)
			s.textBytes += len(path) + len(line)
			for _, text := range before {
				s.textBytes += len(text)
			}
		}
		if s.textBytes >= maxMatchText {
			s.limit = "output"
			return false
		}
		if len(s.matches) >= s.options.MaxMatches && number-s.matches[len(s.matches)-1].Line >= s.options.Context {
			s.limit = "matches"
			return false
		}
		if s.options.Context > 0 {
			before = append(before, line)
			if len(before) > s.options.Context {
				before = before[1:]
			}
		}
		return true
	})
}
