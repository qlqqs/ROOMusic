package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func (handlers *Handlers) startScan(responseWriter http.ResponseWriter, request *http.Request) {
	if !handlers.guard.RequireSameOrigin(responseWriter, request) {
		return
	}
	if _, ok := handlers.guard.RequireAdmin(responseWriter, request); !ok {
		return
	}
	options, err := decodeStartScanOptions(responseWriter, request)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_input", i18n.T("扫描模式无效。", "The scan mode is invalid."))
		return
	}
	result, err := handlers.service.StartScan(request.Context(), options)
	switch {
	case errors.Is(err, library.ErrRedoRunning):
		httpserver.WriteError(responseWriter, request, http.StatusConflict, "redo_running", i18n.T("全库重扫正在进行。请等待当前任务结束。", "A full library rescan is in progress. Wait for it to finish."))
		return
	case errors.Is(err, library.ErrInvalidScanMode):
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_input", i18n.T("扫描模式无效。", "The scan mode is invalid."))
		return
	case errors.Is(err, library.ErrCoordinationUnavailable):
		httpserver.WriteError(responseWriter, request, 503, "scan_coordination_unavailable", i18n.T("无法协调扫描任务。", "Couldn't coordinate the scan."))
		return
	case errors.Is(err, library.ErrStartFailed):
		httpserver.WriteError(responseWriter, request, 503, "database_unavailable", i18n.T("无法启动扫描。", "Couldn't start the scan."))
		return
	case err != nil:
		httpserver.WriteError(responseWriter, request, 503, "database_unavailable", i18n.T("无法加载扫描状态。", "Couldn't load scan status."))
		return
	}
	status := http.StatusOK
	if result.Started {
		status = http.StatusAccepted
	}
	httpserver.WriteJSON(responseWriter, status, presentScan(result.Scan, true))
}

// decodeStartScanOptions 允许无请求体或空对象；对象内只接受单个 mode 字段，拒绝重复键和尾随 JSON。
func decodeStartScanOptions(w http.ResponseWriter, r *http.Request) (library.StartOptions, error) {
	options := library.StartOptions{Mode: library.ScanModeIncremental, Trigger: library.ScanTriggerManual}
	if r.Body == nil || r.Body == http.NoBody {
		return options, nil
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		return options, library.ErrInvalidScanMode
	}
	if len(body) == 0 {
		return options, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return options, library.ErrInvalidScanMode
	}
	mode := options.Mode
	if decoder.More() {
		key, err := decoder.Token()
		if err != nil || key != "mode" {
			return options, library.ErrInvalidScanMode
		}
		var requestedMode string
		if err := decoder.Decode(&requestedMode); err != nil || (requestedMode != library.ScanModeIncremental && requestedMode != library.ScanModeFull) || decoder.More() {
			return options, library.ErrInvalidScanMode
		}
		mode = requestedMode
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return options, library.ErrInvalidScanMode
	}
	if _, err := decoder.Token(); err != io.EOF {
		return options, library.ErrInvalidScanMode
	}
	options.Mode = mode
	return options, nil
}

// 扫描记录列表的页大小：默认 20、上限 100。
const (
	defaultScanPageSize = 20
	maxScanPageSize     = 100
)

// listScans 返回扫描记录（仅管理员）：条目与 GET /scans/{id} 相同，按开始时间倒序分页。
func (handlers *Handlers) listScans(responseWriter http.ResponseWriter, request *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(responseWriter, request); !ok {
		return
	}
	page, pageSize, err := httpserver.ParsePagination(request, defaultScanPageSize, maxScanPageSize)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_pagination", i18n.T("分页参数无效。", "The pagination parameters are invalid."))
		return
	}
	result, err := handlers.service.ListScans(request.Context(), page, pageSize)
	if err != nil {
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法加载扫描记录。", "Couldn't load the scan history."))
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, map[string]any{
		"items":      presentScans(result.Items, true),
		"pagination": map[string]any{"page": page, "page_size": pageSize, "total": result.Total},
	})
}

func (handlers *Handlers) scanStatus(responseWriter http.ResponseWriter, request *http.Request) {
	actor, authErr := handlers.guard.Authenticate(request)
	if authErr != nil {
		handlers.guard.WriteUnauthenticated(responseWriter, request)
		return
	}
	scanID := request.PathValue("id")
	if !uuid.Valid(scanID) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_id", i18n.T("扫描标识无效。", "The scan ID is invalid."))
		return
	}
	scan, err := handlers.service.GetScan(request.Context(), scanID)
	if err != nil {
		if errors.Is(err, library.ErrScanNotFound) {
			httpserver.WriteError(responseWriter, request, http.StatusNotFound, "not_found", i18n.T("扫描不存在。", "Scan not found."))
		} else {
			httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法加载扫描状态。", "Couldn't load scan status."))
		}
		return
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, presentScan(scan, actor.Role == "admin"))
}

func (handlers *Handlers) activeScan(responseWriter http.ResponseWriter, request *http.Request) {
	actor, authErr := handlers.guard.Authenticate(request)
	if authErr != nil {
		handlers.guard.WriteUnauthenticated(responseWriter, request)
		return
	}
	scan, err := handlers.service.ActiveScan(request.Context())
	if err != nil {
		httpserver.WriteError(responseWriter, request, 503, "database_unavailable", i18n.T("无法加载扫描状态。", "Couldn't load scan status."))
		return
	}
	var result any
	if scan != nil {
		result = presentScan(*scan, actor.Role == "admin")
	}
	httpserver.WriteJSON(responseWriter, http.StatusOK, map[string]any{"scan": result})
}

