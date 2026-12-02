// Package scrobbling 管理成员授权、待发听歌记录和正在播放通知。
package scrobbling

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/secret"
)

const (
	LastFM               = "lastfm"
	ListenBrainz         = "listenbrainz"
	listenBrainzOfficial = "https://api.listenbrainz.org"
)

var (
	ErrInvalid      = errors.New("invalid_input")
	ErrState        = errors.New("invalid_state")
	ErrMissing      = errors.New("lastfm_unavailable")
	ErrDisconnected = errors.New("not_connected")
	ErrCredential   = errors.New("invalid_credential")
	ErrUnavailable  = errors.New("upstream_unavailable")
)

type Service struct {
	db      *sql.DB
	secrets *secret.Store
	client  func(context.Context, *sql.Tx, string) (*http.Client, error)
	mock    string
	logger  *slog.Logger
	rates   addressLimits
}

func New(db *sql.DB, secrets *secret.Store, client func(context.Context, *sql.Tx, string) (*http.Client, error), mock string, logger *slog.Logger) *Service {
	return &Service{db: db, secrets: secrets, client: client, mock: strings.TrimRight(mock, "/"), logger: logger}
}

type AccountStatus struct {
	Connected        bool       `json:"connected"`
	State            string     `json:"state"`
	RemoteUsername   *string    `json:"remote_username"`
	BaseURL          *string    `json:"base_url"`
	LastSentAt       *time.Time `json:"last_sent_at"`
	LastError        *string    `json:"last_error"`
	Pending          int64      `json:"pending"`
	PendingHistory   int64      `json:"pending_history"`
	PendingLoves     int64      `json:"pending_loves"`
	PendingPlaylists int64      `json:"pending_playlists"`
	PlaylistsPublic  *bool      `json:"playlists_public,omitempty"`
	Available        *bool      `json:"available,omitempty"`
}

type Status map[string]AccountStatus

func (s *Service) Status(ctx context.Context, user string) (Status, error) {
	return s.status(ctx, s.db, user)
}

type statusReader interface {
	dbReader
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Service) status(ctx context.Context, q statusReader, user string) (Status, error) {
	key, err := s.loadKeys(ctx, q, "")
	if err != nil {
		return nil, err
	}
	available := key.source != "missing"
	result := Status{LastFM: {State: "disconnected", Available: &available}, ListenBrainz: {State: "disconnected", PlaylistsPublic: new(bool)}}
	rows, err := q.QueryContext(ctx, `SELECT service,state,remote_username,base_url,last_sent_at,last_error,
	plays.live,plays.history,
	(SELECT count(*) FROM scrobble_love_queue WHERE account_id=a.id),
	(SELECT count(*) FROM scrobble_playlist_queue WHERE account_id=a.id),
	CASE WHEN service='listenbrainz' THEN playlists_public END
	FROM scrobble_accounts a CROSS JOIN LATERAL
	(SELECT count(*) FILTER (WHERE NOT history) live,count(*) FILTER (WHERE history) history
	 FROM scrobble_queue WHERE account_id=a.id) plays WHERE user_id=$1`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var a AccountStatus
		if err := rows.Scan(&name, &a.State, &a.RemoteUsername, &a.BaseURL, &a.LastSentAt, &a.LastError, &a.Pending,
			&a.PendingHistory, &a.PendingLoves, &a.PendingPlaylists, &a.PlaylistsPublic); err != nil {
			return nil, err
		}
		a.Available = result[name].Available
		a.Connected = true
		result[name] = a
	}
	return result, rows.Err()
}

type dbReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type appKeys struct{ api, secret, source string }
type KeyStatus struct {
	Source         string `json:"source"`
	APILastFour    string `json:"api_key_last_four"`
	SecretLastFour string `json:"shared_secret_last_four"`
}

func (s *Service) loadKeys(ctx context.Context, q dbReader, lock string) (appKeys, error) {
	var a, b []byte
	err := q.QueryRowContext(ctx, "SELECT custom_key,custom_secret FROM scrobble_lastfm_settings WHERE singleton "+lock).Scan(&a, &b)
	if err != nil {
		return appKeys{}, err
	}
	if a == nil {
		if bundledAPIKey != "" && bundledSharedSecret != "" {
			return appKeys{bundledAPIKey, bundledSharedSecret, "bundled"}, nil
		}
		return appKeys{source: "missing"}, nil
	}
	api, err := s.secrets.Open("instance", "scrobble.lastfm.api", a)
	if err != nil {
		return appKeys{}, err
	}
	shared, err := s.secrets.Open("instance", "scrobble.lastfm.secret", b)
	return appKeys{string(api), string(shared), "custom"}, err
}

func (s *Service) Keys(ctx context.Context) (KeyStatus, error) {
	return s.keys(ctx, s.db)
}

func (s *Service) keys(ctx context.Context, q dbReader) (KeyStatus, error) {
	k, err := s.loadKeys(ctx, q, "")
	return KeyStatus{k.source, secret.LastFour(k.api), secret.LastFour(k.secret)}, err
}

