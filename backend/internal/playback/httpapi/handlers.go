// Package httpapi 是播放能力的 REST 传输层：可渲染格式表与后台音频分析的设置和进度。
// 曲目音频经播放区与服务端渲染交付，不在这里直出。
package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/playback"
)

// Handlers 汇集播放相关的 HTTP handler。
type Handlers struct {
	guard    *identity.Guard
	service  *playback.Service
	logger   *slog.Logger
	settings *playback.AnalysisSettings
	progress playback.AnalysisProgressProvider
}

// Options 注入后台分析进度。
type Options struct {
	AnalysisSettings *playback.AnalysisSettings
	AnalysisProgress playback.AnalysisProgressProvider
}

// New 返回播放 handler。
func New(guard *identity.Guard, service *playback.Service, logger *slog.Logger, options Options) *Handlers {
	return &Handlers{
		guard: guard, service: service, logger: logger,
		progress: options.AnalysisProgress, settings: options.AnalysisSettings,
	}
}

// Register 在 mux 上注册播放路由。GET 路由同时匹配 HEAD。
func (handlers *Handlers) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/playback/formats", handlers.formats)
	mux.HandleFunc("GET /api/v1/admin/audio-analysis/settings", handlers.analysisSettings)
	mux.HandleFunc("PUT /api/v1/admin/audio-analysis/settings", handlers.analysisSettings)
	mux.HandleFunc("GET /api/v1/audio-analysis/progress", handlers.analysisProgress)
}

type formatDTO struct {
	SourceKind string `json:"source_kind"`
	Codec      string `json:"codec"`
	// Delivery 是交付方式：original 直出原文件，derived 经服务端处理；MIMEType 与 Codecs 描述交给浏览器的表示。
	Delivery string  `json:"delivery"`
	MIMEType string  `json:"mime_type"`
	Codecs   *string `json:"codecs"`
}

type formatsResponse struct {
	Items []formatDTO `json:"items"`
}

// codecsValue 把空的 codecs 参数表示为 JSON null。
func codecsValue(codecs string) *string {
	if codecs == "" {
		return nil
	}
	return &codecs
}

func (handlers *Handlers) formats(responseWriter http.ResponseWriter, request *http.Request) {
	if _, err := handlers.guard.Authenticate(request); err != nil {
		handlers.guard.WriteUnauthenticated(responseWriter, request)
		return
	}
	table := handlers.service.Formats()
	items := make([]formatDTO, 0, len(table))
	for _, format := range table {
		items = append(items, formatDTO{
			SourceKind: format.SourceKind, Codec: format.Codec, Delivery: string(format.Delivery),
			MIMEType: format.MIMEType, Codecs: codecsValue(format.Codecs),
		})
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, formatsResponse{Items: items})
}
