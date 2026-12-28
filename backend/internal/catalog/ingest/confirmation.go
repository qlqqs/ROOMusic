package ingest

import (
	"context"
	"database/sql"
	"time"
)

const confirmationWindow = `interval '60 seconds'`

// 确认扫描能读到成员：有扫描文件，所在根目录都启用。
const confirmationScannable = `EXISTS (SELECT FROM curation_scan_files f WHERE f.release_id=r.id)
	AND NOT EXISTS (SELECT FROM curation_scan_files f JOIN library_roots l ON l.id=f.root_id
	   WHERE f.release_id=r.id AND l.status<>'active')`

// 当前变化窗口还没有领取过确认扫描。
const confirmationUntried = `r.curation_attempted_change_at IS DISTINCT FROM r.curation_changed_at`

const confirmationDue = `NOT r.curation_confirmed AND r.curation_changed_at<=now()-` + confirmationWindow + `
	AND (` + confirmationUntried + ` OR r.curation_retry_at<=now()) AND ` + confirmationScannable

// ConfirmationStalledSQL 返回“发行 releaseID 未确认，而且不会自己得到确认”的 SQL 条件，since 为调用方步骤开始的时间。
// 还会自己确认的：确认扫描能读到成员；当前窗口还没试过，或只试过一次、已约好重试；最后变化不晚于 since。
// 其余在等外部变化：内容全零的文件、根目录停用、反复保存失败、步骤开始之后又有文件变动。
func ConfirmationStalledSQL(releaseID, since string) string {
	return `EXISTS (SELECT FROM releases r WHERE r.id=` + releaseID + ` AND NOT r.curation_confirmed AND NOT (` + confirmationScannable + `
	AND (` + confirmationUntried + ` OR r.curation_confirm_failures<=1 AND r.curation_retry_at IS NOT NULL)
	AND coalesce(r.curation_changed_at<=` + since + `,false)))`
}

// 扫描中发现成员变化时立即撤销展示发行的确认；已有的等待窗口由终态成员签名维护。
func invalidateMemberConfirmation(ctx context.Context, tx *sql.Tx, releaseID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE releases SET curation_confirmed=false,curation_changed_at=now()
		WHERE id=$1::uuid AND curation_confirmed`, releaseID)
	return err
}

// RequestGroupingConfirmation 在归组写入或撤销的事务中重开成员窗口；显式整理可立即复扫。
func RequestGroupingConfirmation(ctx context.Context, tx *sql.Tx, rootID string, paths []string, immediate bool) error {
	_, err := tx.ExecContext(ctx, `UPDATE releases SET curation_confirmed=false,
		curation_changed_at=CASE WHEN $3 THEN now()-`+confirmationWindow+` ELSE now() END
		WHERE id IN (SELECT release_id FROM curation_scan_files WHERE root_id=$1 AND path=ANY($2::text[]))`, rootID, paths, immediate)
	return err
}

// HasDueConfirmation 在请求扫描锁之前探测是否有到期的发行。
func HasDueConfirmation(ctx context.Context, db *sql.DB) (bool, error) {
	var due bool
	err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM releases r WHERE `+confirmationDue+`)`).Scan(&due)
	return due, err
}

// ConfirmationDirectory 标识需要一起复扫的成员目录及其根版本。
type ConfirmationDirectory struct {
	RootID       string
	RootRevision int64
	Path         string
}

// PendingConfirmation 保留读取时的变化时间，用于在同一事务里有条件地领取窗口。
type PendingConfirmation struct {
	ReleaseID   string
	ChangedAt   time.Time
	Directories []ConfirmationDirectory
}

// DueConfirmations 按发行收集目录，让扫描器判断是否仍有成员正在写入。
func DueConfirmations(ctx context.Context, tx *sql.Tx) ([]PendingConfirmation, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT r.id::text,r.curation_changed_at,f.root_id::text,l.revision,
		regexp_replace(f.path,'(^|/)[^/]*$','') FROM releases r JOIN curation_scan_files f ON f.release_id=r.id
		JOIN library_roots l ON l.id=f.root_id WHERE `+confirmationDue+` ORDER BY 1,3,5`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var albums []PendingConfirmation
	for rows.Next() {
		var id string
		var changed time.Time
		var directory ConfirmationDirectory
		if err := rows.Scan(&id, &changed, &directory.RootID, &directory.RootRevision, &directory.Path); err != nil {
			return nil, err
		}
		if len(albums) == 0 || albums[len(albums)-1].ReleaseID != id {
			albums = append(albums, PendingConfirmation{ReleaseID: id, ChangedAt: changed})
		}
		album := &albums[len(albums)-1]
		album.Directories = append(album.Directories, directory)
	}
	return albums, rows.Err()
}

// ClaimConfirmation 与创建扫描同事务，先约定下次重试时间，进程中断也能再次领取。
func ClaimConfirmation(ctx context.Context, tx *sql.Tx, album PendingConfirmation) (bool, error) {
	result, err := tx.ExecContext(ctx, `UPDATE releases r SET curation_attempted_change_at=$2,
		(curation_confirm_failures,curation_retry_at)=(
			SELECT failures,now()+LEAST(interval '12 hours',interval '15 minutes' * (1 << LEAST(failures-1,6)))
			FROM (SELECT CASE WHEN r.curation_attempted_change_at=$2
				THEN LEAST(r.curation_confirm_failures::int+1,32767) ELSE 1 END AS failures) attempt)
		WHERE id=$1 AND curation_changed_at=$2 AND `+confirmationDue, album.ReleaseID, album.ChangedAt)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n != 0, err
}
