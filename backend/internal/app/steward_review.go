package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	catalogtools "github.com/qlqq/roomusic/backend/internal/catalog/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func stewardReviewEvidence(database *sql.DB) runtime.ReviewEvidenceReader {
	return func(ctx context.Context, _ tool.Caller, item runtime.PlanItem) (runtime.ReviewEvidenceFacts, error) {
		input, err := reviewTargetInput(ctx, database, item)
		if err != nil {
			return runtime.ReviewEvidenceFacts{}, err
		}
		targets, err := catalogtools.ReadReviewTargets(ctx, catalog.NewStore(database), governance.NewStore(database), input)
		if err != nil {
			return runtime.ReviewEvidenceFacts{}, err
		}
		filters := make([]operations.Target, 0, len(targets))
		for _, target := range targets {
			if target.Type != "track" {
				filters = append(filters, operations.Target{Type: target.Type, ID: target.ID})
			}
		}
		if len(filters) == 0 {
			return runtime.ReviewEvidenceFacts{}, runtime.ErrReviewUnavailable
		}
		// 最近操作限定为公开列表第一页的 20 条；不外发操作正文或操作者。
		page, err := operations.List(ctx, database, operations.ListParams{Targets: filters, Page: 1, PageSize: 20})
		if err != nil {
			return runtime.ReviewEvidenceFacts{}, err
		}
		match := runtime.ReviewsExternalMatch(item.Tool)
		external, err := reviewExternal(ctx, database, targets, match)
		if err != nil {
			return runtime.ReviewEvidenceFacts{}, err
		}
		var identity struct {
			Facts json.RawMessage `json:"artist_identity"`
		}
		if item.Tool == "resolve_artist_identity" {
			if err := json.Unmarshal(input, &identity); err != nil {
				return runtime.ReviewEvidenceFacts{}, err
			}
		}
		var merge json.RawMessage
		if (item.Tool == "merge_releases" || item.Tool == "api_merge_releases") && len(targets) == 2 {
			facts, err := curation.ReadReleaseMergeEvidence(ctx, database, targets[0].ID, targets[1].ID, nil, true)
			if err != nil {
				return runtime.ReviewEvidenceFacts{}, err
			}
			merge, err = json.Marshal(map[string]any{"source": "program_untrusted_external", "data": facts})
			if err != nil {
				return runtime.ReviewEvidenceFacts{}, err
			}
		}
		raw, err := json.Marshal(targets)
		return runtime.ReviewEvidenceFacts{Targets: raw, External: external, ReleaseMerge: merge, ArtistIdentity: identity.Facts, RecentOperationCount: len(page.Items)}, err
	}
}

// reviewTargetInput 将工具的对象标识投影到目录审查读取入口。
func reviewTargetInput(ctx context.Context, db *sql.DB, item runtime.PlanItem) (json.RawMessage, error) {
	if name := catalogtools.ReviewGovernanceTool(item.Tool); name != "" {
		raw, err := catalogtools.ReviewAPIInput(ctx, governance.NewStore(db), item.Tool, item.Input)
		if err != nil {
			return nil, err
		}
		item.Tool, item.Input = name, raw
	}
	switch item.Tool {
	case "api_set_release_artwork", "api_clear_release_artwork", "api_select_match", "api_dismiss_match_conflict", "api_add_artist_alias":
		return catalogtools.ReviewAPIInput(ctx, governance.NewStore(db), item.Tool, item.Input)
	case "merge_releases":
		var in struct {
			ItemID   string `json:"item_id"`
			TargetID string `json:"target_release_id"`
			SourceID string `json:"source_release_id"`
		}
		if err := json.Unmarshal(item.Input, &in); err != nil {
			return nil, err
		}
		if in.ItemID != "" {
			err := db.QueryRowContext(ctx, `SELECT target_id,candidates->0->>'release_id' FROM curation_pending_items WHERE id=$1 AND kind='release_merge'`, in.ItemID).Scan(&in.TargetID, &in.SourceID)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, runtime.ErrReviewUnavailable
			}
			if err != nil {
				return nil, err
			}
		}
		return json.Marshal(map[string]string{"release_id": in.TargetID, "merge_source_release_id": in.SourceID})
	case "resolve_artist_identity", "submit_artist_media":
		return reviewArtistIdentityInput(ctx, db, item.Input)
	case "resolve_release_match", "submit_verification":
		var input struct {
			ItemID string `json:"item_id"`
		}
		if err := json.Unmarshal(item.Input, &input); err != nil {
			return nil, err
		}
		var releaseID string
		var artistID string
		err := db.QueryRowContext(ctx, `SELECT COALESCE(target_id::text,''),COALESCE(artist_id::text,'') FROM curation_pending_items WHERE id=$1::uuid`, input.ItemID).Scan(&releaseID, &artistID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, runtime.ErrReviewUnavailable
		}
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]string{"release_id": releaseID, "artist_id": artistID})
	default:
		if !catalogtools.SupportsReviewEvidence(item.Tool) {
			return nil, runtime.ErrReviewEvidenceUnsupported
		}
		return item.Input, nil
	}
}

