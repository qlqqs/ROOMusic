package program

import (
	"context"
	"database/sql"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

const PluginMatchRuleVersion = 4

type pluginSources struct {
	plugins  []curation.SourceSettings
	versions string
}

// 启用的识别插件按来源先后表排列；调整它们的相对顺序会改变版本摘要，触发重新投影。
func (w *Worker) identificationSources(ctx context.Context) (pluginSources, error) {
	if snapshot, ok := ctx.Value(projectionRoundKey{}).(pluginSources); ok {
		return snapshot, nil
	}

	var p pluginSources
	ids, err := w.sources.Order(ctx, sources.Identification)
	if err != nil {
		return p, err
	}
	list, err := w.sources.List(ctx)
	if err != nil {
		return p, err
	}
	active := map[string]curation.SourceSettings{}
	for _, s := range list {
		if s.ID == "musicbrainz" {
			continue
		}
		if s.Active && (slices.Contains(s.Capabilities, sources.AlbumSearch) || slices.Contains(s.Capabilities, sources.TrackSearch) || len(s.FileIDKeys) > 0) {
			active[s.ID] = s
		}
	}
	var versions [][2]string
	for _, id := range ids {
		if s, ok := active[id]; ok {
			p.plugins = append(p.plugins, s)
			versions = append(versions, [2]string{id, s.PluginHash})
		}
	}
	p.versions = digest(versions)
	return p, nil
}

func pluginInput(e catalog.CurationEvidence, p pluginSources) string {
	// 保留旧摘要里名字路线的位置，升级时只重排此前跳过名字查询的发行。
	return digest([]any{pluginLocalDigest(e), p.versions, PluginMatchRuleVersion, true})
}

func pluginAdmissions(ctx context.Context, q catalog.Queryer, ids []string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT r.target_id,
 NOT EXISTS(SELECT FROM curation_release_match_results m WHERE m.release_id=r.target_id AND m.source LIKE 'plugin:%' AND `+settledPluginMatchSQL+`)
 OR coalesce(p.redo_requested_at IS NOT NULL AND p.result ? 'requery_sources',false)
 FROM curation_work_states r LEFT JOIN curation_work_states p ON p.subject='plugin_release' AND p.target_id=r.target_id
 WHERE r.subject='release' AND r.target_id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]bool)
	for rows.Next() {
		var id string
		var eligible bool
		if err := rows.Scan(&id, &eligible); err != nil {
			return nil, err
		}
		result[id] = eligible
	}
	return result, rows.Err()
}

func (w *Worker) refreshPluginRelease(ctx context.Context, id string) error {
	p, err := w.identificationSources(ctx)
	if err != nil {
		return err
	}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	entries, err := catalog.LoadCurationEvidence(ctx, tx, []string{id}, w.writer.ArtworkExists)
	if err != nil {
		return err
	}
	// 新对应改变了媒体队列的输入，由发行投影一并重算。
	e := entries[id]
	if len(e.PluginAlbums) > 0 || slices.ContainsFunc(e.Tracks, func(t catalog.CurationTrack) bool { return len(t.PluginLyrics) > 0 }) {
		if err := tx.Rollback(); err != nil {
			return err
		}
		return w.refreshReleaseQueue(ctx, id)
	}
	if err := projectPluginReleases(ctx, tx, entries, p); err != nil {
		return err
	}
	return tx.Commit()
}

func projectPluginReleases(ctx context.Context, tx *sql.Tx, entries map[string]catalog.CurationEvidence, p pluginSources) error {
	var ids []string
	for id := range entries {
		ids = append(ids, id)
	}
	if len(p.plugins) == 0 {
		_, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET status='done',result='{}',needs_work=false,
 manual_requested_at=NULL,redo_requested_at=NULL,next_attempt_at=NULL,generation=generation+1,updated_at=now()
 WHERE subject='plugin_release' AND target_id=ANY($1::uuid[]) AND (status NOT IN ('done','matched') OR redo_requested_at IS NOT NULL)`, ids)
		return err
	}
	admissions, err := pluginAdmissions(ctx, tx, ids)
	if err != nil {
		return err
	}
	var inputs []string
	var eligible []bool
	for _, id := range ids {
		inputs = append(inputs, pluginInput(entries[id], p))
		eligible = append(eligible, admissions[id])
	}
	_, err = tx.ExecContext(ctx, `WITH scope AS (
 SELECT i.*,r.queue_added_at FROM unnest($1::uuid[],$2::text[],$3::bool[]) i(id,input,eligible)
 JOIN curation_work_states r ON r.subject='release' AND r.target_id=i.id)
 INSERT INTO curation_work_states AS s(subject,target_id,queue_release_id,queue_added_at,rule_version,input_digest,status,needs_work)
 SELECT 'plugin_release',id,id,queue_added_at,$4,input,CASE WHEN eligible THEN 'pending' ELSE 'done' END,eligible
 FROM scope WHERE eligible OR EXISTS (SELECT FROM curation_work_states x WHERE x.subject='plugin_release' AND x.target_id=scope.id)
 ON CONFLICT(subject,target_id) DO UPDATE SET input_digest=excluded.input_digest,rule_version=excluded.rule_version,
 status=CASE WHEN (s.status='matched' OR s.result ? 'full_requery') AND excluded.status='done' THEN 'matched' ELSE excluded.status END,
 needs_work=excluded.needs_work,result=CASE WHEN s.redo_requested_at IS NOT NULL AND excluded.needs_work
 THEN s.result-ARRAY['plugins','retry','current_plugin','requery_error']
 WHEN s.status='matched' AND excluded.status='done' AND s.redo_requested_at IS NULL THEN s.result ELSE '{}'::jsonb END,
 manual_requested_at=CASE WHEN excluded.needs_work OR s.redo_requested_at IS NULL THEN s.manual_requested_at END,
 redo_requested_at=CASE WHEN excluded.needs_work THEN s.redo_requested_at END,
 next_attempt_at=NULL,generation=s.generation+1,updated_at=now()
 WHERE s.input_digest<>excluded.input_digest OR (excluded.needs_work AND (s.status='matched' OR s.status='done' AND s.result='{}'::jsonb))
 OR (NOT excluded.needs_work AND (s.status NOT IN ('matched','done') OR s.redo_requested_at IS NOT NULL))`, ids, inputs, eligible, PluginMatchRuleVersion)
	return err
}
