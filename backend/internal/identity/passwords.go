package identity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

var (
	ErrInvalidPassword      = errors.New("password does not meet the rules")
	ErrWrongCurrentPassword = errors.New("current password is incorrect")
	ErrUserNotFound         = errors.New("user not found")
	ErrSessionEnded         = errors.New("session is no longer active")
)

// PasswordRuleText 是新密码规则的双语提示。
var PasswordRuleText = i18n.Tf("新密码须为 %d 至 %d 个字符，可使用英文字母、数字或符号。",
	"The new password must be %d to %d characters and use only letters, numbers, and symbols.", MinPasswordLength, MaxPasswordLength)

// PasswordRuleMessage 是命令行使用的新密码规则提示。
var PasswordRuleMessage = PasswordRuleText.Zh

// PasswordHashError 区分哈希生成失败与数据库错误，供传输层映射为 500。
type PasswordHashError struct{ Err error }

func (e *PasswordHashError) Error() string { return "generate password hash: " + e.Err.Error() }
func (e *PasswordHashError) Unwrap() error { return e.Err }

// ResetResult 报告被重置账号是否停用；重置不改变停用状态。
type ResetResult struct{ Disabled bool }

// ChangeOwnPassword 验证当前密码，原子修改密码并保留当前会话、撤销其他会话；hooks 在同一事务里撤销其他长期凭据。
func ChangeOwnPassword(ctx context.Context, db *sql.DB, throttle *LoginThrottle, userID string, sessionTokenHash []byte, current, next string, hooks PasswordChangeHooks) error {
	if !ValidPassword(next) {
		return ErrInvalidPassword
	}
	previousHash, err := checkCurrentPassword(ctx, db, throttle, userID, current)
	if err != nil {
		return err
	}
	hash, err := HashPassword(next)
	if err != nil {
		return &PasswordHashError{Err: err}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin password change: %w", err)
	}
	defer tx.Rollback()
	// 慢哈希在事务外完成；锁定用户和当前会话后，再检查期间是否发生了变化。
	var lockedHash string
	err = tx.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id=$1::uuid AND disabled_at IS NULL FOR UPDATE`, userID).Scan(&lockedHash)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSessionEnded
	}
	if err != nil {
		return fmt.Errorf("lock password user: %w", err)
	}
	if err := lockOwnSessionTx(ctx, tx, userID, sessionTokenHash); err != nil {
		return err
	}
	if lockedHash != previousHash {
		return ErrWrongCurrentPassword
	}
	if err := setPasswordTx(ctx, tx, userID, hash, sessionTokenHash); err != nil {
		return err
	}
	if err := hooks.apply(ctx, tx, userID, next); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit password change: %w", err)
	}
	return nil
}

// ChangeAdminOwnPassword 修改管理员自己的密码，不核对旧密码并保留当前会话。
func ChangeAdminOwnPassword(ctx context.Context, db *sql.DB, userID string, sessionTokenHash []byte, next string, hooks PasswordChangeHooks) error {
	if !ValidPassword(next) {
		return ErrInvalidPassword
	}
	hash, err := HashPassword(next)
	if err != nil {
		return &PasswordHashError{Err: err}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin password change: %w", err)
	}
	defer tx.Rollback()
	var active int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE id=$1::uuid AND disabled_at IS NULL FOR UPDATE`, userID).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSessionEnded
	}
	if err != nil {
		return fmt.Errorf("lock password user: %w", err)
	}
	if err := lockOwnSessionTx(ctx, tx, userID, sessionTokenHash); err != nil {
		return err
	}
	if err := setPasswordTx(ctx, tx, userID, hash, sessionTokenHash); err != nil {
		return err
	}
	if err := hooks.apply(ctx, tx, userID, next); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit password change: %w", err)
	}
	return nil
}

