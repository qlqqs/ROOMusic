package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/reports"
)

func (h *Handlers) WithReports(service *reports.Service, diagnosisPrompt string) {
	h.reports = service
	h.diagnosisSuffix = "\n" + diagnosisPrompt
}

func (h *Handlers) report(w http.ResponseWriter, r *http.Request, user identity.User) {
	id, ok := conversationID(w, r)
	if !ok {
		return
	}
	var row json.RawMessage
	var err error
	if r.Method == http.MethodGet {
		row, err = h.reports.Read(r.Context(), id, user.ID)
	} else {
		row, err = h.reports.Mark(r.Context(), id, user.ID, strings.HasSuffix(r.URL.Path, "/opened"))
	}
	if errors.Is(err, sql.ErrNoRows) {
		httpserver.WriteError(w, r, 404, "not_found", i18n.T("找不到可执行此操作的问题报告。", "No matching issue report for this action."))
		return
	}
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, 200, row)
}
