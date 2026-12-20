package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// StewardGrouping 的 directory 和文件路径均相对于曲库根；CUE 使用音频父文件路径。
type StewardGrouping struct {
	RootID    string              `json:"root_id"`
	Directory string              `json:"directory"`
	Albums    []StewardGroupAlbum `json:"albums"`
}
type StewardGroupAlbum struct {
	Files []StewardGroupFile `json:"files"`
}
type StewardGroupFile struct {
	Path   string          `json:"path"`
	Disc   int             `json:"disc,omitempty"`
	Track  int             `json:"track,omitempty"`
	Tracks []LocalPosition `json:"tracks,omitempty"`
}
type GroupingRelease struct {
	ID    string `json:"release_id"`
	Title string `json:"title"`
}

const allMembersStableSQL = `NOT EXISTS(SELECT FROM unnest($1::uuid[]) member(id) WHERE NOT EXISTS(SELECT FROM curation_stable_releases r WHERE r.id=member.id))`

func (in *StewardGrouping) normalize() error {
	if !uuid.Valid(in.RootID) {
		return operations.Invalid("invalid_input", i18n.T("根目录 ID 无效", "The library root ID is invalid"))
	}
	in.RootID = strings.ToLower(in.RootID)
	if in.Directory == "" {
		in.Directory = "."
	}
	if !fs.ValidPath(in.Directory) || strings.ContainsRune(in.Directory, 0) {
		return operations.Invalid("invalid_grouping", i18n.T("目录必须是根内的相对路径", "The folder path must be relative to the library root"))
	}
	return nil
}

func (in StewardGrouping) scopeSeeds(ctx context.Context, tx *sql.Tx) ([]string, error) {
	if in.Directory != "." {
		return modelStrings(tx.QueryContext(ctx, `WITH audio AS (
 SELECT m.release_id,scan_path_directory(t.audio_path) AS dir
 FROM scan_track_paths t JOIN media m ON m.id=t.medium_id
 WHERE t.root_id=$1 AND starts_with(t.audio_path,$2||'/'))
 SELECT DISTINCT release_id::text FROM audio WHERE dir=$2 OR NOT EXISTS(SELECT FROM audio WHERE dir=$2)
 ORDER BY 1`, in.RootID, in.Directory))
	}

	// 库根可能混放无关散曲，只从方案点名的音频文件开始查找。
	var paths []string
	for _, album := range in.Albums {
		for _, file := range album.Files {
			if path.Dir(file.Path) != in.Directory {
				return nil, operations.Invalid("invalid_grouping", i18n.Tf("文件 %q 不在目录 %q 下", "File %q is not in folder %q", file.Path, in.Directory))
			}
			paths = append(paths, file.Path)
		}
	}
	if len(paths) == 0 {
		return nil, missingGroupingPlan()
	}
	return modelStrings(tx.QueryContext(ctx, `SELECT DISTINCT m.release_id::text
 FROM scan_track_paths t JOIN media m ON m.id=t.medium_id
 WHERE t.root_id=$1 AND scan_same_directory(scan_path_directory(t.audio_path),'') AND t.audio_path=ANY($2::text[])
 ORDER BY 1`, in.RootID, paths))
}

// 只沿已连接的发行继续找同目录及兄弟目录，直至多目录发行也完全覆盖。
func (in StewardGrouping) scope(ctx context.Context, tx *sql.Tx) (localAlbum, error) {
	seeds, err := in.scopeSeeds(ctx, tx)
	if err != nil {
		return localAlbum{}, err
	}
	if len(seeds) == 0 {
		return localAlbum{}, operations.NotFound("not_found", i18n.T("目录中没有已扫描的音频文件", "The folder contains no scanned audio files"))
	}
	for {
		data, err := readLocalScopeData(ctx, tx, seeds, nil)
		if err != nil {
			return localAlbum{}, err
		}
		if in.Directory == "." {
			data.mergeGroups()
		}
		scopes := data.scopes(seeds, true)
		if len(scopes) == 0 {
			return localAlbum{}, operations.Invalid("invalid_grouping", i18n.T("目录中的发行没有可归组的曲目", "The releases in this folder have no tracks that can be regrouped"))
		}
		if len(scopes) > 1 {
			return localAlbum{}, disconnectedGrouping(scopes)
		}
		a := scopes[0]
		for _, id := range seeds {
			if !slices.Contains(a.ReleaseIDs, id) {
				return localAlbum{}, ungroupableRelease(ctx, tx, id)
			}
		}
		if slices.Equal(seeds, a.ReleaseIDs) {
			return a, nil
		}
		seeds = a.ReleaseIDs
	}
}

