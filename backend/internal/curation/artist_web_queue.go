package curation

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const ArtistWebRuleVersion = 1
const ArtistWebCallLimit = 10
const ArtistWebTokenLimit = 50000

type ArtistWebQueueStatus struct {
	State      string     `json:"state"`
	Generation int64      `json:"generation"`
	Total      int        `json:"total"`
	Queued     int        `json:"queued"`
	Running    int        `json:"running"`
	Processed  int        `json:"processed"`
	Configured bool       `json:"configured"`
	CanStart   bool       `json:"can_start"`
	CanStop    bool       `json:"can_stop"`
	RetryAt    *time.Time `json:"retry_at"`
}

type artistWebActorKey struct{}

func WithArtistWebActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, artistWebActorKey{}, actor)
}
func ArtistWebActor(ctx context.Context) string {
	actor, _ := ctx.Value(artistWebActorKey{}).(string)
	return actor
}

const artistWebCreditRows = `SELECT DISTINCT f.canonical_id artist, v.id release, c.track_id, (c.track_id IS NOT NULL)::int priority
 FROM artist_effective_credits c JOIN artist_media_family f USING(artist_id) ` + catalog.CurationCreditJoins + `
 LEFT JOIN tracks t ON t.id=c.track_id LEFT JOIN media m ON m.id=t.medium_id
 JOIN visible v ON v.id=coalesce(m.release_id,c.release_id)
 WHERE c.role IN ` + PrimaryArtistRolesSQL + ` AND ` + catalog.UsableCurationCredit + `
 AND (c.track_id IS NULL OR t.source_status='present')
`

const artistWebUnlinked = `NOT EXISTS(SELECT FROM artist_media_family f JOIN external_links l ON l.object_id=f.artist_id
 WHERE f.canonical_id=a.artist AND l.object_type='artist' AND l.source='musicbrainz')`

// 全库先按有效身份取得有可见主署名且尚无对应的艺人。摘要仅在随后的小页内计算。
var artistWebCandidateIDs = `WITH candidates AS (
 SELECT DISTINCT c.artist_id AS artist FROM (` + catalog.VisibleReleaseIDsSQL + `) v CROSS JOIN LATERAL (
   WITH ` + catalog.CurationReleaseCreditsCTE("v.id") + ` SELECT artist_id FROM credits
 ) c
) SELECT candidate.artist FROM candidates candidate WHERE (
 WITH ` + catalog.ArtistMediaFamilyForIDsCTE("candidate.artist") + ` SELECT ` + artistWebUnlinked + ` FROM (SELECT candidate.artist) a
) ORDER BY candidate.artist`

// 每页按家族索引取署名，发行排序和证据共用该页的署名。
var artistWebInputsForIDs = `WITH ` + catalog.ArtistMediaFamilyForIDsCTE("SELECT unnest($1::uuid[])") + `, visible AS (` + catalog.VisibleReleaseIDsSQL + `),
 credited AS (` + artistWebCreditRows + `
), albums AS (
 SELECT c.artist,r.id,r.title,r.year,min(c.priority) priority,curation_release_file_digest(r.id) files,
 (SELECT jsonb_agg(jsonb_build_array(t.id,t.title,t.duration_seconds,t.disc_number,t.position) ORDER BY t.id)
  FROM track_effective t JOIN media m ON m.id=t.medium_id WHERE m.release_id=r.id AND t.source_status='present') tracks
 FROM credited c JOIN release_effective r ON r.id=c.release GROUP BY c.artist,r.id,r.title,r.year
), inputs AS (
 SELECT a.artist, min(a.priority) priority, jsonb_build_object(
 'names', ARRAY(SELECT DISTINCT name FROM (
 SELECT coalesce(p.effective_display_name,ar.initial_name) name FROM artists ar LEFT JOIN artist_profiles p ON p.artist_id=ar.id WHERE ar.id=a.artist
 UNION SELECT n.original_value FROM artist_media_family f JOIN artist_search_names n USING(artist_id) WHERE n.manual_alias_id IS NULL AND f.canonical_id=a.artist) names ORDER BY name),
 'albums',jsonb_agg(jsonb_build_object('id',a.id,'name',a.title,'year',a.year) ORDER BY a.id),
 'tracks',ARRAY(SELECT DISTINCT t.title FROM credited c JOIN media m ON m.release_id=c.release JOIN track_effective t ON t.medium_id=m.id
 WHERE c.artist=a.artist AND t.source_status='present' AND (c.track_id IS NULL OR c.track_id=t.id) ORDER BY t.title LIMIT 12)) evidence,
 jsonb_agg(jsonb_build_array(a.id,a.files,a.tracks) ORDER BY a.id) baseline
 FROM albums a WHERE ` + artistWebUnlinked + ` GROUP BY a.artist
) SELECT artist,priority,evidence,encode(sha256(convert_to(jsonb_build_array(artist,$2::int,evidence,baseline,
 (SELECT jsonb_build_array(search_source,searxng_url,search_key_last_four) FROM steward_user_settings WHERE user_id=$3))::text,'UTF8')),'hex')
 FROM inputs ORDER BY priority,artist`

