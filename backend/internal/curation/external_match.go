package curation

type ExternalMatchInput struct {
	ReleaseID string `json:"release_id"`
	Entity    string `json:"entity"`
	MBID      string `json:"mbid"`
}

type ExternalMatchPreview struct {
	Target      string          `json:"target"`
	Edition     ExternalSummary `json:"edition"`
	Level       string          `json:"level"`
	MatchedMBID string          `json:"matched_mbid"`
	Changes     []MatchChange   `json:"changes"`
}

type ExternalMatchResult struct {
	ExternalMatchInput
	MatchApplied
	Level       string `json:"level"`
	MatchedMBID string `json:"matched_mbid"`
	Message     string `json:"message"`
}

type MatchChange struct {
	Field  string `json:"field"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

type MatchApplied struct {
	OperationID  string   `json:"operation_id,omitempty"`
	OperationIDs []string `json:"operation_ids"`
}
