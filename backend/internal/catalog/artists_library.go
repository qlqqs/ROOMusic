package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// artistRoles 的下标是 artistEntry.roles 的位。
var artistRoles = [...]string{"release_artist", "album_artist", "track_artist", "lyricist", "composer", "arranger", "conductor", "performer", "producer"}

// artistEntry 是一位至少有一首在场曲目的艺人，计数为全部角色去重后的在场参与。
type artistEntry struct {
	id             browseID
	albums, tracks int32
	roles          uint16
	initial        uint8 // artistInitialRank
}

// artistLibrary 是全部在场艺人的计数与列表顺序，发布后只读，各顺序存 entries 的下标。
// 只含 catalog 修订号覆盖的内容；重定向记在 artist_overrides，由请求在自己的快照里判断。
type artistLibrary struct {
	entries  []artistEntry
	byName   []int32 // 首字母分组、列表排序键、艺人 ID
	byAlbums []int32 // 专辑数降序、列表排序键、艺人 ID
	byID     []int32
}

// artistLibrary 返回当前的艺人缓存和它的 catalog 修订号，写入期间可能落后；艺人投影重建中返回 ErrArtistCatalogPreparing。
// 等待重建时不能占着数据库连接，要在打开请求快照之前调用。
func (s *Store) artistLibrary(ctx context.Context) (*artistLibrary, int64, error) {
	if err := s.requireArtistsReady(ctx); err != nil {
		return nil, 0, err
	}
	latest, err := s.catalogRevision(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: catalog revision: %w", ErrQuery, err)
	}
	return s.browse.artistLibrary.Get(ctx, s.browse.lifecycle, latest, s.buildArtistLibrary)
}

// artistCounts 供只补计数的读取使用。艺人投影重建中，或首次构建超过等待上限时返回空缓存，页内艺人改为现算。
func (s *Store) artistCounts(ctx context.Context) (*artistLibrary, error) {
	wait, cancel := context.WithTimeout(ctx, browseRefreshWait)
	defer cancel()
	library, _, err := s.artistLibrary(wait)
	if errors.Is(err, ErrArtistCatalogPreparing) || errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return &artistLibrary{}, nil
	}
	return library, err
}

func (s *Store) buildArtistLibrary(ctx context.Context) (*artistLibrary, int64, error) {
	var revision int64
	library, err := artistSnapshot(ctx, s, func(snapshot *Store) (*artistLibrary, error) {
		var err error
		if revision, err = snapshot.catalogRevision(ctx); err != nil {
			return nil, err
		}
		return snapshot.readArtistLibrary(ctx)
	})
	return library, revision, err
}

func (s *Store) readArtistLibrary(ctx context.Context) (*artistLibrary, error) {
	rows, err := s.database.QueryContext(ctx, `WITH `+artistCountsCTE("SELECT artist_id FROM artist_profiles")+`
 SELECT uuid_send(p.artist_id),p.initial_group,c.albums,c.tracks FROM counts c JOIN artist_profiles p ON p.artist_id=c.artist_id
 ORDER BY p.list_sort_key COLLATE "C",p.artist_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lib := &artistLibrary{}
	for rows.Next() {
		var entry artistEntry
		var id sql.RawBytes
		var initial string
		if err := rows.Scan(&id, &initial, &entry.albums, &entry.tracks); err != nil {
			return nil, err
		}
		var ok bool
		if entry.initial, ok = artistInitialRank(initial); !ok {
			return nil, fmt.Errorf("%w: invalid artist initial group", ErrQuery)
		}
		entry.id = browseID(id)
		lib.byName = append(lib.byName, int32(len(lib.entries)))
		lib.entries = append(lib.entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 逐个追加会留下富余容量；缓存长期驻留，按实际长度重新分配。各顺序的并列项沿用数据库返回的排序键和 ID 顺序。
	lib.entries = slices.Clone(lib.entries)
	order := lib.byName
	lib.byName = lib.sorted(order, func(a, b *artistEntry) int { return cmp.Compare(a.initial, b.initial) })
	lib.byAlbums = lib.sorted(order, func(a, b *artistEntry) int { return cmp.Compare(b.albums, a.albums) })
	lib.byID = lib.sorted(order, func(a, b *artistEntry) int { return a.id.compare(b.id) })
	return lib, s.readArtistRoles(ctx, lib)
}

func (s *Store) readArtistRoles(ctx context.Context, lib *artistLibrary) error {
	rows, err := s.database.QueryContext(ctx, `SELECT uuid_send(e.artist_id),e.role FROM artist_effective_credits e
 JOIN tracks t ON t.id=e.track_id WHERE t.source_status='present'
 UNION
 SELECT uuid_send(e.artist_id),e.role FROM artist_effective_credits e WHERE e.release_id IN (`+VisibleReleaseIDsSQL+`)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id sql.RawBytes
		var role string
		if err := rows.Scan(&id, &role); err != nil {
			return err
		}
		if at, ok := lib.find(browseID(id)); ok {
			lib.entries[at].roles |= artistRoleMask(role)
		}
	}
	return rows.Err()
}

func (lib *artistLibrary) sorted(positions []int32, compare func(a, b *artistEntry) int) []int32 {
	result := slices.Clone(positions)
	slices.SortStableFunc(result, func(a, b int32) int { return compare(&lib.entries[a], &lib.entries[b]) })
	return result
}

