package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/operations"
)

type WorkState struct {
	DismissedFileDigest                                     string
	PatrolRevision                                          int64
	Subject, TargetID                                       string
	AlbumTypeVersion                                        int16
	RuleVersion                                             int16
	LocalRuleVersion, MatchRuleVersion, RequeryMatchVersion int16
	FileDigest, IdentityDigest, GapDigest                   string
	InputDigest, Status                                     string
	RetrySource                                             string
	Attempts, Generation, RetryCount                        int
	NextAttemptAt, ManualRequestedAt, RedoRequestedAt       *time.Time
	Result                                                  json.RawMessage
	UpdatedAt                                               time.Time
}

// ProgramChanges 是调度用的变化标记。发行轮的标记排除程序自己的写入，
// 避免取歌词期间每新增一条歌词记录就重新扫描发行。
type ProgramChanges struct {
	Scan, Settings, Sources, Suppression, Operation, OtherOperation sql.NullTime
	ManualRequest, ArtistSettings, LatestDue, LatestReleaseDue      sql.NullTime
	Suppressions, Due, ReleaseDue, UnmatchedDue                     int64
}

const programProjectionFields = `
 (SELECT max(finished_at) FROM scan_runs),
 (SELECT updated_at FROM curation_settings WHERE id=1),
 (SELECT u.updated_at FROM steward_user_settings u JOIN curation_settings c ON c.enabled_by=u.user_id WHERE c.id=1),
 GREATEST((SELECT max(updated_at) FROM curation_source_settings), (SELECT max(updated_at) FROM curation_source_keys)),
 (SELECT max(created_at) FROM curation_suppressions),
 GREATEST((SELECT created_at FROM operations WHERE batch_id IS NULL AND operation_type<>'model_correction'
 AND (operation_type<>'release_group_change' OR origin->>'provider' IS DISTINCT FROM 'local_tracks')
 ORDER BY created_at DESC LIMIT 1),
 (SELECT max(latest.created_at) FROM curation_batches b CROSS JOIN LATERAL
 (SELECT o.created_at FROM operations o WHERE o.batch_id=b.id AND o.operation_type<>'model_correction'
 ORDER BY o.created_at DESC LIMIT 1) latest WHERE b.tier<>'program')),
 (SELECT count(*) FROM curation_suppressions),
 (SELECT max(manual_requested_at) FROM curation_work_states WHERE needs_work AND manual_requested_at IS NOT NULL
 AND manual_requested_at IS DISTINCT FROM redo_requested_at)`

func (c *ProgramChanges) projectionFields() []any {
	return []any{&c.Scan, &c.Settings, &c.ArtistSettings, &c.Sources, &c.Suppression, &c.OtherOperation, &c.Suppressions, &c.ManualRequest}
}

// LoadProgramProjectionChanges 仅读取会使投影失效的输入。到期状态在按主键领取时复核。
func LoadProgramProjectionChanges(ctx context.Context, q operations.Queryer) (ProgramChanges, error) {
	var c ProgramChanges
	err := q.QueryRowContext(ctx, "SELECT "+programProjectionFields).Scan(c.projectionFields()...)
	return c, err
}

func LoadProgramChanges(ctx context.Context, q operations.Queryer, now time.Time) (ProgramChanges, error) {
	var c ProgramChanges
	err := q.QueryRowContext(ctx, "SELECT "+programProjectionFields+`,
 (SELECT max(created_at) FROM operations),
 count(*),count(*) FILTER (WHERE subject IN ('release','artwork')),
 count(*) FILTER (WHERE subject='release' AND status='unmatched'),
 max(next_attempt_at),max(next_attempt_at) FILTER (WHERE subject IN ('release','artwork'))
 FROM curation_work_states WHERE status IN ('try_later','unmatched') AND next_attempt_at <= $1`, now).
		Scan(append(c.projectionFields(), &c.Operation, &c.Due, &c.ReleaseDue, &c.UnmatchedDue, &c.LatestDue, &c.LatestReleaseDue)...)
	return c, err
}

type Execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func LoadWorkStates(ctx context.Context, q operations.Queryer, subject string, targetIDs []string) (map[string]WorkState, error) {
	rows, err := q.QueryContext(ctx, `SELECT subject,target_id::text,rule_version,input_digest,status,attempts,generation,retry_count,next_attempt_at,result,updated_at,
 COALESCE(local_rule_version,0),COALESCE(match_rule_version,0),COALESCE(requery_match_version,0),COALESCE(identity_digest,''),COALESCE(gap_digest,''),manual_requested_at,redo_requested_at,patrol_revision,coalesce(file_digest,''),COALESCE(result->'retry'->>'source',''),album_type_version,
 coalesce((SELECT d.file_digest FROM curation_active_match_dismissals d WHERE s.subject='release' AND d.release_id=s.target_id),'')
 FROM curation_work_states s WHERE subject=$1 AND target_id=ANY($2::uuid[])`, subject, targetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make(map[string]WorkState)
	for rows.Next() {
		var s WorkState
		if err := rows.Scan(&s.Subject, &s.TargetID, &s.RuleVersion, &s.InputDigest, &s.Status, &s.Attempts, &s.Generation, &s.RetryCount, &s.NextAttemptAt, &s.Result, &s.UpdatedAt, &s.LocalRuleVersion, &s.MatchRuleVersion, &s.RequeryMatchVersion, &s.IdentityDigest, &s.GapDigest, &s.ManualRequestedAt, &s.RedoRequestedAt, &s.PatrolRevision, &s.FileDigest, &s.RetrySource, &s.AlbumTypeVersion, &s.DismissedFileDigest); err != nil {
			return nil, err
		}
		states[s.TargetID] = s
	}
	return states, rows.Err()
}

type workStateStore interface {
	Execer
	operations.Queryer
}

// 程序写入完成状态和登记介绍待定项共用事务。
func SaveWorkState(ctx context.Context, q workStateStore, s WorkState) error {
	target, completedStatuses := descriptionCompletion(s.Subject)
	if !slices.Contains(completedStatuses, s.Status) {
		return saveWorkState(ctx, q, s)
	}
	if db, ok := q.(*sql.DB); ok {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := saveDescriptionState(ctx, tx, s, target); err != nil {
			return err
		}
		return tx.Commit()
	}
	return saveDescriptionState(ctx, q, s, target)
}

func saveDescriptionState(ctx context.Context, q workStateStore, s WorkState, target string) error {
	enabled, err := descriptionEnabled(ctx, q)
	if err != nil {
		return err
	}
	if err := saveWorkState(ctx, q, s); err != nil || !enabled {
		return err
	}
	return enqueueDescriptions(ctx, q, target, []string{s.TargetID})
}

func saveWorkState(ctx context.Context, q Execer, s WorkState) error {
	_, err := q.ExecContext(ctx, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,attempts,generation,retry_count,next_attempt_at,result,local_rule_version,match_rule_version,requery_match_version,identity_digest,gap_digest,file_digest,album_type_version)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,COALESCE($10::jsonb,'{}'),NULLIF($11::smallint,0),NULLIF($12::smallint,0),NULLIF($13::smallint,0),NULLIF($14,''),NULLIF($15,''),NULLIF($17,''),$18)
 ON CONFLICT(subject,target_id) DO UPDATE SET rule_version=excluded.rule_version,input_digest=excluded.input_digest,status=excluded.status,
 album_type_version=greatest(curation_work_states.album_type_version,excluded.album_type_version),
 attempts=excluded.attempts,generation=excluded.generation,retry_count=excluded.retry_count,result=CASE
 WHEN curation_work_states.manual_requested_at IS DISTINCT FROM $16 AND curation_work_states.result ? 'full_requery'
 THEN (excluded.result-'retry'-'judge') || jsonb_build_object('full_requery',curation_work_states.result->'full_requery')
 WHEN curation_work_states.redo_requested_at IS NOT NULL AND excluded.status='try_later' THEN excluded.result
 ELSE excluded.result-'full_requery' END,updated_at=now(),
 local_rule_version=excluded.local_rule_version,match_rule_version=excluded.match_rule_version,requery_match_version=excluded.requery_match_version,
 identity_digest=excluded.identity_digest,gap_digest=excluded.gap_digest,file_digest=excluded.file_digest,
 needs_work=curation_work_states.manual_requested_at IS DISTINCT FROM $16::timestamptz AND (curation_work_states.manual_requested_at IS NOT NULL
 OR NOT EXISTS (SELECT FROM curation_redo_runs WHERE state='canceled' AND stage='query' AND stage_stamp=$16)),
 manual_requested_at=CASE WHEN curation_work_states.manual_requested_at IS DISTINCT FROM $16
 OR curation_work_states.redo_requested_at IS NOT NULL AND excluded.status='try_later' THEN curation_work_states.manual_requested_at END,
 redo_requested_at=CASE WHEN curation_work_states.manual_requested_at IS DISTINCT FROM $16 OR excluded.status='try_later' THEN curation_work_states.redo_requested_at END,
 next_attempt_at=CASE WHEN curation_work_states.manual_requested_at IS DISTINCT FROM $16 AND (excluded.status='unmatched' OR curation_work_states.redo_requested_at IS NOT NULL)
 THEN curation_work_states.next_attempt_at ELSE excluded.next_attempt_at END`,
		s.Subject, s.TargetID, s.RuleVersion, s.InputDigest, s.Status, s.Attempts, s.Generation, s.RetryCount, s.NextAttemptAt, s.Result, s.LocalRuleVersion, s.MatchRuleVersion, s.RequeryMatchVersion, s.IdentityDigest, s.GapDigest, s.ManualRequestedAt, s.FileDigest, s.AlbumTypeVersion)
	return err
}

type PendingItem struct {
	ArtistWebGeneration                                     *int64              `json:"-"`
	PreparedLanguages                                       []string            `json:"-"`
	PreparedReferenceLinks                                  []map[string]string `json:"-"`
	PreparedLocal                                           map[string]any      `json:"-"`
	PreparedVerification                                    *VerificationPlan   `json:"-"`
	EmptyCount                                              int                 `json:"-"`
	SingleRequest                                           bool                `json:"-"`
	CanonicalTitle, CanonicalArtist                         string              `json:"-"`
	ConversationID                                          string
	ClaimedAt, NextAttemptAt                                *time.Time
	ClaimSourceRecoveryAt                                   *time.Time `json:"-"`
	ItemToolCalls                                           int
	ItemTokens                                              int64
	Attempts, ReviewRetries                                 int
	SourceRetryCount                                        int `json:"-"`
	ShelvedReason                                           *string
	ID, TargetType, TargetID, ArtistID, Kind, Status, Route string
	RuleVersion, MatchRuleVersion                           int16
	IdentityDigest                                          string
	InputDigest                                             string
	Evidence, Candidates, Conflicts                         json.RawMessage
	Resolution                                              *string
	CreatedAt, UpdatedAt                                    time.Time
	ResolvedAt                                              *time.Time
}

// 程序再见到同一组候选时，保留模型已升级的路线及待求证事实。
const sameModelInputsSQL = `(COALESCE(p.identity_digest,p.input_digest)=COALESCE(excluded.identity_digest,excluded.input_digest)
 AND p.candidates=excluded.candidates AND p.conflicts=excluded.conflicts)`

const keepModelRouteSQL = `(` + sameModelInputsSQL + ` OR p.source_retry_count>0)`

// 升级时结清旧识别项；本地辅助和收尾核对仍按规则版本重开空答项。
func ReopenNoResultItems(ctx context.Context, tx *sql.Tx, releases []string, matchVersion int16) error {
	_, err := tx.ExecContext(ctx, `WITH closed AS (
 UPDATE curation_pending_items SET status='resolved',resolution='superseded',resolved_at=now(),updated_at=now(),next_attempt_at=NULL
 WHERE target_id=ANY($1::uuid[]) AND kind IN ('release_match','recording_match') AND status<>'resolved'
 RETURNING id),
 reopened AS (
 UPDATE curation_pending_items p SET
 status=CASE WHEN p.route IN ('lookup','web') THEN 'waiting_route' ELSE 'waiting_model' END,
 empty_count=0,attempts=0,review_retries=0,single_request=false,model_stop_code=NULL,shelved_reason=NULL,shelved_reason_en=NULL,
 conversation_id=NULL,claimed_at=NULL,next_attempt_at=NULL,updated_at=now(),match_rule_version=$2
 FROM curation_work_states w WHERE w.subject='release' AND p.target_id=w.target_id
 AND p.target_id=ANY($1::uuid[]) AND p.status='shelved' AND p.model_stop_code='no_result'
 AND p.kind NOT IN ('release_match','recording_match') AND p.kind NOT IN `+descriptionKinds+` AND COALESCE(p.match_rule_version,w.match_rule_version,w.rule_version)<>$2
 RETURNING p.id)
 UPDATE curation_model_state SET pause_kind=NULL,reason_code=NULL,reason_detail=NULL,reason_detail_en=NULL,retry_at=NULL,streak_items='{}',streak_key=''
 WHERE pause_kind='empty_replies' AND (EXISTS(SELECT FROM reopened WHERE id=ANY(streak_items)) OR EXISTS(SELECT FROM closed WHERE id=ANY(streak_items)))`, releases, matchVersion)
	return err
}

func UpsertPendingItem(ctx context.Context, q Execer, item PendingItem) error {
	target, insert := item.TargetID, `INSERT INTO curation_pending_items AS p(target_type,target_id,kind,status,rule_version,input_digest,evidence,candidates,conflicts,match_rule_version,identity_digest,route)
 SELECT 'release',$1,$2,CASE WHEN $10 IN ('lookup','web') THEN 'waiting_route' ELSE 'waiting_model' END,$3,$4,$5,COALESCE($6::jsonb,'[]'),COALESCE($7::jsonb,'[]'),NULLIF($8::smallint,0),NULLIF($9,''),NULLIF($10,'')
 WHERE NOT EXISTS (SELECT FROM curation_pending_items old WHERE old.target_type='release' AND old.target_id=$1 AND old.kind=$2
 AND old.match_rule_version IS NOT DISTINCT FROM NULLIF($8::smallint,0) AND old.evidence->'generation' IS NOT DISTINCT FROM $5::jsonb->'generation' AND old.resolution IN ('undetermined','kept','suggestion_recorded') AND COALESCE(old.identity_digest,old.input_digest)=COALESCE(NULLIF($9,''),$4)
 AND old.candidates=COALESCE($6::jsonb,'[]') AND old.conflicts=COALESCE($7::jsonb,'[]'))
 ON CONFLICT(target_type,target_id,kind) WHERE status <> 'resolved' AND kind NOT IN ('verify_artist_credit','verify_artist_merge','verify_name','name_patrol','rejudge')`
	if item.TargetType == "artist" {
		target, insert = item.ArtistID, `INSERT INTO curation_pending_items AS p(target_type,artist_id,kind,status,rule_version,input_digest,evidence,candidates,conflicts,match_rule_version,identity_digest,route)
 SELECT 'artist',$1,$2,CASE WHEN $10 IN ('lookup','web') THEN 'waiting_route' ELSE 'waiting_model' END,$3,$4,$5,COALESCE($6::jsonb,'[]'),COALESCE($7::jsonb,'[]'),NULLIF($8::smallint,0),NULLIF($9,''),NULLIF($10,'')
 WHERE NOT EXISTS (SELECT FROM curation_pending_items old WHERE old.target_type='artist' AND old.artist_id=$1 AND old.kind=$2
 AND old.resolution IN ('suggestion_recorded','no_result') AND old.input_digest=$4 AND old.candidates=COALESCE($6::jsonb,'[]')
 AND old.conflicts=COALESCE($7::jsonb,'[]'))
 ON CONFLICT(artist_id,kind) WHERE status <> 'resolved' AND target_type='artist'`
	}
	_, err := q.ExecContext(ctx, insert+` DO UPDATE SET rule_version=excluded.rule_version,input_digest=excluded.input_digest,
 match_rule_version=excluded.match_rule_version,identity_digest=excluded.identity_digest,
 evidence=CASE WHEN `+sameModelInputsSQL+` THEN excluded.evidence || jsonb_strip_nulls(jsonb_build_object(
 'unverified_facts',p.evidence->'unverified_facts','route_history',p.evidence->'route_history'))
 || CASE WHEN p.evidence ? 'redo' THEN jsonb_build_object('redo',p.evidence->'redo') ELSE '{}'::jsonb END ELSE excluded.evidence END,
 candidates=excluded.candidates,conflicts=excluded.conflicts,updated_at=now(),
 route=CASE WHEN `+keepModelRouteSQL+` AND p.route IN ('lookup','web') THEN p.route ELSE excluded.route END,
 status=CASE WHEN p.status='in_progress' THEN p.status WHEN `+keepModelRouteSQL+` AND p.route IN ('lookup','web')
 THEN 'waiting_route' ELSE excluded.status END,
 empty_count=CASE WHEN p.status='shelved' THEN 0 WHEN COALESCE(p.identity_digest,p.input_digest)=COALESCE(excluded.identity_digest,excluded.input_digest) THEN p.empty_count ELSE 0 END,
 single_request=p.single_request AND COALESCE(p.identity_digest,p.input_digest)=COALESCE(excluded.identity_digest,excluded.input_digest),
 model_stop_code=NULL,
 attempts=CASE WHEN p.status='shelved' THEN 0 ELSE p.attempts END,
 reset_item_usage_on_claim=CASE WHEN p.status='shelved' THEN true ELSE p.reset_item_usage_on_claim END,
 shelved_reason_en=CASE WHEN p.status='in_progress' THEN p.shelved_reason_en END,
 shelved_reason=CASE WHEN p.status='in_progress' THEN p.shelved_reason END,
 conversation_id=CASE WHEN p.status='in_progress' THEN p.conversation_id END,
 claimed_at=CASE WHEN p.status='in_progress' THEN p.claimed_at END,
 review_retries=CASE WHEN p.status='in_progress' THEN p.review_retries ELSE 0 END,
 next_attempt_at=CASE WHEN p.empty_count>0 AND COALESCE(p.identity_digest,p.input_digest)<>COALESCE(excluded.identity_digest,excluded.input_digest) THEN NULL WHEN p.status IN ('waiting_model','in_progress') OR (p.status='waiting_route' AND `+keepModelRouteSQL+`) THEN p.next_attempt_at END
 WHERE p.status IN ('waiting_model','waiting_route','in_progress')
 OR (p.status='shelved' AND ((p.model_stop_code='no_result' AND (p.rule_version,p.match_rule_version)
 IS DISTINCT FROM (excluded.rule_version,excluded.match_rule_version)) OR COALESCE(p.identity_digest,p.input_digest)<>COALESCE(excluded.identity_digest,excluded.input_digest) OR (p.model_stop_code IS NULL AND (p.candidates IS DISTINCT FROM excluded.candidates OR
     CASE WHEN p.identity_digest IS NOT NULL AND excluded.identity_digest IS NOT NULL THEN p.identity_digest<>excluded.identity_digest
          ELSE p.input_digest<>excluded.input_digest OR p.conflicts IS DISTINCT FROM excluded.conflicts END))))`, target, item.Kind, item.RuleVersion, item.InputDigest, item.Evidence, item.Candidates, item.Conflicts, item.MatchRuleVersion, item.IdentityDigest, item.Route)
	return err
}

func ResolvePendingItems(ctx context.Context, q Execer, targetID, kind, resolution string) error {
	if kind == "artist_identity" {
		_, err := q.ExecContext(ctx, `WITH closed AS (
 UPDATE curation_pending_items SET status='resolved',resolution=$2,resolved_at=now(),updated_at=now(),next_attempt_at=NULL
 WHERE target_type='artist' AND kind='artist_identity' AND artist_id=$1 AND status<>'resolved' RETURNING id
 ) UPDATE curation_model_exceptions SET status='superseded',decided_at=now(),decided_by=NULL
 WHERE pending_item_id IN (SELECT id FROM closed) AND status='open'`, targetID, resolution)
		return err
	}
	_, err := q.ExecContext(ctx, `UPDATE curation_pending_items SET status='resolved', resolution=$3,updated_at=now(),resolved_at=now()
 WHERE target_type='release' AND target_id=$1 AND kind=$2 AND status IN ('waiting_model','waiting_route','shelved','waiting_human')`, targetID, kind, resolution)
	return err
}
