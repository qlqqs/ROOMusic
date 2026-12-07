package ingest

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// TxBeginner 是扫描维护操作开启事务所需的数据库能力。
type TxBeginner interface {
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

// Execer 是在调用方已持有的事务里执行 SQL 所需的最小能力。
type Execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// Attachment 保存发行绑定的根内文件及其图片尺寸。
type Attachment struct {
	RelativePath, Kind, Format string
	Width, Height              int
}

// CandidateWrite 包含在持锁前完成整理的源数据和附件。
type CandidateWrite struct {
	OrganizedCandidate
	works       map[string]WorkAssignment
	attachments []Attachment
}

func PrepareCandidate(c OrganizedCandidate, attachments []Attachment) CandidateWrite {
	return CandidateWrite{OrganizedCandidate: c, works: AssignWorks(c), attachments: attachments}
}

// SavedCandidate 保留成功候选的发行和刷新范围，供批末统一发布。
type SavedCandidate struct {
	ReleaseID   string
	Changes     projections.Changes
	artistNames []string
}

// PersistCandidate 在调用方持有 CATP 的事务中写源数据。nil 附件保留已有清单。
func PersistCandidate(ctx context.Context, tx *sql.Tx, scanID, rootID string, input CandidateWrite, feedback *ScanFeedback) (SavedCandidate, error) {
	candidate := input.OrganizedCandidate
	plans, plannedReleaseID, err := loadTrackPlans(ctx, tx, scanID, rootID, candidate)
	if err != nil {
		return SavedCandidate{}, err
	}
	changed, err := protectLateReplacements(ctx, tx, scanID, rootID, candidate, plans)
	if err != nil {
		return SavedCandidate{}, err
	}
	if changed {
		plans, plannedReleaseID, err = loadTrackPlans(ctx, tx, scanID, rootID, candidate)
		if err != nil {
			return SavedCandidate{}, err
		}
	}
	if err = feedback.beginCandidate(ctx, tx, plans, plannedReleaseID, rootID, candidate); err != nil {
		return SavedCandidate{}, err
	}
	previousReleases, err := previousTrackReleases(ctx, tx, rootID, candidate, plans)
	if err != nil {
		return SavedCandidate{}, err
	}
	trackIDs := make([]string, 0, len(plans))
	var visibility []string
	releaseID, err := persistRelease(ctx, tx, rootID, candidate, plannedReleaseID)
	if err != nil {
		return SavedCandidate{}, err
	}

	if input.attachments != nil {
		if _, err = tx.ExecContext(ctx, "DELETE FROM release_attachments WHERE release_id=$1", releaseID); err != nil {
			return SavedCandidate{}, err
		}
		for _, file := range input.attachments {
			if _, err = tx.ExecContext(ctx, `INSERT INTO release_attachments(release_id,relative_path,kind,image_format,width,height) VALUES($1,$2,$3,$4,$5,$6)`, releaseID, file.RelativePath, file.Kind, nullableString(file.Format), nullablePositiveInt(file.Width), nullablePositiveInt(file.Height)); err != nil {
				return SavedCandidate{}, err
			}
		}
	}
	var mergeTargetID string
	var hasMergeSources bool
	err = tx.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT target_release_id::text FROM release_merges WHERE source_release_id=$1::uuid),''),
		EXISTS(SELECT 1 FROM release_merges WHERE target_release_id=$1::uuid)`, releaseID).Scan(&mergeTargetID, &hasMergeSources)
	if err != nil {
		return SavedCandidate{}, err
	}
	if plannedReleaseID != "" {
		for _, plan := range plans {
			if !plan.MemberChanged {
				continue
			}
			if err = invalidateMemberConfirmation(ctx, tx, cmp.Or(mergeTargetID, releaseID)); err != nil {
				return SavedCandidate{}, err
			}
			break
		}
	}
	discs := make([]int, 0, len(candidate.Mediums))
	for disc := range candidate.Mediums {
		discs = append(discs, disc)
	}
	sort.Ints(discs)
	creditNames := map[string][]string{}
	artistNames := []string{candidate.Artist, candidate.AlbumArtist}
	for _, disc := range discs {
		mediumID, err := persistMedium(ctx, tx, releaseID, mergeTargetID, disc, candidate.MediumTitles[disc])
		if err != nil {
			return SavedCandidate{}, err
		}
		for _, placedTrack := range candidate.Mediums[disc] {
			observation := placedTrack.Observation
			observation.RelativePath = NormalizedPath(observation.RelativePath)
			plan, planned := plans[observation.RelativePath]
			if !planned {
				return SavedCandidate{}, errUnplannedObservation
			}
			identity := SourceIdentityForObservation(rootID, observation)
			vacated, err := vacateSourceIdentity(ctx, tx, scanID, rootID, identity, plan.TrackID)
			if err != nil {
				return SavedCandidate{}, err
			}
			if vacated != "" {
				visibility = append(visibility, vacated)
			}
			var trackID string
			if trackID, err = persistTrack(ctx, tx, rootID, mediumID, identity, disc, placedTrack, observation, plan, input.works[observation.RelativePath]); err != nil {
				return SavedCandidate{}, err
			}
			trackIDs = append(trackIDs, trackID)
			artistNames = append(artistNames, observation.Artist)
			for _, e := range observation.ArtistTagEvidence {
				artistNames = append(artistNames, e.RawValue)
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM track_observations WHERE track_id=$1::uuid", trackID); err != nil {
				return SavedCandidate{}, err
			}
			fields, err := json.Marshal(observation.fieldObservations())
			if err != nil {
				return SavedCandidate{}, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO track_observations(track_id,scan_run_id,field_name,value,source_kind,inferred,observed_at)
    SELECT $1::uuid,$2::uuid,field_name,value,source_kind,inferred,NOW()
    FROM jsonb_to_recordset($3::jsonb) AS o(field_name text,value text,source_kind text,inferred boolean)`, trackID, scanID, fields); err != nil {
				return SavedCandidate{}, err
			}
			if err = persistTrackIdentifiers(ctx, tx, trackID, observation.Identifiers); err != nil {
				return SavedCandidate{}, err
			}
			if err = persistTrackFileIDs(ctx, tx, trackID, observation.FileIDs); err != nil {
				return SavedCandidate{}, err
			}
			if _, err = tx.ExecContext(ctx, "DELETE FROM track_credits WHERE track_id=$1::uuid", trackID); err != nil {
				return SavedCandidate{}, err
			}
			credits, err := splitKnownCredits(ctx, tx, observation.Credits, creditNames)
			if err != nil {
				return SavedCandidate{}, err
			}
			for position, credit := range credits {
				artistNames = append(artistNames, credit.Name)
				if _, err = tx.ExecContext(ctx, "INSERT INTO track_credits(track_id,role,name,detail,source,position) VALUES($1::uuid,$2,$3,NULLIF($4,''),$5,$6)", trackID, credit.Role, credit.Name, credit.Detail, credit.Source, position+1); err != nil {
					return SavedCandidate{}, err
				}
			}
			if err = persistArtistEvidence(ctx, tx, trackID, observation.ArtistTagEvidence); err != nil {
				return SavedCandidate{}, err
			}

		}
	}
	// 除本候选的扫描碟，也清掉因来源文件搬进目标目录而刚被腾空的并入碟。
	if _, err = tx.ExecContext(ctx, `DELETE FROM media m
		WHERE (m.origin_release_id=$1::uuid OR (m.release_id=$1::uuid AND
		    (m.origin_release_id IS NULL OR EXISTS (
		        SELECT 1 FROM scan_observations o WHERE o.scan_run_id=$2::uuid AND o.root_id=$3::uuid
		            AND o.planned_release_id=$1::uuid AND o.previous_release_id=m.origin_release_id AND NOT o.withheld))))
		    AND NOT EXISTS (SELECT 1 FROM tracks WHERE tracks.medium_id=m.id)`, releaseID, scanID, rootID); err != nil {
		return SavedCandidate{}, err
	}
	if mergeTargetID != "" || hasMergeSources {
		targetID := releaseID
		if mergeTargetID != "" {
			targetID = mergeTargetID
			previousReleases = append(previousReleases, targetID)
		}
		if err = LayoutMergedMedia(ctx, tx, targetID); err != nil {
			return SavedCandidate{}, err
		}
	}

	if _, err = tx.ExecContext(ctx, "DELETE FROM release_field_decisions WHERE release_id=$1::uuid", releaseID); err != nil {
		return SavedCandidate{}, err
	}
	for _, decision := range candidate.Decisions {
		if _, err = tx.ExecContext(ctx, `INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates,reason,scan_run_id,candidate_track_counts)
			VALUES($1::uuid,$2,CASE WHEN $9='tied_candidates' OR ($7='per_disc_mcn_v1' AND $3::text='') THEN NULL ELSE to_jsonb($3::text) END,$4,$5,$6,$7,to_jsonb($8::text[]),$9,$10::uuid,to_jsonb($11::int[]))`, releaseID, decision.Field, decision.Value, decision.Source, decision.Confidence, decision.Action, decision.RuleID, decision.Candidates, decision.Reason, scanID, decision.CandidateTrackCounts); err != nil {
			return SavedCandidate{}, err
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM release_scan_values WHERE release_id=$1::uuid", releaseID); err != nil {
		return SavedCandidate{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO release_scan_values(release_id,field,value)
		SELECT release_id,field_key,selected_value FROM release_field_decisions
		WHERE release_id=$1::uuid AND field_key=ANY($2::text[]) AND selected_value IS NOT NULL`, releaseID, releaseScanFields); err != nil {
		return SavedCandidate{}, err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM release_credits WHERE release_id=$1::uuid", releaseID); err != nil {
		return SavedCandidate{}, err
	}
	if candidate.AlbumArtist != "" {
		if _, err = tx.ExecContext(ctx, "INSERT INTO release_credits(release_id,role,name,position) VALUES($1::uuid,'album_artist',$2,1)", releaseID, candidate.AlbumArtist); err != nil {
			return SavedCandidate{}, err
		}
	}
	refs := append([]string(nil), candidate.GroupingRefs...)
	if len(refs) == 0 {
		for _, disc := range discs {
			for _, track := range candidate.Mediums[disc] {
				refs = append(refs, NormalizedPath(track.Observation.RelativePath))
			}
		}
		sort.Strings(refs)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO release_grouping_evidence(release_id,candidate_kind,rule_id,source_refs,reason,scan_run_id)
		VALUES($1::uuid,$2,$3,to_jsonb($4::text[]),$5,$6::uuid)
		ON CONFLICT(release_id) DO UPDATE SET candidate_kind=EXCLUDED.candidate_kind,rule_id=EXCLUDED.rule_id,source_refs=EXCLUDED.source_refs,reason=EXCLUDED.reason,scan_run_id=EXCLUDED.scan_run_id,observed_at=NOW()`, releaseID, candidate.Anchor.Kind, "organizer_v2", refs, strings.Join(candidate.Attention, ";"), scanID); err != nil {
		return SavedCandidate{}, err
	}
	affected := append(previousReleases, releaseID)
	if err := feedback.includeWritten(ctx, tx, releaseID, trackIDs); err != nil {
		return SavedCandidate{}, err
	}
	return SavedCandidate{ReleaseID: releaseID, artistNames: artistNames, Changes: projections.Changes{
		Releases: affected, ArtistReleases: affected, SearchReleases: affected, SearchTracks: trackIDs, VisibilityTracks: visibility,
	}}, nil
}

// persistRelease 写入候选的 Release：规划指定沿用 Release 时更新其字段并把锚点记为最近一次的位置，
// 否则新建 Release 与一个新的 ReleaseGroup（每个新 Release 一个组）。
func persistRelease(ctx context.Context, tx *sql.Tx, rootID string, candidate OrganizedCandidate, plannedReleaseID string) (string, error) {
	anchor := CandidateIdentity(rootID, candidate.Anchor)
	var albumArtist any = candidate.AlbumArtist
	for _, decision := range candidate.Decisions {
		if decision.Field == "album_artist" && decision.Reason == "tied_candidates" {
			albumArtist = nil
			break
		}
	}
	genres := candidate.Genres
	if genres == nil {
		genres = []string{}
	}
	if plannedReleaseID == "" {
		groupID, releaseID := candidate.JoinGroupID, uuid.New()
		if groupID == "" {
			groupID = uuid.New()
			if _, err := tx.ExecContext(ctx, "INSERT INTO release_groups(id) VALUES($1::uuid)", groupID); err != nil {
				return "", err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind,album_artist,year,source_type,media_type,genres,catalog_number,edition,label,barcode,scan_version_terms,album_types,curation_confirmed,curation_changed_at)
			VALUES($1::uuid,$2::uuid,$3,$4,$5::uuid,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,COALESCE($18::text[],'{}'),COALESCE($19::text[],'{}'),false,now())`, releaseID, groupID, candidate.Title, candidate.Artist, rootID, candidate.Anchor.Scope, anchor, string(candidate.Anchor.Kind), albumArtist, releaseYear(candidate), nullableString(candidate.SourceType), nullableString(candidate.MediaType), genres, nullableString(candidate.CatalogNumber), nullableString(candidate.Edition), nullableString(candidate.Label), nullableString(candidate.Barcode), candidate.VersionTerms, candidate.AlbumTypes)
		return releaseID, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE releases SET title=$1,artist=$2,relative_directory=$3,candidate_anchor=$4,candidate_kind=$5,album_artist=$6,year=$7,source_type=$8,media_type=$9,genres=$10,catalog_number=$11,edition=$12,label=$13,barcode=$14,scan_version_terms=COALESCE($16::text[],'{}'),album_types=COALESCE($17::text[],'{}') WHERE id=$15::uuid`, candidate.Title, candidate.Artist, candidate.Anchor.Scope, anchor, string(candidate.Anchor.Kind), albumArtist, releaseYear(candidate), nullableString(candidate.SourceType), nullableString(candidate.MediaType), genres, nullableString(candidate.CatalogNumber), nullableString(candidate.Edition), nullableString(candidate.Label), nullableString(candidate.Barcode), plannedReleaseID, candidate.VersionTerms, candidate.AlbumTypes)
	if err != nil {
		return "", err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return "", err
	} else if changed != 1 {
		return "", errPlannedReleaseMissing
	}
	return plannedReleaseID, nil
}

// orderedTracks 按碟号升序、碟内按位置升序列出候选的全部曲目；不依赖 organizer 已排好的隐含顺序。
func (candidate OrganizedCandidate) orderedTracks() []OrganizedTrack {
	discs := make([]int, 0, len(candidate.Mediums))
	for disc := range candidate.Mediums {
		discs = append(discs, disc)
	}
	sort.Ints(discs)
	var tracks []OrganizedTrack
	for _, disc := range discs {
		medium := append([]OrganizedTrack(nil), candidate.Mediums[disc]...)
		sort.SliceStable(medium, func(i, j int) bool {
			if medium[i].SortPosition != medium[j].SortPosition {
				return medium[i].SortPosition < medium[j].SortPosition
			}
			return medium[i].Position < medium[j].Position
		})
		tracks = append(tracks, medium...)
	}
	return tracks
}

// EmbeddedArtworks 按碟序、曲序列出所有带内嵌封面字节或延迟来源的曲目观察。
func (candidate OrganizedCandidate) EmbeddedArtworks() []SourceObservation {
	var observations []SourceObservation
	for _, track := range candidate.orderedTracks() {
		if len(track.Observation.Artwork) > 0 || track.Observation.ArtworkDeferred {
			observations = append(observations, track.Observation)
		}
	}
	return observations
}

// EmbeddedArtwork 返回按碟序、曲序第一首带内嵌封面的曲目观察；没有则 ok 为 false。
func (candidate OrganizedCandidate) EmbeddedArtwork() (SourceObservation, bool) {
	observations := candidate.EmbeddedArtworks()
	if len(observations) == 0 {
		return SourceObservation{}, false
	}
	return observations[0], true
}

// ArtworkDirectories 返回查找文件夹封面的目录（相对注册根，已规范化并去重，空串表示注册根）：
// 先是发行目录 Anchor.Scope，再按碟序、曲序列出各曲目所在的目录。CUE 虚拟轨的目录是 sheet 所在目录，
// 不是由虚拟路径推出的目录。CUE 使用 sheet 所在目录，保留跨目录录音来源的边界。
func (candidate OrganizedCandidate) ArtworkDirectories() []string {
	directories := []string{NormalizedPath(candidate.Anchor.Scope)}
	seen := map[string]bool{directories[0]: true}
	for _, track := range candidate.orderedTracks() {
		directory := locateObservation(track.Observation).dir
		if !seen[directory] {
			seen[directory] = true
			directories = append(directories, directory)
		}
	}
	return directories
}

func releaseYear(candidate OrganizedCandidate) any {
	// Release 核心列必须与 organizer 已保存的字段决定一致，不能在持久化层把
	// inferred 年份重新计票并覆盖权威 tag/CUE 证据。
	for _, decision := range candidate.Decisions {
		if decision.Field != "year" {
			continue
		}
		year, err := strconv.Atoi(decision.Value)
		if err == nil && year > 0 {
			return year
		}
	}
	return nil
}

func nullableString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func nullablePositiveInt(value int) any {
	if value <= 0 {
		return nil
	}
	return value
}

func nullableCueFrame(value int, present bool) any {
	if !present || value < 0 {
		return nil
	}
	return value
}

// LockProjectionWrites 在扫描取得 scan_runs 或目录业务行锁前建立统一写入顺序。
func LockProjectionWrites(ctx context.Context, tx Execer) error { return writegate.Lock(ctx, tx) }

// MarkMissingSources 只在完整成功扫描的事务中调用。保留搜索值，通过当前 source_status 过滤。
func MarkMissingSources(ctx context.Context, tx *sql.Tx, scanID string, rootIDs []string) error {
	if err := LockProjectionWrites(ctx, tx); err != nil {
		return err
	}
	for _, rootID := range rootIDs {
		rows, err := tx.QueryContext(ctx, `UPDATE tracks SET source_status='missing'
   WHERE source_root_id=$1::uuid AND source_status='present'
   AND observed_at < (SELECT started_at FROM scan_runs WHERE id=$2::uuid) RETURNING id::text`, rootID, scanID)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if err = refreshMissingProjections(ctx, tx, ids); err != nil {
			return err
		}
	}
	return nil
}
