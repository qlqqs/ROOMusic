package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func (handlers *Handlers) listFolders(responseWriter http.ResponseWriter, request *http.Request) {
	if _, ok := handlers.guard.RequireAdmin(responseWriter, request); !ok {
		return
	}
	query := request.URL.Query()
	var listing library.FolderListing
	var err error
	if query.Has("root_id") {
		rootID := query.Get("root_id")
		if !uuid.Valid(rootID) {
			httpserver.WriteError(responseWriter, request, 400, "invalid_id", i18n.T("目录标识无效。", "The music folder ID is invalid."))
			return
		}
		root, loadErr := library.LoadRootLocation(request.Context(), handlers.database, strings.ToLower(rootID))
		if errors.Is(loadErr, library.ErrRootNotFound) {
			httpserver.WriteError(responseWriter, request, 404, "not_found", i18n.T("目录不存在。", "Music folder not found."))
			return
		}
		if loadErr != nil {
			httpserver.WriteError(responseWriter, request, 503, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable."))
			return
		}
		listing, err = library.ListFoldersWithin(query.Get("path"), root.Path, handlers.reservedPaths, 2000)
	} else {
		listing, err = library.ListFolders(query.Get("path"), handlers.reservedPaths, 2000)
	}
	if err != nil {
		var permissionError *library.FolderPermissionError
		if errors.As(err, &permissionError) {
			details := map[string]string{"uid": strconv.Itoa(permissionError.UID), "gid": strconv.Itoa(permissionError.GID)}
			if permissionError.Deployment != "" {
				details["deployment"] = permissionError.Deployment
			}
			httpserver.WriteErrorDetails(responseWriter, request, 400, "library_folder_permission_denied",
				i18n.T("没有读取此文件夹的权限。", "No permission to read this folder."), details)
			return
		}
		httpserver.WriteError(responseWriter, request, 400, "invalid_library_path", i18n.T("无法打开此文件夹。", "Couldn't open this folder."))
		return
	}

	paths := make([]string, 0, len(listing.Items)+1)
	paths = append(paths, listing.Path)
	for _, item := range listing.Items {
		paths = append(paths, item.Path)
	}
	rows, err := handlers.database.QueryContext(request.Context(), "SELECT path FROM library_roots WHERE path = ANY($1::text[])", paths)
	if err != nil {
		httpserver.WriteError(responseWriter, request, 503, "database_unavailable", i18n.T("服务暂时不可用。", "The service is temporarily unavailable."))
		return
	}
	defer rows.Close()
	registered := make(map[string]bool, len(paths))
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			httpserver.WriteError(responseWriter, request, 503, "database_error", i18n.T("无法加载目录。", "Couldn't load the music folder."))
			return
		}
		registered[path] = true
	}
	if err := rows.Err(); err != nil {
		httpserver.WriteError(responseWriter, request, 503, "database_error", i18n.T("无法加载目录。", "Couldn't load the music folder."))
		return
	}
	listing.Registered = registered[listing.Path]
	for index := range listing.Items {
		listing.Items[index].Registered = registered[listing.Items[index].Path]
	}
	httpserver.WriteJSON(responseWriter, 200, listing)
}
