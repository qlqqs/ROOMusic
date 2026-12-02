package scrobbling

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/secret"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

var errUnmapped = errors.New("recording_unmapped")

type lookupKey struct{ base, digest string }
type lookupEntry struct {
	mbid    string
	expires time.Time
}

func (t track) digest() string {
	b, _ := json.Marshal([3]string{t.artist, t.title, t.album})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (s *Sender) brainzCall(ctx context.Context, tx *sql.Tx, a account, token, path string, body, result any) error {
	base, role := s.brainzEndpoint(a.base, a.role)
	method := http.MethodGet
	var raw []byte
	if body != nil {
		method = http.MethodPost
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(raw))
	if err != nil {
		return ErrUnavailable
	}
	req.Header.Set("Authorization", "Token "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return s.request(ctx, tx, role, req, result, false)
}

func (s *Sender) brainzWrite(ctx context.Context, tx *sql.Tx, a account, token, path string, body any) error {
	var r struct {
		Status string `json:"status"`
	}
	err := s.brainzCall(ctx, tx, a, token, path, body, &r)
	if err == nil && r.Status != "ok" {
		return ErrUnavailable
	}
	return err
}

func (s *Sender) recordingMBID(ctx context.Context, tx *sql.Tx, a account, token string, t track) (string, error) {
	if uuid.Valid(t.recordingMBID) {
		return t.recordingMBID, nil
	}
	key := lookupKey{a.base, t.digest()}
	now := time.Now()
	if v, ok := s.lookupCache[key]; ok && v.expires.After(now) {
		return v.mbid, nil
	}
	q := url.Values{"artist_name": {t.artist}, "recording_name": {t.title}, "release_name": {t.album}}
	var r struct {
		MBID string `json:"recording_mbid"`
	}
	err := s.brainzCall(ctx, tx, a, token, "/1/metadata/lookup/?"+q.Encode(), nil, &r)
	if errors.Is(err, errRemoteMissing) || errors.Is(err, errListenRejected) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if r.MBID != "" && !uuid.Valid(r.MBID) {
		return "", ErrUnavailable
	}
	if r.MBID != "" {
		if len(s.lookupCache) >= 12000 {
			clear(s.lookupCache)
		}
		s.lookupCache[key] = lookupEntry{r.MBID, now.Add(10 * time.Minute)}
	}
	return r.MBID, nil
}

func recordFailure(ctx context.Context, tx *sql.Tx, a account, cause error) error {
	if errors.Is(cause, ErrCredential) || errors.Is(cause, secret.ErrCannotOpen) || errors.Is(cause, ErrMissing) {
		_, err := tx.ExecContext(ctx, `UPDATE scrobble_accounts SET state='reauth_required',last_error='invalid_credential' WHERE id=$1`, a.id)
		return err
	}
	code := "upstream_unavailable"
	if errors.Is(cause, errListenRejected) {
		code = "upstream_rejected"
	}
	if errors.Is(cause, errUnmapped) {
		code = "recording_unmapped"
	}
	var delay float64
	var retry *retryError
	if errors.As(cause, &retry) {
		delay = retry.delay.Seconds()
	}
	_, err := tx.ExecContext(ctx, `UPDATE scrobble_accounts SET last_error=$2,
	    next_attempt_at=CASE WHEN $3::float8>0 THEN clock_timestamp()+$3*interval '1 second' ELSE next_attempt_at END
	    WHERE id=$1`, a.id, code, delay)
	return err
}

func (s *Sender) sendPersonal(ctx context.Context, tx *sql.Tx, a account, playlist bool) error {
	table, col := "scrobble_love_queue", "track_id"
	if playlist {
		table, col = "scrobble_playlist_queue", "playlist_id"
	}
	var id string
	err := tx.QueryRowContext(ctx, `SELECT `+col+` FROM `+table+` WHERE account_id=$1 AND next_attempt_at<=now()
		ORDER BY next_attempt_at,`+col+` LIMIT 1 FOR UPDATE SKIP LOCKED`, a.id).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	token, err := s.secrets.Open(a.user, "scrobble."+a.service, a.credential)
	if err == nil {
		if playlist {
			err = s.syncPlaylist(ctx, tx, a, string(token), id)
		} else {
			err = s.syncLove(ctx, tx, a, string(token), id)
		}
	}
	where := ` WHERE account_id=$1 AND ` + col + `=$2`
	if errors.Is(err, errPlaylistContinues) {
		return nil
	}
	if err == nil {
		if _, err = tx.ExecContext(ctx, `DELETE FROM `+table+where, a.id, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE scrobble_accounts SET last_sent_at=now(),last_error=NULL WHERE id=$1`, a.id)
		return err
	}
	if errors.Is(err, ErrCredential) || errors.Is(err, secret.ErrCannotOpen) || errors.Is(err, ErrMissing) {
		return recordFailure(ctx, tx, a, err)
	}
	long := errors.Is(err, errUnmapped) || errors.Is(err, errListenRejected)
	var retry *retryError
	var delay float64
	if errors.As(err, &retry) {
		delay = retry.delay.Seconds()
	}
	if err = recordFailure(ctx, tx, a, err); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE `+table+` SET attempts=attempts+1,
		next_attempt_at=greatest((SELECT next_attempt_at FROM scrobble_accounts WHERE id=$1),
		clock_timestamp()+interval '1 second' * CASE WHEN $4::float8>0 THEN $4 WHEN $3 THEN least(86400,600*power(2,least(attempts,8)))
		ELSE least(3600,30*power(2,least(attempts,7))) END)`+where, a.id, id, long, delay)
	return err
}

type feedback struct {
	MBID  string `json:"recording_mbid,omitempty"`
	MSID  string `json:"recording_msid,omitempty"`
	Score int    `json:"score"`
}

func (s *Sender) syncLove(ctx context.Context, tx *sql.Tx, a account, token, id string) error {
	var want, known bool
	var artist, title string
	var f feedback
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM favorite_tracks WHERE user_id=$1 AND track_id=$4),
		r.track_id IS NOT NULL,coalesce(r.recording_mbid::text,''),coalesce(r.recording_msid::text,''),
		coalesce(r.artist,''),coalesce(r.title,'') FROM (SELECT 1) seed LEFT JOIN scrobble_remote_loves r
		ON (r.user_id,r.service,r.remote_username,r.track_id)=($1,$2,$3,$4)`, a.user, a.service, a.remote, id).Scan(&want, &known, &f.MBID, &f.MSID, &artist, &title)
	if err != nil || want == known {
		return err
	}
	if !want {
		// 合并曲目时旧、新曲目可以指向同一颗远端红心。
		var shared bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM scrobble_remote_loves r
			JOIN favorite_tracks f USING(user_id,track_id)
			WHERE r.user_id=$1 AND r.service=$2 AND r.remote_username=$3 AND r.track_id<>$4 AND
			(r.recording_mbid=nullif($5,'')::uuid OR r.recording_msid=nullif($6,'')::uuid OR
			(r.service='lastfm' AND (r.artist,r.title)=($7,$8))))`, a.user, a.service, a.remote, id, f.MBID, f.MSID, artist, title).Scan(&shared)
		if err != nil {
			return err
		}
		if shared {
			return forgetLove(ctx, tx, a, id)
		}
	}
	if want {
		items, _, err := metadataFor(ctx, tx, []track{{trackID: id}}, true)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return errUnmapped
		}
		t := items[0]
		artist, title = t.artist, t.title
		f.Score = 1
		if a.service == ListenBrainz {
			f.MBID, err = s.recordingMBID(ctx, tx, a, token, t)
			if err != nil {
				return err
			}
			if f.MBID == "" {
				err = tx.QueryRowContext(ctx, `SELECT recording_msid FROM listenbrainz_msids
					WHERE user_id=$1 AND remote_username=$2 AND track_id=$3 AND metadata_digest=$4`, a.user, a.remote, id, t.digest()).Scan(&f.MSID)
				if errors.Is(err, sql.ErrNoRows) {
					return errUnmapped
				}
				if err != nil {
					return err
				}
			}
		}
	}
	if a.service == ListenBrainz {
		err = s.brainzWrite(ctx, tx, a, token, "/1/feedback/recording-feedback", f)
	} else {
		k, e := s.loadKeys(ctx, tx, "")
		if e != nil {
			return e
		}
		if k.source == "missing" {
			return ErrMissing
		}
		method := "track.unlove"
		if want {
			method = "track.love"
		}
		_, err = s.lastCall(ctx, k, url.Values{"method": {method}, "sk": {token}, "artist": {artist}, "track": {title}})
	}
	if err != nil {
		return err
	}
	if !want {
		return forgetLove(ctx, tx, a, id)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO scrobble_remote_loves(user_id,service,remote_username,track_id,recording_mbid,recording_msid,artist,title)
			VALUES($1,$2,$3,$4,nullif($5,'')::uuid,nullif($6,'')::uuid,$7,$8)`, a.user, a.service, a.remote, id, f.MBID, f.MSID, artist, title)
	return err
}
func forgetLove(ctx context.Context, tx *sql.Tx, a account, id string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM scrobble_remote_loves WHERE user_id=$1 AND service=$2 AND remote_username=$3 AND track_id=$4`, a.user, a.service, a.remote, id)
	return err
}
