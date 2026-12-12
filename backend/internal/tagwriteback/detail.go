package tagwriteback

import (
	"context"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type Detail struct {
	Preview
	Status string `json:"status"`
	ReleaseState
}

type ReleaseState struct {
	Written         bool `json:"written"`
	RestorableFiles int  `json:"restorable_files"`
}

func (service *Service) Detail(ctx context.Context, id string) (Detail, error) {
	var result Detail
	state, err := service.ReleaseState(ctx, id)
	if err != nil {
		return result, err
	}
	result.ReleaseState = state
	preview, err := service.PreviewRelease(ctx, id)
	if err != nil {
		return result, err
	}
	result.Preview = preview
	result.Status = "changes"
	switch {
	case preview.Reason != "":
		result.Status = preview.Reason
	case preview.Summary.UnchangedFiles == preview.Summary.Files:
		result.Status = "unchanged"
	case preview.Summary.ChangedFiles == 0:
		result.Status = "skipped"
	}
	return result, nil
}

func (service *Service) ReleaseState(ctx context.Context, id string) (ReleaseState, error) {
	var result ReleaseState
	if !uuid.Valid(id) {
		return result, ErrInvalidScope
	}
	var err error
	result.Written, err = service.HasWritten(ctx, id)
	if err != nil || !result.Written {
		return result, err
	}
	err = service.db.QueryRowContext(ctx, `SELECT count(DISTINCT (w.root_id,w.relative_path)) FROM media m JOIN tracks t ON t.medium_id=m.id
	 JOIN tag_writeback_files w ON w.root_id=t.source_root_id AND w.relative_path=t.relative_path
	 WHERE m.release_id=$1 AND w.state='done'`, id).Scan(&result.RestorableFiles)
	return result, err
}

func (service *Service) unverified(ctx context.Context, id string) (map[string][]KeptField, error) {
	rows, err := service.db.QueryContext(ctx, catalog.WritebackUnverifiedSQL, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string][]KeptField{}
	for rows.Next() {
		var track, field string
		if err := rows.Scan(&track, &field); err != nil {
			return nil, err
		}
		key := trackKeys[field]
		if track == "" {
			key = releaseKeys[field]
		}
		if key != "" {
			result[track] = append(result[track], KeptField{Field: key, Reason: "unverified"})
		}
	}
	return result, rows.Err()
}
