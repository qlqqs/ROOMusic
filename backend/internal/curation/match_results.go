package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type ActiveMatchDismissal struct {
	By          json.RawMessage `json:"by"`
	OperationID string          `json:"operation_id"`
	Reason      string          `json:"reason"`
	CreatedAt   time.Time       `json:"created_at"`
}

type ReleaseMatchResult struct {
	OperationID         *string                `json:"operation_id"`
	Route               string                 `json:"route,omitempty"`
	SourceName          string                 `json:"source_name,omitempty"`
	VersionUncertain    bool                   `json:"version_uncertain,omitempty"`
	Dismissal           *ActiveMatchDismissal  `json:"dismissal"`
	ReleaseSummary      *MatchedReleaseSummary `json:"release_summary,omitempty"`
	MultipleEditions    bool                   `json:"-"`
	AcceptedDifferences []string               `json:"accepted_differences"`
	FoundViaHint        bool                   `json:"found_via_hint"`
	SnapshotID          string                 `json:"snapshot_id,omitempty"`
	Candidates          json.RawMessage        `json:"candidates"`
	Selection           *MatchSelection        `json:"selection"`
	Source              string                 `json:"source"`
	Status              string                 `json:"status"`
	CheckedAt           *time.Time             `json:"checked_at"`
	Reason              string                 `json:"reason"`
	Conflicts           []string               `json:"conflicts"`
}

// MarshalJSON 保证识别结论始终带有快照字段。没有候选快照时使用 JSON null。
func (r ReleaseMatchResult) MarshalJSON() ([]byte, error) {
	var snapshotID *string
	if r.SnapshotID != "" {
		snapshotID = &r.SnapshotID
	}
	type fields ReleaseMatchResult
	if r.AcceptedDifferences == nil {
		r.AcceptedDifferences = []string{}
	}
	return json.Marshal(struct {
		fields
		SnapshotID *string `json:"snapshot_id"`
	}{fields(r), snapshotID})
}

// MatchModelConfigured 使用整理指定的模型，未单独指定时沿用开启者的管家模型。
func MatchModelConfigured(ctx context.Context, q operations.Queryer) (bool, error) {
	var configured bool
	err := q.QueryRowContext(ctx, `SELECT coalesce(nullif(c.model,''),u.model,'')<>''
FROM curation_settings c LEFT JOIN steward_user_settings u ON u.user_id=c.enabled_by WHERE c.id=1`).Scan(&configured)
	return configured, err
}

func SaveReleaseMatchResult(ctx context.Context, q Execer, id string, r ReleaseMatchResult) error {
	if len(r.Candidates) == 0 {
		r.Candidates = json.RawMessage("[]")
	}
	_, err := q.ExecContext(ctx, `WITH matched AS (
 SELECT object_type,external_id,operation_id FROM external_links
 WHERE $3='matched' AND source=$2 AND object_id=$1 AND object_type IN ('release','release_group_match') ORDER BY object_type LIMIT 1
 )
 INSERT INTO curation_release_match_results
 (release_id,source,status,checked_at,reason,conflicts,snapshot_id,candidates,selection,accepted_differences,found_via_hint,multiple_editions,match_operation_id) VALUES ($1,$2,$3,$4,$5,coalesce($6::text[],'{}'),COALESCE(nullif($7,'')::uuid,
 (SELECT s.id FROM matched m JOIN external_snapshots s ON s.entity_id=m.external_id AND s.source=$2 AND s.entity_type='release'
 WHERE m.object_type='release' ORDER BY s.fetched_at DESC,s.request LIMIT 1)),$8,NULL,coalesce($9::text[],'{}'),$10,$11,
 (SELECT operation_id FROM matched))
 ON CONFLICT(release_id,source) DO UPDATE SET status=excluded.status,match_operation_id=excluded.match_operation_id,multiple_editions=excluded.multiple_editions,accepted_differences=excluded.accepted_differences,found_via_hint=excluded.found_via_hint,
 checked_at=COALESCE(excluded.checked_at,curation_release_match_results.checked_at),reason=excluded.reason,conflicts=excluded.conflicts,snapshot_id=excluded.snapshot_id,candidates=excluded.candidates,selection=CASE WHEN excluded.status='matched' AND curation_release_match_results.status='matched' AND curation_release_match_results.match_operation_id IS NOT DISTINCT FROM excluded.match_operation_id THEN curation_release_match_results.selection END`,
		id, r.Source, r.Status, r.CheckedAt, r.Reason, r.Conflicts, r.SnapshotID, r.Candidates, r.AcceptedDifferences, r.FoundViaHint, r.MultipleEditions)
	return err
}

