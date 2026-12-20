package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

var ErrAnalysisTrackNotFound = errors.New("analysis track not found")

// ChangedScanTimeSQL 与扫描反馈共用提交边界。反馈降级时也唤醒依赖目录的消费者。
const ChangedScanTimeSQL = `SELECT r.finished_at FROM scan_runs r WHERE r.finished_at IS NOT NULL AND (
 r.feedback_version=1 AND coalesce(r.report_state,'unavailable') NOT IN ('ready','partial')
 OR EXISTS (SELECT FROM scan_catalog_changes c WHERE c.scan_run_id=r.id)
 OR EXISTS (SELECT FROM scan_added_releases a WHERE a.scan_run_id=r.id))
 ORDER BY r.finished_at DESC LIMIT 1`

// TrackAnalysisCandidate 是工作者读取的一首曲目及其分析输入快照。
type TrackAnalysisCandidate struct {
	TrackID, RootID, RootPath, RelativePath, SourceKind, ReleaseID string
	ContentFingerprint                                             *string
	SourceSize                                                     int64
	SourceModifiedAt                                               time.Time
	CueParentRelativePath                                          *string
	CueIndexFrames, CueEndFrames                                   *int32
	DiscNumber, Position                                           int
	NeedsLoudness, NeedsEmbedding                                  bool
}

// TrackAnalysisResult 是一次分析器的输出；Failed 时只使用 FailureCategory。
type TrackAnalysisResult struct {
	LoudnessRangeLU, SamplePeakDBFS                 *float64
	Status, FailureCategory                         string
	IntegratedLUFS, TruePeakDBTP                    *float64
	DurationMS, LeadingSilenceMS, TrailingSilenceMS *int32
	Waveform                                        []byte
}

// TrackAnalysisProgress 是候选总数及已完成、当前不可重试失败的数量。
type TrackAnalysisProgress struct {
	Total, Analyzed, Failed          int64
	SonicAnalyzed, SonicFailed       int64
	CombinedAnalyzed, CombinedFailed int64
	SonicRemainingSeconds            *int64
}

type TrackAnalysisWaveform struct {
	Points int    `json:"points"`
	Peaks  []byte `json:"peaks"`
}

type TrackAnalysisData struct {
	LoudnessRangeLU   *float64              `json:"loudness_range_lu"`
	SamplePeakDBFS    *float64              `json:"sample_peak_dbfs"`
	IntegratedLUFS    *float64              `json:"integrated_lufs"`
	TruePeakDBTP      *float64              `json:"true_peak_dbtp"`
	TrackGainDB       *float64              `json:"track_gain_db"`
	DurationMS        *int32                `json:"duration_ms"`
	LeadingSilenceMS  *int32                `json:"leading_silence_ms"`
	TrailingSilenceMS *int32                `json:"trailing_silence_ms"`
	Waveform          TrackAnalysisWaveform `json:"waveform"`
}

type AlbumAnalysis struct {
	ReleaseID string  `json:"release_id"`
	GainDB    float64 `json:"gain_db"`
	PeakDBTP  float64 `json:"peak_dbtp"`
}

type TrackAnalysisResponse struct {
	TrackID  string             `json:"track_id"`
	Status   string             `json:"status"`
	Analysis *TrackAnalysisData `json:"analysis"`
	Album    *AlbumAnalysis     `json:"album"`
}

// AnalysisCandidateFilter 用 Only 指定优先曲序，用 Exclude 排除正在分析的曲目。
type AnalysisCandidateFilter struct {
	Only        []string
	Exclude     []string
	Loudness    bool
	Model       string
	TagsVersion int16
}

