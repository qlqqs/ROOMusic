package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/platform/revisioncache"
)

// browseID 是 UUID 的 16 字节形式，字节顺序与数据库的 uuid 顺序相同。
type browseID [16]byte

func (id browseID) String() string {
	var text [36]byte
	hex.Encode(text[:8], id[:4])
	hex.Encode(text[9:13], id[4:6])
	hex.Encode(text[14:18], id[6:8])
	hex.Encode(text[19:23], id[8:10])
	hex.Encode(text[24:], id[10:])
	text[8], text[13], text[18], text[23] = '-', '-', '-', '-'
	return string(text[:])
}

func (id browseID) compare(other browseID) int { return slices.Compare(id[:], other[:]) }

// browseRelease 是一个专辑组的代表版本，在场曲目是 browseLibrary.tracks 里的一段。
type browseRelease struct {
	id, group  browseID
	added      int64 // 组内最早可见加入时间，Unix 微秒
	trackStart int32
	trackCount int32
	year       int32 // 0 表示没有年份
}

// browseLibrary 发布后只读。各排序视图存 releases 的下标，曲目 ID 全库只存一份。
type browseLibrary struct {
	releases []browseRelease // 按显示名的排序键、组 ID
	tracks   []browseID      // 按 releases 的顺序，发行内按曲目 ID

	byTitle, newest, byArtist     []int32
	ascendingYear, descendingYear []int32
	byWebTitle                    []int32 // 网页专辑页的标题顺序，排序键与 byTitle 不同
	byGenre                       map[string][]int32
	genres                        []GenreCount

	// syncOrder 是全库同步的曲目顺序，存 tracks 的下标，本代次首次用到时生成。
	syncOrder *revisioncache.Cache[[]int32]
}

// browseLibrary 返回当前的浏览缓存，写入期间可能落后。等待重建时不能占着数据库连接，要在打开请求快照之前调用。
func (s *Store) browseLibrary(ctx context.Context) (*browseLibrary, error) {
	latest, err := s.catalogRevision(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: catalog revision: %w", ErrQuery, err)
	}
	library, _, err := s.browse.library.Get(ctx, s.browse.lifecycle, latest, s.buildBrowseLibrary)
	return library, err
}

func (s *Store) catalogRevision(ctx context.Context) (int64, error) {
	var revision int64
	err := s.database.QueryRowContext(ctx, "SELECT catalog FROM catalog_read_versions WHERE id").Scan(&revision)
	return revision, err
}

func (s *Store) buildBrowseLibrary(ctx context.Context) (*browseLibrary, int64, error) {
	var revision int64
	library, err := browseRead(ctx, s, func(snapshot *Store) (*browseLibrary, error) {
		var err error
		if revision, err = snapshot.catalogRevision(ctx); err != nil {
			return nil, err
		}
		library, err := snapshot.readBrowseLibrary(ctx)
		if err != nil {
			return nil, err
		}
		if s.browse.syncUsed.Swap(false) {
			order, err := snapshot.readSyncOrder(ctx, library)
			if err != nil {
				return nil, err
			}
			library.syncOrder.Set(order, 0)
		}
		return library, nil
	})
	return library, revision, err
}