// 列表只投影选择具体版本所需的字段。候选的逐曲证据由 MatchCandidateEvidence 按同一快照读取。
const candidateIndexFieldsSQL = `to_jsonb(c) || jsonb_strip_nulls(jsonb_build_object(
 'medium',obj->'medium','counts',obj->'counts','conflicts',obj->'conflicts','score',obj->'score'))`
const candidateIndexRecordSQL = `jsonb_to_record(obj) AS c(
 source text, entity text, external_id text, title text, artist text, release_group_id text, date text, country text,
 barcode text, catalog_numbers jsonb, method text, status text, track_count integer)`
const matchCandidatesSQL = `to_jsonb(ARRAY(SELECT ` + candidateIndexFieldsSQL + `
 FROM jsonb_array_elements(m.candidates) WITH ORDINALITY choice(obj,ord)
 CROSS JOIN LATERAL ` + candidateIndexRecordSQL + ` ORDER BY ord))`

// 直接构造结果摘要，避免整行转成 JSON 时把所有候选的完整快照再复制一遍。
const matchResultIndexSQL = `jsonb_build_object('source',m.source,'status',m.status,'checked_at',m.checked_at,
 'reason',m.reason,'conflicts',m.conflicts,'snapshot_id',m.snapshot_id,'accepted_differences',m.accepted_differences,
 'found_via_hint',m.found_via_hint,'candidates',` + matchCandidatesSQL + `)`

// 本地依据只读本地字段层，避免已采纳的外部值回流。
const localMatchFieldsSQL = `coalesce((SELECT jsonb_object_agg(field,value) FROM (
   SELECT DISTINCT ON (field) field,value FROM catalog_field_layers
   WHERE release_id=m.release_id AND track_id IS NULL AND valid AND layer IN ('manual','model','scan')
   AND field IN ('title','album_artist','artist','year','edition','release_date','label','country','barcode','catalog_number','media_type')
   ORDER BY field,rank,source) fields),'{}')`

const localMatchIndexSQL = `(SELECT jsonb_build_object('fields',` + localMatchFieldsSQL + `,
 'discs',coalesce(jsonb_agg(to_jsonb(disc) ORDER BY position),'[]')) FROM (
 SELECT d.position,count(t.id) AS track_count FROM media d
 LEFT JOIN tracks t ON t.medium_id=d.id AND t.source_status='present'
 WHERE d.release_id=m.release_id GROUP BY d.id,d.position) disc)`

const localMatchEvidenceSQL = `(SELECT jsonb_build_object('fields',` + localMatchFieldsSQL + `, 'tracks',coalesce((
 SELECT jsonb_agg(jsonb_build_object('track_id',t.id,'disc',d.position,'position',t.position,'title',t.title,'artist',t.artist,
 'duration_seconds',t.duration_seconds,'identifiers',(SELECT coalesce(jsonb_agg(jsonb_build_object('kind',i.kind,'value',i.value) ORDER BY i.kind,i.value),'[]')
 FROM track_identifiers i WHERE i.track_id=t.id)) ORDER BY d.position,t.position,t.id)
 FROM media d JOIN tracks t ON t.medium_id=d.id AND t.source_status='present' WHERE d.release_id=m.release_id),'[]')))`

// 选择完成且所选对应仍然生效时，才属于当前的人工选择。
const activeMatchSelectionSQL = `m.status='matched' AND m.selection ? 'selected_at' AND EXISTS (SELECT FROM external_links l WHERE l.source=m.source AND l.external_id=m.selection->>'external_id' AND (l.object_type='release' AND l.object_id=m.release_id OR l.object_type='track' AND EXISTS(SELECT FROM tracks t JOIN media medium ON medium.id=t.medium_id WHERE t.id=l.object_id AND medium.release_id=m.release_id)))`

const activeMatchDismissalSQL = `CASE WHEN d.operation_id IS NOT NULL THEN jsonb_build_object('operation_id',d.operation_id,'reason',d.reason,'created_at',d.created_at,
 'by',(SELECT ` + operations.HandledBySQL + ` FROM operations o WHERE o.id=d.operation_id)) END`

// MatchReviewState 是本次 MusicBrainz 修改涉及的状态，不含操作者和原始候选资料。
type MatchReviewState struct {
	Status            string          `json:"status,omitempty"`
	SnapshotID        string          `json:"snapshot_id,omitempty"`
	CandidateIDs      json.RawMessage `json:"candidate_ids"`
	ActiveLink        bool            `json:"active_link"`
	ManuallySelected  bool            `json:"manually_selected"`
	ManuallyDismissed bool            `json:"manually_dismissed"`
}

