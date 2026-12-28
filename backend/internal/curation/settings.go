// Package curation 管理自动整理的开关、批次、写入与不再提出标记。
package curation

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type releaseProjectionQueue struct {
	sync.Mutex
	releases map[string]bool
}

func (w *Writer) commitProjectionChanges(tx *sql.Tx, ids []string) error {
	if err := tx.Commit(); err != nil {
		return err
	}
	w.QueueReleaseProjection(ids)
	return nil
}

// QueueReleaseProjection 记录已提交的修正或本地归组，投影失败时也可放回本批编号。
func (w *Writer) QueueReleaseProjection(ids []string) {
	if len(ids) == 0 {
		return
	}
	q := w.releaseProjection
	q.Lock()
	defer q.Unlock()
	for _, id := range ids {
		q.releases[id] = true
	}
}

// runBatchOperation 执行一次整理写入。模型批次的写入不触发全库重算，提交后在这里登记受影响的发行，
// 由下一轮投影更新。artists 是写入改了资料、但没有记作操作目标的艺人。
func (w *Writer) runBatchOperation(ctx context.Context, spec operations.Spec, execute operations.Executor, artists ...string) (operations.Result, error) {
	if _, model := ModelRunFrom(ctx); !model || spec.BatchID == "" {
		return operations.Run(ctx, w.db, spec, execute)
	}
	var affected []string
	result, err := operations.Run(ctx, w.db, spec, func(ctx context.Context, tx *sql.Tx, id string) (operations.Outcome, error) {
		out, err := execute(ctx, tx, id)
		if err != nil {
			return out, err
		}
		affected, err = affectedReleases(ctx, tx, out, artists)
		return out, err
	})
	if err == nil {
		w.QueueReleaseProjection(affected)
	}
	return result, err
}

// affectedReleases 列出操作目标里的发行，以及目标艺人署名涉及的全部发行。
func affectedReleases(ctx context.Context, tx *sql.Tx, out operations.Outcome, artists []string) ([]string, error) {
	var releases []string
	for _, target := range append([]operations.Target{{Type: out.TargetType, ID: out.TargetID}}, out.Targets...) {
		switch target.Type {
		case operations.TargetRelease:
			releases = append(releases, target.ID)
		case operations.TargetArtist:
			artists = append(artists, target.ID)
		}
	}
	if len(artists) == 0 {
		return releases, nil
	}
	credited, err := modelStrings(tx.QueryContext(ctx, ArtistReleaseCreditsForIDsSQL+`SELECT DISTINCT release_id::text FROM credits`, artists))
	return append(releases, credited...), err
}

func (w *Writer) TakeReleaseProjection() []string {
	q := w.releaseProjection
	q.Lock()
	defer q.Unlock()
	result := slices.Sorted(maps.Keys(q.releases))
	clear(q.releases)
	return result
}

type Writer struct {
	fieldBatch        *matchFieldBatch
	releaseProjection *releaseProjectionQueue
	reverter          *Reverter
	artistReleaseTx   *sql.Tx
	artistReleaseID   string
	releaseArtworks   releaseArtworkReader
	matchTransaction  *stewardMatchTransaction
	confirmGrouping   func(context.Context) error
	artists           *governance.ArtistGovernance
	db                *sql.DB
	artworks          *artwork.Store
	logger            *slog.Logger
}

func NewWriter(db *sql.DB, dataDirectory string, logger *slog.Logger) *Writer {
	return NewWriterWithReleaseArtworks(db, dataDirectory, logger, catalog.NewStore(db))
}

func NewWriterWithReleaseArtworks(db *sql.DB, dataDirectory string, logger *slog.Logger, reader releaseArtworkReader) *Writer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Writer{releaseProjection: &releaseProjectionQueue{releases: make(map[string]bool)}, db: db, releaseArtworks: reader, artworks: artwork.NewStore(dataDirectory), logger: logger}
}

// ArtworkExists 检查自动封面写入使用的同一个受管存储。
func (w *Writer) ArtworkExists(key string) bool { return w.artworks.Exists(key) }

