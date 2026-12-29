package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const (
	maxArtworkResourceID   = 255
	MaxReleaseMedia        = 256
	MaxReleaseTrackRows    = 10000
	maxReleaseCredits      = 100
	maxTrackCredits        = 100
	MaxReleaseTrackCredits = 10000

	MaxEvidenceSourceRefs = 100
	legacyCandidateKind   = "legacy"
)

var releaseSearchPredicate = releaseKeywordPredicate("$1", "releases.title", "releases.artist", "releases.album_artist", "track_effective", "t.title")

// 参数是已转义的关键词；列和曲目投影只由目录查询选择。
func releaseKeywordPredicate(param, title, artist, albumArtist, tracks, trackTitle string) string {
	like := " ILIKE '%' || " + param + " || '%' ESCAPE '~'"
	return "(" + title + like + " OR " + artist + like + " OR coalesce(" + albumArtist + ",'')" + like + `
		OR EXISTS (
			SELECT 1 FROM media search_media
			JOIN ` + tracks + ` t ON t.medium_id = search_media.id
			WHERE search_media.release_id = releases.id
			  AND t.source_status = 'present' AND ` + trackTitle + like + "))"
}

// VisibleReleaseIDsSQL 返回至少有一首现存曲目的发行，供集合查询复用。
const VisibleReleaseIDsSQL = "SELECT releases.id FROM releases WHERE " + releasesql.ReleaseVisiblePredicate

// Queryer 是读取 Release 图所需的最小数据库能力。
type Queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Store 提供 Release 图的只读投影。它不写数据，也不做权限判断；传输层负责鉴权与响应映射。
type Store struct {
	database Queryer
	browse   *browseCaches
}

// NewStore 返回读取 database 的 Store。
func NewStore(database Queryer) *Store {
	return &Store{database: database, browse: &browseCaches{lifecycle: context.Background(),
		library: newBrowseCache[*browseLibrary]("library"), artists: newBrowseCache[[]BrowseArtist]("artists"), artistLibrary: newBrowseCache[*artistLibrary]("artist_library"),
		stats: newBrowseCache[CatalogStats]("stats"), presentTracks: newBrowseCache[int64]("present_tracks")}}
}

var (
	// ErrReleaseNotFound 表示 Release 不存在，或它没有任何当前存在的曲目。
	ErrReleaseNotFound = errors.New("release not found")
	// ErrQuery 表示查询本身没能执行（数据库不可用）；不带它的错误表示读取行或投影失败。
	ErrQuery = errors.New("catalog query failed")
)

// ListParams 是 Release 列表的已校验参数：Search 已去除首尾空白，Page 与 PageSize 都大于 0。
type ListParams struct {
	// Sort 仅用于组列表；空值等价于标题排序。发行列表忽略它。
	Sort              ReleaseGroupSort
	Search            string
	AttentionRequired bool
	Page, PageSize    int
}

// ReleasePage 是一页 Release 摘要和分页；Items 永远非 nil。带筛选词时总数有界。
type ReleasePage struct {
	Items []ReleaseSummary
	SearchPagination
}

type ReleaseDates struct {
	ReleaseDate      *string `json:"release_date"`
	FirstReleaseDate *string `json:"first_release_date"`
	Country          *string `json:"country"`
}

// ReleaseHeader 是详情里不属于摘要的 Release 字段；流派为空列表，其余空白文本以 nil 表示。
type ReleaseHeader struct {
	ReleaseDates
	CandidateKind                          string
	Genres                                 []string
	CatalogNumber, Edition, Label, Barcode *string
	Revision                               int64
	FieldLayers                            map[string]ShownField
}

