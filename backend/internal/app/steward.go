package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"time"

	"github.com/qlqq/roomusic/backend/internal/backup"
	backuptools "github.com/qlqq/roomusic/backend/internal/backup/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	governancetools "github.com/qlqq/roomusic/backend/internal/catalog/governance/stewardtools"
	catalogtools "github.com/qlqq/roomusic/backend/internal/catalog/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	curationtools "github.com/qlqq/roomusic/backend/internal/curation/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/devices"
	"github.com/qlqq/roomusic/backend/internal/dspsettings"
	dsptools "github.com/qlqq/roomusic/backend/internal/dspsettings/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/identity"
	identitytools "github.com/qlqq/roomusic/backend/internal/identity/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/library"
	librarytools "github.com/qlqq/roomusic/backend/internal/library/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/listening"
	listeningtools "github.com/qlqq/roomusic/backend/internal/listening/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/operations"
	operationtools "github.com/qlqq/roomusic/backend/internal/operations/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/personal"
	personaltools "github.com/qlqq/roomusic/backend/internal/personal/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	diagnostictools "github.com/qlqq/roomusic/backend/internal/platform/diagnostics/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/secret"
	"github.com/qlqq/roomusic/backend/internal/playback"
	playbacktools "github.com/qlqq/roomusic/backend/internal/playback/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/coverartarchive"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	stewardmcp "github.com/qlqq/roomusic/backend/internal/steward/mcp"
	"github.com/qlqq/roomusic/backend/internal/steward/memory"
	"github.com/qlqq/roomusic/backend/internal/steward/reports"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/skills"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
	"github.com/qlqq/roomusic/backend/internal/steward/web"
	"github.com/qlqq/roomusic/backend/internal/zones"
	zonestools "github.com/qlqq/roomusic/backend/internal/zones/stewardtools"
)

type stewardConfig struct {
	reports        *reports.Service
	artwork        governancetools.ArtworkStore
	devices        *devices.Service
	forgetPassword func(string)
	tavilyEndpoint string
	mockHost       sources.MockHost
	writer         *curation.Writer
	sources        *curation.Sources
	matcher        *program.ModelMatcher
	music          *musicbrainz.Client
	covers         *coverartarchive.Client
	diagnostics    *diagnostics.Service
	backups        *backup.Service
	reservedPaths  []string
	audio          *playback.Service
	progress       playback.AnalysisProgressProvider
	dsp            *dspsettings.Service
}

func newInstanceSecrets(dataDirectory string) *secret.Store {
	return secret.New(filepath.Join(dataDirectory, "steward", "instance.key"))
}

