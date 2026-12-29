package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// 汇总索引只返回对象键和时间，详情按键读取，继续采用队列自身的投影。
const InboxIssueCountsSQL = `WITH ` + visibleIssueCountsCTE + ` SELECT * FROM issue_counts WHERE open_all>0`
const InboxClaimIndexSQL = `SELECT releases.id,` + claimLastSeen + ` AS at FROM ` + releasesql.ReleaseSource + ` WHERE ` + releaseClaimablePredicate

// InboxArtistIndexSQL 列出各类艺人候选的键（种类:编号）与时间，每个键一行。
var InboxArtistIndexSQL = "SELECT * FROM (" + artistIndexSQL + ") published WHERE " + releasesql.ArtistRefsReady

var artistIndexSQL = `SELECT 'open' AS view,'name:'||first_artist||':'||second_artist AS key,at FROM (
 ` + artistCandidatesGroupedSQL + ` SELECT v.first_artist,v.second_artist,` + nameObservedAt + ` AS at` + nameObservedSource + ` GROUP BY v.first_artist,v.second_artist) names
 UNION ALL SELECT 'done','name:'||first_artist||':'||second_artist,at FROM (
 ` + ignoredArtistCandidatesGroupedSQL + ` SELECT first_artist,second_artist,max(ignored_at) AS at FROM grouped GROUP BY first_artist,second_artist) names
 UNION ALL SELECT 'open','same_external:'||external_id,at FROM (
 ` + sameExternalPairsSQL + ` SELECT p.external_id,` + sameExternalAt + ` AS at FROM (SELECT DISTINCT external_id FROM pairs) p) ext
 UNION ALL SELECT 'open','identity:'||key,at FROM (
 ` + identityCandidatesSQL + ` SELECT ` + identityKeySQL + ` AS key,c.occurred_at AS at FROM candidates c) identity_rows`

func candidateWindow(from, order string, page, size int) (string, []any) {
	return "SELECT * FROM " + from + " ORDER BY " + order + " LIMIT $1 OFFSET $2", []any{size, (page - 1) * size}
}

// candidatePlace 是一个候选在收件箱里的编号与时间，时间保持数据库给出的 JSON 写法。
type candidatePlace struct {
	key string
	at  []byte
}

// InboxArtist 是收件箱里的一个艺人候选。HandledBy 是处理者，只有已忽略的候选才有。
type InboxArtist struct {
	At        json.RawMessage
	HandledBy json.RawMessage
	Item      any
}

// ReadInboxArtists 按键（种类:编号）读取仍在列表中的候选，返回的映射以同样的键为准，不再属于列表的不返回。
// 同一个键有几个可操作的分块或艺人对时取时间最近的一项，同时间按原队列先后取首项。
func ReadInboxArtists(ctx context.Context, tx *sql.Tx, ignored bool, keys []string) (map[string]InboxArtist, error) {
	found := make(map[string]InboxArtist, len(keys))
	if len(keys) == 0 {
		return found, nil
	}
	if ready, err := artistgraph.Ready(ctx, tx); err != nil || !ready {
		return found, err
	}
	var first, second, externalIDs, identities []string
	for _, key := range keys {
		kind, id, _ := strings.Cut(key, ":")
		switch kind {
		case "name":
			a, b, _ := strings.Cut(id, ":")
			first, second = append(first, a), append(second, b)
		case "same_external":
			externalIDs = append(externalIDs, id)
		case "identity":
			_, id, _ = strings.Cut(id, ":")
			identities = append(identities, id)
		}
	}
	if len(first) > 0 {
		list := nameCandidates(ignored)
		items, places, err := loadNameCandidates(ctx, tx, artistCandidatesForPairsSQL, list, `SELECT DISTINCT ON (g.first_artist,g.second_artist) * FROM grouped g
 WHERE (g.first_artist,g.second_artist) IN (SELECT * FROM unnest($1::uuid[],$2::uuid[])) ORDER BY g.first_artist,g.second_artist,`+list.order, first, second)
		if err != nil {
			return nil, err
		}
		for i, item := range items {
			var info struct{ By json.RawMessage }
			if ignored {
				if err := json.Unmarshal(item.Ignored, &info); err != nil {
					return nil, err
				}
			}
			found["name:"+places[i].key] = InboxArtist{At: places[i].at, HandledBy: info.By, Item: item}
		}
	}
	if len(externalIDs) > 0 {
		items, places, err := loadSameExternal(ctx, tx, sameExternalPairsForIDsSQL,
			`SELECT DISTINCT ON (external_id COLLATE "C") * FROM pairs ORDER BY `+sameExternalOrder, externalIDs)
		if err != nil {
			return nil, err
		}
		for i, item := range items {
			found["same_external:"+places[i].key] = InboxArtist{At: places[i].at, Item: item}
		}
	}
	if len(identities) > 0 {
		items, places, err := loadIdentityCandidates(ctx, tx, `SELECT * FROM candidates WHERE id=ANY($1::uuid[])`, identities)
		if err != nil {
			return nil, err
		}
		for i, item := range items {
			found["identity:"+places[i].key] = InboxArtist{At: places[i].at, Item: item}
		}
	}
	return found, nil
}

// InboxClaim 是收件箱里的一个认领项。
type InboxClaim struct {
	At    json.RawMessage
	Entry *ClaimEntry
}

// ReadInboxClaims 按发行 ID 读取仍然待认领的旧版本，已处理的不返回。
func (s *Store) ReadInboxClaims(ctx context.Context, ids []string) (map[string]InboxClaim, error) {
	found := make(map[string]InboxClaim, len(ids))
	if len(ids) == 0 {
		return found, nil
	}
	rows, err := s.database.QueryContext(ctx, `SELECT id::text,to_jsonb(at) FROM (`+InboxClaimIndexSQL+` AND releases.id=ANY($1::uuid[])) claims`, ids)
	if err != nil {
		return nil, fmt.Errorf("%w: inbox claims: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	current := []string{}
	for rows.Next() {
		var id string
		var claim InboxClaim
		if err := rows.Scan(&id, &claim.At); err != nil {
			return nil, err
		}
		current = append(current, id)
		found[id] = claim
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	entries, err := s.readClaimEntries(ctx, current)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		id := entries[i].Release.ID
		found[id] = InboxClaim{At: found[id].At, Entry: &entries[i]}
	}
	return found, nil
}
