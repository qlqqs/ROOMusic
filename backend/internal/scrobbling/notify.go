package scrobbling

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

func (s *Sender) listen(ctx context.Context, wake chan<- struct{}) {
	for ctx.Err() == nil {
		s.listenOnce(ctx, wake)
		select {
		case <-ctx.Done():
			return
		case <-time.After(15 * time.Second):
		}
	}
}
func (s *Sender) listenOnce(ctx context.Context, wake chan<- struct{}) {
	// 独立的 LISTEN 连接不占用业务池，也不会将监听状态归还连接池。
	poolConn, err := s.db.Conn(ctx)
	if err != nil {
		return
	}
	var cfg *pgx.ConnConfig
	err = poolConn.Raw(func(raw any) error {
		if c, ok := raw.(*stdlib.Conn); ok {
			cfg = c.Conn().Config()
		}
		return nil
	})
	poolConn.Close()
	if err != nil || cfg == nil {
		return
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return
	}
	defer conn.Close(context.Background())
	if _, err = conn.Exec(ctx, "LISTEN roomusic_scrobble"); err != nil {
		return
	}
	for {
		select {
		case wake <- struct{}{}:
		default:
		}
		if _, err = conn.WaitForNotification(ctx); err != nil {
			return
		}
	}
}
