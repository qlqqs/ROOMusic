package scrobbling

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/secret"
)

type Sender struct {
	*Service
	playing map[string]chan playEvent
	// 仅发送循环读写；连接没有缩小批次时不保留条目。
	listenLimits map[string]int
	lookupCache  map[lookupKey]lookupEntry
}
type playEvent struct {
	user, track string
	at          time.Time
}

func NewSender(s *Service) *Sender {
	return &Sender{
		Service: s, playing: map[string]chan playEvent{LastFM: make(chan playEvent, 64), ListenBrainz: make(chan playEvent, 64)},
		listenLimits: make(map[string]int),
		lookupCache:  make(map[lookupKey]lookupEntry),
	}
}
func (s *Sender) NowPlaying(ctx context.Context, user, id string) {
	event := playEvent{user, id, time.Now()}
	for service, events := range s.playing {
		select {
		case <-ctx.Done():
			return
		case events <- event:
		default:
			s.logger.Warn("正在播放通知队列已满", "module", "scrobbling", "service", service)
		}
	}
}

func (s *Sender) Run(ctx context.Context) {
	wake := make(chan struct{}, 1)
	listenerDone := make(chan struct{})
	go func() { defer close(listenerDone); s.listen(ctx, wake) }()
	var workers sync.WaitGroup
	for service, events := range s.playing {
		workers.Go(func() {
			for ctx.Err() == nil {
				select {
				case <-ctx.Done():
					return
				case event := <-events:
					if time.Since(event.at) < 10*time.Second {
						if err := s.playOnce(ctx, event, service); err != nil && ctx.Err() == nil {
							s.logger.Warn("正在播放通知失败", "module", "scrobbling", "service", service)
						}
					}
				}
			}
		})
	}
	defer func() { <-listenerDone; workers.Wait() }()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-wake:
		}
	}
}

type account struct {
	id, user, service, role, base string
	remote                        string
	public                        bool
	credential                    []byte
}

const accountColumns = `a.id::text,a.user_id::text,a.service,u.role,coalesce(a.base_url,''),a.credential,a.remote_username,a.playlists_public`

func (a *account) scan(row *sql.Row, extra ...any) error {
	return row.Scan(append([]any{&a.id, &a.user, &a.service, &a.role, &a.base, &a.credential, &a.remote, &a.public}, extra...)...)
}

func (s *Sender) drain(ctx context.Context) {
	// 暂停的连接也要删除过期记录。
	_, err := s.db.ExecContext(ctx, `DELETE FROM scrobble_queue q USING play_history p,scrobble_accounts a
	WHERE a.id=q.account_id AND a.service='lastfm' AND p.id=q.play_id AND p.started_at < now()-interval '14 days'`)
	for err == nil && ctx.Err() == nil {
		var more bool
		more, err = s.sendBatch(ctx)
		if !more {
			break
		}
	}
	if err != nil && ctx.Err() == nil {
		s.logger.Warn("听歌同步队列处理失败", "module", "scrobbling")
	}
}