type Enabler struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}
type Settings struct {
	ModelUpdatedAt     time.Time  `json:"-"`
	CorrectionEnabled  bool       `json:"correction_enabled"`
	CorrectionPaused   bool       `json:"correction_paused"`
	JudgementEnabled   bool       `json:"judgement_enabled"`
	JudgementPaused    bool       `json:"judgement_paused"`
	DescriptionEnabled bool       `json:"description_enabled"`
	DescriptionPaused  bool       `json:"description_paused"`
	ModelConcurrency   int        `json:"model_concurrency"`
	Model              string     `json:"model"`
	DailyTokenLimit    *int64     `json:"daily_token_limit"`
	MaxRequestTokens   int64      `json:"max_request_tokens"`
	MaxOutputTokens    *int64     `json:"max_output_tokens"`
	Paused             bool       `json:"paused"`
	Enabled            bool       `json:"enabled"`
	EnabledBy          *Enabler   `json:"enabled_by"`
	EnabledAt          *time.Time `json:"enabled_at"`
	Active             bool       `json:"active"`
	InactiveReason     *string    `json:"inactive_reason"`
}

// ModelLayer 供调度和后台队列读取同一组开关。只有独立设置的层受分层开关控制。
func (s Settings) ModelLayer(id string) (enabled, paused bool) {
	switch id {
	case "correction":
		return s.CorrectionEnabled, s.CorrectionPaused
	case "judgement":
		return s.JudgementEnabled, s.JudgementPaused
	case "description_model":
		return s.DescriptionEnabled, s.DescriptionPaused
	default:
		return true, false
	}
}

// RequestOutputLimit 返回运行时的单次回复上限，零表示不限。
func (s Settings) RequestOutputLimit() int64 {
	if s.MaxOutputTokens == nil {
		return 0
	}
	return *s.MaxOutputTokens
}

func EffectiveRequestBudget(setting, window, replyLimit int64) (budget int64, capped bool) {
	if window == 0 {
		return setting, false
	}
	if replyLimit == 0 {
		replyLimit = min(int64(8192), max(int64(1), window/8))
	}
	budget = min(setting, max(int64(0), window-replyLimit))
	return budget, budget < setting
}

// 设置行与有效开启者的共享锁保持到自动写入或开批次的事务结束。
// 等待设置行锁后，外连接可能仍保留旧的空用户名，因此加锁读设置后再按开启者 ID 查询用户名。
func loadSettings(ctx context.Context, tx *sql.Tx) (Settings, error) {
	var s Settings
	var id *string
	err := tx.QueryRowContext(ctx, `SELECT paused,enabled,enabled_by::text,enabled_at,model,model_daily_token_limit,max_request_tokens,max_output_tokens,model_concurrency,
 correction_enabled,correction_paused,judgement_enabled,judgement_paused,description_enabled,description_paused,COALESCE(model_updated_at,updated_at) FROM curation_settings WHERE id=1 FOR SHARE`).
		Scan(&s.Paused, &s.Enabled, &id, &s.EnabledAt, &s.Model, &s.DailyTokenLimit, &s.MaxRequestTokens, &s.MaxOutputTokens, &s.ModelConcurrency,
			&s.CorrectionEnabled, &s.CorrectionPaused, &s.JudgementEnabled, &s.JudgementPaused, &s.DescriptionEnabled, &s.DescriptionPaused, &s.ModelUpdatedAt)
	if err != nil {
		return Settings{}, err
	}
	if id != nil {
		var username string
		if err := tx.QueryRowContext(ctx, `SELECT username FROM users WHERE id=$1::uuid`, *id).Scan(&username); err != nil {
			return Settings{}, err
		}
		s.EnabledBy = &Enabler{ID: *id, Username: username}
	}
	switch {
	case !s.Enabled:
		reason := "disabled"
		s.InactiveReason = &reason
	default:
		if id != nil {
			s.Active, err = identity.IsEnabledAdmin(ctx, tx, *id)
			if err != nil {
				return Settings{}, err
			}
		}
		if !s.Active {
			reason := "enabler_unavailable"
			s.InactiveReason = &reason
		}
	}
	return s, nil
}

func activeEnabler(ctx context.Context, tx *sql.Tx) (string, error) {
	if actor := ArtistWebActor(ctx); actor != "" {
		return actor, checkArtistWebActor(ctx, tx, actor)
	}
	s, err := loadSettings(ctx, tx)
	if err != nil {
		return "", err
	}
	if !s.Enabled {
		return "", operations.Conflict("curation_disabled", i18n.T("自动整理已停用。请先启用自动整理。", "Automatic curation is disabled. Enable it first."))
	}
	if !s.Active {
		return "", operations.Conflict("curation_disabled", i18n.T("启用自动整理的账号已停用或已失去管理员权限。", "The account that enabled automatic curation has been disabled or has lost administrator permissions."))
	}
	return s.EnabledBy.ID, nil
}

