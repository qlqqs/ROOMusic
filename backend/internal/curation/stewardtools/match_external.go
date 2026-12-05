package stewardtools

import (
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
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
			locale := i18n.FromContext(ctx)
			level := map[string]i18n.Text{"release": i18n.T("版本", "release"), "release_group": i18n.T("发行组", "release group"), "recording": i18n.T("录音", "recording")}[p.Level].In(locale)
			out := tool.Preview{Target: p.Target, Summary: i18n.Tf("将《%s》对应到 MusicBrainz %s《%s》", "Match “%s” to the MusicBrainz %s “%s”", p.Target, level, p.Edition.Title).In(locale), Changes: []tool.Change{
				{Field: "musicbrainz", After: p.Edition}, {Field: "matched_mbid", After: p.MatchedMBID}, {Field: "level", After: p.Level},
			}}
			if p.Source != "" {
				out.Summary = i18n.Tf("将《%s》对应到 %s 专辑《%s》", "Match “%s” to the %s album “%s”", p.Target, p.Source, p.Edition.Title).In(locale)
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
