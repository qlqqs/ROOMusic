package auth

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

var ErrMissingCredentials = errors.New("missing required credentials")

// Authenticate 只校验客户端凭据；登录会话与令牌认证用的副本由网页入口创建。
func (s *Service) Authenticate(ctx context.Context, request protocol.Request, source string) (identity.User, error) {
	if err := s.RequireEnabled(ctx); err != nil {
		return identity.User{}, err
	}
	params := request.Values
	if params.Has("apiKey") {
		if params.Has("u") || params.Has("p") || params.Has("t") || params.Has("s") {
			return identity.User{}, ErrConflictingAuth
		}
		if params.Get("v") == "" || params.Get("c") == "" {
			return identity.User{}, ErrMissingCredentials
		}
		return s.authenticateAPIKey(ctx, params.Get("apiKey"))
	}
	if !request.HasCredentials() {
		return identity.User{}, ErrMissingCredentials
	}
	username, password := params.Get("u"), params.Get("p")
	if password == "" {
		user, _, _, err := identity.CheckLogin(ctx, s.db, s.throttle, username, source, "", nil, func(user identity.User, _ string) (bool, error) {
			return s.verifyToken(ctx, user.ID, params.Get("t"), params.Get("s"))
		})
		return user, err
	}
	// enc: 后不是合法 hex 时按密码错误处理；保留原文，合并键不会与解码后的合法密码相同。
	malformed := false
	if encoded, ok := strings.CutPrefix(password, "enc:"); ok {
		if decoded, err := hex.DecodeString(encoded); err == nil {
			password = string(decoded)
		} else {
			malformed = true
		}
	}
	// 同一来源、同一组凭据的并发请求合并为一次核对；共享的核对不随单个请求取消。
	digest := sha256.Sum256([]byte(password))
	key := source + "\x00" + username + "\x00" + hex.EncodeToString(digest[:])
	result, err, _ := s.flights.Do(key, func() (any, error) {
		user, _, _, err := identity.CheckLogin(context.WithoutCancel(ctx), s.db, s.throttle, username, source, password,
			func(user identity.User, hash string) bool { return !malformed && s.cache.hit(user.ID, hash, password) },
			func(user identity.User, hash string) (bool, error) {
				return !malformed && s.cache.verify(user.ID, hash, password), nil
			})
		return user, err
	})
	if err != nil {
		return identity.User{}, err
	}
	return result.(identity.User), nil
}

func (s *Service) verifyToken(ctx context.Context, id, token, salt string) (bool, error) {
	var sealed []byte
	err := s.db.QueryRowContext(ctx, "SELECT sealed FROM subsonic_credentials WHERE user_id=$1", id).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	plaintext, err := s.secrets.Open(id, passwordPurpose, sealed)
	if err != nil {
		return false, nil
	}
	digest := md5.Sum(append(plaintext, salt...))
	supplied, err := hex.DecodeString(token)
	return err == nil && subtle.ConstantTimeCompare(digest[:], supplied) == 1, nil
}