// artistWebFillPage 是全库入队每批提交的艺人数。
const artistWebFillPage = 200

// StartArtistWeb 启动网页查找。指定艺人时在本事务内入队这一位；全库时只把队列置为运行中并登记入队任务（fill_actor、fill_after），
// 由模型调度器经 FillArtistWeb 按页分批入队，请求立即返回，不在请求事务里逐个艺人入队。
func (w *Writer) StartArtistWeb(ctx context.Context, actor, artist string) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var gen int64
	var pending bool
	err = tx.QueryRowContext(ctx, `SELECT generation, state='running' AND fill_actor IS NOT NULL FROM curation_artist_web_queue WHERE id FOR UPDATE`).Scan(&gen, &pending)
	if err != nil {
		return err
	}
	if artist != "" {
		canonical, err := effectiveArtist(ctx, tx, artist)
		if err != nil {
			return err
		}
		if canonical != artist {
			return operations.Conflict("artist_redirected", i18n.T("此艺人已并入另一位艺人。", "This artist has been merged into another artist."))
		}
	}
	if !pending {
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_pending_items WHERE artist_web_generation=$1 AND status IN ('waiting_model','waiting_route','in_progress'))`, gen).Scan(&pending)
		if err != nil {
			return err
		}
	}
	if !pending {
		gen++
	}
	if artist == "" {
		if _, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET artist_web_suspended=false WHERE artist_web_generation=$1 AND artist_web_suspended`, gen); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE curation_artist_web_queue SET actor_id=CASE WHEN state='running' AND generation=$1 THEN actor_id ELSE $2 END,
 started_at=CASE WHEN generation=$1 THEN started_at ELSE now() END,generation=$1,stopped_at=NULL,state='running',fill_actor=$2,fill_after=NULL WHERE id`, gen, actor)
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	entries, err := artistWebPage(ctx, tx, []string{artist}, actor)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		var linked bool
		err = tx.QueryRowContext(ctx, artistLinkFamilyCTE+` SELECT EXISTS(SELECT FROM media_links WHERE source='musicbrainz')`, artist).Scan(&linked)
		if err != nil {
			return err
		}
		if linked {
			return operations.Conflict("artist_already_linked", i18n.T("艺人已有 MusicBrainz 对应。", "The artist already has a MusicBrainz match."))
		}
		return operations.Conflict("artist_out_of_scope", i18n.T("此艺人没有以主要艺人身份署名的在库内容。", "This artist has no primary artist credits for content in the library."))
	}
	added, err := enqueueArtistWeb(ctx, tx, entries, gen, actor)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET artist_web_suspended=false WHERE artist_web_generation=$1 AND artist_web_suspended AND artist_id=$2`, gen, artist); err != nil {
		return err
	}
	if !pending && !added {
		return tx.Commit()
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_artist_web_queue SET actor_id=CASE WHEN state='running' AND generation=$1 THEN actor_id ELSE $2 END,
 started_at=CASE WHEN generation=$1 THEN started_at ELSE now() END,generation=$1,stopped_at=NULL,state='running' WHERE id`, gen, actor)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// ArtistWebFill 缓存一次全库入队的候选艺人（按 UUID 升序），只由模型调度器的单一领取循环持有。
// 进程重启后缓存为空，按库里的 fill_after 重新取候选并从其后继续。
type ArtistWebFill struct{ ids []string }

// FillArtistWeb 为全库网页查找入队一页艺人并单独提交，返回是否还有下一页。证据在事务外计算，
// 短事务锁住队列行后核对入队任务未被停止或重新开始（fill_actor、fill_after 不变），再写入待定项并推进 fill_after；
// 停止请求在两页之间生效。处理时 CheckArtistWebInput 会再次核对证据摘要。
func (w *Writer) FillArtistWeb(ctx context.Context, fill *ArtistWebFill) (bool, error) {
	var actor, after sql.NullString
	err := w.db.QueryRowContext(ctx, `SELECT fill_actor, fill_after FROM curation_artist_web_queue WHERE id AND state='running'`).Scan(&actor, &after)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !actor.Valid {
		fill.ids = nil
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if fill.ids == nil || !after.Valid {
		if fill.ids, err = modelStrings(w.db.QueryContext(ctx, artistWebCandidateIDs)); err != nil {
			fill.ids = nil
			return false, err
		}
	}
	first := 0
	if after.Valid {
		var found bool
		if first, found = slices.BinarySearch(fill.ids, after.String); found {
			first++
		}
	}
	page := fill.ids[first:min(first+artistWebFillPage, len(fill.ids))]
	last := first+len(page) == len(fill.ids)
	entries, err := artistWebPage(ctx, w.db, page, actor.String)
	if err != nil {
		return false, err
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var gen int64
	var current bool
	err = tx.QueryRowContext(ctx, `SELECT generation, fill_actor IS NOT DISTINCT FROM $1::uuid AND fill_after IS NOT DISTINCT FROM $2::uuid
 FROM curation_artist_web_queue WHERE id AND state='running' FOR UPDATE`, actor.String, after).Scan(&gen, &current)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !current {
		// 期间被停止或重新开始：丢弃本页，下一轮按队列行重读。
		fill.ids = nil
		return !errors.Is(err, sql.ErrNoRows), nil
	}
	if err != nil {
		return false, err
	}
	if _, err = enqueueArtistWeb(ctx, tx, entries, gen, actor.String); err != nil {
		return false, err
	}
	if last {
		_, err = tx.ExecContext(ctx, `UPDATE curation_artist_web_queue SET fill_actor=NULL,fill_after=NULL WHERE id`)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE curation_artist_web_queue SET fill_after=$1 WHERE id`, page[len(page)-1])
	}
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	if last {
		fill.ids = nil
	}
	return !last, nil
}

