// Package httpapi 提供当前成员的 DSP 资源接口，不持有播放区状态。
package httpapi

import (
	"errors"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/dspsettings"
	"github.com/qlqq/roomusic/backend/internal/dspsettings/irload"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

type Handlers struct {
	guard     *identity.Guard
	service   *dspsettings.Service
	irDeleter IRDeleter
}

func New(guard *identity.Guard, service *dspsettings.Service, options ...Option) *Handlers {
	h := &Handlers{guard: guard, service: service}
	for _, option := range options {
		option(h)
	}
	return h
}

func (h *Handlers) Register(mux *http.ServeMux) {
	h.route(mux, "GET /api/v1/me/dsp/ir-files", false, h.listIRs)
	h.route(mux, "POST /api/v1/me/dsp/ir-files", true, h.uploadIR)
	h.route(mux, "PATCH /api/v1/me/dsp/ir-files/{id}", true, h.renameIR)
	h.route(mux, "DELETE /api/v1/me/dsp/ir-files/{id}", true, h.deleteIR)
	h.route(mux, "GET /api/v1/me/dsp/opra/search", false, h.search)
	h.route(mux, "GET /api/v1/me/dsp/opra/products/{id}", false, h.product)
	h.route(mux, "POST /api/v1/me/dsp/peq/import", true, h.importPEQ)
	h.route(mux, "POST /api/v1/me/dsp/peq/response", true, h.response)
	h.route(mux, "GET /api/v1/me/dsp/peq-presets", false, h.presets)
	h.route(mux, "POST /api/v1/me/dsp/peq-presets", true, h.createPreset)
	h.route(mux, "PATCH /api/v1/me/dsp/peq-presets/{id}", true, h.updatePreset)
	h.route(mux, "DELETE /api/v1/me/dsp/peq-presets/{id}", true, h.deletePreset)
}

func (h *Handlers) route(mux *http.ServeMux, pattern string, write bool, handler func(http.ResponseWriter, *http.Request, string)) {
	mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if write && !h.guard.RequireSameOrigin(w, r) {
			return
		}
		user, err := h.guard.Authenticate(r)
		if err != nil {
			h.guard.WriteUnauthenticated(w, r)
			return
		}
		handler(w, r, user.ID)
	})
}

func respond(w http.ResponseWriter, r *http.Request, status int, result any, err error) {
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, status, result)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := http.StatusInternalServerError, "internal", i18n.T("DSP 设置暂时不可用。", "DSP settings are temporarily unavailable.")
	var cfg *irload.CFGError
	switch {
	case errors.As(err, &cfg):
		status, code, message = http.StatusBadRequest, "ir_cfg_invalid", i18n.Tf("CFG 文件第 %d 行的格式无效。", "Line %d of the CFG file has an invalid format.", cfg.Line)
	case errors.Is(err, irload.ErrTooLarge):
		status, code, message = http.StatusRequestEntityTooLarge, "ir_too_large", i18n.T("IR 文件或解码结果超过大小限制。", "The IR file or its decoded data exceeds the size limit.")
	case errors.Is(err, irload.ErrFormatUnsupported):
		status, code, message = http.StatusBadRequest, "ir_format_unsupported", i18n.T("不支持此 IR 文件的格式。", "This IR file format is not supported.")
	case errors.Is(err, irload.ErrDecodeFailed):
		status, code, message = http.StatusBadRequest, "ir_decode_failed", i18n.T("无法解码 IR 文件。", "Couldn't decode the IR file.")
	case errors.Is(err, dspsettings.ErrIRLimitReached):
		status, code, message = http.StatusConflict, "ir_limit_reached", i18n.T("最多保存 50 个 IR 文件。请先删除部分文件。", "You can save up to 50 IR files. Delete some files first.")
	case errors.Is(err, dspsettings.ErrInvalidInput), errors.Is(err, zones.ErrInvalidInput):
		status, code, message = http.StatusBadRequest, "invalid_input", i18n.T("请求参数无效。", "The request parameters are invalid.")
	case errors.Is(err, dspsettings.ErrNotFound), errors.Is(err, zones.ErrNotFound):
		status, code, message = http.StatusNotFound, "not_found", i18n.T("内容不存在。", "The requested content was not found.")
	case errors.Is(err, dspsettings.ErrImportEmpty):
		status, code, message = http.StatusBadRequest, "peq_import_empty", i18n.T("没有可导入的滤波段。", "No filter bands are available to import.")
	case errors.Is(err, dspsettings.ErrPresetNameTaken):
		status, code, message = http.StatusConflict, "peq_preset_name_taken", i18n.T("预设名称已存在。", "This preset name is already in use.")
	case errors.Is(err, dspsettings.ErrPresetLimit):
		status, code, message = http.StatusConflict, "peq_preset_limit", i18n.T("最多保存 200 个预设。请先删除部分预设。", "You can save up to 200 presets. Delete some presets first.")
	}
	httpserver.WriteError(w, r, status, code, message)
}
