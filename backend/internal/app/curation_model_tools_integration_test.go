package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func requireCurationToolCode(t *testing.T, err error, code tool.ErrorCode) {
	t.Helper()
	var failure *tool.Error
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("工具错误=%v，期望 %s", err, code)
	}
}

func modelToolInput(t *testing.T, values map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(values)
	requireCurationOK(t, err)
	return raw
}

func TestPostgreSQLCurationToolsPending(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	ctx := t.Context()
	conversation, otherConversation := modelConversation(t, f), modelConversation(t, f)
	own := modelClaim(t, f, conversation, modelPending(t, f, f.a, "release_match", "own"))
	foreign := modelClaim(t, f, otherConversation, modelPending(t, f, f.b, "release_match", "foreign"))
	endedRelease, _ := insertGroupedRelease(t, f.application, f.rootID,
		groupedRelease{title: "已处理发行", artist: "合成艺人", tracks: []string{"present"}})
	ended := modelClaim(t, f, conversation, modelPending(t, f, endedRelease, "release_match", "ended"))
	requireCurationOK(t, f.writer.ShelvePendingItem(ctx, ended.ID, conversation, "已搁置合成项"))

	caller := tool.Caller{Source: tool.SourceCuration, ConversationID: conversation,
		User: identity.User{ID: f.admin.id, Role: "admin"}, IdempotencyKey: uuid.New()}
	wrongCaller := caller
	wrongCaller.User.ID = f.application.createUser(t, "admin").id
	runCtx := curation.WithModelRun(ctx, &curation.ModelRun{ConversationID: conversation, Model: "synthetic"})
	input := func(t *testing.T, toolName, itemID string) json.RawMessage {
		t.Helper()
		switch toolName {
		case "read_pending_items":
			return modelToolInput(t, map[string]any{"item_ids": []string{itemID}})
		case "submit_judge":
			return modelToolInput(t, map[string]any{"item_id": itemID, "decision": "judge", "selected_id": uuid.New()})
		case "shelve_pending_item":
			return modelToolInput(t, map[string]any{"item_id": itemID, "reason": "候选无法区分"})
		default:
			t.Fatalf("未知工具 %q", toolName)
			return nil
		}
	}
	definitions := make(map[string]tool.Definition)
	for _, definition := range stewardtools.StewardTools(f.writer, nil) {
		definitions[definition.Name] = definition
	}
	for _, name := range []string{"read_pending_items", "resolve_release_match"} {
		if _, ok := definitions[name]; ok {
			t.Fatalf("旧整理工具仍在注册表中 %s", name)
		}
	}
	for _, name := range []string{"submit_judge", "shelve_pending_item"} {
		definition, ok := definitions[name]
		if !ok {
			t.Fatalf("缺少工具 %s", name)
		}
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct {
				name   string
				ctx    context.Context
				caller tool.Caller
				id     string
				code   tool.ErrorCode
			}{
				{"missing_model_run", ctx, caller, own.ID, tool.CodePermissionDenied},
				{"not_enabler", runCtx, wrongCaller, own.ID, tool.CodePermissionDenied},
				{"other_conversation", runCtx, caller, foreign.ID, "out_of_batch"},
				{"not_in_progress", runCtx, caller, ended.ID, "out_of_batch"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					args := input(t, name, tc.id)
					_, err := definition.Handler(tc.ctx, tc.caller, args)
					requireCurationToolCode(t, err, tc.code)

				})
			}
		})
	}

	shelve := definitions["shelve_pending_item"]
	if shelve.Scope != tool.ScopePersonal {
		t.Fatalf("搁置工具范围为 %s，期望 personal", shelve.Scope)
	}
	result, err := shelve.Handler(runCtx, caller, input(t, shelve.Name, own.ID))
	requireCurationOK(t, err)
	requireExternalJSON(t, result, map[string]string{"item_id": own.ID, "status": "undetermined"})
	stored, err := f.writer.PendingItem(ctx, own.ID)
	requireCurationOK(t, err)
	if stored.Status != "resolved" || stored.Resolution == nil || *stored.Resolution != "undetermined" {
		t.Fatalf("识别判断应保存定不了的结论：%+v", stored)
	}
}