func disconnectedGrouping(scopes []localAlbum) error {
	var zh, en []string
	for i, a := range scopes {
		var releasesZh, releasesEn, dirsZh, dirsEn []string
		for _, r := range a.Releases {
			releasesZh = append(releasesZh, fmt.Sprintf("《%s》(%s)", r.displayTitle, r.ID))
			releasesEn = append(releasesEn, fmt.Sprintf("%q (%s)", r.displayTitle, r.ID))
		}
		for _, dir := range a.Directories {
			if dir == "." {
				dirsZh = append(dirsZh, "库根")
				dirsEn = append(dirsEn, "library root")
			} else {
				dirsZh = append(dirsZh, dir)
				dirsEn = append(dirsEn, dir)
			}
		}
		zh = append(zh, fmt.Sprintf("第 %d 组 %s，目录 %s", i+1, strings.Join(releasesZh, "、"), strings.Join(dirsZh, "、")))
		en = append(en, fmt.Sprintf("Group %d contains %s in %s", i+1, strings.Join(releasesEn, ", "), strings.Join(dirsEn, ", ")))
	}
	return operations.Invalid("invalid_grouping", i18n.T(
		fmt.Sprintf("目录中的发行分属 %d 个互不相连的范围。%s。各范围之间不共享目录，也没有在同一父目录下共享专辑标签或首轨艺人", len(scopes), strings.Join(zh, "；")),
		fmt.Sprintf("The releases in this folder form %d disconnected groups. %s. The groups share no folder and have no matching album tag or first-track artist under the same parent folder", len(scopes), strings.Join(en, ". ")),
	))
}

func ungroupableRelease(ctx context.Context, tx *sql.Tx, id string) error {
	var title string
	err := tx.QueryRowContext(ctx, `SELECT title FROM releases WHERE id=$1`, id).Scan(&title)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if title == "" {
		return operations.Invalid("invalid_grouping", i18n.Tf("目录含有无法归组的发行 %s", "This folder contains release %s, which cannot be regrouped", id))
	}
	return operations.Invalid("invalid_grouping", i18n.Tf("目录含有无法归组的发行《%s》(%s)", "This folder contains release %q (%s), which cannot be regrouped", title, id))
}

