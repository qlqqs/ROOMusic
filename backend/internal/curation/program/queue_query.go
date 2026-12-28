package program

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

type queueItem struct {
	PatrolRevision                            int64
	Subject, TargetID, ReleaseID, InputDigest string
	Files                                     string
	Rank, Generation                          int
	ManualRequestedAt                         *time.Time
}

// 发行投影保存排序依据，各媒体主题共享这些依据并独立消费自己的首次机会。
const queueRankSQL = `CASE WHEN s.subject IN ('release','fingerprint') AND s.manual_requested_at IS NULL
 AND r.queue_class='local_complete' AND NOT r.queue_has_id THEN 4 ELSE ` + curation.QueueRankSQL + ` END`

// waitingForSourceSQL 是等来源恢复的行。来源未恢复期间它们不算到期，窗口过了也只由试探逐项领取。
const waitingForSourceSQL = `(work.status='try_later' AND coalesce(work.result->'retry'->>'kind'='source',false))`

// 参数依次为科目、现在、还没恢复的来源和正在延后的补写发行。
func queueCandidates(subjectPredicate string) string {
	return `WITH visible AS NOT MATERIALIZED (SELECT id FROM curation_eligible_releases),
 candidates AS (
 SELECT work.subject,work.target_id,work.queue_release_id,r.queue_identity,r.generation,work.manual_requested_at,work.patrol_revision,
 ` + queueRankSQL + ` rank,r.queue_gap,r.queue_artist_unlinked,r.queue_added_at,
 (work.queue_release_id IS NULL OR stable.id IS NOT NULL) stable,
 ((work.next_attempt_at<=$2 AND NOT (` + waitingForSourceSQL + ` AND work.result->'retry'->>'source'=ANY($3::text[]))
 OR work.needs_work AND (work.redo_requested_at IS NULL OR work.status<>'try_later' OR work.next_attempt_at IS NULL))
 AND NOT (work.subject='release' AND work.target_id=ANY($4::uuid[]))) due,
 (work.subject='release' AND work.status='unmatched' AND NOT work.needs_work AND work.next_attempt_at<=$2) project_due,
 ` + waitingForSourceSQL + ` waiting,work.result->'retry'->>'source' retry_source,work.result->'retry'->>'reason' retry_reason,
 (work.result->'retry'->>'failed_at')::timestamptz retry_failed_at,work.next_attempt_at,work.updated_at,
 (work.subject<>'plugin_release' OR 'musicbrainz'=ANY($3::text[])
 OR NOT coalesce((SELECT enabled FROM curation_source_settings WHERE source='musicbrainz'),true)
 OR r.status='try_later' AND r.result->'retry'->>'source'='musicbrainz'
 OR r.redo_requested_at IS NULL AND (NOT r.needs_work OR r.status NOT IN ('pending','try_later')))
 AND (work.subject<>'album_description' OR NOT ` + curation.ReleaseRecognitionPendingSQL + `)
 AND (work.subject<>'release' OR NOT EXISTS (SELECT FROM curation_work_states fp
 WHERE fp.subject='fingerprint' AND fp.needs_work AND fp.queue_release_id=r.target_id
 AND fp.generation=r.generation AND fp.input_digest=r.queue_identity
 AND EXISTS (SELECT FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=fp.target_id
 AND t.source_status='present' AND m.release_id=r.target_id))) dependencies_ready
 FROM curation_work_states work LEFT JOIN curation_work_states r ON r.subject='release' AND r.target_id=work.queue_release_id
 CROSS JOIN LATERAL (SELECT r.target_id,r.needs_work,r.status) recognition
 CROSS JOIN LATERAL (SELECT work.subject,
     CASE WHEN work.subject='fingerprint' THEN r.manual_requested_at ELSE work.manual_requested_at END manual_requested_at,
     CASE WHEN work.subject='fingerprint' THEN r.redo_requested_at ELSE work.redo_requested_at END redo_requested_at,
     CASE WHEN work.subject='fingerprint' THEN r.attempts ELSE work.attempts END attempts) s
 CROSS JOIN curation_settings settings
 LEFT JOIN visible v ON v.id=work.queue_release_id
 LEFT JOIN curation_stable_releases stable ON stable.id=work.queue_release_id
 WHERE ` + subjectPredicate + ` AND settings.id=1
 AND (work.subject NOT IN ('release','fingerprint') OR s.manual_requested_at IS NOT NULL
      OR r.status='try_later' AND r.result->>'manual_recheck'='true'
      OR NOT EXISTS(SELECT FROM curation_active_match_dismissals d WHERE d.release_id=r.target_id))
 AND (work.needs_work OR ((work.queue_release_id IS NOT NULL OR work.subject='artist_media')
 AND ((work.status IN ('try_later','unmatched','conflict','query_error') OR work.subject='release' AND work.status='matched') AND work.next_attempt_at<=$2
 OR work.subject IN ('release','plugin_release') AND work.status='try_later' AND work.result ? 'retry' OR ` + waitingForSourceSQL + `)))
 AND (v.id IS NOT NULL OR (work.subject='artist_media' AND work.queue_release_id IS NULL))
 AND (work.subject NOT IN ('lyrics','fingerprint') OR EXISTS (SELECT FROM tracks t JOIN media m ON m.id=t.medium_id
 WHERE t.id=work.target_id AND t.source_status='present' AND m.release_id=work.queue_release_id))
 AND (work.subject<>'fingerprint' OR (work.generation=r.generation AND work.input_digest=r.queue_identity))
 ) `
}

