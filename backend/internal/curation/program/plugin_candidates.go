package program

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func (m *ModelMatcher) PluginCandidates(ctx context.Context, id, source, title, artist, actor string) (curation.PluginCandidates, error) {
	var out curation.PluginCandidates
	if !uuid.Valid(id) {
		return out, operations.Invalid("invalid_input", i18n.T("发行编号无效。", "The release ID is invalid."))
	}
	id = strings.ToLower(id)
	summaries, err := catalog.NewStore(m.db).LoadReleaseSummaries(ctx, []string{id})
	if err != nil {
		return out, err
	}
	local, ok := summaries[id]
	if !ok {
		return out, operations.NotFound("not_found", i18n.T("发行不存在或不可见。", "The release is missing or unavailable."))
	}
	ctx = curation.WithManualSourceActor(ctx, actor)
	finder, plugin, err := m.sources.PluginAlbumFinder(ctx, source, sources.AlbumSearch)
	if err != nil {
		return out, err
	}
	albumArtist := local.Artist
	if local.AlbumArtist != nil {
		albumArtist = cmp.Or(*local.AlbumArtist, albumArtist)
	}
	out = curation.PluginCandidates{Source: source, ReleaseID: id, Title: cmp.Or(strings.TrimSpace(title), local.AlbumTitle, local.Title), Artist: cmp.Or(strings.TrimSpace(artist), albumArtist), LocalDiscCount: local.MediumCount, LocalTrackCount: local.TrackCount, Items: []curation.PluginCandidate{}}
	rows, err := finder.SearchAlbums(ctx, sources.AlbumQuery{Title: out.Title, Artist: out.Artist})
	if errors.Is(err, sources.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if len(rows.Items) == 0 {
		return out, nil
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	now := time.Now()
	for _, row := range rows.Items {
		header := albumHeader(row)
		item := curation.PluginCandidate{Title: row.Title, Artist: credits(header.Artists), ExternalID: row.ExternalID, SourceURL: row.SourceURL}
		if row.TotalTracks > 0 {
			item.TrackCount = &row.TotalTracks
		}
		if rel := row.Release; rel != nil {
			if rel.TotalDiscs > 0 {
				item.DiscCount = &rel.TotalDiscs
			} else if rel.MediaComplete != nil && *rel.MediaComplete {
				n := len(rel.Media)
				item.DiscCount = &n
			}
		}
		out.Items = append(out.Items, item)
		// 按编号留存这次搜索的专辑字段，允许管理员覆盖搜索词后再选定。
		if _, err = storePluginSnapshot(ctx, tx, source, "album_candidate", row.ExternalID, plugin.PluginHash, header, now); err != nil {
			return out, err
		}
	}
	return out, tx.Commit()
}
