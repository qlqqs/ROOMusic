package curation

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type SourceRegistration struct {
	FileIDKeys          []string
	FileIDs             sources.FileIDFinder
	DownloadImage       func(context.Context, string) ([]byte, error)
	PluginHash          string
	Declaration         sources.Declaration
	Tracks              sources.TrackFinder
	Albums              sources.AlbumFinder
	Releases            sources.ReleaseFinder
	Recordings          sources.RecordingFinder
	Artists             sources.ArtistFinder
	WikidataArtists     sources.WikidataArtistFinder
	ArtistLinks         sources.ArtistLinkFinder
	ReleaseLinks        sources.ReleaseLinkFinder
	ReleaseDescriptions sources.ReleaseDescriptionFinder
	ArtistImages        sources.ArtistImageFinder
	ArtistBios          sources.ArtistBioFinder
	Covers              sources.CoverFinder
	Lyrics              sources.LyricsFinder
	Fingerprints        sources.FingerprintFinder
	Unavailable         func(context.Context, string) string
	Requirements        func(context.Context, *sql.Tx, string) ([]SourceRequirement, error)
}

type SourceRequirement struct {
	Kind  string `json:"kind"`
	Ready bool   `json:"ready"`
}

type SourceSettings struct {
	FileIDKeys     []string             `json:"-"`
	PluginHash     string               `json:"-"`
	Requirements   []SourceRequirement  `json:"requirements,omitempty"`
	Upstreams      []string             `json:"upstreams,omitempty"`
	ID             string               `json:"id"`
	Name           string               `json:"name"`
	Capabilities   []sources.Capability `json:"capabilities"`
	Enabled        bool                 `json:"enabled"`
	Active         bool                 `json:"active"`
	Keys           []SourceKeySettings  `json:"keys,omitempty"`
	InactiveReason *string              `json:"inactive_reason"`
}

type Sources struct {
	mu               sync.RWMutex
	plugins          []SourceRegistration
	rejectedDefaults sync.Map // 键为来源与被拒绝的内置密钥名。
	keys             KeyStore
	scanCheck        func(context.Context) (bool, error)
	db               *sql.DB
	registered       []SourceRegistration
}

func NewSources(db *sql.DB, registrations ...SourceRegistration) *Sources {
	return &Sources{db: db, registered: slices.Clone(registrations)}
}

func (s *Sources) WithScanCheck(check func(context.Context) (bool, error)) *Sources {
	s.scanCheck = check
	return s
}

func (s *Sources) ReplacePlugins(reg []SourceRegistration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.plugins = reg
}
func (s *Sources) registrations() []SourceRegistration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Concat(s.registered, s.plugins)
}
func (s *Sources) PluginIDs(caps ...sources.Capability) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var ids []string
	for _, r := range s.plugins {
		if slices.ContainsFunc(caps, func(cap sources.Capability) bool { return slices.Contains(r.Declaration.Capabilities, cap) }) {
			ids = append(ids, r.Declaration.ID)
		}
	}
	return ids
}

// 写入插件识别结论前锁定取证时启用的版本，与升级、删除和停用串行。
func (s *Sources) LockPluginVersion(ctx context.Context, tx *sql.Tx, source SourceSettings) (bool, error) {
	var hash string
	err := tx.QueryRowContext(ctx, `SELECT p.sha256 FROM source_plugins p JOIN curation_source_settings s ON s.source='plugin:'||p.id
 WHERE s.source=$1 AND s.enabled AND p.disabled_reason='' FOR SHARE OF p,s`, source.ID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return hash == source.PluginHash, err
}

func (s *Sources) lookup(id string) (SourceRegistration, bool) {
	for _, r := range s.registrations() {
		if r.Declaration.ID == id {
			return r, true
		}
	}
	return SourceRegistration{}, false
}

func unknownSource() error {
	return operations.NotFound("not_found", i18n.T("外部来源不存在。", "External source not found."))
}

type manualSourceActorKey struct{}

// WithManualSourceActor 允许管理员点名单项查询，来源自身的设置与扫描闸门仍由 Check 核对。
func WithManualSourceActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, manualSourceActorKey{}, actor)
}

