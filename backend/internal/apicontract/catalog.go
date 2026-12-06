package apicontract

const (
	ArtistSplitAliases = "aliases"
	ArtistSplitAlbums  = "albums"
	ArtistSplitNew     = "new"
	ArtistSplitRestore = "restore"
	ArtistRenameSet    = "set"
	ArtistRenameAuto   = "auto"
)

func ArtistSplitModes() []string   { return []string{ArtistSplitAliases, ArtistSplitAlbums} }
func ArtistSplitTargets() []string { return []string{ArtistSplitNew, ArtistSplitRestore} }
func ArtistRenameModes() []string  { return []string{ArtistRenameSet, ArtistRenameAuto} }

const (
	IssueStatusOpen     = "open"
	IssueStatusReviewed = "reviewed"

	IssueCategoryFields            = "fields"
	IssueCategoryUncertain         = "uncertain"
	IssueCategoryModelRejected     = "model_rejected"
	IssueCategoryModelUnverified   = "model_unverified"
	IssueCategoryPluginUnverified  = "plugin_unverified"
	IssueCategoryUnidentified      = "unidentified"
	IssueCategoryArtworkUnselected = "artwork_unselected"
	IssueCategoryArtworkMissing    = "artwork_missing"
	IssueCategoryCorrectionShelved = "correction_shelved"
	IssueCategoryGrouping          = "grouping"
	IssueCategoryMissingTracks     = "missing_tracks"

	IssueReview   = "review"
	IssueUnreview = "unreview"
	GroupJoin     = "join"
	GroupDetach   = "detach"
)

func IssueListStatuses() []string { return []string{IssueStatusOpen, IssueStatusReviewed} }

func IssueListCategories() []string {
	return []string{IssueCategoryFields, IssueCategoryUncertain, IssueCategoryModelRejected, IssueCategoryModelUnverified, IssueCategoryPluginUnverified, IssueCategoryGrouping, IssueCategoryMissingTracks, IssueCategoryUnidentified, IssueCategoryArtworkUnselected, IssueCategoryArtworkMissing, IssueCategoryCorrectionShelved}
}

func IssueReviewActions() []string  { return []string{IssueReview, IssueUnreview} }
func ReleaseGroupActions() []string { return []string{GroupJoin, GroupDetach} }
