// Package stewardtools 将治理执行器适配成管家工具，审批由调用入口负责。
package stewardtools

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const idSchema = `{"type":"string","minLength":36,"maxLength":36}`
const revisionSchema = `{"type":"integer","minimum":1,"maximum":9007199254740990}`
const basisSchema = `{"type":"object","additionalProperties":false,"required":["source","note"],"properties":{"source":{"type":"string","enum":["local","external","mixed"]},"note":{"type":"string","maxLength":4096}}}`
const scopeProperties = `"mode":{"type":"string","enum":["aliases","albums"]},"name_key_ids":{"type":"array","items":` + idSchema + `},"group_ids":{"type":"array","items":` + idSchema + `}`

type ArtworkStore interface {
	Exists(string) bool
	BindManualRef(context.Context, *sql.Tx, string) (bool, error)
}

type adapter struct {
	artwork     ArtworkStore
	bindArtwork governance.ArtworkBinder
	db          *sql.DB
	reads       *governance.Store
	catalog     *catalog.Store
	artists     *governance.ArtistGovernance
}

type command struct {
	kind, fingerprint string
	execute           operations.Executor
}

type input struct {
	Reason string `json:"reason"`
	Basis  struct {
		Note string `json:"note"`
	} `json:"basis"`
	Outcome struct {
		Kind   string `json:"kind"`
		Source string `json:"source"`
	} `json:"outcome"`
	TrackID          string                                    `json:"track_id"`
	ReleaseID        string                                    `json:"release_id"`
	GroupID          string                                    `json:"group_id"`
	ArtistID         string                                    `json:"artist_id"`
	ExpectedRevision int64                                     `json:"expected_revision"`
	Changes          map[string]governance.RawCorrectionChange `json:"changes"`
	Mode             string                                    `json:"mode"`
	Action           string                                    `json:"action"`
	Issue            string                                    `json:"issue"`
	BasisToken       string                                    `json:"basis_token"`
	SourceReleaseID  string                                    `json:"source_release_id"`
	TargetReleaseID  string                                    `json:"target_release_id"`
	Token            string                                    `json:"token"`
	SourceRevision   int64                                     `json:"source_revision"`
	Preview          string                                    `json:"preview"`
}

// StewardTools 复用 HTTP 的请求语义及执行器；路径标识放入工具参数。
func StewardTools(db *sql.DB, resolution governance.ArtistResolutionRefresher) []tool.Definition {
	return StewardToolsWithArtwork(db, resolution, nil)
}