func (in StewardGrouping) plan(ctx context.Context, tx *sql.Tx) (localAlbum, []groupPlacement, error) {
	var running bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM scan_runs WHERE status='running')`).Scan(&running); err != nil {
		return localAlbum{}, nil, err
	}
	if running {
		return localAlbum{}, nil, operations.Conflict("scan_running", i18n.T("曲库扫描进行中", "A library scan is in progress"))
	}
	a, err := in.scope(ctx, tx)
	if err != nil {
		return a, nil, err
	}
	var stable bool
	if err := tx.QueryRowContext(ctx, `SELECT `+allMembersStableSQL, a.ReleaseIDs).Scan(&stable); err != nil {
		return a, nil, err
	}
	if !stable {
		return a, nil, operations.Conflict("not_stable", i18n.T("目录内的发行尚未完成稳定性确认", "The releases in this folder are still being checked for stability"))
	}
	var protectedZh, protectedEn []string
	loose := map[string]bool{}
	for _, r := range a.Releases {
		if r.Protected {
			var reasonsZh, reasonsEn []string
			for _, reason := range r.protection {
				reasonsZh = append(reasonsZh, reason.Zh)
				reasonsEn = append(reasonsEn, reason.En)
			}
			protectedZh = append(protectedZh, fmt.Sprintf("%s《%s》：%s", r.ID, r.displayTitle, strings.Join(reasonsZh, "、")))
			protectedEn = append(protectedEn, fmt.Sprintf("Release %s %q is protected (%s)", r.ID, r.displayTitle, strings.Join(reasonsEn, ", ")))
		}
		for _, t := range r.Tracks {
			if t.Root != in.RootID {
				return a, nil, operations.Invalid("invalid_grouping", i18n.T("连通范围跨越曲库根目录", "The files to be grouped span multiple library roots"))
			}
		}
		if r.Kind == "loose_unknown" && len(r.Tracks) == 1 {
			loose[r.Tracks[0].Path] = true
		}
	}
	if len(protectedZh) > 0 {
		return a, nil, operations.Conflict("protected", i18n.T(
			strings.Join(protectedZh, "；")+"。请先用 revert_operation 撤销相应操作",
			strings.Join(protectedEn, ". ")+". Undo the corresponding actions first",
		))
	}
	var group LocalGroup
	paths := map[string]string{}
	for _, album := range in.Albums {
		var files []LocalGroupFile
		for _, file := range album.Files {
			id := operations.Fingerprint([]string{in.RootID, file.Path})
			paths[id] = file.Path
			files = append(files, LocalGroupFile{FileID: id, LocalPosition: LocalPosition{Disc: file.Disc, Track: file.Track}, Tracks: file.Tracks})
		}
		group.Albums = append(group.Albums, struct {
			Files []LocalGroupFile `json:"files"`
		}{files})
	}
	placements, err := a.checkedGrouping(&group, paths)
	if err != nil {
		return a, nil, err
	}
	for _, album := range in.Albums {
		for _, file := range album.Files {
			if loose[file.Path] && len(album.Files) > 1 {
				return a, nil, operations.Invalid("invalid_grouping", i18n.Tf("散曲 %q 不能与其他文件归为一张专辑", "Standalone track %q cannot be grouped with other files into one album", file.Path))
			}
		}
	}
	return a, placements, nil
}

func (w *Writer) PreviewStewardGrouping(ctx context.Context, in StewardGrouping) ([]GroupingRelease, error) {
	if err := in.normalize(); err != nil {
		return nil, err
	}
	tx, err := w.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	a, _, err := in.plan(ctx, tx)
	if err != nil {
		return nil, err
	}
	releases := make([]GroupingRelease, 0, len(a.Releases))
	for _, r := range a.Releases {
		releases = append(releases, GroupingRelease{r.ID, r.displayTitle})
	}
	return releases, tx.Commit()
}

func (w *Writer) SubmitStewardGrouping(ctx context.Context, in StewardGrouping, confirmedBy, key, requestID string, origin operations.Origin) (operations.Result, error) {
	if err := in.normalize(); err != nil {
		return operations.Result{}, err
	}
	key, ok := operations.NormalizeKey(key)
	if !ok || !uuid.Valid(confirmedBy) || (origin.Source != "chat" && origin.Source != "mcp") {
		return operations.Result{}, operations.Invalid("invalid_input", i18n.T("确认者、来源或幂等键无效", "The confirming user, source, or idempotency key is invalid"))
	}
	origin.ConfirmedBy = strings.ToLower(confirmedBy)
	spec := operations.Spec{ActorID: confirmedBy, Type: groupKind, Key: key, RequestID: requestID, Origin: &origin, Fingerprint: operations.Fingerprint([]any{groupKind, in})}
	type receipt struct {
		OperationID string      `json:"operation_id"`
		Message     i18n.Stored `json:"message"`
	}
	result, err := operations.Run(ctx, w.db, spec, func(ctx context.Context, tx *sql.Tx, id string) (operations.Outcome, error) {
		var out operations.Outcome
		admin, err := identity.IsEnabledAdmin(ctx, tx, confirmedBy)
		if err != nil {
			return out, err
		}
		if !admin {
			return out, operations.Conflict("permission_denied", i18n.T("需要启用的管理员确认", "Confirmation from an active administrator is required"))
		}
		if err := governance.LockCatalogWrites(ctx, tx); err != nil {
			return out, err
		}
		// 扫描先对 scan_runs 做 FOR UPDATE，再领取确认窗口并登记扫描。提交前阻止这个启动序列。
		if _, err := tx.ExecContext(ctx, "LOCK TABLE scan_runs IN EXCLUSIVE MODE NOWAIT"); err != nil {
			var failure interface{ SQLState() string }
			if errors.As(err, &failure) && failure.SQLState() == "55P03" {
				return out, operations.Conflict("scan_running", i18n.T("曲库扫描进行中", "A library scan is in progress"))
			}
			return out, err
		}
		a, rows, err := in.plan(ctx, tx)
		if err != nil {
			return out, err
		}
		lock, err := governance.LockAutoRelease(ctx, tx, a.ReleaseIDs[0])
		if err != nil {
			return out, err
		}
		out, err = saveLocalGrouping(ctx, tx, lock, id, a, rows, true)
		if err != nil {
			return out, err
		}
		for _, rid := range a.ReleaseIDs {
			out.Targets = append(out.Targets, operations.Target{Type: operations.TargetRelease, ID: rid})
		}
		out.Response = receipt{id, i18n.Stored(i18n.T("下一次扫描完成后生效，可用 list_library_directory 确认", "The change takes effect after the next scan. Use list_library_directory to check it."))}
		out.AfterCommit = w.groupingConfirmation(ctx)
		return out, nil
	})
	if err != nil {
		return result, err
	}
	var saved receipt
	if err = json.Unmarshal(result.Response, &saved); err != nil {
		return result, err
	}
	result.Response, err = json.Marshal(map[string]string{"operation_id": saved.OperationID, "message": saved.Message.In(i18n.FromContext(ctx))})
	return result, err
}

func (w *Writer) WithGroupingConfirmation(start func(context.Context) error) *Writer {
	w.confirmGrouping = start
	return w
}

func (w *Writer) groupingConfirmation(ctx context.Context) func() {
	if w == nil || w.confirmGrouping == nil {
		return nil
	}
	return func() {
		if err := w.confirmGrouping(ctx); err != nil {
			w.logger.WarnContext(ctx, "归组已保存，启动确认扫描失败", "error", err)
		}
	}
}
