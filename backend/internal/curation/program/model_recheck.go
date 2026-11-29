package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 规则升级可以刷新工作状态的摘要，快照须保留写入时的文件与输入依据。
func recordingSnapshotDigest(input, files string) string {
	return digest([2]string{input, files})
}

func modelRecheckSnapshot(e catalog.CurationEvidence, state curation.WorkState) (MatchSnapshot, error) {
	if state.FileDigest != e.FileDigest || len(state.Result) == 0 {
		return MatchSnapshot{}, nil
	}
	var saved struct {
		Snapshot MatchSnapshot `json:"match_snapshot"`
		Digest   string        `json:"recording_snapshot_digest"`
	}
	if err := json.Unmarshal(state.Result, &saved); err != nil {
		return MatchSnapshot{}, err
	}
	if saved.Snapshot.hasRecordingLookups() && saved.Digest == recordingSnapshotDigest(ReleaseDigest(e), e.FileDigest) {
		return saved.Snapshot, nil
	}
	return MatchSnapshot{}, nil
}

// 只复核原对应；远端读取错误保留原状态，确定不通过后才安排重新识别。
func (w *Worker) recheckModelLink(ctx context.Context, u *unit, e catalog.CurationEvidence, f sources.ReleaseFinder, rf sources.RecordingFinder) (MatchResult, error) {
	snapshot, err := modelRecheckSnapshot(e, u.releaseState)
	if err != nil {
		return MatchResult{}, err
	}
	local := curation.LocalSearchEvidence(e)
	if snapshot.hasRecordingLookups() {
		local = e
		local.Compilation = curation.CompilationEvidence(e)
	}
	local.ArtistMBID = ""
	var m MatchResult
	kind, object, id := "release", e.ID, e.ExternalID
	switch {
	case id != "":
		r, err := queryResult(f.ReleaseByID(ctx, id))
		if err != nil {
			return m, err
		}
		if r.ID != "" {
			if r.ID != id || !completeRelease(&r, id) {
				return m, sources.ErrInvalidResponse
			}
			m = decideAlbum(local, "model", []sources.Release{r}, snapshot)
		}
	case e.ReleaseGroupMatchID != "":
		kind, id = "release_group_match", e.ReleaseGroupMatchID
		group, err := w.sources.ReleaseGroupDetails(ctx, "musicbrainz", id)
		if err != nil && !errors.Is(err, sources.ErrNotFound) {
			return m, err
		}
		if err == nil && (group.ID != id || !group.Complete) {
			return m, sources.ErrInvalidResponse
		}
		for _, r := range group.Editions {
			if !r.Complete || !completeRelease(&r, r.ID) {
				detail, err := queryResult(f.ReleaseByID(ctx, r.ID))
				if err != nil {
					return m, err
				}
				if detail.ID == "" {
					continue
				}
				if detail.ID != r.ID || !completeRelease(&detail, r.ID) {
					return m, sources.ErrInvalidResponse
				}
				r = detail
			}
			if r.Group.ID != id {
				return m, sources.ErrInvalidResponse
			}
			if snapshot.hasRecordingLookups() {
				m = decideAlbum(local, "model", []sources.Release{r}, snapshot)
			} else {
				m = DecideAlbum(local, "model", []sources.Release{r})
			}
			if m.Status == "matched" {
				m = groupMatch(m, []sources.Release{r}, m.Rule)
				m.Release, m.Pairs = nil, nil
				break
			}
		}
	case e.CandidateKind == "loose_unknown" && len(e.Tracks) == 1 && e.Tracks[0].ExternalID != "":
		kind, object, id = "track", e.Tracks[0].ID, e.Tracks[0].ExternalID
		r, err := queryResult(rf.RecordingByID(ctx, id))
		if err != nil {
			return m, err
		}
		if r.ID != "" {
			if r.ID != id {
				return m, sources.ErrInvalidResponse
			}
			m = DecideSingle(local, "search", []sources.Recording{r})
		}
	default:
		return m, errReleaseChanged
	}
	if err := w.ready(ctx); err != nil {
		return m, err
	}
	if err := w.sources.Check(ctx, "musicbrainz"); err != nil {
		return m, err
	}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return m, err
	}
	defer tx.Rollback()
	if err := lockMatchSelection(ctx, tx, e.ID); err != nil {
		return m, err
	}
	entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{e.ID}, w.writer.ArtworkExists)
	if err != nil {
		return m, err
	}
	if ReleaseDigest(entries[e.ID]) != ReleaseDigest(e) {
		return m, errReleaseChanged
	}
	var current bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_work_states
 WHERE subject='release' AND target_id=$1 AND generation=$2 AND result->>'method'='model' AND updated_at=$3
 AND curation_release_file_digest(target_id)=$4 FOR UPDATE)`, e.ID, u.releaseState.Generation, u.releaseState.UpdatedAt, e.FileDigest).Scan(&current)
	if err != nil {
		return m, err
	}
	if !current {
		return m, errReleaseChanged
	}
	if m.Status == "matched" && (kind != "release" || m.Level == "release") {
		var next *time.Time
		if m.reviewEdition() {
			at := w.opts.Now().Add(editionReviewInterval)
			next = &at
		}
		if _, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET status='matched',rule_version=$2,match_rule_version=$2,
 requery_match_version=NULL,next_attempt_at=$4,retry_count=0,needs_work=false,manual_requested_at=NULL,redo_requested_at=NULL,updated_at=now(),
 result=(result-'retry'-'manual_recheck') || jsonb_build_object('accepted_differences',coalesce($3::text[],'{}'),'found_via_hint',true)
 WHERE subject='release' AND target_id=$1`, e.ID, MatchRuleVersion, m.AcceptedDifferences, next); err != nil {
			return m, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO curation_release_match_results(release_id,source,status,checked_at,accepted_differences,found_via_hint,match_operation_id)
 VALUES($1,'musicbrainz','matched',$2,coalesce($3::text[],'{}'),true,(SELECT l.operation_id FROM external_links l WHERE l.source='musicbrainz' AND l.object_type=$4 AND l.object_id=$1 AND l.external_id=$5))
 ON CONFLICT(release_id,source) DO UPDATE SET status='matched',checked_at=excluded.checked_at,accepted_differences=excluded.accepted_differences,found_via_hint=true,match_operation_id=excluded.match_operation_id`, e.ID, w.opts.Now().UTC(), m.AcceptedDifferences, kind, id); err != nil {
			return m, err
		}
		if err := tx.Commit(); err != nil {
			return m, err
		}
		return m, errReleaseChanged
	}
	if _, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET status='pending',generation=generation+1,result='{}',input_digest='',identity_digest=NULL,
 requery_match_version=NULL,next_attempt_at=NULL,retry_count=0,needs_work=true,updated_at=now()
 WHERE subject='release' AND target_id=$1`, e.ID); err != nil {
		return m, err
	}
	if err = w.writer.WithdrawModelLink(ctx, tx, e.ID, kind, object, id); err != nil {
		return m, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM curation_release_match_results WHERE release_id=$1 AND source='musicbrainz' AND status='matched'`, e.ID); err != nil {
		return m, err
	}
	if err = tx.Commit(); err != nil {
		return m, err
	}
	return m, errReleaseChanged
}
