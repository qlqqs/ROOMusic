package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

var (
	// errUnplannedObservation 表示候选里的观察没有规划记录：规划尚未完成，或该观察所在的 scope 已被暂缓。
	// 不猜测身份，整个候选回滚。
	errUnplannedObservation = errors.New("staged observation has no identity plan")
	// errPlannedTrackMissing 表示规划指定沿用的曲目已经不存在。
	errPlannedTrackMissing = errors.New("planned track no longer exists")
	// errPlannedReleaseMissing 表示规划指定沿用的 Release 已经不存在。
	errPlannedReleaseMissing = errors.New("planned release no longer exists")
	// errInconsistentReleasePlan 表示同一个候选的观察被规划到了不同的 Release。
	errInconsistentReleasePlan = errors.New("staged observations of one candidate disagree on the planned release")
)

// trackPlan 是暂存行上一条观察的曲目规划：沿用哪条曲目（空串表示新建），以及要保存的指纹与文件状态。
type trackPlan struct {
	InPlaceReplacement bool
	MemberChanged      bool
	TrackID            string
	Fingerprint        sql.NullString
	Size               sql.NullInt64
	ModifiedAt         sql.NullTime
	CreatedAt          sql.NullTime
}

// loadTrackPlans 读取候选中全部观察的规划：键为规范化相对路径的曲目规划，以及候选要沿用的 Release
// （空串表示新建）。候选的观察由规划统一分配，必须指向同一个 Release。
func loadTrackPlans(ctx context.Context, tx *sql.Tx, scanID, rootID string, candidate OrganizedCandidate) (map[string]trackPlan, string, error) {
	paths := make([]string, 0, len(candidate.Mediums))
	for _, tracks := range candidate.Mediums {
		for _, track := range tracks {
			paths = append(paths, NormalizedPath(track.Observation.RelativePath))
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT o.relative_path, COALESCE(o.planned_track_id::text,''), o.content_fingerprint,
        o.source_size, o.source_modified_at, o.source_created_at, COALESCE(o.planned_release_id::text,''),
        o.content_changed AND (o.planned_track_id=o.matched_track_id) IS TRUE,
        o.content_changed OR t.id IS NULL OR t.source_status<>'present' OR o.source_size IS DISTINCT FROM t.source_size
        OR o.relative_path<>t.relative_path OR o.planned_release_id IS DISTINCT FROM COALESCE(m.origin_release_id,m.release_id)
        FROM scan_observations o LEFT JOIN tracks t ON t.id=o.planned_track_id LEFT JOIN media m ON m.id=t.medium_id
        WHERE o.scan_run_id=$1::uuid AND o.root_id=$2::uuid AND o.relative_path=ANY($3::text[]) AND o.planned`, scanID, rootID, paths)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	plans := make(map[string]trackPlan, len(paths))
	releaseID := ""
	for rows.Next() {
		var path, plannedRelease string
		var plan trackPlan
		if err := rows.Scan(&path, &plan.TrackID, &plan.Fingerprint, &plan.Size, &plan.ModifiedAt, &plan.CreatedAt,
			&plannedRelease, &plan.InPlaceReplacement, &plan.MemberChanged); err != nil {
			return nil, "", err
		}
		if len(plans) > 0 && plannedRelease != releaseID {
			return nil, "", errInconsistentReleasePlan
		}
		releaseID = plannedRelease
		plans[path] = plan
	}
	return plans, releaseID, rows.Err()
}

// trackRow 只携带扫描拥有的曲目列，未提供的可空值交给 PostgreSQL 解为 NULL。
type trackRow struct {
	ID             string             `json:"id"`
	MediumID       string             `json:"medium_id"`
	Position       int                `json:"position"`
	Title          string             `json:"title"`
	Artist         string             `json:"artist"`
	Disc           int                `json:"disc_number"`
	Path           string             `json:"relative_path"`
	Kind           string             `json:"source_kind"`
	Identity       string             `json:"source_identity"`
	Duration       float64            `json:"duration_seconds"`
	Codec          string             `json:"codec"`
	SampleRate     int                `json:"sample_rate"`
	Channels       int                `json:"channels"`
	Bitrate        int                `json:"bitrate"`
	BitDepth       *int               `json:"bit_depth,omitempty"`
	CueSheet       *string            `json:"cue_sheet_path,omitempty"`
	CueParent      *string            `json:"cue_parent_relative_path,omitempty"`
	CueFile        *string            `json:"cue_referenced_file,omitempty"`
	CueIndex       *int               `json:"cue_index_frames,omitempty"`
	CueEnd         *int               `json:"cue_end_frames,omitempty"`
	CueISRC        *string            `json:"cue_isrc,omitempty"`
	Fingerprint    *string            `json:"content_fingerprint,omitempty"`
	Size           *int64             `json:"source_size,omitempty"`
	ModifiedAt     *time.Time         `json:"source_modified_at,omitempty"`
	CreatedAt      *time.Time         `json:"source_created_at,omitempty"`
	Lyrics         *string            `json:"lyrics,omitempty"`
	LyricsSource   *string            `json:"lyrics_source,omitempty"`
	WorkTitle      *string            `json:"work_title,omitempty"`
	WorkCatalog    *string            `json:"work_catalog,omitempty"`
	WorkIndex      *int               `json:"work_index,omitempty"`
	MovementNumber *int               `json:"movement_number,omitempty"`
	MovementTitle  *string            `json:"movement_title,omitempty"`
	WorkSource     *string            `json:"work_source,omitempty"`
	SortPosition   *int               `json:"sort_position,omitempty"`
	ScanTags       *metadata.ScanTags `json:"scan_tags,omitempty"`
}

func plannedTrackRow(rootID, mediumID string, disc int, placed OrganizedTrack, plan trackPlan, work WorkAssignment) trackRow {
	o := placed.Observation
	artist := o.Artist
	row := trackRow{
		ID: plan.TrackID, MediumID: mediumID, Position: placed.Position, Disc: disc, Title: o.Title,
		Path: o.RelativePath, Kind: o.SourceKind, Identity: SourceIdentityForObservation(rootID, o),
		Duration: o.DurationSeconds, Codec: o.Codec, SampleRate: o.SampleRate, Channels: o.Channels,
		Bitrate: o.Bitrate, BitDepth: nullablePositiveInt(o.BitDepth), CueSheet: nullableString(o.CueSheetPath),
		CueParent: nullableString(o.CueParentRelativePath), CueFile: nullableString(o.CueReferencedFile),
		CueIndex: nullableCueFrame(o.CueIndexFrames, o.CueIndexPresent), CueEnd: nullableCueFrame(o.CueEndFrames, o.CueEndPresent),
		CueISRC: nullableString(o.CueISRC), Lyrics: nullableString(o.Lyrics), LyricsSource: nullableString(o.LyricsSource),
		WorkTitle: nullableString(work.Title), WorkCatalog: nullableString(work.Catalog), WorkIndex: nullablePositiveInt(work.Index),
		MovementNumber: nullablePositiveInt(work.MovementNumber), MovementTitle: nullableString(work.MovementTitle),
		WorkSource: nullableString(work.Source), SortPosition: nullablePositiveInt(placed.SortPosition),
	}
	if plan.Fingerprint.Valid {
		row.Fingerprint = &plan.Fingerprint.String
	}
	if plan.Size.Valid {
		row.Size = &plan.Size.Int64
	}
	if plan.ModifiedAt.Valid {
		modified := plan.ModifiedAt.Time.UTC().Truncate(time.Microsecond)
		row.ModifiedAt = &modified
	}
	if plan.CreatedAt.Valid {
		created := plan.CreatedAt.Time.UTC().Truncate(time.Microsecond)
		row.CreatedAt = &created
	}
	if o.ScanTags != nil {
		tags := *o.ScanTags
		if tags.TitleFeaturedArtist != "" {
			artist = tags.TitleFeaturedArtist
		}
		if tags.DiscTotal > 0 && disc > tags.DiscTotal {
			tags.DiscTotal = disc
		}
		row.ScanTags = &tags
	}
	if row.ID == "" {
		row.ID = uuid.New()
		row.Artist = metadata.CanonicalTrackArtist(artist)
	}
	return row
}

type candidateTracks struct {
	ids, identities []string
	created, reused []trackRow
	children        trackChildren
}

func planCandidateTracks(input CandidateWrite, rootID string, discs []int, mediumIDs map[int]string, plans map[string]trackPlan, creditNames map[string][]string) (candidateTracks, error) {
	var tracks candidateTracks
	for _, disc := range discs {
		for _, placed := range input.Mediums[disc] {
			o := &placed.Observation
			o.RelativePath = NormalizedPath(o.RelativePath)
			plan, ok := plans[o.RelativePath]
			if !ok {
				return candidateTracks{}, errUnplannedObservation
			}
			row := plannedTrackRow(rootID, mediumIDs[disc], disc, placed, plan, input.works[o.RelativePath])
			tracks.ids = append(tracks.ids, row.ID)
			tracks.identities = append(tracks.identities, row.Identity)
			if plan.TrackID == "" {
				tracks.created = append(tracks.created, row)
			} else {
				tracks.reused = append(tracks.reused, row)
			}
			tracks.children.add(row.ID, *o, creditNames)
		}
	}
	return tracks, nil
}

// 先按来源身份唯一索引找出整组持有者。只有发生冲突时才读暂存表的规划结果。
// 本轮还会沿用的持有者保留状态，供后续候选接手或在中途取消后重新配对。
func (t *candidateTracks) vacateSourceIdentities(ctx context.Context, tx *sql.Tx, scanID, rootID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT owner.id::text, w.ordinal
		FROM unnest($1::text[], $2::uuid[]) WITH ORDINALITY AS w(identity, id, ordinal)
		JOIN tracks owner ON owner.source_identity=w.identity AND owner.id<>w.id ORDER BY w.ordinal`, t.identities, t.ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var holders, visibility []string
	positions := make(map[string]int, len(t.ids))
	for i, id := range t.ids {
		positions[id] = i + 1
	}
	for rows.Next() {
		var owner string
		var ordinal int
		if err := rows.Scan(&owner, &ordinal); err != nil {
			return nil, err
		}
		holders = append(holders, owner)
		// 逐轨顺序中，已先搬走的曲目没有单独的可见性刷新。
		if position, ok := positions[owner]; !ok || position > ordinal {
			visibility = append(visibility, owner)
		}
	}
	if err := rows.Err(); err != nil || len(holders) == 0 {
		return nil, err
	}
	// 暂存表没有 planned_track_id 索引：一次取出整组中仍会沿用的持有者，不逐个持有者扫描整根暂存行。
	// 可能转为 missing，同时写回有效观察时间。
	_, err = tx.ExecContext(ctx, `UPDATE tracks t SET source_identity=NULL,observed_at=`+TrackObservedAtSQL+`,
		source_status=CASE WHEN t.id=ANY(ARRAY(SELECT planned_track_id FROM scan_observations
			WHERE scan_run_id=$2::uuid AND root_id=$3::uuid AND planned_track_id=ANY($1::uuid[])))
			THEN t.source_status ELSE 'missing' END WHERE t.id=ANY($1::uuid[])`, holders, scanID, rootID)
	return visibility, err
}

// 显示艺名由艺人投影采用当前扫描观察和标签证据后写回。沿用曲目只更新扫描拥有的列。
const trackScanColumns = `medium_id,position,title,disc_number,relative_path,source_kind,source_identity,
	duration_seconds,codec,sample_rate,channels,bitrate,bit_depth,cue_sheet_path,cue_parent_relative_path,
	cue_referenced_file,cue_index_frames,cue_end_frames,cue_isrc,content_fingerprint,source_size,source_modified_at,
	lyrics,lyrics_source,work_title,work_catalog,work_index,movement_number,movement_title,work_source,sort_position,scan_tags`

func (t *candidateTracks) persist(ctx context.Context, tx *sql.Tx, scanID, rootID string, delta *trackChanges) error {
	if len(t.created) > 0 {
		data, err := json.Marshal(t.created)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO tracks(id,source_root_id,source_status,observed_at,artist,source_created_at,`+trackScanColumns+`)
			SELECT id,$2::uuid,'present',now(),artist,source_created_at,`+trackScanColumns+`
			FROM jsonb_populate_recordset(NULL::tracks,$1::jsonb)`, data, rootID); err != nil {
			return err
		}
	}
	if len(t.reused) > 0 {
		data, err := json.Marshal(t.reused)
		if err != nil {
			return err
		}
		// RETURNING 的字段、艺人、搜索、待关注输入分别与 catalog_track_scan_fields、artistgraph.refreshFacts、
		// searchindex.loadTrackValues、catalog_refresh_attention 同步。子表输入见 trackChildren.persist。
		rows, err := tx.QueryContext(ctx, `UPDATE tracks t SET source_status='present',observed_at=now(),
			source_created_at=COALESCE(t.source_created_at,n.source_created_at),
			(`+trackScanColumns+`)=(n.medium_id,n.position,n.title,n.disc_number,n.relative_path,n.source_kind,n.source_identity,
			n.duration_seconds,n.codec,n.sample_rate,n.channels,n.bitrate,n.bit_depth,n.cue_sheet_path,n.cue_parent_relative_path,
			n.cue_referenced_file,n.cue_index_frames,n.cue_end_frames,n.cue_isrc,n.content_fingerprint,n.source_size,n.source_modified_at,
			n.lyrics,n.lyrics_source,n.work_title,n.work_catalog,n.work_index,n.movement_number,n.movement_title,n.work_source,n.sort_position,n.scan_tags)
			FROM jsonb_populate_recordset(NULL::tracks,$1::jsonb) n WHERE t.id=n.id
 RETURNING t.id::text,old.medium_id<>new.medium_id, old.source_status<>new.source_status,
 (old.position,old.title,old.duration_seconds,old.cue_isrc,old.lyrics,old.work_title)
 IS DISTINCT FROM (new.position,new.title,new.duration_seconds,new.cue_isrc,new.lyrics,new.work_title),
 (old.scan_tags->>'title_featured_artist') IS DISTINCT FROM (new.scan_tags->>'title_featured_artist'),
 (old.title,old.work_title,old.work_catalog) IS DISTINCT FROM (new.title,new.work_title,new.work_catalog),
 (old.relative_path,old.sort_position,old.source_kind,old.source_identity,old.cue_sheet_path,old.cue_parent_relative_path,old.cue_index_frames)
 IS DISTINCT FROM (new.relative_path,new.sort_position,new.source_kind,new.source_identity,new.cue_sheet_path,new.cue_parent_relative_path,new.cue_index_frames)`, data)
		if err != nil {
			return err
		}
		count := 0
		for rows.Next() {
			var id string
			var moved, visibility, fields, artists, search, attention bool
			if err := rows.Scan(&id, &moved, &visibility, &fields, &artists, &search, &attention); err != nil {
				rows.Close()
				return err
			}
			count++
			delta.membership = delta.membership || moved
			delta.fields = delta.fields || fields
			delta.artists = delta.artists || artists
			delta.attention = delta.attention || attention
			if visibility {
				delta.visibility = append(delta.visibility, id)
			}
			if moved || visibility {
				delta.search = append(delta.search, id)
			} else if search {
				delta.checkSearch = append(delta.checkSearch, id)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if count != len(t.reused) {
			return errPlannedTrackMissing
		}
	}
	if len(t.reused) == 0 {
		delta = nil
	}
	return t.children.persist(ctx, tx, scanID, t.ids, delta)
}
