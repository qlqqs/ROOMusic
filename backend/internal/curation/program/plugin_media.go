package program

import (
	"context"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func coverEchoMatches(q sources.CoverTarget, echo *sources.CoverEcho) bool {
	if echo == nil {
		return true
	}
	if q.AlbumID != "" && echo.AlbumID != "" {
		return echo.AlbumID == q.AlbumID
	}
	return sameText(q.Title, echo.Title) && sameText(q.Artist, echo.Artist)
}

func (w *Worker) snapshotArtwork(ctx context.Context, u *unit, e catalog.CurationEvidence, source string) (string, error) {
	for _, a := range e.PluginAlbums {
		if a.Source != source || a.CoverURL == "" {
			continue
		}
		id := sources.ImageURLID(a.CoverURL)
		suppressed, err := curation.ExternalIdentitySuppressed(ctx, w.db, "release", e.ID, "artwork", source, id)
		if err != nil {
			return "", err
		}
		if suppressed {
			return "done", nil
		}
		data, err := w.sources.PluginImage(ctx, source, a.CoverURL)
		if mediaMiss(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		return w.writeArtwork(ctx, u, e, curation.ArtworkRequest{ReleaseID: e.ID, Data: data, ExternalID: id, Source: curation.Source{Kind: "source", Provider: source, BasisText: summaryBasis(i18n.Tf("插件专辑 %s 的快照封面", "Cover from the snapshot of plugin album %s", a.AlbumID))}})
	}
	return "no_match", nil
}

func lookupPluginLyrics(ctx context.Context, finder sources.LyricsFinder, e catalog.CurationEvidence, t catalog.CurationTrack, source string) (lyricsChoice, string, error) {
	t = t.ForLyrics()
	q := sources.LyricsQuery{Title: t.EffectiveTitle, Artist: t.EffectiveArtist, DurationSeconds: t.DurationSeconds}
	if !e.TitlePlaceholder {
		q.Album = e.Title
	}
	for _, ref := range t.PluginLyrics {
		if ref.Source != source {
			continue
		}
		q.TrackID, q.LyricsID = ref.TrackID, ref.LyricsID
		item, err := finder.LyricsFor(ctx, q)
		if mediaMiss(err) {
			continue
		}
		if err != nil {
			return lyricsChoice{}, "", err
		}
		if choice, ok := checkedLyrics(t, item, ref.TrackID); ok {
			return choice, "done", nil
		}
	}
	return lyricsChoice{}, "no_match", nil
}
