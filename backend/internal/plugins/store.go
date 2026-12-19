// Package plugins 管理经管理员确认的数据源插件。
package plugins

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/plugins/runtime"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type Metadata struct {
	Manifest     Manifest             `json:"manifest"`
	Capabilities []sources.Capability `json:"capabilities"`
	SHA256       string               `json:"sha256"`
}

type Preview struct {
	Metadata
	Token string `json:"preview_token"`
}

type Item struct {
	Metadata
	Enabled        bool          `json:"enabled"`
	DisabledReason string        `json:"disabled_reason,omitempty"`
	InstalledAt    time.Time     `json:"installed_at"`
	DroppedItems   *DroppedItems `json:"dropped_items,omitempty"`
}

type DroppedItems struct {
	Count       int    `json:"count"`
	FirstReason string `json:"first_reason"`
}

type pending struct {
	Preview
	expires time.Time
}

var ErrInvalid = i18n.NewError(i18n.T("插件包或预检信息无效", "The plugin package or preview information is invalid"))
var ErrNotFound = errors.New("插件不存在")

func invalidPluginError(detail i18n.Text) error {
	return i18n.WrapError(i18n.T(ErrInvalid.Zh+"："+detail.Zh, ErrInvalid.En+". "+detail.En), ErrInvalid)
}

func joinInvalidPlugin(err error) error {
	joined := errors.Join(ErrInvalid, err)
	var localized *i18n.Error
	if errors.As(err, &localized) {
		return i18n.WrapError(i18n.T(joined.Error(), ErrInvalid.En+". "+localized.En), joined)
	}
	return i18n.WrapError(i18n.T(joined.Error(), ErrInvalid.En+". Couldn't read the ZIP archive."), joined)
}

const (
	hashChanged     = "hash_changed"
	invalidManifest = "invalid_manifest"
)

type Store struct {
	db        *sql.DB
	dir, mock string
	logger    *slog.Logger
	engine    *runtime.Engine
	keys      func(context.Context, string) (map[string]string, error)
	// 安装和删除在调用结束后替换目录；注册通知只发布快照。
	mu             sync.RWMutex
	installed      []*Source
	previews       map[string]pending
	changed        func([]*Source)
	fileIDsChanged func()
}

type Source struct {
	Metadata
	store                  *Store
	wasmHash, manifestHash string
	installedAt            time.Time
	disabledReason         atomic.Pointer[string]
	droppedItems           atomic.Pointer[DroppedItems]
	upstreams              map[string]*endpoint
}

var supportedCapabilities = []sources.Capability{sources.CoverArt, sources.LyricsLookup, sources.ArtistImageLookup, sources.ArtistBioLookup, sources.ReleaseDescriptionLookup, sources.TrackSearch, sources.AlbumSearch, sources.AlbumTracks, sources.FileIDLookup}

func hasFileIDCapabilities(m Manifest, caps []sources.Capability) bool {
	return len(m.FileIDs) == 0 || slices.Contains(caps, sources.FileIDLookup) && slices.Contains(caps, sources.AlbumTracks)
}

func openEngine(cacheDir string, logger *slog.Logger) (*runtime.Engine, error) {
	names := make([]string, len(supportedCapabilities))
	for i, capability := range supportedCapabilities {
		names[i] = string(capability)
	}
	return runtime.New(cacheDir, logger, names...)
}

func Open(ctx context.Context, db *sql.DB, data, mock string, logger *slog.Logger, keys func(context.Context, string) (map[string]string, error), changed func([]*Source)) (*Store, error) {
	s := &Store{db: db, dir: filepath.Join(data, "plugins"), mock: mock, logger: logger, keys: keys, previews: map[string]pending{}, changed: changed}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return nil, err
	}
	// 预检令牌只在当前进程有效。
	if err := os.RemoveAll(filepath.Join(s.dir, ".preview")); err != nil {
		return nil, err
	}
	if err := os.Mkdir(filepath.Join(s.dir, ".preview"), 0700); err != nil {
		return nil, err
	}
	engine, err := openEngine(filepath.Join(s.dir, ".cache"), logger)
	if err != nil {
		return nil, err
	}
	s.engine = engine
	if err := s.loadInstalled(ctx); err != nil {
		s.Close()
		return nil, err
	}
	changed(slices.Clone(s.installed))
	return s, nil
}

