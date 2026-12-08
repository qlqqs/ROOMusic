// Package upload 管理管理员上传的清单、暂存文件及发布状态。
package upload

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const MaxChunkSize = 32 << 20

type Manifest struct {
	RootID  string        `json:"root_id"`
	Folders []FolderInput `json:"folders"`
}
type FolderInput struct {
	Name  *string     `json:"name"`
	Files []FileInput `json:"files"`
}

// 显式 null 表示零散文件组，漏传 name 则是清单格式错误。
func (f *FolderInput) UnmarshalJSON(data []byte) error {
	var group struct {
		Name  json.RawMessage `json:"name"`
		Files []FileInput     `json:"files"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&group); err != nil {
		return err
	}
	if group.Name == nil {
		return errInvalid
	}
	if err := json.Unmarshal(group.Name, &f.Name); err != nil {
		return err
	}
	f.Files = group.Files
	return nil
}

type FileInput struct {
	RelativePath string `json:"relative_path"`
	Size         int64  `json:"size"`
}

func (f *FileInput) UnmarshalJSON(data []byte) error {
	var input struct {
		RelativePath string `json:"relative_path"`
		Size         *int64 `json:"size"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return err
	}
	if input.Size == nil {
		return errInvalid
	}
	f.RelativePath = input.RelativePath
	f.Size = *input.Size
	return nil
}

type Target struct {
	RootID         string `json:"root_id"`
	Name           string `json:"name"`
	Path           string `json:"path"`
	Writable       bool   `json:"writable"`
	AvailableBytes int64  `json:"available_bytes"`
}

// TokenRef 记录建批时使用的令牌标识与名称。
type TokenRef struct {
	ID   string
	Name string
}

type BatchInfo struct {
	TokenName  *string    `json:"token_name"`
	RootID     *string    `json:"root_id"`
	RootName   *string    `json:"root_name"`
	ID         string     `json:"id"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	FinishedAt *time.Time `json:"finished_at"`
	ScanID     *string    `json:"scan_id"`
	ScanStatus *string    `json:"scan_status"`
}
type Batch struct {
	BatchInfo
	Folders []Folder `json:"folders"`
}
type Folder struct {
	ID         string  `json:"id"`
	Name       *string `json:"name"`
	Status     string  `json:"status"`
	TrackCount int     `json:"track_count"`
	TotalBytes int64   `json:"total_bytes"`
	Files      []File  `json:"files"`
}
type File struct {
	ID           string  `json:"id"`
	RelativePath string  `json:"relative_path"`
	Size         int64   `json:"size"`
	Received     int64   `json:"received"`
	State        string  `json:"state"`
	Error        *string `json:"error"`
}
type RecentItem struct {
	LooseCount   int `json:"loose_count"`
	SkippedCount int `json:"skipped_count"`
	BatchInfo
	FolderNames []string `json:"folder_names"`
	TrackCount  int      `json:"track_count"`
	FailedCount int      `json:"failed_count"`
}
type RecentPage struct {
	Items      []RecentItem `json:"items"`
	Pagination struct {
		Page     int `json:"page"`
		PageSize int `json:"page_size"`
		Total    int `json:"total"`
	} `json:"pagination"`
}

type Error struct {
	Code    string
	Message i18n.Text
	Offset  int64
}

func (e *Error) Error() string { return e.Message.Zh }

var (
	errInvalid     = &Error{Code: "invalid_input", Message: i18n.T("上传清单、路径或文件大小无效。", "The upload manifest, path, or file size is invalid.")}
	errUnavailable = &Error{Code: "upload_unwritable", Message: i18n.T("无法写入上传目录。", "Couldn't write to the upload folder.")}
	errSpace       = &Error{Code: "insufficient_space", Message: i18n.T("上传目录空间不足。", "There is not enough space in the upload folder.")}
	errDisabled    = &Error{Code: "root_disabled", Message: i18n.T("所选音乐目录已停用、移除或更改路径。", "The selected music folder was disabled, removed, or moved to a different path.")}
	errClosed      = &Error{Code: "upload_state_conflict", Message: i18n.T("上传状态已变化。", "The upload status has changed.")}
	errMissing     = &Error{Code: "not_found", Message: i18n.T("此上传任务不存在。", "This upload was not found.")}
	errChunkSize   = &Error{Code: "chunk_too_large", Message: i18n.T("分块超过 32 MiB。", "The upload chunk exceeds 32 MiB.")}
)
