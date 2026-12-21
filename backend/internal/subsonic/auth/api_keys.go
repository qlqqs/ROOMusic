package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/identity"
)

var (
	ErrInvalidAPIKey   = errors.New("invalid API key")
	ErrConflictingAuth = errors.New("conflicting authentication mechanisms")
	ErrKeyName         = errors.New("invalid API key name")
)

type APIKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

type CreatedAPIKey struct {
	APIKey
	Secret string `json:"secret"`
}

func (s *Service) APIKeys(ctx context.Context, userID string) ([]APIKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,created_at,last_used_at FROM subsonic_api_keys WHERE user_id=$1 ORDER BY created_at DESC,id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []APIKey{}
	for rows.Next() {
		var key APIKey
		if err := rows.Scan(&key.ID, &key.Name, &key.CreatedAt, &key.LastUsedAt); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func (s *Service) CreateAPIKey(ctx context.Context, userID, name string) (CreatedAPIKey, error) {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 64 || strings.ContainsRune(name, 0) {
		return CreatedAPIKey{}, ErrKeyName
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return CreatedAPIKey{}, err
	}
	value := base64.RawURLEncoding.EncodeToString(raw[:])
	sealed, err := s.secrets.Seal(userID, "subsonic-api-key", []byte(value))
	if err != nil {
		return CreatedAPIKey{}, err
	}
	digest, err := s.keyDigest(value)
	if err != nil {
		return CreatedAPIKey{}, err
	}
	key := CreatedAPIKey{Secret: value}
	err = s.db.QueryRowContext(ctx, `INSERT INTO subsonic_api_keys(user_id,name,digest,ciphertext) VALUES($1,$2,$3,$4) RETURNING id,name,created_at,last_used_at`, userID, name, digest, sealed).Scan(&key.ID, &key.Name, &key.CreatedAt, &key.LastUsedAt)
	return key, err
}

func (s *Service) RevealAPIKey(ctx context.Context, userID, id string) (string, error) {
	var ciphertext []byte
	if err := s.db.QueryRowContext(ctx, `SELECT ciphertext FROM subsonic_api_keys WHERE user_id=$1 AND id=$2`, userID, id).Scan(&ciphertext); err != nil {
		return "", err
	}
	value, err := s.secrets.Open(userID, "subsonic-api-key", ciphertext)
	return string(value), err
}

func (s *Service) RevokeAPIKey(ctx context.Context, userID, id string) error {
	return s.db.QueryRowContext(ctx, `DELETE FROM subsonic_api_keys WHERE user_id=$1 AND id=$2 RETURNING id`, userID, id).Scan(&id)
}

// RevokeUserCredentials 在改密或重置密码的事务里删除该成员的全部 API 密钥；p 方式缓存由提交后的 Forget 清除。
func (s *Service) RevokeUserCredentials(ctx context.Context, tx *sql.Tx, userID string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM subsonic_api_keys WHERE user_id=$1`, userID)
	return err
}

func (s *Service) keyDigest(value string) ([]byte, error) {
	return s.secrets.Sign("", "subsonic-api-key-lookup", []byte(value))
}

func (s *Service) authenticateAPIKey(ctx context.Context, value string) (identity.User, error) {
	digest, err := s.keyDigest(value)
	if err != nil {
		return identity.User{}, err
	}
	var id, userID string
	var touch bool
	err = s.db.QueryRowContext(ctx, `SELECT id,user_id,last_used_at IS NULL OR last_used_at <= now()-interval '1 minute' FROM subsonic_api_keys WHERE digest=$1`, digest).Scan(&id, &userID, &touch)
	if errors.Is(err, sql.ErrNoRows) {
		return identity.User{}, ErrInvalidAPIKey
	}
	if err != nil {
		return identity.User{}, err
	}
	user, err := identity.EnabledUser(ctx, s.db, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return identity.User{}, ErrInvalidAPIKey
	}
	if err == nil && touch {
		_, err = s.db.ExecContext(ctx, `UPDATE subsonic_api_keys SET last_used_at=now() WHERE id=$1 AND (last_used_at IS NULL OR last_used_at <= now()-interval '1 minute')`, id)
	}
	return user, err
}
