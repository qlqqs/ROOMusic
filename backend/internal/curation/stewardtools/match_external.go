package stewardtools

import (
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func MatchReleaseExternal(m *program.ModelMatcher) tool.Definition {
	return tool.Definition{
		Name: "match_release_external", Description: "将本地专辑直接对应到已启用插件的专辑（source=plugin:<id>，external_id 为候选编号），或对应到选定的 MusicBrainz 发行（release），或将单轨散曲对应到选定的录音（recording）。对应可撤销。",
		MinRole: tool.RoleAdmin, Scope: tool.ScopeShared, Revertible: true, Untrusted: true,
		Input:  json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{"release_id":` + idSchema + `,"source":{"type":"string"},"external_id":{"type":"string","minLength":1,"maxLength":128},"mbid":` + idSchema + `,"entity":{"type":"string","enum":["release","recording"]},"basis":{"type":"object","additionalProperties":false,"required":["source","note"],"properties":{"source":{"type":"string","enum":["local","external","mixed"]},"note":{"type":"string","maxLength":4096}}}},"required":["release_id","entity"]}`),
		Output: json.RawMessage(`{"type":"object"}`),
		Preview: func(ctx context.Context, c tool.Caller, raw json.RawMessage) (tool.Preview, error) {
			var in program.ExternalMatchInput
			if err := json.Unmarshal(raw, &in); err != nil {
				return tool.Preview{}, invalid()
			}
			p, err := m.PreviewExternal(ctx, in, c.User.ID)
			if err != nil {
				return tool.Preview{}, toolError(err)
			}
			level := map[string]string{"release": "版本", "release_group": "发行组", "recording": "录音"}[p.Level]
			out := tool.Preview{Target: p.Target, Summary: "将《" + p.Target + "》对应到 MusicBrainz " + level + "《" + p.Edition.Title + "》", Changes: []tool.Change{
				{Field: "musicbrainz", After: p.Edition}, {Field: "matched_mbid", After: p.MatchedMBID}, {Field: "level", After: p.Level},
			}}
			if p.Source != "" {
				out.Summary = "将《" + p.Target + "》对应到 " + p.Source + " 专辑《" + p.Edition.Title + "》"
				out.Changes = []tool.Change{{Field: "source", After: p.Source}, {Field: "external_id", After: p.ExternalID}, {Field: "release", After: p.Edition}}
			}
			for _, c := range p.Changes {
				out.Changes = append(out.Changes, tool.Change{Field: c.Field, Before: c.Before, After: c.After})
			}
			return out, nil
		},
		Handler: func(ctx context.Context, c tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			var in program.ExternalMatchInput
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, invalid()
			}
			origin := operations.Origin{Source: c.Source, ConversationID: c.ConversationID, PlanID: c.PlanID, Mode: c.Mode, TokenID: c.TokenID}
			out, err := m.SelectExternal(ctx, in, c.User.ID, c.IdempotencyKey, origin, c.RequestID)
			if err != nil {
				return nil, toolError(err)
			}
			return json.Marshal(out)
		},
	}
}
