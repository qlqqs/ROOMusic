package program

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type projectionOptions struct {
	plugins                  pluginSources
	descriptionProviders     descriptionProviders
	now                      time.Time
	fingerprints, mediaOnly  bool
	coverChange, lyricChange sql.NullTime
}

func (w *Worker) projectionOptions(ctx context.Context) (projectionOptions, error) {
	opts := projectionOptions{now: w.opts.Now()}
	step, err := w.fingerprintStep(ctx)
	if err != nil {
		return opts, err
	}
	opts.fingerprints = step != nil
	providers, err := w.descriptionProviders(ctx)
	if err != nil {
		return opts, err
	}
	opts.descriptionProviders = providers
	opts.plugins, err = w.identificationSources(ctx)
	if err != nil {
		return opts, err
	}
	for capability, target := range map[sources.Capability]*sql.NullTime{
		sources.CoverArt: &opts.coverChange, sources.LyricsLookup: &opts.lyricChange,
	} {
		ids := w.sources.PluginIDs(capability)
		if capability == sources.CoverArt {
			ids = w.sources.PluginIDs(sources.CoverArt, sources.AlbumTracks)
		}
		if len(ids) == 0 {
			continue
		}
		err = w.db.QueryRowContext(ctx, `SELECT GREATEST(max(s.updated_at),max(k.updated_at))
 FROM curation_source_settings s LEFT JOIN curation_source_keys k ON k.source=s.source
 WHERE s.enabled AND s.source=ANY($1::text[])`, ids).Scan(target)
		if err != nil {
			return opts, err
		}
	}
	return opts, nil
}

func (w *Worker) refreshQueueProjection(ctx context.Context) error {
	clear(w.candidates)
	opts, err := w.projectionOptions(ctx)
	if err != nil {
		return err
	}
	if !opts.fingerprints {
		// 关闭 AcoustID 或移除本地工具后，识别应继续使用其余分支。重新开启时重新登记需求。
		if _, err = w.db.ExecContext(ctx, `UPDATE curation_work_states SET next_attempt_at=$1 WHERE subject='release' AND status='try_later'
            AND result->'retry'->>'step'='acoustid' AND result->'retry'->>'source' IN ('acoustid','local_fingerprint') AND next_attempt_at>$1`, opts.now); err != nil {
			return err
		}
		if _, err = w.db.ExecContext(ctx, `DELETE FROM curation_work_states WHERE subject='fingerprint' AND needs_work`); err != nil {
			return err
		}
	}
	var after *catalog.CurationCursor
	for {
		if err := w.ready(ctx); err != nil {
			return err
		}
		page, err := catalog.PageCurationReleases(ctx, w.db, after, pageSize)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			break
		}
		if after == nil {
			_, err = w.db.ExecContext(ctx, `UPDATE curation_settings SET queue_baseline_at=$1
 WHERE id=1 AND queue_baseline_at IS NULL`, page[0].AddedAt)
			if err != nil {
				return err
			}
		}
		if err = w.projectReleasePage(ctx, page, opts); retrySnapshot(err) {
			continue
		} else if err != nil {
			return err
		}
		w.trackReleaseStability(page)
		after = &page[len(page)-1]
	}
	if err = retryProjection(ctx, w.writer.PruneCorrectionScopes); err != nil {
		return err
	}
	if err := retryProjection(ctx, w.writer.ReconcileLocalAlbumGroups); err != nil {
		return err
	}
	return w.refreshArtists(ctx, nil)
}

func (w *Worker) refreshReleaseQueue(ctx context.Context, releaseID string) error {
	return w.refreshRelease(ctx, releaseID, false)
}