func (lib *artistLibrary) find(id browseID) (int32, bool) {
	i, ok := slices.BinarySearchFunc(lib.byID, id, func(at int32, id browseID) int { return lib.entries[at].id.compare(id) })
	if !ok {
		return 0, false
	}
	return lib.byID[i], true
}

func artistRoleMask(role string) uint16 {
	if at := slices.Index(artistRoles[:], role); at >= 0 {
		return 1 << at
	}
	return 0
}

// artistInitialRank 是首字母分组在列表里的次序：A–Z、假名、其他。
func artistInitialRank(group string) (uint8, bool) {
	switch {
	case group == "kana":
		return 'Z' - 'A' + 1, true
	case group == "#":
		return 'Z' - 'A' + 2, true
	case len(group) == 1 && group[0] >= 'A' && group[0] <= 'Z':
		return group[0] - 'A', true
	}
	return 0, false
}

// artistPage 从缓存里取一页艺人 ID 和总数，只有名字筛选与重定向在本快照里现查。
func (s *Store) artistPage(ctx context.Context, lib *artistLibrary, params ArtistListParams, page BrowsePage) ([]string, int64, error) {
	redirected, err := s.artistPositions(ctx, lib, `SELECT uuid_send(artist_id) FROM artist_overrides WHERE redirect_artist_id IS NOT NULL`)
	if err != nil {
		return nil, 0, err
	}
	matched, err := s.artistsNamed(ctx, lib, params.Query)
	if err != nil {
		return nil, 0, err
	}
	initial, _ := artistInitialRank(params.Initial)
	roles := artistRoleMask(params.Role)
	if params.Role == "album_artist" {
		// 专辑没有单独的专辑艺人时以发行艺人为准，两种署名都算专辑艺人。
		roles |= artistRoleMask("release_artist")
	}
	order := lib.byName
	if params.Sort == "album_count" {
		order = lib.byAlbums
	}
	ids := []string{}
	var total int64
	for _, at := range order {
		entry := &lib.entries[at]
		if redirected[at] || matched != nil && !matched[at] || params.Initial != "" && entry.initial != initial || params.Role != "" && entry.roles&roles == 0 {
			continue
		}
		if total >= int64(page.Offset) && len(ids) < page.Limit {
			ids = append(ids, entry.id.String())
		}
		total++
	}
	return ids, total, nil
}

// artistsNamed 标出名字包含 query 的艺人，没有筛选词时返回 nil。有效主名和全部别名都在搜索名表里，不必另查艺人资料。
func (s *Store) artistsNamed(ctx context.Context, lib *artistLibrary, query string) ([]bool, error) {
	if err := textnorm.LoadEmbedded(); err != nil {
		return nil, err
	}
	key := textnorm.SearchText(query)
	if key == "" {
		return nil, nil
	}
	var trigram bool
	if err := s.database.QueryRowContext(ctx, `SELECT $1::text ~ '[[:alnum:]]{3}'`, key).Scan(&trigram); err != nil {
		return nil, err
	}
	name := searchParam{first: 1, text: key, trigram: trigram}.branch("n", "normalized_value", "short_grams", "$1::text<>''", false)
	return s.artistPositions(ctx, lib, `SELECT DISTINCT uuid_send(n.artist_id) FROM artist_search_names n WHERE `+name.match(-1), searchKeyArgs(key)...)
}

// artistPositions 按 entries 的下标标出查询返回的艺人，缓存之外的略去。
func (s *Store) artistPositions(ctx context.Context, lib *artistLibrary, query string, args ...any) ([]bool, error) {
	rows, err := s.database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	marked := make([]bool, len(lib.entries))
	for rows.Next() {
		var id sql.RawBytes
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if at, ok := lib.find(browseID(id)); ok {
			marked[at] = true
		}
	}
	return marked, rows.Err()
}

// countedArtistSummaries 读出页内摘要，计数取自缓存；缓存里还没有的艺人在同一条语句里现算。
func (s *Store) countedArtistSummaries(ctx context.Context, ids []string, lib *artistLibrary) (map[string]ArtistSummary, error) {
	cached := make(map[string]*artistEntry, len(ids))
	uncached := []string{}
	for _, id := range ids {
		var key browseID
		if _, err := hex.Decode(key[:], []byte(strings.ReplaceAll(id, "-", ""))); err != nil {
			return nil, fmt.Errorf("%w: invalid artist id: %w", ErrQuery, err)
		}
		if at, ok := lib.find(key); ok {
			cached[id] = &lib.entries[at]
		} else {
			uncached = append(uncached, id)
		}
	}
	summaries, err := s.loadArtistSummaries(ctx, ids, uncached)
	if err != nil {
		return nil, err
	}
	for id, entry := range cached {
		item := summaries[id]
		item.AlbumCount, item.TrackCount = int64(entry.albums), int64(entry.tracks)
		summaries[id] = item
	}
	return summaries, nil
}

// presentArtists 按次序返回摘要，略去缓存之后已没有在场曲目的艺人。
func (s *Store) presentArtists(ctx context.Context, ids []string, lib *artistLibrary) ([]ArtistSummary, error) {
	summaries, err := s.countedArtistSummaries(ctx, ids, lib)
	if err != nil {
		return nil, err
	}
	items := make([]ArtistSummary, 0, len(ids))
	for _, id := range ids {
		if item := summaries[id]; item.Available {
			items = append(items, item)
		}
	}
	return items, nil
}
