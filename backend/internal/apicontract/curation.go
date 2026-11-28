// Package apicontract 提供后端接口和管家工具共用的固定参数取值。
package apicontract

// 冲突类别按外部匹配页的展示顺序排列。
func ConflictCategories() []string {
	return []string{"structure", "duration", "text", "identifier", "grouping", "other"}
}

const (
	ConflictOpen      = "open"
	ConflictDismissed = "dismissed"
)

func ConflictStates() []string { return []string{ConflictOpen, ConflictDismissed} }

const (
	RequeryAll       = "all"
	RequeryUnsettled = "unsettled"
)

const (
	JudgementUnsettled = "unsettled"
	JudgementAll       = "all"
)

type JudgementRedoResult struct {
	Count    int `json:"count"`
	Reopened int `json:"reopened"`
	Rejudged int `json:"rejudged"`
}

// RequeryCounts 中 All 和 Excluded 合计为所有可见且可整理的发行数。
type RequeryCounts struct {
	Unsettled int `json:"unsettled"`
	All       int `json:"all"`
	Excluded  int `json:"excluded"`
}

const RelaxedMatchAll = "all"

func RelaxedMatchScopes() []string { return []string{RelaxedMatchAll, "version_uncertain"} }

const CorrectionActive = "active"
const CorrectionRetryAll = "all"

func CorrectionStates() []string { return []string{CorrectionActive, "inactive"} }

const (
	CorrectionRevertAll     = "all"
	CorrectionRevertRelease = "release"
	CurationRevertBatch     = "batch"
	CurationRevertProvider  = "provider"
)

func CorrectionRevertScopes() []string {
	return []string{CorrectionRevertAll, CorrectionRevertRelease, ""}
}

func CurationRevertKinds() []string { return []string{CurationRevertBatch, CurationRevertProvider} }

const (
	MusicBrainz = "musicbrainz"
	Wikidata    = "wikidata"

	MatchedNameTitle       = "title"
	MatchedNameAlbumArtist = "album_artist"
	MatchedNameArtist      = "artist"
	ArtistMediaBio         = "bio"
	ArtistMediaImage       = "image"
)

func MatchedNameFields() []string {
	return []string{MatchedNameTitle, MatchedNameAlbumArtist, MatchedNameArtist}
}

func ArtistLinkSources() []string  { return []string{MusicBrainz, Wikidata} }
func ArtistBioLanguages() []string { return []string{"zh", "en"} }
func ArtistMediaFields() []string  { return []string{ArtistMediaBio, ArtistMediaImage} }
