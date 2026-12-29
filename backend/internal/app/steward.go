package app

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	governancetools "github.com/qlqq/roomusic/backend/internal/catalog/governance/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/devices"
	"github.com/qlqq/roomusic/backend/internal/dspsettings"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/library"
	libraryapi "github.com/qlqq/roomusic/backend/internal/library/httpapi"
	"github.com/qlqq/roomusic/backend/internal/listening"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics/clientevents"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/secret"
	"github.com/qlqq/roomusic/backend/internal/playback"
	"github.com/qlqq/roomusic/backend/internal/recommend"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/coverartarchive"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	stewardmcp "github.com/qlqq/roomusic/backend/internal/steward/mcp"
	"github.com/qlqq/roomusic/backend/internal/steward/memory"
	"github.com/qlqq/roomusic/backend/internal/steward/reports"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
	"github.com/qlqq/roomusic/backend/internal/steward/token/bearer"
	"github.com/qlqq/roomusic/backend/internal/steward/web"
	"github.com/qlqq/roomusic/backend/internal/tagwriteback"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

type accessTokens struct {
	store *token.Store
	auth  *bearer.Authenticator
}

func newAccessTokens(db *sql.DB, guard *identity.Guard, logger *slog.Logger) accessTokens {
	store := token.NewStore(db, guard)
	return accessTokens{store: store, auth: bearer.New(guard, store, identity.NewSourceThrottle(nil), logger)}
}

func (tokens accessTokens) Authenticate(w http.ResponseWriter, r *http.Request) (libraryapi.TokenCaller, bool) {
	principal, ok := tokens.auth.Authenticate(w, r)
	if !ok {
		return libraryapi.TokenCaller{}, false
	}
	return libraryapi.TokenCaller{User: principal.User, TokenID: principal.TokenID, TokenName: principal.TokenName,
		CanUpload: principal.Scope == token.ScopeReadWrite || principal.Scope == token.ScopeUpload}, true
}

type stewardConfig struct {
	catalog         *catalog.Store     // 与网页、Subsonic 共用浏览缓存；没有时工具自建
	records         *operations.Reader // 与网页共用操作记录总数；没有时自建
	tags            *tagwriteback.Service
	tagJobs         *tagwriteback.Runner
	recommendations *recommend.Service
	reports         *reports.Service
	artwork         governancetools.ArtworkStore
	devices         *devices.Service
	forgetPassword  func(string)
	tavilyEndpoint  string
	mockHost        sources.MockHost
	writer          *curation.Writer
	sources         *curation.Sources
	matcher         *program.ModelMatcher
	music           *musicbrainz.Client
	covers          *coverartarchive.Client
	diagnostics     *diagnostics.Service
	clientPages     *clientevents.Pages
	backups         *backup.Service
	audio           *playback.Service
	progress        playback.AnalysisProgressProvider
	dsp             *dspsettings.Service
}

// registerSteward 在接受请求前恢复会话状态；失败时记录日志并让管家接口返回 503。
func registerSteward(lifecycle context.Context, mux *http.ServeMux, database *sql.DB, guard *identity.Guard, tokens accessTokens, secrets *secret.Store, logger *slog.Logger, scans *library.Service, kinds []operations.Kind, playback *zones.Service, history *listening.Service, personalLibrary *personal.Service, configuration *stewardConfig) (*runtime.Supervisor, model.Launcher, *diagnosisScheduler) {
	store := runtime.NewStore(database).WithOperationLookup(func(ctx context.Context, tx *sql.Tx, userID, key string) (runtime.RecordedOperation, error) {
		result, err := operations.LookupResult(ctx, tx, userID, key)
		if errors.Is(err, operations.ErrNotFound) {
			return runtime.RecordedOperation{}, nil
		}
		return runtime.RecordedOperation{ID: result.OperationID, Output: result.Response}, err
	})
	if database != nil && !recoverSteward(lifecycle, mux, store, configuration, logger) {
		return nil, nil, nil
	}
	webService := web.New(store, secrets, func(ctx context.Context, user identity.User) (*http.Client, error) {
		return stewardapi.OutboundClient(ctx, user, store)
	}, logger)
	memories := memory.NewStore(database)
	var supervisor *runtime.Supervisor
	services := stewardToolServices{database: database, mux: mux, logger: logger, scans: scans, kinds: kinds,
		zones: playback, history: history, personalLibrary: personalLibrary, webService: webService,
		memories: memories, cancelUser: func(id string) { supervisor.CancelUser(id) },
	}
	if configuration != nil {
		services.records = configuration.records
	}
	if services.records == nil {
		services.records = operations.NewReader(database)
	}
	reads := governance.NewStore(database)
	definitions := services.definitions(configuration, reads)
	if configuration == nil {
		configuration = &stewardConfig{}
	}
	registries := registerStewardTools(definitions, reads, guard, store, *configuration)
	runner := runtime.NewRunner(store, registries.chat, logger).WithMemories(memories).WithReviewEvidence(stewardReviewEvidence(database))
	background := runtime.NewRunner(store, registries.curation, logger)
	supervisor = runtime.NewSupervisor(lifecycle, curationRunners{runner, background, runtime.NewRunner(store, registries.diagnosis, logger)}, logger)
	mux.Handle("/api/v1/mcp", stewardmcp.New(tokens.auth, store, registries.chat, logger))
	api := stewardapi.New(guard, store, secrets, runner, logger).WithCurationRunner(background).WithSupervisor(supervisor).WithMemories(memories).WithWeb(webService).WithTokens(tokens.store).WithCredentialCheck(func(r *http.Request, user identity.User) (bool, error) {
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
	diagnoses := &diagnosisScheduler{reports: configuration.reports, writer: configuration.writer, conversations: store, background: api}
	return supervisor, backgroundLauncher{runner: background, api: api, store: store, sources: configuration.sources, web: webService}, diagnoses
}

func recoverSteward(lifecycle context.Context, mux *http.ServeMux, store *runtime.Store, configuration *stewardConfig, logger *slog.Logger) bool {
	ctx, cancel := context.WithTimeout(lifecycle, 10*time.Second)
	count, err := store.ResetRunningConversations(ctx)
	if err == nil && configuration != nil && configuration.reports != nil {
		err = configuration.reports.Finish(ctx, "")
	}
	cancel()
	if err != nil {
		logger.Error("管家会话状态恢复失败", "event", "steward.recovery.failed", "message", "管家会话状态恢复失败", "module", "steward", "error", err)
		unavailable := func(w http.ResponseWriter, r *http.Request) {
			httpserver.WriteError(w, r, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法恢复管家会话状态。", "Couldn't restore the Steward conversation state."))
		}
		for _, prefix := range []string{"/api/v1/me/steward", "/api/v1/admin/steward"} {
			mux.HandleFunc(prefix, unavailable)
			mux.HandleFunc(prefix+"/", unavailable)
		}
		mux.HandleFunc("GET /api/v1/admin/curation/conversations", unavailable)
		mux.HandleFunc("/api/v1/mcp", unavailable)
		return false
	}
	logger.Info("管家会话状态已恢复", "event", "steward.recovery.completed", "message", "管家会话状态已恢复", "module", "steward", "conversations", count)
	return true
}