// enqueueArtistWeb 在调用方持有队列行锁的事务里写入一页艺人待定项，跳过本代次已查且输入未变、正在处理或有待人工决定候选的艺人。
func enqueueArtistWeb(ctx context.Context, tx *sql.Tx, entries []artistWebEntry, gen int64, actor string) (bool, error) {
	added := false
	for _, e := range entries {
		p := e.p
		var skip bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_pending_items p WHERE p.artist_id=$1 AND p.kind='artist_identity' AND
  ((p.input_digest=$2 AND p.artist_web_generation IS NOT NULL AND p.resolution IS DISTINCT FROM 'input_changed') OR p.status='in_progress' OR EXISTS(SELECT FROM curation_model_exceptions x WHERE x.pending_item_id=p.id AND x.status IN ('open','accepting') AND (p.artist_web_generation IS NULL OR p.input_digest=$2))))`, p.ArtistID, p.InputDigest).Scan(&skip)
		if err != nil {
			return false, err
		}
		if skip {
			continue
		}
		added = true
		p.TargetType, p.Kind, p.RuleVersion = "artist", "artist_identity", ArtistWebRuleVersion
		if err = UpsertPendingItem(ctx, tx, p); err != nil {
			return false, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE curation_pending_items SET artist_web_generation=$2,artist_web_priority=$3,artist_web_actor=$4,item_tool_calls=0,item_tokens=0,attempts=0,next_attempt_at=NULL WHERE artist_id=$1 AND status='waiting_model' AND kind='artist_identity'`, p.ArtistID, gen, e.priority, actor)
		if err != nil {
			return false, err
		}
	}
	return added, nil
}

type artistWebEntry struct {
	p        PendingItem
	priority int
}

