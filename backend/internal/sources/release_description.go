package sources

import "context"

type ReleaseLinks struct {
	ReleaseGroupMBID, WikidataID, WikipediaZH, WikipediaEN string
}

type ReleaseDescription = ArtistBio

type ReleaseLinkFinder interface {
	ReleaseLinks(context.Context, ReleaseLinks) (ReleaseLinks, error)
}

type ReleaseDescriptionFinder interface {
	ReleaseDescription(context.Context, ReleaseLinks, string) (ReleaseDescription, error)
}