func (handlers *Handlers) cancelScan(responseWriter http.ResponseWriter, request *http.Request) {
	if !handlers.guard.RequireSameOrigin(responseWriter, request) {
		return
	}
	actor, ok := handlers.guard.RequireAdmin(responseWriter, request)
	if !ok {
		return
	}
	id := request.PathValue("id")
	if !uuid.Valid(id) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_id", i18n.T("扫描标识无效。", "The scan ID is invalid."))
		return
	}
	result, err := handlers.service.CancelScan(request.Context(), id, actor.ID)
	switch {
	case errors.Is(err, library.ErrScanNotFound):
		httpserver.WriteError(responseWriter, request, 404, "not_found", i18n.T("扫描不存在。", "Scan not found."))
		return
	case errors.Is(err, library.ErrDiagnosticsUnavailable):
		httpserver.WriteError(responseWriter, request, 503, "database_unavailable", i18n.T("无法加载扫描诊断。", "Couldn't load the scan diagnostics."))
		return
	case err != nil:
		httpserver.WriteError(responseWriter, request, 503, "database_unavailable", i18n.T("无法取消扫描。", "Couldn't cancel the scan."))
		return
	}
	status := http.StatusOK
	if result.Requested {
		status = http.StatusAccepted
	}
	httpserver.WriteJSON(responseWriter, status, presentScan(result.Scan, true))
}

func (handlers *Handlers) diagnostics(responseWriter http.ResponseWriter, request *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(responseWriter, request); !ok {
		return
	}
	scanID := request.PathValue("id")
	if !uuid.Valid(scanID) {
		httpserver.WriteError(responseWriter, request, http.StatusBadRequest, "invalid_id", i18n.T("扫描标识无效。", "The scan ID is invalid."))
		return
	}
	page, err := handlers.service.Diagnostics(request.Context(), scanID)
	switch {
	case errors.Is(err, library.ErrScanNotFound):
		httpserver.WriteError(responseWriter, request, http.StatusNotFound, "not_found", i18n.T("扫描不存在。", "Scan not found."))
		return
	case errors.Is(err, library.ErrDiagnosticsUnavailable):
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_unavailable", i18n.T("无法加载扫描诊断。", "Couldn't load the scan diagnostics."))
		return
	case errors.Is(err, library.ErrQuery):
		httpserver.WriteError(responseWriter, request, 503, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable."))
		return
	case err != nil:
		httpserver.WriteError(responseWriter, request, http.StatusServiceUnavailable, "database_error", i18n.T("无法加载扫描诊断。", "Couldn't load the scan diagnostics."))
		return
	}
	httpserver.WriteJSON(responseWriter, 200, map[string]any{"items": page.Items, "summary": page.Summary})
}

// 所有扫描响应共用角色 presenter；普通成员不获得根的身份或名称。
func presentScan(scan library.Scan, admin bool) any {
	var root any
	if scan.RootProgress != nil {
		r := scan.RootProgress
		value := map[string]any{"index": r.Index, "total": r.Total}
		if admin {
			value["id"] = r.ID
			value["name"] = r.Name
		}
		root = value
	}
	return struct {
		library.Scan
		Root any `json:"root_progress"`
	}{Scan: scan, Root: root}
}
func presentScans(scans []library.Scan, admin bool) []any {
	result := make([]any, 0, len(scans))
	for _, scan := range scans {
		result = append(result, presentScan(scan, admin))
	}
	return result
}
func (handlers *Handlers) scanReport(w http.ResponseWriter, r *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(w, r); !ok {
		return
	}
	id := r.PathValue("id")
	if !uuid.Valid(id) {
		httpserver.WriteError(w, r, 400, "invalid_id", i18n.T("扫描标识无效。", "The scan ID is invalid."))
		return
	}
	page, pageSize, err := httpserver.ParsePagination(r, defaultScanPageSize, maxScanPageSize)
	if err != nil {
		httpserver.WriteError(w, r, 400, "invalid_pagination", i18n.T("分页参数无效。", "The pagination parameters are invalid."))
		return
	}
	report, err := handlers.service.GetScanReport(r.Context(), id, page, pageSize)
	switch {
	case errors.Is(err, library.ErrScanNotFound):
		httpserver.WriteError(w, r, 404, "not_found", i18n.T("扫描不存在。", "Scan not found."))
	case errors.Is(err, library.ErrReportLegacy):
		httpserver.WriteError(w, r, 404, "scan_report_not_available", i18n.T("此次扫描没有报告。", "This scan has no report."))
	case errors.Is(err, library.ErrReportPending):
		httpserver.WriteError(w, r, 409, "scan_report_not_ready", i18n.T("扫描报告尚未完成。", "The scan report is not ready yet."))
	case errors.Is(err, library.ErrReportUnavailable):
		httpserver.WriteError(w, r, 503, "scan_report_unavailable", i18n.T("扫描结果已保留。无法生成报告。", "The scan results were kept. The report could not be generated."))
	case err != nil:
		httpserver.WriteError(w, r, 503, "database_unavailable", i18n.T("无法加载扫描报告。", "Couldn't load the scan report."))
	default:
		httpserver.WriteJSON(w, 200, report)
	}
}
