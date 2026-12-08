package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func (h *Handlers) adminWrite(w http.ResponseWriter, r *http.Request) (identity.User, bool) {
	if !h.guard.RequireSameOrigin(w, r) {
		return identity.User{}, false
	}
	return h.guard.RequireAdmin(w, r)
}

func (h *Handlers) previewRestore(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.guard.RequireAdmin(w, r); !ok {
		return
	}
	preview, err := h.service.PreviewRestore(r.Context(), h.db, r.PathValue("name"))
	if err != nil {
		writeRestoreError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, 200, preview)
}
func (h *Handlers) requestRestore(w http.ResponseWriter, r *http.Request) {
	user, ok := h.adminWrite(w, r)
	if !ok {
		return
	}
	if h.requestRestart == nil {
		httpserver.WriteError(w, r, 503, "restart_unavailable", i18n.T("应用暂时无法重新启动。", "The application cannot restart at this time."))
		return
	}
	at, err := h.service.RequestRestore(r.Context(), h.db, r.PathValue("name"), user.ID)
	if err != nil {
		writeRestoreError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, 202, struct {
		RequestedAt time.Time `json:"requested_at"`
	}{at})
	h.requestRestart()
}

func (h *Handlers) startUpload(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.adminWrite(w, r); !ok {
		return
	}
	msg := i18n.T("备份文件大小无效。", "The backup file size is invalid.")
	fields, ok := decodeBackupObject(w, r, msg)
	if !ok {
		return
	}
	var size int64
	if json.Unmarshal(fields["size_bytes"], &size) != nil || size <= 0 {
		httpserver.WriteError(w, r, 400, "invalid_input", msg)
		return
	}
	u, err := h.service.StartUpload(size)
	if err != nil {
		writeRestoreError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, 201, u)
}
func (h *Handlers) uploadChunk(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.adminWrite(w, r); !ok {
		return
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("上传偏移量无效。", "The upload offset is invalid."))
		return
	}
	err = h.service.WriteUploadChunk(r.PathValue("id"), offset, http.MaxBytesReader(w, r.Body, backup.MaxChunkSize))
	if err != nil {
		writeRestoreError(w, r, err)
		return
	}
	w.WriteHeader(204)
}
func (h *Handlers) completeUpload(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.adminWrite(w, r); !ok {
		return
	}
	file, err := h.service.CompleteUpload(r.Context(), r.PathValue("id"))
	if err != nil {
		writeRestoreError(w, r, err)
		return
	}
	httpserver.WriteJSON(w, 200, file)
}
func (h *Handlers) cancelUpload(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.adminWrite(w, r); !ok {
		return
	}
	if err := h.service.CancelUpload(r.PathValue("id")); err != nil {
		writeRestoreError(w, r, err)
		return
	}
	w.WriteHeader(204)
}

var restoreErrors = map[string]struct {
	status  int
	message i18n.Text
}{
	"backup_busy":             {409, i18n.T("已有备份正在进行。请稍后重试。", "A backup is already in progress. Try again later.")},
	"invalid_backup":          {422, i18n.T("文件不是可用的 ROOMusic 数据库备份。", "The file is not a usable ROOMusic database backup.")},
	"newer_version":           {409, i18n.T("这份备份来自更新版本。请先升级 ROOMusic。", "This backup comes from a newer version. Upgrade ROOMusic first.")},
	"permission":              {409, i18n.T("数据库用户没有重建数据库的权限。", "The database user lacks permission to recreate the database.")},
	"restore_pending":         {409, i18n.T("已有恢复请求。请等待应用重新启动。", "A restore is pending. Wait for the application to restart.")},
	"backup_upload_busy":      {409, i18n.T("已有备份正在上传。请稍后重试。", "A backup upload is in progress. Try again later.")},
	"backup_upload_not_found": {404, i18n.T("上传已结束或已过期。请重新上传。", "The upload has ended or expired. Start a new upload.")},
	"insufficient_storage":    {507, i18n.T("备份目录空间不足。", "The backup folder has insufficient free space.")},
	"offset_mismatch":         {409, i18n.T("上传位置不一致。请重试当前分块。", "The upload offset does not match. Retry the current chunk.")},
	"chunk_too_large":         {413, i18n.T("单次上传不能超过 32 MB。", "Each upload chunk must be at most 32 MB.")},
	"upload_incomplete":       {409, i18n.T("备份尚未上传完成。", "The backup upload is incomplete.")},
	"invalid_input":           {400, i18n.T("上传分块大小无效。", "The upload chunk size is invalid.")},
}

func writeRestoreError(w http.ResponseWriter, r *http.Request, err error) {
	var re *backup.RestoreError
	var be *backup.Error
	var limit *http.MaxBytesError
	var code string
	switch {
	case errors.Is(err, backup.ErrBusy):
		code = "backup_busy"
	case errors.As(err, &limit):
		code = "chunk_too_large"
	case errors.As(err, &re):
		code = re.Reason
	case errors.As(err, &be):
		code = be.Reason
	}
	if mapped, ok := restoreErrors[code]; ok {
		httpserver.WriteError(w, r, mapped.status, code, mapped.message)
		return
	}
	writeBackupMutationError(w, r, err)
}