func ReadMatchReviewState(ctx context.Context, q operations.Queryer, id string) (MatchReviewState, error) {
	var state MatchReviewState
	err := q.QueryRowContext(ctx, `WITH active AS (
 SELECT l.operation_id FROM external_links l WHERE l.source='musicbrainz' AND (
   (l.object_type IN ('release','release_group_match') AND l.object_id=$1) OR
   (l.object_type='track' AND EXISTS(SELECT FROM tracks t JOIN media d ON d.id=t.medium_id
     JOIN releases r ON r.id=d.release_id WHERE r.id=$1 AND r.candidate_kind='loose_unknown' AND t.id=l.object_id))))
 SELECT coalesce(m.status,''),coalesce(m.snapshot_id::text,''),
   to_jsonb(ARRAY(SELECT c->>'external_id' FROM jsonb_array_elements(m.candidates) WITH ORDINALITY AS choice(c,ord)
                  WHERE c->>'external_id' IS NOT NULL ORDER BY ord)),
   EXISTS(SELECT FROM active),
   coalesce((`+activeMatchSelectionSQL+`) OR (m.status='conflict' AND m.selection IS NOT NULL),false)
     OR EXISTS(SELECT FROM active JOIN operations o ON o.id=active.operation_id
               WHERE o.origin ? 'confirmed_by' AND NOT o.origin ? 'review_id'),
   EXISTS(SELECT FROM curation_active_match_dismissals WHERE release_id=$1 AND source='musicbrainz')
 FROM releases r LEFT JOIN curation_release_match_results m ON m.release_id=r.id AND m.source='musicbrainz'
 WHERE r.id=$1`, id).Scan(&state.Status, &state.SnapshotID, &state.CandidateIDs, &state.ActiveLink, &state.ManuallySelected, &state.ManuallyDismissed)
	return state, err
}

func (w *Writer) ReleaseMatchResults(ctx context.Context, id string) ([]ReleaseMatchResult, error) {
	rows, _, err := w.MatchResultsWithEligibility(ctx, id)
	return rows, err
}

func (w *Writer) MatchResultsWithEligibility(ctx context.Context, id string) ([]ReleaseMatchResult, bool, error) {
	details, err := readMatchDetails(ctx, w.db, id)
	return details.Results, details.Recheckable, err
}

type MatchDetails struct {
	Sources     []MatchSource        `json:"sources"`
	Results     []ReleaseMatchResult `json:"results"`
	Recheckable bool                 `json:"recheckable"`
	// Dismissible 表示现在能不能确认与所有外部来源都不匹配。
	Dismissible bool `json:"dismissible"`
}

func (s *Sources) ReleaseMatchDetails(ctx context.Context, id string) (MatchDetails, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return MatchDetails{}, err
	}
	defer tx.Rollback()
	details, err := readMatchDetails(ctx, tx, id)
	if err != nil {
		return MatchDetails{}, err
	}
	installed, err := s.matchSources(ctx, tx)
	if err != nil {
		return MatchDetails{}, err
	}
	visible := make(map[string]bool, len(installed)+len(details.Sources))
	for _, source := range installed {
		visible[source.ID] = source.Enabled
	}
	for _, removed := range details.Sources {
		visible[removed.ID] = true
	}
	details.Results = slices.DeleteFunc(details.Results, func(row ReleaseMatchResult) bool { return !visible[row.Source] })
	details.Sources = append(installed, details.Sources...)
	if err := s.markUnresolved(ctx, tx, id, &details); err != nil {
		return MatchDetails{}, err
	}
	open, err := loadOpenMatches(ctx, tx, id)
	if err != nil {
		return MatchDetails{}, err
	}
	details.Dismissible = open.any()
	return details, tx.Commit()
}

