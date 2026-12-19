package curation

import "context"

func descriptionCompletion(subject string) (target string, completedStatuses []string) {
	switch subject {
	case "album_description":
		return "release", []string{"done"}
	case "artist_media":
		return "artist", []string{"done", "no_match"}
	default:
		return "", nil
	}
}

// 持有设置行共享锁到提交，保证关停与开启后的补登都能看到完整的登记结果。
func descriptionEnabled(ctx context.Context, q workStateStore) (bool, error) {
	var enabled bool
	err := q.QueryRowContext(ctx, "SELECT description_enabled FROM curation_settings WHERE id=1 FOR SHARE").Scan(&enabled)
	return enabled, err
}

// enqueueDescriptions 通过 descriptionPage 复核落库后的程序完成状态和 needs_work，再登记候选。
func enqueueDescriptions(ctx context.Context, q workStateStore, target string, ids []string) error {
	items, err := descriptionPage(ctx, q, target, ids)
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := UpsertPendingItem(ctx, q, item); err != nil {
			return err
		}
	}
	return nil
}

// BackfillDescriptions 分页补登程序已完成的目标，已搁置项按输入摘要决定是否重开。
func (w *Writer) BackfillDescriptions(ctx context.Context) error {
	for _, subject := range []string{"album_description", "artist_media"} {
		after := ""
		for {
			ids, err := w.backfillDescriptionPage(ctx, subject, after)
			if err != nil {
				return err
			}
			if len(ids) < descriptionPageSize {
				break
			}
			after = ids[len(ids)-1]
		}
	}
	return nil
}

const descriptionPageSize = 200

func (w *Writer) backfillDescriptionPage(ctx context.Context, subject, after string) ([]string, error) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if enabled, err := descriptionEnabled(ctx, tx); err != nil || !enabled {
		return nil, err
	}
	target, completedStatuses := descriptionCompletion(subject)
	column := "target_id"
	if target == "artist" {
		column = "artist_id"
	}
	ids, err := modelStrings(tx.QueryContext(ctx, `SELECT w.target_id FROM curation_work_states w
 WHERE w.subject=$1 AND w.status=ANY($2::text[]) AND NOT w.needs_work
 AND ($3='' OR w.target_id>NULLIF($3,'')::uuid)
 AND NOT EXISTS(SELECT FROM curation_pending_items p WHERE p.target_type=$4 AND p.`+column+`=w.target_id
 AND p.kind=$5 AND p.status NOT IN ('resolved','shelved'))
 ORDER BY w.target_id LIMIT $6 FOR UPDATE OF w`, subject, completedStatuses, after, target, target+"_description", descriptionPageSize))
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	if err := enqueueDescriptions(ctx, tx, target, ids); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}