// listReleasesLegacy 保留旧匹配与浏览顺序；非空 q 的调用方已开启同一读取快照。
func (s *Store) listReleasesLegacy(ctx context.Context, params ListParams) (ReleasePage, error) {
	whereClause := " WHERE " + releasesql.ReleaseVisiblePredicate
	queryArgs := []any{}
	if params.Search != "" {
		whereClause += " AND " + releaseSearchPredicate
		queryArgs = append(queryArgs, escapeLikePattern(params.Search))
	}
	if params.AttentionRequired {
		whereClause += " AND " + releasesql.ReleaseAttentionExpression + " > 0"
	}

	countLimit := ""
	if params.Search != "" {
		countLimit = " LIMIT 1001"
	}
	result := ReleasePage{SearchPagination: ExactPagination(params.Page, params.PageSize, 0)}
	var total int64
	if err := s.database.QueryRowContext(ctx, "SELECT COUNT(*) FROM (SELECT 1 FROM "+releasesql.ReleaseSource+whereClause+countLimit+") counted", queryArgs...).Scan(&total); err != nil {
		return ReleasePage{}, fmt.Errorf("%w: count releases: %w", ErrQuery, err)
	}
	result.Total = total
	if params.Search != "" {
		result.Total, result.TotalRelation = boundedSearchTotal(total)
	}
	listQuery := "SELECT " + releasesql.ReleaseSummaryProjection + " FROM " + releasesql.ReleaseSource + releasesql.ReleaseSummaryArtworkJoin + whereClause +
		" ORDER BY catalog_list_sort_key(releases.title) COLLATE \"C\",catalog_list_sort_key(releases.artist) COLLATE \"C\",releases.id LIMIT $" + strconv.Itoa(len(queryArgs)+1) +
		" OFFSET $" + strconv.Itoa(len(queryArgs)+2)
	listArgs := append(append([]any{}, queryArgs...), params.PageSize+1, (params.Page-1)*params.PageSize)
	rows, err := s.database.QueryContext(ctx, listQuery, listArgs...)
	if err != nil {
		return ReleasePage{}, fmt.Errorf("%w: list releases: %w", ErrQuery, err)
	}
	defer rows.Close()
	result.Items = make([]ReleaseSummary, 0, params.PageSize)
	for rows.Next() {
		if len(result.Items) == params.PageSize {
			result.HasMore = true
			break
		}
		item, scanErr := scanReleaseSummary(rows)
		if scanErr != nil {
			return ReleasePage{}, scanErr
		}
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		return ReleasePage{}, err
	}
	return result, nil
}

// LoadReleaseHeader 读取详情里摘要以外的 Release 字段。
func (s *Store) LoadReleaseHeader(ctx context.Context, releaseID string) (ReleaseHeader, error) {
	var candidateKind, catalogNumber, edition, label, barcode sql.NullString
	var canonicalID, genresJSON string
	var dates ReleaseDates
	genres := []string{}
	var revision int64
	err := s.database.QueryRowContext(ctx, `SELECT
		id::text,
		candidate_kind,
		to_jsonb(genres)::text,
		NULLIF(BTRIM(catalog_number),''),
		NULLIF(BTRIM(edition),''),
		NULLIF(BTRIM(label),''),
		NULLIF(BTRIM(barcode),''),
		edit_revision,
    (SELECT value #>> '{}' FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NULL AND field='release_date' AND shown),
    (SELECT value #>> '{}' FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NULL AND field='first_release_date' AND shown),
    (SELECT value #>> '{}' FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NULL AND field='country' AND shown)
  FROM release_effective WHERE id=$1::uuid`, releaseID).Scan(&canonicalID, &candidateKind, &genresJSON, &catalogNumber, &edition, &label, &barcode, &revision, &dates.ReleaseDate, &dates.FirstReleaseDate, &dates.Country)
	if err != nil {
		return ReleaseHeader{}, err
	}
	if err := json.Unmarshal([]byte(genresJSON), &genres); err != nil {
		return ReleaseHeader{}, err
	}
	fields, err := s.ShownFieldLayers(ctx, canonicalID, "")
	if err != nil {
		return ReleaseHeader{}, err
	}
	return ReleaseHeader{
		ReleaseDates: dates, CandidateKind: normalizeCandidateKind(candidateKind.String),
		Genres:        genres,
		CatalogNumber: releasesql.StringPointerFromNull(catalogNumber),
		Edition:       releasesql.StringPointerFromNull(edition),
		Label:         releasesql.StringPointerFromNull(label),
		Barcode:       releasesql.StringPointerFromNull(barcode),
		Revision:      revision,
		FieldLayers:   fields,
	}, nil
}