func (s *Store) loadInstalled(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id,manifest,capabilities,sha256,wasm_hash,manifest_hash,installed_at,disabled_reason FROM source_plugins ORDER BY installed_at,id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var invalid []*Source
	for rows.Next() {
		p := &Source{store: s}
		var raw, caps []byte
		var id, reason string
		if err := rows.Scan(&id, &raw, &caps, &p.SHA256, &p.wasmHash, &p.manifestHash, &p.installedAt, &reason); err != nil {
			return err
		}
		manifest, manifestErr := parseManifest(raw)
		validManifest := manifestErr == nil && manifest.ID == id
		if !validManifest {
			// 损坏记录仍可按安装标识显示、删除和重新安装。
			manifest = Manifest{ID: id, Name: id, Author: "未知", Version: "未知", ABI: ABIVersion, Upstreams: []Upstream{}, Keys: []Key{}}
		}
		p.Manifest = manifest
		var capsValid bool
		p.Capabilities, capsValid = storedCapabilities(caps)
		if (!validManifest || !capsValid || !hasFileIDCapabilities(manifest, p.Capabilities)) && reason != invalidManifest {
			invalid = append(invalid, p)
			reason = invalidManifest
		}
		if reason == "" {
			p.initEndpoints()
		} else {
			p.disabledReason.Store(&reason)
		}
		s.installed = append(s.installed, p)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, p := range invalid {
		if err := p.disable(ctx, invalidManifest); err != nil {
			return err
		}
		s.logger.WarnContext(ctx, "已停用清单无效的插件", "plugin", p.Manifest.ID)
	}
	for _, p := range s.installed {
		if p.Reason() == "" {
			if _, err := p.verified(ctx); err != nil && !errors.Is(err, ErrInvalid) {
				return err
			}
		}
	}
	return nil
}

func storedCapabilities(raw []byte) ([]sources.Capability, bool) {
	var caps []sources.Capability
	if err := json.Unmarshal(raw, &caps); err != nil || caps == nil {
		return []sources.Capability{}, false
	}
	for i, c := range caps {
		if !slices.Contains(supportedCapabilities, c) || slices.Contains(caps[:i], c) {
			return []sources.Capability{}, false
		}
	}
	return caps, true
}

func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.engine.Close(context.Background())
}
func (p *Source) Reason() string {
	if reason := p.disabledReason.Load(); reason != nil {
		return *reason
	}
	return ""
}

func (p *Source) verified(ctx context.Context) ([]byte, error) {
	dir := filepath.Join(p.store.dir, p.Manifest.ID)
	raw, e := readFile(filepath.Join(dir, "manifest.json"), 64<<10)
	wasm, e2 := readFile(filepath.Join(dir, "plugin.wasm"), MaxPackage)
	if e == nil && e2 == nil && checksum(raw) == p.manifestHash && checksum(wasm) == p.wasmHash {
		return wasm, nil
	}
	if err := p.disable(ctx, hashChanged); err != nil {
		return nil, err
	}
	return nil, ErrInvalid
}

func (p *Source) disable(ctx context.Context, reason string) error {
	p.store.engine.DiscardCompiled(p.Manifest.ID)
	_, err := p.store.db.ExecContext(ctx, `WITH stopped AS (UPDATE source_plugins SET disabled_reason=$2 WHERE id=$1 RETURNING id)
 UPDATE curation_source_settings SET enabled=false,updated_at=now() WHERE source IN (SELECT 'plugin:'||id FROM stopped)`, p.Manifest.ID, reason)
	if err != nil {
		return err
	}
	p.disabledReason.Store(&reason)
	return nil
}