func (w *Writer) Settings(ctx context.Context) (Settings, error) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return Settings{}, err
	}
	defer tx.Rollback()
	s, err := loadSettings(ctx, tx)
	if err != nil {
		return Settings{}, err
	}
	return s, tx.Commit()
}

func (w *Writer) SetSettings(ctx context.Context, actorID string, enabled bool) (Settings, error) {
	return w.UpdateSettings(ctx, actorID, &enabled, nil)
}

func (w *Writer) SetPaused(ctx context.Context, actorID string, paused bool) (Settings, error) {
	return w.UpdateSettings(ctx, actorID, nil, &paused)
}

func (w *Writer) UpdateSettings(ctx context.Context, actorID string, enabled, paused *bool) (Settings, error) {
	return w.UpdateModelSettings(ctx, actorID, enabled, paused, ModelSettingsPatch{})
}

type ModelSettingsPatch struct {
	CorrectionEnabled  *bool
	CorrectionPaused   *bool
	JudgementEnabled   *bool
	JudgementPaused    *bool
	DescriptionEnabled *bool
	DescriptionPaused  *bool
	ModelConcurrency   *int
	MaxRequestTokens   *int64
	SetMaxOutputTokens bool
	MaxOutputTokens    *int64
	Model              *string
	SetDailyTokenLimit bool
	DailyTokenLimit    *int64
}

func invalidTokenLimit(limit *int64) bool {
	return limit != nil && (*limit < 1 || *limit > 1_000_000_000_000)
}

// 总开关和各模型层从关闭改为开启时都清除暂停。列前缀和参数编号由下方更新语句指定。
func switchSettingsSQL(prefix, enabled, paused string) string {
	on, pause := prefix+"enabled", prefix+"paused"
	return fmt.Sprintf(`%s=COALESCE(%s::boolean,%s),
 %s=CASE WHEN NOT %s AND %s THEN false ELSE COALESCE(%s::boolean,%s) END`,
		on, enabled, on, pause, on, enabled, paused, pause)
}

