package httpapi

import (
	"errors"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/segmentio/encoding/json"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics/clientevents"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func uploadClientEvents(guard *identity.Guard, events *clientevents.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !guard.RequireSameOrigin(w, r) {
			return
		}
		user, err := guard.Authenticate(r)
		if err != nil {
			guard.WriteUnauthenticated(w, r)
			return
		}
		batch, ok := decodeClientEvents(w, r)
		if !ok {
			return
		}
		err = events.Record(r.Context(), user.ID, guard.OriginTrusted(r, batch.Page.Origin), batch)
		switch {
		case errors.Is(err, clientevents.ErrInvalid):
			httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_client_events", i18n.T("页面诊断事件无效。", "The page diagnostic events are invalid."))
		case err != nil:
			httpserver.WriteError(w, r, http.StatusServiceUnavailable, "diagnostics_unavailable", i18n.T("暂时无法保存页面诊断事件。", "Page diagnostic events cannot be saved right now."))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

// clientEventsLimit 是单批上限（字节）；前端 recorder.ts 的 BATCH_BYTES 比它小，留出 page 与外壳。
const clientEventsLimit = 1 << 20

// decodeClientEvents 不用通用的 httpserver.DecodeCommand：标准库 JSON 按大小写不敏感匹配字段名，
// 而这里的事件结构由前端生成、字段固定，大小写不同的键按未知字段拒绝，避免同一字段两种写法入库。
func decodeClientEvents(w http.ResponseWriter, r *http.Request) (clientevents.Batch, bool) {
	var batch clientevents.Batch
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, clientEventsLimit))
	if err == nil && utf8.Valid(raw) && httpserver.UniqueJSONObject(raw) == nil {
		_, err = json.Parse(raw, &batch, json.DisallowUnknownFields|json.DontMatchCaseInsensitiveStructFields)
		if err == nil {
			return batch, true
		}
	}
	httpserver.WriteError(w, r, http.StatusBadRequest, "invalid_json", i18n.T("请求格式无效或内容超过大小限制。", "The request format is invalid or the request exceeds the size limit."))
	return batch, false
}