func (s *Store) Preview(ctx context.Context, data []byte) (Preview, error) {
	b, err := unpack(data)
	if errors.Is(err, ErrInvalidManifest) {
		return Preview{}, err
	}
	if err != nil {
		return Preview{}, joinInvalidPlugin(err)
	}
	s.mu.RLock()
	res, err := s.engine.Call(ctx, b.manifest.ID, func(context.Context) ([]byte, error) { return b.wasm, nil }, "describe", []byte("{}"), nil)
	s.mu.RUnlock()
	var desc struct {
		Capabilities []sources.Capability `json:"capabilities"`
	}
	if errors.Is(err, runtime.ErrExport) {
		return Preview{}, joinInvalidPlugin(err)
	}
	if err != nil || res.Code != 0 || !strict(res.Output, &desc) {
		return Preview{}, joinInvalidPlugin(i18n.NewError(i18n.T("无法读取插件的功能声明。", "Couldn't read the plugin's capability declaration.")))
	}
	declared := make(map[sources.Capability]bool, len(desc.Capabilities))
	if len(b.manifest.FileIDs) > 0 && (!hasFileIDCapabilities(b.manifest, desc.Capabilities) || !res.Exports[string(sources.FileIDLookup)] || !res.Exports[string(sources.AlbumTracks)]) {
		return Preview{}, invalidManifestError(i18n.T("已声明文件编号，但缺少按编号查找专辑或获取专辑曲目列表的功能。", "The plugin declares file identifiers. It must support looking up albums by file identifier and listing album tracks."))
	}
	for _, c := range desc.Capabilities {
		if !slices.Contains(supportedCapabilities, c) {
			return Preview{}, invalidPluginError(i18n.Tf("声明的功能 %q 不受支持。", "The declared capability %q is not supported.", c))
		}
		if declared[c] {
			return Preview{}, invalidPluginError(i18n.Tf("重复声明功能 %q。", "The capability %q is declared more than once.", c))
		}
		if !res.Exports[string(c)] {
			return Preview{}, invalidPluginError(i18n.Tf("插件声明了功能 %q，但未提供相应实现。", "The plugin must implement its declared capability %q.", c))
		}
		declared[c] = true
	}
	var exports []sources.Capability
	for _, c := range supportedCapabilities {
		if res.Exports[string(c)] {
			if !declared[c] {
				return Preview{}, invalidPluginError(i18n.Tf("插件提供的功能 %q 未在功能列表中声明。", "Add the capability %q to the plugin's list of declared capabilities.", c))
			}
			exports = append(exports, c)
		}
	}
	if len(exports) == 0 {
		return Preview{}, invalidPluginError(i18n.T("插件须至少提供 1 项功能。", "The plugin must provide at least 1 capability."))
	}
	prev := Preview{Metadata: Metadata{b.manifest, exports, b.hash}, Token: rand.Text()}
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, v := range s.previews {
		if !time.Now().Before(v.expires) {
			s.dropPreview(token)
		}
	}
	if err = os.WriteFile(s.previewPath(prev.Token), data, 0600); err != nil {
		return Preview{}, err
	}
	s.previews[prev.Token] = pending{prev, time.Now().Add(15 * time.Minute)}
	return prev, nil
}

func (s *Store) previewPath(token string) string { return filepath.Join(s.dir, ".preview", token) }
func (s *Store) dropPreview(token string) {
	delete(s.previews, token)
	_ = os.Remove(s.previewPath(token))
}

func (s *Store) index(id string) int {
	return slices.IndexFunc(s.installed, func(p *Source) bool { return p.Manifest.ID == id })
}