func StewardToolsWithArtwork(db *sql.DB, resolution governance.ArtistResolutionRefresher, store ArtworkStore) []tool.Definition {
	a := adapter{artwork: store, db: db, reads: governance.NewStore(db), catalog: catalog.NewStore(db), artists: governance.NewArtistGovernance(resolution)}
	if store != nil {
		a.bindArtwork = store.BindManualRef
	}
	release := `"release_id":` + idSchema + `,"expected_revision":` + revisionSchema
	mergePair := `"target_release_id":` + idSchema + `,"source_release_id":` + idSchema
	artist := `"artist_id":` + idSchema + `,"expected_revision":` + revisionSchema
	changeSchema := func(fields []catalog.CorrectableField) string {
		properties := map[string]any{}
		for _, field := range fields {
			modes := []string{"set", "clear"}
			if !field.Required {
				modes = append(modes, "null")
			}
			properties[field.Name] = map[string]any{"type": "object", "additionalProperties": false, "required": []string{"mode"}, "properties": map[string]any{"mode": map[string]any{"type": "string", "enum": modes}, "value": map[string]any{}}}
		}
		raw, _ := json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "properties": properties})
		return string(raw)
	}
	definitions := []tool.Definition{
		a.write("correct_track", "修正曲目字段。set 提供字段值，null 设为空，clear 清除人工修正。expected_revision 来自 get_track。", release+`,"track_id":`+idSchema+`,"changes":`+changeSchema(catalog.EditableTrackFields), `"release_id","track_id","expected_revision","changes"`, true),
		a.write("correct_release", "修正专辑字段。changes 中每个字段使用 set/value、null 或 clear；revision 来自 get_release。", release+`,"changes":`+changeSchema(catalog.EditableReleaseFields), `"release_id","expected_revision","changes"`, true),
		a.write("change_release_group", "调整版本归组。action=join 时提供 group_id；detach 时不提供 group_id。", release+`,"action":{"type":"string","enum":["join","detach"]},"group_id":`+idSchema, `"release_id","expected_revision","action"`, true),
		a.write("set_default_release", "设置专辑默认版本；release_id 为 null 时恢复自动选择，expected_revision 是组版本号。", `"group_id":`+idSchema+`,"expected_revision":`+revisionSchema+`,"release_id":{}`, `"group_id","expected_revision","release_id"`, true),
		a.write("review_release_issue", "核对或取消核对问题。review 必须提供 get_release_issues 返回的 basis 令牌到 basis_token；unreview 不提供令牌。标为已核对时由后端生成 keep，可用 outcome.source 选择外部对照来源。", release+`,"issue":{"type":"string"},"action":{"type":"string","enum":["review","unreview"]},"basis_token":{"type":"string"},"reason":{"type":"string","maxLength":1000}`, `"release_id","expected_revision","issue","action"`, true),
		a.write("claim_release", "把旧版本人工修改认领到当前版本。先用 preview_release_claim 取得 preview 令牌和双方 revision。", release+`,"source_release_id":`+idSchema+`,"source_revision":`+revisionSchema+`,"preview":{"type":"string","minLength":1}`, `"release_id","expected_revision","source_release_id","source_revision","preview"`, true),
		a.write("merge_releases", "把来源发行的全部碟并入目标发行。先用 preview_release_merge 展示碟序、隐藏项目和收藏去向，取得用户确认后传回 token。", mergePair+`,"token":{"type":"string","minLength":1}`, `"target_release_id","source_release_id","token"`, true),
		a.write("merge_artists", "把 source_artist_id 并入 artist_id，提供双方版本号。可以从操作记录撤销。", artist+`,"source_artist_id":`+idSchema+`,"source_expected_revision":`+revisionSchema, `"artist_id","expected_revision","source_artist_id","source_expected_revision"`, true),
		a.write("split_artist", "按别名或专辑拆分艺人；先预览，把返回的 basis 令牌放入 basis_token。target=new 新建或 restore 恢复。不可撤销。", artist+`,`+scopeProperties+`,"basis_token":{"type":"string","minLength":64,"maxLength":64},"target":{"type":"object","additionalProperties":false,"required":["kind"],"properties":{"kind":{"type":"string","enum":["new","restore"]},"display_name":{"type":"string"},"artist_id":`+idSchema+`,"expected_revision":`+revisionSchema+`}}`, `"artist_id","expected_revision","mode","name_key_ids","basis_token","target"`, false),
		a.write("rename_artist", "修改艺人主名；mode=set 时提供 name，auto 时省略 name。可以从操作记录撤销。", artist+`,"mode":{"type":"string","enum":["set","auto"]},"name":{"type":"string"}`, `"artist_id","expected_revision","mode"`, true),
		a.write("ignore_artist_candidate", "忽略或恢复艺人候选提示，提供双方版本号和明确的名字键对。可以从操作记录撤销。", artist+`,"other_artist_id":`+idSchema+`,"other_expected_revision":`+revisionSchema+`,"ignored":{"type":"boolean"},"key_pairs":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["left_key_id","right_key_id"],"properties":{"left_key_id":`+idSchema+`,"right_key_id":`+idSchema+`}}}`, `"artist_id","expected_revision","other_artist_id","other_expected_revision","ignored","key_pairs"`, true),
	}
	definitions = append(definitions,
		a.read("preview_release_merge", "预览两个发行整张并入后的碟序、隐藏项目与收藏转移数，返回确认时需要的 token。", mergePair, `"target_release_id","source_release_id"`),
		a.read("preview_release_claim", "只读预览旧版本认领到新版本，返回迁移条目、preview 令牌和双方 revision。", `"release_id":`+idSchema+`,"source_release_id":`+idSchema, `"release_id","source_release_id"`),
		a.read("preview_artist_split", "只读预览艺人拆分范围，返回 basis 令牌；写工具使用 basis_token 传回。", `"artist_id":`+idSchema+`,`+scopeProperties, `"artist_id","mode","name_key_ids"`))
	return definitions
}