func readMatchDetails(ctx context.Context, q operations.Queryer, id string) (MatchDetails, error) {
	if !uuid.Valid(id) {
		return MatchDetails{}, operations.Invalid("invalid_input", i18n.T("发行编号无效。", "The release ID is invalid."))
	}
	var data []byte
	var visible, eligible bool
	err := q.QueryRowContext(ctx, `WITH visible AS (`+catalog.VisibleReleaseIDsSQL+`)
 SELECT EXISTS(SELECT FROM visible WHERE id=$1),EXISTS(SELECT FROM curation_work_states s WHERE target_id=$1 AND `+singleRecheckEligibleSQL+`),COALESCE((SELECT jsonb_agg(`+matchResultIndexSQL+` || jsonb_build_object('selection',CASE WHEN `+activeMatchSelectionSQL+` THEN (m.selection-'key'-'snapshot_id') || jsonb_build_object('operation_id',o.id,'by',`+operations.HandledBySQL+`)
 WHEN m.status='matched' AND (o.origin->>'source' IN ('web','chat','mcp') OR o.origin ? 'confirmed_by') THEN
 jsonb_build_object('external_id',link.external_id,'selected_by',o.actor_id,'selected_at',o.created_at,'operation_ids',coalesce(o.response->'operation_ids',jsonb_build_array(o.id)),'operation_id',o.id,'by',`+operations.HandledBySQL+`) END,
 'operation_id',link.operation_id,'source_removed',m.source LIKE 'plugin:%' AND p.id IS NULL,
 'source_name',coalesce(p.manifest->>'name',search.body->>'source_name'),'version_uncertain',m.source LIKE 'plugin:%' AND m.multiple_editions,
 'route',file_id.route,
 'dismissal',`+activeMatchDismissalSQL+`,'summary_link_kind', link.object_type, 'summary_external_id', coalesce(snap.entity_id, CASE WHEN link.object_type='release' THEN link.external_id END),
 'summary_method', coalesce(file_id.route,o.after_state->>'method', link.method), 'summary_external', o.after_state->'external', 'summary_snapshot', snap.body) ORDER BY m.source COLLATE "C")
 FROM curation_release_match_results m
 LEFT JOIN source_plugins p ON m.source='plugin:'||p.id
 LEFT JOIN external_snapshots search ON m.source LIKE 'plugin:%' AND search.source=m.source AND search.entity_type='identification' AND search.entity_id=m.release_id::text AND search.request='plugin_search'
 LEFT JOIN `+activeDismissals+` d ON d.release_id=m.release_id AND d.source=m.source
 LEFT JOIN LATERAL (
   SELECT l.object_type,l.external_id,l.operation_id,l.method
   FROM external_links l
   WHERE m.status='matched' AND l.source=m.source AND (m.match_operation_id IS NULL OR l.operation_id=m.match_operation_id)
     AND ((l.object_type IN ('release','release_group_match') AND l.object_id=m.release_id)
       OR (l.object_type='track' AND EXISTS (SELECT FROM tracks t JOIN media d ON d.id=t.medium_id WHERE t.id=l.object_id AND d.release_id=m.release_id)))
   ORDER BY l.object_type,l.object_id LIMIT 1
 ) link ON true
 LEFT JOIN operations o ON o.id=link.operation_id AND o.operation_type='external_link'
 LEFT JOIN LATERAL (SELECT 'file_id'::text AS route WHERE search.body#>>'{evidence,route}'='file_id'
   AND search.body->>'status'=m.status AND m.selection IS NULL
   AND (m.status<>'matched' OR search.body->'album_ids' ? link.external_id AND NOT coalesce(o.origin ? 'confirmed_by',false))) file_id ON true
 LEFT JOIN external_snapshots snap ON m.status='matched' AND snap.id=m.snapshot_id AND snap.source=m.source AND snap.entity_type='release'
   AND (link.object_type IS NULL OR (link.object_type='release' AND snap.entity_id=link.external_id))
 WHERE m.release_id=$1),'[]'::jsonb)`, id).Scan(&visible, &eligible, &data)
	if err != nil {
		return MatchDetails{}, err
	}
	if !visible {
		return MatchDetails{}, operations.NotFound("not_found", i18n.T("发行不存在。", "Release not found."))
	}
	var stored []releaseMatchRead
	if err := json.Unmarshal(data, &stored); err != nil {
		return MatchDetails{}, err
	}
	details := MatchDetails{Recheckable: eligible, Results: make([]ReleaseMatchResult, 0, len(stored))}
	for _, r := range stored {
		if r.CheckedAt != nil {
			utc := r.CheckedAt.UTC()
			r.CheckedAt = &utc
		}
		if r.Status == "matched" {
			r.ReleaseSummary = r.summary()
		}
		if r.SourceRemoved {
			name := r.SourceName
			if name == "" {
				name = r.Source
			}
			reason := "removed"
			details.Sources = append(details.Sources, MatchSource{ID: r.Source, Name: name, InactiveReason: &reason})
		}
		details.Results = append(details.Results, r.ReleaseMatchResult)
	}
	return details, nil
}

type MatchSelection struct {
	OperationID  string          `json:"operation_id"`
	By           json.RawMessage `json:"by"`
	ExternalID   string          `json:"external_id"`
	SelectedBy   string          `json:"selected_by"`
	SelectedAt   time.Time       `json:"selected_at"`
	OperationIDs []string        `json:"operation_ids"`
}