func lockOwnSessionTx(ctx context.Context, tx *sql.Tx, userID string, sessionTokenHash []byte) error {
	var active int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE user_id=$1::uuid AND token_hash=$2 AND revoked_at IS NULL AND expires_at>NOW() FOR UPDATE`, userID, sessionTokenHash).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSessionEnded
	}
	if err != nil {
		return fmt.Errorf("lock password session: %w", err)
	}
	return nil
}

// ResetPassword 按用户 ID 重置密码，同时撤销该用户的所有会话；hooks 在同一事务里撤销其他长期凭据。
func ResetPassword(ctx context.Context, db *sql.DB, userID, next string, hooks PasswordChangeHooks) (ResetResult, error) {
	return resetPassword(ctx, db, userID, next, false, hooks)
}

// ResetPasswordByUsername 精确匹配用户名并重置密码，同时撤销所有会话；命令行恢复用，hooks 在同一事务里撤销其他长期凭据。
func ResetPasswordByUsername(ctx context.Context, db *sql.DB, username, next string, hooks PasswordChangeHooks) (ResetResult, error) {
	return resetPassword(ctx, db, username, next, true, hooks)
}

func resetPassword(ctx context.Context, db *sql.DB, target, next string, byUsername bool, hooks PasswordChangeHooks) (ResetResult, error) {
	var result ResetResult
	if !ValidPassword(next) {
		return result, ErrInvalidPassword
	}
	hash, err := HashPassword(next)
	if err != nil {
		return result, &PasswordHashError{Err: err}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, fmt.Errorf("begin password reset: %w", err)
	}
	defer tx.Rollback()
	userID := target
	if byUsername {
		err = tx.QueryRowContext(ctx, `SELECT id::text,disabled_at IS NOT NULL FROM users WHERE username=$1 FOR UPDATE`, target).Scan(&userID, &result.Disabled)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT id::text,disabled_at IS NOT NULL FROM users WHERE id=$1::uuid FOR UPDATE`, target).Scan(&userID, &result.Disabled)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ResetResult{}, ErrUserNotFound
	}
	if err != nil {
		return ResetResult{}, fmt.Errorf("lock password reset user: %w", err)
	}
	if err := setPasswordTx(ctx, tx, userID, hash, nil); err != nil {
		return ResetResult{}, err
	}
	if err := hooks.apply(ctx, tx, userID, next); err != nil {
		return ResetResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return ResetResult{}, fmt.Errorf("commit password reset: %w", err)
	}
	return result, nil
}

// setPasswordTx 在调用方已锁定用户后更新密码，并按需保留一个会话。
func setPasswordTx(ctx context.Context, tx *sql.Tx, userID, hash string, keepTokenHash []byte) error {
	result, err := tx.ExecContext(ctx, `UPDATE users SET password_hash=$2 WHERE id=$1::uuid`, userID, hash)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count password updates: %w", err)
	}
	if affected != 1 {
		return fmt.Errorf("update password affected %d users: %w", affected, sql.ErrNoRows)
	}
	if keepTokenHash == nil {
		_, err = tx.ExecContext(ctx, `UPDATE sessions SET revoked_at=NOW() WHERE user_id=$1::uuid AND revoked_at IS NULL`, userID)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE sessions SET revoked_at=NOW() WHERE user_id=$1::uuid AND revoked_at IS NULL AND token_hash<>$2`, userID, keepTokenHash)
	}
	if err != nil {
		return fmt.Errorf("revoke password sessions: %w", err)
	}
	return nil
}

// checkCurrentPassword 核对当前密码；核对结束即释放限速名额，正确时清除失败计数。
func checkCurrentPassword(ctx context.Context, db *sql.DB, throttle *LoginThrottle, userID, current string) (string, error) {
	var previousHash string
	err := db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id=$1::uuid AND disabled_at IS NULL`, userID).Scan(&previousHash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrSessionEnded
	}
	if err != nil {
		return "", fmt.Errorf("read current password: %w", err)
	}
	attempt, err := throttle.BeginPassword(ctx, userID, passwordFingerprint(previousHash))
	if err != nil {
		return "", err
	}
	if !VerifyPassword(previousHash, current) {
		attempt.Failed()
		return "", ErrWrongCurrentPassword
	}
	attempt.Succeeded()
	return previousHash, nil
}

// ConfirmPassword 使用本人改密的限流与会话复核，在同一事务内通知观察者。
func ConfirmPassword(ctx context.Context, db *sql.DB, throttle *LoginThrottle, userID string, tokenHash []byte, password string, onVerified func(context.Context, *sql.Tx, string, string) error) error {
	hash, err := checkCurrentPassword(ctx, db, throttle, userID, password)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := lockVerifiedPassword(ctx, tx, userID, hash); err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			return ErrWrongCurrentPassword
		}
		return err
	}
	if err := lockOwnSessionTx(ctx, tx, userID, tokenHash); err != nil {
		return err
	}
	if err := onVerified(ctx, tx, userID, password); err != nil {
		return err
	}
	return tx.Commit()
}
