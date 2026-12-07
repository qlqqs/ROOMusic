package artwork

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/fieldlayers"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
)

// TxBeginner 只描述封面关联短事务所需的数据库能力。
type TxBeginner interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

// ScanFeedback 由扫描注入，记录绑定前后的封面。
type ScanFeedback interface {
	CaptureArtworkBefore(context.Context, *sql.Tx, string) error
	CaptureArtworkAfter(context.Context, *sql.Tx, string) error
}

// SaveWithFeedback 在绑定关联的事务内写受管文件，提交后清理旧键。
func (s *Store) SaveWithFeedback(ctx context.Context, database TxBeginner, releaseID string, data []byte, sourceType string, feedback ScanFeedback) error {
	stored, err := s.Describe(data)
	if err != nil {
		return err
	}
	return s.bindWithFeedback(ctx, database, releaseID, data, stored, sourceType, feedback)
}

func (s *Store) RemoveWithFeedback(ctx context.Context, database TxBeginner, releaseID string, feedback ScanFeedback) error {
	return s.bindWithFeedback(ctx, database, releaseID, nil, Stored{}, "", feedback)
}

func (s *Store) bindWithFeedback(ctx context.Context, database TxBeginner, releaseID string, data []byte, stored Stored, sourceType string, feedback ScanFeedback) (err error) {
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	var binding Binding
	committed := false
	defer func() {
		tx.Rollback()
		if cleanupErr := s.CleanupBinding(context.WithoutCancel(ctx), database, binding, committed); cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
		}
	}()
	if err := writegate.Lock(ctx, tx); err != nil {
		return err
	}
	if feedback != nil {
		if err := feedback.CaptureArtworkBefore(ctx, tx, releaseID); err != nil {
			return err
		}
	}
	binding, err = s.Bind(ctx, tx, releaseID, data, stored, sourceType)
	if err != nil {
		return err
	}
	if err := fieldlayers.RefreshRelease(ctx, tx, releaseID); err != nil {
		return err
	}
	if feedback != nil {
		if err := feedback.CaptureArtworkAfter(ctx, tx, releaseID); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}

// Binding 记录绑定事务结束后需要核对引用的受管文件。
type Binding struct {
	previous, current string
	wrote             bool
}

// Bind 在持有目录写锁的事务内绑定或移除封面；文件写入后即使失败也返回清理信息。
func (s *Store) Bind(ctx context.Context, tx *sql.Tx, releaseID string, data []byte, stored Stored, sourceType string) (Binding, error) {
	binding := Binding{current: stored.Key}
	if _, err := tx.ExecContext(ctx, `SELECT id FROM releases WHERE id=$1::uuid FOR UPDATE`, releaseID); err != nil {
		return binding, err
	}
	err := tx.QueryRowContext(ctx, `SELECT storage_key FROM release_artworks WHERE release_id=$1::uuid`, releaseID).Scan(&binding.previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return binding, err
	}
	if stored.Key == "" {
		_, err = tx.ExecContext(ctx, `DELETE FROM release_artworks WHERE release_id=$1::uuid`, releaseID)
	} else {
		binding.wrote, err = s.WriteIfChanged(ctx, tx, data, stored)
		if err != nil {
			return binding, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO release_artworks(release_id,content_hash,mime_type,width,height,storage_key,source_type)
   VALUES($1::uuid,$2,$3,$4,$5,$6,$7) ON CONFLICT(release_id) DO UPDATE SET content_hash=EXCLUDED.content_hash,
   mime_type=EXCLUDED.mime_type,width=EXCLUDED.width,height=EXCLUDED.height,storage_key=EXCLUDED.storage_key,source_type=EXCLUDED.source_type`,
			releaseID, stored.Hash, stored.MIMEType, stored.Width, stored.Height, stored.Key, sourceType)
	}
	if err != nil {
		return binding, err
	}
	return binding, nil
}

// CleanupBinding 在提交或回滚后按最终引用关系清理被替换或未绑定的文件。
func (s *Store) CleanupBinding(ctx context.Context, db TxBeginner, b Binding, committed bool) error {
	if !committed {
		if b.wrote {
			return s.Discard(ctx, db, b.current)
		}
		return nil
	}
	if b.previous == b.current || !safeStorageKey(b.previous) {
		return nil
	}
	if err := s.Discard(ctx, db, b.previous); err != nil {
		if b.current == "" {
			return fmt.Errorf("remove released artwork: %w", err)
		}
		return fmt.Errorf("remove replaced artwork: %w", err)
	}
	return nil
}
