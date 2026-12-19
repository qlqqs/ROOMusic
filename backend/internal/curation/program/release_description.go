package program

import (
	"context"
	"database/sql"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type descriptionProviders struct {
	active  map[string]bool
	queries []descriptionQuery
	digest  string
}

func (w *Worker) descriptionProviders(ctx context.Context) (descriptionProviders, error) {
	order, err := w.sources.Order(ctx, sources.ReleaseDescriptionLookup)
	if err != nil {
		return descriptionProviders{}, err
	}
	settings, err := w.sources.List(ctx)
	if err != nil {
		return descriptionProviders{}, err
	}
	active := map[string]bool{}
	for _, s := range settings {
		if s.ID == "musicbrainz" || s.ID == "wikidata" || slices.Contains(order, s.ID) {
			active[s.ID] = s.Active
		}
	}
	var changed sql.NullTime
	err = w.db.QueryRowContext(ctx, "SELECT max(updated_at) FROM curation_source_keys WHERE source=ANY($1::text[])", order).Scan(&changed)
	defaults := slices.Equal(order, w.sources.DefaultOrder(sources.ReleaseDescriptionLookup))
	return descriptionProviders{active, descriptionQueries(order, defaults), digest([]any{order, active, changed})}, err
}

func descriptionDigest(e catalog.CurationEvidence) string {
	return digest([]any{e.ExternalGroupID, textnorm.Text(e.Title), textnorm.Text(e.AlbumArtist), textnorm.Text(e.Artist), e.Description.Rank(), e.Description, e.PluginAlbums, mediaMarkers(e, "release", e.ID, "album_description"), e.DescriptionProviders})
}

func (w *Worker) descriptionLinks(ctx context.Context, group string, p descriptionProviders, failures *mediaFailures) (sources.ReleaseLinks, error) {
	links := sources.ReleaseLinks{ReleaseGroupMBID: group}
	if !p.active["wikipedia"] {
		return links, nil
	}
	for _, id := range []string{"musicbrainz", "wikidata"} {
		if !p.active[id] {
			if id == "wikidata" && links.WikidataID != "" {
				return sources.ReleaseLinks{ReleaseGroupMBID: group}, nil
			}
			continue
		}
		found, err := w.sources.ReleaseLinks(ctx, id, links)
		if err == nil {
			links = found
			continue
		}
		if err := failures.record(ctx, id, catalog.MediaRank("wikipedia"), err); err != nil {
			return links, err
		}
		// MB 已给出 Q 号时，必须先通过该条目的 P436 复核。
		if id == "wikidata" && links.WikidataID != "" {
			links = sources.ReleaseLinks{ReleaseGroupMBID: group}
		}
	}
	return links, nil
}

func (w *Worker) applyDescription(ctx context.Context, u *unit, e catalog.CurationEvidence, p descriptionProviders) (string, error) {
	if e.ExternalGroupID == "" || e.Description.Rank() >= catalog.ArtistMediaLicensedRank {
		return "done", nil
	}
	var failures mediaFailures
	links, err := w.descriptionLinks(ctx, e.ExternalGroupID, p, &failures)
	if err != nil {
		return "", err
	}
	for _, q := range p.queries {
		provider := q.source
		if !p.active[provider] || catalog.MediaRank(provider) <= e.Description.Rank() {
			continue
		}
		u.provider = provider
		d, err := w.sources.ReleaseDescription(ctx, provider, links, q.lang)
		if err != nil {
			if err := failures.record(ctx, provider, catalog.MediaRank(provider), err); err != nil {
				return "", err
			}
			continue
		}
		var result curation.ExternalApplied
		err = u.write(ctx, "description/"+provider+"/"+d.ID, func(batch, key string) error {
			var err error
			result, err = w.writer.ApplyReleaseDescription(ctx, curation.ReleaseDescriptionRequest{ReleaseID: e.ID, ReleaseGroupMBID: e.ExternalGroupID, Description: d, BatchID: batch, Key: key})
			return err
		})
		if err != nil {
			return "", err
		}
		switch result.Skipped {
		case "stale":
			return "", errReleaseChanged
		case "suppressed":
			continue
		default:
			return "done", nil
		}
	}
	if retry := failures.retryAbove(e.Description.Rank()); retry != nil {
		return "try_later", nil
	}
	return "done", nil
}
