package curation

import "context"

func descriptionTarget(subject string) string {
	switch subject {
	case "album_description":
		return "release"
	case "artist_media":
		return "artist"
	default:
		return ""
	}
}

// 持有设置行共享锁到提交，保证关停与开启后的补登都能看到完整的登记结果。
func descriptionEnabled(ctx context.Context, q workStateStore) (bool, error) {
	var enabled bool
	err := q.QueryRowContext(ctx, "SELECT description_enabled FROM curation_settings WHERE id=1 FOR SHARE").Scan(&enabled)
	return enabled, err
}

// descriptionPage 按落库后的状态复核 done 和 needs_work，包括处理中又收到查询请求的目标。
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

// BackfillDescriptions 只补登程序已完成、还没有待处理或搁置项的目标，每页独立提交。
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
	target := descriptionTarget(subject)
	column := "target_id"
	if target == "artist" {
		column = "artist_id"
	}
	ids, err := modelStrings(tx.QueryContext(ctx, `SELECT w.target_id FROM curation_work_states w
 WHERE w.subject=$1 AND w.status='done' AND NOT w.needs_work
 AND ($2='' OR w.target_id>NULLIF($2,'')::uuid)
 AND NOT EXISTS(SELECT FROM curation_pending_items p WHERE p.target_type=$3 AND p.`+column+`=w.target_id
 AND p.kind=$4 AND p.status<>'resolved')
 ORDER BY w.target_id LIMIT $5 FOR UPDATE OF w`, subject, after, target, target+"_description", descriptionPageSize))
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	if err := enqueueDescriptions(ctx, tx, target, ids); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}
