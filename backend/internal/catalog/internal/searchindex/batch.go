package searchindex

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

const subjectRefreshChunk = 128

// RefreshTracks 用于已改变事实的显式曲目集合；调用者持 CATP，同事务完成所有 chunk。
// 每个去重后的 ID 只推进一次 revision；空集合不操作，不能传入未变化曲目代替精确变更集合。
func RefreshTracks(ctx context.Context, tx *sql.Tx, ids []string) error {
	_, err := RefreshTrackInputs(ctx, tx, ids, nil)
	return err
}

func RefreshReleaseInputs(ctx context.Context, tx *sql.Tx, ids, check []string) error {
	_, err := refreshSubjects(ctx, tx, "release", ids, check)
	return err
}

// RefreshTrackInputs 返回实际推进 revision 的曲目，供可见性发布去重。
func RefreshTrackInputs(ctx context.Context, tx *sql.Tx, ids, check []string) ([]string, error) {
	return refreshSubjects(ctx, tx, "track", ids, check)
}

func refreshSubjects(ctx context.Context, tx *sql.Tx, kind string, ids, check []string) ([]string, error) {
	if len(ids) == 0 && len(check) == 0 {
		return nil, nil
	}
	if err := textnorm.LoadEmbedded(); err != nil {
		return nil, err
	}
	s, err := LoadState(ctx, tx)
	if err != nil {
		return nil, err
	}
	if !s.CurrentVersion() {
		return nil, ErrVersionMismatch
	}
	for chunk := range slices.Chunk(check, subjectRefreshChunk) {
		changed, err := changedEffectiveInputs(ctx, tx, s, kind, chunk)
		if err != nil {
			return nil, err
		}
		ids = append(ids, changed...)
	}
	unique := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		unique[strings.ToLower(id)] = struct{}{}
	}
	ids = make([]string, 0, len(unique))
	for id := range unique {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for start := 0; start < len(ids); start += subjectRefreshChunk {
		if err = refreshSubjectChunk(ctx, tx, s, kind, ids[start:min(start+subjectRefreshChunk, len(ids))]); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

type subjectMarker struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Title    string `json:"title"`
}

func refreshSubjectChunk(ctx context.Context, tx *sql.Tx, s State, kind string, ids []string) error {
	rows, err := tx.QueryContext(ctx, `INSERT INTO catalog_projection_subject_state(subject_kind,subject_id,input_revision)
 SELECT $2,id,1 FROM unnest($1::uuid[]) id
 ON CONFLICT(subject_kind,subject_id) DO UPDATE SET input_revision=catalog_projection_subject_state.input_revision+1
 RETURNING subject_id::text,input_revision,search_applied_generation,search_applied_input_revision`, ids, kind)
	if err != nil {
		return err
	}
	markers := []subjectMarker{}
	pending := []string{}
	for rows.Next() {
		var m subjectMarker
		var gen, applied int64
		if err = rows.Scan(&m.ID, &m.Revision, &gen, &applied); err != nil {
			rows.Close()
			return err
		}
		// 与 Apply 相同：不覆盖已完成的同代同 revision（包括异常前置 marker 的边界）。
		if gen != s.TargetGeneration || applied != m.Revision {
			markers = append(markers, m)
			pending = append(pending, m.ID)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		if err = writeSubjectChunk(ctx, tx, s, kind, pending, markers); err != nil {
			return err
		}
	}
	if s.ManifestSealed {
		_, err = tx.ExecContext(ctx, `WITH incoming AS (
 SELECT count(*) AS n FROM unnest($2::uuid[]) id WHERE NOT EXISTS(
 SELECT 1 FROM catalog_projection_work WHERE build_id=$1::uuid AND subject_kind=$3 AND subject_id=id))
 UPDATE catalog_projection_state SET live_updated=live_updated+incoming.n FROM incoming
 WHERE capability='search' AND incoming.n>0`, s.BuildID, ids, kind)
	}
	return err
}

func writeSubjectChunk(ctx context.Context, tx *sql.Tx, s State, kind string, ids []string, markers []subjectMarker) error {
	column := "track_id"
	load := loadTrackValues
	if kind == "release" {
		column = "release_id"
		load = loadReleaseValues
	}
	values, err := load(ctx, tx, ids)
	if err != nil {
		return err
	}
	type subjectValue struct {
		ID string `json:"id"`
		value
	}
	batch := []subjectValue{}
	for i := range markers {
		m := &markers[i]
		m.Title, err = normalizeValues(values[m.ID])
		if err != nil {
			return err
		}
		for _, v := range values[m.ID] {
			batch = append(batch, subjectValue{m.ID, v})
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM catalog_search_values WHERE `+column+`=ANY($1::uuid[])`, ids); err != nil {
		return err
	}
	if len(batch) > 0 {
		data, err := json.Marshal(batch)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO catalog_search_values(id,`+column+`,field,role,position,original_value,normalized_value,short_grams,loose_value,loose_grams,compact_value,compact_grams,normalization_version,projection_generation)
 SELECT gen_random_uuid(),v.id,v.field,NULLIF(v.role,''),v.position,v.original,v.normalized,v.grams,NULLIF(v.loose,''),v.loose_grams,NULLIF(v.compact,''),v.compact_grams,$2,$3
 FROM jsonb_to_recordset($1::jsonb) AS v(id uuid,field text,role text,position integer,original text,normalized text,grams text[],loose text,loose_grams text[],compact text,compact_grams text[])
 WHERE v.normalized<>''`, string(data), s.TextnormVersion, s.TargetGeneration)
		if err != nil {
			return err
		}
	}
	data, err := json.Marshal(markers)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE catalog_projection_subject_state s SET search_applied_generation=$2,
 search_applied_input_revision=m.revision,search_title=m.title FROM jsonb_to_recordset($1::jsonb) AS m(id uuid,revision bigint,title text)
 WHERE s.subject_kind=$3 AND s.subject_id=m.id`, string(data), s.TargetGeneration, kind)
	return err
}

// 搜索读取新的扫描列或署名输入时，同步更新 ingest 的 candidateTracks.persist 和 trackChildren.persist。
func loadTrackValues(ctx context.Context, tx *sql.Tx, ids []string) (map[string][]value, error) {
	values := make(map[string][]value, len(ids))
	rows, err := tx.QueryContext(ctx, `SELECT id::text,title,artist,COALESCE(work_title,''),COALESCE(work_catalog,'')
 FROM track_effective WHERE id=ANY($1::uuid[]) ORDER BY id`, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, title, artist, workTitle, workCatalog string
		if err = rows.Scan(&id, &title, &artist, &workTitle, &workCatalog); err != nil {
			rows.Close()
			return nil, err
		}
		values[id] = appendValue(values[id], "track_title", "", title, 1)
		values[id] = appendValue(values[id], "track_artist", "", artist, 1)
		values[id] = appendValue(values[id], "work_title", "", workTitle, 1)
		values[id] = appendValue(values[id], "work_catalog", "", workCatalog, 1)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT track_id::text,role,name,position FROM track_credits WHERE track_id=ANY($1::uuid[]) ORDER BY track_id,role,position,id`, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, role, name string
		var position int
		if err = rows.Scan(&id, &role, &name, &position); err != nil {
			rows.Close()
			return nil, err
		}
		values[id], err = appendCredit(values[id], role, name, position)
		if err != nil {
			rows.Close()
			return nil, err
		}
	}
	err = rows.Err()
	rows.Close()
	return values, err
}

// 发行搜索读取新的扫描输入时，同步更新 ingest.readReleaseInputs。
func loadReleaseValues(ctx context.Context, tx *sql.Tx, ids []string) (map[string][]value, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id::text,title,artist,coalesce(album_artist,''),coalesce(label,''),coalesce(catalog_number,'')
 FROM release_effective WHERE id=ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make(map[string][]value, len(ids))
	for rows.Next() {
		var id, title, artist, albumArtist, label, number string
		if err := rows.Scan(&id, &title, &artist, &albumArtist, &label, &number); err != nil {
			return nil, err
		}
		values[id] = appendReleaseValues(title, artist, albumArtist, label, number)
	}
	return values, rows.Err()
}
func appendReleaseValues(title, artist, albumArtist, label, number string) []value {
	values := appendValue(nil, "release_title", "", title, 1)
	values = appendValue(values, "release_artist", "", artist, 1)
	values = appendValue(values, "album_artist", "", albumArtist, 1)
	values = appendValue(values, "label", "", label, 1)
	return appendValue(values, "catalog_number", "", number, 1)
}

// 扫描依据变了，人工或模型层仍可能选中原值。只有这类候选需要和已发布原文核对。
func changedEffectiveInputs(ctx context.Context, tx *sql.Tx, s State, kind string, ids []string) ([]string, error) {
	column, load := "track_id", loadTrackValues
	if kind == "release" {
		column, load = "release_id", loadReleaseValues
	}
	values, err := load(ctx, tx, ids)
	if err != nil {
		return nil, err
	}
	type original struct {
		ID       string `json:"id"`
		Field    string `json:"field"`
		Role     string `json:"role"`
		Position int    `json:"position"`
		Text     string `json:"original"`
	}
	originals := []original{}
	var titles []string
	for _, id := range ids {
		title, err := normalizeValues(values[id])
		if err != nil {
			return nil, err
		}
		titles = append(titles, title)
		for _, v := range values[id] {
			if v.Normalized != "" {
				originals = append(originals, original{id, v.Field, v.Role, v.Position, v.Original})
			}
		}
	}
	data, err := json.Marshal(originals)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `WITH wanted AS (
 SELECT * FROM jsonb_to_recordset($1::jsonb) v(id uuid,field text,role text,position int,original text)),
 prior AS (SELECT `+column+` id,field,coalesce(role,'') role,position,original_value FROM catalog_search_values WHERE `+column+`=ANY($2::uuid[])),
 diff AS ((SELECT * FROM wanted EXCEPT ALL SELECT * FROM prior) UNION ALL (SELECT * FROM prior EXCEPT ALL SELECT * FROM wanted))
 SELECT id::text FROM diff UNION SELECT v.id::text FROM unnest($2::uuid[],$3::text[]) v(id,title)
 LEFT JOIN catalog_projection_subject_state p ON p.subject_id=v.id AND p.subject_kind=$4
 WHERE p.search_applied_generation IS DISTINCT FROM $5::bigint OR p.search_applied_input_revision<>p.input_revision
 OR p.search_title IS DISTINCT FROM v.title`, data, ids, titles, kind, s.TargetGeneration)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var changed []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		changed = append(changed, id)
	}
	return changed, rows.Err()
}
