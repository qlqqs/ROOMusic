package httpapi

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics/clientevents"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const probeUploadLimit = 4 << 20

// uploadProbeResult 接收页面执行现场检查后的回传：multipart 的 result（JSON）与可选的 screenshot（JPEG）。
func uploadProbeResult(guard *identity.Guard, pages *clientevents.Pages) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !guard.RequireSameOrigin(w, r) {
			return
		}
		user, err := guard.Authenticate(r)
		if err != nil {
			guard.WriteUnauthenticated(w, r)
			return
		}
		result, screenshot, ok := readProbeParts(w, r)
		if !ok {
			httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_probe_result", i18n.T("检查结果无效或超过大小限制。", "The check result is invalid or exceeds the size limit."))
			return
		}
		switch err := pages.Deliver(user.ID, r.PathValue("probe_id"), result, screenshot); {
		case errors.Is(err, clientevents.ErrProbeNotFound):
			httpserver.WriteError(w, r, http.StatusNotFound, "not_found", i18n.T("没有等待中的检查。", "No check is waiting for this result."))
		case err != nil:
			httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_probe_result", i18n.T("检查结果无效或超过大小限制。", "The check result is invalid or exceeds the size limit."))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

func readProbeParts(w http.ResponseWriter, r *http.Request) (result, screenshot []byte, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, probeUploadLimit)
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, nil, false
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return result, screenshot, result != nil
		}
		if err != nil {
			return nil, nil, false
		}
		switch part.FormName() {
		case "result":
			if result != nil {
				return nil, nil, false
			}
			result, ok = readPart(part, clientevents.MaxProbeResult)
		case "screenshot":
			if screenshot != nil {
				return nil, nil, false
			}
			screenshot, ok = readPart(part, clientevents.MaxProbeScreenshot)
		default:
			return nil, nil, false
		}
		if !ok {
			return nil, nil, false
		}
	}
}

func readPart(part *multipart.Part, limit int64) ([]byte, bool) {
	data, err := io.ReadAll(io.LimitReader(part, limit+1))
	return data, err == nil && int64(len(data)) <= limit && len(data) > 0
}
