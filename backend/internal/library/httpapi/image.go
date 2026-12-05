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
		httpserver.WriteError(w, r, 400, "invalid_library_path", i18n.T("请输入相对于曲库根目录的路径。", "Enter a path relative to the library root folder."))
	case errors.Is(err, library.ErrLibraryPathNotFound):
		httpserver.WriteError(w, r, 404, "not_found", i18n.T("图片不存在。", "Image not found."))
	case errors.Is(err, library.ErrInvalidLibraryFile):
		httpserver.WriteError(w, r, 422, "invalid_file", i18n.T("无法解析文件内容。", "Couldn't read the contents of the file."))
	case err != nil:
		handlers.writeRootOperationError(w, r, err)
	default:
		w.Header().Set("Cache-Control", "private, max-age=300")
		w.Header().Set("Content-Type", img.MIME)
		_, _ = w.Write(img.Data)
	}
}
