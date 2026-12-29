// Package app 是唯一的组合根：把配置、数据库和日志装配成各能力的服务与 handler，
// 挂载全部路由，并提供数据库不可用时的降级 handler。业务策略不在这里。
package app

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/backup"
	backupapi "github.com/qlqq/roomusic/backend/internal/backup/httpapi"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	catalogapi "github.com/qlqq/roomusic/backend/internal/catalog/httpapi"
	"github.com/qlqq/roomusic/backend/internal/catalog/maintenance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	curationapi "github.com/qlqq/roomusic/backend/internal/curation/httpapi"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/devices"
	"github.com/qlqq/roomusic/backend/internal/devices/airplay"
	devicesapi "github.com/qlqq/roomusic/backend/internal/devices/httpapi"
	"github.com/qlqq/roomusic/backend/internal/dspsettings"
	dspsettingsapi "github.com/qlqq/roomusic/backend/internal/dspsettings/httpapi"
	"github.com/qlqq/roomusic/backend/internal/dspsettings/irload"
	"github.com/qlqq/roomusic/backend/internal/identity"
	identityapi "github.com/qlqq/roomusic/backend/internal/identity/httpapi"
	"github.com/qlqq/roomusic/backend/internal/inbox"
	inboxapi "github.com/qlqq/roomusic/backend/internal/inbox/httpapi"
	"github.com/qlqq/roomusic/backend/internal/insights"
	insightsapi "github.com/qlqq/roomusic/backend/internal/insights/httpapi"
	"github.com/qlqq/roomusic/backend/internal/library"
	libraryapi "github.com/qlqq/roomusic/backend/internal/library/httpapi"
	"github.com/qlqq/roomusic/backend/internal/library/upload"
	"github.com/qlqq/roomusic/backend/internal/listening"
	listeningapi "github.com/qlqq/roomusic/backend/internal/listening/httpapi"
	"github.com/qlqq/roomusic/backend/internal/networkproxy"
	networkproxyapi "github.com/qlqq/roomusic/backend/internal/networkproxy/httpapi"
	"github.com/qlqq/roomusic/backend/internal/operations"
	operationsapi "github.com/qlqq/roomusic/backend/internal/operations/httpapi"
	"github.com/qlqq/roomusic/backend/internal/personal"
	personalapi "github.com/qlqq/roomusic/backend/internal/personal/httpapi"
	"github.com/qlqq/roomusic/backend/internal/platform/buildinfo"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics/clientevents"
	diagnosticsapi "github.com/qlqq/roomusic/backend/internal/platform/diagnostics/httpapi"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/secret"
	"github.com/qlqq/roomusic/backend/internal/platform/shortcache"
	"github.com/qlqq/roomusic/backend/internal/playback"
	"github.com/qlqq/roomusic/backend/internal/playback/analysis"
	"github.com/qlqq/roomusic/backend/internal/playback/fingerprint"
	playbackapi "github.com/qlqq/roomusic/backend/internal/playback/httpapi"
	"github.com/qlqq/roomusic/backend/internal/playback/render"
	"github.com/qlqq/roomusic/backend/internal/playback/render/ffmpeg"
	"github.com/qlqq/roomusic/backend/internal/plugins"
	pluginapi "github.com/qlqq/roomusic/backend/internal/plugins/httpapi"
	"github.com/qlqq/roomusic/backend/internal/ptp"
	"github.com/qlqq/roomusic/backend/internal/recommend"
	recommendapi "github.com/qlqq/roomusic/backend/internal/recommend/httpapi"
	"github.com/qlqq/roomusic/backend/internal/scrobbling"
	scrobblingapi "github.com/qlqq/roomusic/backend/internal/scrobbling/httpapi"
	"github.com/qlqq/roomusic/backend/internal/similar"
	similarapi "github.com/qlqq/roomusic/backend/internal/similar/httpapi"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/acoustid"
	"github.com/qlqq/roomusic/backend/internal/sources/commons"
	"github.com/qlqq/roomusic/backend/internal/sources/coverartarchive"
	"github.com/qlqq/roomusic/backend/internal/sources/fanarttv"
	"github.com/qlqq/roomusic/backend/internal/sources/lrclib"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
	"github.com/qlqq/roomusic/backend/internal/sources/theaudiodb"
	"github.com/qlqq/roomusic/backend/internal/sources/wikidata"
	"github.com/qlqq/roomusic/backend/internal/sources/wikipedia"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	subsonicauth "github.com/qlqq/roomusic/backend/internal/subsonic/auth"
	subsonicapi "github.com/qlqq/roomusic/backend/internal/subsonic/httpapi"
	"github.com/qlqq/roomusic/backend/internal/tagwriteback"
	"github.com/qlqq/roomusic/backend/internal/updatecheck"
	updatecheckapi "github.com/qlqq/roomusic/backend/internal/updatecheck/httpapi"
	"github.com/qlqq/roomusic/backend/internal/zones"
	zonesapi "github.com/qlqq/roomusic/backend/internal/zones/httpapi"
)

// App 是装配完成的应用：请求 handler 加上需要在停机时等待的后台工作。
type App struct {
	curation           *curationapi.Handlers
	trial              fillTrial
	steward            *runtime.Supervisor
	mux                *http.ServeMux
	handler            http.Handler
	library            *library.Service
	catalogDone        <-chan struct{}
	catalogOrderDone   <-chan struct{}
	lifecycleDone      <-chan struct{}
	analysisDone       <-chan struct{}
	redoDone           <-chan struct{}
	tagDone            <-chan struct{}
	programDone        <-chan struct{}
	modelDone          <-chan struct{}
	scanSchedulerDone  <-chan struct{}
	recommendationDone <-chan struct{}
	zonesDone          <-chan struct{}
}

