package scrobbling

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
)

var ErrConflict = errors.New("idempotency_conflict")

type Change struct {
	Action          string `json:"-"`
	Token           string `json:"token,omitempty"`
	State           string `json:"state,omitempty"`
	BaseURL         string `json:"base_url,omitempty"`
	APIKey          string `json:"api_key,omitempty"`
	SharedSecret    string `json:"shared_secret,omitempty"`
	PlaylistsPublic *bool  `json:"playlists_public,omitempty"`
}

func (s *Service) Apply(ctx context.Context, user, role, key string, c Change) error {
	_, err := s.ApplyWithResponse(ctx, user, role, key, c)
	return err
}

type ChangeResponse struct {
	Status int
	Body   json.RawMessage
}

func (s *Service) ApplyWithResponse(ctx context.Context, user, role, key string, c Change) (ChangeResponse, error) {
	var result ChangeResponse
	if key == "" || len(key) > 256 {
		return result, ErrInvalid
	}
	body, err := json.Marshal(c)
	if err != nil {
		return result, err
	}
	sig, err := s.secrets.Sign(user, "scrobble.request."+c.Action, body)
	if err != nil {
		return result, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// SCRB 为听歌同步的幂等锁类别。同键请求等锁后再读已提交的完整收据。
	const lockClass = 0x53435242
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1::int,hashtext($2::text || ':' || $3::text))`, lockClass, user, key); err != nil {
		return result, err
	}
	var prev []byte
	err = tx.QueryRowContext(ctx, `SELECT signature,response_status,response_body FROM scrobble_receipts WHERE user_id=$1 AND request_key=$2`, user, key).Scan(&prev, &result.Status, &result.Body)
	if err == nil {
		if !hmac.Equal(prev, sig) {
			return ChangeResponse{}, ErrConflict
		}
		return result, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ChangeResponse{}, err
	}
	out, err := s.applyChange(ctx, tx, user, role, c)
	if err != nil {
		return ChangeResponse{}, err
	}
	result.Status = http.StatusOK
	result.Body, err = json.Marshal(out)
	if err != nil {
		return ChangeResponse{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO scrobble_receipts(user_id,request_key,signature,response_status,response_body) VALUES($1,$2,$3,$4,$5)`, user, key, sig, result.Status, string(result.Body)); err != nil {
		return ChangeResponse{}, err
	}
	if err = tx.Commit(); err != nil {
		return ChangeResponse{}, err
	}
	return result, nil
}

func (s *Service) applyChange(ctx context.Context, tx *sql.Tx, user, role string, c Change) (any, error) {
	var err error
	switch c.Action {
	case "complete":
		err = s.complete(ctx, tx, user, c.Token, c.State)
	case "connect":
		err = s.connectListenBrainz(ctx, tx, user, role, c.Token, c.BaseURL)
	case "settings":
		if c.PlaylistsPublic == nil {
			return nil, ErrInvalid
		}
		var id string
		err = tx.QueryRowContext(ctx, `UPDATE scrobble_accounts SET playlists_public=$2
			WHERE user_id=$1 AND service='listenbrainz' RETURNING id`, user, *c.PlaylistsPublic).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrDisconnected
		}
	case "disconnect.lastfm":
		err = s.disconnect(ctx, tx, user, LastFM)
	case "disconnect.listenbrainz":
		err = s.disconnect(ctx, tx, user, ListenBrainz)
	case "set_key", "clear_key":
		if role != "admin" {
			return nil, ErrInvalid
		}
		err = s.setKeys(ctx, tx, c.APIKey, c.SharedSecret, c.Action == "clear_key")
		if err != nil {
			return nil, err
		}
		return s.keys(ctx, tx)
	default:
		return nil, ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	return s.status(ctx, tx, user)
}
