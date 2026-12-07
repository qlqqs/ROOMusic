package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	catalogtools "github.com/qlqq/roomusic/backend/internal/catalog/stewardtools"
	curationtools "github.com/qlqq/roomusic/backend/internal/curation/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

type stewardRegistries struct {
	chat, curation, diagnosis *tool.Registry
}

func registerStewardTools(definitions []tool.Definition, reads *governance.Store, guard *identity.Guard, store *runtime.Store, configuration stewardConfig) stewardRegistries {
	registries := stewardRegistries{chat: tool.NewRegistry(), curation: tool.NewRegistry(), diagnosis: tool.NewRegistry()}
	register := func(registry *tool.Registry, definition tool.Definition) {
		definition = withBackgroundPolicy(definition, configuration)
		definition = withCurrentStewardUser(definition, guard, store)
		if definition.Scope == tool.ScopeShared {
			handler := definition.Handler
			definition.Handler = func(ctx context.Context, caller tool.Caller, input json.RawMessage) (json.RawMessage, error) {
				ctx = operations.WithEntryOrigin(ctx, operations.Origin{Source: caller.Source, ConversationID: caller.ConversationID, Mode: caller.Mode, PlanID: caller.PlanID, TokenID: caller.TokenID})
				if caller.ReviewID != "" {
					ctx = operations.WithReviewOrigin(ctx, caller.ReviewID, caller.ReviewDecision)
				}
				return handler(ctx, caller, input)
			}
		}
		if err := registry.Register(definition); err != nil {
			// 工具合同是编译期装配；重复名称或非法 schema 属于程序错误。
			panic(err)
		}
	}
	for _, d := range definitions {
		if governanceTool := catalogtools.ReviewGovernanceTool(d.Name); governanceTool != "" {
			name, preview := d.Name, d.Preview
			d.Preview = func(ctx context.Context, caller tool.Caller, raw json.RawMessage) (tool.Preview, error) {
				if !caller.ReviewPreview {
					return preview(ctx, caller, raw)
				}
				input, err := catalogtools.ReviewAPIInput(ctx, reads, name, raw)
				if err != nil {
					return tool.Preview{}, err
				}
				return registries.chat.PreviewCall(ctx, caller, governanceTool, input)
			}
		}
		register(registries.chat, d)
		if diagnosisTool(d) {
			register(registries.diagnosis, d)
		}
		if d.Name == "web_search" || d.Name == "fetch_page" {
			register(registries.curation, d)
		}
	}
	if configuration.writer != nil {
		for _, d := range curationtools.StewardTools(configuration.writer, configuration.matcher, configuration.mockHost) {
			register(registries.curation, d)
		}
	}
	return registries
}

// withCurrentStewardUser 在预览及实际调用前重读身份，覆盖长对话、确认后执行与 MCP。
// 注册表先做入口快照检查，此处再按最新角色检查并把新身份传给业务工具。
func withCurrentStewardUser(definition tool.Definition, guard *identity.Guard, store *runtime.Store) tool.Definition {
	refresh := func(ctx context.Context, caller tool.Caller) (tool.Caller, error) {
		user, err := guard.EnabledUser(ctx, caller.User.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return caller, &tool.Error{Code: tool.CodePermissionDenied, Message: "成员已停用或不存在"}
		}
		if err != nil {
			if ctx.Err() != nil {
				return caller, ctx.Err()
			}
			return caller, &tool.Error{Code: "database_unavailable", Message: "暂时无法核对成员身份"}
		}
		caller.User = user
		if !definition.MinRole.Allows(user) {
			return caller, definition.RoleDeniedError()
		}
		if user.Role != "admin" {
			enabled, err := store.GetMembersEnabled(ctx)
			if err != nil {
				return caller, &tool.Error{Code: "database_unavailable", Message: "暂时无法核对管家权限"}
			}
			if !enabled {
				return caller, &tool.Error{Code: tool.CodePermissionDenied, Message: "成员管家功能已关闭"}
			}
		}
		if definition.Available != nil && !definition.Available(ctx, caller) {
			return caller, &tool.Error{Code: tool.CodePermissionDenied, Message: "此工具当前不可用"}
		}
		return caller, nil
	}
	handler := definition.Handler
	definition.Handler = func(ctx context.Context, caller tool.Caller, input json.RawMessage) (json.RawMessage, error) {
		current, err := refresh(ctx, caller)
		if err != nil {
			return nil, err
		}
		return handler(ctx, current, input)
	}
	if preview := definition.Preview; preview != nil {
		definition.Preview = func(ctx context.Context, caller tool.Caller, input json.RawMessage) (tool.Preview, error) {
			current, err := refresh(ctx, caller)
			if err != nil {
				return tool.Preview{}, err
			}
			return preview(ctx, current, input)
		}
	}
	return definition
}
