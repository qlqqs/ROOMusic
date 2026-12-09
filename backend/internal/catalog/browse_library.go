package catalog

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

type browseLibraryCache struct {
	mu       sync.Mutex
	revision int64
	library  *browseLibrary
}

type browseRelease struct {
	id, group, artistKey string
	tracks               []string
	year                 *int
	added                time.Time
	genres               []string
}
type browseLibrary struct {
	albums                                          []*browseRelease
	newest, byArtist, ascendingYear, descendingYear []*browseRelease
	byGenre                                         map[string][]*browseRelease
	representatives                                 []string
	genreReleases                                   map[string][]string
	allTracks                                       []string
	genres                                          []GenreCount
}

// 在同一个目录快照内构建代表版本、排序键和流派计数，供同步翻页和随机歌曲复用。
func (s *Store) browseLibrary(ctx context.Context) (*browseLibrary, error) {
	var rev int64
	if err := s.database.QueryRowContext(ctx, "SELECT catalog FROM catalog_read_versions WHERE id").Scan(&rev); err != nil {
		return nil, err
	}
	cache := s.browseCache
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.library != nil && cache.revision == rev {
		return cache.library, nil
	}
	rows, err := s.database.QueryContext(ctx, "WITH "+browseReleases+`
 SELECT r.id,r.group_id,coalesce(a.list_sort_key,catalog_list_sort_key(r.artist)),
 r.year,r.added_at,to_json(r.genres),n.tracks FROM representatives r
 LEFT JOIN LATERAL (SELECT p.list_sort_key FROM artist_effective_credits c JOIN artist_profiles p ON p.artist_id=c.artist_id
 WHERE c.release_id=r.id AND c.role IN ('album_artist','release_artist') AND `+releasesql.ArtistRefsReady+`
 ORDER BY (c.role='album_artist') DESC,c.position,c.artist_id LIMIT 1) a ON true
 CROSS JOIN LATERAL (SELECT to_json(array_agg(t.id ORDER BY t.id)) tracks FROM media m JOIN tracks t ON t.medium_id=m.id AND t.source_status='present' WHERE m.release_id=r.id) n
 ORDER BY catalog_list_sort_key(r.title) COLLATE "C",r.group_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lib := &browseLibrary{genres: []GenreCount{}, byGenre: make(map[string][]*browseRelease), genreReleases: make(map[string][]string)}
	counts := map[string]GenreCount{}
	for rows.Next() {
		var r browseRelease
		var raw []byte
		var tracks []byte
		if err := rows.Scan(&r.id, &r.group, &r.artistKey, &r.year, &r.added, &raw, &tracks); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &r.genres); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(tracks, &r.tracks); err != nil {
			return nil, err
		}
		lib.albums = append(lib.albums, &r)
		lib.representatives = append(lib.representatives, r.id)
		lib.allTracks = append(lib.allTracks, r.tracks...)
		if r.year != nil {
			lib.ascendingYear = append(lib.ascendingYear, &r)
		}
		seen := map[string]bool{}
		for _, g := range r.genres {
			if seen[g] {
				continue
			}
			seen[g] = true
			lib.byGenre[g] = append(lib.byGenre[g], &r)
			lib.genreReleases[g] = append(lib.genreReleases[g], r.id)
			count := counts[g]
			count.Name = g
			count.AlbumCount++
			count.SongCount += int64(len(r.tracks))
			counts[g] = count
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 同一年份、同一艺人的发行沿用数据库返回的标题和组 ID 顺序。
	lib.newest = slices.Clone(lib.albums)
	slices.SortFunc(lib.newest, func(a, b *browseRelease) int {
		return cmp.Or(b.added.Compare(a.added), cmp.Compare(b.group, a.group))
	})
	lib.byArtist = slices.Clone(lib.albums)
	slices.SortStableFunc(lib.byArtist, func(a, b *browseRelease) int { return cmp.Compare(a.artistKey, b.artistKey) })
	lib.descendingYear = slices.Clone(lib.ascendingYear)
	slices.SortStableFunc(lib.ascendingYear, func(a, b *browseRelease) int { return cmp.Compare(*a.year, *b.year) })
	slices.SortStableFunc(lib.descendingYear, func(a, b *browseRelease) int { return cmp.Compare(*b.year, *a.year) })
	// 流派顺序由数据库当前排序规则下的 lower 决定。
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	names, err = s.artistIDs(ctx, `SELECT g FROM unnest($1::text[]) g ORDER BY lower(g) COLLATE "C",g COLLATE "C"`, names)
	if err != nil {
		return nil, err
	}
	for _, g := range names {
		lib.genres = append(lib.genres, counts[g])
	}
	if cache.revision <= rev {
		cache.revision, cache.library = rev, lib
	}
	return lib, nil
}

func (lib *browseLibrary) albumPage(p BrowseAlbumParams) ([]string, error) {
	albums := lib.albums
	switch p.Sort {
	case "", BrowseAlbumSortTitle:
	case BrowseAlbumSortGenre:
		albums = lib.byGenre[p.Genre]
	case BrowseAlbumSortRandom:
		order := samplePositions(len(albums), p.Offset, p.Limit, p.Seed)
		ids := make([]string, len(order))
		for i, at := range order {
			ids[i] = albums[at].group
		}
		return ids, nil
	case BrowseAlbumSortNewest:
		albums = lib.newest
	case BrowseAlbumSortArtist:
		albums = lib.byArtist
	case BrowseAlbumSortYear:
		if p.FromYear == nil || p.ToYear == nil {
			return nil, fmt.Errorf("missing album year range")
		}
		from, to := *p.FromYear, *p.ToYear
		albums = lib.ascendingYear
		if from > to {
			albums = lib.descendingYear
			start := sort.Search(len(albums), func(i int) bool { return *albums[i].year <= from })
			end := sort.Search(len(albums), func(i int) bool { return *albums[i].year < to })
			albums = albums[start:end]
		} else {
			start := sort.Search(len(albums), func(i int) bool { return *albums[i].year >= from })
			end := sort.Search(len(albums), func(i int) bool { return *albums[i].year > to })
			albums = albums[start:end]
		}
	default:
		return nil, fmt.Errorf("unsupported album sort")
	}
	albums = albums[min(len(albums), p.Offset):]
	albums = albums[:min(len(albums), p.Limit)]
	ids := make([]string, len(albums))
	for i, r := range albums {
		ids[i] = r.group
	}
	return ids, nil
}

// 局部洗牌只保存已交换的位置。相同种子和候选集有稳定顺序，各位置等概率且不重复。
func samplePositions(total, offset, limit int, seed int64) []int {
	offset = min(offset, total)
	limit = min(limit, total-offset)
	if limit == 0 {
		return nil
	}
	rng := rand.New(rand.NewPCG(uint64(seed), uint64(seed)^0x9e3779b97f4a7c15))
	swaps := map[int]int{}
	at := func(i int) int {
		if v, ok := swaps[i]; ok {
			return v
		}
		return i
	}
	result := make([]int, 0, limit)
	for i := 0; i < offset+limit; i++ {
		j := i + rng.IntN(total-i)
		chosen := at(j)
		swaps[j] = at(i)
		delete(swaps, i)
		if i >= offset {
			result = append(result, chosen)
		}
	}
	return result
}

func (lib *browseLibrary) randomTracks(p RandomTrackParams) []string {
	if p.Genre == "" && p.FromYear == nil && p.ToYear == nil {
		positions := samplePositions(len(lib.allTracks), 0, p.Limit, p.Seed)
		ids := make([]string, len(positions))
		for i, at := range positions {
			ids[i] = lib.allTracks[at]
		}
		return ids
	}
	albums := lib.albums
	if p.Genre != "" {
		albums = lib.byGenre[p.Genre]
	}
	var groups [][]string
	var ends []int
	total := 0
	for _, r := range albums {
		if p.FromYear != nil && (r.year == nil || *r.year < *p.FromYear) || p.ToYear != nil && (r.year == nil || *r.year > *p.ToYear) {
			continue
		}
		total += len(r.tracks)
		groups = append(groups, r.tracks)
		ends = append(ends, total)
	}
	positions := samplePositions(total, 0, p.Limit, p.Seed)
	ids := make([]string, len(positions))
	for i, at := range positions {
		group := sort.SearchInts(ends, at+1)
		start := ends[group] - len(groups[group])
		ids[i] = groups[group][at-start]
	}
	return ids
}
