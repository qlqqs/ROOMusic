package program

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 已经出站的请求可在管理员取消后提交一次。新的手动请求、扫描代次或文件依据仍会让旧答复失效。
// 调用处的第 5 个参数均为领取时的请求时间。
const canceledQueryRequestSQL = `(manual_requested_at IS NULL AND redo_requested_at IS NULL AND EXISTS (
 SELECT FROM curation_redo_runs WHERE stage='query' AND state='canceled' AND stage_stamp=$5::timestamptz))`
const sameEditionRequestSQL = `(manual_requested_at IS NOT DISTINCT FROM $5::timestamptz OR ` + canceledQueryRequestSQL + `)`

// 散曲的对应操作属于曲目；普通专辑的对应操作属于发行或发行组。
func requeryOwner(ctx context.Context, q operations.Queryer, e catalog.CurationEvidence) (string, error) {
	kind, id, external := "release", e.ID, e.ExternalID
	if external == "" {
		kind, external = "release_group_match", e.ReleaseGroupMatchID
		if external == "" && e.CandidateKind == "loose_unknown" && len(e.Tracks) == 1 {
			kind, id, external = "track", e.Tracks[0].ID, e.Tracks[0].ExternalID
		}
	}
	var owner string
	err := q.QueryRowContext(ctx, `SELECT l.operation_id FROM external_links l JOIN operations o ON o.id=l.operation_id
 WHERE l.source='musicbrainz' AND l.object_type=$1 AND l.object_id=$2 AND l.external_id=$3
 AND o.origin->>'source'='curation' AND NOT o.origin ? 'confirmed_by' AND o.origin->>'provider' IS DISTINCT FROM 'steward'
 AND NOT EXISTS (SELECT FROM curation_release_match_results m WHERE m.release_id=$4 AND m.source=l.source AND (m.selection IS NOT NULL OR m.found_via_hint))
 AND NOT EXISTS (SELECT FROM curation_active_match_dismissals d WHERE d.release_id=$4)`, kind, id, external, e.ID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return owner, err
}

func (w *Worker) requeryLinkedRelease(ctx context.Context, u *unit, e catalog.CurationEvidence, r sources.ReleaseFinder, f sources.RecordingFinder, step *FingerprintStep, a sources.ArtistFinder, sameGroup groupCheck) (MatchResult, error) {
	owner, err := requeryOwner(ctx, w.db, e)
	if err != nil {
		return MatchResult{}, err
	}
	if owner == "" {
		return MatchResult{}, errQueueUnchanged
	}
	search, err := w.editionUpgradeEvidence(ctx, e, owner)
	if err != nil {
		return MatchResult{}, err
	}
	m, err := matchWithOptions(ctx, search, r, f, step, MatchOptions{Artists: a, retry: &u.matchCursor})
	if err != nil {
		return m, err
	}
	if err = w.ready(ctx); err != nil {
		return m, err
	}
	if err = w.sources.Check(ctx, "musicbrainz"); err != nil {
		return m, err
	}
	group := m.GroupID
	if m.Release != nil {
		group = m.Release.Group.ID
	}
	sameEdition := m.Release != nil && m.Release.ID == e.ExternalID
	oldGroup := existingMatchGroup(e, u.releaseState)
	certain := m.Status == "matched" && !m.Snapshot.Unverified
	inGroup := false
	if certain && !sameEdition {
		if inGroup, err = sameGroup(oldGroup, group); err != nil {
			return m, err
		}
	}
	if inGroup && m.Level == "release" && m.Release != nil && !m.reviewEdition() {
		replaced, err := w.tryReplaceEdition(ctx, u, e, owner, m)
		if err != nil {
			return m, err
		}
		if replaced {
			return m, errReleaseChanged
		}
	}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return m, err
	}
	defer tx.Rollback()
	state := u.releaseState
	if err = lockEditionEvidence(ctx, tx, w.writer, state, e, owner, false); err != nil {
		return m, err
	}
	now := w.opts.Now().UTC()
	disagrees := certain && !sameEdition && group != "" && oldGroup != "" && !inGroup
	sameRecording := m.Recording != nil && len(e.Tracks) == 1 && m.Recording.ID == e.Tracks[0].ExternalID
	agrees := certain && (sameEdition || inGroup || sameRecording)
	// 来源结论承载冲突列表。外部对应、旧版次差异和操作归属仍保留，以便下次重查。
	if disagrees {
		err = recordRequeryDisagreement(ctx, tx, e, state, m, group, owner, now)
	} else if agrees {
		_, err = tx.ExecContext(ctx, `UPDATE curation_release_match_results SET checked_at=$2,status='matched',
 snapshot_id=CASE WHEN reason='requery_disagrees' THEN (SELECT id FROM external_snapshots WHERE source='musicbrainz'
 AND entity_type='release' AND entity_id=$3 ORDER BY fetched_at DESC,request LIMIT 1) ELSE snapshot_id END,
 reason='',conflicts='{}',candidates='[]' WHERE release_id=$1 AND source='musicbrainz'`, e.ID, now, e.ExternalID)
	}
	if err != nil {
		return m, err
	}
	if err = registerLinkedState(ctx, tx, e, now); err != nil {
		return m, err
	}
	if err = tx.Commit(); err != nil {
		return m, err
	}
	return m, errReleaseChanged
}

