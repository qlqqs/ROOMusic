package clientevents

import (
	"context"
	"database/sql"
	"time"
)

const (
	quotaWindow = 10 * time.Minute
	quotaLimit  = 3000
)

func withinQuota(ctx context.Context, tx *sql.Tx, userID string, count int, now time.Time) (bool, error) {
	// 同一用户跨标签页、跨进程的事务先排队，再读到刚提交的额度用量。
	const lockClass = int32(0x43444941)
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1::integer,hashtext($2))`, lockClass, userID); err != nil {
		return false, err
	}
	var used int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM client_diagnostic_events
		WHERE user_id=$1 AND received_at>$2 AND route<>''`, userID, now.Add(-quotaWindow)).Scan(&used)
	return used+count <= quotaLimit, err
}

func recordDropped(ctx context.Context, tx *sql.Tx, userID, pageID string, count int, now time.Time) error {
	// 空路由只用于服务端生成的用户级额度记录，不会和页面自身上报的 dropped 混淆。
	updated, err := tx.ExecContext(ctx, `UPDATE client_diagnostic_events
		SET data=jsonb_build_object('count',(data->>'count')::bigint+$3::bigint)
		WHERE id=(SELECT id FROM client_diagnostic_events
			WHERE user_id=$1 AND received_at>$2 AND route='' AND kind='dropped'
			ORDER BY received_at DESC,id DESC LIMIT 1)`, userID, now.Add(-quotaWindow), count)
	if err != nil {
		return err
	}
	n, err := updated.RowsAffected()
	if err != nil || n != 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO client_diagnostic_events
		(page_id,user_id,occurred_at,received_at,kind,route,data)
		VALUES ($1,$2,$3,$3,'dropped','',jsonb_build_object('count',$4::bigint))`, pageID, userID, now, count)
	return err
}