// Option 调整装配。生产路径不传任何选项；选项只用于测试把时间常量缩短到可以快速验证。
type Option func(*options)

// WithPTPClock 注入与设备层和管理员诊断共用的时钟。
func WithPTPClock(clock airplay.PTPSource) Option {
	return func(o *options) { o.clock = clock }
}

type options struct {
	recommendationClock recommend.Clock
	similarService      func(*catalog.Store) *similar.Service
	clock               airplay.PTPSource
	requestRestart      func()
	updateCheckVersion  string
	fingerprinter       *fingerprint.Fingerprinter
	acoustid            acoustid.Options
	readOnlyDatabase    *sql.DB
	diagnosticLogs      *diagnostics.LogRing
	startedAt           time.Time
	backups             *backup.Service
	loginThrottle       *identity.LoginThrottle
	analysis            *analysis.Analyzer
	renderer            *ffmpeg.Tool
	scanSchedulerClock  library.ScanSchedulerClock
	directoryWatchClock library.ScanSchedulerClock
	writeQuietPeriod    *time.Duration
	indexRefreshGap     *time.Duration
	// 测试直接插入旧目录夹具时暂停后台，搜索测试再显式回填。
	pauseCatalogMaintenance bool
	disableProgram          bool
	disableModel            bool
	model                   model.Options
	program                 program.Options
	music                   musicbrainz.Options
	covers                  coverartarchive.Options
	lyrics                  lrclib.Options
}

// WithCurationProgram 控制后台循环并注入时钟与轮询间隔。
func WithCurationProgram(enabled bool, opts program.Options) Option {
	return func(o *options) { o.disableProgram = !enabled; o.program = opts }
}

// WithCurationModel 控制后台模型调度并注入时钟与退避间隔。
func WithCurationModel(enabled bool, opts model.Options) Option {
	return func(o *options) { o.disableModel = !enabled; o.model = opts }
}

// WithCurationSources 为三个外部源注入地址、客户端工厂与限速器。
func WithCurationSources(music musicbrainz.Options, covers coverartarchive.Options, lyrics lrclib.Options) Option {
	return func(o *options) { o.music, o.covers, o.lyrics = music, covers, lyrics }
}

// WithRecommendationClock 允许测试跨越实例本地午夜。
func WithRecommendationClock(clock recommend.Clock) Option {
	return func(o *options) { o.recommendationClock = clock }
}

// WithScanSchedulerClock 为调度集成测试注入可控时钟与计时器。
func WithScanSchedulerClock(clock library.ScanSchedulerClock) Option {
	return func(settings *options) { settings.scanSchedulerClock = clock }
}

// WithWriteQuietPeriod 为扫描测试配置等待文件写完的时长。
func WithWriteQuietPeriod(period time.Duration) Option {
	return func(o *options) { o.writeQuietPeriod = &period }
}

// WithIndexRefreshGap 为测试缩短待处理索引与待认领集合的重建间隔，写入后不必等 30 秒才读到新项。
func WithIndexRefreshGap(gap time.Duration) Option {
	return func(o *options) { o.indexRefreshGap = &gap }
}

// WithDirectoryWatchClock 为目录事件和单根轮询注入时钟。
func WithDirectoryWatchClock(clock library.ScanSchedulerClock) Option {
	return func(settings *options) { settings.directoryWatchClock = clock }
}

// WithLoginThrottle 为测试注入带可控时钟的限速器；默认每个应用使用独立实例。
func WithLoginThrottle(throttle *identity.LoginThrottle) Option {
	return func(settings *options) { settings.loginThrottle = throttle }
}

// WithAnalysis 启用已经由 OpenAnalysis 探测通过的后台音频分析器。
func WithAnalysis(analyzer *analysis.Analyzer) Option {
	return func(settings *options) { settings.analysis = analyzer }
}

// WithBackupRestart 在网页恢复请求持久化后通知进程有序重启。
func WithBackupRestart(restart func()) Option { return func(o *options) { o.requestRestart = restart } }

// WithBackups 注入备份能力；不提供时不注册系统接口。
func WithBackups(service *backup.Service) Option { return func(o *options) { o.backups = service } }

// New 装配应用。lifecycle 是应用的生命周期上下文（进程停机时取消）：扫描 worker、播放区会话与已建立的音频传输都以它为界；
// 调用方先完成 InitializeCatalog；正常服务不等待后台投影完成。
// frontend 是前端产物子树。database 为 nil 时路由表照常建立但 /readyz 报告未就绪，供不连接数据库的路由测试使用。
func New(lifecycle context.Context, settings config.Server, database *sql.DB, frontend fs.FS, logger *slog.Logger, applied ...Option) *App {
	application, err := Open(lifecycle, settings, database, frontend, logger, applied...)
	if err != nil {
		panic(err)
	}
	return application
}

