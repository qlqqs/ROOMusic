package apicontract

func InboxOpenCategories() []string {
	return []string{"source", "fields", "artwork", "grouping", "missing_tracks", "correction_shelved", "claim", "artist"}
}
func InboxDoneCategories() []string { return []string{"reviewed", "ignored", "relaxed", "corrected"} }
