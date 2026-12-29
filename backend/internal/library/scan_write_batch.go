package library

import (
	"context"
	"database/sql"
)

const (
	scanWriteBatchRows  = 256
	scanWriteBatchBytes = 4 << 20
)

// scanWriteBatch 攒下扫描中逐文件或逐候选产生的写入，攒够条数或字节后用一个短事务成批写入。
// 整批失败时按原次序逐条重写，只让写不进去的那条失败，结果与逐条写入相同。
type scanWriteBatch[T any] struct {
	// write 用一个短事务按次序写入；rollback 在该事务没有提交时撤回 write 的内存登记，可以为空。
	write    func(context.Context, []T) error
	rollback func()
	// settle 按次序收到每条的结果；返回错误时丢弃这批中尚未重写的条目。
	settle func(T, error) error
	items  []T
	bytes  int
}

func (batch *scanWriteBatch[T]) add(ctx context.Context, item T, bytes int) error {
	batch.items = append(batch.items, item)
	batch.bytes += bytes
	if len(batch.items) < scanWriteBatchRows && batch.bytes < scanWriteBatchBytes {
		return nil
	}
	return batch.flush(ctx)
}

// flush 写入已攒下的条目。扫描取消不打断写入：逐条写入时它们在取消前就已落库。
func (batch *scanWriteBatch[T]) flush(ctx context.Context) error {
	if len(batch.items) == 0 {
		return nil
	}
	// 先清空再写，settle 里再次调用 flush 时不会重复处理本批。
	items := batch.items
	batch.items, batch.bytes = nil, 0
	err := batch.commit(ctx, items)
	for i, item := range items {
		result := err
		if err != nil && len(items) > 1 {
			result = batch.commit(ctx, items[i:i+1])
		}
		if err := batch.settle(item, result); err != nil {
			return err
		}
	}
	return nil
}

func (batch *scanWriteBatch[T]) commit(ctx context.Context, items []T) error {
	err := batch.write(ctx, items)
	if err != nil && batch.rollback != nil {
		batch.rollback()
	}
	return err
}

// asyncBatchWrite 让批次在异步提交的短事务里写入，用于丢失后可以重新得到的暂存和缓存。
func asyncBatchWrite[T any](executor scanExecutor, write func(context.Context, *sql.Tx, []T) error) func(context.Context, []T) error {
	return func(ctx context.Context, items []T) error {
		return withAsyncCommit(ctx, executor, func(txCtx context.Context, tx *sql.Tx) error {
			return write(txCtx, tx, items)
		})
	}
}
