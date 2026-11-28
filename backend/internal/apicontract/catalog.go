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

	IssueCategoryFields                = "fields"
	IssueCategoryUncertain             = "uncertain"
	IssueCategoryModelExternalMismatch = "model_external_mismatch"
	IssueCategoryModelRejected         = "model_rejected"
	IssueCategoryGrouping              = "grouping"
	IssueCategoryMissingTracks         = "missing_tracks"

	IssueReview   = "review"
	IssueUnreview = "unreview"
	GroupJoin     = "join"
	GroupDetach   = "detach"
)

func IssueListStatuses() []string { return []string{IssueStatusOpen, IssueStatusReviewed} }

func IssueListCategories() []string {
	return []string{IssueCategoryFields, IssueCategoryUncertain, IssueCategoryModelExternalMismatch, IssueCategoryModelRejected, IssueCategoryGrouping, IssueCategoryMissingTracks}
}

func IssueReviewActions() []string  { return []string{IssueReview, IssueUnreview} }
func ReleaseGroupActions() []string { return []string{GroupJoin, GroupDetach} }