func artistWebPage(ctx context.Context, q catalog.Queryer, ids []string, actor string) ([]artistWebEntry, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, artistWebInputsForIDs, ids, ArtistWebRuleVersion, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []artistWebEntry
	for rows.Next() {
		var e artistWebEntry
		if err := rows.Scan(&e.p.ArtistID, &e.priority, &e.p.Evidence, &e.p.InputDigest); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (w *Writer) StopArtistWeb(ctx context.Context) error {
	_, err := w.db.ExecContext(ctx, `WITH stopped AS (UPDATE curation_artist_web_queue SET state='stopped',stopped_at=now(),fill_actor=NULL,fill_after=NULL WHERE state='running' RETURNING generation)
 UPDATE curation_pending_items p SET artist_web_suspended=true FROM stopped WHERE p.artist_web_generation=stopped.generation AND p.status IN ('waiting_model','waiting_route','in_progress')`)
	return err
}

func (w *Writer) ArtistWebQueue(ctx context.Context, configured bool, now time.Time) (q ArtistWebQueueStatus, err error) {
	var ready int
	var filling bool
	err = w.db.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE NOT p.artist_web_suspended AND p.status IN ('waiting_model','waiting_route','in_progress')),q.generation,q.state,
 q.state='running' AND q.fill_actor IS NOT NULL,count(p.id),count(*) FILTER(WHERE p.status IN ('waiting_model','waiting_route')),count(*) FILTER(WHERE p.status='in_progress')
 FROM curation_artist_web_queue q LEFT JOIN curation_pending_items p ON p.artist_web_generation=q.generation GROUP BY q.id`).Scan(&ready, &q.Generation, &q.State, &filling, &q.Total, &q.Queued, &q.Running)
	if err != nil {
		return q, err
	}
	q.Processed = q.Total - q.Running - q.Queued
	// 全库入队尚未完成时仍是运行中，可以停止。
	if filling {
		q.State = "running"
	} else if q.Running+q.Queued == 0 {
		q.State = "idle"
	} else if ready == 0 {
		q.State = "stopped"
	}
	q.Configured, q.CanStart, q.CanStop = configured, configured, q.State == "running"
	if q.CanStop {
		settings, err := w.Settings(ctx)
		if err != nil {
			return q, err
		}
		point, err := w.CheckDailyBudget(ctx, now, settings.DailyTokenLimit)
		if err != nil {
			return q, err
		}
		q.RetryAt = point.RetryAt
	}
	return q, nil
}

func (w *Writer) ReadyArtistWebActor(ctx context.Context, now time.Time) (string, error) {
	var actor string
	err := w.db.QueryRowContext(ctx, `SELECT p.artist_web_actor FROM curation_artist_web_queue q
 JOIN curation_pending_items p ON p.artist_web_generation=q.generation JOIN users u ON u.id=p.artist_web_actor
 WHERE q.state='running' AND NOT p.artist_web_suspended AND u.role='admin' AND u.disabled_at IS NULL AND p.status IN ('waiting_model','waiting_route') AND (next_attempt_at IS NULL OR next_attempt_at<=$1)
 ORDER BY p.artist_web_priority,p.artist_id LIMIT 1`, now).Scan(&actor)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return actor, err
}
func checkArtistWebActor(ctx context.Context, tx *sql.Tx, actor string) error {
	admin, err := identity.IsEnabledAdmin(ctx, tx, actor)
	if err != nil {
		return err
	}
	if !admin {
		return operations.Conflict("artist_web_disabled", i18n.T("发起查找的管理员账号已停用。", "The administrator who started the lookup has a disabled account."))
	}
	return nil
}

func CheckArtistWebInput(ctx context.Context, q catalog.Queryer, item PendingItem) error {
	if item.ArtistWebGeneration == nil {
		return nil
	}
	var actor string
	if err := q.QueryRowContext(ctx, `SELECT artist_web_actor FROM curation_pending_items WHERE id=$1`, item.ID).Scan(&actor); err != nil {
		return err
	}
	var id, digest string
	var priority int
	var evidence []byte
	err := q.QueryRowContext(ctx, artistWebInputsForIDs, []string{item.ArtistID}, ArtistWebRuleVersion, actor).Scan(&id, &priority, &evidence, &digest)
	if errors.Is(err, sql.ErrNoRows) || err == nil && digest != item.InputDigest {
		return operations.Conflict("item_stale", i18n.T("艺人署名或专辑证据已变化。", "The artist credits or album evidence have changed."))
	}
	return err
}

func (w *Writer) ArtistWebRunning(ctx context.Context, generation int64, item string) (bool, error) {
	var ok bool
	err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_artist_web_queue q JOIN curation_pending_items p ON p.artist_web_generation=q.generation WHERE q.state='running' AND q.generation=$1 AND p.id=$2 AND NOT p.artist_web_suspended)`, generation, item).Scan(&ok)
	return ok, err
}