type MatchChoice struct {
	Source     string `json:"source"`
	SnapshotID string `json:"snapshot_id"`
	ExternalID string `json:"external_id"`
}

func (w *Writer) MatchConflicts(ctx context.Context, page, size int, filter ...string) (json.RawMessage, error) {
	return w.MatchConflictsByState(ctx, page, size, filter, nil)
}

func matchListState(states []string) (string, error) {
	if len(states) == 0 {
		return apicontract.ConflictOpen, nil
	}
	if len(states) != 1 || !slices.Contains(apicontract.ConflictStates(), states[0]) {
		return "", operations.Invalid("invalid_input", i18n.T("匹配处理状态无效。", "The match resolution status is invalid."))
	}
	return states[0], nil
}

// MatchConflictsByState 先只用键、排序列、类别和忽略记录筛选、计数与分页，候选等大列只为当前页读取。
func (w *Writer) MatchConflictsByState(ctx context.Context, page, size int, filter, states []string) (json.RawMessage, error) {
	state, err := matchListState(states)
	if err != nil {
		return nil, err
	}
	category := ""
	if len(filter) > 0 {
		if len(filter) != 1 || !validConflictCategory(filter[0]) {
			return nil, operations.Invalid("invalid_input", i18n.T("冲突类别无效。", "The conflict category is invalid."))
		}
		category = filter[0]
	}
	codes, categories := conflictCodeMapping()
	row := w.db.QueryRowContext(ctx, `WITH visible AS (`+catalog.VisibleReleaseIDsSQL+`),
 mapping AS (SELECT * FROM unnest($4::text[], $5::text[]) AS m(code, category)),
 conflicts AS (
   SELECT m.release_id,m.source,m.checked_at,d.operation_id,d.reason,d.created_at,
     ARRAY(SELECT category FROM (
       SELECT DISTINCT coalesce(mapping.category,'other') AS category
       FROM (
         SELECT unnest(m.conflicts) AS code
         UNION ALL SELECT m.reason WHERE m.reason <> ''
       ) c LEFT JOIN mapping USING(code)
     ) item_categories ORDER BY array_position($6::text[],category)) categories
   FROM curation_release_match_results m JOIN visible v ON v.id=m.release_id
   JOIN curation_eligible_releases eligible ON eligible.id=v.id
   `+joinMatchDismissal+`
   WHERE m.status='conflict' AND `+installedMatchSourceSQL+`
   AND (m.reason='requery_disagrees' OR (`+noMatchedSourceSQL+`))
 ), filtered AS (SELECT * FROM conflicts WHERE ($3::text='' OR $3=ANY(categories)) AND (operation_id IS NOT NULL)=($7='dismissed')),
 category_counts AS (
   SELECT category,count(DISTINCT release_id) AS n FROM conflicts CROSS JOIN unnest(categories) c(category) WHERE operation_id IS NULL GROUP BY category
 ), page AS (SELECT * FROM filtered ORDER BY checked_at DESC,release_id,source LIMIT $2 OFFSET ($1::bigint-1)*$2)
 SELECT jsonb_build_object('items',coalesce((SELECT jsonb_agg((`+matchResultIndexSQL+` || jsonb_build_object('release_id',m.release_id,'group_id',r.group_id,
   'title',r.title,'artist',coalesce(nullif(r.album_artist,''),r.artist,''),'directory',coalesce(r.relative_directory,''),
   'dismissal',`+activeMatchDismissalSQL+`,'categories',d.categories,
   'local',`+localMatchIndexSQL+`,'selection',NULL)) ORDER BY m.checked_at DESC,m.release_id,m.source)
   FROM page d JOIN curation_release_match_results m ON m.release_id=d.release_id AND m.source=d.source
   JOIN release_effective r ON r.id=d.release_id),'[]'),
 'pagination',jsonb_build_object('page',$1::bigint,'page_size',$2::int,'total',(SELECT count(*) FROM filtered)),
 'summary',jsonb_build_object('total',(SELECT count(DISTINCT release_id) FROM conflicts WHERE operation_id IS NULL),'dismissed',(SELECT count(DISTINCT release_id) FROM conflicts WHERE operation_id IS NOT NULL),'categories',
   (SELECT jsonb_object_agg(category,coalesce(n,0)) FROM unnest($6::text[]) c(category) LEFT JOIN category_counts USING(category))))`,
		page, size, category, codes, categories, conflictCategories, state)
	return w.pageWithArtworks(ctx, row)
}
