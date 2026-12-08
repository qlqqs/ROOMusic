package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/library/upload"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// TokenCaller 是经 Bearer 令牌认证的调用者。
type TokenCaller struct {
	User      identity.User
	TokenID   string
	TokenName string
	CanUpload bool
}

// TokenAuthenticator 在认证失败时写出 HTTP 响应。
type TokenAuthenticator interface {
	Authenticate(http.ResponseWriter, *http.Request) (TokenCaller, bool)
}

type uploadRoutes struct {
	*upload.Service
	guard  *identity.Guard
	tokens TokenAuthenticator
}

func RegisterUploads(mux *http.ServeMux, service *upload.Service, guard *identity.Guard, tokens TokenAuthenticator) {
	routes := uploadRoutes{service, guard, tokens}
	const base = "/api/v1/library/uploads"
	for _, collection := range []string{base, base + "/{$}"} {
		mux.HandleFunc("POST "+collection, routes.handle(201, routes.create))
		mux.HandleFunc("GET "+collection, routes.handle(200, routes.recent))
	}
	mux.HandleFunc("GET "+base+"/targets", routes.handle(200, routes.targets))
	mux.HandleFunc("GET "+base+"/{batch}", routes.handle(200, routes.batch))
	mux.HandleFunc("DELETE "+base+"/{batch}", routes.handle(200, routes.cancel))
	mux.HandleFunc("DELETE "+base+"/{batch}/folders/{folder}", routes.handle(200, routes.cancel))
	mux.HandleFunc("PUT "+base+"/{batch}/files/{file}", routes.handle(200, routes.chunk))
}

func (routes uploadRoutes) authenticate(w http.ResponseWriter, r *http.Request) (string, *upload.TokenRef, bool) {
	if _, hasAuthorization := r.Header["Authorization"]; hasAuthorization {
		caller, ok := routes.tokens.Authenticate(w, r)
		if !ok {
			return "", nil, false
		}
		if caller.User.Role != "admin" {
			httpserver.WriteError(w, r, http.StatusForbidden, "forbidden", i18n.T("此操作需要管理员权限。", "This action requires administrator permissions."))
			return "", nil, false
		}
		if !caller.CanUpload {
			httpserver.WriteError(w, r, http.StatusForbidden, "forbidden", i18n.T("此令牌没有上传权限。", "This token doesn't have upload permission."))
			return "", nil, false
		}
		return caller.User.ID, &upload.TokenRef{ID: caller.TokenID, Name: caller.TokenName}, true
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !routes.guard.RequireSameOrigin(w, r) {
		return "", nil, false
	}
	actor, ok := routes.guard.RequireAdmin(w, r)
	return actor.ID, nil, ok
}

type uploadAction func(*http.Request, string, *upload.TokenRef) (any, error)

func (routes uploadRoutes) handle(status int, action uploadAction) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, source, ok := routes.authenticate(w, r)
		if !ok {
			return
		}
		for _, field := range []string{"batch", "folder", "file"} {
			if id := r.PathValue(field); id != "" {
				if !uuid.Valid(id) {
					httpserver.WriteError(w, r, 400, "invalid_id", i18n.T("上传标识无效。", "The upload ID is invalid."))
					return
				}
				r.SetPathValue(field, strings.ToLower(id))
			}
		}
		limit := int64(1 << 20)
		if r.Method == http.MethodPut {
			limit = upload.MaxChunkSize
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		result, err := action(r, actor, source)
		if err != nil {
			writeUploadError(w, r, err)
			return
		}
		httpserver.WriteJSON(w, status, result)
	}
}

func writeUploadError(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		if r.Method == http.MethodPut {
			httpserver.WriteError(w, r, 413, "chunk_too_large", i18n.T("分块超过 32 MiB。", "The upload chunk exceeds 32 MiB."))
		} else {
			httpserver.WriteError(w, r, 413, "manifest_too_large", i18n.T("上传清单过大。", "The upload manifest is too large."))
		}
		return
	}
	var known *upload.Error
	if !errors.As(err, &known) {
		httpserver.WriteError(w, r, 503, "database_unavailable", i18n.T("上传服务暂不可用。", "The upload service is temporarily unavailable."))
		return
	}
	status := 400
	switch known.Code {
	case "root_disabled", "upload_state_conflict":
		status = 409
	case "offset_conflict":
		httpserver.WriteErrorDetails(w, r, 409, known.Code, known.Message, map[string]string{"offset": strconv.FormatInt(known.Offset, 10)})
		return
	case "not_found":
		status = 404
	case "upload_unwritable":
		status = 503
	case "insufficient_space":
		status = 507
	case "chunk_too_large":
		status = 413
	case "unsupported_media_type":
		status = 415
	}
	httpserver.WriteError(w, r, status, known.Code, known.Message)
}

func decodeUpload(r *http.Request, value any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(value)
	if err == nil {
		err = decoder.Decode(new(any))
		if err == io.EOF {
			return nil
		}
	}
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		return err
	}
	return &upload.Error{Code: "invalid_json", Message: i18n.T("请求格式无效。", "The request format is invalid.")}
}

func (routes uploadRoutes) targets(r *http.Request, _ string, _ *upload.TokenRef) (any, error) {
	items, err := routes.Targets(r.Context())
	return struct {
		Items []upload.Target `json:"items"`
	}{items}, err
}
func (routes uploadRoutes) recent(r *http.Request, _ string, _ *upload.TokenRef) (any, error) {
	page := int64(1)
	if r.URL.Query().Has("page") {
		var err error
		page, err = strconv.ParseInt(r.URL.Query().Get("page"), 10, 32)
		if err != nil || page < 1 {
			return nil, &upload.Error{Code: "invalid_input", Message: i18n.T("页码无效。", "The page number is invalid.")}
		}
	}
	return routes.Recent(r.Context(), int(page))
}
func (routes uploadRoutes) batch(r *http.Request, _ string, _ *upload.TokenRef) (any, error) {
	return routes.Get(r.Context(), r.PathValue("batch"))
}
func (routes uploadRoutes) create(r *http.Request, actor string, source *upload.TokenRef) (any, error) {
	var manifest upload.Manifest
	if err := decodeUpload(r, &manifest); err != nil {
		return nil, err
	}
	return routes.Create(r.Context(), actor, source, manifest)
}
func (routes uploadRoutes) chunk(r *http.Request, _ string, _ *upload.TokenRef) (any, error) {
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "application/octet-stream" {
		return nil, &upload.Error{Code: "unsupported_media_type", Message: i18n.T("上传分块须使用二进制格式。", "Upload chunks must use binary format.")}
	}
	offset, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		return nil, &upload.Error{Code: "invalid_input", Message: i18n.T("分块偏移无效。", "The upload chunk offset is invalid.")}
	}
	chunk, err := io.ReadAll(r.Body)
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			return nil, err
		}
		return nil, &upload.Error{Code: "invalid_input", Message: i18n.T("无法读取上传分块。", "Couldn't read the upload chunk.")}
	}
	return routes.Put(r.Context(), r.PathValue("batch"), r.PathValue("file"), offset, chunk)
}
func (routes uploadRoutes) cancel(r *http.Request, _ string, _ *upload.TokenRef) (any, error) {
	return routes.Cancel(r.Context(), r.PathValue("batch"), r.PathValue("folder"))
}