// ListAnalysisCandidates 使用相同的快照和重试判定筛选优先曲目与全库候选。
func (s *Store) ListAnalysisCandidates(ctx context.Context, version int16, limit int, filter AnalysisCandidateFilter) ([]TrackAnalysisCandidate, error) {
	query := `WITH candidates AS (
 SELECT t.id,t.source_root_id,lr.path,t.relative_path,t.source_kind,
 t.content_fingerprint,t.source_size,t.source_modified_at,t.cue_parent_relative_path,t.cue_index_frames,t.cue_end_frames,
 m.release_id,t.disc_number,t.position,COALESCE(a.status='done',false) AS has_loudness,
 ($6::boolean AND (a.analyzer_version IS DISTINCT FROM $1 OR ` + analysisRetrySQL("a") + `)) AS needs_loudness,
 ($4::text <> '' AND (e.track_id IS NULL OR (e.status='done' AND e.tags_version IS DISTINCT FROM $5) OR ` + analysisRetrySQL("e") + `)) AS needs_embedding
 FROM tracks t JOIN media m ON m.id=t.medium_id JOIN library_roots lr ON lr.id=t.source_root_id
 LEFT JOIN track_analyses a ON a.track_id=t.id AND ` + analysisSnapshotSQL("a", "t") + `
 LEFT JOIN track_embeddings e ON $4::text <> '' AND e.track_id=t.id AND e.model=$4 AND ` + analysisSnapshotSQL("e", "t") + `
 WHERE ` + analysisEligibleSQL + ` AND NOT (t.id = ANY(COALESCE($3::text[]::uuid[], '{}')))
 ) SELECT id::text,source_root_id::text,path,relative_path,source_kind,
 content_fingerprint,source_size,source_modified_at,cue_parent_relative_path,cue_index_frames,cue_end_frames,
 release_id::text,disc_number,position,needs_loudness,needs_embedding
 FROM candidates WHERE (needs_loudness OR needs_embedding)`
	args := []any{version, limit, filter.Exclude, filter.Model, filter.TagsVersion, filter.Loudness}
	if len(filter.Only) > 0 {
		query += ` AND id = ANY($7::text[]::uuid[]) ORDER BY array_position($7::text[], id::text)`
		args = append(args, filter.Only)
	} else {
		query += ` ORDER BY (needs_loudness AND needs_embedding) DESC,has_loudness,
 (source_kind='cue_virtual'),release_id,disc_number,position,id`
	}
	rows, err := s.database.QueryContext(ctx, query+` LIMIT $2`, args...)
	if err != nil {
		return nil, fmt.Errorf("list analysis candidates: %w", err)
	}
	defer rows.Close()
	result := make([]TrackAnalysisCandidate, 0, limit)
	for rows.Next() {
		var item TrackAnalysisCandidate
		var fingerprint, cueParent sql.NullString
		var cueIndex, cueEnd sql.NullInt32
		if err := rows.Scan(&item.TrackID, &item.RootID, &item.RootPath, &item.RelativePath, &item.SourceKind,
			&fingerprint, &item.SourceSize, &item.SourceModifiedAt, &cueParent, &cueIndex, &cueEnd,
			&item.ReleaseID, &item.DiscNumber, &item.Position, &item.NeedsLoudness, &item.NeedsEmbedding); err != nil {
			return nil, err
		}
		if fingerprint.Valid {
			item.ContentFingerprint = &fingerprint.String
		}
		if cueParent.Valid {
			item.CueParentRelativePath = &cueParent.String
		}
		if cueIndex.Valid {
			item.CueIndexFrames = &cueIndex.Int32
		}
		if cueEnd.Valid {
			item.CueEndFrames = &cueEnd.Int32
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// SaveTrackAnalysis 按输入快照 UPSERT 结果；同版本、同快照的连续失败递增次数，其余情况从 1 开始。
func (s *Store) SaveTrackAnalysis(ctx context.Context, candidate TrackAnalysisCandidate, version int16, result TrackAnalysisResult) error {
	var waveform, failureCategory any
	if result.Status == "done" {
		waveform = result.Waveform
	}
	if result.FailureCategory != "" {
		failureCategory = result.FailureCategory
	}
	writer, ok := s.database.(interface {
		ExecContext(context.Context, string, ...any) (sql.Result, error)
	})
	if !ok {
		return fmt.Errorf("save track analysis: database is not writable")
	}
	_, err := writer.ExecContext(ctx, `INSERT INTO track_analyses(
 track_id,analyzer_version,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,status,
 integrated_lufs,true_peak_dbtp,duration_ms,leading_silence_ms,trailing_silence_ms,waveform,failure_category,
 loudness_range_lu,sample_peak_dbfs,attempts,analyzed_at)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,1,NOW())
 ON CONFLICT(track_id) DO UPDATE SET analyzer_version=EXCLUDED.analyzer_version,
 content_fingerprint=EXCLUDED.content_fingerprint,source_size=EXCLUDED.source_size,source_modified_at=EXCLUDED.source_modified_at,
 cue_index_frames=EXCLUDED.cue_index_frames,cue_end_frames=EXCLUDED.cue_end_frames,status=EXCLUDED.status,
 integrated_lufs=EXCLUDED.integrated_lufs,true_peak_dbtp=EXCLUDED.true_peak_dbtp,duration_ms=EXCLUDED.duration_ms,
 leading_silence_ms=EXCLUDED.leading_silence_ms,trailing_silence_ms=EXCLUDED.trailing_silence_ms,waveform=EXCLUDED.waveform,
 failure_category=EXCLUDED.failure_category,
 loudness_range_lu=EXCLUDED.loudness_range_lu,sample_peak_dbfs=EXCLUDED.sample_peak_dbfs,
 attempts=CASE WHEN track_analyses.analyzer_version=EXCLUDED.analyzer_version AND
  `+analysisSnapshotSQL("track_analyses", "EXCLUDED")+` AND
  track_analyses.status='failed' AND EXCLUDED.status='failed' THEN track_analyses.attempts+1 ELSE 1 END,
 analyzed_at=NOW()`, candidate.TrackID, version, candidate.ContentFingerprint, candidate.SourceSize, candidate.SourceModifiedAt,
		candidate.CueIndexFrames, candidate.CueEndFrames, result.Status, result.IntegratedLUFS, result.TruePeakDBTP, result.DurationMS,
		result.LeadingSilenceMS, result.TrailingSilenceMS, waveform, failureCategory, result.LoudnessRangeLU, result.SamplePeakDBFS)
	if err != nil {
		return fmt.Errorf("save track analysis: %w", err)
	}
	return nil
}

const analysisEligibleSQL = `t.source_status='present' AND lr.status='active' AND t.source_size IS NOT NULL AND t.source_modified_at IS NOT NULL`

// 两种分析的快照和冷却时间使用同一判定。参数只取查询中指定的表别名。
func analysisSnapshotSQL(a, b string) string {
	return fmt.Sprintf(`(%[1]s.content_fingerprint,%[1]s.source_size,%[1]s.source_modified_at,%[1]s.cue_index_frames,%[1]s.cue_end_frames)
 IS NOT DISTINCT FROM (%[2]s.content_fingerprint,%[2]s.source_size,%[2]s.source_modified_at,%[2]s.cue_index_frames,%[2]s.cue_end_frames)`, a, b)
}

func analysisRetrySQL(alias string) string {
	return fmt.Sprintf(`(%[1]s.status='failed' AND %[1]s.attempts < 3 AND %[1]s.analyzed_at < NOW() - INTERVAL '24 hours')`, alias)
}

// NextAnalysisRetry 在队列耗尽时取仍在库且快照有效的失败项的最早重试时间。
func (s *Store) NextAnalysisRetry(ctx context.Context, version int16, filter AnalysisCandidateFilter) (sql.NullTime, error) {
	var next sql.NullTime
	err := s.database.QueryRowContext(ctx, `SELECT min(f.analyzed_at)+interval '24 hours' FROM (
 SELECT a.analyzed_at FROM track_analyses a JOIN tracks t ON t.id=a.track_id AND `+analysisSnapshotSQL("a", "t")+`
 JOIN library_roots lr ON lr.id=t.source_root_id WHERE `+analysisEligibleSQL+`
 AND $3::boolean AND a.analyzer_version=$1 AND a.status='failed' AND a.attempts<3
 UNION ALL SELECT e.analyzed_at FROM track_embeddings e JOIN tracks t ON t.id=e.track_id AND `+analysisSnapshotSQL("e", "t")+`
 JOIN library_roots lr ON lr.id=t.source_root_id WHERE `+analysisEligibleSQL+`
 AND e.model=$2 AND e.status='failed' AND e.attempts<3) f`, version, filter.Model, filter.Loudness).Scan(&next)
	return next, err
}

// analysisProgressTTL 与前端进度查询的过期时间一致：同一进程里所有用户共用一次全库聚合。
const analysisProgressTTL = 30 * time.Second

type analysisProgressKey struct {
	version, tagsVersion int16
	model                string
	estimateSonic        bool
}

// AnalysisProgressCache 是进程内共享的进度缓存：参数相同时 30 秒内复用上次结果，并发读取排队等同一次查询。
// 零值可用；只用于展示进度和“相似曲目”等入口，计数最多滞后 30 秒。
type AnalysisProgressCache struct {
	mu    sync.Mutex
	key   analysisProgressKey
	value TrackAnalysisProgress
	at    time.Time
}

func (c *AnalysisProgressCache) Load(ctx context.Context, s *Store, version int16, model string, tagsVersion int16, estimateSonic bool) (TrackAnalysisProgress, error) {
	key := analysisProgressKey{version: version, tagsVersion: tagsVersion, model: model, estimateSonic: estimateSonic}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && c.key == key && time.Since(c.at) < analysisProgressTTL {
		return c.value, nil
	}
	value, err := s.AnalysisProgress(ctx, version, model, tagsVersion, estimateSonic)
	if err != nil {
		return value, err
	}
	c.key, c.value, c.at = key, value, time.Now()
	return value, nil
}

// AnalysisProgress 在同一数据库快照中统计两种分析各自的进度及合并进度。
func (s *Store) AnalysisProgress(ctx context.Context, version int16, model string, tagsVersion int16, estimateSonic bool) (TrackAnalysisProgress, error) {
	var result TrackAnalysisProgress
	err := s.database.QueryRowContext(ctx, `WITH track_status AS (
 SELECT a.status='done' AS loudness_done,
 a.status='failed' AND NOT `+analysisRetrySQL("a")+` AS loudness_failed,
 e.status='done' AND e.tags_version=$3 AS sonic_done,
 e.status='failed' AND NOT `+analysisRetrySQL("e")+` AS sonic_failed
 FROM tracks t JOIN library_roots lr ON lr.id=t.source_root_id
 LEFT JOIN track_analyses a ON a.track_id=t.id AND a.analyzer_version=$1 AND `+analysisSnapshotSQL("a", "t")+`
 LEFT JOIN track_embeddings e ON e.track_id=t.id AND e.model=$2 AND `+analysisSnapshotSQL("e", "t")+`
 WHERE `+analysisEligibleSQL+`
 ), counts AS (
 SELECT COUNT(*) AS total,
 COUNT(*) FILTER (WHERE loudness_done) AS analyzed,
 COUNT(*) FILTER (WHERE loudness_failed) AS failed,
 COUNT(*) FILTER (WHERE sonic_done) AS sonic_analyzed,
 COUNT(*) FILTER (WHERE sonic_failed) AS sonic_failed,
 COUNT(*) FILTER (WHERE loudness_done AND sonic_done) AS combined_analyzed,
 COUNT(*) FILTER (WHERE (loudness_done OR loudness_failed) AND (sonic_done OR sonic_failed)
  AND (loudness_failed OR sonic_failed)) AS combined_failed
 FROM track_status
 ) SELECT counts.*, CASE WHEN $4 THEN (
 SELECT CEIL((counts.total - counts.sonic_analyzed - counts.sonic_failed)
  * EXTRACT(EPOCH FROM NOW() - MIN(e.analyzed_at)) / COUNT(*))::bigint
 FROM track_embeddings e
 WHERE e.model=$2 AND e.analyzed_at BETWEEN NOW()-INTERVAL '60 minutes' AND NOW()
 HAVING COUNT(*) >= 10
 ) END FROM counts`, version, model, tagsVersion, estimateSonic).Scan(&result.Total, &result.Analyzed, &result.Failed,
		&result.SonicAnalyzed, &result.SonicFailed, &result.CombinedAnalyzed, &result.CombinedFailed, &result.SonicRemainingSeconds)
	if err != nil {
		return TrackAnalysisProgress{}, fmt.Errorf("read analysis progress: %w", err)
	}
	return result, nil
}

// LoadTrackAnalysis 返回当前快照的分析状态；任意版本的成功结果均可使用，专辑就绪时附带增益。
func (s *Store) LoadTrackAnalysis(ctx context.Context, trackID string, version int16) (TrackAnalysisResponse, error) {
	return readWithLocalJITOff(ctx, s.database.(ReadTransactionBeginner), func(tx *sql.Tx) (TrackAnalysisResponse, error) {
		return NewStore(tx).loadTrackAnalysis(ctx, trackID, version)
	})
}

func (s *Store) loadTrackAnalysis(ctx context.Context, trackID string, version int16) (TrackAnalysisResponse, error) {
	response := TrackAnalysisResponse{TrackID: trackID, Status: "pending"}
	var trackFingerprint, analysisFingerprint sql.NullString
	var trackSize, analysisSize sql.NullInt64
	var trackModified, analysisModified sql.NullTime
	var trackCueIndex, trackCueEnd, analysisCueIndex, analysisCueEnd sql.NullInt32
	var rowVersion sql.NullInt16
	var status sql.NullString
	var failedTerminal bool
	var integrated, peak, loudnessRange, samplePeak sql.NullFloat64
	var duration, leading, trailing sql.NullInt32
	var waveform []byte
	var releaseID string
	err := s.database.QueryRowContext(ctx, `SELECT t.content_fingerprint,t.source_size,t.source_modified_at,t.cue_index_frames,t.cue_end_frames,m.release_id::text,
 a.analyzer_version,a.content_fingerprint,a.source_size,a.source_modified_at,a.cue_index_frames,a.cue_end_frames,a.status,
 COALESCE(a.status='failed' AND (a.attempts>=3 OR a.analyzed_at>=NOW()-INTERVAL '24 hours'),FALSE),
 a.integrated_lufs,a.true_peak_dbtp,a.duration_ms,a.leading_silence_ms,a.trailing_silence_ms,a.waveform,
 a.loudness_range_lu,a.sample_peak_dbfs
 FROM tracks t JOIN media m ON m.id=t.medium_id LEFT JOIN track_analyses a ON a.track_id=t.id
 WHERE t.id=$1::uuid AND t.source_status='present'`, trackID).Scan(
		&trackFingerprint, &trackSize, &trackModified, &trackCueIndex, &trackCueEnd, &releaseID,
		&rowVersion, &analysisFingerprint, &analysisSize, &analysisModified, &analysisCueIndex, &analysisCueEnd,
		&status, &failedTerminal, &integrated, &peak, &duration, &leading, &trailing, &waveform, &loudnessRange, &samplePeak)
	if errors.Is(err, sql.ErrNoRows) {
		return response, ErrAnalysisTrackNotFound
	}
	if err != nil {
		return response, fmt.Errorf("load track analysis: %w", err)
	}
	if !rowVersion.Valid || !sameAnalysisSnapshot(
		trackFingerprint, analysisFingerprint, trackSize, analysisSize, trackModified, analysisModified,
		trackCueIndex, analysisCueIndex, trackCueEnd, analysisCueEnd) {
		return response, nil
	}
	if status.String == "failed" {
		if rowVersion.Int16 == version && failedTerminal {
			response.Status = "failed"
		}
		return response, nil
	}
	response.Status = "done"
	data := &TrackAnalysisData{
		IntegratedLUFS: roundedDBNullable(integrated), TruePeakDBTP: roundedDBNullable(peak),
		LoudnessRangeLU: roundedDBNullable(loudnessRange), SamplePeakDBFS: roundedDBNullable(samplePeak),
		DurationMS: nullInt32Pointer(duration), LeadingSilenceMS: nullInt32Pointer(leading),
		TrailingSilenceMS: nullInt32Pointer(trailing), Waveform: TrackAnalysisWaveform{Points: len(waveform), Peaks: waveform},
	}
	if integrated.Valid && peak.Valid {
		// 计算增益使用存储精度；仅面向 API 展示的 LUFS/峰值按一位小数舍入。
		data.TrackGainDB = trackGainDB(integrated.Float64, peak.Float64)
	}
	response.Analysis = data
	album, err := s.albumAnalysis(ctx, releaseID, version)
	if err != nil {
		return TrackAnalysisResponse{}, err
	}
	response.Album = album
	return response, nil
}

func sameAnalysisSnapshot(trackFingerprint, analysisFingerprint sql.NullString, trackSize, analysisSize sql.NullInt64,
	trackModified, analysisModified sql.NullTime, trackCueIndex, analysisCueIndex, trackCueEnd, analysisCueEnd sql.NullInt32) bool {
	return trackFingerprint.Valid == analysisFingerprint.Valid && (!trackFingerprint.Valid || trackFingerprint.String == analysisFingerprint.String) &&
		trackSize.Valid == analysisSize.Valid && (!trackSize.Valid || trackSize.Int64 == analysisSize.Int64) &&
		trackModified.Valid == analysisModified.Valid && (!trackModified.Valid || trackModified.Time.Equal(analysisModified.Time)) &&
		trackCueIndex.Valid == analysisCueIndex.Valid && (!trackCueIndex.Valid || trackCueIndex.Int32 == analysisCueIndex.Int32) &&
		trackCueEnd.Valid == analysisCueEnd.Valid && (!trackCueEnd.Valid || trackCueEnd.Int32 == analysisCueEnd.Int32)
}

func nullInt32Pointer(value sql.NullInt32) *int32 {
	if !value.Valid {
		return nil
	}
	return &value.Int32
}

func trackGainDB(lufs, peak float64) *float64 {
	return roundedDB(math.Min(-14-lufs, -0.5-peak))
}

func roundedDB(value float64) *float64 {
	rounded := math.Round(value*10) / 10
	return &rounded
}

func roundedDBNullable(value sql.NullFloat64) *float64 {
	if !value.Valid {
		return nil
	}
	return roundedDB(value.Float64)
}

func (s *Store) albumAnalysis(ctx context.Context, releaseID string, version int16) (*AlbumAnalysis, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT t.content_fingerprint,t.source_size,t.source_modified_at,t.cue_index_frames,t.cue_end_frames,
 a.analyzer_version,a.content_fingerprint,a.source_size,a.source_modified_at,a.cue_index_frames,a.cue_end_frames,a.status,
 a.attempts,a.analyzed_at,NOW(),a.integrated_lufs,a.true_peak_dbtp,a.duration_ms
 FROM tracks t JOIN media m ON m.id=t.medium_id JOIN library_roots lr ON lr.id=t.source_root_id
 LEFT JOIN track_analyses a ON a.track_id=t.id
 WHERE m.release_id=$1::uuid AND t.source_status='present' AND lr.status='active'
 AND t.source_size IS NOT NULL AND t.source_modified_at IS NOT NULL`, releaseID)
	if err != nil {
		return nil, fmt.Errorf("load album analysis: %w", err)
	}
	defer rows.Close()
	var energy, durationSum float64
	var peakMax float64
	var hasPeak, pending bool
	for rows.Next() {
		var tf, af sql.NullString
		var ts, as sql.NullInt64
		var tm, am sql.NullTime
		var ti, ai, te, ae sql.NullInt32
		var av sql.NullInt16
		var status sql.NullString
		var attempts sql.NullInt32
		var analyzedAt, databaseNow sql.NullTime
		var lufs, peak sql.NullFloat64
		var duration sql.NullInt32
		if err := rows.Scan(&tf, &ts, &tm, &ti, &te, &av, &af, &as, &am, &ai, &ae, &status,
			&attempts, &analyzedAt, &databaseNow, &lufs, &peak, &duration); err != nil {
			return nil, err
		}
		snapshotMatches := av.Valid && sameAnalysisSnapshot(tf, af, ts, as, tm, am, ti, ai, te, ae)
		if !snapshotMatches {
			pending = true
			continue
		}
		if status.String == "failed" {
			if av.Int16 != version || (attempts.Valid && attempts.Int32 < 3 && analyzedAt.Valid && databaseNow.Valid && analyzedAt.Time.Before(databaseNow.Time.Add(-24*time.Hour))) {
				pending = true
			}
			continue
		}
		if status.String != "done" {
			pending = true
			continue
		}
		if !lufs.Valid || !peak.Valid || !duration.Valid || duration.Int32 <= 0 {
			continue
		}
		weight := float64(duration.Int32)
		energy += weight * math.Pow(10, lufs.Float64/10)
		durationSum += weight
		if !hasPeak || peak.Float64 > peakMax {
			peakMax = peak.Float64
			hasPeak = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if pending || durationSum == 0 || !hasPeak {
		return nil, nil
	}
	integrated := 10 * math.Log10(energy/durationSum)
	gain := math.Min(-14-integrated, -0.5-peakMax)
	return &AlbumAnalysis{ReleaseID: releaseID, GainDB: math.Round(gain*10) / 10, PeakDBTP: math.Round(peakMax*10) / 10}, nil
}
