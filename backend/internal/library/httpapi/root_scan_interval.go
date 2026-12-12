package httpapi

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func (handlers *Handlers) saveRootScanInterval(w http.ResponseWriter, r *http.Request) {
	if !handlers.guard.RequireSameOrigin(w, r) {
		return
	}
	if _, ok := handlers.guard.RequireAdmin(w, r); !ok {
		return
	}
	id, ok := rootIDFromPath(w, r)
	if !ok {
		return
	}
	var minutes int
	if !decodeRootSetting(w, r, "poll_interval_minutes", &minutes) {
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("定时扫描间隔无效。", "The scheduled scan interval is invalid."))
		return
	}
	if err := handlers.service.SavePollInterval(r.Context(), id, minutes); err != nil {
		handlers.writeRootOperationError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, 200, map[string]int{"poll_interval_minutes": minutes})
}

func (handlers *Handlers) saveRootTagWriteback(w http.ResponseWriter, r *http.Request) {
	if !handlers.guard.RequireSameOrigin(w, r) {
		return
	}
	if _, ok := handlers.guard.RequireAdmin(w, r); !ok {
		return
	}
	id, ok := rootIDFromPath(w, r)
	if !ok {
		return
	}
	var enabled *bool
	if !decodeRootSetting(w, r, "enabled", &enabled) || enabled == nil {
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("标签写入设置无效。", "Invalid tag writeback setting."))
		return
	}
	if err := handlers.service.SaveTagWriteback(r.Context(), id, *enabled); err != nil {
		handlers.writeRootOperationError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, 200, map[string]bool{"enabled": *enabled})
}

func decodeRootSetting(w http.ResponseWriter, r *http.Request, name string, value any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return false
	}
	key, err := decoder.Token()
	if err != nil || key != name {
		return false
	}
	if err := decoder.Decode(value); err != nil {
		return false
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') {
		return false
	}
	_, err = decoder.Token()
	return err == io.EOF
}