func manualSourceActor(ctx context.Context) string {
	if actor, _ := ctx.Value(manualSourceActorKey{}).(string); actor != "" {
		return actor
	}
	return ArtistWebActor(ctx)
}

func (s *Sources) sourceState(ctx context.Context, tx *sql.Tx, r SourceRegistration, overall Settings) (SourceSettings, error) {
	d := r.Declaration
	item := SourceSettings{FileIDKeys: r.FileIDKeys, PluginHash: r.PluginHash, Upstreams: d.Upstreams, ID: d.ID, Name: d.Name, Capabilities: d.Capabilities, Enabled: d.DefaultEnabled}
	err := tx.QueryRowContext(ctx, `SELECT enabled FROM curation_source_settings WHERE source=$1`, d.ID).Scan(&item.Enabled)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return SourceSettings{}, err
	}
	item.Keys, err = loadKeySettings(ctx, tx, d)
	if err != nil {
		return SourceSettings{}, err
	}
	enabler := ""
	manualActor := manualSourceActor(ctx)
	if manualActor != "" {
		enabler = manualActor
	} else if overall.EnabledBy != nil {
		enabler = overall.EnabledBy.ID
	}
	if r.Requirements != nil {
		item.Requirements, err = r.Requirements(ctx, tx, enabler)
		if err != nil {
			return SourceSettings{}, err
		}
	}
	reason := ""
	switch {
	case manualActor == "" && !overall.Enabled:
		reason = "curation_disabled"
	case manualActor == "" && !overall.Active:
		reason = "enabler_unavailable"
	case !item.Enabled:
		reason = "source_disabled"
	case r.Unavailable != nil:
		reason = r.Unavailable(ctx, enabler)
	case slices.ContainsFunc(item.Requirements, func(r SourceRequirement) bool { return r.Kind == "search" && !r.Ready }):
		reason = "search_unconfigured"
	}
	if reason == "" {
		switch {
		case slices.ContainsFunc(item.Keys, func(k SourceKeySettings) bool { return !k.Optional && !k.Configured }):
			reason = "key_missing"
		case slices.ContainsFunc(item.Keys, func(k SourceKeySettings) bool { return k.Status == "invalid" }):
			reason = "key_invalid"
		case slices.ContainsFunc(item.Keys, func(k SourceKeySettings) bool {
			_, rejected := s.rejectedDefaults.Load(sourceKeyPurpose(d.ID, k.Name))
			return !k.Configured && k.Optional && rejected
		}):
			reason = "bundled_key_rejected"
		}
	}
	item.Active = reason == ""
	if !item.Active {
		item.InactiveReason = &reason
	}
	return item, nil
}

