package app

import (
	"database/sql"
	"log/slog"
	"net/http"

	backuptools "github.com/qlqq/roomusic/backend/internal/backup/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	governancetools "github.com/qlqq/roomusic/backend/internal/catalog/governance/stewardtools"
	catalogtools "github.com/qlqq/roomusic/backend/internal/catalog/stewardtools"
	curationtools "github.com/qlqq/roomusic/backend/internal/curation/stewardtools"
	dsptools "github.com/qlqq/roomusic/backend/internal/dspsettings/stewardtools"
	identitytools "github.com/qlqq/roomusic/backend/internal/identity/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/library"
	librarytools "github.com/qlqq/roomusic/backend/internal/library/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/listening"
	listeningtools "github.com/qlqq/roomusic/backend/internal/listening/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/operations"
	operationtools "github.com/qlqq/roomusic/backend/internal/operations/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/personal"
	personaltools "github.com/qlqq/roomusic/backend/internal/personal/stewardtools"
	diagnostictools "github.com/qlqq/roomusic/backend/internal/platform/diagnostics/stewardtools"
	playbacktools "github.com/qlqq/roomusic/backend/internal/playback/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/steward/apitools"
	"github.com/qlqq/roomusic/backend/internal/steward/memory"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/skills"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
	"github.com/qlqq/roomusic/backend/internal/steward/web"
	tagtools "github.com/qlqq/roomusic/backend/internal/tagwriteback/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/zones"
	zonestools "github.com/qlqq/roomusic/backend/internal/zones/stewardtools"
)

type stewardToolServices struct {
	database        *sql.DB
	mux             *http.ServeMux
	logger          *slog.Logger
	scans           *library.Service
	kinds           []operations.Kind
	records         *operations.Reader
	zones           *zones.Service
	history         *listening.Service
	personalLibrary *personal.Service
	webService      *web.Service
	memories        *memory.Store
	cancelUser      func(string)
}

func (services stewardToolServices) definitions(configuration *stewardConfig, reads *governance.Store) []tool.Definition {
	var artwork governancetools.ArtworkStore
	names := stewardPreviewNames{db: services.database}
	catalogStore := catalog.NewStore(services.database)
	if configuration != nil {
		if configuration.catalog != nil {
			catalogStore = configuration.catalog
		}
		artwork = configuration.artwork
		names.devices, names.backups = configuration.devices, configuration.backups
	}
	definitions := catalogtools.StewardTools(catalogStore, reads)
	definitions = append(definitions, governancetools.StewardToolsWithArtwork(services.database, artistResolutionAdapter{}, artwork)...)
	definitions = append(definitions, operationtools.RevertTools(services.database, services.kinds...)...)
	definitions = append(definitions, librarytools.StewardTools(services.scans)...)
	definitions = append(definitions, librarytools.BrowseTools(services.scans)...)
	definitions = append(definitions, skills.Tool(), runtime.AskUserTool())
	if configuration != nil {
		definitions = append(definitions, services.configuredTools(configuration)...)
	}
	definitions = append(definitions, apitools.Definitions(services.mux, services.logger, catalogtools.NameAdoptionPreview(catalog.NewStore(services.database)), names)...)
	definitions = append(definitions, operationtools.StewardTools(services.database, services.records, services.kinds...)...)
	definitions = append(definitions, zonestools.StewardTools(services.zones, catalog.NewStore(services.database))...)
	definitions = append(definitions, listeningtools.StewardTools(services.history)...)
	definitions = append(definitions, personaltools.StewardTools(services.personalLibrary)...)
	definitions = append(definitions, services.webService.StewardTools()...)
	definitions = append(definitions, services.memories.StewardTools()...)
	return definitions
}

func (services stewardToolServices) configuredTools(configuration *stewardConfig) []tool.Definition {
	var definitions []tool.Definition
	if configuration.tagJobs != nil {
		definitions = append(definitions, tagtools.StewardTools(configuration.tags, configuration.tagJobs)...)
	}
	if configuration.recommendations != nil {
		definitions = append(definitions, recommendationTools(services.database, configuration.recommendations, configuration.audio)...)
	}
	if configuration.matcher != nil {
		definitions = append(definitions, curationtools.MatchReleaseExternal(configuration.matcher))
	}
	if configuration.writer != nil {
		definitions = append(definitions, curationtools.RegroupLocalFiles(configuration.writer))
	}
	if configuration.tavilyEndpoint != "" {
		services.webService.WithTavily(configuration.tavilyEndpoint, configuration.mockHost)
	}
	if configuration.covers != nil {
		services.webService.WithCovers(configuration.covers)
	}
	if configuration.music != nil {
		services.webService.WithMusic(configuration.music)
		if configuration.sources != nil {
			services.webService.WithReleaseSnapshots(configuration.sources.VisitMusicBrainzReleaseSnapshots)
		}
	}
	if configuration.reports != nil {
		definitions = append(definitions, configuration.reports.Tools()...)
	}
	definitions = append(definitions, librarytools.ConfigTools(services.scans, services.logger)...)
	definitions = append(definitions, diagnostictools.StewardTools(configuration.diagnostics)...)
	definitions = append(definitions, diagnostictools.ClientPageTools(configuration.clientPages)...)
	definitions = append(definitions, backuptools.StewardTools(configuration.backups, services.database, services.logger)...)
	definitions = append(definitions, identitytools.StewardTools(services.database, services.logger, services.cancelUser, configuration.forgetPassword)...)
	definitions = append(definitions, playbacktools.StewardTools(configuration.audio, catalog.NewStore(services.database), configuration.progress)...)
	definitions = append(definitions, zonestools.SettingsTools(services.zones, services.logger)...)
	definitions = append(definitions, dsptools.StewardTools(configuration.dsp, services.zones, services.logger)...)
	return definitions
}