func schema(properties, required string) json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` + properties + `},"required":[` + required + `]}`)
}
func (a adapter) write(name, description, properties, required string, reversible bool) tool.Definition {
	switch name {
	case "correct_release", "correct_track":
		properties += `,"outcome":` + tool.EditOutcomeSchema
	case "review_release_issue":
		properties += `,"outcome":` + tool.KeepOutcomeSchema
	case "rename_artist", "set_default_release":
		properties += `,"outcome":` + tool.SetOutcomeSchema
	}
	return tool.Definition{Name: name, Description: description, MinRole: tool.RoleAdmin, Scope: tool.ScopeShared, Revertible: reversible, Untrusted: true,
		Input: schema(properties+`,"basis":`+basisSchema, required), Output: json.RawMessage(`{"type":"object"}`),
		Preview: func(ctx context.Context, caller tool.Caller, raw json.RawMessage) (tool.Preview, error) {
			if _, err := a.command(name, raw); err != nil {
				return tool.Preview{}, failure(err)
			}
			p, err := a.preview(ctx, name, raw)
			return p, failure(err)
		},
		Handler: func(ctx context.Context, caller tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			c, err := a.command(name, raw)
			if err != nil {
				return nil, failure(err)
			}
			result, err := operations.Run(ctx, a.db, operations.Spec{ActorID: caller.User.ID, Type: c.kind, Key: caller.IdempotencyKey, Fingerprint: c.fingerprint, RequestID: caller.RequestID,
				Origin: &operations.Origin{Source: caller.Source, ConversationID: caller.ConversationID, PlanID: caller.PlanID, Mode: caller.Mode, TokenID: caller.TokenID}}, c.execute)
			if err != nil {
				return nil, failure(err)
			}
			if name == "merge_releases" {
				// 管家用顶层 operation_id 将已确认的方案项关联到操作记录。
				var response struct {
					OperationID string                     `json:"operation_id"`
					Release     governance.MergeReleaseRef `json:"release"`
				}
				if err := json.Unmarshal(result.Response, &response); err != nil {
					return nil, err
				}
				response.OperationID = result.OperationID
				return json.Marshal(response)
			}
			return result.Response, nil
		}}
}
func (a adapter) read(name, description, properties, required string) tool.Definition {
	return tool.Definition{Name: name, Description: description, MinRole: tool.RoleAdmin, Scope: tool.ScopeRead, Untrusted: true, Input: schema(properties, required), Output: json.RawMessage(`{"type":"object"}`), Handler: func(ctx context.Context, _ tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
		var p input
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		var result any
		var err error
		switch name {
		case "preview_release_merge":
			result, err = a.reads.PreviewReleaseMerge(ctx, strings.ToLower(p.TargetReleaseID), strings.ToLower(p.SourceReleaseID))
		case "preview_release_claim":
			if !uuid.Valid(p.ReleaseID) || !uuid.Valid(p.SourceReleaseID) || strings.EqualFold(p.ReleaseID, p.SourceReleaseID) {
				return nil, invalid()
			}
			result, err = a.reads.PreviewClaim(ctx, strings.ToLower(p.SourceReleaseID), strings.ToLower(p.ReleaseID))
		case "preview_artist_split":
			if !uuid.Valid(p.ArtistID) {
				return nil, invalid()
			}
			var scope governance.ArtistSplitScope
			_ = json.Unmarshal(raw, &scope)
			if err = scope.Normalize(); err == nil {
				result, err = governance.PreviewArtistSplit(ctx, a.db, strings.ToLower(p.ArtistID), scope)
			}
		}
		if err != nil {
			return nil, failure(err)
		}
		return json.Marshal(result)
	}}
}
func invalid() error { return &tool.Error{Code: tool.CodeInvalidInput, Message: "工具输入无效"} }
func failure(err error) error {
	if err == nil {
		return nil
	}
	var t *tool.Error
	if errors.As(err, &t) {
		return err
	}
	if errors.Is(err, catalog.ErrReleaseNotFound) || errors.Is(err, catalog.ErrReleaseGroupNotFound) || errors.Is(err, catalog.ErrArtistNotFound) {
		return &tool.Error{Code: tool.CodeTargetNotFound, Message: "目标不存在"}
	}
	if errors.Is(err, governance.ErrArtistPreviewPreparing) || errors.Is(err, catalog.ErrArtistCatalogPreparing) {
		return &tool.Error{Code: "artist_catalog_preparing", Message: "艺人资料正在整理"}
	}
	_, code, message := operations.Problem(err)
	return &tool.Error{Code: tool.ErrorCode(code), Message: message.Zh}
}
