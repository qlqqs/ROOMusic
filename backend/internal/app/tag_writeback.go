package app

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/tagwriteback"
)

type tagHandlers struct {
	guard   *identity.Guard
	service *tagwriteback.Service
	runner  *tagwriteback.Runner
}

func (handlers tagHandlers) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/admin/tag-writeback/releases/{id}", handlers.admin(handlers.preview))
	mux.HandleFunc("GET /api/v1/admin/tag-writeback/releases/{id}/state", handlers.admin(handlers.releaseState))
	mux.HandleFunc("POST /api/v1/admin/tag-writeback/summary", handlers.admin(handlers.summary))
	mux.HandleFunc("POST /api/v1/admin/tag-writeback/runs", handlers.admin(handlers.start))
	mux.HandleFunc("GET /api/v1/admin/tag-writeback/runs/{id}", handlers.admin(handlers.get))
	mux.HandleFunc("GET /api/v1/admin/tag-writeback/runs/latest", handlers.admin(handlers.latest))
	mux.HandleFunc("POST /api/v1/admin/tag-writeback/runs/{id}/cancel", handlers.admin(handlers.cancel))
}

func (handlers tagHandlers) admin(handle func(http.ResponseWriter, *http.Request, identity.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := handlers.guard.RequireAdmin(w, r)
		if !ok || (r.Method == http.MethodPost || r.Header.Get("Origin") != "") && !handlers.guard.RequireSameOrigin(w, r) {
			return
		}
		handle(w, r, actor)
	}
}

func decodeTagRequest(w http.ResponseWriter, r *http.Request, destination any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	decoder.DisallowUnknownFields()
	if decoder.Decode(destination) != nil || decoder.Decode(new(any)) != io.EOF {
		httpserver.WriteError(w, r, 400, "invalid_json", i18n.T("请求格式无效。", "The request format is invalid."))
		return false
	}
	return true
}

func respondTag(w http.ResponseWriter, r *http.Request, status int, body any, err error) {
	switch {
	case err == nil:
		httpserver.WriteJSON(w, status, body)
	case errors.Is(err, tagwriteback.ErrInvalidScope):
		httpserver.WriteError(w, r, 400, "invalid_scope", i18n.T("文件标签处理范围无效。", "Invalid file tag scope."))
	case errors.Is(err, tagwriteback.ErrInvalidRun):
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("文件标签任务参数无效。", "Invalid file tag request."))
	case errors.Is(err, tagwriteback.ErrRunning):
		httpserver.WriteError(w, r, 409, "tag_writeback_running", i18n.T("已有文件标签任务正在运行。", "A file tag job is already running."))
	case errors.Is(err, tagwriteback.ErrNoAuthorizedRoot):
		httpserver.WriteError(w, r, 409, "no_authorized_root", i18n.T("尚未允许任何音乐目录写入标签。", "No music folder allows tag writing."))
	case errors.Is(err, sql.ErrNoRows):
		httpserver.WriteError(w, r, 404, "not_found", i18n.T("未找到指定的处理范围或任务。", "The scope or job was not found."))
	default:
		httpserver.WriteError(w, r, 503, "database_unavailable", i18n.T("暂时无法处理文件标签任务。", "File tag jobs are temporarily unavailable."))
	}
}

func (handlers tagHandlers) preview(w http.ResponseWriter, r *http.Request, _ identity.User) {
	detail, err := handlers.service.Detail(r.Context(), r.PathValue("id"))
	respondTag(w, r, 200, detail, err)
}

func (handlers tagHandlers) releaseState(w http.ResponseWriter, r *http.Request, _ identity.User) {
	state, err := handlers.service.ReleaseState(r.Context(), r.PathValue("id"))
	respondTag(w, r, 200, state, err)
}

func (handlers tagHandlers) summary(w http.ResponseWriter, r *http.Request, _ identity.User) {
	var body struct {
		Scope tagwriteback.Scope `json:"scope"`
	}
	if !decodeTagRequest(w, r, &body) {
		return
	}
	summary, err := handlers.service.Summary(r.Context(), body.Scope)
	respondTag(w, r, 200, summary, err)
}

func (handlers tagHandlers) start(w http.ResponseWriter, r *http.Request, actor identity.User) {
	var body struct {
		Kind  string             `json:"kind"`
		Scope tagwriteback.Scope `json:"scope"`
		Key   string             `json:"request_key"`
	}
	if !decodeTagRequest(w, r, &body) {
		return
	}
	run, err := handlers.runner.Start(r.Context(), actor.ID, body.Key, "ui", body.Kind, body.Scope)
	respondTag(w, r, 202, map[string]any{"run": run}, err)
}

func (handlers tagHandlers) get(w http.ResponseWriter, r *http.Request, _ identity.User) {
	run, err := handlers.runner.Get(r.Context(), r.PathValue("id"))
	respondTag(w, r, 200, map[string]any{"run": run}, err)
}

func (handlers tagHandlers) latest(w http.ResponseWriter, r *http.Request, _ identity.User) {
	latest, err := handlers.runner.Latest(r.Context())
	respondTag(w, r, 200, latest, err)
}

func (handlers tagHandlers) cancel(w http.ResponseWriter, r *http.Request, _ identity.User) {
	run, err := handlers.runner.Cancel(r.Context(), r.PathValue("id"))
	respondTag(w, r, 200, map[string]any{"run": run}, err)
}
