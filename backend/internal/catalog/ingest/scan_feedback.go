package ingest

import (
	"context"
	"database/sql"
	"errors"
)

// ScanFeedback 是单次扫描的显式记账健康状态，由持有扫描连接的 worker 串行使用。
// 一次反馈失败后永久降级，不影响后续核心目录写入或进度反馈。
type ScanFeedback struct {
	scanID  string
	broken  bool
	failure error
	// 变化计数随登记累计；pending 属于尚未提交的目录事务。
	recorded, pending ScanChangeSummary
}

// NewScanFeedback 创建独立状态，不在不同扫描之间复用。
func NewScanFeedback(scanID string) *ScanFeedback { return &ScanFeedback{scanID: scanID} }

// Err 返回首个反馈故障，供扫描编排记录限频日志，不用于展示内部错误。
func (f *ScanFeedback) Err() error {
	if f == nil {
		return nil
	}
	return f.failure
}
func (f *ScanFeedback) Broken() bool { return f != nil && f.broken }
func (f *ScanFeedback) Break() {
	if f != nil {
		f.broken = true
	}
}

// 变化原因只描述扫描拥有的事实，不读取人工覆盖层。
const (
	ChangeMetadata = 1 << iota
	ChangeLocation
	ChangeMembership
	ChangeAvailability
	ChangeArtwork
	ChangeRestored
)

// ChangeCounts 是同一种实体的互斥分类计数。
type ChangeCounts struct{ Added, Updated, Missing int64 }
type ScanChangeSummary struct{ Albums, Tracks ChangeCounts }

func (s ScanChangeSummary) plus(other ScanChangeSummary) ScanChangeSummary {
	return ScanChangeSummary{Albums: s.Albums.plus(other.Albums), Tracks: s.Tracks.plus(other.Tracks)}
}

func (c ChangeCounts) plus(other ChangeCounts) ChangeCounts {
	return ChangeCounts{c.Added + other.Added, c.Updated + other.Updated, c.Missing + other.Missing}
}

// Summary 返回本次扫描已登记变化的分类计数，含当前终态事务里尚未提交的部分。
// 几百万行变化不再重读：终态报告只有 500ms。
func (f *ScanFeedback) Summary() ScanChangeSummary { return f.recorded.plus(f.pending) }

// settle 在登记变化的目录事务结束后调用；没有提交的计数随登记一起作废。
func (f *ScanFeedback) settle(committed bool) {
	if f == nil {
		return
	}
	if committed {
		f.recorded = f.recorded.plus(f.pending)
	}
	f.pending = ScanChangeSummary{}
}

// attempt 只包围反馈 SQL；核心写入绝不放进可被降级回滚的 savepoint。
// 返回错误只表示无法恢复事务，普通反馈错误则关闭本次扫描的报告。
func (f *ScanFeedback) attempt(ctx context.Context, tx *sql.Tx, work func() error) error {
	if f == nil || f.broken {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `SAVEPOINT scan_feedback`); err != nil {
		f.Break()
		return err
	}
	var previousTimeout string
	err := tx.QueryRowContext(ctx, `SELECT current_setting('lock_timeout')`).Scan(&previousTimeout)
	if err == nil {
		_, err = tx.ExecContext(ctx, `SELECT set_config('lock_timeout','500ms',true)`)
	}
	if err == nil {
		err = work()
	}
	if err == nil {
		_, err = tx.ExecContext(ctx, `SELECT set_config('lock_timeout',$1,true)`, previousTimeout)
	}
	if err != nil {
		f.failure = err
		f.Break()
		if _, recoveryErr := tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT scan_feedback`); recoveryErr != nil {
			return errors.Join(err, recoveryErr)
		}
	}
	_, releaseErr := tx.ExecContext(ctx, `RELEASE SAVEPOINT scan_feedback`)
	return releaseErr
}

func (f *ScanFeedback) finishBatch(ctx context.Context, tx *sql.Tx, written feedbackWritten) error {
	return f.attempt(ctx, tx, func() error {
		if err := written.collect(ctx, tx); err != nil {
			return err
		}
		if err := snapshotFeedbackGraph(ctx, tx, true, batchFeedbackSources); err != nil {
			return err
		}
		if err := f.recordChanges(ctx, tx); err != nil {
			return err
		}
		if len(written.createdIDs) == 0 {
			return nil
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO scan_added_releases(scan_run_id,release_id,group_id_at_creation,added_at,title_at_creation,artist_at_creation)
   SELECT $1::uuid,r.id,r.group_id,r.created_at,s.created_title,s.created_artist
   FROM unnest($2::uuid[],$3::text[],$4::text[]) s(id,created_title,created_artist) JOIN releases r ON r.id=s.id
   ON CONFLICT DO NOTHING`, f.scanID, written.createdIDs, written.createdTitles, written.createdArtists)
		return err
	})
}
