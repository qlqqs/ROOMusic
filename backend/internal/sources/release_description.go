package sources

import "context"

type ReleaseLinks struct {
	ReleaseGroupMBID, WikidataID, WikipediaZH, WikipediaEN string
	ReleaseMBID                                            string
	Plugin                                                 *PluginAlbum
}

// PluginAlbum 只带当前插件的专辑编号，名字回显由整理程序提供的规则核对。
type PluginAlbum struct {
	AlbumID, Title, Artist string
	SameText               func(string, string) bool
}

type ReleaseDescription = ArtistBio

type ReleaseLinkFinder interface {
	ReleaseLinks(context.Context, ReleaseLinks) (ReleaseLinks, error)
}

type ReleaseDescriptionFinder interface {
	ReleaseDescription(context.Context, ReleaseLinks, string) (ReleaseDescription, error)
}
