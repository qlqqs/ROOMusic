package artwork

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
)

// TxBeginner 只描述封面关联短事务所需的数据库能力。
type TxBeginner interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

// Binding 记录绑定事务结束后需要核对引用的受管文件。
type Binding struct {
	previous string
}

// Bind 在调用方的目录事务内绑定或移除封面，仅在准备好的文件已被清理时补写。
func (s *Store) Bind(ctx context.Context, tx *sql.Tx, releaseID string, stored Stored, sourceType string) (Binding, error) {
	var binding Binding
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
		if !safeStorageKey(stored.Key) {
			return binding, errors.New("unsafe artwork storage key")
		}
		if stored.file == nil {
			return binding, errors.New("artwork not prepared")
		}
		if err = lockStorageKey(ctx, tx, stored.Key); err != nil {
			return binding, err
		}
		if !s.Exists(stored.Key) {
			repaired, err := s.publishFile(stored.Key, io.NewSectionReader(stored.file, 0, stored.size))
			if err != nil {
				return binding, err
			}
			if err = repaired.Close(); err != nil {
				return binding, err
			}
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
func (s *Store) CleanupBinding(ctx context.Context, db TxBeginner, stored Stored, b Binding, committed bool) (err error) {
	if stored.file != nil {
		defer func() { err = errors.Join(err, stored.file.Close()) }()
	}
	if !committed {
		if stored.file != nil {
			return s.Discard(ctx, db, stored.Key)
		}
		return nil
	}
	if b.previous == stored.Key || !safeStorageKey(b.previous) {
		return nil
	}
	if err := s.Discard(ctx, db, b.previous); err != nil {
		if stored.Key == "" {
			return fmt.Errorf("remove released artwork: %w", err)
		}
		return fmt.Errorf("remove replaced artwork: %w", err)
	}
	return nil
}
