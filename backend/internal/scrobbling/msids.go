package scrobbling

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func (s *Sender) recordDelivered(ctx context.Context, tx *sql.Tx, a account, items []track, ids []string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO scrobble_delivered(user_id,service,remote_username,play_id)
		SELECT $1,$2,$3,unnest($4::uuid[]) ON CONFLICT DO NOTHING`, a.user, a.service, a.remote, ids)
	if err != nil || a.service != ListenBrainz {
		return err
	}
	byID := make(map[string]track, len(items))
	for _, t := range items {
		byID[t.playID] = t
	}
	titles, digests, trackIDs := make([]string, len(ids)), make([]string, len(ids)), make([]string, len(ids))
	for i, id := range ids {
		t := byID[id]
		titles[i], digests[i], trackIDs[i] = t.title, t.digest(), t.trackID
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO scrobble_msid_queue(user_id,remote_username,play_id,title,metadata_digest,next_attempt_at)
		SELECT $1,$2,x.id,x.title,x.digest,clock_timestamp()+interval '2 seconds'
		FROM unnest($3::uuid[],$4::text[],$5::text[],$6::uuid[]) x(id,title,digest,track_id)
		WHERE NOT EXISTS (SELECT FROM listenbrainz_msids m WHERE (m.user_id,m.remote_username,m.track_id,m.metadata_digest)=($1,$2,x.track_id,x.digest))
		ON CONFLICT DO NOTHING`, a.user, a.remote, ids, titles, digests, trackIDs)
	return err
}

type msidCandidate struct {
	track
	submittedTitle, digestValue string
}
type listenKey struct {
	at    int64
	title string
}

func (s *Sender) backfillMSIDs(ctx context.Context, tx *sql.Tx, a account) error {
	// 用排他的 max_ts 向前取一页；超出该页的旧任务保留为到期状态。
	rows, err := tx.QueryContext(ctx, `SELECT p.id,p.track_id,p.started_at,coalesce(q.title,''),coalesce(q.metadata_digest,'')
		FROM scrobble_msid_queue q JOIN play_history p ON p.id=q.play_id
		WHERE q.user_id=$1 AND q.remote_username=$2 AND q.next_attempt_at<=now()
		ORDER BY p.started_at DESC,p.id LIMIT 1000 FOR UPDATE OF q SKIP LOCKED`, a.user, a.remote)
	if err != nil {
		return err
	}
	var work []msidCandidate
	var inferred []track
	for rows.Next() {
		var t msidCandidate
		if err = rows.Scan(&t.playID, &t.trackID, &t.start, &t.submittedTitle, &t.digestValue); err != nil {
			rows.Close()
			return err
		}
		work = append(work, t)
		if t.digestValue == "" {
			inferred = append(inferred, t.track)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil || len(work) == 0 {
		return err
	}
	if len(inferred) > 0 {
		items, _, err := metadataFor(ctx, tx, inferred, true)
		if err != nil {
			return err
		}
		byID := make(map[string]track, len(items))
		for _, t := range items {
			byID[t.playID] = t
		}
		for i, t := range work {
			if v, ok := byID[t.playID]; ok {
				work[i].submittedTitle, work[i].digestValue = v.title, v.digest()
			}
		}
	}
	token, err := s.secrets.Open(a.user, "scrobble.listenbrainz", a.credential)
	if err != nil {
		return recordFailure(ctx, tx, a, err)
	}
	path := "/1/user/" + url.PathEscape(a.remote) + "/listens?count=1000&max_ts=" + strconv.FormatInt(work[0].start.Unix()+1, 10)
	var page struct {
		Payload struct {
			Listens []struct {
				At       int64  `json:"listened_at"`
				MSID     string `json:"recording_msid"`
				Metadata struct {
					Title string `json:"track_name"`
					Info  struct {
						MSID string `json:"recording_msid"`
					} `json:"additional_info"`
				} `json:"track_metadata"`
			} `json:"listens"`
		} `json:"payload"`
	}
	err = s.brainzCall(ctx, tx, a, string(token), path, nil, &page)
	var delay float64
	var retry *retryError
	if errors.As(err, &retry) {
		delay = retry.delay.Seconds()
	}
	if errors.Is(err, ErrCredential) {
		return recordFailure(ctx, tx, a, err)
	}
	if err != nil {
		if e := recordFailure(ctx, tx, a, err); e != nil {
			return e
		}
	}
	found := map[listenKey]string{}
	var oldest int64
	for _, l := range page.Payload.Listens {
		msid := l.MSID
		if msid == "" {
			msid = l.Metadata.Info.MSID
		}
		if uuid.Valid(msid) {
			found[listenKey{l.At, l.Metadata.Title}] = msid
		}
		if oldest == 0 || l.At < oldest {
			oldest = l.At
		}
	}
	var done, pending, tracks, digests, msids []string
	for _, t := range work {
		if id := found[listenKey{t.start.Unix(), t.submittedTitle}]; id != "" && t.digestValue != "" {
			done = append(done, t.playID)
			tracks = append(tracks, t.trackID)
			digests = append(digests, t.digestValue)
			msids = append(msids, id)
		} else if len(page.Payload.Listens) < 1000 || t.start.Unix() >= oldest {
			pending = append(pending, t.playID)
		}
	}
	if len(done) > 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO listenbrainz_msids(user_id,remote_username,track_id,metadata_digest,recording_msid)
			SELECT DISTINCT ON (t,d) $1,$2,t,d,m FROM unnest($3::uuid[],$4::text[],$5::uuid[]) v(t,d,m)
			ON CONFLICT(user_id,remote_username,track_id,metadata_digest) DO UPDATE SET recording_msid=excluded.recording_msid`, a.user, a.remote, tracks, digests, msids)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM scrobble_msid_queue WHERE user_id=$1 AND remote_username=$2 AND play_id=ANY($3::uuid[])`, a.user, a.remote, done)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE scrobble_love_queue SET next_attempt_at=now(),attempts=0 WHERE account_id=$1 AND track_id=ANY($2::uuid[])`, a.id, tracks)
		if err != nil {
			return err
		}
	}
	if len(pending) > 0 {
		_, err = tx.ExecContext(ctx, `UPDATE scrobble_msid_queue SET next_attempt_at=greatest(
			(SELECT next_attempt_at FROM scrobble_accounts WHERE id=$4),
			clock_timestamp()+interval '1 second'*(CASE WHEN $5::float8>0 THEN $5 ELSE least(3600,30*power(2,least(attempts,7))) END)),attempts=attempts+1
			WHERE user_id=$1 AND remote_username=$2 AND play_id=ANY($3::uuid[])`, a.user, a.remote, pending, a.id, delay)
		return err
	}
	return nil
}
