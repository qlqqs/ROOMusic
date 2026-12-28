// Package apicontract 提供后端接口和管家工具共用的固定参数取值。
package apicontract

import "time"

// 冲突类别按外部匹配页的展示顺序排列。
func ConflictCategories() []string {
	return []string{"structure", "duration", "text", "identifier", "grouping", "other"}
}

const (
	ConflictOpen      = "open"
	ConflictDismissed = "dismissed"
)

func ConflictStates() []string { return []string{ConflictOpen, ConflictDismissed} }

// 来源还没有识别结论时的状态：查询出错（已停下，每天再试一次）、等待重试、本地线索不足。
const (
	UnresolvedQueryError   = "query_error"
	UnresolvedTryLater     = "try_later"
	UnresolvedUnidentified = "unidentified"
)

func UnresolvedStates() []string {
	return []string{UnresolvedQueryError, UnresolvedTryLater, UnresolvedUnidentified}
}

// UnresolvedReasons 是查询失败的原因，由识别队列写入 retry.reason。source_unavailable 表示来源本身连不上，
// request_failed 表示来源对别的请求正常，只有这张发行的请求一直失败。
func UnresolvedReasons() []string {
	return []string{"source_unavailable", "request_failed", "rate_limited", "invalid_response", "invalid_query", "fingerprint_failed", "internal_error"}
}

// DismissRelease 是忽略范围：确认整张发行与所有外部来源都不匹配。省略范围时只针对一个来源的当前结论。
const DismissRelease = "release"

const (
	RequeryAll       = "all"
	RequeryUnsettled = "unsettled"
)

const (
	JudgementUnsettled = "unsettled"
	JudgementAll       = "all"
)

type JudgementRedoResult struct {
	Count    int `json:"count"`
	Reopened int `json:"reopened"`
	Rejudged int `json:"rejudged"`
}

// RequeryCounts 中 All 和 Excluded 合计为所有可见且可整理的发行数。
type RequeryCounts struct {
	Unsettled int `json:"unsettled"`
	All       int `json:"all"`
	Excluded  int `json:"excluded"`
}

const RelaxedMatchAll = "all"

func RelaxedMatchScopes() []string { return []string{RelaxedMatchAll, "version_uncertain"} }

const CorrectionActive = "active"
const CorrectionRetryAll = "all"

func CorrectionStates() []string { return []string{CorrectionActive, "inactive"} }

const (
	CorrectionInactiveReasonReverted     = "reverted"
	CorrectionInactiveReasonManual       = "manual"
	CorrectionInactiveReasonLocalChanged = "local_changed"
	CorrectionInactiveReasonBasisInvalid = "basis_invalid"
	CorrectionInactiveReasonSuperseded   = "superseded"
)

const (
	CorrectionRevertAll     = "all"
	CorrectionRevertRelease = "release"
	CurationRevertBatch     = "batch"
	CurationRevertProvider  = "provider"
)

func CorrectionRevertScopes() []string {
	return []string{CorrectionRevertAll, CorrectionRevertRelease, ""}
}

func CurationRevertKinds() []string { return []string{CurationRevertBatch, CurationRevertProvider} }

const (
	MusicBrainz = "musicbrainz"
	Wikidata    = "wikidata"

	MatchedNameTitle       = "title"
	MatchedNameAlbumArtist = "album_artist"
	MatchedNameArtist      = "artist"
	ArtistMediaBio         = "bio"
	ArtistMediaImage       = "image"
)

func MatchedNameFields() []string {
	return []string{MatchedNameTitle, MatchedNameAlbumArtist, MatchedNameArtist}
}

func ArtistLinkSources() []string  { return []string{MusicBrainz, Wikidata} }
func ArtistBioLanguages() []string { return []string{"zh", "en"} }
func ArtistMediaFields() []string  { return []string{ArtistMediaBio, ArtistMediaImage} }

const (
	RedoKeepSettled = "keep_settled"
	RedoSettled     = "redo_settled"
)

type RedoStage struct {
	Reason    string `json:"reason,omitempty"`
	ReasonEn  string `json:"reason_en,omitempty"`
	Name      string `json:"name"`
	State     string `json:"state"`
	Remaining *int   `json:"remaining"`
}

type RedoRun struct {
	BackupName *string     `json:"backup_name"`
	Reset      *RedoReset  `json:"reset"`
	ID         string      `json:"id"`
	Mode       string      `json:"mode"`
	State      string      `json:"state"`
	Stage      string      `json:"stage"`
	StageIndex int         `json:"stage_index"`
	Stages     []RedoStage `json:"stages"`
	Reason     *string     `json:"reason"`
	Skipped    []string    `json:"skipped"`
	StartedAt  time.Time   `json:"started_at"`
	FinishedAt *time.Time  `json:"finished_at"`
}

type RedoReset struct {
	Reverted int                `json:"reverted"`
	Failed   []RedoResetFailure `json:"failed"`
}

type RedoResetFailure struct {
	Type  string `json:"type"`
	Code  string `json:"code"`
	Count int    `json:"count"`
}

type RedoRunResult struct {
	Run *RedoRun `json:"run"`
}

type RedoAvailability struct {
	Available bool    `json:"available"`
	Reason    *string `json:"reason"`
}

type RedoPreview struct {
	Reset struct {
		Operations int `json:"operations"`
	} `json:"reset"`
	Backup      RedoAvailability `json:"backup"`
	Corrections struct {
		Scopes int `json:"scopes"`
	} `json:"corrections"`
	Query struct {
		RequeryCounts
		RedoAvailability
	} `json:"query"`
	Judgement struct {
		Unsettled   int            `json:"unsettled"`
		All         int            `json:"all"`
		ByKind      map[string]int `json:"by_kind"`
		Untraceable int            `json:"untraceable"`
	} `json:"judgement"`
	Model RedoAvailability `json:"model"`
	Run   *RedoRun         `json:"run"`
}

type RejudgeProgress struct {
	Waiting    int `json:"waiting"`
	Unchanged  int `json:"unchanged"`
	Replaced   int `json:"replaced"`
	Superseded int `json:"superseded"`
	Failed     int `json:"failed"`
}
