package program

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type descriptionProviders struct {
	active    map[string]bool
	queries   []descriptionQuery
	digest    string
	hasPlugin bool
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
	var plugins [][2]string
	for _, s := range settings {
		if s.ID == "musicbrainz" || s.ID == "wikidata" || slices.Contains(order, s.ID) {
			active[s.ID] = s.Active
			if s.Active && strings.HasPrefix(s.ID, "plugin:") {
				plugins = append(plugins, [2]string{s.ID, s.PluginHash})
			}
		}
	}
	var changed sql.NullTime
	err = w.db.QueryRowContext(ctx, `SELECT GREATEST(
 (SELECT max(updated_at) FROM curation_source_keys WHERE source=ANY($1::text[])),
 (SELECT max(updated_at) FROM curation_source_settings WHERE source=ANY($1::text[]) AND source LIKE 'plugin:%' AND enabled))`, order).Scan(&changed)
	defaults := slices.Equal(order, w.sources.DefaultOrder(sources.ReleaseDescriptionLookup))
	input := []any{order, active, changed}
	if len(plugins) > 0 {
		input = append(input, plugins, defaults)
	}
	return descriptionProviders{active: active, queries: descriptionQueries(order, defaults), digest: digest(input), hasPlugin: len(plugins) > 0}, err
}

// 只有插件会使用具体发行的 MBID 和可用于查找的名字。
func (p descriptionProviders) forRelease(e catalog.CurationEvidence) string {
	if !p.hasPlugin {
		return p.digest
	}
	return digest([]any{p.digest, e.ExternalID, e.Authenticity["title"], e.SelectedArtistAuth()})
}

func descriptionDigest(e catalog.CurationEvidence) string {
	return digest([]any{e.ExternalGroupID, textnorm.Text(e.Title), textnorm.Text(e.AlbumArtist), textnorm.Text(e.Artist), e.Description, e.PluginAlbums, mediaMarkers(e, "release", e.ID, "album_description"), e.DescriptionProviders})
}

func (w *Worker) descriptionLinks(ctx context.Context, group string, p descriptionProviders, failures *mediaFailures) (sources.ReleaseLinks, error) {
	links := sources.ReleaseLinks{ReleaseGroupMBID: group}
	if group == "" || !p.active["wikipedia"] {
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

func pluginDescriptionLinks(e catalog.CurationEvidence, provider string) sources.ReleaseLinks {
	album := &sources.PluginAlbum{
		Title:    e.Authenticity["title"].SearchValue(e.Title),
		Artist:   e.SelectedArtistAuth().SearchValue(albumArtist(e)),
		SameText: sameText,
	}
	for _, a := range e.PluginAlbums {
		if a.Source == provider {
			album.AlbumID = a.AlbumID
			break
		}
	}
	return sources.ReleaseLinks{ReleaseGroupMBID: e.ExternalGroupID, ReleaseMBID: e.ExternalID, Plugin: album}
}

func releaseDescriptionRanks(d catalog.DescriptionEvidence) descriptionRanks {
	return descriptionRanks{"zh": d["zh"].Rank(), "en": d["en"].Rank()}
}

func (w *Worker) applyDescription(ctx context.Context, u *unit, e catalog.CurationEvidence, p descriptionProviders) (string, error) {
	ranks := releaseDescriptionRanks(e.Description)
	if ranks.lowest() >= catalog.ArtistMediaLicensedRank {
		return "done", nil
	}
	failures := newDescriptionFailures()
	var linkFailures mediaFailures
	links, err := w.descriptionLinks(ctx, e.ExternalGroupID, p, &linkFailures)
	if err != nil {
		return "", err
	}
	matched := make(map[string]bool, 2)
	for _, q := range p.queries {
		provider := q.source
		if matched[q.lang] || !p.active[provider] || catalog.MediaRank(provider) <= ranks[q.lang] {
			continue
		}
		target := links
		plugin := strings.HasPrefix(provider, "plugin:")
		if plugin {
			target = pluginDescriptionLinks(e, provider)
			if e.ExternalGroupID == "" && (target.Plugin.Title == "" || target.Plugin.Artist == "") {
				continue
			}
		} else if e.ExternalGroupID == "" {
			continue
		}
		u.provider = provider
		d, err := w.sources.ReleaseDescription(ctx, provider, target, q.lang)
		if err != nil {
			if plugin && (errors.Is(err, sources.ErrInvalidResponse) || errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil) {
				*failures[q.lang] = append(*failures[q.lang], mediaFailure{catalog.MediaRank(provider), err})
				continue
			}
			if err := failures[q.lang].record(ctx, provider, catalog.MediaRank(provider), err); err != nil {
				return "", err
			}
			continue
		}
		var result curation.ExternalApplied
		err = u.write(ctx, mediaStep("description", provider, q.lang, d.ID), func(batch, key string) error {
			var err error
			result, err = w.writer.ApplyReleaseDescription(ctx, curation.ReleaseDescriptionRequest{ReleaseID: e.ID, ReleaseGroupMBID: e.ExternalGroupID, Description: d, BatchID: batch, Key: key})
			return err
		})
		if err != nil {
			return "", err
		}
		if result.Skipped == "stale" {
			return "", errReleaseChanged
		}
		if mediaHit(result) {
			matched[q.lang] = true
			ranks[q.lang] = catalog.MediaRank(provider)
		}
	}
	if failures.retry(ranks) != nil || linkFailures.retryAbove(ranks.lowest()) != nil {
		return "try_later", nil
	}
	return "done", nil
}
