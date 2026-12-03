package curation

import (
	"context"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
)

type ProgramStatus interface {
	State() string
	CurrentBatch() (id string, openedAt time.Time, operations int, ok bool)
	LastPassFinishedAt() *time.Time
	QueueProgress(context.Context) (ProgramQueues, error)
}

type ReleaseProgress struct {
	Recheckable int64 `json:"recheckable"`
	Total       int64 `json:"total"`
	Processed   int64 `json:"processed"`
	Matched     int64 `json:"matched"`
	Unmatched   int64 `json:"unmatched"`
	Conflict    int64 `json:"conflict"`
	TryLater    int64 `json:"try_later"`
	QueryError  int64 `json:"query_error"`
}
type PendingProgress struct {
	WaitingModel int64 `json:"waiting_model"`
}
type BatchProgress struct {
	ID         string    `json:"id"`
	OpenedAt   time.Time `json:"opened_at"`
	Operations int       `json:"operations"`
}

var ProgramQueueSubjects = [...]string{"release", "artwork", "lyrics", "artist_media", "fingerprint", "plugin_release"}

type QueueProgress struct {
	InactiveReason              *string    `json:"inactive_reason,omitempty"`
	MissingKey                  string     `json:"missing_key,omitempty"`
	ID                          string     `json:"id"`
	State                       string     `json:"state"`
	Remaining                   int64      `json:"remaining"`
	Ready                       int64      `json:"ready"`
	SuccessfulRequestsPerSecond *float64   `json:"successful_requests_per_second"`
	CompletedItemsPerSecond     *float64   `json:"completed_items_per_second"`
	ETASeconds                  *int64     `json:"eta_seconds"`
	PauseReason                 *string    `json:"pause_reason"`
	Source                      *string    `json:"source"`
	RetryAt                     *time.Time `json:"retry_at"`
}
type ProgramQueues [len(ProgramQueueSubjects)]QueueProgress

type Progress struct {
	RedoRun            *apicontract.RedoRun `json:"redo_run"`
	Correction         CorrectionProgress   `json:"correction"`
	Queues             ProgramQueues        `json:"queues"`
	State              string               `json:"state"`
	RuleVersion        int16                `json:"rule_version"`
	Releases           ReleaseProgress      `json:"releases"`
	Pending            PendingProgress      `json:"pending"`
	Batch              *BatchProgress       `json:"batch"`
	LastPassFinishedAt *time.Time           `json:"last_pass_finished_at"`
}

func (w *Writer) Progress(ctx context.Context, ruleVersion int16, status ProgramStatus) (Progress, error) {
	p := Progress{State: "unavailable", RuleVersion: ruleVersion}
	r := &p.Releases
	err := w.db.QueryRowContext(ctx, `WITH visible AS (`+catalog.VisibleReleaseIDsSQL+`)
 SELECT (SELECT count(*) FROM curation_work_states s WHERE `+recheckEligibleSQL+`),count(*),count(*) FILTER (WHERE s.status NOT IN ('pending','try_later') OR p.matched OR p.unmatched OR p.conflict),
 count(*) FILTER (WHERE s.status='matched' OR p.matched),
 count(*) FILTER (WHERE NOT matched.any_match AND (s.status='unmatched' AND d.operation_id IS NULL OR p.unmatched)),
 count(*) FILTER (WHERE NOT matched.any_match AND (s.status='conflict' AND d.operation_id IS NULL OR p.conflict)),count(*) FILTER (WHERE NOT matched.any_match AND (s.status='try_later' OR plugin.status='try_later')),
 count(*) FILTER (WHERE NOT matched.any_match AND (s.status='query_error' OR plugin.status='query_error')),
 (SELECT count(*) FROM curation_pending_items p WHERE p.artist_web_generation IS NULL AND `+PendingReviewItemSQL+` AND p.status IN ('waiting_model','waiting_route'))
 FROM visible v
 LEFT JOIN (SELECT m.release_id,bool_or(m.status='matched') matched,
   bool_or(m.status='unmatched' AND m.source LIKE 'plugin:%') unmatched,
   bool_or(m.status='conflict' AND m.source LIKE 'plugin:%') conflict
   FROM curation_release_match_results m JOIN curation_eligible_releases eligible ON eligible.id=m.release_id GROUP BY m.release_id) p ON p.release_id=v.id
 LEFT JOIN curation_work_states plugin ON plugin.target_id=v.id AND plugin.subject='plugin_release'
 LEFT JOIN curation_active_match_dismissals d ON d.release_id=v.id AND d.source='musicbrainz'
 LEFT JOIN curation_work_states s ON s.subject='release' AND s.target_id=v.id AND (
 COALESCE(s.match_rule_version,s.rule_version)=$1 OR s.status='matched' AND s.match_rule_version IS NOT NULL
 OR d.operation_id IS NOT NULL)
 CROSS JOIN LATERAL (SELECT coalesce(s.status='matched',false) OR coalesce(p.matched,false) AS any_match) matched`, ruleVersion).
		Scan(&r.Recheckable, &r.Total, &r.Processed, &r.Matched, &r.Unmatched, &r.Conflict, &r.TryLater, &r.QueryError, &p.Pending.WaitingModel)
	if err != nil {
		return Progress{}, err
	}
	p.RedoRun, err = currentRedo(ctx, w.db, false)
	if err != nil {
		return Progress{}, err
	}
	p.Correction, err = w.correctionProgress(ctx)
	if err != nil {
		return Progress{}, err
	}
	if status != nil {
		p.Queues, err = status.QueueProgress(ctx)
		if err != nil {
			return Progress{}, err
		}
		p.State = status.State()
		p.LastPassFinishedAt = status.LastPassFinishedAt()
		if id, openedAt, n, ok := status.CurrentBatch(); ok {
			p.Batch = &BatchProgress{id, openedAt, n}
		}
	} else {
		for i, id := range ProgramQueueSubjects {
			p.Queues[i] = QueueProgress{ID: id, State: "unavailable"}
		}
	}
	return p, nil
}

type RuleVersions struct {
	LocalRule         int16 `json:"local_rule"`
	ExternalMatchRule int16 `json:"external_match_rule"`
}

type Classifications struct {
	Versions RuleVersions                `json:"versions"`
	Releases catalog.CurationClassCounts `json:"releases"`
}

func (w *Writer) Classifications(ctx context.Context, versions RuleVersions) (Classifications, error) {
	counts, err := catalog.CountCurationClasses(ctx, w.db)
	return Classifications{Versions: versions, Releases: counts}, err
}
