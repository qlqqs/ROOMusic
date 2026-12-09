package governance

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
)

// AutoFieldBatch 在同一发行的独立字段都写完后，一并发布投影并补齐操作后态。
type AutoFieldBatch struct {
	FieldChanges
	tx      *sql.Tx
	records []func() error
}

func CatalogWriteBatchContext(tx *sql.Tx) func(context.Context) context.Context {
	return writegate.BatchContext(tx)
}

func NewAutoFieldBatch(tx *sql.Tx) *AutoFieldBatch { return &AutoFieldBatch{tx: tx} }

func (b *AutoFieldBatch) Publish(ctx context.Context) error {
	if err := b.Refresh(ctx, b.tx); err != nil {
		return err
	}
	for _, finish := range b.records {
		if err := finish(); err != nil {
			return err
		}
	}
	return nil
}

func (s *fieldStorage) BatchFields(b *AutoFieldBatch, operation string) {
	s.batch = b
	s.operation = operation
}

func (s *fieldStorage) finishFields(ctx context.Context, release, track string, next map[string]*ownedAutoIntent, after func() (any, error)) (any, error) {
	if s.batch == nil {
		var err error
		if track != "" {
			_, artist := next["artist"]
			_, roles := next["role_credits"]
			err = refreshGovernedTrack(ctx, s.tx, release, track, artist || roles)
		} else {
			var changes FieldChanges
			for name := range next {
				changes.Add(release, track, name)
			}
			err = changes.Refresh(ctx, s.tx)
		}
		if err != nil {
			return nil, err
		}
		return after()
	}
	b := s.batch
	for name := range next {
		b.Add(release, track, name)
	}
	b.records = append(b.records, func() error {
		state, err := after()
		if err != nil {
			return err
		}
		raw, err := json.Marshal(state)
		if err != nil {
			return err
		}
		_, err = s.tx.ExecContext(ctx, `UPDATE operations SET after_state=$2::jsonb WHERE id=$1`, s.operation, raw)
		return err
	})
	return nil, nil
}