// Open 在装配各服务前载入出站设置，加载失败时由入口处理。
func Open(lifecycle context.Context, settings config.Server, database *sql.DB, frontend fs.FS, logger *slog.Logger, applied ...Option) (*App, error) {
	instanceKeyPath := secret.InstanceKeyPath(settings.DataDirectory)
	instanceSecrets := secret.New(instanceKeyPath)
	mockHost := sources.NewMockHost(settings.UpstreamMockURL)
	networkProxy := networkproxy.New(database, instanceSecrets, func(cfg *egress.ProxyConfig) {
		if cfg != nil {
			cfg.Bypass = mockHost.Matches
		}
		egress.SetProxy(cfg)
	})
	if database != nil {
		if err := networkProxy.Load(lifecycle); err != nil {
			return nil, err
		}
	}

	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	assembly := options{clock: &ptp.Clock{}, updateCheckVersion: buildinfo.Current().Version}
	for _, apply := range applied {
		apply(&assembly)
	}
	if assembly.diagnosticLogs == nil {
		assembly.diagnosticLogs = diagnostics.NewLogRing()
		logger = slog.New(diagnostics.NewHandler(logger.Handler(), assembly.diagnosticLogs))
	}
	sonicAnalyzer := openSonicAnalysis(lifecycle, settings, database != nil, assembly.analysis, logger)
	analysisSettings := playback.NewAnalysisSettings(database, playback.AnalysisDeployment{
		SonicAllowed: settings.SonicAnalysis, SonicReady: sonicAnalyzer != nil,
		LoudnessAvailable: database != nil && assembly.analysis != nil, WorkersFromEnv: settings.AnalysisWorkers,
	})
	if database != nil {
		if err := analysisSettings.Load(lifecycle); err != nil {
			return nil, err
		}
	}
	var guard *identity.Guard
	switch settings.OriginMode {
	case config.OriginModeAllowList:
		guard = identity.NewGuardWithAllowedOrigins(database, settings.AllowedOrigins)
	case config.OriginModeSameHost:
		guard = identity.NewGuardWithSameHost(database)
	case "", config.OriginModeLegacy:
		guard = identity.NewGuard(database, settings.SecureCookies, settings.PublicURL)
	default:
		panic("app: invalid origin mode")
	}
	guard.WithLogger(logger)
	governanceStore := governance.NewStore(database)
	if lifecycle != nil {
		governanceStore.WithLifecycle(lifecycle)
	}
	if assembly.indexRefreshGap != nil {
		governanceStore.WithClaimRefreshGap(*assembly.indexRefreshGap)
	}
	libraryService := library.NewService(lifecycle, database, settings.DataDirectory, logger).WithScanConcurrency(settings.ScanWorkers).WithGovernance(governanceStore)
	tags := tagwriteback.New(database, settings.DataDirectory)
	if database != nil && settings.DataDirectory != "" {
		if err := tags.Cleanup(lifecycle); err != nil && !errors.Is(err, tagwriteback.ErrBusy) {
			return nil, err
		}
		registered, err := libraryService.ListRootLocations(lifecycle)
		if err != nil {
			return nil, err
		}
		paths := make([]string, 0, len(registered))
		for _, root := range registered {
			paths = append(paths, root.Path)
		}
		if err := RemoveLegacyMediaCache(settings, paths, logger); err != nil {
			return nil, errors.Join(ErrLegacyMediaCache, err)
		}
	}
	uploadService := upload.New(database, libraryService)
	personalService := personal.NewService(database)
	dspSettingsService := dspsettings.NewService(database)
	dspSettingsService.ConfigureIR(irload.NewLoader(assembly.renderer))
	listeningService := listening.NewService(database)
	scrobbleService := scrobbling.New(database, instanceSecrets, func(ctx context.Context, tx *sql.Tx, role string) (*http.Client, error) {
		return stewardapi.OutboundClientForRole(ctx, role, func(ctx context.Context) ([]runtime.AllowlistEntry, error) {
			return runtime.ListAllowlist(ctx, tx)
		})
	}, settings.UpstreamMockURL, logger)
	scrobbleSender := scrobbling.NewSender(scrobbleService)
	playbackService := newPlaybackService(database, settings, assembly)
	renderer, closeRenderer := assembleRenderer(database, playbackService, assembly.renderer, logger, dspSettingsService)
	zoneOptions := zones.Options{TempDir: settings.DataDirectory, Logger: logger, Renderer: renderer, IRReferences: zoneIRReferences{service: dspSettingsService}, SkipRecorder: listeningService, PlayRecorder: zonePlayRecorder{service: listeningService}}
	zoneOptions.NowPlaying = scrobbleSender
	if renderer != nil {
		zoneOptions.NewMemberStreamFilter = render.NewMemberStreamFilter(assembly.renderer)
	}
	zonesService := zones.NewService(database, zoneOptions)
	libraryService.SetTrackEntryRemover(zonesService)
	if assembly.loginThrottle == nil {
		assembly.loginThrottle = identity.NewLoginThrottle(nil)
	}
	subsonic := subsonicauth.New(database, instanceSecrets, assembly.loginThrottle, logger)
	lanDevices := devices.NewService(lifecycle, database, logger, airplay.NewCredentialStore(database, instanceSecrets), assembly.clock)
	lanDevices.AttachOutput(zonesService, settings.LANURL, settings.Address, logger)
	zonesService.SetManagedOutputs(lanDevices)
	if database != nil && lifecycle != nil {
		if err := lanDevices.Restore(lifecycle); err != nil {
			logger.Error("局域网设备发现启动失败", "event", "upnp.discovery.start_failed", "module", "upnp", "error", err)
		}
	}
	zonesDone := make(chan struct{})
	senderDone := make(chan struct{})
	if database != nil && lifecycle != nil {
		go func() { defer close(senderDone); scrobbleSender.Run(lifecycle) }()
	} else {
		close(senderDone)
	}
	if lifecycle != nil {
		context.AfterFunc(lifecycle, func() {
			lanDevices.Close()
			zonesService.Close()
			closeRenderer()
			<-senderDone
			close(zonesDone)
		})
	} else {
		close(zonesDone)
	}
	libraryService.SetAlbumFavoriteMover(personalService.MoveAlbumFavorites)
	libraryService.WithScanSchedulerClock(assembly.scanSchedulerClock)
	if assembly.writeQuietPeriod != nil {
		libraryService.WithWriteQuietPeriod(*assembly.writeQuietPeriod)
	}
	if assembly.directoryWatchClock != nil {
		libraryService.WithDirectoryWatchClock(assembly.directoryWatchClock)
	}
	mux := http.NewServeMux()
	web := httpserver.Frontend(frontend, logger)
	mux.HandleFunc("GET /healthz", httpserver.HealthHandler)
	networkproxyapi.Register(mux, guard, networkProxy)
	var tavilyEndpoint string
	if base := settings.UpstreamMockURL; base != "" {
		assembly.music.BaseURL, assembly.music.MockHost = base+"/musicbrainz/ws/2", mockHost
		assembly.covers.BaseURL, assembly.covers.MockHost = base+"/coverartarchive", mockHost
		assembly.lyrics.BaseURL, assembly.lyrics.MockHost = base+"/lrclib", mockHost
		assembly.acoustid.BaseURL, assembly.acoustid.MockHost = base+"/acoustid", mockHost
		tavilyEndpoint = base + "/tavily/search"
		const message = "外部音乐源、Tavily 与实例统计已指向 mock 服务"
		logger.Warn(message, "event", "sources.mock.enabled", "module", "sources", "message", message, "url", base)
	}
	assembly.music.DataDirectory, assembly.music.Logger = settings.DataDirectory, logger
	assembly.covers.DataDirectory, assembly.covers.Logger = settings.DataDirectory, logger
	assembly.lyrics.DataDirectory, assembly.lyrics.Logger = settings.DataDirectory, logger
	var sourceGate *curation.Sources
	assembly.acoustid.DataDirectory, assembly.acoustid.Logger = settings.DataDirectory, logger
	assembly.acoustid.Keys = func(ctx context.Context) (map[string]string, error) {
		return sourceGate.Keys(ctx, "acoustid")
	}
	acoustic := acoustid.New(assembly.acoustid)
	music := musicbrainz.New(assembly.music)
	matchMusic := curationMusicBrainz{music}
	covers := coverartarchive.New(assembly.covers)
	lyrics := lrclib.New(assembly.lyrics)
	artistOptions := func(id string) sources.Options {
		opts := sources.Options{DataDirectory: settings.DataDirectory, Logger: logger, MockHost: mockHost}
		if settings.UpstreamMockURL != "" {
			opts.BaseURL = settings.UpstreamMockURL + "/" + id
		}
		opts.Keys = func(ctx context.Context) (map[string]string, error) { return sourceGate.Keys(ctx, id) }
		return opts
	}
	data := wikidata.New(artistOptions("wikidata"))
	commonsImages := commons.New(artistOptions("commons"))
	wiki := wikipedia.New(artistOptions("wikipedia"))
	fanart := fanarttv.New(artistOptions("fanarttv"))
	audioDB := theaudiodb.New(artistOptions("theaudiodb"))
	if lifecycle != nil {
		data.StartCacheCleanup(lifecycle)
		commonsImages.StartCacheCleanup(lifecycle)
		wiki.StartCacheCleanup(lifecycle)
		fanart.StartCacheCleanup(lifecycle)
		audioDB.StartCacheCleanup(lifecycle)
		acoustic.StartCacheCleanup(lifecycle)
		covers.StartCacheCleanup(lifecycle)
		lyrics.StartCacheCleanup(lifecycle)
		music.StartCacheCleanup(lifecycle)
	}
	scanRunning := func(ctx context.Context) (bool, error) {
		scan, err := libraryService.ActiveScan(ctx)
		return scan != nil, err
	}
	if assembly.fingerprinter != nil {
		assembly.program.Fingerprints = programFingerprints{playback.NewFingerprints(database, settings.ReservedLibraryPaths(), assembly.fingerprinter, logger)}
	}
	sourceGate = curation.NewSources(database,
		curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: matchMusic, Recordings: matchMusic, Artists: matchMusic, ArtistLinks: music, ReleaseLinks: music},
		curation.SourceRegistration{Declaration: coverartarchive.Declaration(), Covers: covers},
		curation.SourceRegistration{Declaration: lrclib.Declaration(), Lyrics: lyrics},
		curation.SourceRegistration{
			Declaration: acoustid.Declaration(), Fingerprints: acoustic,
			Unavailable: func(context.Context, string) string {
				switch {
				case assembly.program.Fingerprints == nil:
					return "fingerprint_unavailable"
				case acoustic.BundledKeyRejected():
					return "bundled_key_rejected"
				default:
					return ""
				}
			},
		},
		curation.SourceRegistration{Declaration: wikidata.Declaration(), ArtistLinks: data, ReleaseLinks: data, WikidataArtists: data},
		curation.SourceRegistration{Declaration: commons.Declaration(), ArtistImages: commonsImages},
		curation.SourceRegistration{Declaration: wikipedia.Declaration(), ArtistBios: wiki, ReleaseDescriptions: wiki},
		curation.SourceRegistration{Declaration: fanarttv.Declaration(), ArtistImages: fanart},
		curation.SourceRegistration{Declaration: theaudiodb.Declaration(), ArtistImages: audioDB, ArtistBios: audioDB, ReleaseDescriptions: audioDB},
		curation.SourceRegistration{Declaration: sources.Declaration{ID: "web_search", Name: "网络搜索", Capabilities: []sources.Capability{sources.ArtistImageLookup, sources.ArtistBioLookup}, DefaultEnabled: true},
			Requirements: func(ctx context.Context, tx *sql.Tx, enabler string) ([]curation.SourceRequirement, error) {
				var modelReady, searchReady bool
				if enabler != "" {
					settings, err := runtime.ReadUserSettings(ctx, tx, enabler)
					if err != nil {
						return nil, err
					}
					modelReady, searchReady = stewardapi.BackgroundSearchReadiness(settings, enabler, instanceSecrets)
				}
				return []curation.SourceRequirement{{Kind: "model", Ready: modelReady}, {Kind: "search", Ready: searchReady}}, nil
			},
		},
	).WithScanCheck(scanRunning).WithKeyStore(instanceSecrets)
	var pluginStore *plugins.Store
	if database != nil && lifecycle != nil {
		var err error
		pluginStore, err = plugins.Open(lifecycle, database, settings.DataDirectory, settings.UpstreamMockURL, logger, sourceGate.Keys, func(items []*plugins.Source) {
			sourceGate.ReplacePlugins(pluginRegistrations(items))
		})
		if err != nil {
			logger.Error("插件宿主启动失败", "error", err)
		} else {
			libraryService.WithFileIDKeys(pluginStore.FileIDKeys)
			tags.WithFileIDKeys(pluginStore.FileIDKeys)
			pluginStore.OnFileIDKeysChanged(func() {
				// 已有扫描时复用该次扫描，后续定时扫描会按新的解析签名重读，无需额外排队。
				if _, err := libraryService.StartScan(lifecycle, library.StartOptions{Mode: library.ScanModeIncremental, Trigger: library.ScanTriggerScheduled}); err != nil {
					logger.Warn("插件文件编号声明变化后启动扫描失败", "error", err)
				}
			})
			context.AfterFunc(lifecycle, pluginStore.Close)
		}
	}
	scanSchedulerDone := make(chan struct{})
	if database != nil {
		go func() {
			defer close(scanSchedulerDone)
			watchDone := make(chan struct{})
			uploadsDone := make(chan struct{})
			go func() { defer close(uploadsDone); uploadService.RunCleanup(lifecycle, logger) }()
			go func() { defer close(watchDone); libraryService.RunDirectoryWatcher(lifecycle) }()
			libraryService.RunScanScheduler(lifecycle, settings.Backup.Location)
			<-watchDone
			<-uploadsDone
		}()
	} else {
		close(scanSchedulerDone)
	}
	pluginapi.Register(mux, guard, pluginStore)
	artistGovernance := governance.NewArtistGovernance(artistResolutionAdapter{})
	catalogStore := catalog.NewStore(database)
	if lifecycle != nil {
		catalogStore.WithLifecycle(lifecycle)
	}
	curationWriter := curation.NewWriterWithReleaseArtworks(database, settings.DataDirectory, logger, catalogStore).WithArtists(artistGovernance).WithGroupingConfirmation(libraryService.StartCurationConfirmation)
	endpoint := settings.InsightsURL
	if endpoint == "" {
		endpoint = config.DefaultInsightsURL
	}
	sourceURL := settings.SourceURL
	if sourceURL == "" {
		sourceURL = config.DefaultSourceURL
	}
	tokens := newAccessTokens(database, guard, logger)
	insightService := insights.New(database, insights.Inputs{
		Accounts: guard, Library: catalogStore, Models: runtime.NewStore(database), Tokens: tokens.store,
		Curation: curationWriter, Plugins: sourceGate, Zones: zonesService,
		LANEnabled: func(ctx context.Context) (bool, error) { v, err := lanDevices.Settings(ctx); return v.Enabled, err },
		ScheduledScan: func(ctx context.Context) (bool, error) {
			v, err := libraryService.LoadScanSchedule(ctx)
			return v.Enabled, err
		},
	}, insights.Options{Endpoint: endpoint, Version: buildinfo.Current().Version, ForcedOff: settings.InsightsDisabled,
		ExplicitURL: settings.InsightsURLExplicit, MockURL: settings.UpstreamMockURL, Container: config.InContainer()})
	insightsapi.Register(mux, guard, insightService, sourceURL)
	updateService := updatecheck.New(database, updatecheck.Options{Version: assembly.updateCheckVersion, ForcedOff: settings.UpdateCheckDisabled, MockURL: settings.UpstreamMockURL})
	updatecheckapi.Register(mux, guard, updateService)
	if lifecycle != nil && database != nil && assembly.updateCheckVersion != "" && !settings.UpdateCheckDisabled {
		go updateService.Run(lifecycle)
	}
	if lifecycle != nil && database != nil {
		go insightService.Run(lifecycle)
	}
	operationKinds := []operations.Kind{curation.VerificationDecisionOperations{}, curation.MatchDismissalOperations{}, curation.CorrectionWithdrawalOperations{}, curation.CorrectionOperations{Writer: curationWriter}, curation.LocalGroupingOperations{Writer: curationWriter}, curation.ExternalLinkOperations(curationWriter), curation.ExternalArtworkOperations(curationWriter), curation.ExternalLyricsOperations(curationWriter),
		curation.ReleaseDescriptionOperations(curationWriter), curation.ReleaseManualDescriptionOperations(),
		curation.ArtistImageOperations(curationWriter), curation.ArtistBioOperations(curationWriter),
		curation.ArtistManualImageOperations(curationWriter), curation.ArtistManualBioOperations(curationWriter), curation.ArtistLinkOperations(curationWriter),
		curation.WithFieldArtistLinks(governance.AutoCorrectionOperations(curationWriter)),
		curation.WithFieldArtistLinks(governance.TrackAutoCorrectionOperations(curationWriter)),
		curationWriter.ReleaseCorrectionOperations(), governance.TrackCorrectionOperations(), governance.GroupChangeOperations(curationWriter), governance.GroupDefaultOperations(),
		governance.IssueReviewOperations(), governance.ClaimOperations(),
		governance.ReleaseMergeOperations(operations.TypeReleaseMerge, curationWriter), governance.ReleaseMergeOperations(operations.TypeReleaseAutoMerge, curationWriter)}
	for _, kind := range governance.ArtistOperations(artistGovernance, curationWriter) {
		operationKinds = append(operationKinds, curation.WithVerificationMergeUndo(kind))
	}
	reverter := curation.NewReverter(database, operationKinds...)
	curationWriter.WithReverter(reverter)
	mux.HandleFunc("GET /readyz", httpserver.ReadyHandler(func() bool { return database != nil }))
	libraryapi.New(database, guard, libraryService, settings.ReservedLibraryPaths(), logger).Register(mux)
	libraryapi.RegisterUploads(mux, uploadService, guard, tokens)
	inboxReader := inbox.NewReader(database, governanceStore, program.MatchRuleVersion)
	if lifecycle != nil {
		inboxReader.WithLifecycle(lifecycle)
	}
	if assembly.indexRefreshGap != nil {
		inboxReader.WithRefreshGap(*assembly.indexRefreshGap)
	}
	inboxapi.Register(mux, guard, inboxReader, logger)
	catalogapi.NewArtistGovernance(database, guard, logger, artistGovernance, catalogapi.WithGovernance(governanceStore)).Register(mux)
	// 受治理操作的撤销与展示：每种操作类型的能力由拥有对应业务表的包提供，operations/httpapi 不导入业务包。
	operationRecords := operations.NewReader(database)
	operationsapi.New(database, operationRecords, guard, logger, operationKinds...).Register(mux)
	var analysisWorker *playback.AnalysisWorker
	analysisDone := make(chan struct{})
	if database != nil && assembly.analysis != nil {
		analysisWorker = playback.NewAnalysisWorker(database, settings.ReservedLibraryPaths(), assembly.analysis,
			scanRunning, analysisSettings, playback.AnalysisPriorityQueue(zonesService.UpcomingTrackIDs), logger)
		if sonicAnalyzer != nil {
			analysisWorker.WithSonic(sonicAnalyzer)
		}
		go func() { defer close(analysisDone); analysisWorker.Run(lifecycle) }()
	} else {
		close(analysisDone)
	}
	var prioritize func(...string)
	if sonicAnalyzer != nil {
		prioritize = analysisWorker.Prioritize
	}
	similarService := similar.New(catalogStore, analysisSettings.SonicAvailable, prioritize, nil)
	if database != nil && lifecycle != nil {
		similarService.WithBackground(lifecycle, settings.DataDirectory, logger)
	}
	if assembly.similarService != nil {
		similarService = assembly.similarService(catalogStore)
	}
	if sonicAnalyzer != nil {
		zonesService.SetAutoplay(zoneAutoplay{similarService, catalogStore}.tracks)
	}
	similarapi.Register(mux, guard, catalogStore, similarService)
	recommendations := recommend.New(database, similarService, settings.Backup.Location, assembly.recommendationClock)
	analysisSettings.OnAvailabilityChange(recommendations.Wake)
	recommendapi.Register(mux, guard, recommendations)
	recommendationDone := make(chan struct{})
	if database != nil && lifecycle != nil {
		go func() {
			defer close(recommendationDone)
			var refresh sync.WaitGroup
			refresh.Go(func() { similarService.Run(lifecycle) })
			recommendations.Run(lifecycle, logger)
			refresh.Wait()
		}()
	} else {
		close(recommendationDone)
	}
	progress := playback.NewAnalysisProgressProvider(database, analysis.Version, analysisWorker)
	matcher := program.NewModelMatcher(database, curationWriter, sourceGate)
	catalogapi.New(database, guard, settings.DataDirectory, logger, catalogapi.WithAnalysisVersion(analysis.Version), catalogapi.WithStore(catalogStore), catalogapi.WithGovernance(governanceStore)).Register(mux)
	diagnosticService := newDiagnostics(database, settings, libraryService, catalogStore, assembly)
	diagnosticService.InstanceKeyPath = instanceKeyPath
	reportSettings := diagnosticSettings{
		server: settings, writer: curationWriter, sources: sourceGate, acoustic: acoustic,
		models: runtime.NewStore(database), tokens: tokens.store,
		proxy: networkProxy, updates: updateService, insights: insightService,
	}
	reportSettings.registerReports(diagnosticService, catalogStore, libraryService)
	clientEvents := clientevents.New(database, logger)
	clientPages := clientevents.NewPages(database, web.Build)
	diagnosticsapi.Register(mux, guard, diagnosticService, clientEvents, clientPages, assembly.clock)
	if database != nil && lifecycle != nil {
		go clientEvents.RunCleanup(lifecycle)
	}
	coversStore := artwork.NewStore(settings.DataDirectory)
	issueReports := newIssueReports(database, settings, diagnosticService)
	tagJobs := tagwriteback.NewRunner(tags)
	tagHandlers{guard, tags, tagJobs}.register(mux)
	supervisor, launcher, diagnoses := registerSteward(lifecycle, mux, database, guard, tokens, instanceSecrets, logger, libraryService, operationKinds, zonesService, listeningService, personalService, &stewardConfig{catalog: catalogStore, records: operationRecords, tags: tags, tagJobs: tagJobs, recommendations: recommendations, reports: issueReports, artwork: coversStore, devices: lanDevices, forgetPassword: subsonic.Forget, tavilyEndpoint: tavilyEndpoint, mockHost: mockHost, writer: curationWriter, sources: sourceGate, matcher: matcher, music: music, covers: covers, diagnostics: diagnosticService, clientPages: clientPages, backups: assembly.backups, audio: playbackService, progress: progress, dsp: dspSettingsService})
	var programStatus curation.ProgramStatus
	programDone := make(chan struct{})
	assembly.program.CachedReleaseCredits = cachedReleaseCredits(settings.DataDirectory, music.BaseURL(), assembly.music.Now)
	assembly.program.ConfirmScan = libraryService.StartCurationConfirmation
	assembly.program.RefreshMatchNames = matcher.RefreshMatchNames
	programWorker := program.NewWorker(database, curationWriter, sourceGate, scanRunning, logger, assembly.program)
	if database != nil && !assembly.disableProgram {
		programStatus = programWorker
		go func() { defer close(programDone); programWorker.Run(lifecycle) }()
	} else {
		close(programDone)
	}
	if worker, ok := programStatus.(*program.Worker); ok {
		assembly.model.Lookup = worker
	}
	scheduler := model.NewScheduler(database, curationWriter, sourceGate, launcher, logger, assembly.model)
	modelDone := make(chan struct{})
	if database != nil && launcher != nil && !assembly.disableModel {
		go func() {
			defer close(modelDone)
			diagnosisDone := make(chan struct{})
			go func() {
				defer close(diagnosisDone)
				if issueReports.Logs != nil {
					diagnoses.run(lifecycle, logger)
				}
			}()
			scheduler.Run(lifecycle)
			<-diagnosisDone
		}()
	} else {
		close(modelDone)
	}
	redo := curation.NewRedoRunner(curationWriter, libraryService, programStatus, scheduler, sourceGate, assembly.backups, reverter)
	redoDone := make(chan struct{})
	tagDone := make(chan struct{})
	if database != nil {
		go func() { defer close(tagDone); tagJobs.Run(lifecycle) }()
		go func() { defer close(redoDone); redo.Run(lifecycle) }()
	} else {
		close(tagDone)
		close(redoDone)
	}
	background := &backgroundQueues{guard: guard, writer: curationWriter, sources: sourceGate, program: programWorker, model: scheduler, analysis: progress, rows: shortcache.Cache[[]backgroundQueue]{TTL: curation.ProgressCacheTTL}}
	curationHandlers := curationapi.New(curationWriter, reverter, sourceGate, programStatus, scheduler, matcher, model.NewExceptionResolver(database, curationWriter, matcher), curation.RuleVersions{LocalRule: program.LocalRuleVersion, ExternalMatchRule: program.MatchRuleVersion}, guard, logger).WithRedoRunner(redo).WithAttachmentReader(library.ReadArtworkAttachment).WithChangeObserver(background.rows.Invalidate)
	curationHandlers.Register(mux)
	mux.HandleFunc("GET /api/v1/admin/background/queues", background.serve)
	playbackapi.New(guard, playbackService, logger, playbackapi.Options{
		AnalysisProgress: progress, AnalysisSettings: analysisSettings,
	}).Register(mux)
	listeningapi.New(guard, listeningService).Register(mux)
	scrobblingapi.Register(mux, guard, scrobbleService)
	personalapi.New(guard, personalService).Register(mux)
	readArtwork := func(ctx context.Context, id string, head bool) (string, []byte, error) {
		resource, err := coversStore.Lookup(ctx, database, id)
		if err != nil || head {
			return resource.MIMEType, nil, err
		}
		data, err := coversStore.Read(resource)
		return resource.MIMEType, data, err
	}
	lanDevices.WithAirPlayArtwork(readArtwork)
	zonesapi.New(guard, zonesService).WithStreamArtwork(readArtwork).WithPagePresence(clientPages).Register(mux)
	devicesapi.New(guard, lanDevices).Register(mux)
	dspsettingsapi.New(guard, dspSettingsService, dspsettingsapi.WithIRDeleter(zonesService)).Register(mux)
	if assembly.backups != nil {
		backupapi.New(assembly.backups, database, guard, lifecycle, assembly.requestRestart).Register(mux)
	}
	httpserver.RegisterAPIFallback(mux, httpserver.APINotFoundHandler(mux))
	mux.Handle("/", web)
	catalogDone := make(chan struct{})
	catalogOrderDone := make(chan struct{})
	if database != nil && !assembly.pauseCatalogMaintenance {
		go func() {
			defer close(catalogDone)
			if err := maintenance.Run(lifecycle, database, logger, maintenance.RunOptions{RefreshArtistResolutions: personal.RefreshArtistResolution}); err != nil && lifecycle.Err() == nil {
				logger.Error("目录后台维护停止", "event", "catalog_projection_worker_stopped", "module", "catalog")
			}
		}()
		go func() {
			defer close(catalogOrderDone)
			var sweep sync.WaitGroup
			sweep.Go(func() { coversStore.RunThumbnailSweep(lifecycle, logger) })
			maintenance.RunExternalOrderRefresh(lifecycle, database, logger)
			sweep.Wait()
		}()
	} else {
		close(catalogDone)
		close(catalogOrderDone)
	}
	trackRenderer, _ := renderer.(zones.SingleTrackRenderer)
	subsonicapi.Register(mux, subsonic, guard, buildinfo.Current().Version, subsonicapi.Browse{
		DailyMixValidUntil: recommendations.ValidUntil, Similar: similarService, Scan: libraryService,
		Catalog: catalogStore, Personal: personalService, Listening: listeningService,
		NowPlaying: scrobbleSender,
		Zones:      zonesService, Playback: playbackService, Renderer: trackRenderer,
		ReadArtwork: readArtwork, Artwork: coversStore, Lifecycle: lifecycle,
	})
	identityapi.New(database, guard, assembly.loginThrottle, logger).WithPasswordObserver(subsonic).WithCredentialRevokers(subsonic, tokens.store).WithSessionRevoked(func(userID string) {
		subsonic.Forget(userID)
		lanDevices.SessionRevoked(userID)
		if supervisor != nil {
			supervisor.CancelUser(userID)
		}
	}).Register(mux)
	trial := fillTrial{db: database}
	if l, ok := launcher.(backgroundLauncher); ok {
		trial.api = l.api
		opts := assembly.music
		opts.DataDirectory = ""
		trial.finder = curationMusicBrainz{musicbrainz.New(opts)}
	}
	var lifecycleDone <-chan struct{}
	if lifecycle != nil {
		lifecycleDone = lifecycle.Done()
	}
	return &App{curation: curationHandlers, trial: trial, steward: supervisor, mux: mux, handler: web.WithAPIBuildHeader(httpserver.Compress(httpserver.Middleware(logger, mux))), library: libraryService,
		catalogDone: catalogDone, catalogOrderDone: catalogOrderDone, lifecycleDone: lifecycleDone,
		analysisDone: analysisDone, redoDone: redoDone, tagDone: tagDone, programDone: programDone, modelDone: modelDone, scanSchedulerDone: scanSchedulerDone, recommendationDone: recommendationDone, zonesDone: zonesDone}, nil
}