// queueProbe 是一次试探放行的来源，以及没有等待行时改用的一项延后补写。
type queueProbe struct{ source, backfill string }

// candidateArgs 是 queueCandidates 的前四个参数。领取、计数和试探共用同一套条件，试探只多放行一个来源或一项补写。
// 重做入队可能保留上一轮的结论；MB 没恢复时，插件由第三个参数立即放行。
func (w *Worker) candidateArgs(subjects any, now time.Time, probe *queueProbe) []any {
	unrecovered, _ := w.policy.Unrecovered()
	held := w.heldBackfills()
	if probe != nil {
		unrecovered = slices.DeleteFunc(unrecovered, func(id string) bool { return id == probe.source })
		held = slices.DeleteFunc(held, func(id string) bool { return id == probe.backfill })
	}
	// 空列表也要传成空数组；传成 NULL 会让“是否到期”的判断整个变成 NULL。
	return []any{subjects, now, append([]string{}, unrecovered...), held}
}

func (w *Worker) queryQueueCandidates(ctx context.Context, subject string, probe *queueProbe, query string, args ...any) *sql.Row {
	return w.db.QueryRowContext(ctx, queueCandidates("work.subject=$1")+query, append(w.candidateArgs(subject, w.opts.Now(), probe), args...)...)
}

// probeItem 为暂停窗口已过、还没恢复的来源取一项等待行去试：没有自己失败过的在前，其次是最久没试过的。
// 排在最前的一项还在等声纹时不换别的，声纹预查本身就会访问来源。没有等待行时改试延后的补写。
func (w *Worker) probeItem(ctx context.Context, subject, source string) (queueItem, bool, error) {
	probe := &queueProbe{source: source}
	var id string
	var ready bool
	err := w.queryQueueCandidates(ctx, subject, probe, `SELECT target_id,dependencies_ready FROM candidates
 WHERE stable AND due AND waiting AND retry_source=$5 ORDER BY retry_failed_at NULLS FIRST,updated_at,target_id LIMIT 1`, source).Scan(&id, &ready)
	if err == nil && ready {
		item, found, _, err := w.checkQueueCandidate(ctx, subject, id, probe)
		return item, found, err
	}
	if !errors.Is(err, sql.ErrNoRows) || subject != "release" {
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return queueItem{}, false, err
	}
	for {
		id, ok := w.oldestBackfill(source)
		if !ok {
			return queueItem{}, false, nil
		}
		probe.backfill = id
		item, found, _, err := w.checkQueueCandidate(ctx, subject, id, probe)
		if err != nil || found {
			return item, found, err
		}
		// 发行已不在候选里，例如对应被撤下或文件不在了。
		w.forgetBackfills(id)
	}
}

func (w *Worker) nextQueueItem(ctx context.Context, subject string) (queueItem, bool, error) {
	for {
		if len(w.candidates[subject]) == 0 {
			ids, err := w.queueCandidateIDs(ctx, subject)
			if err != nil || len(ids) == 0 {
				return queueItem{}, false, err
			}
			w.candidates[subject] = ids
		}
		id := w.candidates[subject][0]
		w.candidates[subject] = w.candidates[subject][1:]
		item, found, project, err := w.checkQueueCandidate(ctx, subject, id, nil)
		if err != nil {
			return queueItem{}, false, err
		}
		if !found {
			continue
		}
		if project {
			if err := w.refreshItem(ctx, item); err != nil {
				return queueItem{}, false, err
			}
			w.forgetEmptyQueues("fingerprint")
			item, found, _, err = w.checkQueueCandidate(ctx, subject, id, nil)
			if err != nil {
				return queueItem{}, false, err
			}
			if !found {
				continue
			}
		}
		return item, true, nil
	}
}

