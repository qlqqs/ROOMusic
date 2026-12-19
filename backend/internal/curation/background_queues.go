package curation

import "context"

type ModelQueueCount struct {
	Remaining         int64
	CompletedLastHour int64
}

type ModelQueueCounts struct {
	IdentificationPlugins                     bool
	Local, Correction, Judgement, Description ModelQueueCount
	CorrectionPause                           *string
}

func (w *Writer) ModelQueueCounts(ctx context.Context) (c ModelQueueCounts, err error) {
	err = w.db.QueryRowContext(ctx, `WITH pending AS (
 SELECT `+modelKindSQL+` AS kind, p.status='resolved' AS completed FROM curation_pending_items p
 WHERE p.artist_web_generation IS NULL AND (p.status IN ('waiting_model','waiting_route')
 OR (p.status='in_progress' AND p.kind IN `+descriptionKinds+`)
 OR (p.status='resolved' AND p.resolved_at BETWEEN now()-interval '1 hour' AND now()))
) SELECT count(*) FILTER (WHERE kind='local' AND NOT completed),count(*) FILTER (WHERE kind='local' AND completed),
 count(*) FILTER (WHERE kind IN ('select','verify','rejudge') AND NOT completed),
 count(*) FILTER (WHERE kind IN ('select','verify','rejudge') AND completed),
 count(*) FILTER (WHERE kind='description_model' AND NOT completed),
 count(*) FILTER (WHERE kind='description_model' AND completed),
 (SELECT count(*) FROM curation_correction_scopes WHERE `+correctionReady+`),
 (SELECT count(*) FROM curation_correction_scopes WHERE status='done' AND finished_at BETWEEN now()-interval '1 hour' AND now()),
 (SELECT correction_pause FROM curation_model_state WHERE id), EXISTS(`+enabledIdentificationPlugins+`)
 FROM pending`).Scan(&c.Local.Remaining, &c.Local.CompletedLastHour, &c.Judgement.Remaining, &c.Judgement.CompletedLastHour,
		&c.Description.Remaining, &c.Description.CompletedLastHour, &c.Correction.Remaining, &c.Correction.CompletedLastHour, &c.CorrectionPause, &c.IdentificationPlugins)
	return c, err
}
