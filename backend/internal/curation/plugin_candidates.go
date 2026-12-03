package curation

type PluginCandidates struct {
	Source          string            `json:"source"`
	ReleaseID       string            `json:"release_id"`
	Title           string            `json:"title"`
	Artist          string            `json:"artist"`
	LocalDiscCount  int64             `json:"local_disc_count"`
	LocalTrackCount int64             `json:"local_track_count"`
	Items           []PluginCandidate `json:"items"`
}

type PluginCandidate struct {
	ExternalID string `json:"external_id"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	SourceURL  string `json:"source_url"`
	DiscCount  *int   `json:"disc_count"`
	TrackCount *int   `json:"track_count"`
}
