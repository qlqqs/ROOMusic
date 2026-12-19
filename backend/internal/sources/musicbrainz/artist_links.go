package musicbrainz

import (
	"context"
	"net/url"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/sources"
)

func (c *Client) ArtistLinks(ctx context.Context, links sources.ArtistLinks) (sources.ArtistLinks, error) {
	entity, err := c.artistEntity(ctx, links.MBID)
	if err != nil {
		return links, err
	}
	found := urlRelLinks(entity.Relations, sources.ReleaseLinks{WikidataID: links.WikidataID, WikipediaZH: links.WikipediaZH, WikipediaEN: links.WikipediaEN})
	links.WikidataID, links.WikipediaZH, links.WikipediaEN = found.WikidataID, found.WikipediaZH, found.WikipediaEN
	return links, nil
}

func (c *Client) ReleaseLinks(ctx context.Context, links sources.ReleaseLinks) (sources.ReleaseLinks, error) {
	entity, err := c.Lookup(ctx, "release-group", links.ReleaseGroupMBID, []string{"url-rels"})
	if err != nil {
		return links, err
	}
	if !strings.EqualFold(entity.ID, links.ReleaseGroupMBID) {
		return links, sources.ErrNotFound
	}
	return urlRelLinks(entity.Relations, links), nil
}

func urlRelLinks(rels []Relation, links sources.ReleaseLinks) sources.ReleaseLinks {
	for _, rel := range rels {
		u, err := url.Parse(rel.URL.Resource)
		if err != nil {
			continue
		}
		title, ok := strings.CutPrefix(u.Path, "/wiki/")
		if !ok || title == "" {
			continue
		}
		switch strings.ToLower(u.Hostname()) {
		case "wikidata.org", "www.wikidata.org":
			if rel.Type == "wikidata" && sources.ValidWikidataID(title) {
				links.WikidataID = title
			}
		case "zh.wikipedia.org":
			if rel.Type == "wikipedia" {
				links.WikipediaZH = title
			}
		case "en.wikipedia.org":
			if rel.Type == "wikipedia" {
				links.WikipediaEN = title
			}
		}
	}
	return links
}