func (s *Service) setKeys(ctx context.Context, tx *sql.Tx, api, shared string, clear bool) error {
	if !clear && (!validSecret(api) || !validSecret(shared)) {
		return ErrInvalid
	}
	old, err := s.loadKeys(ctx, tx, "FOR UPDATE")
	if err != nil && !errors.Is(err, secret.ErrCannotOpen) {
		return err
	}
	if err == nil && (clear && old.source != "custom" || !clear && old.source == "custom" && old.api == api && old.secret == shared) {
		return nil
	}
	var a, b []byte
	if !clear {
		a, err = s.secrets.Seal("instance", "scrobble.lastfm.api", []byte(api))
		if err != nil {
			return err
		}
		b, err = s.secrets.Seal("instance", "scrobble.lastfm.secret", []byte(shared))
		if err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE scrobble_lastfm_settings SET custom_key=$1, custom_secret=$2`, a, b); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE scrobble_accounts SET state='reauth_required',last_error='app_key_changed' WHERE service='lastfm'`); err != nil {
		return err
	}
	return nil
}

func validSecret(s string) bool {
	return s != "" && len(s) <= 4096 && strings.IndexFunc(s, func(r rune) bool { return r <= 32 || r == 127 }) < 0
}

func (s *Service) Authorize(ctx context.Context, user, origin string) (string, error) {
	k, err := s.loadKeys(ctx, s.db, "")
	if err != nil {
		return "", err
	}
	if k.source == "missing" {
		return "", ErrMissing
	}
	expires := strconv.FormatInt(time.Now().Add(10*time.Minute).Unix(), 10)
	sig, err := s.secrets.Sign(user, "scrobble.lastfm.state", []byte(expires+"."+k.api))
	if err != nil {
		return "", err
	}
	state := expires + "." + base64.RawURLEncoding.EncodeToString(sig)
	return s.authorizationURL(k.api, origin+"/settings/account?"+url.Values{"lastfm": {"callback"}, "state": {state}}.Encode()), nil
}

func (s *Service) complete(ctx context.Context, tx *sql.Tx, user, token, state string) error {
	if !validSecret(token) {
		return ErrInvalid
	}
	k, err := s.loadKeys(ctx, tx, "FOR SHARE")
	if err != nil {
		return err
	}
	if k.source == "missing" {
		return ErrMissing
	}
	exp, mac, _ := strings.Cut(state, ".")
	end, parseErr := strconv.ParseInt(exp, 10, 64)
	signature, decodeErr := base64.RawURLEncoding.Strict().DecodeString(mac)
	if parseErr != nil || decodeErr != nil || end <= time.Now().Unix() {
		return ErrState
	}
	want, err := s.secrets.Sign(user, "scrobble.lastfm.state", []byte(exp+"."+k.api))
	if err != nil {
		return err
	}
	if !hmac.Equal(signature, want) {
		return ErrState
	}
	session, err := s.session(ctx, k, token)
	if err != nil {
		return err
	}
	return s.save(ctx, tx, user, LastFM, nil, session.Name, session.Key)
}

func (s *Service) save(ctx context.Context, tx *sql.Tx, user, name string, base *string, remote, credential string) error {
	cipher, err := s.secrets.Seal(user, "scrobble."+name, []byte(credential))
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(1396920898,hashtext($1))`, user); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO scrobble_accounts(user_id,service,credential,base_url,remote_username,connected_at) VALUES($1,$2,$3,$4,$5,clock_timestamp())
	ON CONFLICT(user_id,service) DO UPDATE SET credential=EXCLUDED.credential,base_url=EXCLUDED.base_url,remote_username=EXCLUDED.remote_username,
	last_sent_at=CASE WHEN scrobble_accounts.remote_username=EXCLUDED.remote_username THEN scrobble_accounts.last_sent_at END,
	state='active',last_error=NULL,next_attempt_at='-infinity',connected_at=EXCLUDED.connected_at`, user, name, cipher, base, remote)
	return err
}

func (s *Service) connectListenBrainz(ctx context.Context, tx *sql.Tx, user, role, token, base string) error {
	if !validSecret(token) {
		return ErrInvalid
	}
	if base == "" {
		base = listenBrainzOfficial
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || (u.Scheme != "https" && u.Scheme != "http") {
		return ErrInvalid
	}
	base = strings.TrimRight(u.String(), "/")
	remote, err := s.validate(ctx, tx, role, base, token)
	if err != nil {
		return err
	}
	return s.save(ctx, tx, user, ListenBrainz, &base, remote, token)
}

func (s *Service) disconnect(ctx context.Context, tx *sql.Tx, user, name string) error {
	if name != LastFM && name != ListenBrainz {
		return ErrInvalid
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM scrobble_accounts WHERE user_id=$1 AND service=$2", user, name)
	return err
}