func pluginRegistrations(items []*plugins.Source) []curation.SourceRegistration {
	reg := make([]curation.SourceRegistration, 0, len(items))
	for _, p := range items {
		var keys []string
		for _, id := range p.Manifest.FileIDs {
			if !slices.Contains(keys, id.Key) {
				keys = append(keys, id.Key)
			}
		}
		reg = append(reg, curation.SourceRegistration{
			FileIDKeys: keys, FileIDs: p,
			Declaration: p.Declaration(), PluginHash: p.SHA256,
			DownloadImage: p.DownloadImage, Covers: p, Lyrics: p, ArtistImages: p, ArtistBios: p, ReleaseDescriptions: p, Tracks: p, Albums: p,
			Unavailable: func(context.Context, string) string { return p.Reason() },
		})
	}
	return reg
}

// InitializeCatalog 在允许扫描与治理写入前短事务登记目标版本，不发现对象或等待回填。
// 数据库或结构错误返回调用方；规范化预检失败只禁用新投影，保留旧服务。
func InitializeCatalog(ctx context.Context, database *sql.DB) error {
	return maintenance.Initialize(ctx, database)
}

// waitClosed 等待 done 关闭。done 已关闭时即使 ctx 也已过期仍算完成，
// 停机等待耗尽期限后不会因 select 随机选中而误记“退出超时”。
func waitClosed(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// WaitForZones 在关闭数据库前等待播放区释放会话并停止定时任务。
func (application *App) WaitForZones(ctx context.Context) error {
	return waitClosed(ctx, application.zonesDone)
}

// WaitForCatalogMaintenance 在关闭数据库前有界等待已取消的后台维护退出。
func (application *App) WaitForCatalogMaintenance(ctx context.Context) error {
	if err := waitClosed(ctx, application.catalogDone); err != nil {
		return err
	}
	select {
	case <-application.lifecycleDone:
		return waitClosed(ctx, application.catalogOrderDone)
	default:
		return nil
	}
}

// Handler 返回带请求 ID 与完成日志的完整请求 handler。
func (application *App) Handler() http.Handler { return application.handler }

// WaitForAnalysis 等待分析工作者退出；生命周期取消会中止正在运行的 ffmpeg 进程组。
func (application *App) WaitForAnalysis(ctx context.Context) error {
	return waitClosed(ctx, application.analysisDone)
}

// WaitForCurationProgram 等待整理工作者与全库重扫阶段机退出。
func (application *App) WaitForCurationProgram(ctx context.Context) error {
	for _, done := range []<-chan struct{}{application.programDone, application.modelDone, application.redoDone, application.tagDone} {
		if err := waitClosed(ctx, done); err != nil {
			return err
		}
	}
	return nil
}

// WaitForScanScheduler 在生命周期取消后等待调度器退出，再等待扫描 worker，避免停机期间新增 worker。
func (application *App) WaitForScanScheduler(ctx context.Context) error {
	if err := waitClosed(ctx, application.scanSchedulerDone); err != nil {
		return err
	}
	return waitClosed(ctx, application.recommendationDone)
}

// WaitForScans 等待所有扫描 worker 退出，或在 ctx 结束时返回其错误。
func (application *App) WaitForScans(ctx context.Context) error {
	return application.library.WaitForScans(ctx)
}

// Degraded 返回数据库不可用时的 handler：健康检查与前端页面照常，/readyz 报告未就绪，所有 /api 请求返回 503。
func Degraded(frontend fs.FS, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	web := httpserver.Frontend(frontend, logger)
	mux.HandleFunc("GET /healthz", httpserver.HealthHandler)
	mux.HandleFunc("GET /readyz", httpserver.ReadyHandler(func() bool { return false }))
	mux.HandleFunc("/sonos/streams", http.NotFound)
	mux.HandleFunc("/sonos/streams/", http.NotFound)
	mux.HandleFunc("/upnp/streams", http.NotFound)
	mux.HandleFunc("/upnp/streams/", http.NotFound)
	httpserver.RegisterAPIFallback(mux, http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable."))
	}))
	mux.Handle("/", web)
	return web.WithAPIBuildHeader(httpserver.Middleware(logger, mux))
}

// artistResolutionAdapter 在身份变更事务内刷新收藏并收尾已并入艺人的建议。
type artistResolutionAdapter struct{}

func (artistResolutionAdapter) RefreshArtistResolution(ctx context.Context, tx *sql.Tx, mapping map[string]string) error {
	if err := personal.RefreshArtistResolution(ctx, tx, mapping); err != nil {
		return err
	}
	return curation.SupersedeMergedArtistSuggestions(ctx, tx, mapping)
}

// ShutdownSteward 在数据库关闭前取消运行并等待内容落库。
func (app *App) ShutdownSteward(ctx context.Context) error {
	if app.steward == nil {
		return nil
	}
	return app.steward.Shutdown(ctx)
}
