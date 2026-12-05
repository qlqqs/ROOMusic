package httpapi

import (
	"errors"
	"net/http"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func (handlers *Handlers) rootImage(w http.ResponseWriter, r *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(w, r); !ok {
		return
	}
	id, ok := rootIDFromPath(w, r)
	if !ok {
		return
	}
	img, err := handlers.service.LibraryThumbnail(r.Context(), id, r.URL.Query().Get("path"))
	switch {
	case errors.Is(err, library.ErrInvalidLibraryPath):
		httpserver.WriteError(w, r, 400, "invalid_library_path", i18n.Zh("请输入相对于曲库根目录的路径。"))
	case errors.Is(err, library.ErrLibraryPathNotFound):
		httpserver.WriteError(w, r, 404, "not_found", i18n.Zh("图片不存在。"))
	case errors.Is(err, library.ErrInvalidLibraryFile):
		httpserver.WriteError(w, r, 422, "invalid_file", i18n.Zh("无法解析文件内容。"))
	case err != nil:
		handlers.writeRootOperationError(w, r, err)
	default:
		w.Header().Set("Cache-Control", "private, max-age=300")
		w.Header().Set("Content-Type", img.MIME)
		_, _ = w.Write(img.Data)
	}
}