func reviewArtistIdentityInput(ctx context.Context, db *sql.DB, input json.RawMessage) (json.RawMessage, error) {
	var in struct {
		ItemID string `json:"item_id"`
		Basis  struct {
			Citations []string `json:"citations"`
		} `json:"basis"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, err
	}
	var artistID string
	var evidence json.RawMessage
	err := db.QueryRowContext(ctx, `SELECT COALESCE(o.redirect_artist_id,p.artist_id)::text,
   jsonb_build_object('names',p.evidence->'names','albums',p.evidence->'albums','tracks',p.evidence->'tracks','gaps',p.evidence->'gaps')
   FROM curation_pending_items p LEFT JOIN artist_overrides o ON o.artist_id=p.artist_id
   WHERE p.id=$1 AND p.kind='artist_identity'`, in.ItemID).Scan(&artistID, &evidence)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, runtime.ErrReviewUnavailable
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"artist_id":       artistID,
		"artist_identity": map[string]any{"source": "program_untrusted_external", "data": evidence, "citations": in.Basis.Citations},
	})
}

type reviewLink struct {
	ObjectType string `json:"object_type"`
	TrackID    string `json:"track_id,omitempty"`
	ExternalID string `json:"external_id"`
	Method     string `json:"method"`
	Confidence string `json:"confidence"`
}

type externalRelease struct {
	ReleaseID string                     `json:"release_id"`
	Links     []reviewLink               `json:"links"`
	Pending   json.RawMessage            `json:"pending"`
	Match     *curation.MatchReviewState `json:"match,omitempty"`
}

type externalArtist struct {
	ArtistID string       `json:"artist_id"`
	Links    []reviewLink `json:"links"`
}

func reviewExternal(ctx context.Context, db *sql.DB, targets []catalogtools.ReviewTarget, match bool) (json.RawMessage, error) {
	data := []externalRelease{}
	var artists []externalArtist
	var artistIDs []string
	artistPositions := map[string]int{}
	var trackID string
	for _, target := range targets {
		if target.Type == "track" {
			trackID = target.ID
			break
		}
	}
	for _, target := range targets {
		switch target.Type {
		case "release":
			release, err := reviewExternalRelease(ctx, db, target.ID, trackID, match)
			if err != nil {
				return nil, err
			}
			data = append(data, release)
		case "artist":
			artistPositions[target.ID] = len(artists)
			artistIDs = append(artistIDs, target.ID)
			artists = append(artists, externalArtist{ArtistID: target.ID, Links: []reviewLink{}})
		}
	}
	if len(artistIDs) != 0 {
		links, err := curation.LinksOf(ctx, db, "artist", artistIDs)
		if err != nil {
			return nil, err
		}
		for _, link := range links {
			artist := &artists[artistPositions[link.ObjectID]]
			artist.Links = append(artist.Links, reviewLink{ObjectType: link.ObjectType, ExternalID: link.ExternalID, Method: link.Method, Confidence: link.Confidence})
		}
	}
	return json.Marshal(struct {
		Source  string            `json:"source"`
		Data    []externalRelease `json:"data"`
		Artists []externalArtist  `json:"artists,omitempty"`
	}{"program_untrusted_external", data, artists})
}

// 外部证据只保留审查所需的对应与候选字段，具体写入记录和程序原始证据留在本地。
func reviewExternalRelease(ctx context.Context, db *sql.DB, id, trackID string, match bool) (externalRelease, error) {
	release := externalRelease{ReleaseID: id, Links: []reviewLink{}}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return release, err
	}
	defer tx.Rollback()
	var groupID string
	var tracks []byte
	err = tx.QueryRowContext(ctx, `SELECT r.group_id::text,ARRAY_TO_JSON(ARRAY(
        SELECT t.id::text FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=r.id ORDER BY t.id))
        FROM releases r WHERE r.id=$1`, id).Scan(&groupID, &tracks)
	if err != nil {
		return release, err
	}
	var trackIDs []string
	if err := json.Unmarshal(tracks, &trackIDs); err != nil {
		return release, err
	}
	for _, group := range []struct {
		kind string
		ids  []string
	}{
		{"release", []string{id}}, {"release_group", []string{groupID}}, {"release_group_match", []string{id}}, {"track", trackIDs},
	} {
		links, err := curation.LinksOf(ctx, tx, group.kind, group.ids)
		if err != nil {
			return release, err
		}
		for _, link := range links {
			entry := reviewLink{ObjectType: link.ObjectType, ExternalID: link.ExternalID, Method: link.Method, Confidence: link.Confidence}
			if link.ObjectType == "track" && link.ObjectID == trackID {
				entry.TrackID = trackID
			}
			release.Links = append(release.Links, entry)
		}
	}
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object(
        'kind',p.kind,'conflicts',p.conflicts,'candidates',(
          SELECT COALESCE(jsonb_agg(jsonb_build_object(
            'external_id',c->'external_id','title',c->'title','artist',c->'artist','date',c->'date',
            'country',c->'country','track_count',c->'track_count','method',c->'method','score',c->'score') || CASE WHEN p.kind='release_merge' THEN jsonb_build_object('release_id',c->'release_id','disc_count',c->'disc_count') ELSE '{}'::jsonb END
            ORDER BY ord),'[]'::jsonb) FROM jsonb_array_elements(p.candidates) WITH ORDINALITY AS candidate(c,ord)
        )) ORDER BY p.kind,p.id),'[]'::jsonb)
        FROM curation_pending_items p WHERE p.target_id=$1 AND p.status<>'resolved'`, id).Scan(&release.Pending)
	if err != nil {
		return release, err
	}
	if match {
		state, err := curation.ReadMatchReviewState(ctx, tx, id)
		if err != nil {
			return release, err
		}
		release.Match = &state
	}
	return release, tx.Commit()
}