func (w *Worker) queueCandidateIDs(ctx context.Context, subject string) ([]string, error) {
	rows, err := w.db.QueryContext(ctx, queueCandidates("work.subject=$1")+`SELECT target_id FROM candidates
 WHERE stable AND due AND dependencies_ready
 ORDER BY rank,CASE WHEN rank=3 THEN queue_gap END DESC,
 CASE WHEN rank=4 THEN queue_artist_unlinked END DESC NULLS LAST,queue_added_at DESC NULLS LAST,target_id LIMIT $5`, append(w.candidateArgs(subject, w.opts.Now(), nil), pageSize)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (w *Worker) checkQueueCandidate(ctx context.Context, subject, id string, probe *queueProbe) (queueItem, bool, bool, error) {
	item := queueItem{Subject: subject}
	var project bool
	err := w.queryQueueCandidates(ctx, subject, probe, `SELECT target_id,COALESCE(queue_release_id::text,''),
 rank,COALESCE(generation,0),COALESCE(queue_identity,''),manual_requested_at,patrol_revision,
 CASE WHEN $1 IN ('release','fingerprint') THEN COALESCE(curation_release_file_digest(queue_release_id),'') ELSE '' END,
 coalesce(project_due,false) FROM candidates WHERE target_id=$5::uuid AND stable AND due AND dependencies_ready`, id).
		Scan(&item.TargetID, &item.ReleaseID, &item.Rank, &item.Generation, &item.InputDigest, &item.ManualRequestedAt, &item.PatrolRevision, &item.Files, &project)
	if errors.Is(err, sql.ErrNoRows) {
		return item, false, false, nil
	}
	return item, err == nil, project, err
}

func (w *Worker) queueCounts(ctx context.Context, subject string) (remaining, ready, stable int64, err error) {
	err = w.queryQueueCandidates(ctx, subject, nil, `SELECT count(*),count(*) FILTER (WHERE stable AND due AND dependencies_ready),count(*) FILTER (WHERE stable) FROM candidates`).Scan(&remaining, &ready, &stable)
	return
}

func (w *Worker) acknowledgeQueueItem(ctx context.Context, item queueItem) error {
	if item.Subject == "fingerprint" {
		return nil
	}
	_, err := w.db.ExecContext(ctx, `UPDATE curation_work_states SET needs_work=false,manual_requested_at=NULL,redo_requested_at=NULL,result=result-'full_requery'
 WHERE subject=$1 AND target_id=$2 AND needs_work AND manual_requested_at IS NOT DISTINCT FROM $3::timestamptz AND patrol_revision=$4`,
		item.Subject, item.TargetID, item.ManualRequestedAt, item.PatrolRevision)
	return err
}

// 抽样需求跟随产生它的发行识别依据。重启后可直接恢复等待中的发行和未计算曲目。
func (w *Worker) queueFingerprints(ctx context.Context, item queueItem, trackIDs []string) error {
	if len(trackIDs) == 0 {
		return nil
	}
	result, err := w.db.ExecContext(ctx, `INSERT INTO curation_work_states AS s(subject,target_id,rule_version,input_digest,status,generation,queue_release_id,needs_work)
 SELECT 'fingerprint',t.id,$3,r.queue_identity,'pending',r.generation,r.target_id,true
 FROM curation_work_states r JOIN media m ON m.release_id=r.target_id JOIN tracks t ON t.medium_id=m.id
 WHERE r.subject='release' AND r.target_id=$1 AND t.id=ANY($2::uuid[]) AND t.source_status='present'
 AND r.generation=$4 AND r.queue_identity=$5
 ON CONFLICT(subject,target_id) DO UPDATE SET rule_version=excluded.rule_version,input_digest=excluded.input_digest,
 generation=excluded.generation,queue_release_id=excluded.queue_release_id,status='pending',needs_work=true`, item.ReleaseID, trackIDs, resourceRuleVersion, item.Generation, item.InputDigest)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != int64(len(trackIDs)) {
		return errReleaseChanged
	}
	return err
}

func (w *Worker) finishFingerprint(ctx context.Context, item queueItem) error {
	_, err := w.db.ExecContext(ctx, `UPDATE curation_work_states SET status='done',needs_work=false,updated_at=now()
 WHERE subject='fingerprint' AND target_id=$1 AND generation=$2 AND input_digest=$3 AND queue_release_id=$4 AND needs_work`, item.TargetID, item.Generation, item.InputDigest, item.ReleaseID)
	return err
}