func (w *Writer) UpdateModelSettings(ctx context.Context, actorID string, enabled, paused *bool, patch ModelSettingsPatch) (Settings, error) {
	if invalidTokenLimit(patch.MaxOutputTokens) {
		return Settings{}, operations.Invalid("invalid_input", i18n.T("单次最多回复须为 1 到 1,000,000,000,000 的整数。", "The max reply per request must be a whole number from 1 to 1,000,000,000,000."))
	}
	if patch.Model != nil && len(*patch.Model) > 200 || invalidTokenLimit(patch.DailyTokenLimit) || invalidTokenLimit(patch.MaxRequestTokens) {
		return Settings{}, operations.Invalid("invalid_input", i18n.T("模型名称或每日用量上限无效。", "The model name or daily usage limit is invalid."))
	}
	if patch.ModelConcurrency != nil && (*patch.ModelConcurrency < 1 || *patch.ModelConcurrency > 16) {
		return Settings{}, operations.Invalid("invalid_input", i18n.T("模型并发数必须是 1 到 16 的整数。", "The number of concurrent model requests must be an integer from 1 to 16."))
	}
	modelChanged := patch != (ModelSettingsPatch{})
	if enabled == nil && paused == nil && !modelChanged {
		return Settings{}, operations.Invalid("invalid_input", i18n.T("请指定是否启用或暂停自动整理。", "Specify whether to enable or pause automatic curation."))
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return Settings{}, err
	}
	defer tx.Rollback()
	if patch.MaxRequestTokens != nil || patch.SetMaxOutputTokens || patch.SetDailyTokenLimit {
		var oldRequest int64
		var oldOutput, oldDaily *int64
		if err := tx.QueryRowContext(ctx, `SELECT max_request_tokens,max_output_tokens,model_daily_token_limit FROM curation_settings WHERE id=1 FOR UPDATE`).Scan(&oldRequest, &oldOutput, &oldDaily); err != nil {
			return Settings{}, err
		}
		if patch.SetDailyTokenLimit && oldDaily != nil && (patch.DailyTokenLimit == nil || *patch.DailyTokenLimit > *oldDaily) {
			// 额度不足的项都延到下一个额度日的零点；调高或取消日上限后立即可以再领取。
			next := NextBudgetDay(time.Now())
			if _, err := tx.ExecContext(ctx, `UPDATE curation_pending_items SET next_attempt_at=NULL,updated_at=now() WHERE status IN ('waiting_model','waiting_route') AND next_attempt_at=$1`, next); err != nil {
				return Settings{}, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET next_attempt_at=NULL WHERE run_id IS NULL AND next_attempt_at=$1`, next); err != nil {
				return Settings{}, err
			}
		}
		raiseRequest := patch.MaxRequestTokens != nil && *patch.MaxRequestTokens > oldRequest
		raiseOutput := patch.SetMaxOutputTokens && oldOutput != nil && (patch.MaxOutputTokens == nil || *patch.MaxOutputTokens > *oldOutput)
		if raiseRequest {
			if _, err := tx.ExecContext(ctx, `UPDATE curation_pending_items SET status='waiting_model',model_stop_code=NULL,shelved_reason=NULL,shelved_reason_en=NULL,updated_at=now() WHERE status='shelved' AND model_stop_code='content_too_long'`); err != nil {
				return Settings{}, err
			}
		}
		if raiseRequest || raiseOutput {
			// 重做因回复截断放弃的已完成范围重新打上重做标记，旧值继续生效。
			if _, err := tx.ExecContext(ctx, `UPDATE curation_correction_scopes SET status=CASE WHEN status='shelved' THEN 'waiting' ELSE status END,
 redo_requested_at=CASE WHEN status='done' THEN now() ELSE redo_requested_at END,attempts=0,last_error=NULL,next_attempt_at=NULL
 WHERE run_id IS NULL AND ((status='shelved' AND (($1 AND last_error='request_budget') OR ($2 AND last_error='output_limit')))
 OR (status='done' AND $2 AND last_error='output_limit'))`, raiseRequest, raiseOutput); err != nil {
				return Settings{}, err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_settings SET
 `+switchSettingsSQL("", "$1", "$3")+`,
 enabled_at=CASE WHEN $1 AND (NOT enabled OR enabled_by IS DISTINCT FROM $2::uuid) THEN now() ELSE enabled_at END,
 enabled_by=CASE WHEN $1 THEN $2::uuid ELSE enabled_by END,
 updated_at=CASE WHEN $1::boolean IS NOT NULL OR $3::boolean IS NOT NULL THEN now() ELSE updated_at END,
 model=COALESCE($4,model),model_daily_token_limit=CASE WHEN $5 THEN $6 ELSE model_daily_token_limit END,
 max_request_tokens=COALESCE($7::bigint,max_request_tokens),
 max_output_tokens=CASE WHEN $13 THEN $14::bigint ELSE max_output_tokens END,
 model_concurrency=COALESCE($8,model_concurrency),
 `+switchSettingsSQL("correction_", "$9", "$10")+`,
 `+switchSettingsSQL("judgement_", "$11", "$12")+`,
 `+switchSettingsSQL("description_", "$15", "$16")+`,
 model_updated_at=CASE WHEN $17 THEN now() ELSE model_updated_at END
 WHERE id=1`, enabled, actorID, paused, patch.Model, patch.SetDailyTokenLimit, patch.DailyTokenLimit, patch.MaxRequestTokens, patch.ModelConcurrency,
		patch.CorrectionEnabled, patch.CorrectionPaused, patch.JudgementEnabled, patch.JudgementPaused, patch.SetMaxOutputTokens, patch.MaxOutputTokens,
		patch.DescriptionEnabled, patch.DescriptionPaused, modelChanged)
	if err != nil {
		return Settings{}, err
	}
	s, err := loadSettings(ctx, tx)
	if err != nil {
		return Settings{}, err
	}
	return s, tx.Commit()
}

// InsightSettings 只读实例开关与模型是否已指定，不取出模型名称。
func (w *Writer) InsightSettings(ctx context.Context) (enabled, modelConfigured bool, err error) {
	err = w.db.QueryRowContext(ctx, `SELECT enabled, model <> '' FROM curation_settings WHERE id=1`).Scan(&enabled, &modelConfigured)
	return
}