// registerSteward 在接受请求前恢复会话状态；失败时记录日志并让管家接口返回 503。
func registerSteward(lifecycle context.Context, mux *http.ServeMux, database *sql.DB, guard *identity.Guard, secrets *secret.Store, logger *slog.Logger, scans *library.Service, kinds []operations.Kind, playback *zones.Service, history *listening.Service, personalLibrary *personal.Service, configurations ...stewardConfig) (*runtime.Supervisor, model.Launcher) {
	store := runtime.NewStore(database).WithOperationLookup(func(ctx context.Context, tx *sql.Tx, userID, key string) (runtime.RecordedOperation, error) {
		result, err := operations.LookupResult(ctx, tx, userID, key)
		if errors.Is(err, operations.ErrNotFound) {
			return runtime.RecordedOperation{}, nil
		}
		return runtime.RecordedOperation{ID: result.OperationID, Output: result.Response}, err
	})
	var configuration stewardConfig
	if len(configurations) > 0 {
		configuration = configurations[0]
	}
	if database != nil {
		ctx, cancel := context.WithTimeout(lifecycle, 10*time.Second)
		count, err := store.ResetRunningConversations(ctx)
		if err == nil && configuration.reports != nil {
			err = configuration.reports.Finish(ctx, "")
		}
		cancel()
		if err != nil {
			logger.Error("管家会话状态恢复失败", "event", "steward.recovery.failed", "message", "管家会话状态恢复失败", "module", "steward")
			unavailable := func(w http.ResponseWriter, r *http.Request) {
				httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法恢复管家会话状态。", "Couldn't restore the Steward conversation state."))
			}
			for _, prefix := range []string{"/api/v1/me/steward", "/api/v1/admin/steward"} {
				mux.HandleFunc(prefix, unavailable)
				mux.HandleFunc(prefix+"/", unavailable)
			}
			mux.HandleFunc("GET /api/v1/admin/curation/conversations", unavailable)
			mux.HandleFunc("/api/v1/mcp", unavailable)
			return nil, nil
		}
		logger.Info("管家会话状态已恢复", "event", "steward.recovery.completed", "message", "管家会话状态已恢复", "module", "steward", "conversations", count)
	}
	webService := web.New(store, secrets, func(ctx context.Context, user identity.User) (*http.Client, error) {
		return stewardapi.OutboundClient(ctx, user, store)
	}, logger)
	memories := memory.NewStore(database)
	registry := tool.NewRegistry()
	backgroundRegistry := tool.NewRegistry()
	diagnosisRegistry := tool.NewRegistry()
	var supervisor *runtime.Supervisor
	reads := governance.NewStore(database)
	definitions := catalogtools.StewardTools(catalog.NewStore(database), reads)
	definitions = append(definitions, governancetools.StewardToolsWithArtwork(database, artistResolutionAdapter{}, configuration.artwork)...)
	definitions = append(definitions, operationtools.RevertTools(database, kinds...)...)
	definitions = append(definitions, librarytools.StewardTools(scans)...)
	definitions = append(definitions, librarytools.BrowseTools(scans)...)
	definitions = append(definitions, skills.Tool(), runtime.AskUserTool())
	if len(configurations) > 0 {
		if configuration.matcher != nil {
			definitions = append(definitions, curationtools.MatchReleaseExternal(configuration.matcher))
		}
		if configuration.writer != nil {
			definitions = append(definitions, curationtools.RegroupLocalFiles(configuration.writer))
		}
		if configuration.tavilyEndpoint != "" {
			webService.WithTavily(configuration.tavilyEndpoint, configuration.mockHost)
		}
		if configuration.covers != nil {
			webService.WithCovers(configuration.covers)
		}
		if configuration.music != nil {
			webService.WithMusic(configuration.music)
			if configuration.sources != nil {
				webService.WithReleaseSnapshots(configuration.sources.VisitMusicBrainzReleaseSnapshots)
			}
		}
		if configuration.reports != nil {
			definitions = append(definitions, configuration.reports.Tools()...)
		}
		definitions = append(definitions, librarytools.ConfigTools(scans, configuration.reservedPaths, logger)...)
		definitions = append(definitions, diagnostictools.StewardTools(configuration.diagnostics)...)
		definitions = append(definitions, diagnostictools.InstanceTools(configuration.diagnostics)...)
		definitions = append(definitions, backuptools.StewardTools(configuration.backups, database, logger)...)
		definitions = append(definitions, identitytools.StewardTools(database, logger, func(userID string) { supervisor.CancelUser(userID) }, configuration.forgetPassword)...)
		definitions = append(definitions, playbacktools.StewardTools(configuration.audio, catalog.NewStore(database), configuration.progress)...)
		definitions = append(definitions, zonestools.SettingsTools(playback, logger)...)
		definitions = append(definitions, dsptools.StewardTools(configuration.dsp, playback, logger)...)
	}
	names := stewardPreviewNames{db: database, devices: configuration.devices, backups: configuration.backups}
	definitions = append(definitions, apitools.Definitions(mux, logger, catalogtools.NameAdoptionPreview(catalog.NewStore(database)), names)...)
	definitions = append(definitions, operationtools.StewardTools(database, kinds...)...)
	definitions = append(definitions, zonestools.StewardTools(playback, catalog.NewStore(database))...)
	definitions = append(definitions, listeningtools.StewardTools(history)...)
	definitions = append(definitions, personaltools.StewardTools(personalLibrary)...)
	definitions = append(definitions, webService.StewardTools()...)
	definitions = append(definitions, memories.StewardTools()...)
	register := func(registry *tool.Registry, definition tool.Definition) {
		definition = withBackgroundPolicy(definition, configuration)
		definition = withCurrentStewardUser(definition, guard, store)
		if definition.Scope == tool.ScopeShared {
			handler := definition.Handler
			definition.Handler = func(ctx context.Context, caller tool.Caller, input json.RawMessage) (json.RawMessage, error) {
				ctx = operations.WithEntryOrigin(ctx, operations.Origin{Source: caller.Source, ConversationID: caller.ConversationID, Mode: caller.Mode, PlanID: caller.PlanID, TokenID: caller.TokenID})
				if caller.ReviewID != "" {
					ctx = operations.WithReviewOrigin(ctx, caller.ReviewID, caller.ReviewDecision)
				}
				return handler(ctx, caller, input)
			}
		}
		if err := registry.Register(definition); err != nil {
			// 工具合同是编译期装配；重复名称或非法 schema 属于程序错误。
			panic(err)
		}
	}
	for _, d := range definitions {
		if governanceTool := catalogtools.ReviewGovernanceTool(d.Name); governanceTool != "" {
			name, preview := d.Name, d.Preview
			d.Preview = func(ctx context.Context, caller tool.Caller, raw json.RawMessage) (tool.Preview, error) {
				if !caller.ReviewPreview {
					return preview(ctx, caller, raw)
				}
				input, err := catalogtools.ReviewAPIInput(ctx, reads, name, raw)
				if err != nil {
					return tool.Preview{}, err
				}
				return registry.PreviewCall(ctx, caller, governanceTool, input)
			}
		}
		register(registry, d)
		if diagnosisTool(d.Name) {
			register(diagnosisRegistry, d)
		}
		if d.Name == "web_search" || d.Name == "fetch_page" {
			register(backgroundRegistry, d)
		}
	}
	if configuration.writer != nil {
		for _, d := range curationtools.StewardTools(configuration.writer, configuration.matcher, configuration.mockHost) {
			register(backgroundRegistry, d)
		}
	}
	evidence := func(ctx context.Context, caller tool.Caller, item runtime.PlanItem) (runtime.ReviewEvidenceFacts, error) {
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
	runner := runtime.NewRunner(store, registry, logger).WithMemories(memories).WithReviewEvidence(evidence)
	background := runtime.NewRunner(store, backgroundRegistry, logger)
	supervisor = runtime.NewSupervisor(lifecycle, curationRunners{runner, background, runtime.NewRunner(store, diagnosisRegistry, logger)}, logger)
	tokens := token.NewStore(database, guard)
	mux.Handle("/api/v1/mcp", stewardmcp.New(guard, tokens, store, registry, logger))
	api := stewardapi.New(guard, store, secrets, runner, logger).WithCurationRunner(background).WithSupervisor(supervisor).WithMemories(memories).WithWeb(webService).WithTokens(tokens).WithCredentialCheck(func(r *http.Request, user identity.User) (bool, error) {
		cookie, err := r.Cookie(identity.SessionCookieName)
		if err != nil || cookie.Value == "" {
			return false, nil
		}
		// 现有 Guard 会丢弃查询错误分类；长流复查保留错误，以便数据库暂时不可用时下次再查。
		var valid bool
		err = database.QueryRowContext(r.Context(), `SELECT EXISTS (
 SELECT 1 FROM sessions s JOIN users u ON u.id=s.user_id
 WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND s.expires_at > NOW()
 AND u.disabled_at IS NULL AND u.id=$2::uuid AND u.role=$3)`, identity.HashSessionToken(cookie.Value), user.ID, user.Role).Scan(&valid)
		return valid, err
	})
	api.WithReferenceResolver(stewardReferenceResolver{
		catalog: catalog.NewStore(database), personal: personalLibrary, sources: curation.NewSources(database),
	})
	api.WithReports(configuration.reports, diagnosisPrompt)
	api.Register(mux)
	return supervisor, backgroundLauncher{runner: background, api: api, store: store, sources: configuration.sources, web: webService}
}

// withCurrentStewardUser 在预览及实际调用前重读身份，覆盖长对话、确认后执行与 MCP。
// 注册表先做入口快照检查，此处再按最新角色检查并把新身份传给业务工具。
func withCurrentStewardUser(definition tool.Definition, guard *identity.Guard, store *runtime.Store) tool.Definition {
	refresh := func(ctx context.Context, caller tool.Caller) (tool.Caller, error) {
		user, err := guard.EnabledUser(ctx, caller.User.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return caller, &tool.Error{Code: tool.CodePermissionDenied, Message: "成员已停用或不存在"}
		}
		if err != nil {
			if ctx.Err() != nil {
				return caller, ctx.Err()
			}
			return caller, &tool.Error{Code: "database_unavailable", Message: "暂时无法核对成员身份"}
		}
		caller.User = user
		if !definition.MinRole.Allows(user) {
			return caller, definition.RoleDeniedError()
		}
		if user.Role != "admin" {
			enabled, err := store.GetMembersEnabled(ctx)
			if err != nil {
				return caller, &tool.Error{Code: "database_unavailable", Message: "暂时无法核对管家权限"}
			}
			if !enabled {
				return caller, &tool.Error{Code: tool.CodePermissionDenied, Message: "成员管家功能已关闭"}
			}
		}
		if definition.Available != nil && !definition.Available(ctx, caller) {
			return caller, &tool.Error{Code: tool.CodePermissionDenied, Message: "此工具当前不可用"}
		}
		return caller, nil
	}
	handler := definition.Handler
	definition.Handler = func(ctx context.Context, caller tool.Caller, input json.RawMessage) (json.RawMessage, error) {
		current, err := refresh(ctx, caller)
		if err != nil {
			return nil, err
		}
		return handler(ctx, current, input)
	}
	if preview := definition.Preview; preview != nil {
		definition.Preview = func(ctx context.Context, caller tool.Caller, input json.RawMessage) (tool.Preview, error) {
			current, err := refresh(ctx, caller)
			if err != nil {
				return tool.Preview{}, err
			}
			return preview(ctx, current, input)
		}
	}
	return definition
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
		var in struct {
			ItemID string `json:"item_id"`
			Basis  struct {
				Citations []string `json:"citations"`
			} `json:"basis"`
		}
		if err := json.Unmarshal(item.Input, &in); err != nil {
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
