package identity

import (
	"context"
	"database/sql"
)

// PasswordObserver 在已锁定账号的事务中接收已核对或即将生效的密码。
type PasswordObserver interface {
	ObservePassword(ctx context.Context, tx *sql.Tx, userID, password string) error
}

func observePassword(ctx context.Context, tx *sql.Tx, userID, password string, observers []PasswordObserver) error {
	for _, observer := range observers {
		if observer != nil {
			if err := observer.ObservePassword(ctx, tx, userID, password); err != nil {
				return err
			}
		}
	}
	return nil
}

// CredentialRevoker 撤销账号在其他能力里保管的长期凭据（Subsonic API 密钥、管家访问令牌）。
// 改密与重置密码的事务里调用，各自只写自己的表。
type CredentialRevoker interface {
	RevokeUserCredentials(ctx context.Context, tx *sql.Tx, userID string) error
}

// PasswordChangeHooks 是改密与重置密码事务里由装配方注入的回调，位置在新哈希写入之后、提交之前；
// 任何一个返回错误，整个事务回滚，密码也不变。
type PasswordChangeHooks struct {
	Observer PasswordObserver
	Revokers []CredentialRevoker
}

func (hooks PasswordChangeHooks) apply(ctx context.Context, tx *sql.Tx, userID, password string) error {
	if err := observePassword(ctx, tx, userID, password, []PasswordObserver{hooks.Observer}); err != nil {
		return err
	}
	for _, revoker := range hooks.Revokers {
		if err := revoker.RevokeUserCredentials(ctx, tx, userID); err != nil {
			return err
		}
	}
	return nil
}
