package ingest

import (
	"context"
	"database/sql"
)

// 分类只使用扫描记录的三个状态，不通过现在的归组反推历史。
func changeClassSQL(existedBefore, presentBefore, presentAfter string) string {
	return `CASE WHEN NOT ` + existedBefore + ` THEN 'added'
    WHEN ` + presentBefore + ` AND NOT (` + presentAfter + `) THEN 'missing' ELSE 'updated' END`
}

// 两次扫描提交之间可能发生治理归组。只有本次操作实际改变可见性时才覆盖后态，
// 否则封面/资料更新会把治理导致的空组误记为扫描消失。
const mergedPresenceSQL = `CASE WHEN EXCLUDED.present_before IS DISTINCT FROM EXCLUDED.present_after
    THEN EXCLUDED.present_after ELSE c.present_after END`

// recordChanges 登记一次目录事务的变化。分类与行一起写好，新旧分类之差累计成计数，终态报告不用再读这张表。
func (f *ScanFeedback) recordChanges(ctx context.Context, tx *sql.Tx) error {
	// 每个目录事务只登记一次；上一个事务回滚后重做时，它留下的计数在这里作废。
	f.pending = ScanChangeSummary{}
	_, err := tx.ExecContext(ctx, `INSERT INTO scan_feedback_changes(kind,id,existed_before,present_before,present_after,change_mask)
  SELECT COALESCE(a.kind,b.kind) kind,COALESCE(a.id,b.id) id,b.id IS NOT NULL existed_before,
   COALESCE(b.present,false) present_before,COALESCE(a.present,false) present_after,
   (CASE WHEN b.id IS NULL OR a.metadata IS DISTINCT FROM b.metadata THEN $1 ELSE 0 END |
    CASE WHEN a.location IS DISTINCT FROM b.location THEN $2 ELSE 0 END |
    CASE WHEN a.release_id IS DISTINCT FROM b.release_id THEN $3 ELSE 0 END |
    CASE WHEN a.present IS DISTINCT FROM b.present THEN $4 ELSE 0 END |
    CASE WHEN a.artwork IS DISTINCT FROM b.artwork THEN $5 ELSE 0 END |
    CASE WHEN NOT COALESCE(b.present,true) AND a.present THEN $6 ELSE 0 END)::integer change_mask
  FROM scan_feedback_before b FULL JOIN scan_feedback_after a ON a.kind=b.kind AND a.id=b.id`,
		ChangeMetadata, ChangeLocation, ChangeMembership, ChangeAvailability, ChangeArtwork, ChangeRestored)
	if err != nil {
		return err
	}
	// 曲目改挂同时归集旧发行与新发行，再传播到锁后读取的旧组与新组。
	for _, statement := range []string{
		`UPDATE scan_feedback_changes c SET change_mask=c.change_mask | causes.mask FROM (
   SELECT p.release_id,bit_or(t.change_mask) mask FROM scan_feedback_changes t
   JOIN (SELECT kind,id,release_id FROM scan_feedback_before UNION SELECT kind,id,release_id FROM scan_feedback_after) p
   ON p.kind=t.kind AND p.id=t.id WHERE t.kind='track' AND t.change_mask<>0 GROUP BY p.release_id
  ) causes WHERE c.kind='release' AND c.id=causes.release_id`,
		`UPDATE scan_feedback_changes c SET change_mask=c.change_mask | causes.mask FROM (
   SELECT p.group_id,bit_or(r.change_mask) mask FROM scan_feedback_changes r
   JOIN (SELECT kind,id,group_id FROM scan_feedback_before UNION SELECT kind,id,group_id FROM scan_feedback_after) p
   ON p.kind=r.kind AND p.id=r.id WHERE r.kind='release' AND r.change_mask<>0 GROUP BY p.group_id
  ) causes WHERE c.kind='album' AND c.id=causes.group_id`,
		`DELETE FROM scan_feedback_changes WHERE change_mask=0`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	for {
		var written int64
		var delta ScanChangeSummary
		err := tx.QueryRowContext(ctx, `WITH batch AS (
   DELETE FROM scan_feedback_changes WHERE (kind,id) IN (SELECT kind,id FROM scan_feedback_changes ORDER BY kind,id LIMIT 256)
   RETURNING kind,id,existed_before,present_before,present_after,change_mask
  ), written AS (
   INSERT INTO scan_catalog_changes AS c(scan_run_id,entity_kind,entity_id,existed_before,present_before,present_after,change_mask,classification)
   SELECT $1::uuid,kind,id,existed_before,present_before,present_after,change_mask,
    `+changeClassSQL("existed_before", "present_before", "present_after")+` FROM batch
   ON CONFLICT(scan_run_id,entity_kind,entity_id) DO UPDATE SET present_after=`+mergedPresenceSQL+`,
    classification=`+changeClassSQL("c.existed_before", "c.present_before", mergedPresenceSQL)+`,
    change_mask=c.change_mask | EXCLUDED.change_mask,last_changed_at=CURRENT_TIMESTAMP
   RETURNING entity_kind,old.classification AS before,new.classification AS after
  ) SELECT (SELECT count(*) FROM written),
   COALESCE(sum(d) FILTER (WHERE entity_kind='album' AND class='added'),0),
   COALESCE(sum(d) FILTER (WHERE entity_kind='album' AND class='updated'),0),
   COALESCE(sum(d) FILTER (WHERE entity_kind='album' AND class='missing'),0),
   COALESCE(sum(d) FILTER (WHERE entity_kind='track' AND class='added'),0),
   COALESCE(sum(d) FILTER (WHERE entity_kind='track' AND class='updated'),0),
   COALESCE(sum(d) FILTER (WHERE entity_kind='track' AND class='missing'),0)
   FROM written CROSS JOIN LATERAL (VALUES (after,1),(before,-1)) AS v(class,d)`, f.scanID).Scan(&written,
			&delta.Albums.Added, &delta.Albums.Updated, &delta.Albums.Missing,
			&delta.Tracks.Added, &delta.Tracks.Updated, &delta.Tracks.Missing)
		if err != nil {
			return err
		}
		if written == 0 {
			return nil
		}
		f.pending = f.pending.plus(delta)
	}
}