func (s *Sender) sendBatch(ctx context.Context) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var a account
	var kind int
	err = a.scan(tx.QueryRowContext(ctx, `SELECT `+accountColumns+`,work.kind FROM scrobble_accounts a JOIN users u ON u.id=a.user_id
	CROSS JOIN LATERAL (SELECT CASE
	  WHEN EXISTS (SELECT FROM scrobble_queue WHERE account_id=a.id AND NOT history AND next_attempt_at<=now()) THEN 1
	  WHEN EXISTS (SELECT FROM scrobble_love_queue WHERE account_id=a.id AND next_attempt_at<=now()) THEN 2
	  WHEN EXISTS (SELECT FROM scrobble_playlist_queue WHERE account_id=a.id AND next_attempt_at<=now()) THEN 3
	  WHEN a.service='listenbrainz' AND EXISTS (SELECT FROM scrobble_msid_queue WHERE user_id=a.user_id
	    AND remote_username=a.remote_username AND next_attempt_at<=now()) THEN 5
	  WHEN EXISTS (SELECT FROM scrobble_queue WHERE account_id=a.id AND history AND next_attempt_at<=now()) THEN 4 END kind) work
	WHERE a.state='active' AND a.next_attempt_at<=now() AND u.disabled_at IS NULL AND work.kind IS NOT NULL
	ORDER BY (work.kind=1) DESC,a.last_sent_at NULLS FIRST,a.id LIMIT 1 FOR NO KEY UPDATE OF a SKIP LOCKED`), &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch kind {
	case 1, 4:
		return s.sendPlays(ctx, tx, a, kind == 4)
	case 2, 3:
		err = s.sendPersonal(ctx, tx, a, kind == 3)
	case 5:
		err = s.backfillMSIDs(ctx, tx, a)
	}
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Sender) sendPlays(ctx context.Context, tx *sql.Tx, a account, history bool) (bool, error) {
	limit := listenBatchSize
	if a.service == LastFM {
		limit = lastBatchSize
	} else if reduced := s.listenLimits[a.id]; reduced > 0 {
		limit = reduced
	}
	rows, err := tx.QueryContext(ctx, `SELECT q.play_id::text,p.track_id::text,p.started_at FROM scrobble_queue q JOIN play_history p ON p.id=q.play_id
	WHERE q.account_id=$1 AND q.next_attempt_at<=now() AND q.history=$3 ORDER BY p.started_at,p.id LIMIT $2 FOR UPDATE OF q SKIP LOCKED`, a.id, limit, history)
	if err != nil {
		return false, err
	}
	var batch []track
	for rows.Next() {
		var t track
		t.history = history
		if err = rows.Scan(&t.playID, &t.trackID, &t.start); err != nil {
			rows.Close()
			return false, err
		}
		batch = append(batch, t)
	}
	rows.Close()
	if err = rows.Err(); err != nil || len(batch) == 0 {
		return false, err
	}
	items, discard, err := metadataFor(ctx, tx, batch, history)
	if err != nil {
		return false, err
	}
	var result batchResult
	var sendErr error
	// 长时间排空队列时，Last.fm 的保留期限也会在两批之间推进。
	if a.service == LastFM {
		eligible := items[:0]
		cutoff := time.Now().Add(-14 * 24 * time.Hour)
		for _, item := range items {
			if item.start.Before(cutoff) {
				discard = append(discard, item.playID)
			} else {
				eligible = append(eligible, item)
			}
		}
		items = eligible
	}
	if len(items) > 0 {
		result, sendErr = s.submit(ctx, tx, a, items, false)
	}
	if len(result.delivered) > 0 {
		if err = s.recordDelivered(ctx, tx, a, items, result.delivered); err != nil {
			return false, err
		}
	}
	discard = append(discard, result.done...)
	if len(discard) > 0 {
		if _, err = tx.ExecContext(ctx, `DELETE FROM scrobble_queue WHERE account_id=$1 AND play_id=ANY($2::uuid[])`, a.id, discard); err != nil {
			return false, err
		}
	}
	switch {
	case errors.Is(sendErr, ErrCredential), errors.Is(sendErr, secret.ErrCannotOpen), errors.Is(sendErr, ErrMissing):
		_, err = tx.ExecContext(ctx, `UPDATE scrobble_accounts SET state='reauth_required',last_error='invalid_credential' WHERE id=$1`, a.id)
	case sendErr != nil:
		var retry *retryError
		var delay float64
		if errors.As(sendErr, &retry) {
			delay = retry.delay.Seconds()
		}
		ids := make([]string, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.playID)
		}
		if _, err = tx.ExecContext(ctx, `UPDATE scrobble_queue SET attempts=attempts+1,next_attempt_at=now()+interval '1 second' *
		(CASE WHEN $3::float8>0 THEN $3 ELSE least(3600,30*power(2,least(attempts,7))) END)
		WHERE account_id=$1 AND play_id=ANY($2::uuid[])`, a.id, ids, delay); err == nil {
			err = recordFailure(ctx, tx, a, sendErr)
		}
	case result.sent:
		_, err = tx.ExecContext(ctx, `UPDATE scrobble_accounts SET last_sent_at=now(),last_error=NULL WHERE id=$1`, a.id)
	}
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if a.service == ListenBrainz && sendErr == nil {
		if result.nextLimit > 0 {
			s.listenLimits[a.id] = result.nextLimit
		} else {
			delete(s.listenLimits, a.id)
		}
	}
	return true, nil
}

func metadataFor(ctx context.Context, tx *sql.Tx, batch []track, includeMissing bool) (items []track, discard []string, err error) {
	ids := make([]string, len(batch))
	for i, t := range batch {
		ids[i] = t.trackID
	}
	// BrowseTrack 复用界面使用的有效署名、专辑名和时长投影。
	store := catalog.NewStore(tx)
	load := store.LoadBrowseTracks
	if includeMissing {
		load = store.LoadPersonalSyncTracks
	}
	tracks, err := load(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]catalog.BrowseTrack, len(tracks))
	for _, t := range tracks {
		byID[t.TrackID] = t
	}
	for _, t := range batch {
		info, ok := byID[t.trackID]
		if !ok {
			discard = append(discard, t.playID)
			continue
		}
		t.title, t.artist, t.album = info.Title, info.Artist, info.Release.AlbumTitle
		if info.Release.AlbumArtist != nil {
			t.albumArtist = *info.Release.AlbumArtist
		}
		if info.DurationSeconds != nil {
			t.durationMS = int(math.Round(*info.DurationSeconds * 1000))
		}
		t.position, t.recordingMBID, t.releaseMBID = info.Position, info.MusicBrainzID, info.ReleaseMusicBrainzID
		items = append(items, t)
	}
	return items, discard, nil
}

func (s *Sender) submit(ctx context.Context, tx *sql.Tx, a account, items []track, playing bool) (batchResult, error) {
	credential, err := s.secrets.Open(a.user, "scrobble."+a.service, a.credential)
	if err != nil {
		return batchResult{}, err
	}
	if a.service == LastFM {
		k, err := s.loadKeys(ctx, tx, "")
		if err != nil {
			return batchResult{}, err
		}
		if k.source == "missing" {
			return batchResult{}, ErrMissing
		}
		return s.submitLast(ctx, k, string(credential), items, playing)
	}
	return s.submitBrainz(ctx, tx, a.role, a.base, string(credential), items, playing)
}

func (s *Sender) playOnce(ctx context.Context, e playEvent, service string) error {
	ctx, cancel := context.WithDeadline(ctx, e.at.Add(10*time.Second))
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var a account
	// 断开、重连和替换凭据必须等在途请求结束；新连接不接收连接前的通知。
	err = a.scan(tx.QueryRowContext(ctx, `SELECT `+accountColumns+` FROM scrobble_accounts a JOIN users u ON u.id=a.user_id
	WHERE user_id=$1 AND service=$2 AND a.state='active' AND u.disabled_at IS NULL AND a.connected_at<=$3 FOR SHARE OF a`, e.user, service, e.at))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	items, _, err := metadataFor(ctx, tx, []track{{trackID: e.track}}, false)
	if err != nil || len(items) == 0 {
		return err
	}
	_, err = s.submit(ctx, tx, a, items, true)
	return err
}
