package program

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func pluginFileIDs(e catalog.CurationEvidence, keys []string) []sources.FileIDQuery {
	counts := map[sources.FileIDQuery]int{}
	for _, t := range e.Tracks {
		for _, key := range keys {
			for _, value := range t.FileIDs[key] {
				counts[sources.FileIDQuery{Key: key, Value: value}]++
			}
		}
	}
	ids := slices.Collect(maps.Keys(counts))
	slices.SortFunc(ids, func(a, b sources.FileIDQuery) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a.Key, b.Key), cmp.Compare(a.Value, b.Value))
	})
	return ids[:min(3, len(ids))]
}

func (a *pluginAttempt) collectFileIDs(ctx context.Context, e catalog.CurationEvidence, ids []sources.FileIDQuery) (pluginEvidence, error) {
	proof := pluginEvidence{Route: "file_id"}
	a.cursor.Route = proof.Route
	// 按频次逐个尝试编号；首个通过结构核对的编号决定结果。
	for _, q := range ids {
		rows, err := pluginCall(ctx, a, "file_id_lookup", q, func() (sources.AlbumSearchResult, error) {
			return a.w.sources.LookupFileID(ctx, a.source.ID, q)
		})
		if err != nil {
			return proof, err
		}
		attempt := pluginEvidence{Route: proof.Route}
		seen := map[string]bool{}
		for _, item := range rows.Items {
			if seen[item.ExternalID] {
				continue
			}
			seen[item.ExternalID] = true
			album, err := a.readPluginAlbum(ctx, albumHeader(item))
			if err != nil {
				return proof, err
			}
			attempt.Albums = append(attempt.Albums, album)
			if len(attempt.Albums) == 3 {
				break
			}
		}
		if len(attempt.Albums) != 0 {
			if decidePlugin(e, a.source.ID, attempt).Status == "matched" {
				return attempt, nil
			}
			if len(proof.Albums) == 0 {
				proof = attempt
			}
		}
	}
	return proof, nil
}