// 已有对应保持不变时，登记当前规则、输入与文件状态，之后只随新的变化重新排队。
func registerLinkedState(ctx context.Context, tx *sql.Tx, e catalog.CurationEvidence, now time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET status='matched',match_rule_version=$2,rule_version=$2,requery_match_version=NULL,
 manual_requested_at=NULL,redo_requested_at=NULL,needs_work=false,retry_count=0,
 result=result-'full_requery'-'requery_error'-'retry'-'manual_recheck'-'version_clues_changed',
 next_attempt_at=CASE WHEN EXISTS (SELECT FROM curation_edition_matches m WHERE m.release_id=$1 AND (m.level='release_group' OR m.version_uncertain)) THEN $3::timestamptz END,
 input_digest=$4,identity_digest=$5,gap_digest=$6,file_digest=$7,local_rule_version=$8,updated_at=now()
 WHERE subject='release' AND target_id=$1`, e.ID, MatchRuleVersion, now.Add(editionReviewInterval), ReleaseDigest(e), IdentityDigest(e), GapDigest(e), e.FileDigest, LocalRuleVersion)
	return err
}

// groupCheck 判断找到的组是不是现有对应的组，任一编号为空都不算。
type groupCheck func(linked, found string) (bool, error)

// 组被 MusicBrainz 合并后，本地登记的仍是旧编号，来源给的是现用编号。两个编号不同时读一次原对应，取它现在的组再比。
// 一次处理共用一个 groupCheck，最多读一次。
func (w *Worker) linkedGroupCheck(ctx context.Context, e catalog.CurationEvidence, r sources.ReleaseFinder) groupCheck {
	read := false
	var current string
	return func(linked, found string) (bool, error) {
		if linked == "" || found == "" || linked == found {
			return linked != "" && found != "", nil
		}
		if !read {
			var err error
			if current, err = w.currentLinkedGroup(ctx, e, r); err != nil {
				return false, err
			}
			read = true
		}
		return current == found, nil
	}
}

func (w *Worker) currentLinkedGroup(ctx context.Context, e catalog.CurationEvidence, r sources.ReleaseFinder) (string, error) {
	if e.ExternalID != "" {
		release, err := queryResult(r.ReleaseByID(ctx, e.ExternalID))
		return release.Group.ID, err
	}
	group, err := queryResult(w.sources.ReleaseGroupDetails(ctx, "musicbrainz", e.ReleaseGroupMatchID))
	return group.ID, err
}

// 冲突快照同时列出旧对应和这次识别到的对应，同一发行再次重查时更新同一条来源结论。
func recordRequeryDisagreement(ctx context.Context, tx *sql.Tx, e catalog.CurationEvidence, state curation.WorkState, m MatchResult, group, owner string, now time.Time) error {
	old := Candidate{Entity: "release", Source: "musicbrainz", ExternalID: e.ExternalID, ReleaseGroupID: existingMatchGroup(e, state), Title: e.Title, Artist: albumArtist(e), Method: matchMethod(state)}
	if old.ExternalID == "" {
		old.Entity, old.ExternalID = "release_group", e.ReleaseGroupMatchID
	}
	candidate := Candidate{Entity: "release_group", Source: "musicbrainz", ExternalID: group, ReleaseGroupID: group, Title: m.GroupTitle, Artist: credits(m.Credits), Method: m.Method}
	if m.Level == "release" && m.Release != nil {
		candidate = releaseCandidate(m.Method, *m.Release)
		candidate.Entity = "release"
	}
	snapshot := curation.DerivedKey(e.ID, digest([]any{owner, state.RedoRequestedAt, candidate.ExternalID}))
	_, err := tx.ExecContext(ctx, `INSERT INTO curation_release_match_results AS m
 (release_id,source,status,checked_at,reason,conflicts,candidates,snapshot_id,match_operation_id)
 VALUES ($1,'musicbrainz','conflict',$2,'requery_disagrees','{requery_disagrees}',$3,$4,$5)
 ON CONFLICT(release_id,source) DO UPDATE SET status=excluded.status,checked_at=excluded.checked_at,reason=excluded.reason,
 conflicts=excluded.conflicts,candidates=excluded.candidates,snapshot_id=excluded.snapshot_id,match_operation_id=excluded.match_operation_id`, e.ID, now, jsonValue([]Candidate{old, candidate}), snapshot, owner)
	return err
}