// ReleaseExists 报告 Release 行是否存在（不要求有可见曲目，供管理员读取证据时使用）。
func (s *Store) ReleaseExists(ctx context.Context, releaseID string) (bool, error) {
	var exists bool
	err := s.database.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM releases WHERE id=$1::uuid)`, releaseID).Scan(&exists)
	return exists, err
}

// LoadReleaseSummary 读取可见 Release 的摘要；不存在或没有可见曲目时返回 ErrReleaseNotFound。
func (s *Store) LoadReleaseSummary(ctx context.Context, releaseID string) (ReleaseSummary, error) {
	summary, err := scanReleaseSummary(s.database.QueryRowContext(ctx,
		"SELECT "+releasesql.ReleaseSummaryProjection+" FROM "+releasesql.ReleaseSource+releasesql.ReleaseSummaryArtworkJoin+" WHERE releases.id=$1::uuid AND "+releasesql.ReleaseVisiblePredicate,
		releaseID,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return ReleaseSummary{}, ErrReleaseNotFound
	}
	return summary, err
}

func (s *Store) LoadReleaseMedia(ctx context.Context, releaseID string) ([]ReleaseMedium, error) {
	return browseRead(ctx, s, func(snapshot *Store) ([]ReleaseMedium, error) {
		return snapshot.loadReleaseMedia(ctx, releaseID, "")
	})
}

func (s *Store) loadReleaseMedia(ctx context.Context, releaseID, trackID string) ([]ReleaseMedium, error) {
	var optionalTrack *string
	if trackID != "" {
		optionalTrack = &trackID
	}
	rows, err := s.database.QueryContext(ctx, `SELECT
		m.id::text,m.position,m.title,
		t.id::text,t.title,t.artist,t.position,t.relative_path,t.source_kind,
		NULLIF(dd.duration_seconds,0),NULLIF(BTRIM(t.codec),''),NULLIF(t.bit_depth,0),NULLIF(t.sample_rate,0),NULLIF(t.channels,0),NULLIF(t.bitrate,0),
		t.cue_index_frames,t.cue_end_frames,NULLIF(BTRIM(t.cue_isrc),''),`+releasesql.TrackArtistRefsProjection+`,
		`+releasesql.TrackArtistTagText+`,t.work_index,t.work_title,t.movement_title,
 coalesce((SELECT nullif(value,'null'::jsonb) FROM catalog_field_layers WHERE track_id=t.id AND field='works' AND shown),'[]')
		FROM media m
		JOIN track_effective t ON t.medium_id=m.id AND t.source_status='present'
		LEFT JOIN track_display_durations dd ON dd.track_id=t.id
		WHERE m.release_id=$1::uuid AND ($3::uuid IS NULL OR t.id=$3)
		ORDER BY m.position,m.id,COALESCE(t.sort_position,t.position),t.id
		LIMIT $2`, releaseID, MaxReleaseTrackRows+1, optionalTrack)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	media := make([]ReleaseMedium, 0)
	mediumIndexes := make(map[string]int)
	type trackLocation struct {
		medium int
		track  int
	}
	trackLocations := make(map[string]trackLocation)
	rowCount := 0
	for rows.Next() {
		rowCount++
		if rowCount > MaxReleaseTrackRows {
			return nil, errors.New("release track projection exceeds bound")
		}
		var mediumID, mediumTitle, trackID, trackTitle, trackArtist, sourcePath, sourceKind string
		var mediumPosition, trackPosition int
		var works, artistRefs []byte
		var tagText *string
		var duration sql.NullFloat64
		var codec, isrc, workTitle, movementTitle sql.NullString
		var bitDepth, sampleRate, channels, bitrate, cueIndex, cueEnd, workIndex sql.NullInt64
		if err := rows.Scan(
			&mediumID, &mediumPosition, &mediumTitle,
			&trackID, &trackTitle, &trackArtist, &trackPosition, &sourcePath, &sourceKind,
			&duration, &codec, &bitDepth, &sampleRate, &channels, &bitrate,
			&cueIndex, &cueEnd, &isrc, &artistRefs, &tagText,
			&workIndex, &workTitle, &movementTitle, &works,
		); err != nil {
			return nil, err
		}
		mediumIndex, exists := mediumIndexes[mediumID]
		if !exists {
			if len(media) == MaxReleaseMedia {
				return nil, errors.New("release medium projection exceeds bound")
			}
			mediumIndex = len(media)
			mediumIndexes[mediumID] = mediumIndex
			media = append(media, ReleaseMedium{ID: mediumID, Position: mediumPosition, Title: mediumTitle, Tracks: []ReleaseTrack{}})
		}
		track := ReleaseTrack{
			ID:              trackID,
			Title:           trackTitle,
			Artist:          trackArtist,
			Position:        trackPosition,
			Source:          releasesql.SafeSourceLabel(sourcePath, i18n.FromContext(ctx)),
			SourceKind:      sourceKind,
			DurationSeconds: floatPointerFromNull(duration),
			Codec:           releasesql.StringPointerFromNull(codec),
			BitDepth:        releasesql.IntPointerFromNull(bitDepth),
			SampleRate:      releasesql.IntPointerFromNull(sampleRate),
			Channels:        releasesql.IntPointerFromNull(channels),
			Bitrate:         releasesql.IntPointerFromNull(bitrate),
			Credits:         []ReleaseCredit{},
		}
		if err := json.Unmarshal(works, &track.Works); err != nil {
			return nil, err
		}
		if workIndex.Valid {
			track.Work = &ReleaseTrackWork{
				Index:    int(workIndex.Int64),
				Title:    workTitle.String,
				Movement: releasesql.StringPointerFromNull(movementTitle),
			}
		}
		projection, err := readArtistProjection(artistRefs)
		if err != nil {
			return nil, err
		}
		track.ArtistRefs = projection.displayRefs()
		track.Artist = projection.displayText(track.Artist, tagText, track.ArtistRefs)
		if strings.Contains(strings.ToLower(sourceKind), "cue") || cueIndex.Valid || cueEnd.Valid || isrc.Valid {
			track.Cue = &ReleaseCue{
				IndexFrames: releasesql.IntPointerFromNull(cueIndex),
				EndFrames:   releasesql.IntPointerFromNull(cueEnd),
				ISRC:        releasesql.StringPointerFromNull(isrc),
			}
			if cueIndex.Valid {
				seconds := float64(cueIndex.Int64) / 75
				track.Cue.StartSeconds = &seconds
			}
			if cueEnd.Valid {
				seconds := float64(cueEnd.Int64) / 75
				track.Cue.EndSeconds = &seconds
			}
		}
		trackIndex := len(media[mediumIndex].Tracks)
		media[mediumIndex].Tracks = append(media[mediumIndex].Tracks, track)
		trackLocations[trackID] = trackLocation{medium: mediumIndex, track: trackIndex}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	creditRows, err := s.database.QueryContext(ctx, `SELECT
		t.id::text,c.role,c.name,c.detail
 FROM catalog_field_layers credit
 JOIN tracks t ON t.id=credit.track_id AND t.source_status='present'
 CROSS JOIN LATERAL (
 SELECT role,name,detail,position FROM track_credits WHERE track_id=t.id AND credit.layer='scan'
 UNION ALL
 SELECT item->>'role',item->>'name',NULL,ord FROM jsonb_array_elements(nullif(credit.value,'null')) WITH ORDINALITY external(item,ord) WHERE credit.layer='external'
 ) c
		JOIN media m ON m.id=t.medium_id
		WHERE credit.release_id=$1 AND credit.field='role_credits' AND credit.shown AND ($3::uuid IS NULL OR t.id=$3)
		ORDER BY m.position,m.id,COALESCE(t.sort_position,t.position),t.id,c.position,c.role,c.name
		LIMIT $2`, releaseID, MaxReleaseTrackCredits+1, optionalTrack)
	if err != nil {
		return nil, err
	}
	defer creditRows.Close()
	creditCounts := make(map[string]int)
	totalCredits := 0
	for creditRows.Next() {
		if totalCredits == MaxReleaseTrackCredits {
			return nil, errors.New("release track credit projection exceeds bound")
		}
		var trackID string
		var credit ReleaseCredit
		if err := creditRows.Scan(&trackID, &credit.Role, &credit.Name, &credit.Detail); err != nil {
			return nil, err
		}
		location, exists := trackLocations[trackID]
		if !exists {
			return nil, errors.New("track credit projection references an unavailable track")
		}
		if creditCounts[trackID] == maxTrackCredits {
			return nil, errors.New("track credit projection exceeds per-track bound")
		}
		media[location.medium].Tracks[location.track].Credits = append(
			media[location.medium].Tracks[location.track].Credits,
			credit,
		)
		creditCounts[trackID]++
		totalCredits++
	}
	if err := creditRows.Err(); err != nil {
		return nil, err
	}
	targets := make([]creditArtistRefTarget, 0, totalCredits)
	for i := range media {
		for j := range media[i].Tracks {
			track := &media[i].Tracks[j]
			for k := range track.Credits {
				targets = append(targets, creditArtistRefTarget{subjectID: track.ID, credit: &track.Credits[k]})
			}
		}
	}
	if err := s.loadCreditArtistRefs(ctx, targets, releasesql.TrackCreditArtistRefsProjection); err != nil {
		return nil, err
	}
	trackIDs := make([]string, 0, len(trackLocations))
	for id := range trackLocations {
		trackIDs = append(trackIDs, id)
	}
	names, err := s.shownLayers(ctx, trackIDs, true)
	if err != nil {
		return nil, err
	}
	for id, marks := range names {
		location := trackLocations[id]
		track := &media[location.medium].Tracks[location.track]
		track.FieldLayers = marks
	}
	return media, nil
}

// LoadReleaseCredits 读取专辑级署名。专辑艺人有人工修正或自动值时，扫描写入的 album_artist 署名被修正值取代，
// 与头部显示的有效专辑艺人一致。其他角色的引用取自发行内现存曲目的有效署名。
func (s *Store) LoadReleaseCredits(ctx context.Context, releaseID string) ([]ReleaseCredit, error) {
	return browseRead(ctx, s, func(snapshot *Store) ([]ReleaseCredit, error) {
		return snapshot.loadReleaseCredits(ctx, releaseID)
	})
}

func (s *Store) loadReleaseCredits(ctx context.Context, releaseID string) ([]ReleaseCredit, error) {
	rows, err := s.database.QueryContext(ctx, `WITH album_artist_override AS (
 SELECT value #>> '{}' AS text_value FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NULL
 AND field='album_artist' AND shown AND layer<>'scan'
) SELECT role,name,NULL::text,`+releasesql.ReleaseCreditArtistRefsProjection+` FROM (
 SELECT credit.role,credit.name,credit.position FROM release_credits credit
 WHERE credit.release_id=$1::uuid AND (credit.role<>'album_artist' OR NOT EXISTS (SELECT 1 FROM album_artist_override))
 UNION ALL SELECT 'album_artist',text_value,1 FROM album_artist_override WHERE text_value IS NOT NULL
 ) credits ORDER BY position,role,name LIMIT $2`, releaseID, maxReleaseCredits+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	credits := make([]ReleaseCredit, 0)
	for rows.Next() {
		if len(credits) == maxReleaseCredits {
			return nil, errors.New("release credit projection exceeds bound")
		}
		var credit ReleaseCredit
		var refs []byte
		if err := rows.Scan(&credit.Role, &credit.Name, &credit.Detail, &refs); err != nil {
			return nil, err
		}
		credit.ArtistRefs, err = decodeArtistRefsForDisplay(refs, &credit.Name)
		if err != nil {
			return nil, err
		}
		credits = append(credits, credit)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var targets []creditArtistRefTarget
	for i := range credits {
		credit := &credits[i]
		switch credit.Role {
		case "lyricist", "composer", "arranger", "conductor", "performer", "producer":
			targets = append(targets, creditArtistRefTarget{subjectID: releaseID, credit: credit})
		}
	}
	if err := s.loadCreditArtistRefs(ctx, targets, releasesql.ReleaseRoleCreditArtistRefsProjection); err != nil {
		return nil, err
	}
	return credits, nil
}

func (s *Store) LoadReleaseEvidence(ctx context.Context, releaseID string) (ReleaseEvidence, error) {
	return browseRead(ctx, s, func(snapshot *Store) (ReleaseEvidence, error) { return snapshot.releaseEvidence(ctx, releaseID) })
}

func (s *Store) releaseEvidence(ctx context.Context, releaseID string) (ReleaseEvidence, error) {
	fields, err := s.layerEvidence(ctx, releaseID)
	if err != nil {
		return ReleaseEvidence{}, err
	}
	result := ReleaseEvidence{ReleaseID: releaseID, Fields: fields}
	var grouping ReleaseGroupingEvidence
	var sourceRefsJSON, reason string
	err = s.database.QueryRowContext(ctx, `SELECT candidate_kind,rule_id,source_refs::text,COALESCE(reason,'') FROM release_grouping_evidence WHERE release_id=$1::uuid ORDER BY observed_at DESC,id DESC LIMIT 1`, releaseID).Scan(&grouping.CandidateKind, &grouping.RuleID, &sourceRefsJSON, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return ReleaseEvidence{}, err
	}
	grouping.CandidateKind = normalizeCandidateKind(grouping.CandidateKind)
	sourceRefs, truncated, err := releasesql.DecodeBoundedStringArray(sourceRefsJSON, MaxEvidenceSourceRefs, true)
	if err != nil {
		return ReleaseEvidence{}, err
	}
	grouping.SourceRefs = sourceRefs
	result.Truncated = result.Truncated || truncated
	grouping.ReasonCodes, truncated = releasesql.SplitBoundedReasonCodes(reason)
	result.Truncated = result.Truncated || truncated
	result.Grouping = &grouping
	return result, nil
}

func scanReleaseSummary(row interface{ Scan(...any) error }) (ReleaseSummary, error) {
	var columns ReleaseSummaryColumns
	if err := row.Scan(columns.ScanTargets()...); err != nil {
		return ReleaseSummary{}, err
	}
	return columns.Summary()
}

// ReleaseSummaryColumns 收集 releasesql.ReleaseSummaryProjection 的原始列。ScanTargets 给出 Scan 的目标（调用方可以在后面追加自己的列），
// Summary 再解释 nullable 列并校验封面；列表、详情与按组投影都经过它，只有一处解释这些列。
type ReleaseSummaryColumns struct {
	result                                                             ReleaseSummary
	albumTypes, artistRefs, albumArtistRefs                            []byte
	albumArtist, sourceType, mediaType, artworkResourceID, artworkMIME sql.NullString
	year, artworkWidth, artworkHeight                                  sql.NullInt64
}

func (columns *ReleaseSummaryColumns) ScanTargets() []any {
	return []any{
		&columns.result.ID,
		&columns.result.Title,
		&columns.result.AlbumTitle,
		&columns.result.GroupTitle,
		&columns.result.Edition,
		&columns.result.Artist,
		&columns.albumArtist,
		&columns.year,
		&columns.sourceType,
		&columns.mediaType,
		&columns.albumTypes,
		&columns.result.MediumCount,
		&columns.result.TrackCount,
		&columns.result.AttentionCount,
		&columns.artworkResourceID,
		&columns.artworkMIME,
		&columns.artworkWidth,
		&columns.artworkHeight,
		&columns.artistRefs,
		&columns.albumArtistRefs,
	}
}

func (columns *ReleaseSummaryColumns) Summary() (ReleaseSummary, error) {
	result := columns.result
	if err := json.Unmarshal(columns.albumTypes, &result.AlbumTypes); err != nil {
		return ReleaseSummary{}, err
	}
	result.AlbumArtist = releasesql.StringPointerFromNull(columns.albumArtist)
	result.Year = releasesql.IntPointerFromNull(columns.year)
	result.SourceType = releasesql.StringPointerFromNull(columns.sourceType)
	result.MediaType = releasesql.StringPointerFromNull(columns.mediaType)
	var err error
	result.ArtistRefs, err = decodeArtistRefsForDisplay(columns.artistRefs, &result.Artist)
	if err != nil {
		return ReleaseSummary{}, err
	}
	result.AlbumArtistRefs, err = decodeArtistRefsForDisplay(columns.albumArtistRefs, result.AlbumArtist)
	if err != nil {
		return ReleaseSummary{}, err
	}
	result.Artwork, err = releaseArtworkFromProjection(columns.artworkResourceID, columns.artworkMIME, columns.artworkWidth, columns.artworkHeight)
	if err != nil {
		return ReleaseSummary{}, err
	}
	return result, nil
}

// MetadataSummary 为元数据核对页保留有效字段的文字，链接仍指向当前艺人身份。
func (columns *ReleaseSummaryColumns) MetadataSummary() (ReleaseSummary, error) {
	result, err := columns.Summary()
	if err != nil {
		return ReleaseSummary{}, err
	}
	result.Artist = columns.result.Artist
	result.AlbumArtist = releasesql.StringPointerFromNull(columns.albumArtist)
	return result, nil
}

// ReleaseArtworks 按发行编号批量读取与专辑摘要相同的封面投影。
func (s *Store) ReleaseArtworks(ctx context.Context, releaseIDs []string) (map[string]*ReleaseArtwork, error) {
	result := make(map[string]*ReleaseArtwork, len(releaseIDs))
	if len(releaseIDs) == 0 {
		return result, nil
	}
	rows, err := s.database.QueryContext(ctx, `SELECT releases.id, `+releasesql.ReleaseSummaryArtworkProjection+
		` FROM releases`+releasesql.ReleaseSummaryArtworkJoin+` WHERE releases.id = ANY($1::uuid[])`, releaseIDs)
	if err != nil {
		return nil, fmt.Errorf("%w: load release artworks: %w", ErrQuery, err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var resourceID, mime sql.NullString
		var width, height sql.NullInt64
		if err := rows.Scan(&id, &resourceID, &mime, &width, &height); err != nil {
			return nil, err
		}
		art, err := releaseArtworkFromProjection(resourceID, mime, width, height)
		if err != nil {
			return nil, err
		}
		result[id] = art
	}
	return result, rows.Err()
}

func releaseArtworkFromProjection(resourceID, mime sql.NullString, width, height sql.NullInt64) (*ReleaseArtwork, error) {
	presentColumns := 0
	for _, present := range []bool{resourceID.Valid, mime.Valid, width.Valid, height.Valid} {
		if present {
			presentColumns++
		}
	}
	if presentColumns == 0 {
		return nil, nil
	}
	if presentColumns != 4 {
		return nil, errors.New("incomplete artwork projection")
	}
	if err := validateArtworkRef(resourceID.String); err != nil {
		return nil, err
	}
	switch mime.String {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
	default:
		return nil, errors.New("unsupported artwork MIME type")
	}
	const maxArtworkDimension = int64(1<<31 - 1)
	if width.Int64 <= 0 || height.Int64 <= 0 || width.Int64 > maxArtworkDimension || height.Int64 > maxArtworkDimension {
		return nil, errors.New("invalid artwork dimensions")
	}
	return &ReleaseArtwork{
		ResourceID: resourceID.String,
		MIME:       mime.String,
		Width:      int(width.Int64),
		Height:     int(height.Int64),
	}, nil
}

func SafeRelativeSourceRef(value string) (string, bool) {
	return releasesql.SafeRelativeSourceRef(value)
}

func normalizeCandidateKind(value string) string {
	switch value {
	case "ordinary_directory", "strict_multidisc", "box_leaf", "same_dir_split", "format_split", "loose_album", "loose_unknown":
		return value
	default:
		return legacyCandidateKind
	}
}

func floatPointerFromNull(value sql.NullFloat64) *float64 {
	if !value.Valid {
		return nil
	}
	result := value.Float64
	return &result
}

func escapeLikePattern(query string) string {
	return releasesql.EscapeLikePattern(query)
}

func validateArtworkRef(id string) error {
	if id == "" || len(id) > maxArtworkResourceID ||
		id == "." || id == ".." ||
		!utf8.ValidString(id) || strings.ContainsAny(id, `/\\`) ||
		strings.IndexFunc(id, unicode.IsControl) >= 0 {
		return errors.New("unsafe artwork resource identifier")
	}
	return nil
}
