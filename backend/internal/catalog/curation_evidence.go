package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// CurationCursor 是发行在按加入时间倒序排列的可见曲库中的位置。
type CurationCursor struct {
	ID       string
	AddedAt  time.Time
	Unstable bool
}

func PageCurationReleases(ctx context.Context, q Queryer, after *CurationCursor, limit int) ([]CurationCursor, error) {
	query := `SELECT releases.id::text,releases.created_at,
 NOT EXISTS (SELECT FROM curation_stable_releases s WHERE s.id=releases.id)
 FROM releases JOIN curation_eligible_releases USING(id) WHERE true`
	args := []any{limit}
	if after != nil {
		query += " AND (releases.created_at,releases.id)<($2::timestamptz,$3::uuid)"
		args = append(args, after.AddedAt, after.ID)
	}
	rows, err := q.QueryContext(ctx, query+" ORDER BY releases.created_at DESC,releases.id DESC LIMIT $1", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var page []CurationCursor
	for rows.Next() {
		var cursor CurationCursor
		if err := rows.Scan(&cursor.ID, &cursor.AddedAt, &cursor.Unstable); err != nil {
			return nil, err
		}
		page = append(page, cursor)
	}
	return page, rows.Err()
}

type StaleAutoFields struct {
	TrackID string
	Owners  map[string]string
}

type CurationSuppression struct {
	TargetType, TargetID, Subject, ValueHash string
}

// CurationObservation 保留选值的字段来源和扫描推断位。
type CurationObservation struct {
	Source   string
	Inferred bool
}

type CurationTrack struct {
	FileIDs                                                          map[string][]string `json:"-"`
	PluginLyrics                                                     []PluginLyricsRef   `json:"-"`
	lyricsTitle, lyricsArtist                                        *string
	ScanTitle, ScanArtist                                            string                           `json:"-"`
	Comments                                                         []metadata.ScanComment           `json:"-"`
	FirstArtistCredit                                                string                           `json:"-"`
	Legacy                                                           LegacyCandidates                 `json:"-"`
	RelativePath                                                     string                           `json:"-"`
	LocalTags                                                        map[string]string                `json:"-"`
	LocalTitle                                                       string                           `json:"local_title,omitempty"`
	LocalArtist                                                      string                           `json:"local_artist,omitempty"`
	WorkTitle                                                        string                           `json:"-"`
	Authenticity                                                     map[string]metadata.Authenticity `json:"-"`
	EffectiveTitleAuth, EffectiveArtistAuth                          metadata.Authenticity            `json:"-"`
	OtherIdentifier                                                  bool                             `json:"-"`
	TitleObservation, ArtistObservation, PositionObservation         CurationObservation              `json:"-"`
	TitleCorrected, ArtistCorrected, TitleAutomatic, ArtistAutomatic bool                             `json:"-"`
	EffectiveTitle, EffectiveArtist                                  string                           `json:"-"`
	TitleInferred                                                    bool                             `json:"-"`
	ID, Title, Artist                                                string
	TitlePlaceholder, ArtistPlaceholder                              bool
	Disc, DiscNumber, Position                                       int
	PositionInferred                                                 bool
	DurationSeconds                                                  int

	SourceKind, SourceRootID     string
	CueSheetPath, ParentFile     string
	CueIndexFrames, CueEndFrames *int
	CueISRC                      string

	ExternalID                  string
	Identifiers                 map[string][]string
	LocalLyrics, ExternalLyrics bool
}

// ForLyrics 使用当前显示的曲名和艺人查询歌词。识别与归组继续读取本地证据。
func (t CurationTrack) ForLyrics() CurationTrack {
	if t.lyricsTitle != nil && *t.lyricsTitle != t.EffectiveTitle {
		t.EffectiveTitle = *t.lyricsTitle
		t.EffectiveTitleAuth = metadata.FieldAuthenticity("title", t.EffectiveTitle, "automatic", false, false)
	}
	if t.lyricsArtist != nil && *t.lyricsArtist != t.EffectiveArtist {
		t.EffectiveArtist = *t.lyricsArtist
		t.EffectiveArtistAuth = metadata.FieldAuthenticity("artist", t.EffectiveArtist, "automatic", false, false)
	}
	return t
}

type VersionClues struct {
	Edition string `json:"edition,omitempty"`
	Medium  string `json:"medium,omitempty"`
	Region  string `json:"region,omitempty"`
}

type DescriptionEvidence map[string]DescriptionSource

type DescriptionSource struct {
	Manual                       bool
	Source, BasisSource, BasisID string
}

func (d DescriptionSource) Rank() int {
	if d.Manual {
		return MediaRank("manual")
	}
	return MediaRank(d.Source)
}

type CurationEvidence struct {
	Description                          DescriptionEvidence `json:"-"`
	DescriptionProviders                 string              `json:"-"`
	PluginAlbums                         []PluginAlbumMedia  `json:"-"`
	ModelVersionClues                    VersionClues        `json:"model_version_clues,omitzero"`
	MatchOperationID                     string              `json:"-"`
	LocalAliases                         map[string]string   `json:"local_aliases,omitempty"`
	PathCorrections                      map[string]bool     `json:"path_corrections,omitempty"`
	AutomaticTitle, AutomaticAlbumArtist string              `json:"-"`
	Country, ScanMediaType               string              `json:"-"`
	FileDigest                           string              `json:"-"`
	Legacy                               LegacyCandidates    `json:"-"`
	LocalTitle                           string              `json:"local_title,omitempty"`
	LocalArtist                          string              `json:"local_artist,omitempty"`
	// 保存写入时复核的原始扫描依据。
	FieldInputs map[string]json.RawMessage `json:"-"`
	// 由整理写入方在受治理事务中复核。
	StaleAuto                                         []StaleAutoFields                `json:"-"`
	Classical, Compilation                            bool                             `json:"-"`
	ReleaseGroupMatchID, ArtistMBID                   string                           `json:"-"`
	Authenticity                                      map[string]metadata.Authenticity `json:"-"`
	EffectiveTitleAuth, EffectiveArtistAuth           metadata.Authenticity            `json:"-"`
	EffectiveYear                                     int                              `json:"-"`
	YearUncertain                                     bool                             `json:"-"`
	BarcodeAuthenticity                               []metadata.Authenticity          `json:"-"`
	FieldSources                                      map[string]string                `json:"-"`
	RawCatalogNumber                                  string                           `json:"-"`
	ID, GroupID, CandidateKind                        string
	Title, Artist, AlbumArtist                        string
	TitlePlaceholder, ArtistPlaceholder               bool
	Barcode, CatalogNumber, Label, MediaType, Edition string
	ScanVersionTerms                                  []string `json:"scan_version_terms,omitempty"`
	Barcodes, Genres                                  []string
	Year                                              int
	CatalogNumberIsMCN                                bool
	Corrected, Automatic                              map[string]bool

	ExternalID, ExternalGroupID                string
	GroupExternalID, GroupChangeSource         string
	LocalArtwork, ExternalArtwork, ArtworkFile bool

	Media        []int
	Tracks       []CurationTrack
	Suppressions []CurationSuppression
}

// LocalVersionClues 用取证时选中的本地值缩小同组候选，模型介质保留原文。
func (e CurationEvidence) LocalVersionClues() VersionClues {
	clues := e.ModelVersionClues
	clues.Edition = cmp.Or(clues.Edition, e.Edition)
	clues.Region = cmp.Or(clues.Region, e.Country)
	clues.Medium = cmp.Or(clues.Medium, e.MediaType)
	return clues
}

// LoadCurationEvidence 按页读取修正层与扫描层。传入受管封面存储的 Exists 可同时核对外部文件。
// 数据库连接上的多个查询共用一个只读快照；调用者也可以直接传入已打开的只读事务。
func LoadCurationEvidence(ctx context.Context, q Queryer, releaseIDs []string, artworkExists ...func(string) bool) (map[string]CurationEvidence, error) {
	if len(releaseIDs) == 0 {
		return map[string]CurationEvidence{}, nil
	}
	if db, ok := q.(ReadTransactionBeginner); ok {
		tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		result, err := LoadCurationEvidence(ctx, tx, releaseIDs, artworkExists...)
		if err != nil {
			return nil, err
		}
		return result, tx.Commit()
	}
	result, err := curationHeaders(ctx, q, releaseIDs, artworkExists)
	if err != nil {
		return nil, err
	}
	if err := loadCurationTracks(ctx, q, releaseIDs, result, true); err != nil {
		return nil, err
	}
	if err := loadPluginMedia(ctx, q, releaseIDs, result); err != nil {
		return nil, err
	}
	if err := loadStaleFields(ctx, q, releaseIDs, result); err != nil {
		return nil, err
	}
	if err := loadMatchArtistIDs(ctx, q, releaseIDs, result); err != nil {
		return nil, err
	}
	for id, e := range result {
		e.Compilation = e.isCompilation()
		result[id] = e
	}
	if err := loadCurationSuppressions(ctx, q, releaseIDs, result); err != nil {
		return nil, err
	}
	return result, nil
}

// LoadLyricsEvidence 在当前快照中只读取目标曲目的歌词输入。
func LoadLyricsEvidence(ctx context.Context, tx *sql.Tx, release, track string, checkStale bool) (map[string]CurationEvidence, error) {
	ids := []string{release}
	entries, err := curationHeaders(ctx, tx, ids, nil)
	if err != nil {
		return nil, err
	}
	if err = loadCurationTrackRows(ctx, tx, ids, entries, true, track); err != nil {
		return nil, err
	}
	if err = loadPluginMedia(ctx, tx, ids, entries); err != nil {
		return nil, err
	}
	if err = loadCurationSuppressions(ctx, tx, ids, entries); err != nil {
		return nil, err
	}
	if checkStale {
		if err = loadStaleFields(ctx, tx, ids, entries); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

// 发行的外部专辑身份来自写入当前对应的操作，旧的无操作对应没有该证据。
const curationReleaseLinkJoin = `
 LEFT JOIN external_links rl ON rl.source='musicbrainz' AND rl.object_type='release' AND rl.object_id=releases.id
 LEFT JOIN operations op ON op.id=rl.operation_id AND op.operation_type='external_link'
     AND op.target_type='release' AND op.target_id=releases.id
 LEFT JOIN LATERAL (
     SELECT item.external_group_id FROM jsonb_to_recordset(op.after_state->'links')
         AS item(object_type text,object_id uuid,external_id text,external_group_id text)
     WHERE item.object_type='release' AND item.object_id=releases.id AND item.external_id=rl.external_id
     LIMIT 1
 ) rg ON true
 LEFT JOIN external_links gm ON gm.source='musicbrainz' AND gm.object_type='release_group_match' AND gm.object_id=releases.id
 AND EXISTS (SELECT 1 FROM operations o WHERE o.id=gm.operation_id AND o.operation_type='external_link'
 AND o.target_type='release' AND o.target_id=releases.id AND o.after_state->'links' @>
 jsonb_build_array(jsonb_build_object('object_type',gm.object_type,'object_id',gm.object_id,'external_id',gm.external_id))
 AND NOT EXISTS (SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id))`

// 同一操作可同时写入通过和待核实的字段，按实际目标和显示字段判断。
const trustedCurationField = `(f.layer<>'model' OR NOT EXISTS (
 SELECT FROM curation_review_values u WHERE u.unverified AND u.operation_id=f.operation_id
 AND u.release_id=f.release_id AND u.track_id IS NOT DISTINCT FROM f.track_id AND u.issue_field=f.field))`

const trustedGenreJoin = ` LEFT JOIN LATERAL (
    SELECT jsonb_agg(value ORDER BY id) AS trusted_genres FROM (
        SELECT DISTINCT ON (casefold(normalize(v.value,NFKC) COLLATE pg_unicode_fast)) v.value,v.id
        FROM curation_correction_values v WHERE v.operation_id=f.operation_id AND v.release_id=f.release_id
        AND v.field='genre' AND v.withdrawn_by IS NULL AND NOT v.unverified
        ORDER BY casefold(normalize(v.value,NFKC) COLLATE pg_unicode_fast),v.id
    ) names
 ) g ON f.field='genre' AND f.layer='model' AND NOT ` + trustedCurationField

// localFirstSQL 从受限对象的取值行中按物化排名读取各字段的有效本地值。
// scope 由调用方提供固定 SQL 谓词，实参仍由数据库驱动绑定。
func localFirstSQL(scope string) string {
	return `SELECT DISTINCT ON (release_id,track_id,field) f.release_id,f.track_id,f.field,f.layer,f.source,
 coalesce(g.trusted_genres,f.value) AS value,f.operation_id,f.evidence
 FROM catalog_field_layers f` + trustedGenreJoin + `
 WHERE f.valid AND f.layer IN ('manual','model','scan') AND (` + trustedCurationField + ` OR g.trusted_genres IS NOT NULL) AND ` + scope + `
 ORDER BY release_id,track_id,field,rank,source`
}

var curationHeaderSQL = `SELECT releases.id::text,curation_release_file_digest(releases.id),releases.group_id::text,COALESCE(releases.candidate_kind,''),
 releases.artist,coalesce((SELECT f.value #>> '{}' FROM catalog_field_layers f WHERE f.release_id=releases.id
 AND f.track_id IS NULL AND f.field='media_type' AND f.layer='scan' AND f.valid),''),to_jsonb(releases.scan_version_terms),
 coalesce(local.fields,'{}'),coalesce(local.manual,'{}'),` + releasesql.ScanFieldsJSON + `,
 coalesce(local.model,'{}'),coalesce(local.clues,'{}'),
 COALESCE((SELECT jsonb_object_agg(coalesce(f.track_id,f.release_id)::text,f.value) FROM catalog_field_layers f
 WHERE f.release_id=releases.id AND f.field='alias' AND f.layer='model' AND f.valid AND ` + trustedCurationField + `
 AND NOT EXISTS(SELECT FROM catalog_field_layers m WHERE m.release_id=f.release_id AND m.track_id IS NOT DISTINCT FROM f.track_id AND m.field=CASE WHEN f.track_id IS NULL THEN 'album_artist' ELSE 'artist' END AND m.shown AND m.layer='manual')),'{}'),
 COALESCE((SELECT jsonb_object_agg(f.field,true) FROM catalog_field_layers f
 WHERE f.release_id=releases.id AND f.track_id IS NULL AND f.shown AND f.layer='model' AND ` + trustedCurationField + `
 AND jsonb_typeof(f.evidence)='array' AND NOT (f.evidence @? '$[*].tag')),'{}'),
 COALESCE((SELECT jsonb_object_agg(field_key,selected_source) FROM release_field_decisions
     WHERE release_id=releases.id),'{}'::jsonb),
 COALESCE((SELECT candidates FROM release_field_decisions
     WHERE release_id=releases.id AND field_key='barcode' AND rule_id='per_disc_mcn_v1'),'[]'::jsonb),
 COALESCE((SELECT jsonb_agg(position ORDER BY position,id) FROM media WHERE release_id=releases.id),'[]'::jsonb),
 coalesce(jsonb_typeof(local.fields->'artwork')='object' AND NOT (local.fields->'artwork' @> '{"fallback":true}'),false),ea.storage_key,
 (SELECT coalesce(jsonb_object_agg(lang,jsonb_build_object('Manual',manual,'Source',source,'BasisSource',basis_source,'BasisID',basis_id)),'{}')
  FROM (SELECT lang,bool_or(manual) manual,max(source) source,max(basis_source) basis_source,max(basis_id) basis_id
    FROM (SELECT lang,true AS manual,NULL AS source,NULL AS basis_source,NULL AS basis_id FROM release_manual_descriptions WHERE release_id=releases.id
          UNION ALL SELECT lang,false,source,basis_source,basis_id FROM release_external_descriptions WHERE release_id=releases.id) layers
    GROUP BY lang) descriptions),
 COALESCE(rl.external_id,''),COALESCE(rg.external_group_id,gm.external_id,''),COALESCE(gm.external_id,''),
 COALESCE(rl.operation_id::text,gm.operation_id::text,''), COALESCE(gl.external_id,''),
 COALESCE((SELECT COALESCE(NULLIF(o.origin->>'source',''),'rest') FROM operations o
    WHERE o.operation_type='release_group_change' AND o.target_type='release' AND o.target_id=releases.id
      AND NOT EXISTS(SELECT 1 FROM operations undo WHERE undo.reverts_operation_id=o.id)
    ORDER BY o.result_revision DESC LIMIT 1),''),
 EXISTS(SELECT 1 FROM release_field_decisions
     WHERE release_id=releases.id AND field_key='year' AND confidence='low' AND action='uncertain_apply')
 FROM releases
 LEFT JOIN LATERAL (
    SELECT jsonb_object_agg(f.field,f.value) AS fields,
           jsonb_object_agg(f.field,true) FILTER (WHERE f.layer='manual') AS manual,
           jsonb_object_agg(f.field,true) FILTER (WHERE f.layer='model') AS model,
           jsonb_object_agg(CASE f.field WHEN 'media_type' THEN 'medium' WHEN 'country' THEN 'region' ELSE f.field END,
               coalesce(raw.value,f.value)) FILTER (WHERE f.layer='model' AND f.field IN ('media_type','country','edition')) AS clues
    FROM (` + localFirstSQL("release_id=releases.id AND track_id IS NULL") + `) f
    LEFT JOIN LATERAL (
        SELECT v.value FROM catalog_layer_values v WHERE v.field='media_type' AND v.layer='model'
        AND v.valid_context @> '{"scope_valid":true,"withdrawn":false}'
        AND v.release_id=f.release_id AND v.track_id IS NULL AND v.field=f.field AND v.layer=f.layer
        AND v.operation_id=f.operation_id AND v.source=f.source AND v.evidence IS NOT DISTINCT FROM f.evidence
        ORDER BY (v.valid_context->>'sequence')::bigint DESC LIMIT 1
    ) raw ON true
 ) local ON true
 LEFT JOIN release_external_artworks ea ON ea.release_id=releases.id
 LEFT JOIN external_links gl ON gl.source='musicbrainz' AND gl.object_type='release_group' AND gl.object_id=releases.group_id` +
	curationReleaseLinkJoin + ` WHERE releases.id=ANY($1::uuid[]) AND ` + releasesql.ReleaseVisiblePredicate

func curationHeaders(ctx context.Context, q Queryer, ids []string, artworkExists []func(string) bool) (map[string]CurationEvidence, error) {
	rows, err := q.QueryContext(ctx, curationHeaderSQL, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]CurationEvidence, len(ids))
	for rows.Next() {
		var e CurationEvidence
		var aliases, replaceable, modelVersionClues, barcodeCandidates []byte
		var scanInputs, values, corrected, automatic, decisions, media, versionTerms, descriptions []byte
		var artworkKey sql.NullString
		if err := rows.Scan(&e.ID, &e.FileDigest, &e.GroupID, &e.CandidateKind, &e.Artist, &e.ScanMediaType, &versionTerms, &values, &corrected, &scanInputs,
			&automatic, &modelVersionClues, &aliases, &replaceable, &decisions, &barcodeCandidates, &media, &e.LocalArtwork, &artworkKey, &descriptions, &e.ExternalID, &e.ExternalGroupID, &e.ReleaseGroupMatchID,
			&e.MatchOperationID, &e.GroupExternalID, &e.GroupChangeSource, &e.YearUncertain); err != nil {
			return nil, err
		}
		var fields struct {
			Title, Label, Barcode, Edition, Country string
			AlbumArtist                             string `json:"album_artist"`
			MediaType                               string `json:"media_type"`
			CatalogNumber                           string `json:"catalog_number"`
			Genre                                   []string
			Year                                    int
		}
		var sources map[string]string
		for _, column := range []struct {
			raw    []byte
			target any
		}{{descriptions, &e.Description}, {modelVersionClues, &e.ModelVersionClues}, {aliases, &e.LocalAliases}, {replaceable, &e.PathCorrections}, {values, &fields}, {scanInputs, &e.FieldInputs}, {corrected, &e.Corrected}, {automatic, &e.Automatic}, {decisions, &sources}, {media, &e.Media}, {versionTerms, &e.ScanVersionTerms}} {
			if err := json.Unmarshal(column.raw, column.target); err != nil {
				return nil, err
			}
		}
		e.Title, e.AlbumArtist, e.Year, e.Genres = fields.Title, fields.AlbumArtist, fields.Year, fields.Genre
		e.MediaType, e.Country = fields.MediaType, fields.Country
		if e.Automatic["title"] {
			e.LocalTitle, e.AutomaticTitle = e.Title, e.Title
		}
		if e.Automatic["album_artist"] {
			e.LocalArtist, e.AutomaticAlbumArtist = e.AlbumArtist, e.AlbumArtist
		}
		for _, marks := range []map[string]bool{e.Corrected, e.Automatic} {
			if marks["album_types"] {
				marks["album_type"] = true
			}
		}
		e.Classical = metadata.HasClassicalGenre(e.Genres)
		e.Barcode, e.CatalogNumber, e.Label, e.Edition = fields.Barcode, fields.CatalogNumber, fields.Label, fields.Edition
		if metadata.MissingLabelValue(e.CatalogNumber) {
			e.CatalogNumber = ""
		}
		if metadata.MissingLabelValue(e.Label) {
			e.Label = ""
		}
		e.FieldSources, e.RawCatalogNumber = sources, fields.CatalogNumber
		e.Authenticity = make(map[string]metadata.Authenticity)
		for name, value := range map[string]string{"title": e.Title, "artist": e.Artist, "album_artist": e.AlbumArtist,
			"label": e.Label, "barcode": e.Barcode, "catalog_number": e.CatalogNumber, "media_type": e.MediaType,
			"year": positiveNumber(e.Year), "edition": e.Edition, "genre": strings.Join(e.Genres, " ")} {
			field := name
			if name == "title" {
				field = "release_title"
			}
			source := sources[name]
			if e.Automatic[name] {
				source = "automatic"
			}
			e.Authenticity[name] = metadata.FieldAuthenticity(field, value, source, false, e.Corrected[name])
		}
		if e.Corrected["album_artist"] || e.Automatic["album_artist"] {
			e.Artist = e.AlbumArtist
			e.Authenticity["artist"] = e.Authenticity["album_artist"]
		}
		e.TitlePlaceholder = e.Authenticity["title"] == metadata.Placeholder
		e.ArtistPlaceholder = e.SelectedArtistAuth() == metadata.Placeholder
		e.EffectiveTitleAuth, e.EffectiveArtistAuth, e.EffectiveYear = e.Authenticity["title"], e.SelectedArtistAuth(), e.Year
		for _, field := range []string{"catalog_number", "barcode"} {
			if e.Automatic[field] {
				e.Authenticity[field] = metadata.Real
				e.FieldSources[field] = "model_correction"
			}
		}
		e.setCurationBarcodes(fields.Barcode, sources["catalog_number"] == "cue_sheet" && !e.Corrected["catalog_number"])
		for _, barcode := range e.Barcodes {
			auth := e.Authenticity["catalog_number"]
			if barcode == strings.TrimSpace(fields.Barcode) {
				direct := e.Authenticity["barcode"]
				if !e.CatalogNumberIsMCN || barcode != strings.TrimSpace(e.RawCatalogNumber) || direct == metadata.Real || auth == metadata.Placeholder {
					auth = direct
				}
			}
			e.BarcodeAuthenticity = append(e.BarcodeAuthenticity, auth)
		}
		if !e.Corrected["barcode"] && !e.Automatic["barcode"] {
			var candidates []string
			if err := json.Unmarshal(barcodeCandidates, &candidates); err != nil {
				return nil, err
			}
			for _, barcode := range candidates {
				if usableBarcode(barcode) && !slices.Contains(e.Barcodes, barcode) {
					e.Barcodes = append(e.Barcodes, barcode)
					e.BarcodeAuthenticity = append(e.BarcodeAuthenticity, metadata.FieldAuthenticity("barcode", barcode, sources["barcode"], false, false))
				}
			}
		}
		e.ExternalArtwork = artworkKey.Valid
		if artworkKey.Valid && len(artworkExists) != 0 && artworkExists[0] != nil {
			e.ArtworkFile = artworkExists[0](artworkKey.String)
		}
		result[e.ID] = e
	}
	return result, rows.Err()
}

func positiveNumber(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func (e CurationEvidence) SelectedArtistAuth() metadata.Authenticity {
	if e.AlbumArtist != "" {
		return e.Authenticity["album_artist"]
	}
	return e.Authenticity["artist"]
}

// 条码只按数字比较。不含非零数字的写法（None、N/A、无、-、全 0）当作没有条码。
func usableBarcode(raw string) bool {
	return strings.ContainsFunc(raw, func(r rune) bool { return r >= '1' && r <= '9' })
}

func (e *CurationEvidence) setCurationBarcodes(barcode string, fromCue bool) {
	barcode = strings.TrimSpace(barcode)
	if usableBarcode(barcode) {
		e.Barcodes = append(e.Barcodes, barcode)
	}
	number := strings.TrimSpace(e.CatalogNumber)
	if number == "" || (!fromCue && len(number) != 12 && len(number) != 13) || strings.Trim(number, "0123456789") != "" {
		return
	}
	e.CatalogNumberIsMCN = true
	e.CatalogNumber = ""
	if usableBarcode(number) && number != barcode {
		e.Barcodes = append(e.Barcodes, number)
	}
}

var curationTrackSQL = `SELECT m.release_id::text,t.id::text,t.title,t.artist,coalesce(local.fields->>'title',''),coalesce(local.fields->>'artist',''),
 lyrics_names.title,lyrics_names.artist,
 COALESCE((SELECT raw_value FROM artist_tag_evidence WHERE track_id=t.id AND role='track_artist'
    ORDER BY occurrence_index,tag_key COLLATE "C" LIMIT 1),''),
 COALESCE((SELECT jsonb_object_agg(field_name,jsonb_build_object('source',source_kind,'inferred',inferred,'value',value))
    FROM track_observations WHERE track_id=t.id AND field_name IS NOT NULL
    AND ($2 OR field_name IN ('title','artist','track_number','disc_number'))),'{}'::jsonb),
 coalesce(local.layers->>'title'='manual',false),coalesce(local.layers->>'artist'='manual',false),
 coalesce(local.layers->>'title'='model',false),coalesce(local.layers->>'artist'='model',false),
 coalesce((local.fields->>'disc_number')::integer,0),t.disc_number,
 CASE WHEN pg_input_is_valid(local.fields->>'track_number','integer') THEN (local.fields->>'track_number')::integer ELSE 0 END,
 coalesce(local.fields->'works'->0->>'title',''),
 EXISTS(SELECT FROM track_identifiers WHERE track_id=t.id AND kind IN ('mb_work','acoustid') AND value<>''),
 COALESCE(round((CASE WHEN local.layers->>'duration_ms'='scan' AND dd.duration_seconds>0 AND dd.duration_seconds<'Infinity'::float8
     THEN dd.duration_seconds ELSE (local.fields->>'duration_ms')::float8/1000 END)::numeric),0)::bigint,
 COALESCE(t.cue_parent_relative_path,t.relative_path,''),
 t.source_kind,t.source_root_id::text,COALESCE(t.cue_sheet_path,''),COALESCE(t.cue_parent_relative_path,''),CASE WHEN local.layers->>'isrc'='scan' THEN coalesce(t.cue_isrc,'') ELSE '' END,
 t.cue_index_frames,t.cue_end_frames,local.fields->>'lyrics',el.track_id IS NOT NULL,COALESCE(tl.external_id,''),
 CASE WHEN local.layers->>'isrc' IN ('manual','model') THEN jsonb_strip_nulls(jsonb_build_object('isrc',local.fields->'isrc'))
 ELSE '{}'::jsonb END ||
 COALESCE((SELECT jsonb_object_agg(tags.kind,tags.ids) FROM (
     SELECT kind,jsonb_agg(value ORDER BY ordinal,value) AS ids FROM track_identifiers
     WHERE track_id=t.id AND (kind IN ('mb_release','mb_release_group','mb_recording','mb_track','mb_artist','mb_album_artist','mb_disc')
              OR kind='isrc' AND local.layers->>'isrc'='scan')
     GROUP BY kind) tags),'{}'::jsonb),coalesce(t.scan_tags->'comments','[]'::jsonb),
 (SELECT jsonb_object_agg(key,ids) FROM (
     SELECT key,jsonb_agg(value ORDER BY ordinal,value) ids FROM track_file_ids WHERE track_id=t.id GROUP BY key
 ) file_ids)
 FROM media m JOIN tracks t ON t.medium_id=m.id AND t.source_status='present'
 CROSS JOIN LATERAL (
     SELECT jsonb_object_agg(f.field,f.value) AS fields,jsonb_object_agg(f.field,f.layer) AS layers
     FROM (` + localFirstSQL("track_id=t.id AND (field IN ('title','artist','disc_number','track_number','works','duration_ms','isrc') OR ($2 AND field='lyrics'))") + `) f
 ) local
 CROSS JOIN LATERAL (
     SELECT max(coalesce(value #>> '{}','')) FILTER (WHERE field='title') AS title,
            max(coalesce(value #>> '{}','')) FILTER (WHERE field='artist') AS artist
     FROM catalog_field_layers WHERE track_id=t.id AND shown AND field IN ('title','artist')
       AND layer IN ('external','program')
 ) lyrics_names
 LEFT JOIN track_scanned_durations dd ON dd.track_id=t.id
 LEFT JOIN track_external_lyrics el ON el.track_id=t.id
 LEFT JOIN external_links tl ON tl.source='musicbrainz' AND tl.object_type='track' AND tl.object_id=t.id
 WHERE m.release_id=ANY($1::uuid[])`

const curationTrackOrder = ` ORDER BY m.release_id,m.position,COALESCE(t.sort_position,t.position),t.id`

func loadCurationTracks(ctx context.Context, q Queryer, ids []string, result map[string]CurationEvidence, withDetails bool) error {
	return loadCurationTrackRows(ctx, q, ids, result, withDetails, "")
}

func loadCurationTrackRows(ctx context.Context, q Queryer, ids []string, result map[string]CurationEvidence, withDetails bool, track string) error {
	query := curationTrackSQL
	args := []any{ids, withDetails}
	if track != "" {
		query += " AND t.id=$3::uuid"
		args = append(args, track)
	}
	rows, err := q.QueryContext(ctx, query+curationTrackOrder, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t CurationTrack
		var releaseID string
		var lyrics sql.NullString
		var identifiers, observations, comments, fileIDs []byte
		if err := rows.Scan(&releaseID, &t.ID, &t.ScanTitle, &t.ScanArtist, &t.Title, &t.Artist, &t.lyricsTitle, &t.lyricsArtist, &t.FirstArtistCredit,
			&observations, &t.TitleCorrected, &t.ArtistCorrected, &t.TitleAutomatic, &t.ArtistAutomatic, &t.Disc, &t.DiscNumber, &t.Position, &t.WorkTitle,
			&t.OtherIdentifier, &t.DurationSeconds, &t.RelativePath, &t.SourceKind, &t.SourceRootID, &t.CueSheetPath, &t.ParentFile, &t.CueISRC,
			&t.CueIndexFrames, &t.CueEndFrames, &lyrics, &t.ExternalLyrics, &t.ExternalID, &identifiers, &comments, &fileIDs); err != nil {
			return err
		}
		if fileIDs != nil {
			if err := json.Unmarshal(fileIDs, &t.FileIDs); err != nil {
				return err
			}
		}
		t.EffectiveTitle, t.EffectiveArtist = t.Title, t.Artist
		if t.TitleAutomatic {
			t.LocalTitle = t.Title
		}
		if t.ArtistAutomatic {
			t.LocalArtist = t.Artist
		}
		if err := json.Unmarshal(comments, &t.Comments); err != nil {
			return err
		}
		var observed map[string]struct {
			CurationObservation
			Value string
		}
		if err := json.Unmarshal(observations, &observed); err != nil {
			return err
		}
		t.TitleObservation = observed["title"].CurationObservation
		t.ArtistObservation = observed["artist"].CurationObservation
		if t.ArtistObservation.Source == "garbled" {
			t.FirstArtistCredit = ""
		}
		t.PositionObservation = observed["track_number"].CurationObservation
		auth := func(name, value string, corrected bool) metadata.Authenticity {
			o := observed[name]
			return metadata.FieldAuthenticity(name, value, o.Source, o.Inferred, corrected)
		}
		t.Authenticity = make(map[string]metadata.Authenticity, len(observed)+3)
		for name, o := range observed {
			t.Authenticity[name] = auth(name, o.Value, false)
			if withDetails && t.Authenticity[name] == metadata.Real && o.Value != "" {
				if t.LocalTags == nil {
					t.LocalTags = make(map[string]string)
				}
				t.LocalTags[name] = o.Value
			}
		}
		t.Authenticity["title"] = auth("title", t.Title, t.TitleCorrected)
		t.Authenticity["artist"] = auth("artist", t.Artist, t.ArtistCorrected)
		if t.TitleAutomatic {
			t.Authenticity["title"] = metadata.FieldAuthenticity("title", t.Title, "automatic", false, false)
		}
		if t.ArtistAutomatic {
			t.Authenticity["artist"] = metadata.FieldAuthenticity("artist", t.Artist, "automatic", false, false)
		}
		// 旧扫描没有逐字段观察时，仍可用原始的真标签作为本地文字依据。
		if withDetails {
			for name, value := range map[string]string{"title": t.ScanTitle, "artist": t.ScanArtist} {
				if auth(name, value, false) == metadata.Real && !(name == "title" && t.TitleCorrected || name == "artist" && t.ArtistCorrected) {
					if t.LocalTags == nil {
						t.LocalTags = map[string]string{}
					}
					t.LocalTags[name] = value
				}
			}
		}
		t.Authenticity["position"] = auth("track_number", positiveNumber(t.Position), false)
		// 碟位默认从 1 开始，只有逐字段观察才能证明文件提供过碟号。
		t.Authenticity["disc"] = auth("disc_number", observed["disc_number"].Value, false)
		t.Authenticity["duration_seconds"] = metadata.FieldAuthenticity("duration", positiveNumber(t.DurationSeconds), "", false, false)
		t.TitlePlaceholder = t.Authenticity["title"] == metadata.Placeholder
		t.ArtistPlaceholder = t.Authenticity["artist"] == metadata.Placeholder
		t.TitleInferred = t.Authenticity["title"] == metadata.Inferred
		t.PositionInferred = t.Authenticity["position"] != metadata.Real || t.Authenticity["disc"] == metadata.Inferred
		t.EffectiveTitleAuth, t.EffectiveArtistAuth = t.Authenticity["title"], t.Authenticity["artist"]
		if err := json.Unmarshal(identifiers, &t.Identifiers); err != nil {
			return err
		}
		for kind := range t.Identifiers {
			t.Authenticity[kind] = metadata.Real
		}
		if t.CueISRC != "" {
			t.Authenticity["cue_isrc"] = metadata.Real
		}
		if lyrics.Valid {
			_, t.LocalLyrics = ParseLyrics(lyrics.String)
		}
		if e, visible := result[releaseID]; visible {
			for name, o := range observed {
				if o.Source != "garbled" || strings.HasPrefix(name, "legacy_bytes_") {
					continue
				}
				raw, err := base64.StdEncoding.DecodeString(observed["legacy_bytes_"+name].Value)
				if err != nil {
					return err
				}
				e.collectLegacyField(&t, name, o.Value, metadata.LegacyDecodings(raw))
			}
			e.Classical = e.Classical || t.WorkTitle != ""
			e.Tracks = append(e.Tracks, t)
			result[releaseID] = e
		}
	}
	return rows.Err()
}

func loadCurationSuppressions(ctx context.Context, q Queryer, ids []string, result map[string]CurationEvidence) error {
	rows, err := q.QueryContext(ctx, `WITH targets AS (
	    SELECT id AS release_id,'release' AS kind,id AS target FROM releases WHERE id=ANY($1::uuid[])
	    UNION ALL SELECT id,'release_group_match',id FROM releases WHERE id=ANY($1::uuid[])
 UNION ALL SELECT id,'release_group',group_id FROM releases WHERE id=ANY($1::uuid[])
	    UNION ALL SELECT m.release_id,'track',t.id FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=ANY($1::uuid[])
	) SELECT t.release_id::text,s.target_type,s.target_id::text,s.subject,s.value_hash
	FROM targets t JOIN curation_suppressions s ON s.target_type=t.kind AND s.target_id=t.target
	ORDER BY t.release_id,s.target_type,s.target_id,s.subject,s.value_hash`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var s CurationSuppression
		if err := rows.Scan(&id, &s.TargetType, &s.TargetID, &s.Subject, &s.ValueHash); err != nil {
			return err
		}
		if e, visible := result[id]; visible {
			e.Suppressions = append(e.Suppressions, s)
			result[id] = e
		}
	}
	return rows.Err()
}

func VisibleCurationGroups(ctx context.Context, q Queryer, groupIDs []string) ([]string, error) {
	if len(groupIDs) == 0 {
		return nil, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT DISTINCT releases.group_id FROM releases
	WHERE releases.group_id=ANY($1::uuid[]) AND `+releasesql.ReleaseVisiblePredicate+` ORDER BY releases.group_id`, groupIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var groups []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		groups = append(groups, id)
	}
	return groups, rows.Err()
}

// CurationGroupMembersAgree 核对同组其他可见且已匹配的成员，包括缺少外部专辑证据的旧对应。
func CurationGroupMembersAgree(ctx context.Context, q Queryer, groupID, exceptRelease, externalGroupID string) (bool, error) {
	var agree bool
	err := q.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM releases `+curationReleaseLinkJoin+`
	 WHERE releases.group_id=$1::uuid AND releases.id<>$2::uuid AND ((rl.object_id IS NOT NULL AND rg.external_group_id IS DISTINCT FROM $3::text) OR (gm.object_id IS NOT NULL AND gm.external_id<>$3::text)) AND `+releasesql.ReleaseVisiblePredicate+`)`, groupID, exceptRelease, externalGroupID).Scan(&agree)
	return agree, err
}

func (e CurationEvidence) isCompilation() bool {
	hasAlbumArtist := e.AlbumArtist != "" && e.Authenticity["album_artist"] != metadata.Placeholder
	if metadata.IsCompilationPlaceholder(e.AlbumArtist) || (!hasAlbumArtist && (e.FieldSources["artist"] == "compilation" || metadata.IsCompilationPlaceholder(e.Artist))) {
		return true
	}
	if hasAlbumArtist || len(e.Tracks) < 2 {
		return false
	}
	seen := make(map[string]bool, len(e.Tracks))
	for _, t := range e.Tracks {
		name := textnorm.Text(t.Artist)
		if t.ArtistPlaceholder || name == "" || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

// 只使用当前原署名中的唯一艺人，家族内互相矛盾的编号不能用作检索条件。
func loadMatchArtistIDs(ctx context.Context, q Queryer, ids []string, result map[string]CurationEvidence) error {
	if err := NewStore(q).requireArtistsReady(ctx); err != nil {
		if errors.Is(err, ErrArtistCatalogPreparing) {
			return nil
		}
		return err
	}
	rows, err := q.QueryContext(ctx, `WITH `+localArtistCreditsCTE+`, credits AS (
 SELECT c.owner_release_id AS release_id,c.role,c.artist_id FROM routed c
 WHERE c.track_id IS NULL AND c.role IN ('release_artist','album_artist')
 OR c.role='track_artist' AND EXISTS (SELECT FROM tracks t JOIN releases r ON r.id=c.owner_release_id
 WHERE t.id=c.track_id AND t.source_status='present' AND r.candidate_kind='loose_unknown')
 ), single_credit AS (SELECT release_id,role,min(artist_id::text)::uuid AS artist_id
 FROM credits GROUP BY release_id,role HAVING count(*)=1), `+ArtistMediaFamilyForIDsCTE("SELECT artist_id FROM single_credit")+`
 SELECT c.release_id::text,c.role,min(l.external_id) FROM single_credit c
 JOIN artist_media_family m ON m.canonical_id=c.artist_id
 JOIN external_links l ON l.object_type='artist' AND l.source='musicbrainz' AND l.object_id=m.artist_id AND l.operation_id IS NOT NULL
 GROUP BY c.release_id,c.role HAVING count(DISTINCT l.external_id)=1`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, role, mbid string
		if err := rows.Scan(&id, &role, &mbid); err != nil {
			return err
		}
		e, ok := result[id]
		if !ok {
			continue
		}
		selected := "release_artist"
		if e.CandidateKind == "loose_unknown" {
			selected = "track_artist"
		} else if e.AlbumArtist != "" {
			selected = "album_artist"
		}
		if role == selected {
			e.ArtistMBID = mbid
			result[id] = e
		}
	}
	return rows.Err()
}

// 同字段可有多个来源，按原操作分开作废，保证撤销能独立恢复它们。
func loadStaleFields(ctx context.Context, q Queryer, ids []string, result map[string]CurationEvidence) error {
	rows, err := q.QueryContext(ctx, `SELECT f.release_id,coalesce(f.track_id::text,''),
 jsonb_object_agg(CASE f.field WHEN 'album_types' THEN 'album_type' ELSE f.field END,f.operation_id)
 FROM catalog_field_layers f
 JOIN LATERAL (
   SELECT v.layer,v.evidence,v.scan_basis FROM catalog_layer_values v WHERE v.release_id=f.release_id
   AND v.track_id IS NOT DISTINCT FROM f.track_id AND v.field=f.field AND v.source=f.source
   AND v.operation_id=f.operation_id AND v.layer=f.layer AND v.valid_context @> '{"stored":true}'
   OFFSET 0
 ) owned ON true
 LEFT JOIN LATERAL (
   SELECT v.scan_basis FROM catalog_layer_values v WHERE v.release_id=f.release_id
   AND v.track_id IS NOT DISTINCT FROM f.track_id AND v.field=f.field AND v.layer='scan'
   OFFSET 0
 ) scan ON true
 WHERE f.release_id=ANY($1::uuid[]) AND NOT f.valid AND f.layer IN ('model','external')
 AND NOT (owned.layer='external' AND coalesce(owned.evidence ? 'snapshot_id',false))
 AND owned.scan_basis<>coalesce(scan.scan_basis,'null'::jsonb) AND (f.track_id IS NULL OR EXISTS
 (SELECT FROM tracks t WHERE t.id=f.track_id AND t.source_status='present'))
 GROUP BY f.release_id,f.track_id,f.operation_id ORDER BY f.release_id,f.track_id,f.operation_id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var candidate StaleAutoFields
		var raw []byte
		if err = rows.Scan(&id, &candidate.TrackID, &raw); err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &candidate.Owners); err != nil {
			return err
		}
		if e, ok := result[id]; ok {
			e.StaleAuto = append(e.StaleAuto, candidate)
			result[id] = e
		}
	}
	return rows.Err()
}