func (s *Sources) List(ctx context.Context) ([]SourceSettings, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	settings, err := loadSettings(ctx, tx)
	if err != nil {
		return nil, err
	}
	items := make([]SourceSettings, 0, len(s.registered))
	for _, r := range s.registrations() {
		item, err := s.sourceState(ctx, tx, r, settings)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, tx.Commit()
}

func (s *Sources) SetEnabled(ctx context.Context, id, actorID string, enabled bool) (SourceSettings, error) {
	r, ok := s.lookup(id)
	if !ok {
		return SourceSettings{}, unknownSource()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SourceSettings{}, err
	}
	defer tx.Rollback()
	if err := lockPluginSettings(ctx, tx, r, enabled); err != nil {
		return SourceSettings{}, err
	}
	previous, err := s.sourceBeforeChange(ctx, tx, r)
	if err != nil {
		return SourceSettings{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO curation_source_settings(source,enabled,updated_by) VALUES($1,$2,$3)
 ON CONFLICT(source) DO UPDATE SET enabled=excluded.enabled,updated_by=excluded.updated_by,updated_at=now()`, id, enabled, actorID)
	if err != nil {
		return SourceSettings{}, err
	}
	return s.committedSourceState(ctx, tx, r, previous)
}

// 管理员提交的开关和密钥只对当前确认的版本有效。行锁与升级、删除串行。
func lockPluginSettings(ctx context.Context, tx *sql.Tx, r SourceRegistration, enabling bool) error {
	id, ok := strings.CutPrefix(r.Declaration.ID, "plugin:")
	if !ok {
		return nil
	}
	var digest, reason string
	err := tx.QueryRowContext(ctx, "SELECT sha256,disabled_reason FROM source_plugins WHERE id=$1 FOR UPDATE", id).Scan(&digest, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return unknownSource()
	}
	if err != nil {
		return err
	}
	if digest != r.PluginHash {
		return operations.Conflict("plugin_changed", i18n.T("插件已更新。请刷新设置。", "The plugin has been updated. Refresh the settings."))
	}
	if enabling && reason != "" {
		return operations.Conflict(reason, i18n.T("插件文件已变化。请重新进行安装预检。", "The plugin file has changed. Run the installation check again."))
	}
	return nil
}

func (s *Sources) sourceBeforeChange(ctx context.Context, tx *sql.Tx, r SourceRegistration) (SourceSettings, error) {
	if _, err := tx.ExecContext(ctx, `SELECT id FROM curation_settings WHERE id=1 FOR UPDATE`); err != nil {
		return SourceSettings{}, err
	}
	settings, err := loadSettings(ctx, tx)
	if err != nil {
		return SourceSettings{}, err
	}
	return s.sourceState(ctx, tx, r, settings)
}

func (s *Sources) committedSourceState(ctx context.Context, tx *sql.Tx, r SourceRegistration, previous SourceSettings) (SourceSettings, error) {
	settings, err := loadSettings(ctx, tx)
	if err != nil {
		return SourceSettings{}, err
	}
	item, err := s.sourceState(ctx, tx, r, settings)
	if err != nil {
		return SourceSettings{}, err
	}
	if !previous.Active && item.Active {
		_, err = tx.ExecContext(ctx, `UPDATE curation_work_states SET needs_work=true,patrol_revision=patrol_revision+1,
 requery_match_version=CASE WHEN subject='release' THEN COALESCE(match_rule_version,rule_version) ELSE requery_match_version END,
 input_digest=CASE WHEN subject='release' THEN input_digest ELSE '' END,next_attempt_at=now(),updated_at=now(),
 result=result-'judge'
 WHERE subject IN ('release','artwork','lyrics') AND status<>'matched' AND ((result->'skipped_sources') ? $1 OR
 ($1='acoustid' AND result->>'fingerprint'='unavailable'))`, item.ID)
		if err != nil {
			return SourceSettings{}, err
		}
	}
	return item, tx.Commit()
}

// 把跳过的步骤写入该项结果。与配置写入共用设置行锁，来源在登记前已恢复时立即重新取项。
func (s *Sources) NoteSkippedStep(ctx context.Context, subject, target, source, step string) (bool, error) {
	r, ok := s.lookup(source)
	if !ok {
		return false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	settings, err := loadSettings(ctx, tx)
	if err != nil {
		return false, err
	}
	item, err := s.sourceState(ctx, tx, r, settings)
	if err != nil {
		return false, err
	}
	if item.Active {
		return true, tx.Commit()
	}
	_, err = tx.ExecContext(ctx, `UPDATE curation_work_states SET result=result ||
 jsonb_build_object('skipped_sources',COALESCE(result->'skipped_sources','{}'::jsonb) || jsonb_build_object($3::text,$4::text))
 WHERE subject=$1 AND target_id=$2 AND result->'skipped_sources'->>$3 IS DISTINCT FROM $4`, subject, target, source, step)
	if err != nil {
		return false, err
	}
	return false, tx.Commit()
}

func (s *Sources) Check(ctx context.Context, id string) error {
	r, ok := s.lookup(id)
	if !ok {
		return unknownSource()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	settings, err := loadSettings(ctx, tx)
	if err != nil {
		return err
	}
	if manualSourceActor(ctx) == "" && !settings.Enabled {
		return operations.Conflict("curation_disabled", i18n.T("自动整理已停用。请先启用自动整理。", "Automatic curation is disabled. Enable it first."))
	}
	if manualSourceActor(ctx) == "" && !settings.Active {
		return operations.Conflict("curation_disabled", i18n.T("启用自动整理的账号已停用或已失去管理员权限。", "The account that enabled automatic curation has been disabled or has lost administrator permissions."))
	}
	if manualSourceActor(ctx) == "" && settings.Paused {
		return operations.Conflict("curation_paused", i18n.T("自动整理已暂停。", "Automatic curation is paused."))
	}
	item, err := s.sourceState(ctx, tx, r, settings)
	if err != nil {
		return err
	}
	// 匹配用指纹闸门区分暂时中止与不可用；其余源沿用关闭后直接返回的顺序。
	if !item.Enabled && !slices.Contains(r.Declaration.Capabilities, sources.FingerprintLookup) {
		return disabledSource("source_disabled")
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if s.scanCheck != nil {
		running, err := s.scanCheck(ctx)
		if err != nil {
			return err
		}
		if running {
			return operations.Conflict("scan_running", i18n.T("曲库扫描进行中。", "A library scan is in progress."))
		}
	}
	if item.InactiveReason != nil {
		return disabledSource(*item.InactiveReason)
	}
	for _, r := range item.Requirements {
		if r.Kind == "model" && !r.Ready {
			return operations.Conflict("source_disabled", i18n.T("请先由启用自动整理的管理员设置可用的管家模型。", "Ask the administrator who enabled automatic curation to configure an available Steward model first."))
		}
	}
	return nil
}

func disabledSource(reason string) error {
	message := i18n.T("外部来源已停用。请先启用此外部来源。", "The external source is disabled. Enable it first.")
	switch reason {
	case "search_unconfigured":
		message = i18n.T("请先由启用自动整理的管理员设置可用的搜索来源。", "Ask the administrator who enabled automatic curation to configure an available search source first.")
	case "fingerprint_unavailable":
		message = i18n.T("声学指纹工具不可用。", "The audio fingerprinting tool is unavailable.")
	case "bundled_key_rejected":
		message = i18n.T("外部来源拒绝使用内置密钥。", "The external source rejected the built-in key.")
	case "key_missing":
		message = i18n.T("请先填写外部来源所需的密钥。", "Enter the key required by the external source first.")
	case "key_invalid":
		message = i18n.T("外部来源的密钥无效。请重新填写。", "The key for the external source is invalid. Enter a new key.")
	}
	return operations.Conflict("source_disabled", message)
}

func (s *Sources) EnabledPluginCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM curation_source_settings
        WHERE enabled AND source LIKE 'plugin:%'`).Scan(&n)
	return n, err
}

// MatchFallbackReadiness 与联网来源共用开启者的模型和搜索配置，不检查模型预算。
func (s *Sources) MatchFallbackReadiness(ctx context.Context) (model, web bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, false, err
	}
	defer tx.Rollback()
	settings, err := loadSettings(ctx, tx)
	if err != nil {
		return false, false, err
	}
	model = settings.Model != ""
	if r, ok := s.lookup("web_search"); ok {
		item, err := s.sourceState(ctx, tx, r, settings)
		if err != nil {
			return false, false, err
		}
		for _, req := range item.Requirements {
			if req.Kind == "model" {
				model = req.Ready
			}
		}
		web = item.Active && model
	}
	return model, web, tx.Commit()
}

// ScanRunning 让无需外部来源的模型核对共用扫描闸门。
func (s *Sources) ScanRunning(ctx context.Context) (bool, error) {
	if s.scanCheck == nil {
		return false, nil
	}
	return s.scanCheck(ctx)
}

// ArtistWebConfiguration 读取点击按钮的管理员在管家中的搜索和模型配置。
func (s *Sources) ArtistWebConfiguration(ctx context.Context, actor string) (bool, string, error) {
	reg, ok := s.lookup("web_search")
	if !ok {
		return false, "search_unconfigured", nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, "", err
	}
	defer tx.Rollback()
	item, err := s.sourceState(WithArtistWebActor(ctx, actor), tx, reg, Settings{})
	if err != nil {
		return false, "", err
	}
	for _, r := range item.Requirements {
		if r.Kind == "search" && !r.Ready {
			return false, "search_unconfigured", nil
		}
	}
	for _, r := range item.Requirements {
		if r.Kind == "model" && !r.Ready {
			return false, "model_not_configured", nil
		}
	}
	if !item.Enabled {
		return true, "source_disabled", nil
	}
	return true, "", tx.Commit()
}