// 在同一个目录快照内读出代表版本、排序键和流派计数，供同步翻页、网页专辑页和随机歌曲复用。
func (s *Store) readBrowseLibrary(ctx context.Context) (*browseLibrary, error) {
	rows, err := s.database.QueryContext(ctx, "WITH "+browseReleases+`
 SELECT uuid_send(r.id),uuid_send(r.group_id),coalesce(a.list_sort_key,catalog_list_sort_key(r.artist)),
 catalog_list_sort_key(r.release_title),catalog_list_sort_key(r.release_artist),
 coalesce(r.year,0),r.added_at,to_json(r.genres),n.tracks FROM representatives r
 LEFT JOIN LATERAL (SELECT p.list_sort_key FROM artist_effective_credits c JOIN artist_profiles p ON p.artist_id=c.artist_id
 WHERE c.release_id=r.id AND c.role IN ('album_artist','release_artist') AND `+releasesql.ArtistRefsReady+`
 ORDER BY (c.role='album_artist') DESC,c.position,c.artist_id LIMIT 1) a ON true
 CROSS JOIN LATERAL (SELECT string_agg(uuid_send(t.id),''::bytea ORDER BY t.id) tracks FROM media m JOIN tracks t ON t.medium_id=m.id AND t.source_status='present' WHERE m.release_id=r.id) n
 ORDER BY catalog_list_sort_key(r.title) COLLATE "C",r.group_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lib := &browseLibrary{genres: []GenreCount{}, byGenre: make(map[string][]int32), syncOrder: newBrowseCache[[]int32]("sync_order")}
	// 排序键只在构建时使用，不进缓存。
	type sortKeys struct{ artist, webTitle, webArtist string }
	var keys []sortKeys
	counts := map[string]GenreCount{}
	for rows.Next() {
		var r browseRelease
		var key sortKeys
		var id, group, raw, tracks sql.RawBytes
		var added time.Time
		if err := rows.Scan(&id, &group, &key.artist, &key.webTitle, &key.webArtist, &r.year, &added, &raw, &tracks); err != nil {
			return nil, err
		}
		var genres []string
		if err := json.Unmarshal(raw, &genres); err != nil {
			return nil, err
		}
		r.id, r.group, r.added = browseID(id), browseID(group), added.UnixMicro()
		r.trackStart, r.trackCount = int32(len(lib.tracks)), int32(len(tracks)/len(browseID{}))
		for track := range slices.Chunk(tracks, len(browseID{})) {
			lib.tracks = append(lib.tracks, browseID(track))
		}
		at := int32(len(lib.releases))
		lib.releases = append(lib.releases, r)
		keys = append(keys, key)
		lib.byTitle = append(lib.byTitle, at)
		if r.year != 0 {
			lib.ascendingYear = append(lib.ascendingYear, at)
		}
		for i, g := range genres {
			if slices.Contains(genres[:i], g) {
				continue
			}
			lib.byGenre[g] = append(lib.byGenre[g], at)
			count := counts[g]
			count.Name = g
			count.AlbumCount++
			count.SongCount += int64(r.trackCount)
			counts[g] = count
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 逐个追加会留下富余容量；缓存长期驻留，按实际长度重新分配。
	lib.releases, lib.tracks = slices.Clone(lib.releases), slices.Clone(lib.tracks)
	// 同一年份、同一艺人的发行沿用数据库返回的标题和组 ID 顺序。
	lib.newest = lib.sorted(lib.byTitle, func(a, b int32) int {
		x, y := &lib.releases[a], &lib.releases[b]
		return cmp.Or(cmp.Compare(y.added, x.added), y.group.compare(x.group))
	})
	lib.byArtist = lib.sorted(lib.byTitle, func(a, b int32) int { return cmp.Compare(keys[a].artist, keys[b].artist) })
	lib.byWebTitle = lib.sorted(lib.byTitle, func(a, b int32) int {
		return cmp.Or(cmp.Compare(keys[a].webTitle, keys[b].webTitle), cmp.Compare(keys[a].webArtist, keys[b].webArtist),
			lib.releases[a].id.compare(lib.releases[b].id))
	})
	byYear := lib.ascendingYear
	lib.ascendingYear = lib.sorted(byYear, func(a, b int32) int { return cmp.Compare(lib.releases[a].year, lib.releases[b].year) })
	lib.descendingYear = lib.sorted(byYear, func(a, b int32) int { return cmp.Compare(lib.releases[b].year, lib.releases[a].year) })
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
	return lib, nil
}

func (lib *browseLibrary) sorted(positions []int32, compare func(a, b int32) int) []int32 {
	result := slices.Clone(positions)
	slices.SortStableFunc(result, compare)
	return result
}

// readSyncOrder 读出全库同步的曲目顺序：有搜索投影的按标题索引的顺序，其后接没有投影的按曲目 ID。
// 只收本代次的曲目，同一代次内各页前后一致。
func (s *Store) readSyncOrder(ctx context.Context, lib *browseLibrary) ([]int32, error) {
	releases := make(map[browseID]int32, len(lib.releases))
	for i := range lib.releases {
		releases[lib.releases[i].id] = int32(i)
	}
	order := make([]int32, 0, len(lib.tracks))
	for _, query := range []string{
		`SELECT uuid_send(m.release_id),uuid_send(t.id) FROM catalog_projection_subject_state s
 JOIN tracks t ON t.id=s.subject_id JOIN media m ON m.id=t.medium_id
 WHERE s.subject_kind='track' AND t.source_status='present'
 ORDER BY left(s.search_title,128) COLLATE "C",s.search_title COLLATE "C",s.subject_id`,
		`SELECT uuid_send(m.release_id),uuid_send(t.id) FROM tracks t JOIN media m ON m.id=t.medium_id
 WHERE t.source_status='present'
 AND NOT EXISTS (SELECT FROM catalog_projection_subject_state s WHERE s.subject_kind='track' AND s.subject_id=t.id)
 ORDER BY t.id`,
	} {
		rows, err := s.database.QueryContext(ctx, query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var release, track sql.RawBytes
			if err := rows.Scan(&release, &track); err != nil {
				return nil, err
			}
			at, ok := releases[browseID(release)]
			if !ok {
				continue
			}
			r := &lib.releases[at]
			if i, ok := slices.BinarySearchFunc(lib.tracksOf(r), browseID(track), browseID.compare); ok {
				order = append(order, r.trackStart+int32(i))
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return order, nil
}

func (lib *browseLibrary) tracksOf(r *browseRelease) []browseID {
	return lib.tracks[r.trackStart : r.trackStart+r.trackCount]
}

func pageOf[T any](items []T, page BrowsePage) []T {
	items = items[min(len(items), page.Offset):]
	return items[:min(len(items), page.Limit)]
}

func (lib *browseLibrary) groupIDs(positions []int32) []string {
	ids := make([]string, len(positions))
	for i, at := range positions {
		ids[i] = lib.releases[at].group.String()
	}
	return ids
}

func (lib *browseLibrary) albumPage(p BrowseAlbumParams) ([]string, error) {
	albums := lib.byTitle
	switch p.Sort {
	case "", BrowseAlbumSortTitle:
	case BrowseAlbumSortGenre:
		albums = lib.byGenre[p.Genre]
	case BrowseAlbumSortRandom:
		order := samplePositions(len(albums), p.Offset, p.Limit, p.Seed)
		ids := make([]string, len(order))
		for i, at := range order {
			ids[i] = lib.releases[at].group.String()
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
		year := func(i int) int { return int(lib.releases[albums[i]].year) }
		var start, end int
		if from > to {
			albums = lib.descendingYear
			start = sort.Search(len(albums), func(i int) bool { return year(i) <= from })
			end = sort.Search(len(albums), func(i int) bool { return year(i) < to })
		} else {
			start = sort.Search(len(albums), func(i int) bool { return year(i) >= from })
			end = sort.Search(len(albums), func(i int) bool { return year(i) > to })
		}
		albums = albums[start:end]
	default:
		return nil, fmt.Errorf("unsupported album sort")
	}
	return lib.groupIDs(pageOf(albums, p.BrowsePage)), nil
}

// webAlbumPage 是网页专辑页的一页组 ID，顺序与 releaseGroupOrder 相同。
func (lib *browseLibrary) webAlbumPage(order ReleaseGroupSort, page BrowsePage) []string {
	albums := lib.byWebTitle
	if order == ReleaseGroupSortAddedAtDesc {
		albums = lib.newest
	}
	return lib.groupIDs(pageOf(albums, page))
}

// genreTrackWindow 返回某流派按发行顺序展开曲目时，这一页覆盖的发行，以及页首在第一个发行内的偏移。
func (lib *browseLibrary) genreTrackWindow(genre string, page BrowsePage) (releases []string, offset int) {
	skip, need := page.Offset, page.Limit
	for _, at := range lib.byGenre[genre] {
		if need <= 0 {
			break
		}
		r := &lib.releases[at]
		count := int(r.trackCount)
		if len(releases) == 0 {
			if skip >= count {
				skip -= count
				continue
			}
			need += skip
		}
		releases = append(releases, r.id.String())
		need -= count
	}
	return releases, skip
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
		positions := samplePositions(len(lib.tracks), 0, p.Limit, p.Seed)
		ids := make([]string, len(positions))
		for i, at := range positions {
			ids[i] = lib.tracks[at].String()
		}
		return ids
	}
	albums := lib.byTitle
	if p.Genre != "" {
		albums = lib.byGenre[p.Genre]
	}
	var groups [][]browseID
	var ends []int
	total := 0
	for _, at := range albums {
		r := &lib.releases[at]
		if p.FromYear != nil && (r.year == 0 || int(r.year) < *p.FromYear) || p.ToYear != nil && (r.year == 0 || int(r.year) > *p.ToYear) {
			continue
		}
		tracks := lib.tracksOf(r)
		total += len(tracks)
		groups = append(groups, tracks)
		ends = append(ends, total)
	}
	positions := samplePositions(total, 0, p.Limit, p.Seed)
	ids := make([]string, len(positions))
	for i, at := range positions {
		group := sort.SearchInts(ends, at+1)
		start := ends[group] - len(groups[group])
		ids[i] = groups[group][at-start].String()
	}
	return ids
}
