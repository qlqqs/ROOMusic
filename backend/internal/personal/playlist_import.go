package personal

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"math"
	"path"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

type PlaylistImportStats struct {
	Imported       int `json:"imported"`
	ByPath         int `json:"by_path"`
	ByName         int `json:"by_name"`
	Duplicates     int `json:"duplicates"`
	OverLimit      int `json:"over_limit"`
	UnmatchedTotal int `json:"unmatched_total"`
}

type UnmatchedLine struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

type PlaylistImportResult struct {
	Playlist  PlaylistState       `json:"playlist"`
	Stats     PlaylistImportStats `json:"stats"`
	Unmatched []UnmatchedLine     `json:"unmatched"`
}

// 目录段倒序建树，每个后缀仅保存唯一曲目或歧义标记，同一曲目的两种 CUE 路径不会互相冲突。
type pathSuffix struct {
	children map[string]*pathSuffix
	id       string
}

func (n *pathSuffix) add(value, id string) {
	for value != "" {
		i := strings.LastIndexByte(value, '/') + 1
		part := value[i:]
		if n.children == nil {
			n.children = make(map[string]*pathSuffix)
		}
		child := n.children[part]
		if child == nil {
			child = &pathSuffix{id: id}
			n.children[part] = child
		} else if child.id != id {
			child.id = ""
		}
		n = child
		value = value[:max(0, i-1)]
	}
}

func (n *pathSuffix) match(value string) string {
	var id string
	for value != "" {
		i := strings.LastIndexByte(value, '/') + 1
		n = n.children[value[i:]]
		if n == nil {
			break
		}
		id = n.id
		value = value[:max(0, i-1)]
	}
	return id
}

type timedTrack struct {
	id      string
	seconds float64
}
type namedTracks map[[2]string][]timedTrack

func indexTrackNames(tracks []catalog.PlaylistFileTrack) namedTracks {
	index := namedTracks{}
	for _, t := range tracks {
		if t.Seconds <= 0 || math.IsInf(t.Seconds, 0) || math.IsNaN(t.Seconds) {
			continue
		}
		artists := []string{m3uKey(strings.TrimSpace(t.Artist)), m3uKey(strings.TrimSpace(t.RawArtist))}
		titles := []string{m3uKey(strings.TrimSpace(t.Title)), m3uKey(strings.TrimSpace(t.RawTitle))}
		artists, titles = slices.Compact(artists), slices.Compact(titles)
		for _, artist := range artists {
			for _, title := range titles {
				key := [2]string{artist, title}
				index[key] = append(index[key], timedTrack{t.ID, t.Seconds})
			}
		}
	}
	for _, tracks := range index {
		sort.Slice(tracks, func(i, j int) bool { return tracks[i].seconds < tracks[j].seconds })
	}
	return index
}

func (names namedTracks) match(info m3uInfo) string {
	tracks := names[[2]string{info.artist, info.title}]
	i := sort.Search(len(tracks), func(i int) bool { return tracks[i].seconds >= info.seconds-2 })
	if i == len(tracks) || tracks[i].seconds > info.seconds+2 || i+1 < len(tracks) && tracks[i+1].seconds <= info.seconds+2 {
		return ""
	}
	return tracks[i].id
}

func (s *Service) importPlaylist(ctx context.Context, tx *sql.Tx, user string, c Command) (PlaylistImportResult, PlaylistState, error) {
	var result PlaylistImportResult
	body, err := decodeM3U(c.FileBytes)
	if err != nil {
		return result, PlaylistState{}, err
	}
	files := map[string]bool{}
	name := walkM3U(body, func(entry m3uEntry) {
		if entry.path != "" {
			files[path.Base(entry.path)] = true
		}
	})
	source := catalog.NewStore(tx)
	candidates, err := source.PlaylistPathCandidates(ctx, slices.Collect(maps.Keys(files)))
	if err != nil {
		return result, PlaylistState{}, err
	}
	var paths pathSuffix
	for _, candidate := range candidates {
		paths.add(m3uPath(candidate.Path), candidate.TrackID)
	}
	titles := map[string]bool{}
	walkM3U(body, func(entry m3uEntry) {
		if entry.path != "" && entry.info.artist != "" && entry.info.title != "" && paths.match(entry.path) == "" {
			titles[entry.info.title] = true
		}
	})
	tracks, err := source.PlaylistNameCandidates(ctx, slices.Collect(maps.Keys(titles)))
	if err != nil {
		return result, PlaylistState{}, err
	}
	names := indexTrackNames(tracks)
	ids := make([]string, 0)
	seen := map[string]bool{}
	result.Unmatched = []UnmatchedLine{}
	walkM3U(body, func(entry m3uEntry) {
		id := paths.match(entry.path)
		byPath := id != ""
		if !byPath && entry.path != "" && entry.info.artist != "" && entry.info.title != "" {
			id = names.match(entry.info)
		}
		if id == "" {
			result.addUnmatched(entry)
			return
		}
		if seen[id] {
			result.Stats.Duplicates++
			return
		}
		seen[id] = true
		if len(ids) == TrackLimit {
			result.Stats.OverLimit++
			return
		}
		ids = append(ids, id)
		if byPath {
			result.Stats.ByPath++
		} else {
			result.Stats.ByName++
		}
	})
	if len(ids) == 0 {
		return result, PlaylistState{}, ErrPlaylistImportEmpty
	}
	name, err = importPlaylistName(name, c.Filename)
	if err != nil {
		return result, PlaylistState{}, err
	}
	_, p, err := s.createPlaylist(ctx, tx, user, Command{Name: name, TrackIDs: ids})
	if err != nil {
		return result, PlaylistState{}, err
	}
	result.Playlist = p
	result.Stats.Imported = len(ids)
	result.limitReceipt()
	return result, p, nil
}

func (r *PlaylistImportResult) addUnmatched(entry m3uEntry) {
	r.Stats.UnmatchedTotal++
	if len(r.Unmatched) == 200 {
		return
	}
	text := strings.ReplaceAll(entry.text, "\x00", "�")
	if len(text) > 300 {
		end := 300
		for !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end]
	}
	r.Unmatched = append(r.Unmatched, UnmatchedLine{entry.line, text})
}

// 为前 200 条记录都保留行号，含大量 JSON 转义字符时缩短预览，满足数据库按 JSONB 文本计算的上限。
func (r *PlaylistImportResult) limitReceipt() {
	if len(r.Unmatched) == 0 {
		return
	}
	header := *r
	header.Unmatched = []UnmatchedLine{}
	data, _ := json.Marshal(header)
	// 固定对象最多再加 64 个分隔空格；每行另计对象内的三个空格和数组分隔符。
	remaining := (64 << 10) - len(data) - 64
	for i, line := range r.Unmatched {
		budget := remaining/(len(r.Unmatched)-i) - 5
		data, _ := json.Marshal(line)
		if len(data) > budget {
			runes := []rune(line.Text)
			end := sort.Search(len(runes), func(j int) bool {
				line.Text = string(runes[:j+1])
				data, _ := json.Marshal(line)
				return len(data) > budget
			})
			line.Text = string(runes[:end])
			r.Unmatched[i] = line
			data, _ = json.Marshal(line)
		}
		remaining -= len(data) + 5
	}
}