func (s *Store) Install(ctx context.Context, token string) (Item, error) {
	var notify func()
	s.mu.Lock()
	defer s.unlockAndNotify(&notify)
	v, ok := s.previews[token]
	if !ok || !time.Now().Before(v.expires) {
		return Item{}, ErrInvalid
	}
	raw, err := readFile(s.previewPath(token), MaxPackage)
	if err != nil {
		return Item{}, err
	}
	if checksum(raw) != v.SHA256 {
		return Item{}, ErrInvalid
	}
	b, err := unpack(raw)
	if err != nil {
		return Item{}, ErrInvalid
	}
	id := b.manifest.ID
	p := &Source{Metadata: v.Metadata, wasmHash: checksum(b.wasm), manifestHash: checksum(b.raw), store: s}
	p.initEndpoints()
	stage, err := os.MkdirTemp(s.dir, ".stage-")
	if err != nil {
		return Item{}, err
	}
	defer os.RemoveAll(stage)
	for name, data := range map[string][]byte{"manifest.json": b.raw, "plugin.wasm": b.wasm} {
		if err = os.WriteFile(filepath.Join(stage, name), data, 0600); err != nil {
			return Item{}, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, err
	}
	defer tx.Rollback()
	caps, _ := json.Marshal(p.Capabilities)
	err = tx.QueryRowContext(ctx, `INSERT INTO source_plugins(id,manifest,capabilities,sha256,wasm_hash,manifest_hash) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET manifest=excluded.manifest,capabilities=excluded.capabilities,sha256=excluded.sha256,wasm_hash=excluded.wasm_hash,manifest_hash=excluded.manifest_hash,disabled_reason=''
 RETURNING installed_at`, id, b.raw, caps, p.SHA256, p.wasmHash, p.manifestHash).Scan(&p.installedAt)
	if err != nil {
		return Item{}, err
	}
	if err = resetSource(ctx, tx, id); err != nil {
		return Item{}, err
	}
	dir := filepath.Join(s.dir, id)
	backup := stage + ".old"
	moved := false
	if err = os.Rename(dir, backup); err == nil {
		moved = true
	} else if !os.IsNotExist(err) {
		return Item{}, err
	}
	if err = os.Rename(stage, dir); err == nil {
		err = tx.Commit()
		if err != nil {
			os.RemoveAll(dir)
		}
	}
	if err != nil {
		if moved {
			if restore := os.Rename(backup, dir); restore != nil {
				return Item{}, errors.Join(err, restore)
			}
		}
		return Item{}, err
	}
	if moved {
		os.RemoveAll(backup)
	}
	before := fileIDKeys(s.installed)
	if i := s.index(id); i >= 0 {
		s.engine.DiscardCompiled(id)
		s.installed[i] = p
	} else {
		s.installed = append(s.installed, p)
	}
	notify = s.publishInstalled(before)
	s.dropPreview(token)
	return Item{Metadata: p.Metadata, InstalledAt: p.installedAt}, nil
}

func resetSource(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `WITH cleared AS (DELETE FROM curation_source_keys WHERE source=$1) DELETE FROM curation_source_settings WHERE source=$1`, "plugin:"+id)
	return err
}

func (s *Store) List(ctx context.Context) ([]Item, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows, err := s.db.QueryContext(ctx, `SELECT p.id,COALESCE(c.enabled,false),p.disabled_reason FROM source_plugins p LEFT JOIN curation_source_settings c ON c.source='plugin:'||p.id ORDER BY installed_at,p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Item, 0, len(s.installed))
	for rows.Next() {
		var item Item
		var id string
		if err = rows.Scan(&id, &item.Enabled, &item.DisabledReason); err != nil {
			return nil, err
		}
		if i := s.index(id); i >= 0 {
			p := s.installed[i]
			item.Metadata = p.Metadata
			item.InstalledAt = p.installedAt
			item.DroppedItems = p.droppedItems.Load()
			out = append(out, item)
		}
	}
	return out, rows.Err()
}

func (s *Store) Delete(ctx context.Context, id string) error {
	var notify func()
	s.mu.Lock()
	defer s.unlockAndNotify(&notify)
	i := s.index(id)
	if i < 0 {
		return ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM source_plugins WHERE id=$1", id); err != nil {
		return err
	}
	if err = resetSource(ctx, tx, id); err != nil {
		return err
	}
	dir := filepath.Join(s.dir, id)
	backup := filepath.Join(s.dir, ".remove-"+rand.Text())
	err = os.Rename(dir, backup)
	moved := err == nil
	if !moved && !os.IsNotExist(err) {
		return err
	}
	if err = tx.Commit(); err != nil {
		if moved {
			err = errors.Join(err, os.Rename(backup, dir))
		}
		return err
	}
	before := fileIDKeys(s.installed)
	s.installed = slices.Delete(s.installed, i, i+1)
	s.engine.DiscardCompiled(id)
	notify = s.publishInstalled(before)
	return os.RemoveAll(backup)
}