func (w *Worker) refreshRelease(ctx context.Context, releaseID string, mediaOnly bool) error {
	opts, err := w.projectionOptions(ctx)
	if err != nil {
		return err
	}
	opts.mediaOnly = mediaOnly
	row := catalog.CurationCursor{ID: releaseID}
	if err := w.db.QueryRowContext(ctx, `SELECT r.created_at FROM releases r
 JOIN curation_eligible_releases e ON e.id=r.id WHERE r.id=$1`, releaseID).Scan(&row.AddedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if err := w.projectReleasePage(ctx, []catalog.CurationCursor{row}, opts); err != nil {
		return err
	}
	if mediaOnly {
		return nil
	}
	if err := w.writer.RefreshReleaseLocalAlbumGroups(ctx, releaseID); err != nil {
		return err
	}
	artists, err := w.creditedTargets(ctx, "release_id", []string{releaseID})
	if err != nil || len(artists) == 0 {
		return err
	}
	if err := w.refreshArtists(ctx, artists); err != nil {
		return err
	}
	return w.refreshLinkPriorities(ctx, artists)
}

func (w *Worker) projectReleasePage(ctx context.Context, page []catalog.CurationCursor, opts projectionOptions) error {
	ids := make([]string, len(page))
	for i, row := range page {
		ids[i] = row.ID
	}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	entries, err := catalog.LoadCurationEvidence(ctx, tx, ids, w.writer.ArtworkExists)
	if err != nil {
		return err
	}

	if !opts.mediaOnly {
		if err := curation.ProjectReleaseScopes(ctx, tx, ids, entries, MatchRuleVersion); err != nil {
			return err
		}
	}
	missing, err := catalog.CurationMissingArtistLinks(ctx, tx, ids)
	if err != nil {
		return err
	}
	// 文件内容变化或规则升级才重新开启终止项。只检查有断点的发行。
	if _, err = tx.ExecContext(ctx, `UPDATE curation_work_states s SET status='pending',retry_count=0,result=result-'retry',
       next_attempt_at=NULL,needs_work=true,input_digest='',identity_digest=NULL,generation=generation+1,updated_at=now()
       WHERE subject='release' AND target_id=ANY($1::uuid[]) AND result ? 'retry'
       AND NOT EXISTS(SELECT FROM curation_active_match_dismissals d WHERE d.release_id=s.target_id)
       AND (match_rule_version<>$2 OR file_digest IS DISTINCT FROM curation_release_file_digest(s.target_id))`, ids, MatchRuleVersion); err != nil {
		return err
	}
	// 使用仍由自动识别持有的对应登记升级，避免回填先把版本号推进而漏掉复核。
	if _, err = tx.ExecContext(ctx, `UPDATE curation_work_states s SET requery_match_version=$2,needs_work=true
 FROM curation_edition_matches m WHERE s.subject='release' AND s.target_id=m.release_id AND s.target_id=ANY($1::uuid[])
 AND s.status='matched' AND (m.level='release_group' OR m.version_uncertain)
 AND coalesce(s.match_rule_version,s.rule_version)<$2 AND s.requery_match_version IS DISTINCT FROM $2`, ids, MatchRuleVersion); err != nil {
		return err
	}
	releases, err := curation.LoadWorkStates(ctx, tx, "release", ids)
	if err != nil {
		return err
	}
	if !opts.mediaOnly {
		if err := w.advanceReleaseVersions(ctx, tx, entries, releases, opts); err != nil {
			return err
		}
	}
	descriptions, err := curation.LoadWorkStates(ctx, tx, "album_description", ids)
	if err != nil {
		return err
	}
	artworks, err := curation.LoadWorkStates(ctx, tx, "artwork", ids)
	if err != nil {
		return err
	}
	var tracks []string
	for _, e := range entries {
		for _, t := range e.Tracks {
			tracks = append(tracks, t.ID)
		}
	}
	lyrics, err := curation.LoadWorkStates(ctx, tx, "lyrics", tracks)
	if err != nil {
		return err
	}
	var projected []queueProjection
	var completed []mediaRecovery
	var samples []string
	var missingFingerprint []string
	for _, row := range page {
		e, visible := entries[row.ID]
		if !visible {
			continue
		}
		state := releases[e.ID]
		d := releaseInputs(e)
		need := releaseQueueNeeds(e, state, d, opts)
		allowed, hasID := releaseAdmission(e, opts.fingerprints)
		// 已跳过或刚入库的对象仍作为媒体队列的父行；首次可识别时由 pending 恢复。
		skipped := !allowed && snapshotRequest(state) == nil && len(e.StaleAuto) == 0 && (state.TargetID == "" || state.Status == "pending" || state.Status == "done")
		if skipped {
			need = false
			if !opts.fingerprints {
				if withFingerprint, _ := releaseAdmission(e, true); withFingerprint {
					missingFingerprint = append(missingFingerprint, e.ID)
				}
			}
		} else if allowed && state.Status == "done" && (state.FileDigest != d.file || state.InputDigest == "" || state.IdentityDigest != d.identity) {
			need = true
		}
		if opts.fingerprints && need && state.RetrySource == "" && allowed && !hasID && state.Status != "matched" && e.ExternalID == "" && e.ReleaseGroupMatchID == "" {
			for _, t := range sampleFour(e.SortedTracks()) {
				samples = append(samples, t.ID)
			}
		}
		class := e.Classification()
		projected = append(projected, queueProjection{
			Subject: "release", ID: e.ID, Release: e.ID, Class: class.Class,
			HasID: hasID, Skipped: skipped, Gap: class.GapOrder[:], Unlinked: missing[e.ID],
			Added: &row.AddedAt, Identity: d.identity, Need: need,
		})
		cover := subjectEvidence("artwork", e, state)
		coverDigest := ArtworkDigest(cover)
		if e.ExternalArtwork && e.ArtworkFile && !e.LocalArtwork {
			completed = append(completed, mediaRecovery{Subject: "artwork", ID: e.ID, Release: e.ID, input: coverDigest, state: artworks[e.ID]})
		}
		projected = appendMedium(projected, "artwork", e.ID, e.ID, artworkGap(cover), false, coverDigest, artworks[e.ID], opts.coverChange, opts.now)
		for _, t := range e.Tracks {
			input := LyricsDigest(e, t)
			withdraw := lyricsWithdrawal(t)
			if t.ExternalLyrics && !t.LocalLyrics && !withdraw {
				completed = append(completed, mediaRecovery{Subject: "lyrics", ID: t.ID, Release: e.ID, input: input, state: lyrics[t.ID]})
			}
			projected = appendMedium(projected, "lyrics", t.ID, e.ID, lyricsGap(t), withdraw, input, lyrics[t.ID], opts.lyricChange, opts.now)
		}
		stale := false
		for lang, d := range e.Description {
			if d.BasisSource == "musicbrainz" && d.BasisID != e.ExternalGroupID {
				stale = true
				if d.Manual {
					e.Description[lang] = catalog.DescriptionSource{Manual: true}
				} else {
					delete(e.Description, lang)
				}
			}
		}
		if stale {
			if err := curation.WithdrawStaleDescription(ctx, tx, e.ID); err != nil {
				return err
			}
		}
		e.DescriptionProviders = opts.descriptionProviders.forRelease(e)
		input := descriptionDigest(e)
		ranks := releaseDescriptionRanks(e.Description)
		if ranks.lowest() >= catalog.ArtistMediaLicensedRank {
			completed = append(completed, mediaRecovery{Subject: "album_description", ID: e.ID, Release: e.ID, input: input, state: descriptions[e.ID], bioRank: ranks})
		}
		projected = appendMedium(projected, "album_description", e.ID, e.ID, ranks.lowest() < catalog.ArtistMediaLicensedRank, false, input, descriptions[e.ID], sql.NullTime{}, opts.now)
	}
	if err := w.saveMediaProjection(ctx, tx, projected, completed, releaseMediaBindings); err != nil {
		return err
	}
	if !opts.mediaOnly {
		if err := projectPluginReleases(ctx, tx, entries, opts.plugins); err != nil {
			return err
		}
	}
	if len(missingFingerprint) > 0 {
		_, err = tx.ExecContext(ctx, `UPDATE curation_work_states SET result=jsonb_set(result,'{skipped_sources}',
 COALESCE(result->'skipped_sources','{}'::jsonb) || '{"acoustid":"fingerprint"}'::jsonb)
 WHERE subject='release' AND target_id=ANY($1::uuid[])
 AND result->'skipped_sources'->>'acoustid' IS DISTINCT FROM 'fingerprint'`, missingFingerprint)
		if err != nil {
			return err
		}
	}
	if len(samples) > 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO curation_work_states AS s(subject,target_id,rule_version,input_digest,status,generation,queue_release_id,needs_work)
        SELECT 'fingerprint',t.id,$2,r.queue_identity,'pending',r.generation,r.target_id,true
        FROM tracks t JOIN media m ON m.id=t.medium_id JOIN curation_work_states r ON r.subject='release' AND r.target_id=m.release_id
        JOIN curation_stable_releases stable ON stable.id=r.target_id
        WHERE t.id=ANY($1::uuid[]) AND t.source_status='present' AND r.needs_work
        ON CONFLICT(subject,target_id) DO UPDATE SET input_digest=excluded.input_digest, generation=excluded.generation,
        queue_release_id=excluded.queue_release_id,status='pending',needs_work=true
        WHERE (s.input_digest,s.generation,s.queue_release_id) IS DISTINCT FROM (excluded.input_digest,excluded.generation,excluded.queue_release_id)`, samples, resourceRuleVersion)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func releaseQueueNeeds(e catalog.CurationEvidence, state curation.WorkState, d releaseDigests, opts projectionOptions) bool {
	if skipDismissedMatch(state, d.file) {
		return false
	}
	if snapshotRequest(state) != nil || albumTypeBackfillGroup(e, state) != "" {
		return true
	}
	if state.Status == "query_error" && state.MatchRuleVersion == MatchRuleVersion && state.RequeryMatchVersion != MatchRuleVersion {
		return false
	}
	if state.Status == "try_later" && state.RetrySource != "" && state.MatchRuleVersion == MatchRuleVersion {
		return state.NextAttemptAt != nil && !opts.now.Before(*state.NextAttemptAt)
	}
	if len(e.StaleAuto) > 0 {
		return true
	}
	if state.FileDigest != d.file || state.InputDigest != d.full || state.IdentityDigest != d.identity ||
		state.GapDigest != d.gap || state.LocalRuleVersion != LocalRuleVersion || state.MatchRuleVersion != MatchRuleVersion {
		return true
	}
	tracks, artists, merges := matchBackfills(state, e)
	return tracks || artists || merges || needsWork("release", state, d.file, opts.now, opts.fingerprints)
}

type queueProjection struct {
	Subject  string                `json:"subject"`
	ID       string                `json:"id"`
	Release  string                `json:"parent_id,omitempty"`
	Skipped  bool                  `json:"skipped"`
	Need     bool                  `json:"need"`
	Class    catalog.CurationClass `json:"class,omitempty"`
	HasID    bool                  `json:"has_id"`
	Gap      []int                 `json:"gap,omitempty"`
	Unlinked bool                  `json:"unlinked"`
	Added    *time.Time            `json:"added,omitempty"`
	Identity string                `json:"identity_digest,omitempty"`
}

func appendMedium(rows []queueProjection, subject, id, releaseID string, gap, withdraw bool, input string, state curation.WorkState, plugins sql.NullTime, now time.Time) []queueProjection {
	if !gap && !withdraw {
		if state.TargetID == "" {
			return rows
		}
		releaseID = ""
	}
	need := withdraw || gap && (needsWork(subject, state, input, now, false) || plugins.Time.After(state.UpdatedAt))
	return append(rows, queueProjection{Subject: subject, ID: id, Release: releaseID, Need: need})
}

// 同一页的发行、曲目共用一次往返，仅写有变化的投影。身份结论和工作代次由执行者维护。
func saveQueueProjection(ctx context.Context, tx *sql.Tx, rows []queueProjection) error {
	if len(rows) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO curation_work_states AS s
 (subject,target_id,rule_version,input_digest,status,queue_release_id,queue_class,queue_has_id,queue_gap,queue_artist_unlinked,queue_added_at,queue_identity,needs_work,queue_class_revision)
 SELECT p.subject,p.id,CASE p.subject WHEN 'release' THEN $2::smallint WHEN 'lyrics' THEN $4::smallint ELSE $3::smallint END,'',CASE WHEN p.skipped THEN 'done' ELSE 'pending' END,
 p.parent_id,p.class,p.has_id,p.gap,p.unlinked,p.added,p.identity_digest,p.need,CASE WHEN p.subject='release' THEN (SELECT catalog+indexes+merge_inputs FROM catalog_read_versions WHERE id) END
 FROM jsonb_to_recordset($1::jsonb) AS p(subject text,id uuid,parent_id uuid,class text,has_id boolean,gap integer[],unlinked boolean,added timestamptz,identity_digest text,need boolean,skipped boolean)
 ON CONFLICT(subject,target_id) DO UPDATE SET status=CASE WHEN excluded.status='done' AND s.status='pending' THEN 'done'
 WHEN excluded.subject='release' AND excluded.needs_work AND s.status='done' THEN 'pending' ELSE s.status END,queue_release_id=excluded.queue_release_id,queue_class=excluded.queue_class,queue_class_revision=excluded.queue_class_revision,
 queue_has_id=excluded.queue_has_id,queue_gap=excluded.queue_gap,queue_artist_unlinked=excluded.queue_artist_unlinked,
 queue_added_at=excluded.queue_added_at,queue_identity=excluded.queue_identity,needs_work=excluded.needs_work OR s.manual_requested_at IS NOT NULL
 WHERE s.queue_class_revision IS DISTINCT FROM excluded.queue_class_revision OR (excluded.subject='release' AND (excluded.status='done' AND s.status='pending' OR excluded.needs_work AND s.status='done')) OR (s.queue_release_id,s.queue_class,s.queue_has_id,s.queue_gap,s.queue_artist_unlinked,s.queue_added_at,s.queue_identity,s.needs_work)
 IS DISTINCT FROM (excluded.queue_release_id,excluded.queue_class,excluded.queue_has_id,excluded.queue_gap,excluded.queue_artist_unlinked,excluded.queue_added_at,excluded.queue_identity,
 excluded.needs_work OR s.manual_requested_at IS NOT NULL)`, jsonValue(rows), MatchRuleVersion, resourceRuleVersion, LyricsRuleVersion)
	return err
}
