package curation

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/sources"
)

func (s *Sources) WikidataArtist(ctx context.Context, id string) (sources.WikidataArtist, error) {
	r, ok := s.lookup("wikidata")
	if !ok || r.WikidataArtists == nil {
		return sources.WikidataArtist{}, sources.ErrUnavailable
	}
	ctx, err := (guardedFinders{r, s}).background(ctx)
	if err != nil {
		return sources.WikidataArtist{}, err
	}
	return r.WikidataArtists.ArtistByID(ctx, id)
}

type guardedArtistMedia struct{ guardedFinders }

func (s *Sources) ArtistLinkFinder(id string) (sources.ArtistLinkFinder, bool) {
	r, ok := s.lookup(id)
	if !ok || r.ArtistLinks == nil || !slices.Contains(r.Declaration.Capabilities, sources.ArtistLookup) {
		return nil, false
	}
	return guardedArtistMedia{guardedFinders{r, s}}, true
}

func (s *Sources) ArtistImageFinder(id string) (sources.ArtistImageFinder, bool) {
	r, ok := s.lookup(id)
	if !ok || r.ArtistImages == nil || !slices.Contains(r.Declaration.Capabilities, sources.ArtistImageLookup) {
		return nil, false
	}
	return guardedArtistMedia{guardedFinders{r, s}}, true
}

func (s *Sources) ArtistBioFinder(id string) (sources.ArtistBioFinder, bool) {
	r, ok := s.lookup(id)
	if !ok || r.ArtistBios == nil || !slices.Contains(r.Declaration.Capabilities, sources.ArtistBioLookup) {
		return nil, false
	}
	return guardedArtistMedia{guardedFinders{r, s}}, true
}

func (g guardedArtistMedia) ArtistLinks(ctx context.Context, links sources.ArtistLinks) (sources.ArtistLinks, error) {
	ctx, err := g.background(ctx)
	if err != nil {
		return links, err
	}
	return g.registration.ArtistLinks.ArtistLinks(ctx, links)
}

func (g guardedArtistMedia) ArtistImage(ctx context.Context, links sources.ArtistLinks) (sources.ArtistImage, error) {
	return withSourceKeys(ctx, g.guardedFinders, func(ctx context.Context) (sources.ArtistImage, error) {
		return g.registration.ArtistImages.ArtistImage(ctx, links)
	})
}

func (g guardedArtistMedia) ArtistBio(ctx context.Context, links sources.ArtistLinks, lang string) (sources.ArtistBio, error) {
	return withSourceKeys(ctx, g.guardedFinders, func(ctx context.Context) (sources.ArtistBio, error) {
		return g.registration.ArtistBios.ArtistBio(ctx, links, lang)
	})
}

func (s *Sources) ReleaseLinks(ctx context.Context, provider string, links sources.ReleaseLinks) (sources.ReleaseLinks, error) {
	r, ok := s.lookup(provider)
	if !ok || r.ReleaseLinks == nil {
		return links, sources.ErrNotFound
	}
	ctx, err := (guardedFinders{r, s}).background(ctx)
	if err != nil {
		return links, err
	}
	return r.ReleaseLinks.ReleaseLinks(ctx, links)
}

type referenceLinkFinder interface {
	ReferenceLinks(ctx context.Context, entity, id string) ([]map[string]string, error)
}

// DescriptionReferenceLinks 只补充本次题面的线索，来源关闭或查询失败不影响领取。
func (s *Sources) DescriptionReferenceLinks(ctx context.Context, p PendingItem) ([]map[string]string, error) {
	var evidence struct {
		ReleaseGroupMBID string             `json:"release_group_mbid"`
		KnownLinks       []externalIdentity `json:"known_links"`
	}
	if err := json.Unmarshal(p.Evidence, &evidence); err != nil {
		return nil, err
	}
	r, ok := s.lookup("musicbrainz")
	if !ok {
		return nil, nil
	}
	entity := "release-group"
	finder, _ := r.ReleaseLinks.(referenceLinkFinder)
	var ids []string
	if p.Kind == "artist_description" {
		entity = "artist"
		finder, _ = r.ArtistLinks.(referenceLinkFinder)
		for _, link := range evidence.KnownLinks {
			if link.Source == "musicbrainz" {
				ids = append(ids, link.ExternalID)
			}
		}
	} else if evidence.ReleaseGroupMBID != "" {
		ids = append(ids, evidence.ReleaseGroupMBID)
	}
	if finder == nil || len(ids) == 0 {
		return nil, nil
	}
	ctx, err := (guardedFinders{r, s}).background(ctx)
	if err != nil {
		return nil, nil
	}
	var links []map[string]string
	for _, id := range ids {
		found, err := finder.ReferenceLinks(ctx, entity, id)
		if err == nil {
			links = append(links, found...)
		}
	}
	return selectDescriptionLinks(links), nil
}

// 合并所有编号后再按类型选取，同一网址只保留优先级最高的关系。
func selectDescriptionLinks(links []map[string]string) []map[string]string {
	const limit = 12
	priority := []string{
		"wikipedia", "wikidata", "official homepage", "review", "allmusic",
		"discogs", "other databases", "purchase for download", "streaming",
	}
	seen := make(map[string]bool)
	var selected []map[string]string
	for _, kind := range priority {
		for _, link := range links {
			if link["type"] != kind || seen[link["url"]] {
				continue
			}
			seen[link["url"]] = true
			selected = append(selected, link)
			if len(selected) == limit {
				return selected
			}
		}
	}
	return selected
}

func (s *Sources) ReleaseDescription(ctx context.Context, provider string, links sources.ReleaseLinks, lang string) (sources.ReleaseDescription, error) {
	r, ok := s.lookup(provider)
	if !ok || r.ReleaseDescriptions == nil || !slices.Contains(r.Declaration.Capabilities, sources.ReleaseDescriptionLookup) {
		return sources.ReleaseDescription{}, sources.ErrNotFound
	}
	return withSourceKeys(ctx, guardedFinders{r, s}, func(ctx context.Context) (sources.ReleaseDescription, error) {
		return r.ReleaseDescriptions.ReleaseDescription(ctx, links, lang)
	})
}
